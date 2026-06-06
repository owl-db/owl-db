package executor

import (
	"sort"
	"strings"

	"github.com/hemish/owldb/internal/parser"
	"github.com/hemish/owldb/internal/planner"
	"github.com/hemish/owldb/internal/types"
)

// executeWindow computes window function expressions over the input rows.
func (e *Executor) executeWindow(p *planner.WindowPlan) (*ResultSet, error) {
	inner, err := e.execute(p.Input)
	if err != nil {
		return nil, err
	}

	// Separate window exprs from plain exprs.
	// For each output column: either evaluate normally or compute window value.
	expanded := expandStar(p.SelectExprs, inner.Columns)

	// Collect all unique window functions to compute (keyed by position).
	type winCol struct {
		idx  int
		expr *parser.WindowExpr
	}
	var winCols []winCol
	for i, se := range expanded {
		if we, ok := se.Expr.(*parser.WindowExpr); ok {
			winCols = append(winCols, winCol{i, we})
		}
	}

	// Pre-compute window values for each window column.
	// windowValues[winColIdx][rowIdx] = computed value
	windowValues := make([][]types.Value, len(winCols))
	for wi, wc := range winCols {
		vals, err := e.computeWindowColumn(wc.expr, inner)
		if err != nil {
			return nil, err
		}
		windowValues[wi] = vals
	}

	// Build output column names.
	outCols := make([]string, len(expanded))
	for i, se := range expanded {
		if se.Alias != "" {
			outCols[i] = se.Alias
		} else if _, ok := se.Expr.(*parser.WindowExpr); ok {
			we := se.Expr.(*parser.WindowExpr)
			outCols[i] = we.Func.Name
		} else {
			outCols[i] = exprName(se.Expr)
		}
	}

	// Produce one output row per input row.
	outRows := make([][]types.Value, len(inner.Rows))
	for ri, row := range inner.Rows {
		rowMap := makeRowMap(inner.Columns, row)
		outRow := make([]types.Value, len(expanded))
		for i, se := range expanded {
			// Check if this column is a window expr.
			isWin := false
			for wi, wc := range winCols {
				if wc.idx == i {
					outRow[i] = windowValues[wi][ri]
					isWin = true
					break
				}
			}
			if !isWin {
				v, err := e.evalExpr(se.Expr, rowMap, inner.Columns)
				if err != nil {
					return nil, err
				}
				outRow[i] = v
			}
		}
		outRows[ri] = outRow
	}
	return &ResultSet{Columns: outCols, Rows: outRows}, nil
}

// computeWindowColumn computes the window function for every row.
func (e *Executor) computeWindowColumn(we *parser.WindowExpr, inner *ResultSet) ([]types.Value, error) {
	partitions := partitionRows(inner, we.Over.PartitionBy, e)

	result := make([]types.Value, len(inner.Rows))

	for _, indices := range partitions {
		// Sort within partition by the window ORDER BY.
		if len(we.Over.OrderBy) > 0 {
			sortedIndices := make([]int, len(indices))
			copy(sortedIndices, indices)
			sort.SliceStable(sortedIndices, func(a, b int) bool {
				rowA := inner.Rows[sortedIndices[a]]
				rowB := inner.Rows[sortedIndices[b]]
				for _, ob := range we.Over.OrderBy {
					mapA := makeRowMap(inner.Columns, rowA)
					mapB := makeRowMap(inner.Columns, rowB)
					vA, _ := e.evalExpr(ob.Expr, mapA, inner.Columns)
					vB, _ := e.evalExpr(ob.Expr, mapB, inner.Columns)
					cmp := compareValues(vA, vB)
					if cmp != 0 {
						if ob.Desc {
							return cmp > 0
						}
						return cmp < 0
					}
				}
				return false
			})
			indices = sortedIndices
		}

		funcName := strings.ToLower(we.Func.Name)
		switch funcName {
		case "row_number":
			for pos, origIdx := range indices {
				result[origIdx] = types.IntValue(int64(pos + 1))
			}

		case "rank":
			vals := computeRankValues(indices, inner, we.Over.OrderBy, e, false)
			for pos, origIdx := range indices {
				result[origIdx] = vals[pos]
			}

		case "dense_rank":
			vals := computeRankValues(indices, inner, we.Over.OrderBy, e, true)
			for pos, origIdx := range indices {
				result[origIdx] = vals[pos]
			}

		case "lag", "lead":
			offset := 1
			if len(we.Func.Args) >= 2 {
				off, err := e.evalExpr(we.Func.Args[1], nil, nil)
				if err == nil && off.Kind == types.KindInt {
					offset = int(off.IntVal)
				}
			}
			for pos, origIdx := range indices {
				var srcPos int
				if funcName == "lag" {
					srcPos = pos - offset
				} else {
					srcPos = pos + offset
				}
				if srcPos < 0 || srcPos >= len(indices) {
					result[origIdx] = types.NullValue()
				} else {
					srcRow := inner.Rows[indices[srcPos]]
					rowMap := makeRowMap(inner.Columns, srcRow)
					v, err := e.evalExpr(we.Func.Args[0], rowMap, inner.Columns)
					if err != nil {
						return nil, err
					}
					result[origIdx] = v
				}
			}

		case "first_value":
			if len(indices) > 0 {
				firstRow := inner.Rows[indices[0]]
				rowMap := makeRowMap(inner.Columns, firstRow)
				v, err := e.evalExpr(we.Func.Args[0], rowMap, inner.Columns)
				if err != nil {
					return nil, err
				}
				for _, origIdx := range indices {
					result[origIdx] = v
				}
			}

		case "last_value":
			if len(indices) > 0 {
				lastRow := inner.Rows[indices[len(indices)-1]]
				rowMap := makeRowMap(inner.Columns, lastRow)
				v, err := e.evalExpr(we.Func.Args[0], rowMap, inner.Columns)
				if err != nil {
					return nil, err
				}
				for _, origIdx := range indices {
					result[origIdx] = v
				}
			}

		default:
			// Treat as aggregate window function (SUM, AVG, MIN, MAX, COUNT).
			v, err := e.computeAggWindow(funcName, we.Func, indices, inner)
			if err != nil {
				return nil, err
			}
			for _, origIdx := range indices {
				result[origIdx] = v
			}
		}
	}
	return result, nil
}

// partitionRows groups row indices by the PARTITION BY expressions.
func partitionRows(inner *ResultSet, partExps []parser.Expr, e *Executor) [][]int {
	if len(partExps) == 0 {
		all := make([]int, len(inner.Rows))
		for i := range all {
			all[i] = i
		}
		return [][]int{all}
	}

	order := []int{}
	keys := make([]string, len(inner.Rows))
	for i, row := range inner.Rows {
		rowMap := makeRowMap(inner.Columns, row)
		var kb strings.Builder
		for _, pe := range partExps {
			v, _ := e.evalExpr(pe, rowMap, inner.Columns)
			kb.WriteString(v.String())
			kb.WriteByte('\x00')
		}
		keys[i] = kb.String()
		order = append(order, i)
	}

	// Group preserving original row order.
	seen := make(map[string]int)
	var groups [][]int
	for _, i := range order {
		k := keys[i]
		if gIdx, ok := seen[k]; ok {
			groups[gIdx] = append(groups[gIdx], i)
		} else {
			seen[k] = len(groups)
			groups = append(groups, []int{i})
		}
	}
	return groups
}

// computeRankValues returns RANK or DENSE_RANK values for a sorted partition.
func computeRankValues(indices []int, inner *ResultSet, orderBy []parser.OrderByClause, e *Executor, dense bool) []types.Value {
	result := make([]types.Value, len(indices))
	rank := 1
	denseRank := 1
	for pos, origIdx := range indices {
		if pos == 0 {
			if dense {
				result[pos] = types.IntValue(int64(denseRank))
			} else {
				result[pos] = types.IntValue(int64(rank))
			}
		} else {
			prevRow := inner.Rows[indices[pos-1]]
			currRow := inner.Rows[origIdx]
			prevMap := makeRowMap(inner.Columns, prevRow)
			currMap := makeRowMap(inner.Columns, currRow)
			tied := true
			for _, ob := range orderBy {
				vA, _ := e.evalExpr(ob.Expr, prevMap, inner.Columns)
				vB, _ := e.evalExpr(ob.Expr, currMap, inner.Columns)
				if compareValues(vA, vB) != 0 {
					tied = false
					break
				}
			}
			if !tied {
				rank = pos + 1
				denseRank++
			}
			if dense {
				result[pos] = types.IntValue(int64(denseRank))
			} else {
				result[pos] = types.IntValue(int64(rank))
			}
		}
	}
	return result
}

// compareValues returns -1, 0, or 1 for ordering two Values.
func compareValues(a, b types.Value) int {
	cmp, err := a.Compare(b)
	if err != nil {
		return 0
	}
	return cmp
}

// computeAggWindow computes an aggregate window function over a partition.
func (e *Executor) computeAggWindow(funcName string, ce *parser.CallExpr, indices []int, inner *ResultSet) (types.Value, error) {
	if ce.Star || len(ce.Args) == 0 {
		// COUNT(*)
		if funcName == "count" {
			return types.IntValue(int64(len(indices))), nil
		}
		return types.NullValue(), nil
	}

	var acc Accumulator
	switch funcName {
	case "count":
		acc = &CountAcc{}
	case "sum":
		acc = &SumAcc{}
	case "avg":
		acc = &AvgAcc{}
	case "min":
		acc = &MinAcc{}
	case "max":
		acc = &MaxAcc{}
	default:
		return types.NullValue(), nil
	}

	for _, origIdx := range indices {
		row := inner.Rows[origIdx]
		rowMap := makeRowMap(inner.Columns, row)
		v, err := e.evalExpr(ce.Args[0], rowMap, inner.Columns)
		if err != nil {
			return types.NullValue(), err
		}
		acc.Add(v)
	}
	return acc.Result(), nil
}

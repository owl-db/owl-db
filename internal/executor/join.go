package executor

import (
	"github.com/hemish/owldb/internal/parser"
	"github.com/hemish/owldb/internal/planner"
	"github.com/hemish/owldb/internal/types"
)

// executeJoin runs the join plan using nested loop or index nested loop strategy.
func executeJoin(e *Executor, p *planner.JoinPlan) (*ResultSet, error) {
	left, err := e.execute(p.Left)
	if err != nil {
		return nil, err
	}
	right, err := e.execute(p.Right)
	if err != nil {
		return nil, err
	}

	// Merge column names.
	outCols := append(append([]string{}, left.Columns...), right.Columns...)

	var rows [][]types.Value

	switch p.JoinType {
	case parser.JoinCross:
		for _, lr := range left.Rows {
			for _, rr := range right.Rows {
				rows = append(rows, mergeRows(lr, rr))
			}
		}

	case parser.JoinInner, parser.JoinNatural:
		for _, lr := range left.Rows {
			for _, rr := range right.Rows {
				combined := mergeRows(lr, rr)
				rowMap := makeRowMap(outCols, combined)
				if p.Condition == nil {
					rows = append(rows, combined)
					continue
				}
				v, err := e.evalExpr(p.Condition, rowMap, outCols)
				if err != nil {
					return nil, err
				}
				if isTruthy(v) {
					rows = append(rows, combined)
				}
			}
		}

	case parser.JoinLeft:
		for _, lr := range left.Rows {
			matched := false
			for _, rr := range right.Rows {
				combined := mergeRows(lr, rr)
				rowMap := makeRowMap(outCols, combined)
				v, _ := e.evalExpr(p.Condition, rowMap, outCols)
				if isTruthy(v) {
					rows = append(rows, combined)
					matched = true
				}
			}
			if !matched {
				// Left outer: pad right with NULLs.
				nullRight := make([]types.Value, len(right.Columns))
				for i := range nullRight {
					nullRight[i] = types.NullValue()
				}
				rows = append(rows, mergeRows(lr, nullRight))
			}
		}

	case parser.JoinRight:
		for _, rr := range right.Rows {
			matched := false
			for _, lr := range left.Rows {
				combined := mergeRows(lr, rr)
				rowMap := makeRowMap(outCols, combined)
				v, _ := e.evalExpr(p.Condition, rowMap, outCols)
				if isTruthy(v) {
					rows = append(rows, combined)
					matched = true
				}
			}
			if !matched {
				nullLeft := make([]types.Value, len(left.Columns))
				for i := range nullLeft {
					nullLeft[i] = types.NullValue()
				}
				rows = append(rows, mergeRows(nullLeft, rr))
			}
		}

	case parser.JoinFull:
		leftMatched := make([]bool, len(left.Rows))
		rightMatched := make([]bool, len(right.Rows))
		for li, lr := range left.Rows {
			for ri, rr := range right.Rows {
				combined := mergeRows(lr, rr)
				rowMap := makeRowMap(outCols, combined)
				v, _ := e.evalExpr(p.Condition, rowMap, outCols)
				if isTruthy(v) {
					rows = append(rows, combined)
					leftMatched[li] = true
					rightMatched[ri] = true
				}
			}
		}
		for li, lr := range left.Rows {
			if !leftMatched[li] {
				nullRight := make([]types.Value, len(right.Columns))
				for i := range nullRight {
					nullRight[i] = types.NullValue()
				}
				rows = append(rows, mergeRows(lr, nullRight))
			}
		}
		for ri, rr := range right.Rows {
			if !rightMatched[ri] {
				nullLeft := make([]types.Value, len(left.Columns))
				for i := range nullLeft {
					nullLeft[i] = types.NullValue()
				}
				rows = append(rows, mergeRows(nullLeft, rr))
			}
		}
	}

	return &ResultSet{Columns: outCols, Rows: rows}, nil
}

// mergeRows concatenates two row slices.
func mergeRows(a, b []types.Value) []types.Value {
	result := make([]types.Value, len(a)+len(b))
	copy(result, a)
	copy(result[len(a):], b)
	return result
}

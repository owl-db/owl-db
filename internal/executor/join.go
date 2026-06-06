package executor

import (
	"fmt"
	"strconv"
	"strings"

	oerr "github.com/hemish/owldb/internal/errors"
	"github.com/hemish/owldb/internal/parser"
	"github.com/hemish/owldb/internal/planner"
	"github.com/hemish/owldb/internal/storage"
	"github.com/hemish/owldb/internal/types"
)

// executeJoin dispatches to the appropriate join strategy.
func executeJoin(e *Executor, p *planner.JoinPlan) (*ResultSet, error) {
	if p.Strategy == planner.StrategyIndexNestedLoop {
		if rs, err, ok := tryIndexNestedLoopJoin(e, p); ok {
			return rs, err
		}
	}

	left, err := e.execute(p.Left)
	if err != nil {
		return nil, err
	}
	right, err := e.execute(p.Right)
	if err != nil {
		return nil, err
	}

	if p.Strategy == planner.StrategyHashJoin {
		return executeHashJoin(e, p, left, right)
	}
	return executeNestedLoopJoin(e, p, left, right)
}

// executeNestedLoopJoin performs an O(n×m) nested loop join.
func executeNestedLoopJoin(e *Executor, p *planner.JoinPlan, left, right *ResultSet) (*ResultSet, error) {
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

// executeHashJoin performs a build/probe hash join for equi-join conditions.
// It is O(n+m) vs nested loop's O(n×m).
func executeHashJoin(e *Executor, p *planner.JoinPlan, left, right *ResultSet) (*ResultSet, error) {
	bin, ok := p.Condition.(*parser.BinaryExpr)
	if !ok {
		return nil, oerr.New(oerr.ErrInternal, 0, 0, "hash join requires a binary condition", "")
	}

	rightColName := equiColName(bin.Right)
	leftColName := equiColName(bin.Left)
	if rightColName == "" || leftColName == "" {
		return executeNestedLoopJoin(e, p, left, right)
	}

	rightKeyIdx := findColIndex(right.Columns, rightColName)
	leftKeyIdx := findColIndex(left.Columns, leftColName)
	if rightKeyIdx < 0 || leftKeyIdx < 0 {
		return executeNestedLoopJoin(e, p, left, right)
	}

	type entry struct {
		idx int
		row []types.Value
	}

	// Build phase: hash all right-side rows by their join-key value.
	hashTable := make(map[string][]entry, len(right.Rows))
	for i, rr := range right.Rows {
		k := valueHashKey(rr[rightKeyIdx])
		hashTable[k] = append(hashTable[k], entry{idx: i, row: rr})
	}

	outCols := append(append([]string{}, left.Columns...), right.Columns...)
	rightMatched := make([]bool, len(right.Rows))
	leftMatched := make([]bool, len(left.Rows))
	var rows [][]types.Value

	// Probe phase: for each left row, look up its key in the hash table.
	for li, lr := range left.Rows {
		k := valueHashKey(lr[leftKeyIdx])
		for _, ent := range hashTable[k] {
			combined := mergeRows(lr, ent.row)
			rowMap := makeRowMap(outCols, combined)
			v, err := e.evalExpr(p.Condition, rowMap, outCols)
			if err != nil {
				return nil, err
			}
			if isTruthy(v) {
				rows = append(rows, combined)
				leftMatched[li] = true
				rightMatched[ent.idx] = true
			}
		}
		if !leftMatched[li] && (p.JoinType == parser.JoinLeft || p.JoinType == parser.JoinFull) {
			nullRight := make([]types.Value, len(right.Columns))
			for i := range nullRight {
				nullRight[i] = types.NullValue()
			}
			rows = append(rows, mergeRows(lr, nullRight))
		}
	}

	// Emit unmatched right rows for RIGHT OUTER and FULL OUTER joins.
	if p.JoinType == parser.JoinRight || p.JoinType == parser.JoinFull {
		for ri, matched := range rightMatched {
			if !matched {
				nullLeft := make([]types.Value, len(left.Columns))
				for i := range nullLeft {
					nullLeft[i] = types.NullValue()
				}
				rows = append(rows, mergeRows(nullLeft, right.Rows[ri]))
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

// equiColName extracts the simple column name from an IdentExpr or QualifiedIdent.
func equiColName(expr parser.Expr) string {
	switch n := expr.(type) {
	case *parser.IdentExpr:
		return strings.ToLower(n.Name)
	case *parser.QualifiedIdent:
		return strings.ToLower(n.Column)
	}
	return ""
}

// findColIndex returns the 0-based index of a column name in a slice of
// potentially qualified column names (e.g., "table.col" or "col").
func findColIndex(cols []string, name string) int {
	for i, c := range cols {
		lc := strings.ToLower(c)
		if lc == name {
			return i
		}
		if dot := strings.LastIndex(lc, "."); dot >= 0 && lc[dot+1:] == name {
			return i
		}
	}
	return -1
}

// valueHashKey converts a types.Value into a string map key.
func valueHashKey(v types.Value) string {
	if v.IsNull {
		return "\x00"
	}
	switch v.Kind {
	case types.KindInt:
		return "i" + strconv.FormatInt(v.IntVal, 10)
	case types.KindFloat:
		return "f" + strconv.FormatFloat(v.FltVal, 'g', -1, 64)
	case types.KindBool:
		if v.IntVal != 0 {
			return "bt"
		}
		return "bf"
	case types.KindString:
		return "s" + v.StrVal
	case types.KindBytes:
		return "B" + string(v.ByteVal)
	case types.KindTime:
		return "t" + strconv.FormatInt(v.TimeVal.UnixNano(), 10)
	default:
		return "?" + fmt.Sprintf("%v", v)
	}
}

// tryIndexNestedLoopJoin attempts an index-backed nested loop join.
// It returns (result, error, true) if it could be applied, or (nil, nil, false) if
// the conditions for index NL join aren't met (fallback to another strategy).
func tryIndexNestedLoopJoin(e *Executor, p *planner.JoinPlan) (*ResultSet, error, bool) {
	// Right side must be a plain sequential scan so we know the table name.
	rightScan, ok := p.Right.(*planner.SeqScanPlan)
	if !ok || rightScan.DB == "" {
		return nil, nil, false
	}

	// Condition must be an equi-join: left.col = right.col.
	bin, ok := p.Condition.(*parser.BinaryExpr)
	if !ok || bin.Op != "=" {
		return nil, nil, false
	}

	// Extract the right-side column name.
	var rightColName string
	switch r := bin.Right.(type) {
	case *parser.IdentExpr:
		rightColName = r.Name
	case *parser.QualifiedIdent:
		rightColName = r.Column
	default:
		return nil, nil, false
	}

	// Look up the right table's column definition for key serialisation.
	rightTbl, err := e.catalog.GetTable(rightScan.DB, rightScan.Table)
	if err != nil {
		return nil, nil, false
	}
	rightColIdx := rightTbl.ColIndex(rightColName)
	if rightColIdx < 0 {
		return nil, nil, false
	}

	// Open the B-Tree index on the right column.
	bt, err := e.engine.OpenIndex(rightScan.DB, rightScan.Table, rightColName)
	if err != nil || bt == nil {
		return nil, nil, false
	}

	// Execute the left side.
	left, err := e.execute(p.Left)
	if err != nil {
		return nil, err, true
	}

	// Column names for combined output.
	rightCols := make([]string, len(rightTbl.Columns))
	alias := rightScan.Alias
	if alias == "" {
		alias = rightScan.Table
	}
	for i, c := range rightTbl.Columns {
		rightCols[i] = alias + "." + c.Name
	}
	outCols := append(append([]string{}, left.Columns...), rightCols...)

	var rows [][]types.Value

	for _, lr := range left.Rows {
		lMap := makeRowMap(left.Columns, lr)
		keyVal, err := e.evalExpr(bin.Left, lMap, left.Columns)
		if err != nil || keyVal.IsNull {
			continue
		}

		keyBytes, err := storage.SerialiseKey(rightTbl.Columns[rightColIdx], keyVal)
		if err != nil {
			continue
		}

		ptr, found, err := bt.Lookup(keyBytes)
		if err != nil || !found {
			if p.JoinType == parser.JoinLeft || p.JoinType == parser.JoinFull {
				nullRight := make([]types.Value, len(rightCols))
				for i := range nullRight {
					nullRight[i] = types.NullValue()
				}
				rows = append(rows, mergeRows(lr, nullRight))
			}
			continue
		}

		var matchedRow []types.Value
		_ = e.engine.Scan(rightScan.DB, rightScan.Table, func(scanPtr storage.RowPointer, vals []types.Value) error {
			if scanPtr == ptr {
				matchedRow = make([]types.Value, len(vals))
				copy(matchedRow, vals)
			}
			return nil
		})
		if matchedRow == nil {
			continue
		}

		combined := mergeRows(lr, matchedRow)
		rowMap := makeRowMap(outCols, combined)

		pass := true
		if p.Condition != nil {
			v, _ := e.evalExpr(p.Condition, rowMap, outCols)
			pass = isTruthy(v)
		}
		if pass {
			rows = append(rows, combined)
		}
	}

	return &ResultSet{Columns: outCols, Rows: rows}, nil, true
}

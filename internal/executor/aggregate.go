package executor

import (
	"strings"

	"github.com/hemish/owldb/internal/parser"
	"github.com/hemish/owldb/internal/planner"
	"github.com/hemish/owldb/internal/types"
)

// Accumulator is the interface for aggregate state.
type Accumulator interface {
	Add(v types.Value)
	Result() types.Value
}

// SumAcc accumulates a running sum.
type SumAcc struct {
	sum     float64
	intSum  int64
	isFloat bool
	hasVal  bool
}

func (a *SumAcc) Add(v types.Value) {
	if v.IsNull {
		return
	}
	a.hasVal = true
	if v.Kind == types.KindFloat {
		a.isFloat = true
		a.sum += v.FltVal
	} else {
		a.intSum += v.IntVal
		a.sum += float64(v.IntVal)
	}
}
func (a *SumAcc) Result() types.Value {
	if !a.hasVal {
		return types.NullValue()
	}
	if a.isFloat {
		return types.FloatValue(a.sum)
	}
	return types.IntValue(a.intSum)
}

// CountAcc counts non-null values.
type CountAcc struct {
	count    int64
	star     bool
	distinct bool
	seen     map[string]bool
}

func newCountAcc(star, distinct bool) *CountAcc {
	a := &CountAcc{star: star, distinct: distinct}
	if distinct {
		a.seen = make(map[string]bool)
	}
	return a
}
func (a *CountAcc) Add(v types.Value) {
	if !a.star && v.IsNull {
		return
	}
	if a.distinct {
		key := v.String()
		if a.seen[key] {
			return
		}
		a.seen[key] = true
	}
	a.count++
}
func (a *CountAcc) Result() types.Value { return types.IntValue(a.count) }

// AvgAcc accumulates sum and count for average.
type AvgAcc struct {
	sum   float64
	count int64
}

func (a *AvgAcc) Add(v types.Value) {
	if v.IsNull {
		return
	}
	a.sum += toFloat(v)
	a.count++
}
func (a *AvgAcc) Result() types.Value {
	if a.count == 0 {
		return types.NullValue()
	}
	return types.FloatValue(a.sum / float64(a.count))
}

// MinAcc accumulates the minimum value.
type MinAcc struct {
	min    types.Value
	hasVal bool
}

func (a *MinAcc) Add(v types.Value) {
	if v.IsNull {
		return
	}
	if !a.hasVal {
		a.min = v
		a.hasVal = true
		return
	}
	cmp, err := v.Compare(a.min)
	if err == nil && cmp < 0 {
		a.min = v
	}
}
func (a *MinAcc) Result() types.Value {
	if !a.hasVal {
		return types.NullValue()
	}
	return a.min
}

// MaxAcc accumulates the maximum value.
type MaxAcc struct {
	max    types.Value
	hasVal bool
}

func (a *MaxAcc) Add(v types.Value) {
	if v.IsNull {
		return
	}
	if !a.hasVal {
		a.max = v
		a.hasVal = true
		return
	}
	cmp, err := v.Compare(a.max)
	if err == nil && cmp > 0 {
		a.max = v
	}
}
func (a *MaxAcc) Result() types.Value {
	if !a.hasVal {
		return types.NullValue()
	}
	return a.max
}

// GroupConcatAcc concatenates string values.
type GroupConcatAcc struct {
	parts []string
	sep   string
}

func (a *GroupConcatAcc) Add(v types.Value) {
	if v.IsNull {
		return
	}
	a.parts = append(a.parts, v.String())
}
func (a *GroupConcatAcc) Result() types.Value {
	sep := a.sep
	if sep == "" {
		sep = ","
	}
	return types.StringValue(strings.Join(a.parts, sep))
}

// aggState holds the accumulators for one GROUP BY group.
type aggState struct {
	accs []Accumulator
	// One row representative for evaluating non-aggregate expressions.
	representative map[string]types.Value
}

// executeAggregate handles GROUP BY, aggregates, and HAVING.
func executeAggregate(e *Executor, p *planner.AggregatePlan, inner *ResultSet) (*ResultSet, error) {
	// Build aggregate specs from SELECT expressions.
	type aggSpec struct {
		expr     parser.SelectExpr
		isAgg    bool
		aggName  string
		aggArg   parser.Expr
		distinct bool
		star     bool
	}

	specs := make([]aggSpec, len(p.Aggregates))
	for i, se := range p.Aggregates {
		spec := aggSpec{expr: se}
		if se.Star {
			// SELECT * in aggregate context — treat as non-aggregate.
			specs[i] = spec
			continue
		}
		call, ok := se.Expr.(*parser.CallExpr)
		if ok {
			name := strings.ToLower(call.Name)
			switch name {
			case "count", "sum", "avg", "min", "max", "group_concat":
				spec.isAgg = true
				spec.aggName = name
				spec.distinct = call.Distinct
				spec.star = call.Star
				if len(call.Args) > 0 {
					spec.aggArg = call.Args[0]
				}
			}
		}
		specs[i] = spec
	}

	// Group rows.
	type groupKey = string
	groupOrder := []groupKey{}
	groups := make(map[groupKey]*aggState)

	for _, r := range inner.Rows {
		rowMap := makeRowMap(inner.Columns, r)

		// Compute group key.
		keyParts := make([]string, len(p.GroupBy))
		for i, gbExpr := range p.GroupBy {
			v, err := e.evalExpr(gbExpr, rowMap, inner.Columns)
			if err != nil {
				return nil, err
			}
			keyParts[i] = v.String()
		}
		key := strings.Join(keyParts, "\x01")

		state, exists := groups[key]
		if !exists {
			// Initialise accumulators.
			accs := make([]Accumulator, len(specs))
			for i, spec := range specs {
				if !spec.isAgg {
					accs[i] = nil
					continue
				}
				switch spec.aggName {
				case "count":
					accs[i] = newCountAcc(spec.star, spec.distinct)
				case "sum":
					accs[i] = &SumAcc{}
				case "avg":
					accs[i] = &AvgAcc{}
				case "min":
					accs[i] = &MinAcc{}
				case "max":
					accs[i] = &MaxAcc{}
				case "group_concat":
					sep := ","
					accs[i] = &GroupConcatAcc{sep: sep}
				}
			}
			state = &aggState{accs: accs, representative: rowMap}
			groups[key] = state
			groupOrder = append(groupOrder, key)
		}

		// Feed each row to its accumulators.
		for i, spec := range specs {
			if !spec.isAgg || state.accs[i] == nil {
				continue
			}
			var v types.Value
			if spec.star || spec.aggArg == nil {
				v = types.IntValue(1)
			} else {
				var err error
				v, err = e.evalExpr(spec.aggArg, rowMap, inner.Columns)
				if err != nil {
					return nil, err
				}
			}
			state.accs[i].Add(v)
		}
	}

	// If no rows and no GROUP BY, produce one empty group (for COUNT(*) = 0 etc.).
	if len(groups) == 0 && len(p.GroupBy) == 0 {
		accs := make([]Accumulator, len(specs))
		for i, spec := range specs {
			if !spec.isAgg {
				accs[i] = nil
				continue
			}
			switch spec.aggName {
			case "count":
				accs[i] = newCountAcc(spec.star, spec.distinct)
			case "sum":
				accs[i] = &SumAcc{}
			case "avg":
				accs[i] = &AvgAcc{}
			case "min":
				accs[i] = &MinAcc{}
			case "max":
				accs[i] = &MaxAcc{}
			case "group_concat":
				accs[i] = &GroupConcatAcc{sep: ","}
			}
		}
		groups[""] = &aggState{accs: accs, representative: make(map[string]types.Value)}
		groupOrder = append(groupOrder, "")
	}

	// Build output rows.
	outCols := make([]string, len(specs))
	for i, spec := range specs {
		if spec.expr.Alias != "" {
			outCols[i] = spec.expr.Alias
		} else {
			outCols[i] = exprName(spec.expr.Expr)
		}
	}

	var rows [][]types.Value
	for _, key := range groupOrder {
		state := groups[key]
		row := make([]types.Value, len(specs))
		for i, spec := range specs {
			if spec.isAgg && state.accs[i] != nil {
				row[i] = state.accs[i].Result()
			} else if spec.expr.Star {
				row[i] = types.IntValue(1)
			} else {
				v, err := e.evalExpr(spec.expr.Expr, state.representative, inner.Columns)
				if err != nil {
					return nil, err
				}
				row[i] = v
			}
		}

		// HAVING filter.
		if p.Having != nil {
			rowMap := makeRowMap(outCols, row)
			v, err := e.evalExpr(p.Having, rowMap, outCols)
			if err != nil {
				return nil, err
			}
			if !isTruthy(v) {
				continue
			}
		}
		rows = append(rows, row)
	}

	return &ResultSet{Columns: outCols, Rows: rows}, nil
}

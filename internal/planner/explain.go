package planner

import (
	"fmt"
	"strings"
)

// FormatPlan returns a human-readable indented tree representation of a LogicalPlan.
func FormatPlan(plan LogicalPlan) string {
	var b strings.Builder
	formatNode(plan, 0, &b)
	return b.String()
}

func formatNode(plan LogicalPlan, indent int, b *strings.Builder) {
	prefix := strings.Repeat("   ", indent) + "-> "
	switch p := plan.(type) {
	case *SeqScanPlan:
		alias := p.Alias
		if alias == "" || alias == p.Table {
			fmt.Fprintf(b, "%sSeqScanPlan [%s.%s]\n", prefix, p.DB, p.Table)
		} else {
			fmt.Fprintf(b, "%sSeqScanPlan [%s.%s AS %s]\n", prefix, p.DB, p.Table, alias)
		}
	case *IndexScanPlan:
		fmt.Fprintf(b, "%sIndexScanPlan [%s.%s on %s]\n", prefix, p.DB, p.Table, p.Column)
	case *FilterPlan:
		fmt.Fprintf(b, "%sFilterPlan\n", prefix)
		formatNode(p.Input, indent+1, b)
	case *ProjectPlan:
		fmt.Fprintf(b, "%sProjectPlan\n", prefix)
		if p.Input != nil {
			formatNode(p.Input, indent+1, b)
		}
	case *InsertPlan:
		fmt.Fprintf(b, "%sInsertPlan [%s.%s]\n", prefix, p.DB, p.Table)
		if p.From != nil {
			formatNode(p.From, indent+1, b)
		}
	case *UpdatePlan:
		fmt.Fprintf(b, "%sUpdatePlan [%s.%s]\n", prefix, p.DB, p.Table)
		if p.Input != nil {
			formatNode(p.Input, indent+1, b)
		}
	case *DeletePlan:
		fmt.Fprintf(b, "%sDeletePlan [%s.%s]\n", prefix, p.DB, p.Table)
		if p.Input != nil {
			formatNode(p.Input, indent+1, b)
		}
	case *UpsertPlan:
		fmt.Fprintf(b, "%sUpsertPlan [%s.%s]\n", prefix, p.DB, p.Table)
	case *JoinPlan:
		strategy := "NestedLoop"
		switch p.Strategy {
		case StrategyIndexNestedLoop:
			strategy = "IndexNestedLoop"
		case StrategyHashJoin:
			strategy = "HashJoin"
		}
		fmt.Fprintf(b, "%sJoinPlan [%s %s]\n", prefix, joinTypeName(int(p.JoinType)), strategy)
		formatNode(p.Left, indent+1, b)
		formatNode(p.Right, indent+1, b)
	case *AggregatePlan:
		fmt.Fprintf(b, "%sAggregatePlan\n", prefix)
		if p.Input != nil {
			formatNode(p.Input, indent+1, b)
		}
	case *SortPlan:
		fmt.Fprintf(b, "%sSortPlan\n", prefix)
		formatNode(p.Input, indent+1, b)
	case *LimitPlan:
		fmt.Fprintf(b, "%sLimitPlan\n", prefix)
		formatNode(p.Input, indent+1, b)
	case *UnionPlan:
		fmt.Fprintf(b, "%sUnionPlan [%s]\n", prefix, p.Op)
		formatNode(p.Left, indent+1, b)
		formatNode(p.Right, indent+1, b)
	case *DDLPlan:
		fmt.Fprintf(b, "%sDDLPlan [%T]\n", prefix, p.Stmt)
	case *UtilityPlan:
		fmt.Fprintf(b, "%sUtilityPlan [%T]\n", prefix, p.Stmt)
	case *MergePlan:
		fmt.Fprintf(b, "%sMergePlan\n", prefix)
	case *ExplainPlan:
		fmt.Fprintf(b, "%sExplainPlan\n", prefix)
		formatNode(p.Input, indent+1, b)
	case *WindowPlan:
		fmt.Fprintf(b, "%sWindowPlan\n", prefix)
		if p.Input != nil {
			formatNode(p.Input, indent+1, b)
		}
	case *CTEScanPlan:
		fmt.Fprintf(b, "%sCTEScanPlan [%s]\n", prefix, p.Name)
	case *RecursiveCTEPlan:
		fmt.Fprintf(b, "%sRecursiveCTEPlan [%s]\n", prefix, p.Name)
		formatNode(p.Base, indent+1, b)
		formatNode(p.Step, indent+1, b)
	default:
		fmt.Fprintf(b, "%sUnknownPlan [%T]\n", prefix, plan)
	}
}

func joinTypeName(t int) string {
	switch t {
	case 0:
		return "INNER"
	case 1:
		return "LEFT"
	case 2:
		return "RIGHT"
	case 3:
		return "FULL"
	case 4:
		return "CROSS"
	case 5:
		return "NATURAL"
	}
	return "JOIN"
}

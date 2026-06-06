// Package planner converts a validated AST into a logical execution plan.
package planner

import (
	"github.com/hemish/owldb/internal/parser"
)

// LogicalPlan is the interface implemented by all plan node types.
type LogicalPlan interface{ planNode() }

// JoinStrategy selects the algorithm to use for a join.
type JoinStrategy int

const (
	// StrategyNestedLoop is the default O(n×m) nested loop join.
	StrategyNestedLoop JoinStrategy = iota
	// StrategyIndexNestedLoop uses a B-Tree index on the inner table.
	StrategyIndexNestedLoop
	// StrategyHashJoin uses a build/probe hash table for equi-joins (O(n+m)).
	StrategyHashJoin
)

// ---- Plan node types ----

// SeqScanPlan performs a full sequential scan of a table.
type SeqScanPlan struct {
	DB     string
	Table  string
	Alias  string
	Filter parser.Expr // optional pre-scan filter (pushed down)
}

// IndexScanPlan uses a B-Tree index for a range or point lookup.
type IndexScanPlan struct {
	DB     string
	Table  string
	Alias  string
	Column string
	Low    []byte
	High   []byte
	Filter parser.Expr
}

// FilterPlan applies a condition to every row from its input.
type FilterPlan struct {
	Input     LogicalPlan
	Condition parser.Expr
}

// ProjectPlan computes the SELECT-list expressions.
type ProjectPlan struct {
	Input    LogicalPlan
	Exprs    []parser.SelectExpr
	Distinct bool
}

// InsertPlan inserts rows into a table.
type InsertPlan struct {
	DB        string
	Table     string
	Columns   []string
	Values    [][]parser.Expr
	From      LogicalPlan // non-nil for INSERT ... SELECT
	Returning []parser.SelectExpr
}

// UpdatePlan updates rows matching a filter.
type UpdatePlan struct {
	DB        string
	Table     string
	Alias     string
	Sets      []parser.SetClause
	Input     LogicalPlan
	Returning []parser.SelectExpr
}

// DeletePlan deletes rows matching a filter.
type DeletePlan struct {
	DB        string
	Table     string
	Alias     string
	Input     LogicalPlan
	Returning []parser.SelectExpr
}

// UpsertPlan performs an INSERT-or-UPDATE.
type UpsertPlan struct {
	DB             string
	Table          string
	Columns        []string
	Values         [][]parser.Expr
	ConflictColumn string
	SetClauses     []parser.SetClause
	DoNothing      bool
}

// JoinPlan joins two inputs.
type JoinPlan struct {
	Left      LogicalPlan
	Right     LogicalPlan
	JoinType  parser.JoinType
	Condition parser.Expr
	Strategy  JoinStrategy
}

// AggregatePlan computes GROUP BY / aggregates / HAVING.
type AggregatePlan struct {
	Input      LogicalPlan
	GroupBy    []parser.Expr
	Aggregates []parser.SelectExpr
	Having     parser.Expr
}

// SortPlan orders rows.
type SortPlan struct {
	Input   LogicalPlan
	OrderBy []parser.OrderByClause
}

// LimitPlan applies LIMIT and OFFSET.
type LimitPlan struct {
	Input  LogicalPlan
	Limit  parser.Expr
	Offset parser.Expr
}

// UnionPlan implements UNION / INTERSECT / EXCEPT.
type UnionPlan struct {
	Left  LogicalPlan
	Right LogicalPlan
	Op    string // UNION | INTERSECT | EXCEPT
	All   bool
}

// DDLPlan wraps a DDL statement for direct execution.
type DDLPlan struct{ Stmt parser.Statement }

// UtilityPlan wraps a utility statement (SHOW, DESCRIBE, USE, etc.).
type UtilityPlan struct{ Stmt parser.Statement }

// MergePlan wraps a MERGE statement.
type MergePlan struct{ Stmt *parser.MergeStmt }

// ExplainPlan prints the query plan instead of executing it.
type ExplainPlan struct {
	Input   LogicalPlan
	Analyze bool
}

// WindowPlan computes window functions over its input.
type WindowPlan struct {
	Input       LogicalPlan
	SelectExprs []parser.SelectExpr
	OrderBy     []parser.OrderByClause
}

// CTEScanPlan is a sentinel that at runtime resolves to the named CTE's result.
type CTEScanPlan struct {
	Name  string
	Alias string
}

// RecursiveCTEPlan runs fixed-point iteration for WITH RECURSIVE.
type RecursiveCTEPlan struct {
	Name string
	Base LogicalPlan // non-recursive base
	Step LogicalPlan // recursive step (references CTEScanPlan sentinel)
	All  bool        // UNION ALL (true) or UNION (false, dedup)
}

// ---- planNode markers ----

func (*SeqScanPlan) planNode()   {}
func (*IndexScanPlan) planNode() {}
func (*FilterPlan) planNode()    {}
func (*ProjectPlan) planNode()   {}
func (*InsertPlan) planNode()    {}
func (*UpdatePlan) planNode()    {}
func (*DeletePlan) planNode()    {}
func (*UpsertPlan) planNode()    {}
func (*JoinPlan) planNode()      {}
func (*AggregatePlan) planNode() {}
func (*SortPlan) planNode()      {}
func (*LimitPlan) planNode()     {}
func (*UnionPlan) planNode()     {}
func (*DDLPlan) planNode()       {}
func (*UtilityPlan) planNode()   {}
func (*MergePlan) planNode()       {}
func (*ExplainPlan) planNode()     {}
func (*CTEScanPlan) planNode()      {}
func (*RecursiveCTEPlan) planNode() {}
func (*WindowPlan) planNode()       {}

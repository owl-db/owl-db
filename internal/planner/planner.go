package planner

import (
	"fmt"

	"github.com/hemish/owldb/internal/lexer"
	"github.com/hemish/owldb/internal/parser"
	"github.com/hemish/owldb/internal/storage"
)

// Planner converts a validated AST into a LogicalPlan.
type Planner struct {
	catalog   *storage.Catalog
	currentDB string
}

// New creates a Planner.
func New(cat *storage.Catalog, currentDB string) *Planner {
	return &Planner{catalog: cat, currentDB: currentDB}
}

// SetDatabase updates the active database.
func (p *Planner) SetDatabase(db string) { p.currentDB = db }

// Plan converts stmt into a LogicalPlan.
func (p *Planner) Plan(stmt parser.Statement) (LogicalPlan, error) {
	switch s := stmt.(type) {
	case *parser.SelectStmt:
		return p.planSelect(s)
	case *parser.InsertStmt:
		return p.planInsert(s)
	case *parser.UpdateStmt:
		return p.planUpdate(s)
	case *parser.DeleteStmt:
		return p.planDelete(s)
	case *parser.UpsertStmt:
		return p.planUpsert(s)
	case *parser.MergeStmt:
		return &MergePlan{Stmt: s}, nil
	case *parser.CreateDatabaseStmt, *parser.DropDatabaseStmt,
		*parser.CreateTableStmt, *parser.DropTableStmt,
		*parser.AlterTableStmt, *parser.TruncateTableStmt,
		*parser.CreateIndexStmt, *parser.DropIndexStmt,
		*parser.CreateUserStmt, *parser.DropUserStmt, *parser.AlterUserStmt,
		*parser.GrantStmt, *parser.RevokeStmt,
		*parser.BeginStmt, *parser.CommitStmt, *parser.RollbackStmt,
		*parser.SavepointStmt, *parser.ReleaseStmt,
		*parser.CreateViewStmt, *parser.DropViewStmt,
		*parser.PrepareStmt, *parser.ExecuteStmt, *parser.DeallocateStmt:
		return &DDLPlan{Stmt: s}, nil
	case *parser.UseStmt, *parser.ShowStmt, *parser.DescribeStmt,
		*parser.PrintStmt, *parser.VacuumStmt:
		return &UtilityPlan{Stmt: s}, nil
	case *parser.ExplainStmt:
		inner, err := p.Plan(s.Statement)
		if err != nil {
			return nil, err
		}
		return &ExplainPlan{Input: inner, Analyze: s.Analyze}, nil
	default:
		return &UtilityPlan{Stmt: stmt}, nil
	}
}

// planSelect builds a plan for a SELECT statement.
func (p *Planner) planSelect(s *parser.SelectStmt) (LogicalPlan, error) {
	return p.planSelectWithCTEs(s, nil)
}

func (p *Planner) planSelectWithCTEs(s *parser.SelectStmt, inherited map[string]LogicalPlan) (LogicalPlan, error) {
	// Build the CTE map for this scope.
	ctes := make(map[string]LogicalPlan)
	for k, v := range inherited {
		ctes[k] = v
	}
	for _, cte := range s.CTEs {
		if cte.Recursive {
			// Split the CTE query at its UNION boundary into base + step.
			if len(cte.Query.Unions) == 0 {
				return nil, fmt.Errorf("recursive CTE %q must contain UNION", cte.Name)
			}
			// Base: the non-recursive part (cte.Query without its Unions).
			baseStmt := *cte.Query
			baseStmt.Unions = nil
			base, err := p.planSelectWithCTEs(&baseStmt, ctes)
			if err != nil {
				return nil, err
			}
			// Step: the recursive part, with the CTE name substituted by a sentinel.
			stepCTEs := make(map[string]LogicalPlan)
			for k, v := range ctes {
				stepCTEs[k] = v
			}
			stepCTEs[cte.Name] = &CTEScanPlan{Name: cte.Name}
			step, err := p.planSelectWithCTEs(cte.Query.Unions[0].Query, stepCTEs)
			if err != nil {
				return nil, err
			}
			all := cte.Query.Unions[0].All
			ctes[cte.Name] = &RecursiveCTEPlan{
				Name: cte.Name,
				Base: base,
				Step: step,
				All:  all,
			}
		} else {
			inner, err := p.planSelectWithCTEs(cte.Query, ctes)
			if err != nil {
				return nil, err
			}
			ctes[cte.Name] = inner
		}
	}

	// Build the scan / join source.
	var plan LogicalPlan
	if s.From != nil {
		src, err := p.planFromWithCTEs(s.From, ctes)
		if err != nil {
			return nil, err
		}
		plan = src
	}

	// WHERE filter.
	if s.Where != nil && plan != nil {
		plan = &FilterPlan{Input: plan, Condition: s.Where}
	}

	// Detect aggregates in the SELECT list or HAVING.
	hasAgg := containsAggregate(s.Columns) || s.Having != nil || len(s.GroupBy) > 0
	hasWin := containsWindowExpr(s.Columns)
	if hasAgg && !hasWin {
		plan = &AggregatePlan{
			Input:      plan,
			GroupBy:    s.GroupBy,
			Aggregates: s.Columns,
			Having:     s.Having,
		}
	} else if hasWin {
		plan = &WindowPlan{
			Input:       plan,
			SelectExprs: s.Columns,
			OrderBy:     s.OrderBy,
		}
	} else {
		// Plain projection.
		if plan != nil {
			plan = &ProjectPlan{Input: plan, Exprs: s.Columns, Distinct: s.Distinct}
		} else {
			// SELECT without FROM (e.g., SELECT 1+1)
			plan = &ProjectPlan{Input: nil, Exprs: s.Columns, Distinct: s.Distinct}
		}
	}

	// ORDER BY.
	if len(s.OrderBy) > 0 {
		plan = &SortPlan{Input: plan, OrderBy: s.OrderBy}
	}

	// LIMIT / OFFSET.
	if s.Limit != nil || s.Offset != nil {
		plan = &LimitPlan{Input: plan, Limit: s.Limit, Offset: s.Offset}
	}

	// UNION / INTERSECT / EXCEPT.
	for _, u := range s.Unions {
		right, err := p.planSelectWithCTEs(u.Query, ctes)
		if err != nil {
			return nil, err
		}
		plan = &UnionPlan{Left: plan, Right: right, Op: u.Op, All: u.All}
	}

	return plan, nil
}

// planFromWithCTEs turns a FROM clause into a scan or join plan, resolving CTE names.
func (p *Planner) planFromWithCTEs(from *parser.FromClause, ctes map[string]LogicalPlan) (LogicalPlan, error) {
	var left LogicalPlan
	if from.Derived != nil {
		inner, err := p.planSelectWithCTEs(from.Derived, ctes)
		if err != nil {
			return nil, err
		}
		left = inner
	} else if cte, ok := ctes[from.Table]; ok {
		left = cte
	} else {
		left = p.planScan(from.Table, from.Alias)
	}

	for _, j := range from.Joins {
		var right LogicalPlan
		if j.Derived != nil {
			inner, err := p.planSelectWithCTEs(j.Derived, ctes)
			if err != nil {
				return nil, err
			}
			right = inner
		} else if cte, ok := ctes[j.Table]; ok {
			right = cte
		} else {
			right = p.planScan(j.Table, j.Alias)
		}
		strategy := p.chooseJoinStrategy(j)
		left = &JoinPlan{
			Left:      left,
			Right:     right,
			JoinType:  j.Type,
			Condition: j.On,
			Strategy:  strategy,
		}
	}
	return left, nil
}

// planScan creates a SeqScanPlan, or inlines a view definition if tableName refers to a view.
func (p *Planner) planScan(tableName, alias string) LogicalPlan {
	if p.currentDB != "" {
		if view, err := p.catalog.GetView(p.currentDB, tableName); err == nil {
			// Re-parse the view definition and return its plan.
			if inner, err := p.planViewDefinition(view.Definition); err == nil {
				return inner
			}
		}
	}
	return &SeqScanPlan{DB: p.currentDB, Table: tableName, Alias: alias}
}

// planViewDefinition re-parses and plans a stored view SELECT string.
func (p *Planner) planViewDefinition(sql string) (LogicalPlan, error) {
	lx := lexer.New(sql)
	tokens := lx.Tokenise()
	par := parser.New(tokens)
	stmt, err := par.Parse()
	if err != nil {
		return nil, err
	}
	sel, ok := stmt.(*parser.SelectStmt)
	if !ok {
		return nil, fmt.Errorf("view definition is not a SELECT")
	}
	return p.planSelect(sel)
}

// chooseJoinStrategy selects the best join algorithm.
// Priority: IndexNestedLoop (index available) > HashJoin (equi-join) > NestedLoop.
func (p *Planner) chooseJoinStrategy(j parser.JoinClause) JoinStrategy {
	if p.currentDB == "" || j.On == nil {
		return StrategyNestedLoop
	}
	rightCol, isEqui := extractEquiJoinRightCol(j.On)
	if !isEqui {
		return StrategyNestedLoop
	}
	// Prefer index nested loop when an index exists on the right column.
	tbl, err := p.catalog.GetTable(p.currentDB, j.Table)
	if err == nil {
		for _, idx := range tbl.Indexes {
			if len(idx.Columns) > 0 && idx.Columns[0] == rightCol {
				return StrategyIndexNestedLoop
			}
		}
	}
	// Equi-join without an index: hash join beats nested loop.
	return StrategyHashJoin
}

// extractEquiJoinRightCol tries to extract the right-side column name from a
// simple equi-join condition: tbl.col = other.col (or col = col).
func extractEquiJoinRightCol(expr parser.Expr) (string, bool) {
	bin, ok := expr.(*parser.BinaryExpr)
	if !ok || bin.Op != "=" {
		return "", false
	}
	switch r := bin.Right.(type) {
	case *parser.IdentExpr:
		return r.Name, true
	case *parser.QualifiedIdent:
		return r.Column, true
	}
	return "", false
}

// planInsert creates an InsertPlan.
func (p *Planner) planInsert(s *parser.InsertStmt) (LogicalPlan, error) {
	pl := &InsertPlan{
		DB:        p.currentDB,
		Table:     s.Table,
		Columns:   s.Columns,
		Values:    s.Values,
		Returning: s.Returning,
	}
	if s.SelectStmt != nil {
		src, err := p.planSelect(s.SelectStmt)
		if err != nil {
			return nil, err
		}
		pl.From = src
	}
	return pl, nil
}

// planUpdate creates an UpdatePlan.
func (p *Planner) planUpdate(s *parser.UpdateStmt) (LogicalPlan, error) {
	var src LogicalPlan
	src = &SeqScanPlan{DB: p.currentDB, Table: s.Table, Alias: s.Alias}
	if s.Where != nil {
		src = &FilterPlan{Input: src, Condition: s.Where}
	}
	return &UpdatePlan{
		DB:        p.currentDB,
		Table:     s.Table,
		Alias:     s.Alias,
		Sets:      s.Sets,
		Input:     src,
		Returning: s.Returning,
	}, nil
}

// planDelete creates a DeletePlan.
func (p *Planner) planDelete(s *parser.DeleteStmt) (LogicalPlan, error) {
	var src LogicalPlan
	src = &SeqScanPlan{DB: p.currentDB, Table: s.Table, Alias: s.Alias}
	if s.Where != nil {
		src = &FilterPlan{Input: src, Condition: s.Where}
	}
	return &DeletePlan{
		DB:        p.currentDB,
		Table:     s.Table,
		Alias:     s.Alias,
		Input:     src,
		Returning: s.Returning,
	}, nil
}

// planUpsert creates an UpsertPlan.
func (p *Planner) planUpsert(s *parser.UpsertStmt) (LogicalPlan, error) {
	return &UpsertPlan{
		DB:             p.currentDB,
		Table:          s.Table,
		Columns:        s.Columns,
		Values:         s.Values,
		ConflictColumn: s.ConflictColumn,
		SetClauses:     s.SetClauses,
		DoNothing:      s.DoNothing,
	}, nil
}

// containsWindowExpr returns true if any SelectExpr contains a WindowExpr.
func containsWindowExpr(exprs []parser.SelectExpr) bool {
	for _, se := range exprs {
		if exprHasWindowExpr(se.Expr) {
			return true
		}
	}
	return false
}

func exprHasWindowExpr(e parser.Expr) bool {
	if _, ok := e.(*parser.WindowExpr); ok {
		return true
	}
	switch ex := e.(type) {
	case *parser.BinaryExpr:
		return exprHasWindowExpr(ex.Left) || exprHasWindowExpr(ex.Right)
	case *parser.UnaryExpr:
		return exprHasWindowExpr(ex.Expr)
	}
	return false
}

// containsAggregate returns true if any SelectExpr contains an aggregate call.
func containsAggregate(exprs []parser.SelectExpr) bool {
	for _, se := range exprs {
		if exprHasAggregate(se.Expr) {
			return true
		}
	}
	return false
}

func exprHasAggregate(e parser.Expr) bool {
	if e == nil {
		return false
	}
	switch ex := e.(type) {
	case *parser.CallExpr:
		name := ex.Name
		switch name {
		case "count", "sum", "avg", "min", "max", "group_concat":
			return true
		}
	case *parser.BinaryExpr:
		return exprHasAggregate(ex.Left) || exprHasAggregate(ex.Right)
	case *parser.UnaryExpr:
		return exprHasAggregate(ex.Expr)
	case *parser.CastExpr:
		return exprHasAggregate(ex.Expr)
	case *parser.CaseExpr:
		for _, w := range ex.Whens {
			if exprHasAggregate(w.Condition) || exprHasAggregate(w.Result) {
				return true
			}
		}
		return exprHasAggregate(ex.Else)
	}
	return false
}

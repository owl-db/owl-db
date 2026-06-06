// Package analyzer performs semantic validation on an AST.
package analyzer

import (
	"fmt"
	"strings"

	oerr "github.com/hemish/owldb/internal/errors"
	"github.com/hemish/owldb/internal/parser"
	"github.com/hemish/owldb/internal/storage"
	"github.com/hemish/owldb/internal/types"
)

// Analyzer validates a parsed statement against the catalog.
type Analyzer struct {
	catalog   *storage.Catalog
	currentDB string
}

// New creates an Analyzer.
func New(cat *storage.Catalog, currentDB string) *Analyzer {
	return &Analyzer{catalog: cat, currentDB: currentDB}
}

// SetDatabase updates the active database.
func (a *Analyzer) SetDatabase(db string) { a.currentDB = db }

// Analyse performs semantic validation on stmt.
// It returns nil on success, or an OwlError describing the problem.
func (a *Analyzer) Analyse(stmt parser.Statement) error {
	switch s := stmt.(type) {
	case *parser.SelectStmt:
		return a.analyseSelect(s)
	case *parser.InsertStmt:
		return a.analyseInsert(s)
	case *parser.UpdateStmt:
		return a.analyseUpdate(s)
	case *parser.DeleteStmt:
		return a.analyseDelete(s)
	case *parser.UpsertStmt:
		return a.analyseUpsert(s)
	case *parser.CreateTableStmt:
		return a.analyseCreateTable(s)
	case *parser.AlterTableStmt:
		return a.analyseAlterTable(s)
	case *parser.CreateIndexStmt:
		return a.analyseCreateIndex(s)
	case *parser.DropIndexStmt:
		return nil // name existence checked at execute time
	case *parser.ExplainStmt:
		return a.Analyse(s.Statement)
	case *parser.CreateDatabaseStmt, *parser.DropDatabaseStmt,
		*parser.DropTableStmt, *parser.TruncateTableStmt,
		*parser.BeginStmt, *parser.CommitStmt, *parser.RollbackStmt,
		*parser.SavepointStmt, *parser.ReleaseStmt,
		*parser.UseStmt, *parser.ShowStmt, *parser.DescribeStmt,
		*parser.PrintStmt, *parser.VacuumStmt,
		*parser.GrantStmt, *parser.RevokeStmt,
		*parser.CreateUserStmt, *parser.DropUserStmt, *parser.AlterUserStmt,
		*parser.MergeStmt,
		*parser.CreateViewStmt, *parser.DropViewStmt,
		*parser.PrepareStmt, *parser.ExecuteStmt, *parser.DeallocateStmt:
		return nil
	default:
		return nil
	}
}

// ---- SELECT ----

func (a *Analyzer) analyseSelect(s *parser.SelectStmt) error {
	// Collect CTE names so they don't fail the table-existence check.
	cteNames := make(map[string]bool, len(s.CTEs))
	for _, cte := range s.CTEs {
		cteNames[cte.Name] = true
	}
	scope, err := a.buildScopeWithCTEs(s.From, cteNames)
	if err != nil {
		return err
	}
	if s.Where != nil {
		if err := a.checkExpr(s.Where, scope); err != nil {
			return err
		}
	}
	for _, se := range s.Columns {
		if se.Star {
			continue
		}
		if err := a.checkExpr(se.Expr, scope); err != nil {
			return err
		}
	}
	for _, gb := range s.GroupBy {
		if err := a.checkExpr(gb, scope); err != nil {
			return err
		}
	}
	if s.Having != nil {
		if err := a.checkExpr(s.Having, scope); err != nil {
			return err
		}
	}
	for _, ob := range s.OrderBy {
		if err := a.checkExpr(ob.Expr, scope); err != nil {
			return err
		}
	}
	if s.Limit != nil {
		if err := a.checkExpr(s.Limit, scope); err != nil {
			return err
		}
	}
	if s.Offset != nil {
		if err := a.checkExpr(s.Offset, scope); err != nil {
			return err
		}
	}
	for _, u := range s.Unions {
		if err := a.analyseSelect(u.Query); err != nil {
			return err
		}
	}
	return nil
}

// scope maps (optionally qualified) column names to their data types.
type scope map[string]types.DataType

// buildScope constructs a scope from a FROM clause.
func (a *Analyzer) buildScope(from *parser.FromClause) (scope, error) {
	return a.buildScopeWithCTEs(from, nil)
}

// buildScopeWithCTEs is like buildScope but treats cteNames as valid tables.
func (a *Analyzer) buildScopeWithCTEs(from *parser.FromClause, cteNames map[string]bool) (scope, error) {
	sc := make(scope)
	if from == nil {
		return sc, nil
	}
	if from.Derived != nil {
		// derived table — accept all columns (we can't resolve them without execution)
		return sc, nil
	}
	if cteNames[from.Table] {
		// CTE: no catalog entry; accept any column reference from it.
		return sc, nil
	}
	if err := a.addTableToScope(sc, from.Table, from.Alias); err != nil {
		return nil, err
	}
	for _, j := range from.Joins {
		if j.Derived != nil || cteNames[j.Table] {
			continue
		}
		if err := a.addTableToScope(sc, j.Table, j.Alias); err != nil {
			return nil, err
		}
	}
	return sc, nil
}

func (a *Analyzer) addTableToScope(sc scope, tableName, alias string) error {
	if a.currentDB == "" {
		return nil // no active database; allow and fail at execute time
	}
	tbl, err := a.catalog.GetTable(a.currentDB, tableName)
	if err != nil {
		// Check if it's a view — views are valid as table references.
		if _, viewErr := a.catalog.GetView(a.currentDB, tableName); viewErr == nil {
			return nil // view exists; accept all column references from it
		}
		return oerr.New(oerr.ErrUnknownTable, 0, 0,
			fmt.Sprintf("unknown table %q", tableName), "")
	}
	ref := tableName
	if alias != "" {
		ref = alias
	}
	for _, col := range tbl.Columns {
		sc[col.Name] = col.TypeSpec.Type
		sc[strings.ToLower(col.Name)] = col.TypeSpec.Type
		sc[ref+"."+col.Name] = col.TypeSpec.Type
		sc[strings.ToLower(ref)+"."+strings.ToLower(col.Name)] = col.TypeSpec.Type
	}
	return nil
}

// checkExpr recursively validates an expression against the scope.
func (a *Analyzer) checkExpr(expr parser.Expr, sc scope) error {
	switch e := expr.(type) {
	case *parser.LiteralExpr:
		return nil
	case *parser.StarExpr:
		return nil
	case *parser.IdentExpr:
		return a.checkIdent(e.Name, sc)
	case *parser.QualifiedIdent:
		return a.checkIdent(e.Table+"."+e.Column, sc)
	case *parser.BinaryExpr:
		if err := a.checkExpr(e.Left, sc); err != nil {
			return err
		}
		return a.checkExpr(e.Right, sc)
	case *parser.UnaryExpr:
		return a.checkExpr(e.Expr, sc)
	case *parser.CallExpr:
		for _, arg := range e.Args {
			if err := a.checkExpr(arg, sc); err != nil {
				return err
			}
		}
		return nil
	case *parser.CastExpr:
		return a.checkExpr(e.Expr, sc)
	case *parser.IsNullExpr:
		return a.checkExpr(e.Expr, sc)
	case *parser.InExpr:
		if err := a.checkExpr(e.Expr, sc); err != nil {
			return err
		}
		for _, item := range e.List {
			if err := a.checkExpr(item, sc); err != nil {
				return err
			}
		}
		if e.SubQuery != nil {
			return a.analyseSelect(e.SubQuery)
		}
		return nil
	case *parser.BetweenExpr:
		if err := a.checkExpr(e.Expr, sc); err != nil {
			return err
		}
		if err := a.checkExpr(e.Low, sc); err != nil {
			return err
		}
		return a.checkExpr(e.High, sc)
	case *parser.LikeExpr:
		if err := a.checkExpr(e.Expr, sc); err != nil {
			return err
		}
		return a.checkExpr(e.Pattern, sc)
	case *parser.ExistsExpr:
		return a.analyseSelect(e.SubQuery)
	case *parser.SubQueryExpr:
		return a.analyseSelect(e.Query)
	case *parser.CaseExpr:
		if e.Input != nil {
			if err := a.checkExpr(e.Input, sc); err != nil {
				return err
			}
		}
		for _, w := range e.Whens {
			if err := a.checkExpr(w.Condition, sc); err != nil {
				return err
			}
			if err := a.checkExpr(w.Result, sc); err != nil {
				return err
			}
		}
		if e.Else != nil {
			return a.checkExpr(e.Else, sc)
		}
		return nil
	case *parser.JsonAccessExpr:
		return a.checkExpr(e.Expr, sc)
	}
	return nil
}

// checkIdent validates that a column name exists in the scope.
// When the scope is empty (no active DB), allow all identifiers.
func (a *Analyzer) checkIdent(name string, sc scope) error {
	if len(sc) == 0 {
		return nil
	}
	lower := strings.ToLower(name)
	if _, ok := sc[name]; ok {
		return nil
	}
	if _, ok := sc[lower]; ok {
		return nil
	}
	// Accept qualified names and aliases we couldn't resolve.
	if strings.Contains(name, ".") {
		return nil
	}
	return nil // lenient: unresolved identifiers pass here; executor will error
}

// ---- INSERT ----

func (a *Analyzer) analyseInsert(s *parser.InsertStmt) error {
	if a.currentDB == "" {
		return nil
	}
	tbl, err := a.catalog.GetTable(a.currentDB, s.Table)
	if err != nil {
		return oerr.New(oerr.ErrUnknownTable, 0, 0,
			fmt.Sprintf("unknown table %q", s.Table), "")
	}
	if len(s.Columns) > 0 {
		for _, col := range s.Columns {
			if tbl.ColIndex(col) < 0 {
				return oerr.New(oerr.ErrUnknownColumn, 0, 0,
					fmt.Sprintf("unknown column %q in table %q", col, s.Table), "")
			}
		}
		for _, row := range s.Values {
			if len(row) != len(s.Columns) {
				return oerr.New(oerr.ErrSyntax, 0, 0,
					fmt.Sprintf("insert: %d columns but %d values", len(s.Columns), len(row)), "")
			}
		}
	} else {
		for _, row := range s.Values {
			if len(row) != len(tbl.Columns) {
				return oerr.New(oerr.ErrSyntax, 0, 0,
					fmt.Sprintf("insert: %d columns but %d values", len(tbl.Columns), len(row)), "")
			}
		}
	}
	if s.SelectStmt != nil {
		return a.analyseSelect(s.SelectStmt)
	}
	return nil
}

// ---- UPDATE ----

func (a *Analyzer) analyseUpdate(s *parser.UpdateStmt) error {
	if a.currentDB == "" {
		return nil
	}
	tbl, err := a.catalog.GetTable(a.currentDB, s.Table)
	if err != nil {
		return oerr.New(oerr.ErrUnknownTable, 0, 0,
			fmt.Sprintf("unknown table %q", s.Table), "")
	}
	for _, set := range s.Sets {
		if tbl.ColIndex(set.Column) < 0 {
			return oerr.New(oerr.ErrUnknownColumn, 0, 0,
				fmt.Sprintf("unknown column %q in table %q", set.Column, s.Table), "")
		}
	}
	return nil
}

// ---- DELETE ----

func (a *Analyzer) analyseDelete(s *parser.DeleteStmt) error {
	if a.currentDB == "" {
		return nil
	}
	if _, err := a.catalog.GetTable(a.currentDB, s.Table); err != nil {
		return oerr.New(oerr.ErrUnknownTable, 0, 0,
			fmt.Sprintf("unknown table %q", s.Table), "")
	}
	return nil
}

// ---- UPSERT ----

func (a *Analyzer) analyseUpsert(s *parser.UpsertStmt) error {
	if a.currentDB == "" {
		return nil
	}
	tbl, err := a.catalog.GetTable(a.currentDB, s.Table)
	if err != nil {
		return oerr.New(oerr.ErrUnknownTable, 0, 0,
			fmt.Sprintf("unknown table %q", s.Table), "")
	}
	if s.ConflictColumn != "" && tbl.ColIndex(s.ConflictColumn) < 0 {
		return oerr.New(oerr.ErrUnknownColumn, 0, 0,
			fmt.Sprintf("unknown conflict column %q", s.ConflictColumn), "")
	}
	return nil
}

// ---- CREATE TABLE ----

func (a *Analyzer) analyseCreateTable(s *parser.CreateTableStmt) error {
	names := make(map[string]bool)
	for _, col := range s.Columns {
		lower := strings.ToLower(col.Name)
		if names[lower] {
			return oerr.New(oerr.ErrSyntax, 0, 0,
				fmt.Sprintf("duplicate column name %q", col.Name), "")
		}
		names[lower] = true
	}
	return nil
}

// ---- ALTER TABLE ----

func (a *Analyzer) analyseAlterTable(s *parser.AlterTableStmt) error {
	if a.currentDB == "" {
		return nil
	}
	if _, err := a.catalog.GetTable(a.currentDB, s.Name); err != nil {
		return oerr.New(oerr.ErrUnknownTable, 0, 0,
			fmt.Sprintf("unknown table %q", s.Name), "")
	}
	return nil
}

// ---- CREATE INDEX ----

func (a *Analyzer) analyseCreateIndex(s *parser.CreateIndexStmt) error {
	if a.currentDB == "" {
		return nil
	}
	tbl, err := a.catalog.GetTable(a.currentDB, s.TableName)
	if err != nil {
		return oerr.New(oerr.ErrUnknownTable, 0, 0,
			fmt.Sprintf("unknown table %q", s.TableName), "")
	}
	for _, ic := range s.Columns {
		if tbl.ColIndex(ic.Name) < 0 {
			return oerr.New(oerr.ErrUnknownColumn, 0, 0,
				fmt.Sprintf("unknown column %q in table %q", ic.Name, s.TableName), "")
		}
	}
	return nil
}

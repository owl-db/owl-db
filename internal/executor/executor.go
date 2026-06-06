// Package executor walks a logical plan and produces a ResultSet.
package executor

import (
	"fmt"
	"math"
	"math/rand"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hemish/owldb/internal/auth"
	oerr "github.com/hemish/owldb/internal/errors"
	"github.com/hemish/owldb/internal/parser"
	"github.com/hemish/owldb/internal/planner"
	"github.com/hemish/owldb/internal/storage"
	"github.com/hemish/owldb/internal/txn"
	"github.com/hemish/owldb/internal/types"
)

// ResultSet holds the output of a query.
type ResultSet struct {
	Columns      []string
	Rows         [][]types.Value
	RowsAffected int64
	Timing       time.Duration
}

// ScalarFunc is the signature for built-in scalar functions.
type ScalarFunc func(args []types.Value) (types.Value, error)

// Executor walks a LogicalPlan tree and evaluates it.
type Executor struct {
	engine      storage.StorageEngine
	catalog     *storage.Catalog
	currentDB   string
	functions   map[string]ScalarFunc
	txnMgr      *txn.TxnManager
	lockMgr     *txn.LockManager
	currentTxn  *txn.Transaction
	userStore   *auth.UserStore
	currentUser string
	cteRefs     map[string]*ResultSet            // working sets for recursive CTE execution
	prepared    map[string]parser.Statement     // PREPARE name → statement
}

// New creates an Executor without transaction or auth support.
func New(engine storage.StorageEngine) *Executor {
	e := &Executor{
		engine:    engine,
		catalog:   engine.GetCatalog(),
		functions: make(map[string]ScalarFunc),
		prepared:  make(map[string]parser.Statement),
	}
	e.registerBuiltins()
	return e
}

// NewWithTxn creates an Executor with transaction and lock manager support.
func NewWithTxn(engine storage.StorageEngine, txnMgr *txn.TxnManager, lockMgr *txn.LockManager) *Executor {
	e := &Executor{
		engine:    engine,
		catalog:   engine.GetCatalog(),
		functions: make(map[string]ScalarFunc),
		txnMgr:    txnMgr,
		lockMgr:   lockMgr,
		prepared:  make(map[string]parser.Statement),
	}
	e.registerBuiltins()
	return e
}

// SetTxnManager sets the transaction manager on an existing Executor.
func (e *Executor) SetTxnManager(tm *txn.TxnManager) { e.txnMgr = tm }

// SetLockManager sets the lock manager on an existing Executor.
func (e *Executor) SetLockManager(lm *txn.LockManager) { e.lockMgr = lm }

// SetUserStore sets the user store and enables privilege checking.
func (e *Executor) SetUserStore(us *auth.UserStore) { e.userStore = us }

// SetUser sets the currently authenticated user for privilege checks.
func (e *Executor) SetUser(username string) { e.currentUser = username }

// txnID returns the current transaction ID, or 0 if no transaction is active.
func (e *Executor) txnID() uint64 {
	if e.currentTxn != nil {
		return e.currentTxn.ID
	}
	return 0
}

// checkPriv verifies the current user has a privilege on an object.
// Returns nil if no UserStore is configured (auth disabled).
func (e *Executor) checkPriv(object string, priv auth.Privilege) error {
	if e.userStore == nil {
		return nil
	}
	return e.userStore.CheckPrivilege(e.currentUser, object, priv)
}

// SetDatabase sets the active database.
func (e *Executor) SetDatabase(db string) { e.currentDB = db }

// GetDatabase returns the active database name.
func (e *Executor) GetDatabase() string { return e.currentDB }

// Execute runs a plan and returns a ResultSet.
func (e *Executor) Execute(plan planner.LogicalPlan) (*ResultSet, error) {
	start := time.Now()
	rs, err := e.execute(plan)
	if err != nil {
		return nil, err
	}
	rs.Timing = time.Since(start)
	return rs, nil
}

func (e *Executor) execute(plan planner.LogicalPlan) (*ResultSet, error) {
	switch p := plan.(type) {
	case *planner.DDLPlan:
		return e.executeDDL(p.Stmt)
	case *planner.UtilityPlan:
		return e.executeUtility(p.Stmt)
	case *planner.InsertPlan:
		return e.executeInsert(p)
	case *planner.UpdatePlan:
		return e.executeUpdate(p)
	case *planner.DeletePlan:
		return e.executeDelete(p)
	case *planner.UpsertPlan:
		return e.executeUpsert(p)
	case *planner.MergePlan:
		return e.executeMerge(p)
	case *planner.ProjectPlan:
		return e.executeProject(p)
	case *planner.AggregatePlan:
		return e.executeAggregate(p)
	case *planner.SortPlan:
		return e.executeSort(p)
	case *planner.LimitPlan:
		return e.executeLimit(p)
	case *planner.UnionPlan:
		return e.executeUnion(p)
	case *planner.SeqScanPlan:
		return e.executeSeqScan(p)
	case *planner.FilterPlan:
		return e.executeFilter(p)
	case *planner.JoinPlan:
		return e.executeJoin(p)
	case *planner.ExplainPlan:
		return e.executeExplain(p)
	case *planner.WindowPlan:
		return e.executeWindow(p)
	case *planner.CTEScanPlan:
		return e.executeCTEScan(p)
	case *planner.RecursiveCTEPlan:
		return e.executeRecursiveCTE(p)
	default:
		return nil, oerr.New(oerr.ErrInternal, 0, 0,
			fmt.Sprintf("unknown plan node type %T", plan), "")
	}
}

// ---- EXPLAIN ----

func (e *Executor) executeExplain(p *planner.ExplainPlan) (*ResultSet, error) {
	planText := planner.FormatPlan(p.Input)
	if p.Analyze {
		start := time.Now()
		_, err := e.execute(p.Input)
		elapsed := time.Since(start)
		if err != nil {
			planText += fmt.Sprintf("\nExecution error: %v", err)
		} else {
			planText += fmt.Sprintf("\nExecution time: %v", elapsed)
		}
	}
	return &ResultSet{
		Columns: []string{"QUERY PLAN"},
		Rows:    [][]types.Value{{types.StringValue(planText)}},
	}, nil
}

// ---- CTEs ----

func (e *Executor) executeCTEScan(p *planner.CTEScanPlan) (*ResultSet, error) {
	if e.cteRefs != nil {
		if rs, ok := e.cteRefs[p.Name]; ok {
			// Return a copy so the caller can't mutate the working set.
			cp := &ResultSet{
				Columns: rs.Columns,
				Rows:    make([][]types.Value, len(rs.Rows)),
			}
			copy(cp.Rows, rs.Rows)
			return cp, nil
		}
	}
	return nil, oerr.New(oerr.ErrInternal, 0, 0,
		fmt.Sprintf("CTE %q not found in execution context", p.Name), "")
}

func (e *Executor) executeRecursiveCTE(p *planner.RecursiveCTEPlan) (*ResultSet, error) {
	if e.cteRefs == nil {
		e.cteRefs = make(map[string]*ResultSet)
	}

	// Execute the base (non-recursive) part.
	base, err := e.execute(p.Base)
	if err != nil {
		return nil, err
	}
	result := base
	delta := base // the step sees only the rows from the previous iteration

	// Fixed-point iteration: each step sees only the previous delta, not all rows.
	for {
		e.cteRefs[p.Name] = delta
		next, err := e.execute(p.Step)
		if err != nil {
			return nil, err
		}
		if len(next.Rows) == 0 {
			break
		}
		// Normalise column names to match the base CTE columns so that subsequent
		// iterations can look up those columns by name (e.g. "v" not "?").
		if len(next.Columns) == len(base.Columns) {
			next.Columns = base.Columns
		}
		if p.All {
			result = mergeResultSets(result, next)
		} else {
			before := len(result.Rows)
			result = mergeResultSetsDedup(result, next)
			newRows := result.Rows[before:]
			if len(newRows) == 0 {
				break
			}
			next = &ResultSet{Columns: result.Columns, Rows: newRows}
		}
		delta = next
	}
	delete(e.cteRefs, p.Name)
	return result, nil
}

// mergeResultSets appends the rows of b into a new ResultSet (UNION ALL semantics).
func mergeResultSets(a, b *ResultSet) *ResultSet {
	out := &ResultSet{
		Columns: a.Columns,
		Rows:    make([][]types.Value, 0, len(a.Rows)+len(b.Rows)),
	}
	out.Rows = append(out.Rows, a.Rows...)
	out.Rows = append(out.Rows, b.Rows...)
	return out
}

// mergeResultSetsDedup appends rows from b that are not already in a (UNION semantics).
func mergeResultSetsDedup(a, b *ResultSet) *ResultSet {
	seen := make(map[string]struct{}, len(a.Rows))
	for _, row := range a.Rows {
		seen[cteRowKey(row)] = struct{}{}
	}
	out := &ResultSet{Columns: a.Columns, Rows: make([][]types.Value, len(a.Rows))}
	copy(out.Rows, a.Rows)
	for _, row := range b.Rows {
		k := cteRowKey(row)
		if _, dup := seen[k]; !dup {
			out.Rows = append(out.Rows, row)
			seen[k] = struct{}{}
		}
	}
	return out
}

func cteRowKey(row []types.Value) string {
	var b strings.Builder
	for i, v := range row {
		if i > 0 {
			b.WriteByte('|')
		}
		b.WriteString(v.String())
	}
	return b.String()
}

// ---- DDL ----

func (e *Executor) executeDDL(stmt parser.Statement) (*ResultSet, error) {
	switch s := stmt.(type) {
	case *parser.CreateDatabaseStmt:
		return e.execCreateDatabase(s)
	case *parser.DropDatabaseStmt:
		return e.execDropDatabase(s)
	case *parser.CreateTableStmt:
		return e.execCreateTable(s)
	case *parser.DropTableStmt:
		return e.execDropTable(s)
	case *parser.AlterTableStmt:
		return e.execAlterTable(s)
	case *parser.TruncateTableStmt:
		return e.execTruncateTable(s)
	case *parser.CreateIndexStmt:
		return e.execCreateIndex(s)
	case *parser.DropIndexStmt:
		return e.execDropIndex(s)
	case *parser.BeginStmt:
		return e.execBegin(s)
	case *parser.CommitStmt:
		return e.execCommit()
	case *parser.RollbackStmt:
		return e.execRollback(s)
	case *parser.SavepointStmt:
		return e.execSavepoint(s)
	case *parser.ReleaseStmt:
		return e.execRelease(s)
	case *parser.GrantStmt:
		return e.execGrant(s)
	case *parser.RevokeStmt:
		return e.execRevoke(s)
	case *parser.CreateUserStmt:
		if e.userStore == nil {
			return &ResultSet{}, nil
		}
		return &ResultSet{}, e.userStore.CreateUser(s.Name, s.Password)
	case *parser.DropUserStmt:
		if e.userStore == nil {
			return &ResultSet{}, nil
		}
		return &ResultSet{}, e.userStore.DropUser(s.Name)
	case *parser.AlterUserStmt:
		if e.userStore == nil {
			return &ResultSet{}, nil
		}
		return &ResultSet{}, e.userStore.UpdatePassword(s.Name, s.Password)
	case *parser.CreateViewStmt:
		return e.execCreateView(s)
	case *parser.DropViewStmt:
		return e.execDropView(s)
	case *parser.PrepareStmt:
		return e.execPrepare(s)
	case *parser.ExecuteStmt:
		return e.execExecuteStmt(s)
	case *parser.DeallocateStmt:
		return e.execDeallocate(s)
	default:
		return nil, oerr.New(oerr.ErrInternal, 0, 0,
			fmt.Sprintf("unknown DDL statement %T", stmt), "")
	}
}

func (e *Executor) execCreateView(s *parser.CreateViewStmt) (*ResultSet, error) {
	if e.currentDB == "" {
		return nil, oerr.New(oerr.ErrInternal, 0, 0, "no database selected", "")
	}
	_, err := e.catalog.GetView(e.currentDB, s.Name)
	if err == nil {
		// View already exists.
		if s.IfNotExists {
			return &ResultSet{}, nil
		}
		return nil, oerr.New(oerr.ErrInternal, 0, 0,
			fmt.Sprintf("view %q already exists", s.Name), "")
	}
	v := &storage.ViewDef{Name: s.Name, Definition: s.RawSQL}
	return &ResultSet{}, e.catalog.CreateView(e.currentDB, v)
}

func (e *Executor) execDropView(s *parser.DropViewStmt) (*ResultSet, error) {
	if e.currentDB == "" {
		return nil, oerr.New(oerr.ErrInternal, 0, 0, "no database selected", "")
	}
	err := e.catalog.DropView(e.currentDB, s.Name)
	if err != nil && s.IfExists {
		return &ResultSet{}, nil
	}
	return &ResultSet{}, err
}

// ---- Prepared statements ----

func (e *Executor) execPrepare(s *parser.PrepareStmt) (*ResultSet, error) {
	e.prepared[s.Name] = s.Query
	return &ResultSet{}, nil
}

func (e *Executor) execExecuteStmt(s *parser.ExecuteStmt) (*ResultSet, error) {
	stmt, ok := e.prepared[s.Name]
	if !ok {
		return nil, oerr.New(oerr.ErrInternal, 0, 0,
			fmt.Sprintf("prepared statement %q not found", s.Name), "")
	}
	// Evaluate parameter expressions.
	params := make([]types.Value, len(s.Params))
	for i, pe := range s.Params {
		v, err := e.evalExpr(pe, nil, nil)
		if err != nil {
			return nil, err
		}
		params[i] = v
	}
	// Substitute ? placeholders and re-plan + execute.
	substituted := substituteParams(stmt, params)
	pl, err := planner.New(e.catalog, e.currentDB).Plan(substituted)
	if err != nil {
		return nil, err
	}
	return e.execute(pl)
}

func (e *Executor) execDeallocate(s *parser.DeallocateStmt) (*ResultSet, error) {
	if _, ok := e.prepared[s.Name]; !ok {
		return nil, oerr.New(oerr.ErrInternal, 0, 0,
			fmt.Sprintf("prepared statement %q not found", s.Name), "")
	}
	delete(e.prepared, s.Name)
	return &ResultSet{}, nil
}

// substituteParams replaces all ParamExpr nodes in stmt with the supplied values.
func substituteParams(stmt parser.Statement, params []types.Value) parser.Statement {
	switch s := stmt.(type) {
	case *parser.SelectStmt:
		cp := *s
		cp.Where = subExpr(s.Where, params)
		return &cp
	case *parser.InsertStmt:
		cp := *s
		for i, row := range cp.Values {
			newRow := make([]parser.Expr, len(row))
			for j, e := range row {
				newRow[j] = subExpr(e, params)
			}
			cp.Values[i] = newRow
		}
		return &cp
	case *parser.UpdateStmt:
		cp := *s
		cp.Where = subExpr(s.Where, params)
		for i, set := range cp.Sets {
			cp.Sets[i] = parser.SetClause{Column: set.Column, Value: subExpr(set.Value, params)}
		}
		return &cp
	case *parser.DeleteStmt:
		cp := *s
		cp.Where = subExpr(s.Where, params)
		return &cp
	}
	return stmt
}

func subExpr(e parser.Expr, params []types.Value) parser.Expr {
	if e == nil {
		return nil
	}
	switch ex := e.(type) {
	case *parser.ParamExpr:
		if ex.Index >= 1 && ex.Index <= len(params) {
			return &parser.LiteralExpr{Value: params[ex.Index-1]}
		}
		return e
	case *parser.BinaryExpr:
		return &parser.BinaryExpr{Left: subExpr(ex.Left, params), Op: ex.Op, Right: subExpr(ex.Right, params)}
	case *parser.UnaryExpr:
		return &parser.UnaryExpr{Op: ex.Op, Expr: subExpr(ex.Expr, params)}
	case *parser.InExpr:
		newList := make([]parser.Expr, len(ex.List))
		for i, item := range ex.List {
			newList[i] = subExpr(item, params)
		}
		return &parser.InExpr{Expr: subExpr(ex.Expr, params), List: newList, IsNot: ex.IsNot}
	case *parser.BetweenExpr:
		return &parser.BetweenExpr{Expr: subExpr(ex.Expr, params), Low: subExpr(ex.Low, params), High: subExpr(ex.High, params), IsNot: ex.IsNot}
	}
	return e
}

func (e *Executor) execCreateDatabase(s *parser.CreateDatabaseStmt) (*ResultSet, error) {
	err := e.engine.CreateDatabase(s.Name)
	if err != nil && s.IfNotExists {
		return &ResultSet{}, nil
	}
	return &ResultSet{}, err
}

func (e *Executor) execDropDatabase(s *parser.DropDatabaseStmt) (*ResultSet, error) {
	err := e.engine.DropDatabase(s.Name)
	if err != nil && s.IfExists {
		return &ResultSet{}, nil
	}
	return &ResultSet{}, err
}

func (e *Executor) execCreateTable(s *parser.CreateTableStmt) (*ResultSet, error) {
	if e.currentDB == "" {
		return nil, oerr.New(oerr.ErrInternal, 0, 0, "no database selected", "")
	}
	// Check existence.
	if _, err := e.catalog.GetTable(e.currentDB, s.Name); err == nil {
		if s.IfNotExists {
			return &ResultSet{}, nil
		}
		return nil, oerr.New(oerr.ErrConstraintViolation, 0, 0,
			fmt.Sprintf("table %q already exists", s.Name), "")
	}

	cols := make([]storage.ColumnDef, len(s.Columns))
	for i, pc := range s.Columns {
		cols[i] = parserColToStorage(pc)
	}
	constraints := make([]storage.TableConstraint, len(s.Constraints))
	for i, tc := range s.Constraints {
		constraints[i] = parserConstraintToStorage(tc)
	}
	tbl := &storage.TableDef{
		Name:        s.Name,
		Columns:     cols,
		Constraints: constraints,
	}
	return &ResultSet{}, e.engine.CreateTable(e.currentDB, tbl)
}

func (e *Executor) execDropTable(s *parser.DropTableStmt) (*ResultSet, error) {
	if e.currentDB == "" {
		return nil, oerr.New(oerr.ErrInternal, 0, 0, "no database selected", "")
	}
	err := e.engine.DropTable(e.currentDB, s.Name)
	if err != nil && s.IfExists {
		return &ResultSet{}, nil
	}
	return &ResultSet{}, err
}

func (e *Executor) execAlterTable(s *parser.AlterTableStmt) (*ResultSet, error) {
	if e.currentDB == "" {
		return nil, oerr.New(oerr.ErrInternal, 0, 0, "no database selected", "")
	}
	tbl, err := e.catalog.GetTable(e.currentDB, s.Name)
	if err != nil {
		return nil, oerr.New(oerr.ErrTableNotFound, 0, 0,
			fmt.Sprintf("table %q not found", s.Name), "")
	}
	// Work on a copy.
	cols := make([]storage.ColumnDef, len(tbl.Columns))
	copy(cols, tbl.Columns)

	switch a := s.Action.(type) {
	case *parser.AlterAddColumn:
		for _, c := range cols {
			if strings.EqualFold(c.Name, a.Col.Name) {
				return nil, oerr.New(oerr.ErrConstraintViolation, 0, 0,
					fmt.Sprintf("column %q already exists", a.Col.Name), "")
			}
		}
		cols = append(cols, parserColToStorage(a.Col))

	case *parser.AlterDropColumn:
		idx := -1
		for i, c := range cols {
			if strings.EqualFold(c.Name, a.Name) {
				idx = i
				break
			}
		}
		if idx < 0 {
			return nil, oerr.New(oerr.ErrUnknownColumn, 0, 0,
				fmt.Sprintf("column %q not found in table %q", a.Name, s.Name), "")
		}
		cols = append(cols[:idx], cols[idx+1:]...)

	case *parser.AlterRenameColumn:
		found := false
		for i, c := range cols {
			if strings.EqualFold(c.Name, a.OldName) {
				cols[i].Name = a.NewName
				found = true
				break
			}
		}
		if !found {
			return nil, oerr.New(oerr.ErrUnknownColumn, 0, 0,
				fmt.Sprintf("column %q not found", a.OldName), "")
		}

	case *parser.AlterRenameTable:
		if err := e.catalog.RenameTable(e.currentDB, s.Name, a.NewName); err != nil {
			return nil, err
		}
		return &ResultSet{}, nil

	case *parser.AlterColumnType:
		for i, c := range cols {
			if strings.EqualFold(c.Name, a.Column) {
				cols[i].TypeSpec = storage.DataTypeSpec{
					Type:      a.TypeSpec.Type,
					Length:    a.TypeSpec.Length,
					Precision: a.TypeSpec.Precision,
					Scale:     a.TypeSpec.Scale,
				}
				break
			}
		}

	case *parser.AlterSetDefault:
		for i, c := range cols {
			if strings.EqualFold(c.Name, a.Column) {
				if a.Default != nil {
					v, err := e.evalExpr(a.Default, nil, nil)
					if err != nil {
						return nil, err
					}
					cols[i].DefaultVal = &v
				}
				break
			}
		}

	case *parser.AlterDropDefault:
		for i, c := range cols {
			if strings.EqualFold(c.Name, a.Column) {
				cols[i].DefaultVal = nil
				break
			}
		}

	case *parser.AlterSetNotNull:
		for i, c := range cols {
			if strings.EqualFold(c.Name, a.Column) {
				cols[i].NotNull = true
				break
			}
		}

	case *parser.AlterDropNotNull:
		for i, c := range cols {
			if strings.EqualFold(c.Name, a.Column) {
				cols[i].NotNull = false
				break
			}
		}

	case *parser.AlterAddConstraint:
		tbl.Constraints = append(tbl.Constraints, parserConstraintToStorage(a.Constraint))

	case *parser.AlterDropConstraint:
		newConstraints := tbl.Constraints[:0]
		for _, c := range tbl.Constraints {
			if c.Name != a.Name {
				newConstraints = append(newConstraints, c)
			}
		}
		tbl.Constraints = newConstraints
	}

	tbl.Columns = cols
	return &ResultSet{}, e.catalog.UpdateTable(e.currentDB, tbl)
}

func (e *Executor) execTruncateTable(s *parser.TruncateTableStmt) (*ResultSet, error) {
	if e.currentDB == "" {
		return nil, oerr.New(oerr.ErrInternal, 0, 0, "no database selected", "")
	}
	if err := e.engine.TruncateTable(e.currentDB, s.Name); err != nil {
		return nil, err
	}
	if s.RestartIdentity {
		tbl, err := e.catalog.GetTable(e.currentDB, s.Name)
		if err == nil {
			for _, col := range tbl.Columns {
				if col.AutoIncr {
					_ = e.catalog.ResetSeq(e.currentDB, s.Name, col.Name)
				}
			}
		}
	}
	return &ResultSet{}, nil
}

func (e *Executor) execCreateIndex(s *parser.CreateIndexStmt) (*ResultSet, error) {
	if e.currentDB == "" {
		return nil, oerr.New(oerr.ErrInternal, 0, 0, "no database selected", "")
	}
	cols := make([]string, len(s.Columns))
	for i, ic := range s.Columns {
		cols[i] = ic.Name
	}
	idx := storage.IndexDef{
		Name:      s.Name,
		TableName: s.TableName,
		Columns:   cols,
		Unique:    s.Unique,
	}
	err := e.engine.CreateIndex(e.currentDB, s.TableName, idx)
	if err != nil && s.IfNotExists {
		return &ResultSet{}, nil
	}
	return &ResultSet{}, err
}

func (e *Executor) execDropIndex(s *parser.DropIndexStmt) (*ResultSet, error) {
	if e.currentDB == "" {
		return nil, oerr.New(oerr.ErrInternal, 0, 0, "no database selected", "")
	}
	tableName := s.TableName
	if tableName == "" {
		// Try to find the table from catalog indexes.
		dbs := e.catalog.ListDatabases()
		for _, db := range dbs {
			if db == e.currentDB {
				tables := e.catalog.ListTables(e.currentDB)
				for _, tblName := range tables {
					tbl, err := e.catalog.GetTable(e.currentDB, tblName)
					if err != nil {
						continue
					}
					for _, idx := range tbl.Indexes {
						if idx.Name == s.Name {
							tableName = tblName
							break
						}
					}
					if tableName != "" {
						break
					}
				}
			}
		}
	}
	if tableName == "" {
		if s.IfExists {
			return &ResultSet{}, nil
		}
		return nil, oerr.New(oerr.ErrTableNotFound, 0, 0,
			fmt.Sprintf("index %q not found", s.Name), "")
	}
	err := e.engine.DropIndexFiles(e.currentDB, tableName, s.Name)
	if err != nil && s.IfExists {
		return &ResultSet{}, nil
	}
	return &ResultSet{}, err
}

// ---- TCL helpers ----

func (e *Executor) execBegin(s *parser.BeginStmt) (*ResultSet, error) {
	if e.currentTxn != nil {
		return nil, oerr.New(oerr.ErrInternal, 0, 0, "there is already a transaction in progress", "")
	}
	if e.txnMgr == nil {
		return &ResultSet{}, nil
	}
	iso := parseIsolation(s.Isolation)
	t, err := e.txnMgr.Begin(iso)
	if err != nil {
		return nil, err
	}
	e.currentTxn = t
	return &ResultSet{}, nil
}

func (e *Executor) execCommit() (*ResultSet, error) {
	if e.currentTxn == nil || e.txnMgr == nil {
		return &ResultSet{}, nil
	}
	if err := e.txnMgr.Commit(e.currentTxn); err != nil {
		return nil, err
	}
	e.currentTxn = nil
	return &ResultSet{}, nil
}

func (e *Executor) execRollback(s *parser.RollbackStmt) (*ResultSet, error) {
	if e.currentTxn == nil || e.txnMgr == nil {
		return &ResultSet{}, nil
	}
	if s.Savepoint != "" {
		return &ResultSet{}, e.txnMgr.RollbackTo(e.currentTxn, s.Savepoint)
	}
	if err := e.txnMgr.Rollback(e.currentTxn); err != nil {
		return nil, err
	}
	e.currentTxn = nil
	return &ResultSet{}, nil
}

func (e *Executor) execSavepoint(s *parser.SavepointStmt) (*ResultSet, error) {
	if e.currentTxn == nil || e.txnMgr == nil {
		return &ResultSet{}, nil
	}
	return &ResultSet{}, e.txnMgr.Savepoint(e.currentTxn, s.Name)
}

func (e *Executor) execRelease(s *parser.ReleaseStmt) (*ResultSet, error) {
	if e.currentTxn == nil || e.txnMgr == nil {
		return &ResultSet{}, nil
	}
	return &ResultSet{}, e.txnMgr.Release(e.currentTxn, s.Name)
}

// parseIsolation converts the isolation string from a BeginStmt to an IsolationLevel.
func parseIsolation(s string) txn.IsolationLevel {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "READ UNCOMMITTED":
		return txn.ReadUncommitted
	case "REPEATABLE READ":
		return txn.RepeatableRead
	case "SERIALIZABLE":
		return txn.Serializable
	default:
		return txn.ReadCommitted
	}
}

// ---- DCL helpers ----

func (e *Executor) execGrant(s *parser.GrantStmt) (*ResultSet, error) {
	if e.userStore == nil {
		return &ResultSet{}, nil
	}
	var privs []auth.Privilege
	for _, p := range s.Privileges {
		if priv, ok := auth.ParsePrivilege(p); ok {
			privs = append(privs, priv)
		}
	}
	if err := e.userStore.Grant(s.To, s.Object, privs, s.WithGrant); err != nil {
		return nil, err
	}
	return &ResultSet{}, nil
}

func (e *Executor) execRevoke(s *parser.RevokeStmt) (*ResultSet, error) {
	if e.userStore == nil {
		return &ResultSet{}, nil
	}
	var privs []auth.Privilege
	for _, p := range s.Privileges {
		if priv, ok := auth.ParsePrivilege(p); ok {
			privs = append(privs, priv)
		}
	}
	if err := e.userStore.Revoke(s.From, s.Object, privs); err != nil {
		return nil, err
	}
	return &ResultSet{}, nil
}

// ---- Utility ----

func (e *Executor) executeUtility(stmt parser.Statement) (*ResultSet, error) {
	switch s := stmt.(type) {
	case *parser.UseStmt:
		if _, err := e.catalog.GetDatabase(s.Database); err != nil {
			return nil, oerr.New(oerr.ErrDatabaseNotFound, 0, 0,
				fmt.Sprintf("database %q not found", s.Database), "")
		}
		e.currentDB = s.Database
		return &ResultSet{}, nil

	case *parser.ShowStmt:
		return e.execShow(s)

	case *parser.DescribeStmt:
		return e.execDescribe(s)

	case *parser.PrintStmt:
		v, err := e.evalExpr(s.Message, nil, nil)
		if err != nil {
			return nil, err
		}
		return &ResultSet{
			Columns: []string{"message"},
			Rows:    [][]types.Value{{v}},
		}, nil

	case *parser.VacuumStmt:
		return e.execVacuum(s)
	}
	return &ResultSet{}, nil
}

func (e *Executor) execVacuum(s *parser.VacuumStmt) (*ResultSet, error) {
	if e.currentDB == "" {
		return nil, oerr.New(oerr.ErrInternal, 0, 0, "no database selected", "")
	}

	tables := []string{s.Table}
	if s.Table == "" {
		tables = e.catalog.ListTables(e.currentDB)
	}

	if !s.Verbose {
		for _, t := range tables {
			if err := e.engine.VacuumTable(e.currentDB, t); err != nil {
				return nil, err
			}
		}
		return &ResultSet{}, nil
	}

	// VERBOSE: collect before/after counts and return a result set.
	rs := &ResultSet{
		Columns: []string{"table", "rows_before", "rows_after"},
	}
	for _, t := range tables {
		var before int64
		_ = e.engine.Scan(e.currentDB, t, func(_ storage.RowPointer, _ []types.Value) error {
			before++
			return nil
		})
		if err := e.engine.VacuumTable(e.currentDB, t); err != nil {
			return nil, err
		}
		var after int64
		_ = e.engine.Scan(e.currentDB, t, func(_ storage.RowPointer, _ []types.Value) error {
			after++
			return nil
		})
		rs.Rows = append(rs.Rows, []types.Value{
			{Kind: types.KindString, StrVal: t},
			{Kind: types.KindInt, IntVal: before},
			{Kind: types.KindInt, IntVal: after},
		})
	}
	return rs, nil
}

func (e *Executor) execShow(s *parser.ShowStmt) (*ResultSet, error) {
	switch strings.ToUpper(s.What) {
	case "DATABASES":
		dbs := e.catalog.ListDatabases()
		rows := make([][]types.Value, len(dbs))
		for i, db := range dbs {
			rows[i] = []types.Value{types.StringValue(db)}
		}
		return &ResultSet{Columns: []string{"Database"}, Rows: rows}, nil

	case "TABLES":
		if e.currentDB == "" {
			return nil, oerr.New(oerr.ErrInternal, 0, 0, "no database selected", "")
		}
		tables := e.catalog.ListTables(e.currentDB)
		rows := make([][]types.Value, len(tables))
		for i, t := range tables {
			rows[i] = []types.Value{types.StringValue(t)}
		}
		return &ResultSet{Columns: []string{"Tables_in_" + e.currentDB}, Rows: rows}, nil

	case "INDEXES":
		if e.currentDB == "" {
			return nil, oerr.New(oerr.ErrInternal, 0, 0, "no database selected", "")
		}
		tables := e.catalog.ListTables(e.currentDB)
		var rows [][]types.Value
		for _, tblName := range tables {
			tbl, err := e.catalog.GetTable(e.currentDB, tblName)
			if err != nil {
				continue
			}
			for _, idx := range tbl.Indexes {
				rows = append(rows, []types.Value{
					types.StringValue(tblName),
					types.StringValue(idx.Name),
					types.BoolValue(idx.Unique),
					types.StringValue(strings.Join(idx.Columns, ",")),
				})
			}
		}
		return &ResultSet{Columns: []string{"Table", "Index", "Unique", "Columns"}, Rows: rows}, nil

	case "VIEWS":
		if e.currentDB == "" {
			return nil, oerr.New(oerr.ErrInternal, 0, 0, "no database selected", "")
		}
		views := e.catalog.ListViews(e.currentDB)
		rows := make([][]types.Value, len(views))
		for i, v := range views {
			rows[i] = []types.Value{types.StringValue(v)}
		}
		return &ResultSet{Columns: []string{"Views_in_" + e.currentDB}, Rows: rows}, nil
	}
	return &ResultSet{}, nil
}

func (e *Executor) execDescribe(s *parser.DescribeStmt) (*ResultSet, error) {
	if e.currentDB == "" {
		return nil, oerr.New(oerr.ErrInternal, 0, 0, "no database selected", "")
	}
	tbl, err := e.catalog.GetTable(e.currentDB, s.Table)
	if err != nil {
		return nil, oerr.New(oerr.ErrTableNotFound, 0, 0,
			fmt.Sprintf("table %q not found", s.Table), "")
	}
	rows := make([][]types.Value, len(tbl.Columns))
	for i, col := range tbl.Columns {
		nullable := "YES"
		if col.NotNull {
			nullable = "NO"
		}
		key := ""
		if col.PrimaryKey {
			key = "PRI"
		} else if col.Unique {
			key = "UNI"
		}
		extra := ""
		if col.AutoIncr {
			extra = "auto_increment"
		}
		rows[i] = []types.Value{
			types.StringValue(col.Name),
			types.StringValue(types.DataTypeName(col.TypeSpec.Type)),
			types.StringValue(nullable),
			types.StringValue(key),
			types.StringValue(extra),
		}
	}
	return &ResultSet{
		Columns: []string{"Field", "Type", "Null", "Key", "Extra"},
		Rows:    rows,
	}, nil
}

// ---- Scan ----

// row represents a single row with its column name mapping.
type row struct {
	cols []string
	vals []types.Value
}

func (e *Executor) executeSeqScan(p *planner.SeqScanPlan) (*ResultSet, error) {
	if p.DB == "" {
		return nil, oerr.New(oerr.ErrInternal, 0, 0, "no database selected", "")
	}
	if err := e.checkPriv(p.Table, auth.PrivSelect); err != nil {
		return nil, err
	}
	if e.lockMgr != nil && e.currentTxn != nil {
		if err := e.lockMgr.AcquireTableLock(e.currentTxn.ID, p.Table, txn.LockShare); err != nil {
			return nil, err
		}
	}
	tbl, err := e.catalog.GetTable(p.DB, p.Table)
	if err != nil {
		return nil, oerr.New(oerr.ErrTableNotFound, 0, 0,
			fmt.Sprintf("table %q not found", p.Table), "")
	}
	cols := make([]string, len(tbl.Columns))
	for i, c := range tbl.Columns {
		alias := p.Alias
		if alias == "" {
			alias = p.Table
		}
		cols[i] = alias + "." + c.Name
	}

	var rows [][]types.Value
	err = e.engine.Scan(p.DB, p.Table, func(_ storage.RowPointer, vals []types.Value) error {
		r := make([]types.Value, len(vals))
		copy(r, vals)
		rows = append(rows, r)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &ResultSet{Columns: cols, Rows: rows}, nil
}

// ---- Filter ----

func (e *Executor) executeFilter(p *planner.FilterPlan) (*ResultSet, error) {
	inner, err := e.execute(p.Input)
	if err != nil {
		return nil, err
	}
	var filtered [][]types.Value
	for _, r := range inner.Rows {
		rowMap := makeRowMap(inner.Columns, r)
		v, err := e.evalExpr(p.Condition, rowMap, inner.Columns)
		if err != nil {
			return nil, err
		}
		if isTruthy(v) {
			filtered = append(filtered, r)
		}
	}
	inner.Rows = filtered
	return inner, nil
}

// ---- Project ----

func (e *Executor) executeProject(p *planner.ProjectPlan) (*ResultSet, error) {
	var inner *ResultSet
	if p.Input != nil {
		var err error
		inner, err = e.execute(p.Input)
		if err != nil {
			return nil, err
		}
	} else {
		inner = &ResultSet{}
	}

	// Expand SELECT *.
	exprs := expandStar(p.Exprs, inner.Columns)

	outCols := make([]string, len(exprs))
	for i, se := range exprs {
		if se.Alias != "" {
			outCols[i] = se.Alias
		} else {
			outCols[i] = exprName(se.Expr)
		}
	}

	// If no rows (e.g. SELECT without FROM), produce one row.
	srcRows := inner.Rows
	if len(srcRows) == 0 && p.Input == nil {
		srcRows = [][]types.Value{nil}
	}

	var rows [][]types.Value
	seen := make(map[string]bool)
	for _, r := range srcRows {
		rowMap := makeRowMap(inner.Columns, r)
		outRow := make([]types.Value, len(exprs))
		for i, se := range exprs {
			v, err := e.evalExpr(se.Expr, rowMap, inner.Columns)
			if err != nil {
				return nil, err
			}
			outRow[i] = v
		}
		if p.Distinct {
			key := rowKey(outRow)
			if seen[key] {
				continue
			}
			seen[key] = true
		}
		rows = append(rows, outRow)
	}
	return &ResultSet{Columns: outCols, Rows: rows}, nil
}

// ---- Aggregate ----

func (e *Executor) executeAggregate(p *planner.AggregatePlan) (*ResultSet, error) {
	var inner *ResultSet
	if p.Input != nil {
		var err error
		inner, err = e.execute(p.Input)
		if err != nil {
			return nil, err
		}
	} else {
		inner = &ResultSet{}
	}
	return executeAggregate(e, p, inner)
}

// ---- Sort ----

func (e *Executor) executeSort(p *planner.SortPlan) (*ResultSet, error) {
	inner, err := e.execute(p.Input)
	if err != nil {
		return nil, err
	}
	if len(inner.Rows) == 0 {
		return inner, nil
	}
	rows := inner.Rows
	sort.SliceStable(rows, func(i, j int) bool {
		for _, ob := range p.OrderBy {
			rm_i := makeRowMap(inner.Columns, rows[i])
			rm_j := makeRowMap(inner.Columns, rows[j])
			vi, _ := e.evalExpr(ob.Expr, rm_i, inner.Columns)
			vj, _ := e.evalExpr(ob.Expr, rm_j, inner.Columns)
			cmp, err := vi.Compare(vj)
			if err != nil || cmp == 0 {
				continue
			}
			if ob.Desc {
				return cmp > 0
			}
			return cmp < 0
		}
		return false
	})
	inner.Rows = rows
	return inner, nil
}

// ---- Limit ----

func (e *Executor) executeLimit(p *planner.LimitPlan) (*ResultSet, error) {
	inner, err := e.execute(p.Input)
	if err != nil {
		return nil, err
	}
	offset := 0
	if p.Offset != nil {
		v, err := e.evalExpr(p.Offset, nil, nil)
		if err != nil {
			return nil, err
		}
		offset = int(v.IntVal)
	}
	limit := len(inner.Rows)
	if p.Limit != nil {
		v, err := e.evalExpr(p.Limit, nil, nil)
		if err != nil {
			return nil, err
		}
		limit = int(v.IntVal)
	}
	rows := inner.Rows
	if offset >= len(rows) {
		rows = nil
	} else {
		rows = rows[offset:]
		if limit < len(rows) {
			rows = rows[:limit]
		}
	}
	inner.Rows = rows
	return inner, nil
}

// ---- Union / Intersect / Except ----

func (e *Executor) executeUnion(p *planner.UnionPlan) (*ResultSet, error) {
	left, err := e.execute(p.Left)
	if err != nil {
		return nil, err
	}
	right, err := e.execute(p.Right)
	if err != nil {
		return nil, err
	}

	switch strings.ToUpper(p.Op) {
	case "UNION":
		if p.All {
			left.Rows = append(left.Rows, right.Rows...)
			return left, nil
		}
		seen := make(map[string]bool)
		var result [][]types.Value
		for _, r := range left.Rows {
			k := rowKey(r)
			if !seen[k] {
				seen[k] = true
				result = append(result, r)
			}
		}
		for _, r := range right.Rows {
			k := rowKey(r)
			if !seen[k] {
				seen[k] = true
				result = append(result, r)
			}
		}
		left.Rows = result
		return left, nil

	case "INTERSECT":
		seen := make(map[string]bool)
		for _, r := range left.Rows {
			seen[rowKey(r)] = true
		}
		var result [][]types.Value
		for _, r := range right.Rows {
			if seen[rowKey(r)] {
				result = append(result, r)
			}
		}
		left.Rows = result
		return left, nil

	case "EXCEPT":
		remove := make(map[string]bool)
		for _, r := range right.Rows {
			remove[rowKey(r)] = true
		}
		var result [][]types.Value
		for _, r := range left.Rows {
			if !remove[rowKey(r)] {
				result = append(result, r)
			}
		}
		left.Rows = result
		return left, nil
	}
	return left, nil
}

// ---- Join ----

func (e *Executor) executeJoin(p *planner.JoinPlan) (*ResultSet, error) {
	return executeJoin(e, p)
}

// ---- INSERT ----

func (e *Executor) executeInsert(p *planner.InsertPlan) (*ResultSet, error) {
	if p.DB == "" {
		return nil, oerr.New(oerr.ErrInternal, 0, 0, "no database selected", "")
	}
	if err := e.checkPriv(p.Table, auth.PrivInsert); err != nil {
		return nil, err
	}
	if e.lockMgr != nil && e.txnMgr != nil && e.currentTxn != nil {
		if err := e.lockMgr.AcquireTableLock(e.currentTxn.ID, p.Table, txn.LockExclusive); err != nil {
			return nil, err
		}
	}
	tbl, err := e.catalog.GetTable(p.DB, p.Table)
	if err != nil {
		return nil, oerr.New(oerr.ErrTableNotFound, 0, 0,
			fmt.Sprintf("table %q not found", p.Table), "")
	}

	var rowsToInsert [][]types.Value

	if p.From != nil {
		// INSERT ... SELECT
		src, err := e.execute(p.From)
		if err != nil {
			return nil, err
		}
		for _, srcRow := range src.Rows {
			vals, err := e.buildInsertRow(tbl, p.Columns, srcRow)
			if err != nil {
				return nil, err
			}
			rowsToInsert = append(rowsToInsert, vals)
		}
	} else {
		for _, exprRow := range p.Values {
			evaluated := make([]types.Value, len(exprRow))
			for i, expr := range exprRow {
				v, err := e.evalExpr(expr, nil, nil)
				if err != nil {
					return nil, err
				}
				evaluated[i] = v
			}
			vals, err := e.buildInsertRow(tbl, p.Columns, evaluated)
			if err != nil {
				return nil, err
			}
			rowsToInsert = append(rowsToInsert, vals)
		}
	}

	var count int64
	for _, vals := range rowsToInsert {
		if err := e.checkConstraints(tbl, vals, storage.RowPointer{}, false); err != nil {
			return nil, err
		}
		if _, err := e.engine.Insert(p.DB, p.Table, vals); err != nil {
			return nil, err
		}
		count++
	}
	if len(p.Returning) > 0 {
		colNames := make([]string, len(tbl.Columns))
		for i, c := range tbl.Columns {
			colNames[i] = c.Name
		}
		return e.evalReturning(p.Returning, colNames, rowsToInsert)
	}
	return &ResultSet{RowsAffected: count}, nil
}

// buildInsertRow fills in defaults and auto-increment, mapping user columns → table columns.
func (e *Executor) buildInsertRow(tbl *storage.TableDef, userCols []string, userVals []types.Value) ([]types.Value, error) {
	result := make([]types.Value, len(tbl.Columns))
	for i := range result {
		result[i] = types.NullValue()
	}

	if len(userCols) == 0 {
		// All columns provided in order.
		copy(result, userVals)
	} else {
		for j, colName := range userCols {
			idx := tbl.ColIndex(colName)
			if idx < 0 {
				return nil, oerr.New(oerr.ErrUnknownColumn, 0, 0,
					fmt.Sprintf("unknown column %q", colName), "")
			}
			if j < len(userVals) {
				result[idx] = userVals[j]
			}
		}
	}

	// Apply defaults and auto-increment.
	for i, col := range tbl.Columns {
		if !result[i].IsNull {
			continue
		}
		if col.AutoIncr {
			seq, err := e.catalog.NextSeqVal(e.currentDB, tbl.Name, col.Name)
			if err != nil {
				return nil, err
			}
			result[i] = types.IntValue(seq)
		} else if col.DefaultVal != nil {
			result[i] = *col.DefaultVal
		}
	}
	return result, nil
}

// evalReturning evaluates a RETURNING clause against a set of rows, returning a ResultSet.
func (e *Executor) evalReturning(returning []parser.SelectExpr, colNames []string, rows [][]types.Value) (*ResultSet, error) {
	expanded := expandStar(returning, colNames)
	outCols := make([]string, len(expanded))
	for i, se := range expanded {
		if se.Alias != "" {
			outCols[i] = se.Alias
		} else {
			outCols[i] = exprName(se.Expr)
		}
	}
	var outRows [][]types.Value
	for _, r := range rows {
		rowMap := makeRowMap(colNames, r)
		outRow := make([]types.Value, len(expanded))
		for i, se := range expanded {
			v, err := e.evalExpr(se.Expr, rowMap, colNames)
			if err != nil {
				return nil, err
			}
			outRow[i] = v
		}
		outRows = append(outRows, outRow)
	}
	return &ResultSet{Columns: outCols, Rows: outRows, RowsAffected: int64(len(rows))}, nil
}

// ---- UPDATE ----

func (e *Executor) executeUpdate(p *planner.UpdatePlan) (*ResultSet, error) {
	if p.DB == "" {
		return nil, oerr.New(oerr.ErrInternal, 0, 0, "no database selected", "")
	}
	if err := e.checkPriv(p.Table, auth.PrivUpdate); err != nil {
		return nil, err
	}
	if e.lockMgr != nil && e.txnMgr != nil && e.currentTxn != nil {
		if err := e.lockMgr.AcquireTableLock(e.currentTxn.ID, p.Table, txn.LockExclusive); err != nil {
			return nil, err
		}
	}
	tbl, err := e.catalog.GetTable(p.DB, p.Table)
	if err != nil {
		return nil, oerr.New(oerr.ErrTableNotFound, 0, 0,
			fmt.Sprintf("table %q not found", p.Table), "")
	}

	// Collect matching rows with their pointers.
	type matchedRow struct {
		ptr  storage.RowPointer
		vals []types.Value
		cols []string
	}
	var matched []matchedRow

	// We need pointers so we scan the heap directly.
	scanCols := make([]string, len(tbl.Columns))
	alias := p.Alias
	if alias == "" {
		alias = p.Table
	}
	for i, c := range tbl.Columns {
		scanCols[i] = alias + "." + c.Name
	}

	err = e.engine.Scan(p.DB, p.Table, func(ptr storage.RowPointer, vals []types.Value) error {
		rowMap := makeRowMap(scanCols, vals)
		// Apply filter from plan (the FilterPlan wraps SeqScan, but we handle it here inline).
		if filter, ok := p.Input.(*planner.FilterPlan); ok {
			v, err := e.evalExpr(filter.Condition, rowMap, scanCols)
			if err != nil {
				return err
			}
			if !isTruthy(v) {
				return nil
			}
		}
		cp := make([]types.Value, len(vals))
		copy(cp, vals)
		matched = append(matched, matchedRow{ptr: ptr, vals: cp, cols: scanCols})
		return nil
	})
	if err != nil {
		return nil, err
	}

	var count int64
	var updatedRows [][]types.Value
	for _, m := range matched {
		newVals := make([]types.Value, len(m.vals))
		copy(newVals, m.vals)
		rowMap := makeRowMap(m.cols, m.vals)

		for _, set := range p.Sets {
			idx := tbl.ColIndex(set.Column)
			if idx < 0 {
				return nil, oerr.New(oerr.ErrUnknownColumn, 0, 0,
					fmt.Sprintf("unknown column %q", set.Column), "")
			}
			v, err := e.evalExpr(set.Value, rowMap, m.cols)
			if err != nil {
				return nil, err
			}
			newVals[idx] = v
		}
		if err := e.checkConstraints(tbl, newVals, m.ptr, true); err != nil {
			return nil, err
		}
		if err := e.engine.UpdateRow(p.DB, p.Table, m.ptr, newVals); err != nil {
			return nil, err
		}
		count++
		if len(p.Returning) > 0 {
			updatedRows = append(updatedRows, newVals)
		}
	}
	if len(p.Returning) > 0 {
		colNames := make([]string, len(tbl.Columns))
		for i, c := range tbl.Columns {
			colNames[i] = c.Name
		}
		return e.evalReturning(p.Returning, colNames, updatedRows)
	}
	return &ResultSet{RowsAffected: count}, nil
}

// ---- DELETE ----

func (e *Executor) executeDelete(p *planner.DeletePlan) (*ResultSet, error) {
	if p.DB == "" {
		return nil, oerr.New(oerr.ErrInternal, 0, 0, "no database selected", "")
	}
	if err := e.checkPriv(p.Table, auth.PrivDelete); err != nil {
		return nil, err
	}
	if e.lockMgr != nil && e.txnMgr != nil && e.currentTxn != nil {
		if err := e.lockMgr.AcquireTableLock(e.currentTxn.ID, p.Table, txn.LockExclusive); err != nil {
			return nil, err
		}
	}
	tbl, err := e.catalog.GetTable(p.DB, p.Table)
	if err != nil {
		return nil, oerr.New(oerr.ErrTableNotFound, 0, 0,
			fmt.Sprintf("table %q not found", p.Table), "")
	}
	alias := p.Alias
	if alias == "" {
		alias = p.Table
	}
	scanCols := make([]string, len(tbl.Columns))
	for i, c := range tbl.Columns {
		scanCols[i] = alias + "." + c.Name
	}

	type deleteCandidate struct {
		ptr  storage.RowPointer
		vals []types.Value
	}
	var toDelete []deleteCandidate
	err = e.engine.Scan(p.DB, p.Table, func(ptr storage.RowPointer, vals []types.Value) error {
		if filter, ok := p.Input.(*planner.FilterPlan); ok {
			rowMap := makeRowMap(scanCols, vals)
			v, err := e.evalExpr(filter.Condition, rowMap, scanCols)
			if err != nil {
				return err
			}
			if !isTruthy(v) {
				return nil
			}
		}
		cp := make([]types.Value, len(vals))
		copy(cp, vals)
		toDelete = append(toDelete, deleteCandidate{ptr: ptr, vals: cp})
		return nil
	})
	if err != nil {
		return nil, err
	}
	ptrs := make([]storage.RowPointer, len(toDelete))
	for i, c := range toDelete {
		ptrs[i] = c.ptr
	}
	// Check FK children (RESTRICT / NO ACTION) before deleting.
	if len(ptrs) > 0 {
		if err := e.checkFKChildren(p.DB, p.Table, ptrs, tbl); err != nil {
			return nil, err
		}
	}
	for _, c := range toDelete {
		if err := e.engine.Delete(p.DB, p.Table, c.ptr); err != nil {
			return nil, err
		}
	}
	if len(p.Returning) > 0 {
		colNames := make([]string, len(tbl.Columns))
		for i, col := range tbl.Columns {
			colNames[i] = col.Name
		}
		deletedRows := make([][]types.Value, len(toDelete))
		for i, c := range toDelete {
			deletedRows[i] = c.vals
		}
		return e.evalReturning(p.Returning, colNames, deletedRows)
	}
	return &ResultSet{RowsAffected: int64(len(toDelete))}, nil
}

// checkFKChildren verifies that no child rows (via RESTRICT FK) reference the rows being deleted.
func (e *Executor) checkFKChildren(dbName, tableName string, ptrs []storage.RowPointer, tbl *storage.TableDef) error {
	// Collect PK values of rows being deleted.
	type pkEntry struct {
		colIdx int
		vals   []types.Value
	}
	var deletedVals [][]types.Value
	for _, ptr := range ptrs {
		var rowVals []types.Value
		_ = e.engine.Scan(dbName, tableName, func(p storage.RowPointer, vals []types.Value) error {
			if p == ptr {
				rowVals = vals
				return fmt.Errorf("stop")
			}
			return nil
		})
		if rowVals != nil {
			deletedVals = append(deletedVals, rowVals)
		}
	}
	if len(deletedVals) == 0 {
		return nil
	}

	// Scan all other tables for FK columns referencing this table.
	tables := e.catalog.ListTables(dbName)
	for _, otherName := range tables {
		if strings.EqualFold(otherName, tableName) {
			continue
		}
		otherTbl, err := e.catalog.GetTable(dbName, otherName)
		if err != nil {
			continue
		}
		for _, col := range otherTbl.Columns {
			if col.References == nil {
				continue
			}
			if !strings.EqualFold(col.References.Table, tableName) {
				continue
			}
			action := col.References.OnDelete
			if action != storage.FKRestrict && action != storage.FKNoAction {
				continue
			}
			refColIdx := tbl.ColIndex(col.References.Column)
			if refColIdx < 0 {
				continue
			}
			fkColIdx := otherTbl.ColIndex(col.Name)
			if fkColIdx < 0 {
				continue
			}
			// For each deleted row, check if any child row references it.
			for _, dvals := range deletedVals {
				if refColIdx >= len(dvals) {
					continue
				}
				pkVal := dvals[refColIdx]
				var hasChild bool
				_ = e.engine.Scan(dbName, otherName, func(_ storage.RowPointer, oVals []types.Value) error {
					if fkColIdx < len(oVals) {
						cmp, err := pkVal.Compare(oVals[fkColIdx])
						if err == nil && cmp == 0 {
							hasChild = true
							return fmt.Errorf("stop")
						}
					}
					return nil
				})
				if hasChild {
					return oerr.New(oerr.ErrForeignKeyViolation, 0, 0,
						fmt.Sprintf("foreign key constraint: table %q references %s.%s",
							otherName, tableName, col.References.Column), "")
				}
			}
		}
	}
	return nil
}

// ---- UPSERT ----

func (e *Executor) executeUpsert(p *planner.UpsertPlan) (*ResultSet, error) {
	if p.DB == "" {
		return nil, oerr.New(oerr.ErrInternal, 0, 0, "no database selected", "")
	}
	if e.lockMgr != nil && e.txnMgr != nil && e.currentTxn != nil {
		if err := e.lockMgr.AcquireTableLock(e.currentTxn.ID, p.Table, txn.LockExclusive); err != nil {
			return nil, err
		}
	}
	tbl, err := e.catalog.GetTable(p.DB, p.Table)
	if err != nil {
		return nil, oerr.New(oerr.ErrTableNotFound, 0, 0,
			fmt.Sprintf("table %q not found", p.Table), "")
	}

	var count int64
	for _, exprRow := range p.Values {
		evaluated := make([]types.Value, len(exprRow))
		for i, expr := range exprRow {
			v, err := e.evalExpr(expr, nil, nil)
			if err != nil {
				return nil, err
			}
			evaluated[i] = v
		}
		vals, err := e.buildInsertRow(tbl, p.Columns, evaluated)
		if err != nil {
			return nil, err
		}

		// Find conflict row.
		conflictIdx := tbl.ColIndex(p.ConflictColumn)
		var conflictPtr *storage.RowPointer
		if conflictIdx >= 0 {
			conflictVal := vals[conflictIdx]
			err = e.engine.Scan(p.DB, p.Table, func(ptr storage.RowPointer, row []types.Value) error {
				if conflictPtr != nil {
					return nil
				}
				if row[conflictIdx].Equal(conflictVal) {
					cp := ptr
					conflictPtr = &cp
				}
				return nil
			})
			if err != nil {
				return nil, err
			}
		}

		if conflictPtr == nil {
			// No conflict: insert.
			if _, err := e.engine.Insert(p.DB, p.Table, vals); err != nil {
				return nil, err
			}
		} else if !p.DoNothing {
			// Conflict: update.
			existingVals := make([]types.Value, len(tbl.Columns))
			copy(existingVals, vals) // start with proposed values
			// Apply SET clauses using EXCLUDED (the proposed row).
			excluded := makeRowMap(p.Columns, evaluated)
			for _, set := range p.SetClauses {
				idx := tbl.ColIndex(set.Column)
				if idx >= 0 {
					v, err := e.evalExpr(set.Value, excluded, nil)
					if err != nil {
						return nil, err
					}
					existingVals[idx] = v
				}
			}
			if err := e.engine.UpdateRow(p.DB, p.Table, *conflictPtr, existingVals); err != nil {
				return nil, err
			}
		}
		count++
	}
	return &ResultSet{RowsAffected: count}, nil
}

// ---- MERGE ----

func (e *Executor) executeMerge(p *planner.MergePlan) (*ResultSet, error) {
	s := p.Stmt
	if e.currentDB == "" {
		return nil, oerr.New(oerr.ErrInternal, 0, 0, "no database selected", "")
	}
	tbl, err := e.catalog.GetTable(e.currentDB, s.Target)
	if err != nil {
		return nil, oerr.New(oerr.ErrTableNotFound, 0, 0,
			fmt.Sprintf("table %q not found", s.Target), "")
	}

	// Scan source.
	srcRS, err := e.execute(&planner.SeqScanPlan{DB: e.currentDB, Table: s.Source, Alias: s.SourceAlias})
	if err != nil {
		return nil, err
	}

	// For each source row, find matching target rows using ON condition.
	targetAlias := s.TargetAlias
	if targetAlias == "" {
		targetAlias = s.Target
	}
	srcAlias := s.SourceAlias
	if srcAlias == "" {
		srcAlias = s.Source
	}

	tblCols := make([]string, len(tbl.Columns))
	for i, c := range tbl.Columns {
		tblCols[i] = targetAlias + "." + c.Name
	}

	var affected int64
	for _, srcRow := range srcRS.Rows {
		srcMap := makeRowMap(srcRS.Columns, srcRow)

		// Find matching target row.
		var matchPtr *storage.RowPointer
		var matchVals []types.Value
		_ = e.engine.Scan(e.currentDB, s.Target, func(ptr storage.RowPointer, vals []types.Value) error {
			if matchPtr != nil {
				return nil
			}
			combined := mergeRowMaps(makeRowMap(tblCols, vals), srcMap)
			v, err := e.evalExpr(s.On, combined, nil)
			if err != nil || !isTruthy(v) {
				return nil
			}
			cp := ptr
			matchPtr = &cp
			matchVals = vals
			return nil
		})

		for _, when := range s.WhenClauses {
			matched := matchPtr != nil
			if when.Matched != matched && !when.BySource {
				continue
			}
			switch when.Action {
			case "UPDATE":
				if matchPtr == nil {
					continue
				}
				newVals := make([]types.Value, len(matchVals))
				copy(newVals, matchVals)
				combined := mergeRowMaps(makeRowMap(tblCols, matchVals), srcMap)
				for _, set := range when.Sets {
					idx := tbl.ColIndex(set.Column)
					if idx >= 0 {
						v, err := e.evalExpr(set.Value, combined, nil)
						if err != nil {
							return nil, err
						}
						newVals[idx] = v
					}
				}
				_ = e.engine.UpdateRow(e.currentDB, s.Target, *matchPtr, newVals)
				affected++
			case "INSERT":
				if matchPtr != nil {
					continue
				}
				vals := make([]types.Value, len(tbl.Columns))
				for i := range vals {
					vals[i] = types.NullValue()
				}
				for j, colName := range when.InsertColumns {
					idx := tbl.ColIndex(colName)
					if idx >= 0 && j < len(when.InsertValues) {
						v, err := e.evalExpr(when.InsertValues[j], srcMap, nil)
						if err != nil {
							return nil, err
						}
						vals[idx] = v
					}
				}
				_, _ = e.engine.Insert(e.currentDB, s.Target, vals)
				affected++
			case "DELETE":
				if matchPtr == nil {
					continue
				}
				_ = e.engine.Delete(e.currentDB, s.Target, *matchPtr)
				affected++
			}
		}
	}
	return &ResultSet{RowsAffected: affected}, nil
}

// ---- Expression evaluator ----

// evalExpr evaluates an expression given the current row (as a name→value map).
func (e *Executor) evalExpr(expr parser.Expr, row map[string]types.Value, cols []string) (types.Value, error) {
	if expr == nil {
		return types.NullValue(), nil
	}
	switch ex := expr.(type) {
	case *parser.LiteralExpr:
		return ex.Value, nil

	case *parser.StarExpr:
		return types.IntValue(1), nil // wildcard in non-aggregate context

	case *parser.IdentExpr:
		return e.resolveIdent(ex.Name, row, cols)

	case *parser.QualifiedIdent:
		name := ex.Table + "." + ex.Column
		return e.resolveIdent(name, row, cols)

	case *parser.BinaryExpr:
		return e.evalBinary(ex, row, cols)

	case *parser.UnaryExpr:
		v, err := e.evalExpr(ex.Expr, row, cols)
		if err != nil {
			return types.NullValue(), err
		}
		switch ex.Op {
		case "-":
			if v.IsNull {
				return types.NullValue(), nil
			}
			switch v.Kind {
			case types.KindInt:
				return types.IntValue(-v.IntVal), nil
			case types.KindFloat:
				return types.FloatValue(-v.FltVal), nil
			}
		case "NOT", "not":
			if v.IsNull {
				return types.NullValue(), nil
			}
			return types.BoolValue(!isTruthy(v)), nil
		}
		return v, nil

	case *parser.CastExpr:
		v, err := e.evalExpr(ex.Expr, row, cols)
		if err != nil {
			return types.NullValue(), err
		}
		return types.Coerce(v, ex.TypeSpec.Type)

	case *parser.IsNullExpr:
		v, err := e.evalExpr(ex.Expr, row, cols)
		if err != nil {
			return types.NullValue(), err
		}
		result := v.IsNull
		if ex.IsNot {
			result = !result
		}
		return types.BoolValue(result), nil

	case *parser.InExpr:
		return e.evalIn(ex, row, cols)

	case *parser.BetweenExpr:
		return e.evalBetween(ex, row, cols)

	case *parser.LikeExpr:
		return e.evalLike(ex, row, cols)

	case *parser.ExistsExpr:
		return e.evalExists(ex)

	case *parser.SubQueryExpr:
		return e.evalSubQuery(ex)

	case *parser.CaseExpr:
		return e.evalCase(ex, row, cols)

	case *parser.JsonAccessExpr:
		return e.evalJsonAccess(ex, row, cols)

	case *parser.CallExpr:
		return e.evalCall(ex, row, cols)
	}
	return types.NullValue(), nil
}

// resolveIdent looks up a column name in the row map.
func (e *Executor) resolveIdent(name string, row map[string]types.Value, cols []string) (types.Value, error) {
	if row == nil {
		return types.NullValue(), nil
	}
	lower := strings.ToLower(name)
	if v, ok := row[name]; ok {
		return v, nil
	}
	if v, ok := row[lower]; ok {
		return v, nil
	}
	// Try unqualified match: "users.name" → look for any key ending in ".name".
	if !strings.Contains(name, ".") {
		for k, v := range row {
			parts := strings.SplitN(k, ".", 2)
			if len(parts) == 2 && strings.EqualFold(parts[1], name) {
				return v, nil
			}
		}
	}
	// For EXCLUDED.col (UPSERT pseudo-table), look up just the column part.
	if dot := strings.Index(lower, "."); dot >= 0 {
		colPart := lower[dot+1:]
		if v, ok := row[colPart]; ok {
			return v, nil
		}
		if v, ok := row[name[dot+1:]]; ok {
			return v, nil
		}
	}
	// Return null for unknown identifiers rather than erroring — allows SELECT * to work.
	return types.NullValue(), nil
}

// evalBinary evaluates a binary expression.
func (e *Executor) evalBinary(ex *parser.BinaryExpr, row map[string]types.Value, cols []string) (types.Value, error) {
	// Short-circuit AND/OR.
	if strings.EqualFold(ex.Op, "AND") {
		l, err := e.evalExpr(ex.Left, row, cols)
		if err != nil {
			return types.NullValue(), err
		}
		if !l.IsNull && !isTruthy(l) {
			return types.BoolValue(false), nil
		}
		r, err := e.evalExpr(ex.Right, row, cols)
		if err != nil {
			return types.NullValue(), err
		}
		if !r.IsNull && !isTruthy(r) {
			return types.BoolValue(false), nil
		}
		if l.IsNull || r.IsNull {
			return types.NullValue(), nil
		}
		return types.BoolValue(true), nil
	}
	if strings.EqualFold(ex.Op, "OR") {
		l, err := e.evalExpr(ex.Left, row, cols)
		if err != nil {
			return types.NullValue(), err
		}
		if !l.IsNull && isTruthy(l) {
			return types.BoolValue(true), nil
		}
		r, err := e.evalExpr(ex.Right, row, cols)
		if err != nil {
			return types.NullValue(), err
		}
		if !r.IsNull && isTruthy(r) {
			return types.BoolValue(true), nil
		}
		if l.IsNull || r.IsNull {
			return types.NullValue(), nil
		}
		return types.BoolValue(false), nil
	}

	l, err := e.evalExpr(ex.Left, row, cols)
	if err != nil {
		return types.NullValue(), err
	}
	r, err := e.evalExpr(ex.Right, row, cols)
	if err != nil {
		return types.NullValue(), err
	}

	// NULL propagation.
	if l.IsNull || r.IsNull {
		switch ex.Op {
		case "=", "!=", "<>", "<", "<=", ">", ">=",
			"+", "-", "*", "/", "%", "||":
			return types.NullValue(), nil
		}
	}

	switch ex.Op {
	case "=":
		return types.BoolValue(l.Equal(r)), nil
	case "!=", "<>":
		return types.BoolValue(!l.Equal(r)), nil
	case "<", "<=", ">", ">=":
		cmp, err := l.Compare(r)
		if err != nil {
			return types.NullValue(), nil
		}
		switch ex.Op {
		case "<":
			return types.BoolValue(cmp < 0), nil
		case "<=":
			return types.BoolValue(cmp <= 0), nil
		case ">":
			return types.BoolValue(cmp > 0), nil
		case ">=":
			return types.BoolValue(cmp >= 0), nil
		}
	case "+":
		return arithmeticOp(l, r, func(a, b int64) types.Value { return types.IntValue(a + b) },
			func(a, b float64) types.Value { return types.FloatValue(a + b) })
	case "-":
		return arithmeticOp(l, r, func(a, b int64) types.Value { return types.IntValue(a - b) },
			func(a, b float64) types.Value { return types.FloatValue(a - b) })
	case "*":
		return arithmeticOp(l, r, func(a, b int64) types.Value { return types.IntValue(a * b) },
			func(a, b float64) types.Value { return types.FloatValue(a * b) })
	case "/":
		if isZero(r) {
			return types.NullValue(), oerr.New(oerr.ErrDivisionByZero, 0, 0, "division by zero", "")
		}
		return arithmeticOp(l, r, func(a, b int64) types.Value { return types.IntValue(a / b) },
			func(a, b float64) types.Value { return types.FloatValue(a / b) })
	case "%":
		if isZero(r) {
			return types.NullValue(), oerr.New(oerr.ErrDivisionByZero, 0, 0, "division by zero", "")
		}
		return arithmeticOp(l, r, func(a, b int64) types.Value { return types.IntValue(a % b) },
			func(a, b float64) types.Value { return types.FloatValue(math.Mod(a, b)) })
	case "||":
		return types.StringValue(valueToString(l) + valueToString(r)), nil
	}
	return types.NullValue(), nil
}

func (e *Executor) evalIn(ex *parser.InExpr, row map[string]types.Value, cols []string) (types.Value, error) {
	v, err := e.evalExpr(ex.Expr, row, cols)
	if err != nil {
		return types.NullValue(), err
	}
	if v.IsNull {
		return types.NullValue(), nil
	}

	var values []types.Value
	if ex.SubQuery != nil {
		rs, err := e.execute(e.executeSubSelect(ex.SubQuery))
		if err != nil {
			return types.NullValue(), err
		}
		for _, r := range rs.Rows {
			if len(r) > 0 {
				values = append(values, r[0])
			}
		}
	} else {
		for _, item := range ex.List {
			iv, err := e.evalExpr(item, row, cols)
			if err != nil {
				return types.NullValue(), err
			}
			values = append(values, iv)
		}
	}

	for _, item := range values {
		if v.Equal(item) {
			if ex.IsNot {
				return types.BoolValue(false), nil
			}
			return types.BoolValue(true), nil
		}
	}
	if ex.IsNot {
		return types.BoolValue(true), nil
	}
	return types.BoolValue(false), nil
}

func (e *Executor) evalBetween(ex *parser.BetweenExpr, row map[string]types.Value, cols []string) (types.Value, error) {
	v, err := e.evalExpr(ex.Expr, row, cols)
	if err != nil {
		return types.NullValue(), err
	}
	low, err := e.evalExpr(ex.Low, row, cols)
	if err != nil {
		return types.NullValue(), err
	}
	high, err := e.evalExpr(ex.High, row, cols)
	if err != nil {
		return types.NullValue(), err
	}
	if v.IsNull || low.IsNull || high.IsNull {
		return types.NullValue(), nil
	}
	cmpLow, _ := v.Compare(low)
	cmpHigh, _ := v.Compare(high)
	result := cmpLow >= 0 && cmpHigh <= 0
	if ex.IsNot {
		result = !result
	}
	return types.BoolValue(result), nil
}

func (e *Executor) evalLike(ex *parser.LikeExpr, row map[string]types.Value, cols []string) (types.Value, error) {
	v, err := e.evalExpr(ex.Expr, row, cols)
	if err != nil {
		return types.NullValue(), err
	}
	pat, err := e.evalExpr(ex.Pattern, row, cols)
	if err != nil {
		return types.NullValue(), err
	}
	if v.IsNull || pat.IsNull {
		return types.NullValue(), nil
	}
	matched := likeMatch(valueToString(v), valueToString(pat))
	if ex.IsNot {
		matched = !matched
	}
	return types.BoolValue(matched), nil
}

func (e *Executor) evalExists(ex *parser.ExistsExpr) (types.Value, error) {
	plan, err := e.planSubSelect(ex.SubQuery)
	if err != nil {
		return types.NullValue(), err
	}
	rs, err := e.execute(plan)
	if err != nil {
		return types.NullValue(), err
	}
	return types.BoolValue(len(rs.Rows) > 0), nil
}

func (e *Executor) evalSubQuery(ex *parser.SubQueryExpr) (types.Value, error) {
	plan, err := e.planSubSelect(ex.Query)
	if err != nil {
		return types.NullValue(), err
	}
	rs, err := e.execute(plan)
	if err != nil {
		return types.NullValue(), err
	}
	if len(rs.Rows) == 0 || len(rs.Rows[0]) == 0 {
		return types.NullValue(), nil
	}
	return rs.Rows[0][0], nil
}

func (e *Executor) evalCase(ex *parser.CaseExpr, row map[string]types.Value, cols []string) (types.Value, error) {
	var input *types.Value
	if ex.Input != nil {
		v, err := e.evalExpr(ex.Input, row, cols)
		if err != nil {
			return types.NullValue(), err
		}
		input = &v
	}
	for _, w := range ex.Whens {
		cond, err := e.evalExpr(w.Condition, row, cols)
		if err != nil {
			return types.NullValue(), err
		}
		var matched bool
		if input != nil {
			matched = input.Equal(cond)
		} else {
			matched = isTruthy(cond)
		}
		if matched {
			return e.evalExpr(w.Result, row, cols)
		}
	}
	if ex.Else != nil {
		return e.evalExpr(ex.Else, row, cols)
	}
	return types.NullValue(), nil
}

func (e *Executor) evalJsonAccess(ex *parser.JsonAccessExpr, row map[string]types.Value, cols []string) (types.Value, error) {
	v, err := e.evalExpr(ex.Expr, row, cols)
	if err != nil || v.IsNull {
		return types.NullValue(), err
	}
	// Simple JSON key extraction using string operations.
	key, err := e.evalExpr(ex.Key, row, cols)
	if err != nil {
		return types.NullValue(), err
	}
	_ = key
	// Return null for now — full JSON parsing would need encoding/json.
	return types.NullValue(), nil
}

func (e *Executor) evalCall(ex *parser.CallExpr, row map[string]types.Value, cols []string) (types.Value, error) {
	name := strings.ToLower(ex.Name)

	// Aggregate functions: handled by AggregatePlan.
	// In HAVING context they may be pre-computed; look them up in the row map first.
	switch name {
	case "count", "sum", "avg", "min", "max", "group_concat":
		if row != nil {
			if v, ok := row[name]; ok {
				return v, nil
			}
		}
		return types.NullValue(), nil
	}

	// Evaluate arguments.
	args := make([]types.Value, len(ex.Args))
	for i, arg := range ex.Args {
		v, err := e.evalExpr(arg, row, cols)
		if err != nil {
			return types.NullValue(), err
		}
		args[i] = v
	}

	fn, ok := e.functions[name]
	if !ok {
		return types.NullValue(), oerr.New(oerr.ErrSyntax, 0, 0,
			fmt.Sprintf("unknown function %q", ex.Name), "")
	}
	return fn(args)
}

// planSubSelect creates a plan for a subquery SELECT.
func (e *Executor) planSubSelect(s *parser.SelectStmt) (planner.LogicalPlan, error) {
	p := planner.New(e.catalog, e.currentDB)
	return p.Plan(s)
}

// executeSubSelect returns a plan for a subquery (helper for InExpr).
func (e *Executor) executeSubSelect(s *parser.SelectStmt) planner.LogicalPlan {
	plan, _ := e.planSubSelect(s)
	return plan
}

// ---- Constraint checks ----

func (e *Executor) checkConstraints(tbl *storage.TableDef, vals []types.Value, ptr storage.RowPointer, isUpdate bool) error {
	colNames := make([]string, len(tbl.Columns))
	for i, c := range tbl.Columns {
		colNames[i] = c.Name
	}
	rowMap := makeRowMap(colNames, vals)

	for i, col := range tbl.Columns {
		v := vals[i]

		// NOT NULL check.
		if col.NotNull && v.IsNull {
			return oerr.New(oerr.ErrNullViolation, 0, 0,
				fmt.Sprintf("null value in column %q violates not-null constraint", col.Name), "")
		}

		// Column-level CHECK.
		if col.CheckExpr != "" {
			checkExpr, err := parser.ParseExpr(col.CheckExpr)
			if err == nil {
				result, err := e.evalExpr(checkExpr, rowMap, colNames)
				if err != nil || !isTruthy(result) {
					return oerr.New(oerr.ErrCheckViolation, 0, 0,
						fmt.Sprintf("check constraint on column %q violated", col.Name), "")
				}
			}
		}

		// Foreign key parent check: referenced row must exist.
		if col.References != nil && !v.IsNull && e.currentDB != "" {
			ref := col.References
			refTbl, err := e.catalog.GetTable(e.currentDB, ref.Table)
			if err == nil {
				refColIdx := refTbl.ColIndex(ref.Column)
				if refColIdx >= 0 {
					found := false
					_ = e.engine.Scan(e.currentDB, ref.Table, func(_ storage.RowPointer, refVals []types.Value) error {
						if refColIdx < len(refVals) {
							cmp, err := v.Compare(refVals[refColIdx])
							if err == nil && cmp == 0 {
								found = true
								return fmt.Errorf("stop")
							}
						}
						return nil
					})
					if !found {
						return oerr.New(oerr.ErrForeignKeyViolation, 0, 0,
							fmt.Sprintf("foreign key violation: column %q references %s(%s) but no matching row found",
								col.Name, ref.Table, ref.Column), "")
					}
				}
			}
		}
	}

	// Table-level CHECK constraints.
	for _, tc := range tbl.Constraints {
		if tc.Kind != storage.ConstraintCheck || tc.CheckExpr == "" {
			continue
		}
		checkExpr, err := parser.ParseExpr(tc.CheckExpr)
		if err != nil {
			continue
		}
		result, err := e.evalExpr(checkExpr, rowMap, colNames)
		if err != nil || !isTruthy(result) {
			name := tc.Name
			if name == "" {
				name = "unnamed"
			}
			return oerr.New(oerr.ErrCheckViolation, 0, 0,
				fmt.Sprintf("table check constraint %q violated", name), "")
		}
	}

	return nil
}

// ---- Helpers ----

func makeRowMap(cols []string, vals []types.Value) map[string]types.Value {
	m := make(map[string]types.Value, len(cols))
	for i, col := range cols {
		if i < len(vals) {
			m[col] = vals[i]
			// Also map just the column part for unqualified access.
			if dot := strings.LastIndex(col, "."); dot >= 0 {
				simple := col[dot+1:]
				if _, exists := m[simple]; !exists {
					m[simple] = vals[i]
				}
			}
		}
	}
	return m
}

func mergeRowMaps(a, b map[string]types.Value) map[string]types.Value {
	m := make(map[string]types.Value, len(a)+len(b))
	for k, v := range a {
		m[k] = v
	}
	for k, v := range b {
		m[k] = v
	}
	return m
}

func isTruthy(v types.Value) bool {
	if v.IsNull {
		return false
	}
	switch v.Kind {
	case types.KindBool:
		return v.IntVal != 0
	case types.KindInt:
		return v.IntVal != 0
	case types.KindFloat:
		return v.FltVal != 0
	case types.KindString:
		return v.StrVal != ""
	}
	return true
}

func isZero(v types.Value) bool {
	if v.IsNull {
		return false
	}
	switch v.Kind {
	case types.KindInt:
		return v.IntVal == 0
	case types.KindFloat:
		return v.FltVal == 0
	}
	return false
}

func valueToString(v types.Value) string {
	if v.IsNull {
		return "NULL"
	}
	return v.String()
}

func arithmeticOp(l, r types.Value, iop func(int64, int64) types.Value, fop func(float64, float64) types.Value) (types.Value, error) {
	// Promote to float if either operand is float.
	if l.Kind == types.KindFloat || r.Kind == types.KindFloat {
		lf := toFloat(l)
		rf := toFloat(r)
		return fop(lf, rf), nil
	}
	if l.Kind == types.KindInt && r.Kind == types.KindInt {
		return iop(l.IntVal, r.IntVal), nil
	}
	// Try float fallback.
	return fop(toFloat(l), toFloat(r)), nil
}

func toFloat(v types.Value) float64 {
	switch v.Kind {
	case types.KindInt:
		return float64(v.IntVal)
	case types.KindFloat:
		return v.FltVal
	}
	f, _ := strconv.ParseFloat(v.StrVal, 64)
	return f
}

func exprName(expr parser.Expr) string {
	switch e := expr.(type) {
	case *parser.IdentExpr:
		return e.Name
	case *parser.QualifiedIdent:
		return e.Column
	case *parser.CallExpr:
		return e.Name
	case *parser.StarExpr:
		return "*"
	}
	return "?"
}

func expandStar(exprs []parser.SelectExpr, cols []string) []parser.SelectExpr {
	var result []parser.SelectExpr
	for _, se := range exprs {
		if se.Star {
			for _, col := range cols {
				name := col
				if dot := strings.LastIndex(col, "."); dot >= 0 {
					name = col[dot+1:]
				}
				result = append(result, parser.SelectExpr{
					Expr:  &parser.IdentExpr{Name: col},
					Alias: name,
				})
			}
			continue
		}
		result = append(result, se)
	}
	if len(result) == 0 && len(exprs) > 0 && exprs[0].Star {
		// Fallback: at least one star expression.
		return exprs
	}
	return result
}

func rowKey(row []types.Value) string {
	parts := make([]string, len(row))
	for i, v := range row {
		parts[i] = v.String()
	}
	return strings.Join(parts, "\x00")
}

// likeMatch implements SQL LIKE pattern matching (% = any sequence, _ = any char).
func likeMatch(s, pattern string) bool {
	// Convert SQL LIKE pattern to regexp.
	var re strings.Builder
	re.WriteString("(?i)^")
	for _, ch := range pattern {
		switch ch {
		case '%':
			re.WriteString(".*")
		case '_':
			re.WriteString(".")
		default:
			re.WriteString(regexp.QuoteMeta(string(ch)))
		}
	}
	re.WriteString("$")
	matched, _ := regexp.MatchString(re.String(), s)
	return matched
}

// parserColToStorage converts a parser.ColumnDef to a storage.ColumnDef.
func parserColToStorage(pc parser.ColumnDef) storage.ColumnDef {
	sc := storage.ColumnDef{
		Name: pc.Name,
		TypeSpec: storage.DataTypeSpec{
			Type:      pc.TypeSpec.Type,
			Length:    pc.TypeSpec.Length,
			Precision: pc.TypeSpec.Precision,
			Scale:     pc.TypeSpec.Scale,
		},
		NotNull:    pc.NotNull,
		PrimaryKey: pc.PrimaryKey,
		Unique:     pc.Unique,
		AutoIncr:   pc.AutoIncr,
		CheckExpr:  parser.SprintExpr(pc.Check),
	}
	if pc.Default != nil {
		// Evaluate constant default expressions eagerly if possible.
		// If the expression is non-trivial, store the source for later evaluation.
		// We use SprintExpr as a no-op placeholder — defaults are evaluated at
		// INSERT time by buildInsertRow's evalExpr call.
		_ = pc.Default // handled in buildInsertRow via stored DefaultVal
	}
	if pc.References != nil {
		sc.References = &storage.FKRef{
			Table:    pc.References.Table,
			Column:   pc.References.Column,
			OnDelete: storage.FKAction(pc.References.OnDelete),
			OnUpdate: storage.FKAction(pc.References.OnUpdate),
		}
	}
	return sc
}

// parserConstraintToStorage converts a parser table constraint to storage format.
func parserConstraintToStorage(tc parser.TableConstraint) storage.TableConstraint {
	sc := storage.TableConstraint{
		Name:      tc.Name,
		Kind:      storage.ConstraintKind(tc.Kind),
		Columns:   tc.Columns,
		CheckExpr: parser.SprintExpr(tc.Check),
	}
	if tc.FK != nil {
		sc.FK = &storage.FKRef{
			Table:    tc.FK.Table,
			Column:   tc.FK.Column,
			OnDelete: storage.FKAction(tc.FK.OnDelete),
			OnUpdate: storage.FKAction(tc.FK.OnUpdate),
		}
	}
	return sc
}

// ---- Built-in scalar functions ----

func (e *Executor) registerBuiltins() {
	r := e.functions

	// String functions.
	r["upper"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 1 || args[0].IsNull {
			return types.NullValue(), nil
		}
		return types.StringValue(strings.ToUpper(args[0].StrVal)), nil
	}
	r["lower"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 1 || args[0].IsNull {
			return types.NullValue(), nil
		}
		return types.StringValue(strings.ToLower(args[0].StrVal)), nil
	}
	r["length"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 1 || args[0].IsNull {
			return types.NullValue(), nil
		}
		return types.IntValue(int64(len([]rune(args[0].StrVal)))), nil
	}
	r["trim"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 1 || args[0].IsNull {
			return types.NullValue(), nil
		}
		return types.StringValue(strings.TrimSpace(args[0].StrVal)), nil
	}
	r["ltrim"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 1 || args[0].IsNull {
			return types.NullValue(), nil
		}
		return types.StringValue(strings.TrimLeft(args[0].StrVal, " \t\n")), nil
	}
	r["rtrim"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 1 || args[0].IsNull {
			return types.NullValue(), nil
		}
		return types.StringValue(strings.TrimRight(args[0].StrVal, " \t\n")), nil
	}
	r["substr"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 2 || args[0].IsNull {
			return types.NullValue(), nil
		}
		runes := []rune(args[0].StrVal)
		start := int(args[1].IntVal) - 1
		if start < 0 {
			start = 0
		}
		if start >= len(runes) {
			return types.StringValue(""), nil
		}
		if len(args) >= 3 {
			n := int(args[2].IntVal)
			end := start + n
			if end > len(runes) {
				end = len(runes)
			}
			return types.StringValue(string(runes[start:end])), nil
		}
		return types.StringValue(string(runes[start:])), nil
	}
	r["replace"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 3 || args[0].IsNull {
			return types.NullValue(), nil
		}
		return types.StringValue(strings.ReplaceAll(args[0].StrVal, args[1].StrVal, args[2].StrVal)), nil
	}
	r["concat"] = func(args []types.Value) (types.Value, error) {
		var sb strings.Builder
		for _, a := range args {
			if !a.IsNull {
				sb.WriteString(a.StrVal)
			}
		}
		return types.StringValue(sb.String()), nil
	}
	r["instr"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 2 || args[0].IsNull || args[1].IsNull {
			return types.NullValue(), nil
		}
		idx := strings.Index(args[0].StrVal, args[1].StrVal)
		return types.IntValue(int64(idx + 1)), nil
	}
	r["lpad"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 3 || args[0].IsNull {
			return types.NullValue(), nil
		}
		s := args[0].StrVal
		n := int(args[1].IntVal)
		pad := args[2].StrVal
		if pad == "" {
			pad = " "
		}
		for len(s) < n {
			s = pad + s
		}
		return types.StringValue(s[len(s)-n:]), nil
	}
	r["rpad"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 3 || args[0].IsNull {
			return types.NullValue(), nil
		}
		s := args[0].StrVal
		n := int(args[1].IntVal)
		pad := args[2].StrVal
		if pad == "" {
			pad = " "
		}
		for len(s) < n {
			s = s + pad
		}
		return types.StringValue(s[:n]), nil
	}
	r["reverse"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 1 || args[0].IsNull {
			return types.NullValue(), nil
		}
		runes := []rune(args[0].StrVal)
		for i, j := 0, len(runes)-1; i < j; i, j = i+1, j-1 {
			runes[i], runes[j] = runes[j], runes[i]
		}
		return types.StringValue(string(runes)), nil
	}
	r["split_part"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 3 || args[0].IsNull {
			return types.NullValue(), nil
		}
		parts := strings.Split(args[0].StrVal, args[1].StrVal)
		n := int(args[2].IntVal)
		if n < 1 || n > len(parts) {
			return types.StringValue(""), nil
		}
		return types.StringValue(parts[n-1]), nil
	}

	// Numeric functions.
	r["abs"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 1 || args[0].IsNull {
			return types.NullValue(), nil
		}
		v := args[0]
		if v.Kind == types.KindInt {
			if v.IntVal < 0 {
				return types.IntValue(-v.IntVal), nil
			}
			return v, nil
		}
		return types.FloatValue(math.Abs(toFloat(v))), nil
	}
	r["ceil"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 1 || args[0].IsNull {
			return types.NullValue(), nil
		}
		return types.FloatValue(math.Ceil(toFloat(args[0]))), nil
	}
	r["floor"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 1 || args[0].IsNull {
			return types.NullValue(), nil
		}
		return types.FloatValue(math.Floor(toFloat(args[0]))), nil
	}
	r["round"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 1 || args[0].IsNull {
			return types.NullValue(), nil
		}
		d := 0
		if len(args) >= 2 {
			d = int(args[1].IntVal)
		}
		factor := math.Pow(10, float64(d))
		return types.FloatValue(math.Round(toFloat(args[0])*factor) / factor), nil
	}
	r["power"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 2 {
			return types.NullValue(), nil
		}
		return types.FloatValue(math.Pow(toFloat(args[0]), toFloat(args[1]))), nil
	}
	r["sqrt"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 1 || args[0].IsNull {
			return types.NullValue(), nil
		}
		return types.FloatValue(math.Sqrt(toFloat(args[0]))), nil
	}
	r["mod"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 2 || args[0].IsNull || args[1].IsNull {
			return types.NullValue(), nil
		}
		if args[0].Kind == types.KindInt && args[1].Kind == types.KindInt {
			if args[1].IntVal == 0 {
				return types.NullValue(), oerr.New(oerr.ErrDivisionByZero, 0, 0, "division by zero", "")
			}
			return types.IntValue(args[0].IntVal % args[1].IntVal), nil
		}
		b := toFloat(args[1])
		if b == 0 {
			return types.NullValue(), oerr.New(oerr.ErrDivisionByZero, 0, 0, "division by zero", "")
		}
		return types.FloatValue(math.Mod(toFloat(args[0]), b)), nil
	}
	r["trunc"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 1 || args[0].IsNull {
			return types.NullValue(), nil
		}
		d := 0
		if len(args) >= 2 {
			d = int(args[1].IntVal)
		}
		factor := math.Pow(10, float64(d))
		return types.FloatValue(math.Trunc(toFloat(args[0])*factor) / factor), nil
	}
	r["sign"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 1 || args[0].IsNull {
			return types.NullValue(), nil
		}
		f := toFloat(args[0])
		if f > 0 {
			return types.IntValue(1), nil
		} else if f < 0 {
			return types.IntValue(-1), nil
		}
		return types.IntValue(0), nil
	}
	r["random"] = func(args []types.Value) (types.Value, error) {
		return types.FloatValue(rand.Float64()), nil
	}
	r["random_int"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 2 {
			return types.NullValue(), nil
		}
		lo := args[0].IntVal
		hi := args[1].IntVal
		if hi <= lo {
			return types.IntValue(lo), nil
		}
		return types.IntValue(lo + rand.Int63n(hi-lo+1)), nil
	}

	// Date/Time functions.
	r["now"] = func(args []types.Value) (types.Value, error) {
		return types.TimeValue(time.Now()), nil
	}
	r["today"] = func(args []types.Value) (types.Value, error) {
		now := time.Now()
		return types.TimeValue(time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())), nil
	}
	r["year"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 1 || args[0].IsNull {
			return types.NullValue(), nil
		}
		return types.IntValue(int64(args[0].TimeVal.Year())), nil
	}
	r["month"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 1 || args[0].IsNull {
			return types.NullValue(), nil
		}
		return types.IntValue(int64(args[0].TimeVal.Month())), nil
	}
	r["day"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 1 || args[0].IsNull {
			return types.NullValue(), nil
		}
		return types.IntValue(int64(args[0].TimeVal.Day())), nil
	}
	r["hour"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 1 || args[0].IsNull {
			return types.NullValue(), nil
		}
		return types.IntValue(int64(args[0].TimeVal.Hour())), nil
	}
	r["minute"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 1 || args[0].IsNull {
			return types.NullValue(), nil
		}
		return types.IntValue(int64(args[0].TimeVal.Minute())), nil
	}
	r["second"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 1 || args[0].IsNull {
			return types.NullValue(), nil
		}
		return types.IntValue(int64(args[0].TimeVal.Second())), nil
	}
	r["unix_timestamp"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 1 || args[0].IsNull {
			return types.IntValue(time.Now().UnixNano()), nil
		}
		return types.IntValue(args[0].TimeVal.UnixNano()), nil
	}
	r["from_unixtime"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 1 || args[0].IsNull {
			return types.NullValue(), nil
		}
		return types.TimeValue(time.Unix(0, args[0].IntVal)), nil
	}
	r["date_add"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 3 || args[0].IsNull {
			return types.NullValue(), nil
		}
		t := args[0].TimeVal
		n := int(args[1].IntVal)
		unit := strings.ToUpper(args[2].StrVal)
		switch unit {
		case "DAY":
			t = t.AddDate(0, 0, n)
		case "MONTH":
			t = t.AddDate(0, n, 0)
		case "YEAR":
			t = t.AddDate(n, 0, 0)
		case "HOUR":
			t = t.Add(time.Duration(n) * time.Hour)
		case "MINUTE":
			t = t.Add(time.Duration(n) * time.Minute)
		case "SECOND":
			t = t.Add(time.Duration(n) * time.Second)
		}
		return types.TimeValue(t), nil
	}
	r["date_diff"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 2 || args[0].IsNull || args[1].IsNull {
			return types.NullValue(), nil
		}
		diff := args[0].TimeVal.Sub(args[1].TimeVal)
		unit := "DAY"
		if len(args) >= 3 {
			unit = strings.ToUpper(args[2].StrVal)
		}
		switch unit {
		case "DAY":
			return types.IntValue(int64(diff.Hours() / 24)), nil
		case "HOUR":
			return types.IntValue(int64(diff.Hours())), nil
		case "MINUTE":
			return types.IntValue(int64(diff.Minutes())), nil
		case "SECOND":
			return types.IntValue(int64(diff.Seconds())), nil
		}
		return types.IntValue(int64(diff.Hours() / 24)), nil
	}
	r["date_format"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 2 || args[0].IsNull {
			return types.NullValue(), nil
		}
		return types.StringValue(args[0].TimeVal.Format(args[1].StrVal)), nil
	}

	// Type conversion.
	r["to_int"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 1 || args[0].IsNull {
			return types.NullValue(), nil
		}
		n, err := strconv.ParseInt(strings.TrimSpace(args[0].StrVal), 10, 64)
		if err != nil {
			return types.NullValue(), nil
		}
		return types.IntValue(n), nil
	}
	r["to_float"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 1 || args[0].IsNull {
			return types.NullValue(), nil
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(args[0].StrVal), 64)
		if err != nil {
			return types.NullValue(), nil
		}
		return types.FloatValue(f), nil
	}
	r["to_text"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 1 {
			return types.NullValue(), nil
		}
		return types.StringValue(args[0].String()), nil
	}
	r["coalesce"] = func(args []types.Value) (types.Value, error) {
		for _, a := range args {
			if !a.IsNull {
				return a, nil
			}
		}
		return types.NullValue(), nil
	}
	r["nullif"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 2 {
			return types.NullValue(), nil
		}
		if args[0].Equal(args[1]) {
			return types.NullValue(), nil
		}
		return args[0], nil
	}
	r["ifnull"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 2 {
			return types.NullValue(), nil
		}
		if args[0].IsNull {
			return args[1], nil
		}
		return args[0], nil
	}
	r["iif"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 3 {
			return types.NullValue(), nil
		}
		if isTruthy(args[0]) {
			return args[1], nil
		}
		return args[2], nil
	}

	// JSON.
	r["json_extract"] = func(args []types.Value) (types.Value, error) {
		return types.NullValue(), nil // simplified
	}
	r["json_set"] = func(args []types.Value) (types.Value, error) {
		if len(args) < 1 {
			return types.NullValue(), nil
		}
		return args[0], nil // simplified
	}
	r["json_keys"] = func(args []types.Value) (types.Value, error) {
		return types.NullValue(), nil // simplified
	}

	// Environment.
	r["version"] = func(args []types.Value) (types.Value, error) {
		return types.StringValue("owldb 1.0.0"), nil
	}
	r["database"] = func(args []types.Value) (types.Value, error) {
		return types.StringValue(e.currentDB), nil
	}
	r["user"] = func(args []types.Value) (types.Value, error) {
		u := e.currentUser
		if u == "" {
			u = os.Getenv("OWLDB_USER")
		}
		if u == "" {
			u = "root"
		}
		return types.StringValue(u), nil
	}
}

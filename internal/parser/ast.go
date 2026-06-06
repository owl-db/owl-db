// Package parser builds an AST from an OQL token stream.
package parser

import (
	"strconv"
	"strings"

	"github.com/hemish/owldb/internal/types"
)

// Statement is the top-level interface for all OQL statements.
type Statement interface{ statementNode() }

// Expr is the interface for all OQL expressions.
type Expr interface{ exprNode() }

// ---- Statement marker implementations ----

func (*CreateDatabaseStmt) statementNode() {}
func (*DropDatabaseStmt) statementNode()   {}
func (*CreateTableStmt) statementNode()    {}
func (*DropTableStmt) statementNode()      {}
func (*AlterTableStmt) statementNode()     {}
func (*TruncateTableStmt) statementNode()  {}
func (*CreateIndexStmt) statementNode()    {}
func (*DropIndexStmt) statementNode()      {}
func (*InsertStmt) statementNode()         {}
func (*UpdateStmt) statementNode()         {}
func (*DeleteStmt) statementNode()         {}
func (*UpsertStmt) statementNode()         {}
func (*MergeStmt) statementNode()          {}
func (*SelectStmt) statementNode()         {}
func (*BeginStmt) statementNode()          {}
func (*CommitStmt) statementNode()         {}
func (*RollbackStmt) statementNode()       {}
func (*SavepointStmt) statementNode()      {}
func (*ReleaseStmt) statementNode()        {}
func (*GrantStmt) statementNode()          {}
func (*RevokeStmt) statementNode()         {}
func (*UseStmt) statementNode()            {}
func (*ShowStmt) statementNode()           {}
func (*DescribeStmt) statementNode()       {}
func (*PrintStmt) statementNode()          {}
func (*VacuumStmt) statementNode()         {}
func (*CreateUserStmt) statementNode()     {}
func (*DropUserStmt) statementNode()       {}
func (*AlterUserStmt) statementNode()      {}
func (*ExplainStmt) statementNode()        {}
func (*CreateViewStmt) statementNode()     {}
func (*DropViewStmt) statementNode()       {}
func (*PrepareStmt) statementNode()        {}
func (*ExecuteStmt) statementNode()        {}
func (*DeallocateStmt) statementNode()     {}

// ExplainStmt represents EXPLAIN [ANALYZE] <statement>.
type ExplainStmt struct {
	Analyze   bool
	Statement Statement
}

// PrepareStmt represents PREPARE name AS <statement>.
type PrepareStmt struct {
	Name  string
	Query Statement
}

// ExecuteStmt represents EXECUTE name [(params...)].
type ExecuteStmt struct {
	Name   string
	Params []Expr
}

// DeallocateStmt represents DEALLOCATE [PREPARE] name.
type DeallocateStmt struct {
	Name string
}

// ParamExpr represents a ? parameter placeholder.
type ParamExpr struct {
	Index int // 1-based
}

func (*ParamExpr) exprNode() {}

// CreateViewStmt represents CREATE [OR REPLACE] VIEW name AS select.
type CreateViewStmt struct {
	Name        string
	IfNotExists bool
	Query       *SelectStmt
	RawSQL      string // original SQL of the SELECT, for storage
}

// DropViewStmt represents DROP VIEW [IF EXISTS] name.
type DropViewStmt struct {
	Name     string
	IfExists bool
}

// ---- DDL Statements ----

// CreateDatabaseStmt represents CREATE DATABASE.
type CreateDatabaseStmt struct {
	Name        string
	IfNotExists bool
}

// DropDatabaseStmt represents DROP DATABASE.
type DropDatabaseStmt struct {
	Name     string
	IfExists bool
}

// CreateTableStmt represents CREATE TABLE.
type CreateTableStmt struct {
	Name        string
	IfNotExists bool
	Columns     []ColumnDef
	Constraints []TableConstraint
}

// DropTableStmt represents DROP TABLE.
type DropTableStmt struct {
	Name     string
	IfExists bool
	Cascade  bool
}

// AlterTableStmt represents ALTER TABLE.
type AlterTableStmt struct {
	Name   string
	Action AlterAction
}

// TruncateTableStmt represents TRUNCATE TABLE.
type TruncateTableStmt struct {
	Name            string
	RestartIdentity bool
}

// CreateIndexStmt represents CREATE INDEX.
type CreateIndexStmt struct {
	Name        string
	TableName   string
	Columns     []IndexColumn
	Unique      bool
	IfNotExists bool
}

// DropIndexStmt represents DROP INDEX.
type DropIndexStmt struct {
	Name      string
	IfExists  bool
	TableName string // optional ON tablename
}

// ---- DML Statements ----

// InsertStmt represents INSERT INTO.
type InsertStmt struct {
	Table      string
	Columns    []string
	Values     [][]Expr
	SelectStmt *SelectStmt
	Returning  []SelectExpr
}

// UpdateStmt represents UPDATE.
type UpdateStmt struct {
	Table     string
	Alias     string
	Sets      []SetClause
	Where     Expr
	From      *FromClause // for UPDATE ... FROM ... JOIN
	Returning []SelectExpr
}

// DeleteStmt represents DELETE FROM.
type DeleteStmt struct {
	Table     string
	Alias     string
	Where     Expr
	Returning []SelectExpr
}

// UpsertStmt represents UPSERT INTO.
type UpsertStmt struct {
	Table          string
	Columns        []string
	Values         [][]Expr
	ConflictColumn string
	SetClauses     []SetClause
	DoNothing      bool
}

// MergeStmt represents MERGE INTO.
type MergeStmt struct {
	Target      string
	TargetAlias string
	Source      string
	SourceAlias string
	On          Expr
	WhenClauses []MergeWhen
}

// MergeWhen is a WHEN clause inside MERGE.
type MergeWhen struct {
	Matched       bool   // true = WHEN MATCHED, false = WHEN NOT MATCHED
	BySource      bool   // WHEN NOT MATCHED BY SOURCE
	Action        string // UPDATE | INSERT | DELETE
	Sets          []SetClause
	InsertColumns []string
	InsertValues  []Expr
}

// ---- DQL Statement ----

// CTEClause is a single WITH name [(cols)] AS (query) clause.
type CTEClause struct {
	Name      string
	Columns   []string // optional column list
	Recursive bool
	Query     *SelectStmt
}

// SelectStmt represents SELECT (with optional leading WITH/WITH RECURSIVE).
type SelectStmt struct {
	CTEs     []CTEClause
	Distinct bool
	Columns  []SelectExpr
	From     *FromClause
	Where    Expr
	GroupBy  []Expr
	Having   Expr
	OrderBy  []OrderByClause
	Limit    Expr
	Offset   Expr
	Unions   []UnionClause
}

// SelectExpr is a single item in a SELECT list.
type SelectExpr struct {
	Expr  Expr
	Alias string
	Star  bool // SELECT *
}

// FromClause holds the primary table reference and any joins.
type FromClause struct {
	Table   string
	Alias   string
	Joins   []JoinClause
	Derived *SelectStmt // for derived tables: (SELECT ...) AS alias
}

// JoinClause is a single JOIN in a FROM clause.
type JoinClause struct {
	Type    JoinType
	Table   string
	Alias   string
	On      Expr
	Derived *SelectStmt
}

// JoinType enumerates join varieties.
type JoinType int

const (
	JoinInner JoinType = iota
	JoinLeft
	JoinRight
	JoinFull
	JoinCross
	JoinNatural
)

// OrderByClause is a single ORDER BY item.
type OrderByClause struct {
	Expr Expr
	Desc bool
}

// UnionClause pairs a SELECT with UNION/INTERSECT/EXCEPT.
type UnionClause struct {
	Op    string // UNION | INTERSECT | EXCEPT
	All   bool
	Query *SelectStmt
}

// ---- TCL Statements ----

// BeginStmt represents BEGIN.
type BeginStmt struct{ Isolation string }

// CommitStmt represents COMMIT.
type CommitStmt struct{}

// RollbackStmt represents ROLLBACK.
type RollbackStmt struct{ Savepoint string }

// SavepointStmt represents SAVEPOINT.
type SavepointStmt struct{ Name string }

// ReleaseStmt represents RELEASE SAVEPOINT.
type ReleaseStmt struct{ Name string }

// ---- DCL Statements ----

// GrantStmt represents GRANT.
type GrantStmt struct {
	Privileges []string
	Object     string
	To         string
	WithGrant  bool
}

// RevokeStmt represents REVOKE.
type RevokeStmt struct {
	Privileges []string
	Object     string
	From       string
}

// CreateUserStmt represents CREATE USER.
type CreateUserStmt struct {
	Name     string
	Password string
}

// DropUserStmt represents DROP USER.
type DropUserStmt struct{ Name string }

// AlterUserStmt represents ALTER USER.
type AlterUserStmt struct {
	Name     string
	Password string
}

// ---- Utility Statements ----

// UseStmt represents USE dbname.
type UseStmt struct{ Database string }

// ShowStmt represents SHOW DATABASES / TABLES / INDEXES.
type ShowStmt struct{ What string }

// DescribeStmt represents DESCRIBE / DESC tablename.
type DescribeStmt struct{ Table string }

// PrintStmt represents PRINT 'message'.
type PrintStmt struct{ Message Expr }

// VacuumStmt represents VACUUM [VERBOSE] [TABLE] [tablename].
type VacuumStmt struct {
	Table   string
	Verbose bool
}

// ---- Column and constraint types ----

// DataTypeSpec holds a parsed column type with optional length/precision.
type DataTypeSpec struct {
	Type      types.DataType
	Length    int // for CHAR(n) / VARCHAR(n)
	Precision int // for DECIMAL(p,s)
	Scale     int
}

// FKAction enumerates ON DELETE / ON UPDATE actions.
type FKAction int

const (
	FKRestrict FKAction = iota
	FKCascade
	FKSetNull
	FKSetDefault
	FKNoAction
)

// FKRef describes a foreign-key reference.
type FKRef struct {
	Table    string
	Column   string
	OnDelete FKAction
	OnUpdate FKAction
}

// ColumnDef describes a column in CREATE TABLE.
type ColumnDef struct {
	Name       string
	TypeSpec   DataTypeSpec
	NotNull    bool
	PrimaryKey bool
	Unique     bool
	AutoIncr   bool
	Default    Expr
	Check      Expr
	References *FKRef
}

// TableConstraint is a table-level constraint.
type TableConstraint struct {
	Name    string // optional CONSTRAINT name
	Kind    ConstraintKind
	Columns []string
	Check   Expr
	FK      *FKRef
}

// ConstraintKind enumerates table-level constraint types.
type ConstraintKind int

const (
	ConstraintPrimaryKey ConstraintKind = iota
	ConstraintUnique
	ConstraintCheck
	ConstraintForeignKey
)

// IndexColumn is a column reference in CREATE INDEX.
type IndexColumn struct {
	Name string
	Desc bool
}

// SetClause is a single col = expr in UPDATE SET.
type SetClause struct {
	Column string
	Value  Expr
}

// AlterAction is the marker interface for ALTER TABLE actions.
type AlterAction interface{ alterNode() }

// Alter action implementations.
type AlterAddColumn struct {
	Col ColumnDef
}
type AlterDropColumn struct {
	Name    string
	Cascade bool
}
type AlterRenameColumn struct {
	OldName string
	NewName string
}
type AlterRenameTable struct{ NewName string }
type AlterColumnType struct {
	Column   string
	TypeSpec DataTypeSpec
}
type AlterSetDefault struct {
	Column  string
	Default Expr
}
type AlterDropDefault struct{ Column string }
type AlterSetNotNull struct{ Column string }
type AlterDropNotNull struct{ Column string }
type AlterAddConstraint struct{ Constraint TableConstraint }
type AlterDropConstraint struct{ Name string }

func (*AlterAddColumn) alterNode()      {}
func (*AlterDropColumn) alterNode()     {}
func (*AlterRenameColumn) alterNode()   {}
func (*AlterRenameTable) alterNode()    {}
func (*AlterColumnType) alterNode()     {}
func (*AlterSetDefault) alterNode()     {}
func (*AlterDropDefault) alterNode()    {}
func (*AlterSetNotNull) alterNode()     {}
func (*AlterDropNotNull) alterNode()    {}
func (*AlterAddConstraint) alterNode()  {}
func (*AlterDropConstraint) alterNode() {}

// ---- Expression types ----

func (*LiteralExpr) exprNode()    {}
func (*IdentExpr) exprNode()      {}
func (*QualifiedIdent) exprNode() {}
func (*BinaryExpr) exprNode()     {}
func (*UnaryExpr) exprNode()      {}
func (*CallExpr) exprNode()       {}
func (*CastExpr) exprNode()       {}
func (*IsNullExpr) exprNode()     {}
func (*InExpr) exprNode()         {}
func (*BetweenExpr) exprNode()    {}
func (*LikeExpr) exprNode()       {}
func (*ExistsExpr) exprNode()     {}
func (*SubQueryExpr) exprNode()   {}
func (*CaseExpr) exprNode()       {}
func (*JsonAccessExpr) exprNode() {}
func (*StarExpr) exprNode()       {}

// LiteralExpr holds a constant value.
type LiteralExpr struct{ Value types.Value }

// IdentExpr holds a plain identifier (column or table name).
type IdentExpr struct{ Name string }

// QualifiedIdent holds table.column.
type QualifiedIdent struct{ Table, Column string }

// BinaryExpr is a binary operation.
type BinaryExpr struct {
	Left  Expr
	Op    string
	Right Expr
}

// UnaryExpr is a unary operation.
type UnaryExpr struct {
	Op   string
	Expr Expr
}

// CallExpr is a function or aggregate call.
type CallExpr struct {
	Name     string
	Args     []Expr
	Distinct bool // COUNT(DISTINCT ...)
	Star     bool // COUNT(*)
}

// CastExpr is CAST(expr AS type).
type CastExpr struct {
	Expr     Expr
	TypeSpec DataTypeSpec
}

// IsNullExpr is expr IS [NOT] NULL.
type IsNullExpr struct {
	Expr  Expr
	IsNot bool
}

// InExpr is expr [NOT] IN (list | subquery).
type InExpr struct {
	Expr     Expr
	List     []Expr
	SubQuery *SelectStmt
	IsNot    bool
}

// BetweenExpr is expr [NOT] BETWEEN low AND high.
type BetweenExpr struct {
	Expr  Expr
	Low   Expr
	High  Expr
	IsNot bool
}

// LikeExpr is expr [NOT] LIKE pattern.
type LikeExpr struct {
	Expr    Expr
	Pattern Expr
	IsNot   bool
}

// ExistsExpr is EXISTS (subquery).
type ExistsExpr struct{ SubQuery *SelectStmt }

// SubQueryExpr is a scalar subquery used as an expression.
type SubQueryExpr struct{ Query *SelectStmt }

// CaseExpr is CASE [input] WHEN ... THEN ... ELSE ... END.
type CaseExpr struct {
	Input Expr // nil for searched CASE
	Whens []WhenClause
	Else  Expr
}

// WhenClause is a single WHEN ... THEN ... inside CASE.
type WhenClause struct {
	Condition Expr
	Result    Expr
}

// JsonAccessExpr is col->'key' or col->>'key'.
type JsonAccessExpr struct {
	Expr   Expr
	Key    Expr
	AsText bool // true for ->>
}

// StarExpr represents the bare * wildcard.
type StarExpr struct{}

// WindowSpec describes the OVER (PARTITION BY ... ORDER BY ...) clause.
type WindowSpec struct {
	PartitionBy []Expr
	OrderBy     []OrderByClause
}

// WindowExpr wraps a function call with an OVER clause.
type WindowExpr struct {
	Func *CallExpr
	Over WindowSpec
}

func (*WindowExpr) exprNode() {}

// SprintExpr renders expr back to an OQL source string.
// Used to serialise CHECK constraint expressions for storage.
func SprintExpr(e Expr) string {
	if e == nil {
		return ""
	}
	switch n := e.(type) {
	case *LiteralExpr:
		switch n.Value.Kind {
		case types.KindNull:
			return "NULL"
		case types.KindBool:
			if n.Value.IntVal != 0 {
				return "TRUE"
			}
			return "FALSE"
		case types.KindInt:
			return strconv.FormatInt(n.Value.IntVal, 10)
		case types.KindFloat:
			return strconv.FormatFloat(n.Value.FltVal, 'g', -1, 64)
		case types.KindString:
			return "'" + strings.ReplaceAll(n.Value.StrVal, "'", "''") + "'"
		}
		return n.Value.String()
	case *IdentExpr:
		return n.Name
	case *QualifiedIdent:
		return n.Table + "." + n.Column
	case *BinaryExpr:
		return "(" + SprintExpr(n.Left) + " " + n.Op + " " + SprintExpr(n.Right) + ")"
	case *UnaryExpr:
		return n.Op + SprintExpr(n.Expr)
	case *IsNullExpr:
		if n.IsNot {
			return SprintExpr(n.Expr) + " IS NOT NULL"
		}
		return SprintExpr(n.Expr) + " IS NULL"
	case *BetweenExpr:
		not := ""
		if n.IsNot {
			not = " NOT"
		}
		return SprintExpr(n.Expr) + not + " BETWEEN " + SprintExpr(n.Low) + " AND " + SprintExpr(n.High)
	case *LikeExpr:
		not := ""
		if n.IsNot {
			not = " NOT"
		}
		return SprintExpr(n.Expr) + not + " LIKE " + SprintExpr(n.Pattern)
	case *InExpr:
		not := ""
		if n.IsNot {
			not = " NOT"
		}
		parts := make([]string, len(n.List))
		for i, item := range n.List {
			parts[i] = SprintExpr(item)
		}
		return SprintExpr(n.Expr) + not + " IN (" + strings.Join(parts, ", ") + ")"
	case *CallExpr:
		if n.Star {
			return n.Name + "(*)"
		}
		args := make([]string, len(n.Args))
		for i, a := range n.Args {
			args[i] = SprintExpr(a)
		}
		dist := ""
		if n.Distinct {
			dist = "DISTINCT "
		}
		return n.Name + "(" + dist + strings.Join(args, ", ") + ")"
	case *CastExpr:
		return "CAST(" + SprintExpr(n.Expr) + " AS " + dataTypeName(n.TypeSpec.Type) + ")"
	case *StarExpr:
		return "*"
	}
	return ""
}

// dataTypeName returns the OQL keyword for a DataType.
func dataTypeName(dt types.DataType) string {
	switch dt {
	case types.TypeInt:
		return "INT"
	case types.TypeSmallInt:
		return "SMALLINT"
	case types.TypeFloat:
		return "FLOAT"
	case types.TypeDecimal:
		return "DECIMAL"
	case types.TypeBool:
		return "BOOL"
	case types.TypeChar:
		return "CHAR"
	case types.TypeVarchar:
		return "VARCHAR"
	case types.TypeText:
		return "TEXT"
	case types.TypeBlob:
		return "BLOB"
	case types.TypeDate:
		return "DATE"
	case types.TypeTime:
		return "TIME"
	case types.TypeDatetime:
		return "DATETIME"
	case types.TypeTimestamp:
		return "TIMESTAMP"
	case types.TypeUUID:
		return "UUID"
	case types.TypeJSON:
		return "JSON"
	}
	return "TEXT"
}

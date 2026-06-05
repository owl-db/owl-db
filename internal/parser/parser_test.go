package parser

import (
	"testing"

	"github.com/hemish/owldb/internal/lexer"
	"github.com/hemish/owldb/internal/types"
)

func parse(input string) (Statement, error) {
	toks := lexer.New(input).Tokenise()
	return New(toks).Parse()
}

func parseAll(input string) ([]Statement, error) {
	toks := lexer.New(input).Tokenise()
	return New(toks).ParseAll()
}

// ---- SELECT ----

func TestSelectStar(t *testing.T) {
	stmt, err := parse("SELECT * FROM users")
	if err != nil {
		t.Fatal(err)
	}
	sel, ok := stmt.(*SelectStmt)
	if !ok {
		t.Fatal("expected *SelectStmt")
	}
	if sel.From.Table != "users" {
		t.Fatalf("expected table 'users', got %q", sel.From.Table)
	}
	if !sel.Columns[0].Star {
		t.Fatal("expected Star column")
	}
}

func TestSelectWithAlias(t *testing.T) {
	stmt, err := parse("SELECT name AS full_name FROM employees")
	if err != nil {
		t.Fatal(err)
	}
	sel := stmt.(*SelectStmt)
	if sel.Columns[0].Alias != "full_name" {
		t.Fatalf("expected alias 'full_name', got %q", sel.Columns[0].Alias)
	}
}

func TestSelectWhere(t *testing.T) {
	stmt, err := parse("SELECT id FROM t WHERE age > 18")
	if err != nil {
		t.Fatal(err)
	}
	sel := stmt.(*SelectStmt)
	if sel.Where == nil {
		t.Fatal("expected WHERE clause")
	}
	be := sel.Where.(*BinaryExpr)
	if be.Op != ">" {
		t.Fatalf("expected '>', got %q", be.Op)
	}
}

func TestSelectDistinct(t *testing.T) {
	stmt, err := parse("SELECT DISTINCT col FROM t")
	if err != nil {
		t.Fatal(err)
	}
	if !stmt.(*SelectStmt).Distinct {
		t.Fatal("expected Distinct=true")
	}
}

func TestSelectOrderByLimit(t *testing.T) {
	stmt, err := parse("SELECT * FROM t ORDER BY name DESC LIMIT 10 OFFSET 5")
	if err != nil {
		t.Fatal(err)
	}
	sel := stmt.(*SelectStmt)
	if len(sel.OrderBy) != 1 || !sel.OrderBy[0].Desc {
		t.Fatal("expected DESC order")
	}
	if sel.Limit == nil || sel.Offset == nil {
		t.Fatal("expected LIMIT and OFFSET")
	}
}

func TestSelectGroupByHaving(t *testing.T) {
	stmt, err := parse("SELECT dept, COUNT(*) FROM emp GROUP BY dept HAVING COUNT(*) > 5")
	if err != nil {
		t.Fatal(err)
	}
	sel := stmt.(*SelectStmt)
	if len(sel.GroupBy) != 1 {
		t.Fatal("expected 1 GROUP BY expr")
	}
	if sel.Having == nil {
		t.Fatal("expected HAVING")
	}
}

func TestSelectJoin(t *testing.T) {
	stmt, err := parse("SELECT u.name, o.total FROM users u INNER JOIN orders o ON u.id = o.user_id")
	if err != nil {
		t.Fatal(err)
	}
	sel := stmt.(*SelectStmt)
	if len(sel.From.Joins) != 1 {
		t.Fatalf("expected 1 join, got %d", len(sel.From.Joins))
	}
	if sel.From.Joins[0].Type != JoinInner {
		t.Fatal("expected INNER join")
	}
}

func TestSelectLeftJoin(t *testing.T) {
	stmt, err := parse("SELECT * FROM a LEFT JOIN b ON a.id = b.id")
	if err != nil {
		t.Fatal(err)
	}
	sel := stmt.(*SelectStmt)
	if sel.From.Joins[0].Type != JoinLeft {
		t.Fatal("expected LEFT join")
	}
}

func TestSelectUnion(t *testing.T) {
	stmt, err := parse("SELECT name FROM a UNION SELECT name FROM b")
	if err != nil {
		t.Fatal(err)
	}
	sel := stmt.(*SelectStmt)
	if len(sel.Unions) != 1 || sel.Unions[0].Op != "UNION" {
		t.Fatal("expected UNION clause")
	}
}

func TestSelectSubquery(t *testing.T) {
	stmt, err := parse("SELECT * FROM users WHERE id IN (SELECT user_id FROM orders)")
	if err != nil {
		t.Fatal(err)
	}
	sel := stmt.(*SelectStmt)
	inExpr, ok := sel.Where.(*InExpr)
	if !ok {
		t.Fatal("expected InExpr")
	}
	if inExpr.SubQuery == nil {
		t.Fatal("expected subquery")
	}
}

// ---- INSERT ----

func TestInsertValues(t *testing.T) {
	stmt, err := parse("INSERT INTO users (name, age) VALUES ('Alice', 30)")
	if err != nil {
		t.Fatal(err)
	}
	ins := stmt.(*InsertStmt)
	if ins.Table != "users" {
		t.Fatalf("expected table 'users', got %q", ins.Table)
	}
	if len(ins.Columns) != 2 {
		t.Fatalf("expected 2 columns, got %d", len(ins.Columns))
	}
	if len(ins.Values) != 1 || len(ins.Values[0]) != 2 {
		t.Fatal("expected 1 row with 2 values")
	}
}

func TestInsertMultiRow(t *testing.T) {
	stmt, err := parse("INSERT INTO t (a, b) VALUES (1, 2), (3, 4)")
	if err != nil {
		t.Fatal(err)
	}
	ins := stmt.(*InsertStmt)
	if len(ins.Values) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(ins.Values))
	}
}

// ---- UPDATE ----

func TestUpdate(t *testing.T) {
	stmt, err := parse("UPDATE users SET name = 'Bob', age = 25 WHERE id = 1")
	if err != nil {
		t.Fatal(err)
	}
	upd := stmt.(*UpdateStmt)
	if upd.Table != "users" {
		t.Fatalf("expected 'users', got %q", upd.Table)
	}
	if len(upd.Sets) != 2 {
		t.Fatalf("expected 2 SET clauses, got %d", len(upd.Sets))
	}
	if upd.Where == nil {
		t.Fatal("expected WHERE")
	}
}

// ---- DELETE ----

func TestDelete(t *testing.T) {
	stmt, err := parse("DELETE FROM users WHERE id = 5")
	if err != nil {
		t.Fatal(err)
	}
	del := stmt.(*DeleteStmt)
	if del.Table != "users" {
		t.Fatal("expected 'users'")
	}
	if del.Where == nil {
		t.Fatal("expected WHERE")
	}
}

// ---- DDL ----

func TestCreateTable(t *testing.T) {
	stmt, err := parse(`CREATE TABLE users (
		id INT PRIMARY KEY AUTOINCR NOT NULL,
		name VARCHAR(100) NOT NULL,
		age INT
	)`)
	if err != nil {
		t.Fatal(err)
	}
	ct := stmt.(*CreateTableStmt)
	if ct.Name != "users" {
		t.Fatalf("expected 'users', got %q", ct.Name)
	}
	if len(ct.Columns) != 3 {
		t.Fatalf("expected 3 columns, got %d", len(ct.Columns))
	}
	if !ct.Columns[0].PrimaryKey {
		t.Fatal("expected PrimaryKey on id")
	}
	if !ct.Columns[0].AutoIncr {
		t.Fatal("expected AutoIncr on id")
	}
}

func TestCreateTableIfNotExists(t *testing.T) {
	stmt, err := parse("CREATE TABLE IF NOT EXISTS t (id INT)")
	if err != nil {
		t.Fatal(err)
	}
	if !stmt.(*CreateTableStmt).IfNotExists {
		t.Fatal("expected IfNotExists=true")
	}
}

func TestDropTable(t *testing.T) {
	stmt, err := parse("DROP TABLE IF EXISTS users CASCADE")
	if err != nil {
		t.Fatal(err)
	}
	dt := stmt.(*DropTableStmt)
	if !dt.IfExists || !dt.Cascade {
		t.Fatal("expected IfExists and Cascade")
	}
}

func TestAlterTableAddColumn(t *testing.T) {
	stmt, err := parse("ALTER TABLE users ADD COLUMN email VARCHAR(200)")
	if err != nil {
		t.Fatal(err)
	}
	at := stmt.(*AlterTableStmt)
	add, ok := at.Action.(*AlterAddColumn)
	if !ok {
		t.Fatal("expected AlterAddColumn")
	}
	if add.Col.Name != "email" {
		t.Fatalf("expected 'email', got %q", add.Col.Name)
	}
}

func TestAlterTableRenameColumn(t *testing.T) {
	stmt, err := parse("ALTER TABLE users RENAME COLUMN old_name TO new_name")
	if err != nil {
		t.Fatal(err)
	}
	at := stmt.(*AlterTableStmt)
	rc := at.Action.(*AlterRenameColumn)
	if rc.OldName != "old_name" || rc.NewName != "new_name" {
		t.Fatalf("unexpected: %+v", rc)
	}
}

func TestCreateIndex(t *testing.T) {
	stmt, err := parse("CREATE UNIQUE INDEX idx_email ON users (email ASC)")
	if err != nil {
		t.Fatal(err)
	}
	ci := stmt.(*CreateIndexStmt)
	if !ci.Unique {
		t.Fatal("expected Unique=true")
	}
	if ci.TableName != "users" {
		t.Fatalf("expected 'users', got %q", ci.TableName)
	}
}

func TestCreateDatabase(t *testing.T) {
	stmt, err := parse("CREATE DATABASE mydb")
	if err != nil {
		t.Fatal(err)
	}
	if stmt.(*CreateDatabaseStmt).Name != "mydb" {
		t.Fatal("expected 'mydb'")
	}
}

func TestDropDatabase(t *testing.T) {
	stmt, err := parse("DROP DATABASE IF EXISTS mydb")
	if err != nil {
		t.Fatal(err)
	}
	dd := stmt.(*DropDatabaseStmt)
	if !dd.IfExists || dd.Name != "mydb" {
		t.Fatalf("unexpected: %+v", dd)
	}
}

func TestTruncate(t *testing.T) {
	stmt, err := parse("TRUNCATE TABLE logs RESTART IDENTITY")
	if err != nil {
		t.Fatal(err)
	}
	tr := stmt.(*TruncateTableStmt)
	if !tr.RestartIdentity {
		t.Fatal("expected RestartIdentity=true")
	}
}

// ---- TCL ----

func TestBegin(t *testing.T) {
	stmt, err := parse("BEGIN")
	if err != nil {
		t.Fatal(err)
	}
	_ = stmt.(*BeginStmt)
}

func TestCommit(t *testing.T) {
	stmt, err := parse("COMMIT")
	if err != nil {
		t.Fatal(err)
	}
	_ = stmt.(*CommitStmt)
}

func TestRollback(t *testing.T) {
	stmt, err := parse("ROLLBACK")
	if err != nil {
		t.Fatal(err)
	}
	_ = stmt.(*RollbackStmt)
}

func TestSavepoint(t *testing.T) {
	stmt, err := parse("SAVEPOINT sp1")
	if err != nil {
		t.Fatal(err)
	}
	if stmt.(*SavepointStmt).Name != "sp1" {
		t.Fatal("expected sp1")
	}
}

func TestRollbackToSavepoint(t *testing.T) {
	stmt, err := parse("ROLLBACK TO sp1")
	if err != nil {
		t.Fatal(err)
	}
	if stmt.(*RollbackStmt).Savepoint != "sp1" {
		t.Fatal("expected sp1")
	}
}

// ---- DCL ----

func TestGrant(t *testing.T) {
	stmt, err := parse("GRANT SELECT, INSERT ON users TO alice")
	if err != nil {
		t.Fatal(err)
	}
	g := stmt.(*GrantStmt)
	if len(g.Privileges) != 2 {
		t.Fatalf("expected 2 privileges, got %d", len(g.Privileges))
	}
	if g.Object != "users" || g.To != "alice" {
		t.Fatalf("unexpected grant: %+v", g)
	}
}

func TestRevoke(t *testing.T) {
	stmt, err := parse("REVOKE INSERT ON users FROM alice")
	if err != nil {
		t.Fatal(err)
	}
	r := stmt.(*RevokeStmt)
	if r.From != "alice" || r.Object != "users" {
		t.Fatalf("unexpected revoke: %+v", r)
	}
}

// ---- Utility ----

func TestUse(t *testing.T) {
	stmt, err := parse("USE mydb")
	if err != nil {
		t.Fatal(err)
	}
	if stmt.(*UseStmt).Database != "mydb" {
		t.Fatal("expected 'mydb'")
	}
}

func TestShowDatabases(t *testing.T) {
	stmt, err := parse("SHOW DATABASES")
	if err != nil {
		t.Fatal(err)
	}
	_ = stmt.(*ShowStmt)
}

func TestDescribe(t *testing.T) {
	stmt, err := parse("DESCRIBE users")
	if err != nil {
		t.Fatal(err)
	}
	if stmt.(*DescribeStmt).Table != "users" {
		t.Fatal("expected 'users'")
	}
}

func TestPrint(t *testing.T) {
	stmt, err := parse("PRINT 'hello'")
	if err != nil {
		t.Fatal(err)
	}
	ps := stmt.(*PrintStmt)
	lit := ps.Message.(*LiteralExpr)
	if lit.Value.StrVal != "hello" {
		t.Fatal("expected 'hello'")
	}
}

// ---- Expressions ----

func TestExprPrecedence(t *testing.T) {
	// 1 + 2 * 3 should parse as 1 + (2 * 3)
	stmt, err := parse("SELECT 1 + 2 * 3 FROM t")
	if err != nil {
		t.Fatal(err)
	}
	sel := stmt.(*SelectStmt)
	outer, ok := sel.Columns[0].Expr.(*BinaryExpr)
	if !ok {
		t.Fatal("expected BinaryExpr")
	}
	if outer.Op != "+" {
		t.Fatalf("expected +, got %q", outer.Op)
	}
	_, ok = outer.Right.(*BinaryExpr)
	if !ok {
		t.Fatal("expected right to be BinaryExpr (2 * 3)")
	}
}

func TestExprIsNull(t *testing.T) {
	stmt, err := parse("SELECT * FROM t WHERE col IS NOT NULL")
	if err != nil {
		t.Fatal(err)
	}
	sel := stmt.(*SelectStmt)
	isn, ok := sel.Where.(*IsNullExpr)
	if !ok {
		t.Fatal("expected IsNullExpr")
	}
	if !isn.IsNot {
		t.Fatal("expected IsNot=true")
	}
}

func TestExprBetween(t *testing.T) {
	stmt, err := parse("SELECT * FROM t WHERE age BETWEEN 18 AND 65")
	if err != nil {
		t.Fatal(err)
	}
	sel := stmt.(*SelectStmt)
	_, ok := sel.Where.(*BetweenExpr)
	if !ok {
		t.Fatalf("expected BetweenExpr, got %T", sel.Where)
	}
}

func TestExprLike(t *testing.T) {
	stmt, err := parse("SELECT * FROM t WHERE name LIKE 'A%'")
	if err != nil {
		t.Fatal(err)
	}
	sel := stmt.(*SelectStmt)
	_, ok := sel.Where.(*LikeExpr)
	if !ok {
		t.Fatal("expected LikeExpr")
	}
}

func TestExprCase(t *testing.T) {
	stmt, err := parse("SELECT CASE WHEN age < 18 THEN 'minor' ELSE 'adult' END FROM t")
	if err != nil {
		t.Fatal(err)
	}
	sel := stmt.(*SelectStmt)
	_, ok := sel.Columns[0].Expr.(*CaseExpr)
	if !ok {
		t.Fatal("expected CaseExpr")
	}
}

func TestExprCast(t *testing.T) {
	stmt, err := parse("SELECT CAST(price AS INT) FROM t")
	if err != nil {
		t.Fatal(err)
	}
	sel := stmt.(*SelectStmt)
	cast, ok := sel.Columns[0].Expr.(*CastExpr)
	if !ok {
		t.Fatal("expected CastExpr")
	}
	if cast.TypeSpec.Type != types.TypeInt {
		t.Fatal("expected TypeInt")
	}
}

func TestExprDblColonCast(t *testing.T) {
	stmt, err := parse("SELECT val::FLOAT FROM t")
	if err != nil {
		t.Fatal(err)
	}
	sel := stmt.(*SelectStmt)
	cast, ok := sel.Columns[0].Expr.(*CastExpr)
	if !ok {
		t.Fatal("expected CastExpr from ::")
	}
	if cast.TypeSpec.Type != types.TypeFloat {
		t.Fatal("expected TypeFloat")
	}
}

func TestExprQualifiedIdent(t *testing.T) {
	stmt, err := parse("SELECT u.name FROM users u")
	if err != nil {
		t.Fatal(err)
	}
	sel := stmt.(*SelectStmt)
	qi, ok := sel.Columns[0].Expr.(*QualifiedIdent)
	if !ok {
		t.Fatal("expected QualifiedIdent")
	}
	if qi.Table != "u" || qi.Column != "name" {
		t.Fatalf("unexpected: %+v", qi)
	}
}

func TestParseAll(t *testing.T) {
	stmts, err := parseAll("SELECT 1; SELECT 2; SELECT 3;")
	if err != nil {
		t.Fatal(err)
	}
	if len(stmts) != 3 {
		t.Fatalf("expected 3 statements, got %d", len(stmts))
	}
}

func TestSyntaxError(t *testing.T) {
	_, err := parse("SELECT FROM")
	if err == nil {
		t.Fatal("expected parse error")
	}
}

func TestExprUnaryNot(t *testing.T) {
	stmt, err := parse("SELECT * FROM t WHERE NOT active")
	if err != nil {
		t.Fatal(err)
	}
	sel := stmt.(*SelectStmt)
	ue, ok := sel.Where.(*UnaryExpr)
	if !ok {
		t.Fatal("expected UnaryExpr")
	}
	if ue.Op != "NOT" {
		t.Fatal("expected NOT")
	}
}

func TestUpsert(t *testing.T) {
	stmt, err := parse(`UPSERT INTO users (id, name) VALUES (1, 'Alice') ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name`)
	if err != nil {
		t.Fatal(err)
	}
	up := stmt.(*UpsertStmt)
	if up.Table != "users" {
		t.Fatal("expected 'users'")
	}
	if up.ConflictColumn != "id" {
		t.Fatalf("expected conflict on 'id', got %q", up.ConflictColumn)
	}
}

func TestForeignKeyConstraint(t *testing.T) {
	stmt, err := parse(`CREATE TABLE orders (
		id INT PRIMARY KEY,
		user_id INT REFERENCES users(id) ON DELETE CASCADE
	)`)
	if err != nil {
		t.Fatal(err)
	}
	ct := stmt.(*CreateTableStmt)
	fk := ct.Columns[1].References
	if fk == nil {
		t.Fatal("expected FK reference")
	}
	if fk.Table != "users" || fk.Column != "id" {
		t.Fatalf("unexpected FK: %+v", fk)
	}
	if fk.OnDelete != FKCascade {
		t.Fatal("expected ON DELETE CASCADE")
	}
}

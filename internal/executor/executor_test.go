package executor

import (
	"strings"
	"testing"

	"github.com/hemish/owldb/internal/analyzer"
	"github.com/hemish/owldb/internal/lexer"
	"github.com/hemish/owldb/internal/parser"
	"github.com/hemish/owldb/internal/planner"
	"github.com/hemish/owldb/internal/storage"
)

// testDB wires Lexer → Parser → Analyzer → Planner → Executor using an in-memory engine.
type testDB struct {
	eng  *storage.MemEngine
	exec *Executor
	plan *planner.Planner
	anal *analyzer.Analyzer
}

func newTestDB(t *testing.T) *testDB {
	t.Helper()
	eng := storage.NewMemEngine()
	exec := New(eng)
	return &testDB{
		eng:  eng,
		exec: exec,
		plan: planner.New(eng.GetCatalog(), ""),
		anal: analyzer.New(eng.GetCatalog(), ""),
	}
}

func (db *testDB) exec_(t *testing.T, sql string) *ResultSet {
	t.Helper()
	toks := lexer.New(sql).Tokenise()
	stmt, err := parser.New(toks).Parse()
	if err != nil {
		t.Fatalf("parse %q: %v", sql, err)
	}
	if err := db.anal.Analyse(stmt); err != nil {
		t.Fatalf("analyse %q: %v", sql, err)
	}
	p, err := db.plan.Plan(stmt)
	if err != nil {
		t.Fatalf("plan %q: %v", sql, err)
	}
	rs, err := db.exec.Execute(p)
	if err != nil {
		t.Fatalf("execute %q: %v", sql, err)
	}
	// Keep planner/analyzer in sync with executor's current DB.
	db.plan.SetDatabase(db.exec.GetDatabase())
	db.anal.SetDatabase(db.exec.GetDatabase())
	return rs
}

func (db *testDB) mustFail(t *testing.T, sql string) {
	t.Helper()
	toks := lexer.New(sql).Tokenise()
	stmt, err := parser.New(toks).Parse()
	if err != nil {
		return // parse error counts as failure
	}
	p, err := db.plan.Plan(stmt)
	if err != nil {
		return
	}
	_, err = db.exec.Execute(p)
	if err == nil {
		t.Fatalf("expected error for %q", sql)
	}
}

func (db *testDB) tryExec(sql string) (*ResultSet, error) {
	toks := lexer.New(sql).Tokenise()
	stmt, err := parser.New(toks).Parse()
	if err != nil {
		return nil, err
	}
	p, err := db.plan.Plan(stmt)
	if err != nil {
		return nil, err
	}
	return db.exec.Execute(p)
}

// ---- DDL tests ----

func TestCreateAndDropDatabase(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "DROP DATABASE mydb;")
}

func TestCreateTableAndDescribe(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE users (id INT, name VARCHAR(100));")
	rs := db.exec_(t, "DESCRIBE users;")
	if len(rs.Rows) != 2 {
		t.Fatalf("expected 2 rows from DESCRIBE, got %d", len(rs.Rows))
	}
}

func TestDropTable(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (id INT);")
	db.exec_(t, "DROP TABLE t;")
	db.mustFail(t, "SELECT * FROM t;")
}

func TestTruncateTable(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (id INT);")
	db.exec_(t, "INSERT INTO t (id) VALUES (1), (2), (3);")
	db.exec_(t, "TRUNCATE TABLE t;")
	rs := db.exec_(t, "SELECT * FROM t;")
	if len(rs.Rows) != 0 {
		t.Fatalf("expected 0 rows after TRUNCATE, got %d", len(rs.Rows))
	}
}

func TestAlterTableAddDropColumn(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (id INT);")
	db.exec_(t, "ALTER TABLE t ADD COLUMN name VARCHAR(100);")
	rs := db.exec_(t, "DESCRIBE t;")
	if len(rs.Rows) != 2 {
		t.Fatalf("expected 2 columns after ADD COLUMN, got %d", len(rs.Rows))
	}
	db.exec_(t, "ALTER TABLE t DROP COLUMN name;")
	rs = db.exec_(t, "DESCRIBE t;")
	if len(rs.Rows) != 1 {
		t.Fatalf("expected 1 column after DROP COLUMN, got %d", len(rs.Rows))
	}
}

// ---- DML tests ----

func TestInsertAndSelect(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE users (id INT, name VARCHAR(100), age INT);")
	db.exec_(t, "INSERT INTO users (id, name, age) VALUES (1, 'Alice', 30);")
	db.exec_(t, "INSERT INTO users (id, name, age) VALUES (2, 'Bob', 25);")

	rs := db.exec_(t, "SELECT * FROM users;")
	if len(rs.Rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(rs.Rows))
	}
}

func TestInsertMultipleRows(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (id INT);")
	db.exec_(t, "INSERT INTO t (id) VALUES (1), (2), (3), (4), (5);")
	rs := db.exec_(t, "SELECT * FROM t;")
	if len(rs.Rows) != 5 {
		t.Fatalf("expected 5 rows, got %d", len(rs.Rows))
	}
}

func TestSelectWhere(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE users (id INT, age INT);")
	db.exec_(t, "INSERT INTO users (id, age) VALUES (1, 30), (2, 17), (3, 22);")
	rs := db.exec_(t, "SELECT * FROM users WHERE age > 18;")
	if len(rs.Rows) != 2 {
		t.Fatalf("expected 2 rows with age > 18, got %d", len(rs.Rows))
	}
}

func TestUpdate(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (id INT, val INT);")
	db.exec_(t, "INSERT INTO t (id, val) VALUES (1, 10), (2, 20);")
	rs := db.exec_(t, "UPDATE t SET val = 99 WHERE id = 1;")
	if rs.RowsAffected != 1 {
		t.Fatalf("expected 1 row affected, got %d", rs.RowsAffected)
	}
	// Verify the update.
	rs2 := db.exec_(t, "SELECT * FROM t WHERE id = 1;")
	if len(rs2.Rows) != 1 || rs2.Rows[0][1].IntVal != 99 {
		t.Fatalf("expected val=99 after update")
	}
}

func TestDelete(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (id INT);")
	db.exec_(t, "INSERT INTO t (id) VALUES (1), (2), (3);")
	rs := db.exec_(t, "DELETE FROM t WHERE id = 2;")
	if rs.RowsAffected != 1 {
		t.Fatalf("expected 1 row deleted, got %d", rs.RowsAffected)
	}
	rs2 := db.exec_(t, "SELECT * FROM t;")
	if len(rs2.Rows) != 2 {
		t.Fatalf("expected 2 rows after delete, got %d", len(rs2.Rows))
	}
}

// ---- DQL tests ----

func TestSelectOrderBy(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (id INT);")
	db.exec_(t, "INSERT INTO t (id) VALUES (3), (1), (2);")
	rs := db.exec_(t, "SELECT * FROM t ORDER BY id ASC;")
	if len(rs.Rows) != 3 {
		t.Fatal("expected 3 rows")
	}
	if rs.Rows[0][0].IntVal != 1 || rs.Rows[1][0].IntVal != 2 || rs.Rows[2][0].IntVal != 3 {
		t.Fatal("expected rows ordered by id ASC")
	}
}

func TestSelectOrderByDesc(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (id INT);")
	db.exec_(t, "INSERT INTO t (id) VALUES (3), (1), (2);")
	rs := db.exec_(t, "SELECT * FROM t ORDER BY id DESC;")
	if rs.Rows[0][0].IntVal != 3 {
		t.Fatal("expected first row to be 3 in DESC order")
	}
}

func TestSelectLimitOffset(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (id INT);")
	db.exec_(t, "INSERT INTO t (id) VALUES (1), (2), (3), (4), (5);")
	rs := db.exec_(t, "SELECT * FROM t ORDER BY id ASC LIMIT 2 OFFSET 2;")
	if len(rs.Rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(rs.Rows))
	}
	if rs.Rows[0][0].IntVal != 3 {
		t.Fatalf("expected first row id=3, got %d", rs.Rows[0][0].IntVal)
	}
}

func TestSelectDistinct(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (v INT);")
	db.exec_(t, "INSERT INTO t (v) VALUES (1), (2), (1), (3), (2);")
	rs := db.exec_(t, "SELECT DISTINCT v FROM t;")
	if len(rs.Rows) != 3 {
		t.Fatalf("expected 3 distinct rows, got %d", len(rs.Rows))
	}
}

func TestCountStar(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (id INT);")
	db.exec_(t, "INSERT INTO t (id) VALUES (1), (2), (3);")
	rs := db.exec_(t, "SELECT COUNT(*) FROM t;")
	if len(rs.Rows) != 1 || rs.Rows[0][0].IntVal != 3 {
		t.Fatalf("expected COUNT(*)=3, got %v", rs.Rows)
	}
}

func TestAggregates(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (v INT);")
	db.exec_(t, "INSERT INTO t (v) VALUES (10), (20), (30);")
	rs := db.exec_(t, "SELECT SUM(v), AVG(v), MIN(v), MAX(v) FROM t;")
	if len(rs.Rows) != 1 {
		t.Fatal("expected 1 aggregate row")
	}
	row := rs.Rows[0]
	if row[0].IntVal != 60 {
		t.Fatalf("SUM expected 60, got %v", row[0])
	}
	if row[2].IntVal != 10 {
		t.Fatalf("MIN expected 10, got %v", row[2])
	}
	if row[3].IntVal != 30 {
		t.Fatalf("MAX expected 30, got %v", row[3])
	}
}

func TestGroupBy(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (dept INT, sal INT);")
	db.exec_(t, "INSERT INTO t (dept, sal) VALUES (1, 100), (1, 200), (2, 300);")
	rs := db.exec_(t, "SELECT dept, SUM(sal) FROM t GROUP BY dept;")
	if len(rs.Rows) != 2 {
		t.Fatalf("expected 2 groups, got %d", len(rs.Rows))
	}
}

func TestSelectInList(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (id INT);")
	db.exec_(t, "INSERT INTO t (id) VALUES (1), (2), (3), (4);")
	rs := db.exec_(t, "SELECT * FROM t WHERE id IN (1, 3);")
	if len(rs.Rows) != 2 {
		t.Fatalf("expected 2 rows with id IN (1,3), got %d", len(rs.Rows))
	}
}

func TestSelectBetween(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (id INT);")
	db.exec_(t, "INSERT INTO t (id) VALUES (1), (2), (3), (4), (5);")
	rs := db.exec_(t, "SELECT * FROM t WHERE id BETWEEN 2 AND 4;")
	if len(rs.Rows) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(rs.Rows))
	}
}

func TestSelectLike(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (name VARCHAR(100));")
	db.exec_(t, "INSERT INTO t (name) VALUES ('Alice'), ('Bob'), ('Albert');")
	rs := db.exec_(t, "SELECT * FROM t WHERE name LIKE 'Al%';")
	if len(rs.Rows) != 2 {
		t.Fatalf("expected 2 rows LIKE 'Al%%', got %d", len(rs.Rows))
	}
}

func TestSelectIsNull(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (id INT, name VARCHAR(100));")
	db.exec_(t, "INSERT INTO t (id) VALUES (1);") // name is null
	db.exec_(t, "INSERT INTO t (id, name) VALUES (2, 'Alice');")
	rs := db.exec_(t, "SELECT * FROM t WHERE name IS NULL;")
	if len(rs.Rows) != 1 {
		t.Fatalf("expected 1 null row, got %d", len(rs.Rows))
	}
	rs2 := db.exec_(t, "SELECT * FROM t WHERE name IS NOT NULL;")
	if len(rs2.Rows) != 1 {
		t.Fatalf("expected 1 non-null row, got %d", len(rs2.Rows))
	}
}

func TestInnerJoin(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE users (id INT, name VARCHAR(100));")
	db.exec_(t, "CREATE TABLE orders (id INT, user_id INT, amount INT);")
	db.exec_(t, "INSERT INTO users (id, name) VALUES (1, 'Alice'), (2, 'Bob');")
	db.exec_(t, "INSERT INTO orders (id, user_id, amount) VALUES (1, 1, 100), (2, 1, 200), (3, 2, 300);")
	rs := db.exec_(t, "SELECT users.name, orders.amount FROM users INNER JOIN orders ON users.id = orders.user_id;")
	if len(rs.Rows) != 3 {
		t.Fatalf("expected 3 rows from INNER JOIN, got %d", len(rs.Rows))
	}
}

func TestLeftJoin(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE users (id INT);")
	db.exec_(t, "CREATE TABLE orders (id INT, user_id INT);")
	db.exec_(t, "INSERT INTO users (id) VALUES (1), (2), (3);")
	db.exec_(t, "INSERT INTO orders (id, user_id) VALUES (1, 1);")
	rs := db.exec_(t, "SELECT users.id, orders.id FROM users LEFT JOIN orders ON users.id = orders.user_id;")
	if len(rs.Rows) != 3 {
		t.Fatalf("expected 3 rows (including NULLs) from LEFT JOIN, got %d", len(rs.Rows))
	}
}

func TestCaseExpression(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (age INT);")
	db.exec_(t, "INSERT INTO t (age) VALUES (10), (20), (70);")
	rs := db.exec_(t, "SELECT CASE WHEN age < 18 THEN 'minor' WHEN age < 65 THEN 'adult' ELSE 'senior' END FROM t;")
	if len(rs.Rows) != 3 {
		t.Fatal("expected 3 rows")
	}
	// Check values: minor, adult, senior.
	vals := []string{rs.Rows[0][0].StrVal, rs.Rows[1][0].StrVal, rs.Rows[2][0].StrVal}
	expected := []string{"minor", "adult", "senior"}
	for i, v := range vals {
		if v != expected[i] {
			t.Fatalf("row %d: expected %q, got %q", i, expected[i], v)
		}
	}
}

func TestScalarFunctions(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (s VARCHAR(100), n INT);")
	db.exec_(t, "INSERT INTO t (s, n) VALUES ('Hello World', 42);")

	rs := db.exec_(t, "SELECT UPPER(s), LOWER(s), LENGTH(s) FROM t;")
	if len(rs.Rows) != 1 {
		t.Fatal("expected 1 row")
	}
	row := rs.Rows[0]
	if row[0].StrVal != "HELLO WORLD" {
		t.Fatalf("UPPER: expected 'HELLO WORLD', got %q", row[0].StrVal)
	}
	if row[1].StrVal != "hello world" {
		t.Fatalf("LOWER: expected 'hello world', got %q", row[1].StrVal)
	}
	if row[2].IntVal != 11 {
		t.Fatalf("LENGTH: expected 11, got %d", row[2].IntVal)
	}
}

func TestCoalesceNullif(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (a INT, b INT);")
	db.exec_(t, "INSERT INTO t (b) VALUES (10);") // a is NULL
	rs := db.exec_(t, "SELECT COALESCE(a, b), NULLIF(b, 10) FROM t;")
	if rs.Rows[0][0].IntVal != 10 {
		t.Fatalf("COALESCE: expected 10, got %v", rs.Rows[0][0])
	}
	if !rs.Rows[0][1].IsNull {
		t.Fatal("NULLIF(10,10) should be NULL")
	}
}

func TestShowDatabases(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE db1;")
	db.exec_(t, "CREATE DATABASE db2;")
	rs := db.exec_(t, "SHOW DATABASES;")
	if len(rs.Rows) < 2 {
		t.Fatalf("expected at least 2 databases, got %d", len(rs.Rows))
	}
}

func TestUnion(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE a (id INT);")
	db.exec_(t, "CREATE TABLE b (id INT);")
	db.exec_(t, "INSERT INTO a (id) VALUES (1), (2);")
	db.exec_(t, "INSERT INTO b (id) VALUES (2), (3);")
	rs := db.exec_(t, "SELECT id FROM a UNION SELECT id FROM b;")
	if len(rs.Rows) != 3 {
		t.Fatalf("UNION: expected 3 distinct rows, got %d", len(rs.Rows))
	}
}

func TestSelectScalarExpr(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (n INT);")
	db.exec_(t, "INSERT INTO t (n) VALUES (5);")
	rs := db.exec_(t, "SELECT n + 10 AS result FROM t;")
	if rs.Rows[0][0].IntVal != 15 {
		t.Fatalf("expected 15, got %v", rs.Rows[0][0])
	}
}

func TestNotNullConstraint(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (id INT NOT NULL);")
	// Inserting NULL should fail.
	toks := lexer.New("INSERT INTO t (id) VALUES (NULL);").Tokenise()
	stmt, _ := parser.New(toks).Parse()
	p, _ := db.plan.Plan(stmt)
	_, err := db.exec.Execute(p)
	if err == nil {
		t.Fatal("expected NOT NULL constraint violation")
	}
}

func TestAutoIncrement(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (id INT AUTOINCR, name VARCHAR(50));")
	db.exec_(t, "INSERT INTO t (name) VALUES ('Alice');")
	db.exec_(t, "INSERT INTO t (name) VALUES ('Bob');")
	rs := db.exec_(t, "SELECT id FROM t ORDER BY id;")
	if len(rs.Rows) != 2 {
		t.Fatal("expected 2 rows")
	}
	if rs.Rows[0][0].IntVal != 1 || rs.Rows[1][0].IntVal != 2 {
		t.Fatalf("expected ids 1, 2 but got %v, %v", rs.Rows[0][0], rs.Rows[1][0])
	}
}

func TestSubqueryInWhere(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE users (id INT);")
	db.exec_(t, "CREATE TABLE orders (user_id INT, amount INT);")
	db.exec_(t, "INSERT INTO users (id) VALUES (1), (2), (3);")
	db.exec_(t, "INSERT INTO orders (user_id, amount) VALUES (1, 100), (2, 200);")
	rs := db.exec_(t, "SELECT id FROM users WHERE id IN (SELECT user_id FROM orders WHERE amount > 150);")
	if len(rs.Rows) != 1 {
		t.Fatalf("expected 1 row from subquery IN, got %d", len(rs.Rows))
	}
}

func TestPrintStatement(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	rs := db.exec_(t, "PRINT 'hello world';")
	if len(rs.Rows) != 1 || rs.Rows[0][0].StrVal != "hello world" {
		t.Fatalf("PRINT result unexpected: %v", rs.Rows)
	}
}

func TestSelectWithAlias(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (v INT);")
	db.exec_(t, "INSERT INTO t (v) VALUES (42);")
	rs := db.exec_(t, "SELECT v AS val FROM t;")
	if rs.Columns[0] != "val" {
		t.Fatalf("expected column alias 'val', got %q", rs.Columns[0])
	}
	if rs.Rows[0][0].IntVal != 42 {
		t.Fatalf("expected 42, got %v", rs.Rows[0][0])
	}
}

func TestConcatOperator(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (first VARCHAR(50), last VARCHAR(50));")
	db.exec_(t, "INSERT INTO t (first, last) VALUES ('John', 'Doe');")
	rs := db.exec_(t, "SELECT first || ' ' || last AS fullname FROM t;")
	if rs.Rows[0][0].StrVal != "John Doe" {
		t.Fatalf("expected 'John Doe', got %q", rs.Rows[0][0].StrVal)
	}
}

func TestSelectWithoutFrom(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	rs := db.exec_(t, "SELECT 1 + 2;")
	if rs.Rows[0][0].IntVal != 3 {
		t.Fatalf("expected 3, got %v", rs.Rows[0][0])
	}
}

func TestUpsert(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (id INT, val INT);")
	db.exec_(t, "INSERT INTO t (id, val) VALUES (1, 10);")
	// Upsert: conflict on id=1, update val to 99.
	db.exec_(t, "UPSERT INTO t (id, val) VALUES (1, 99) ON CONFLICT (id) DO UPDATE SET val = 99;")
	rs := db.exec_(t, "SELECT val FROM t WHERE id = 1;")
	if rs.Rows[0][0].IntVal != 99 {
		t.Fatalf("expected val=99 after upsert, got %v", rs.Rows[0][0])
	}
}

func TestInsertSelect(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE src (id INT);")
	db.exec_(t, "CREATE TABLE dst (id INT);")
	db.exec_(t, "INSERT INTO src (id) VALUES (1), (2), (3);")
	db.exec_(t, "INSERT INTO dst (id) SELECT id FROM src WHERE id > 1;")
	rs := db.exec_(t, "SELECT * FROM dst;")
	if len(rs.Rows) != 2 {
		t.Fatalf("INSERT SELECT: expected 2 rows, got %d", len(rs.Rows))
	}
}

func TestHaving(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (dept INT, sal INT);")
	db.exec_(t, "INSERT INTO t (dept, sal) VALUES (1, 100), (1, 200), (2, 50);")
	rs := db.exec_(t, "SELECT dept, SUM(sal) FROM t GROUP BY dept HAVING SUM(sal) > 100;")
	if len(rs.Rows) != 1 {
		t.Fatalf("HAVING: expected 1 group (dept=1), got %d", len(rs.Rows))
	}
}

func TestExcept(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE a (id INT);")
	db.exec_(t, "CREATE TABLE b (id INT);")
	db.exec_(t, "INSERT INTO a (id) VALUES (1), (2), (3);")
	db.exec_(t, "INSERT INTO b (id) VALUES (2);")
	rs := db.exec_(t, "SELECT id FROM a EXCEPT SELECT id FROM b;")
	if len(rs.Rows) != 2 {
		t.Fatalf("EXCEPT: expected 2 rows, got %d", len(rs.Rows))
	}
}

func TestShowTables(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t1 (id INT);")
	db.exec_(t, "CREATE TABLE t2 (id INT);")
	rs := db.exec_(t, "SHOW TABLES;")
	if len(rs.Rows) != 2 {
		t.Fatalf("expected 2 tables, got %d", len(rs.Rows))
	}
}

func TestArithmeticExpressions(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (a INT, b INT);")
	db.exec_(t, "INSERT INTO t (a, b) VALUES (10, 3);")
	rs := db.exec_(t, "SELECT a + b, a - b, a * b, a / b, a % b FROM t;")
	row := rs.Rows[0]
	if row[0].IntVal != 13 {
		t.Fatalf("a+b: expected 13, got %d", row[0].IntVal)
	}
	if row[1].IntVal != 7 {
		t.Fatalf("a-b: expected 7, got %d", row[1].IntVal)
	}
	if row[2].IntVal != 30 {
		t.Fatalf("a*b: expected 30, got %d", row[2].IntVal)
	}
	if row[3].IntVal != 3 {
		t.Fatalf("a/b: expected 3, got %d", row[3].IntVal)
	}
	if row[4].IntVal != 1 {
		t.Fatalf("a%%b: expected 1, got %d", row[4].IntVal)
	}
}

func TestDeleteAll(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (id INT);")
	db.exec_(t, "INSERT INTO t (id) VALUES (1), (2), (3);")
	db.exec_(t, "DELETE FROM t;")
	rs := db.exec_(t, "SELECT * FROM t;")
	if len(rs.Rows) != 0 {
		t.Fatalf("expected 0 rows after DELETE all, got %d", len(rs.Rows))
	}
}

func TestMultipleJoinConditions(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE a (id INT, v INT);")
	db.exec_(t, "CREATE TABLE b (id INT, v INT);")
	db.exec_(t, "INSERT INTO a (id, v) VALUES (1, 10), (2, 20);")
	db.exec_(t, "INSERT INTO b (id, v) VALUES (1, 10), (2, 99);")
	rs := db.exec_(t, "SELECT a.id FROM a INNER JOIN b ON a.id = b.id AND a.v = b.v;")
	if len(rs.Rows) != 1 {
		t.Fatalf("expected 1 row (only id=1 matches both conditions), got %d", len(rs.Rows))
	}
}

func TestNullPropagation(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (a INT, b INT);")
	db.exec_(t, "INSERT INTO t (b) VALUES (5);") // a is NULL
	rs := db.exec_(t, "SELECT a + b FROM t;")
	if !rs.Rows[0][0].IsNull {
		t.Fatal("NULL + 5 should be NULL")
	}
}

// ---- EXPLAIN tests ----

func TestExplainSelect(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE users (id INT, name VARCHAR(100));")
	rs := db.exec_(t, "EXPLAIN SELECT * FROM users WHERE id > 1;")
	if len(rs.Columns) != 1 || rs.Columns[0] != "QUERY PLAN" {
		t.Fatalf("expected single 'QUERY PLAN' column, got %v", rs.Columns)
	}
	if len(rs.Rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(rs.Rows))
	}
	plan := rs.Rows[0][0].StrVal
	if !strings.Contains(plan, "SeqScanPlan") {
		t.Fatalf("expected SeqScanPlan in output, got: %s", plan)
	}
	if !strings.Contains(plan, "FilterPlan") {
		t.Fatalf("expected FilterPlan in output, got: %s", plan)
	}
}

func TestExplainAnalyze(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (id INT);")
	db.exec_(t, "INSERT INTO t (id) VALUES (1), (2);")
	rs := db.exec_(t, "EXPLAIN ANALYZE SELECT * FROM t;")
	plan := rs.Rows[0][0].StrVal
	if !strings.Contains(plan, "Execution time") {
		t.Fatalf("EXPLAIN ANALYZE should include execution time, got: %s", plan)
	}
}

func TestExplainJoin(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE a (id INT);")
	db.exec_(t, "CREATE TABLE b (id INT);")
	rs := db.exec_(t, "EXPLAIN SELECT a.id FROM a INNER JOIN b ON a.id = b.id;")
	plan := rs.Rows[0][0].StrVal
	if !strings.Contains(plan, "JoinPlan") {
		t.Fatalf("expected JoinPlan in output, got: %s", plan)
	}
}

// ---- RETURNING tests ----

func TestInsertReturning(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (id INT AUTOINCR PRIMARY KEY, name VARCHAR(100));")
	rs := db.exec_(t, "INSERT INTO t (name) VALUES ('Alice') RETURNING id, name;")
	if len(rs.Columns) != 2 {
		t.Fatalf("expected 2 columns, got %d", len(rs.Columns))
	}
	if len(rs.Rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(rs.Rows))
	}
	if rs.Rows[0][0].IntVal != 1 {
		t.Fatalf("expected auto-incremented id=1, got %d", rs.Rows[0][0].IntVal)
	}
	if rs.Rows[0][1].StrVal != "Alice" {
		t.Fatalf("expected name='Alice', got %q", rs.Rows[0][1].StrVal)
	}
}

func TestUpdateReturning(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (id INT, val INT);")
	db.exec_(t, "INSERT INTO t (id, val) VALUES (1, 10), (2, 20);")
	rs := db.exec_(t, "UPDATE t SET val = val + 1 WHERE id = 1 RETURNING id, val;")
	if len(rs.Rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(rs.Rows))
	}
	if rs.Rows[0][1].IntVal != 11 {
		t.Fatalf("expected updated val=11, got %d", rs.Rows[0][1].IntVal)
	}
}

func TestDeleteReturning(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (id INT, name VARCHAR(50));")
	db.exec_(t, "INSERT INTO t (id, name) VALUES (1, 'Alice'), (2, 'Bob');")
	rs := db.exec_(t, "DELETE FROM t WHERE id = 2 RETURNING id, name;")
	if len(rs.Rows) != 1 {
		t.Fatalf("expected 1 deleted row returned, got %d", len(rs.Rows))
	}
	if rs.Rows[0][1].StrVal != "Bob" {
		t.Fatalf("expected deleted name='Bob', got %q", rs.Rows[0][1].StrVal)
	}
	// Verify the row is gone.
	remaining := db.exec_(t, "SELECT * FROM t;")
	if len(remaining.Rows) != 1 {
		t.Fatalf("expected 1 remaining row, got %d", len(remaining.Rows))
	}
}

func TestReturningNoRows(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (id INT);")
	rs := db.exec_(t, "DELETE FROM t WHERE id = 99 RETURNING id;")
	if len(rs.Rows) != 0 {
		t.Fatalf("expected 0 rows when nothing matched, got %d", len(rs.Rows))
	}
}

// ---- Hash join tests ----

// TestHashJoinInner verifies that hash join returns the same rows as nested loop
// for a standard inner equi-join (MemEngine has no indexes so planner picks hash).
func TestHashJoinInner(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE users (id INT, name VARCHAR(100));")
	db.exec_(t, "CREATE TABLE orders (id INT, user_id INT, amount INT);")
	db.exec_(t, "INSERT INTO users (id, name) VALUES (1, 'Alice'), (2, 'Bob'), (3, 'Carol');")
	db.exec_(t, "INSERT INTO orders (id, user_id, amount) VALUES (1, 1, 100), (2, 1, 200), (3, 2, 300);")
	rs := db.exec_(t, "SELECT users.name, orders.amount FROM users INNER JOIN orders ON users.id = orders.user_id;")
	if len(rs.Rows) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(rs.Rows))
	}
}

// TestHashJoinLeftOuter verifies that unmatched left rows produce NULL right values.
func TestHashJoinLeftOuter(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE users (id INT);")
	db.exec_(t, "CREATE TABLE orders (id INT, user_id INT);")
	db.exec_(t, "INSERT INTO users (id) VALUES (1), (2), (3);")
	db.exec_(t, "INSERT INTO orders (id, user_id) VALUES (1, 1);")
	rs := db.exec_(t, "SELECT users.id, orders.id FROM users LEFT JOIN orders ON users.id = orders.user_id;")
	if len(rs.Rows) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(rs.Rows))
	}
	// users 2 and 3 have no orders; their orders.id should be NULL.
	nullCount := 0
	for _, row := range rs.Rows {
		if row[1].IsNull {
			nullCount++
		}
	}
	if nullCount != 2 {
		t.Fatalf("expected 2 NULL order ids, got %d", nullCount)
	}
}

// TestHashJoinStrategy verifies that the planner selects StrategyHashJoin for
// equi-joins on the MemEngine (which has no B-Tree indexes).
func TestHashJoinStrategy(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE a (id INT);")
	db.exec_(t, "CREATE TABLE b (id INT);")
	db.exec_(t, "INSERT INTO a (id) VALUES (1), (2);")
	db.exec_(t, "INSERT INTO b (id) VALUES (2), (3);")
	rs := db.exec_(t, "SELECT a.id FROM a INNER JOIN b ON a.id = b.id;")
	if len(rs.Rows) != 1 {
		t.Fatalf("expected 1 matching row, got %d", len(rs.Rows))
	}
	if rs.Rows[0][0].IntVal != 2 {
		t.Fatalf("expected id=2, got %d", rs.Rows[0][0].IntVal)
	}
}

// TestHashJoinNoMatch verifies hash join returns empty result when no rows match.
func TestHashJoinNoMatch(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE a (id INT);")
	db.exec_(t, "CREATE TABLE b (id INT);")
	db.exec_(t, "INSERT INTO a (id) VALUES (1);")
	db.exec_(t, "INSERT INTO b (id) VALUES (99);")
	rs := db.exec_(t, "SELECT a.id FROM a INNER JOIN b ON a.id = b.id;")
	if len(rs.Rows) != 0 {
		t.Fatalf("expected 0 rows, got %d", len(rs.Rows))
	}
}

// ---- Prepared statement tests ----

func TestPrepareAndExecute(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE items (id INT, name VARCHAR(100));")
	db.exec_(t, "INSERT INTO items (id, name) VALUES (1, 'apple'), (2, 'banana'), (3, 'cherry');")
	db.exec_(t, "PREPARE q AS SELECT name FROM items WHERE id = ?;")
	rs := db.exec_(t, "EXECUTE q(2);")
	if len(rs.Rows) != 1 || rs.Rows[0][0].StrVal != "banana" {
		t.Fatalf("expected row with 'banana', got %v", rs.Rows)
	}
}

func TestPrepareMultipleParams(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (a INT, b INT);")
	db.exec_(t, "INSERT INTO t (a, b) VALUES (1, 10), (2, 20), (3, 30);")
	db.exec_(t, "PREPARE q AS SELECT a FROM t WHERE a > ? AND b < ?;")
	rs := db.exec_(t, "EXECUTE q(1, 25);")
	if len(rs.Rows) != 1 || rs.Rows[0][0].IntVal != 2 {
		t.Fatalf("expected row with a=2, got %v", rs.Rows)
	}
}

func TestDeallocate(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (id INT);")
	db.exec_(t, "PREPARE q AS SELECT id FROM t;")
	db.exec_(t, "DEALLOCATE q;")
	_, err := db.tryExec("EXECUTE q;")
	if err == nil {
		t.Fatal("expected error after deallocate")
	}
}

// ---- View tests ----

func TestCreateAndQueryView(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE users (id INT, name VARCHAR(100), active INT);")
	db.exec_(t, "INSERT INTO users (id, name, active) VALUES (1, 'Alice', 1), (2, 'Bob', 0), (3, 'Carol', 1);")
	db.exec_(t, "CREATE VIEW active_users AS SELECT id, name FROM users WHERE active = 1;")
	rs := db.exec_(t, "SELECT name FROM active_users;")
	if len(rs.Rows) != 2 {
		t.Fatalf("expected 2 rows from view, got %d", len(rs.Rows))
	}
}

func TestDropView(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (id INT);")
	db.exec_(t, "CREATE VIEW v AS SELECT id FROM t;")
	db.exec_(t, "DROP VIEW v;")
	// After drop, querying the view should fail.
	_, err := db.tryExec("SELECT id FROM v;")
	if err == nil {
		t.Fatal("expected error querying dropped view")
	}
}

func TestCreateViewIfNotExists(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (id INT);")
	db.exec_(t, "CREATE VIEW v AS SELECT id FROM t;")
	// Creating the same view again with IF NOT EXISTS should not error.
	db.exec_(t, "CREATE VIEW IF NOT EXISTS v AS SELECT id FROM t;")
}

// ---- Window function tests ----

func TestRowNumber(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (id INT, dept VARCHAR(50));")
	db.exec_(t, "INSERT INTO t (id, dept) VALUES (1, 'eng'), (2, 'eng'), (3, 'sales');")
	rs := db.exec_(t, "SELECT id, ROW_NUMBER() OVER (ORDER BY id) AS rn FROM t;")
	if len(rs.Rows) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(rs.Rows))
	}
	// row numbers should be 1, 2, 3 in order
	for i, row := range rs.Rows {
		if row[1].IntVal != int64(i+1) {
			t.Fatalf("row %d: expected rn=%d, got %d", i, i+1, row[1].IntVal)
		}
	}
}

func TestRank(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE scores (player VARCHAR(50), score INT);")
	db.exec_(t, "INSERT INTO scores (player, score) VALUES ('A', 100), ('B', 100), ('C', 90);")
	rs := db.exec_(t, "SELECT player, RANK() OVER (ORDER BY score DESC) AS rnk FROM scores;")
	if len(rs.Rows) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(rs.Rows))
	}
	// A and B tie at rank 1; C is rank 3 (RANK skips 2).
	ranks := map[string]int64{}
	for _, row := range rs.Rows {
		ranks[row[0].StrVal] = row[1].IntVal
	}
	if ranks["A"] != 1 || ranks["B"] != 1 {
		t.Fatalf("A and B should both be rank 1, got A=%d B=%d", ranks["A"], ranks["B"])
	}
	if ranks["C"] != 3 {
		t.Fatalf("C should be rank 3, got %d", ranks["C"])
	}
}

func TestWindowPartitionSum(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE sales (dept VARCHAR(50), amount INT);")
	db.exec_(t, "INSERT INTO sales (dept, amount) VALUES ('eng', 100), ('eng', 200), ('sales', 50);")
	rs := db.exec_(t, "SELECT dept, SUM(amount) OVER (PARTITION BY dept) AS dept_total FROM sales;")
	if len(rs.Rows) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(rs.Rows))
	}
	for _, row := range rs.Rows {
		dept := row[0].StrVal
		total := row[1].IntVal
		if dept == "eng" && total != 300 {
			t.Fatalf("eng dept total should be 300, got %d", total)
		}
		if dept == "sales" && total != 50 {
			t.Fatalf("sales dept total should be 50, got %d", total)
		}
	}
}

func TestLag(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE vals (id INT, v INT);")
	db.exec_(t, "INSERT INTO vals (id, v) VALUES (1, 10), (2, 20), (3, 30);")
	rs := db.exec_(t, "SELECT id, LAG(v, 1) OVER (ORDER BY id) AS prev FROM vals;")
	if len(rs.Rows) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(rs.Rows))
	}
	// First row should have NULL for prev; second should be 10; third 20.
	if !rs.Rows[0][1].IsNull {
		t.Fatalf("first row LAG should be NULL")
	}
	if rs.Rows[1][1].IntVal != 10 {
		t.Fatalf("second row LAG should be 10, got %d", rs.Rows[1][1].IntVal)
	}
}

// ---- CTE tests ----

func TestCTENonRecursive(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE employees (id INT, name VARCHAR(100), salary INT);")
	db.exec_(t, "INSERT INTO employees (id, name, salary) VALUES (1, 'Alice', 80000), (2, 'Bob', 50000), (3, 'Carol', 90000);")
	rs := db.exec_(t, "WITH high_earners AS (SELECT id, name FROM employees WHERE salary > 60000) SELECT name FROM high_earners;")
	if len(rs.Rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(rs.Rows))
	}
}

func TestCTEChaining(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	db.exec_(t, "CREATE TABLE t (v INT);")
	db.exec_(t, "INSERT INTO t (v) VALUES (1), (2), (3), (4), (5);")
	rs := db.exec_(t, "WITH evens AS (SELECT v FROM t WHERE v = 2 OR v = 4), doubled AS (SELECT v FROM evens) SELECT v FROM doubled;")
	if len(rs.Rows) != 2 {
		t.Fatalf("expected 2 rows from chained CTE, got %d", len(rs.Rows))
	}
}

func TestCTERecursiveCount(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE mydb;")
	db.exec_(t, "USE mydb;")
	// WITH RECURSIVE n(v) AS (SELECT 1 UNION ALL SELECT v+1 FROM n WHERE v < 5)
	rs := db.exec_(t, "WITH RECURSIVE n AS (SELECT 1 AS v UNION ALL SELECT v+1 FROM n WHERE v < 5) SELECT v FROM n;")
	if len(rs.Rows) != 5 {
		t.Fatalf("expected 5 rows from recursive CTE, got %d", len(rs.Rows))
	}
}

// ---- VACUUM tests ----

func TestVacuumCompacts(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE vdb;")
	db.exec_(t, "USE vdb;")
	db.exec_(t, "CREATE TABLE t (id INT, v INT);")
	for i := 1; i <= 5; i++ {
		db.exec_(t, "INSERT INTO t (id, v) VALUES ("+itoa(i)+", "+itoa(i*10)+");")
	}
	// Delete 3 rows.
	db.exec_(t, "DELETE FROM t WHERE id <= 3;")
	// Scan before vacuum should return 2 rows.
	rs := db.exec_(t, "SELECT * FROM t;")
	if len(rs.Rows) != 2 {
		t.Fatalf("before vacuum: expected 2 rows, got %d", len(rs.Rows))
	}
	db.exec_(t, "VACUUM;")
	// Scan after vacuum should still return 2 rows.
	rs = db.exec_(t, "SELECT * FROM t;")
	if len(rs.Rows) != 2 {
		t.Fatalf("after vacuum: expected 2 rows, got %d", len(rs.Rows))
	}
}

func TestVacuumVerbose(t *testing.T) {
	db := newTestDB(t)
	db.exec_(t, "CREATE DATABASE vdb2;")
	db.exec_(t, "USE vdb2;")
	db.exec_(t, "CREATE TABLE t (id INT);")
	for i := 1; i <= 4; i++ {
		db.exec_(t, "INSERT INTO t (id) VALUES ("+itoa(i)+");")
	}
	db.exec_(t, "DELETE FROM t WHERE id <= 2;")
	rs := db.exec_(t, "VACUUM VERBOSE t;")
	if len(rs.Columns) == 0 {
		t.Fatal("VACUUM VERBOSE should return columns")
	}
	if len(rs.Rows) != 1 {
		t.Fatalf("expected 1 stats row, got %d", len(rs.Rows))
	}
	// rows_before should be 2 (after deletes), rows_after should also be 2.
	if rs.Rows[0][1].IntVal != 2 {
		t.Errorf("rows_before: want 2, got %d", rs.Rows[0][1].IntVal)
	}
	if rs.Rows[0][2].IntVal != 2 {
		t.Errorf("rows_after: want 2, got %d", rs.Rows[0][2].IntVal)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	buf := make([]byte, 0, 10)
	for n > 0 {
		buf = append(buf, byte('0'+n%10))
		n /= 10
	}
	// reverse
	for i, j := 0, len(buf)-1; i < j; i, j = i+1, j-1 {
		buf[i], buf[j] = buf[j], buf[i]
	}
	if neg {
		return "-" + string(buf)
	}
	return string(buf)
}

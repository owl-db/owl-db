package testutil_test

import (
	"testing"

	"github.com/hemish/owldb/internal/testutil"
)

// ---------- helpers ----------

func setup(t *testing.T) *testutil.DB {
	t.Helper()
	db := testutil.NewTestDB()
	db.MustExec(t, "CREATE DATABASE shop;")
	db.MustExec(t, "USE shop;")
	db.MustExec(t, `CREATE TABLE users (
		id   INT PRIMARY KEY AUTOINCR,
		name VARCHAR(100) NOT NULL,
		age  INT
	);`)
	db.MustExec(t, `CREATE TABLE orders (
		id      INT PRIMARY KEY AUTOINCR,
		user_id INT NOT NULL,
		total   FLOAT
	);`)
	return db
}

// ---------- DDL ----------

func TestIntegration_CreateDropTable(t *testing.T) {
	db := testutil.NewTestDB()
	db.MustExec(t, "CREATE DATABASE mydb;")
	db.MustExec(t, "USE mydb;")
	db.MustExec(t, "CREATE TABLE t (id INT PRIMARY KEY);")
	db.MustExec(t, "DROP TABLE t;")
}

func TestIntegration_TruncateTable(t *testing.T) {
	db := setup(t)
	db.MustExec(t, "INSERT INTO users (name, age) VALUES ('Alice', 30);")
	db.MustExec(t, "TRUNCATE TABLE users;")
	rows := db.QueryRows(t, "SELECT * FROM users;")
	if len(rows) != 0 {
		t.Fatalf("expected 0 rows after TRUNCATE, got %d", len(rows))
	}
}

func TestIntegration_AlterTableAddColumn(t *testing.T) {
	db := testutil.NewTestDB()
	db.MustExec(t, "CREATE DATABASE altdb;")
	db.MustExec(t, "USE altdb;")
	db.MustExec(t, "CREATE TABLE t (id INT PRIMARY KEY);")
	db.MustExec(t, "ALTER TABLE t ADD COLUMN email VARCHAR(200);")
	db.MustExec(t, "INSERT INTO t (id, email) VALUES (1, 'x@y.com');")
	rows := db.QueryRows(t, "SELECT email FROM t;")
	if len(rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(rows))
	}
}

// ---------- DML ----------

func TestIntegration_InsertSelect(t *testing.T) {
	db := setup(t)
	db.MustExec(t, "INSERT INTO users (name, age) VALUES ('Alice', 30), ('Bob', 25);")
	rows := db.QueryRows(t, "SELECT name FROM users ORDER BY name ASC;")
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(rows))
	}
	if rows[0][0].StrVal != "Alice" {
		t.Fatalf("expected Alice first, got %s", rows[0][0].StrVal)
	}
}

func TestIntegration_UpdateWhere(t *testing.T) {
	db := setup(t)
	db.MustExec(t, "INSERT INTO users (name, age) VALUES ('Alice', 30), ('Bob', 25);")
	db.MustExec(t, "UPDATE users SET age = 31 WHERE name = 'Alice';")
	rows := db.QueryRows(t, "SELECT age FROM users WHERE name = 'Alice';")
	if len(rows) != 1 || rows[0][0].IntVal != 31 {
		t.Fatalf("expected age=31, got %v", rows)
	}
}

func TestIntegration_DeleteWhere(t *testing.T) {
	db := setup(t)
	db.MustExec(t, "INSERT INTO users (name, age) VALUES ('Alice', 30), ('Bob', 25);")
	db.MustExec(t, "DELETE FROM users WHERE name = 'Bob';")
	rows := db.QueryRows(t, "SELECT * FROM users;")
	if len(rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(rows))
	}
}

// ---------- DQL ----------

func TestIntegration_WhereConditions(t *testing.T) {
	db := setup(t)
	db.MustExec(t, "INSERT INTO users (name, age) VALUES ('Alice', 30), ('Bob', 25), ('Carol', 35);")

	rows := db.QueryRows(t, "SELECT name FROM users WHERE age > 28 ORDER BY name;")
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows (Alice, Carol), got %d", len(rows))
	}
}

func TestIntegration_LimitOffset(t *testing.T) {
	db := setup(t)
	db.MustExec(t, "INSERT INTO users (name, age) VALUES ('A', 1), ('B', 2), ('C', 3), ('D', 4), ('E', 5);")
	rows := db.QueryRows(t, "SELECT name FROM users ORDER BY name LIMIT 2 OFFSET 1;")
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(rows))
	}
	if rows[0][0].StrVal != "B" || rows[1][0].StrVal != "C" {
		t.Fatalf("unexpected rows: %v", rows)
	}
}

func TestIntegration_GroupByHaving(t *testing.T) {
	db := setup(t)
	db.MustExec(t, "INSERT INTO users (name, age) VALUES ('Alice', 30), ('Alice', 31), ('Bob', 25);")
	rows := db.QueryRows(t, "SELECT name, COUNT(*) FROM users GROUP BY name HAVING COUNT(*) > 1;")
	if len(rows) != 1 {
		t.Fatalf("expected 1 group (Alice), got %d", len(rows))
	}
}

func TestIntegration_InnerJoin(t *testing.T) {
	db := setup(t)
	db.MustExec(t, "INSERT INTO users (name, age) VALUES ('Alice', 30), ('Bob', 25);")
	db.MustExec(t, "INSERT INTO orders (user_id, total) VALUES (1, 99.9), (1, 45.0), (2, 10.0);")
	rows := db.QueryRows(t, `SELECT users.name, orders.total
		FROM users INNER JOIN orders ON users.id = orders.user_id
		WHERE users.name = 'Alice'
		ORDER BY orders.total;`)
	if len(rows) != 2 {
		t.Fatalf("expected 2 Alice orders, got %d", len(rows))
	}
}

func TestIntegration_LeftJoin(t *testing.T) {
	db := setup(t)
	db.MustExec(t, "INSERT INTO users (name, age) VALUES ('Alice', 30), ('Nora', 22);")
	db.MustExec(t, "INSERT INTO orders (user_id, total) VALUES (1, 50.0);")
	rows := db.QueryRows(t, `SELECT users.name, orders.total
		FROM users LEFT JOIN orders ON users.id = orders.user_id
		ORDER BY users.name;`)
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows (Alice+order, Nora+NULL), got %d", len(rows))
	}
	if !rows[1][1].IsNull {
		t.Fatalf("expected NULL total for Nora, got %v", rows[1][1])
	}
}

func TestIntegration_Subquery(t *testing.T) {
	db := setup(t)
	db.MustExec(t, "INSERT INTO users (name, age) VALUES ('Alice', 30), ('Bob', 25);")
	db.MustExec(t, "INSERT INTO orders (user_id, total) VALUES (1, 100.0);")
	rows := db.QueryRows(t, `SELECT name FROM users WHERE id IN (SELECT user_id FROM orders);`)
	if len(rows) != 1 || rows[0][0].StrVal != "Alice" {
		t.Fatalf("expected Alice, got %v", rows)
	}
}

func TestIntegration_UnionAll(t *testing.T) {
	db := setup(t)
	db.MustExec(t, "INSERT INTO users (name, age) VALUES ('Alice', 30);")
	rows := db.QueryRows(t, `SELECT name FROM users UNION ALL SELECT name FROM users;`)
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows from UNION ALL, got %d", len(rows))
	}
}

func TestIntegration_Upsert(t *testing.T) {
	db := testutil.NewTestDB()
	db.MustExec(t, "CREATE DATABASE udb;")
	db.MustExec(t, "USE udb;")
	db.MustExec(t, "CREATE TABLE kv (k VARCHAR(50) PRIMARY KEY, v INT);")
	db.MustExec(t, "INSERT INTO kv (k, v) VALUES ('x', 1);")
	db.MustExec(t, "UPSERT INTO kv (k, v) VALUES ('x', 99) ON CONFLICT (k) DO UPDATE SET v = EXCLUDED.v;")
	rows := db.QueryRows(t, "SELECT v FROM kv WHERE k = 'x';")
	if len(rows) != 1 || rows[0][0].IntVal != 99 {
		t.Fatalf("expected v=99 after upsert, got %v", rows)
	}
}

func TestIntegration_CaseExpression(t *testing.T) {
	db := setup(t)
	db.MustExec(t, "INSERT INTO users (name, age) VALUES ('Alice', 30), ('Bob', 15);")
	rows := db.QueryRows(t, `SELECT name,
		CASE WHEN age >= 18 THEN 'adult' ELSE 'minor' END
		FROM users ORDER BY name;`)
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(rows))
	}
	if rows[0][1].StrVal != "adult" {
		t.Fatalf("expected Alice=adult, got %s", rows[0][1].StrVal)
	}
	if rows[1][1].StrVal != "minor" {
		t.Fatalf("expected Bob=minor, got %s", rows[1][1].StrVal)
	}
}

func TestIntegration_ScalarFunctions(t *testing.T) {
	db := setup(t)
	rows := db.QueryRows(t, "SELECT UPPER('hello'), LENGTH('world'), ABS(-42);")
	if len(rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(rows))
	}
	if rows[0][0].StrVal != "HELLO" {
		t.Fatalf("UPPER failed: %v", rows[0][0])
	}
	if rows[0][1].IntVal != 5 {
		t.Fatalf("LENGTH failed: %v", rows[0][1])
	}
	if rows[0][2].IntVal != 42 {
		t.Fatalf("ABS failed: %v", rows[0][2])
	}
}

func TestIntegration_NullHandling(t *testing.T) {
	db := setup(t)
	db.MustExec(t, "INSERT INTO users (name, age) VALUES ('Alice', 30), ('Bob', NULL);")
	rows := db.QueryRows(t, "SELECT name FROM users WHERE age IS NULL;")
	if len(rows) != 1 || rows[0][0].StrVal != "Bob" {
		t.Fatalf("expected Bob with NULL age, got %v", rows)
	}
}

func TestIntegration_ShowDatabases(t *testing.T) {
	db := testutil.NewTestDB()
	db.MustExec(t, "CREATE DATABASE db1;")
	db.MustExec(t, "CREATE DATABASE db2;")
	rows := db.QueryRows(t, "SHOW DATABASES;")
	if len(rows) < 2 {
		t.Fatalf("expected at least 2 databases, got %d", len(rows))
	}
}

func TestIntegration_ShowTables(t *testing.T) {
	db := setup(t)
	rows := db.QueryRows(t, "SHOW TABLES;")
	if len(rows) < 2 {
		t.Fatalf("expected at least 2 tables (users, orders), got %d", len(rows))
	}
}

func TestIntegration_DescribeTable(t *testing.T) {
	db := setup(t)
	rows := db.QueryRows(t, "DESCRIBE users;")
	if len(rows) == 0 {
		t.Fatal("expected column rows from DESCRIBE")
	}
}

func TestIntegration_Distinct(t *testing.T) {
	db := setup(t)
	db.MustExec(t, "INSERT INTO users (name, age) VALUES ('Alice', 30), ('Alice', 31), ('Bob', 25);")
	rows := db.QueryRows(t, "SELECT DISTINCT name FROM users ORDER BY name;")
	if len(rows) != 2 {
		t.Fatalf("expected 2 distinct names, got %d", len(rows))
	}
}

func TestIntegration_AggregatesAllFunctions(t *testing.T) {
	db := setup(t)
	db.MustExec(t, "INSERT INTO users (name, age) VALUES ('A', 10), ('B', 20), ('C', 30);")
	rows := db.QueryRows(t, "SELECT COUNT(*), SUM(age), AVG(age), MIN(age), MAX(age) FROM users;")
	if len(rows) != 1 {
		t.Fatalf("expected 1 aggregate row, got %d", len(rows))
	}
	row := rows[0]
	if row[0].IntVal != 3 {
		t.Fatalf("COUNT(*) expected 3, got %v", row[0])
	}
	if row[1].IntVal != 60 {
		t.Fatalf("SUM expected 60, got %v", row[1])
	}
	if row[3].IntVal != 10 {
		t.Fatalf("MIN expected 10, got %v", row[3])
	}
	if row[4].IntVal != 30 {
		t.Fatalf("MAX expected 30, got %v", row[4])
	}
}

func TestIntegration_InsertFromSelect(t *testing.T) {
	db := setup(t)
	db.MustExec(t, "INSERT INTO users (name, age) VALUES ('Alice', 30);")
	db.MustExec(t, `CREATE TABLE users_backup (
		id   INT PRIMARY KEY AUTOINCR,
		name VARCHAR(100) NOT NULL,
		age  INT
	);`)
	db.MustExec(t, "INSERT INTO users_backup (name, age) SELECT name, age FROM users;")
	rows := db.QueryRows(t, "SELECT name FROM users_backup;")
	if len(rows) != 1 || rows[0][0].StrVal != "Alice" {
		t.Fatalf("expected Alice in backup, got %v", rows)
	}
}

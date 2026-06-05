package analyzer

import (
	"testing"

	"github.com/hemish/owldb/internal/lexer"
	"github.com/hemish/owldb/internal/parser"
	"github.com/hemish/owldb/internal/storage"
	"github.com/hemish/owldb/internal/types"
)

func newTestAnalyzer() *Analyzer {
	cat := storage.NewCatalog("")
	_ = cat.CreateDatabase("db")
	_ = cat.CreateTable("db", &storage.TableDef{
		Name: "users",
		Columns: []storage.ColumnDef{
			{Name: "id", TypeSpec: storage.DataTypeSpec{Type: types.TypeInt}},
			{Name: "name", TypeSpec: storage.DataTypeSpec{Type: types.TypeVarchar}},
			{Name: "age", TypeSpec: storage.DataTypeSpec{Type: types.TypeInt}},
		},
	})
	a := New(cat, "db")
	return a
}

func parseOne(t *testing.T, sql string) parser.Statement {
	t.Helper()
	toks := lexer.New(sql).Tokenise()
	stmt, err := parser.New(toks).Parse()
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	return stmt
}

func TestAnalyseSelectValid(t *testing.T) {
	a := newTestAnalyzer()
	stmt := parseOne(t, "SELECT id, name FROM users WHERE age > 18;")
	if err := a.Analyse(stmt); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestAnalyseSelectUnknownTable(t *testing.T) {
	a := newTestAnalyzer()
	stmt := parseOne(t, "SELECT * FROM nonexistent;")
	if err := a.Analyse(stmt); err == nil {
		t.Fatal("expected error for unknown table")
	}
}

func TestAnalyseInsertValid(t *testing.T) {
	a := newTestAnalyzer()
	stmt := parseOne(t, "INSERT INTO users (id, name) VALUES (1, 'Alice');")
	if err := a.Analyse(stmt); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestAnalyseInsertUnknownColumn(t *testing.T) {
	a := newTestAnalyzer()
	stmt := parseOne(t, "INSERT INTO users (id, bogus) VALUES (1, 'x');")
	if err := a.Analyse(stmt); err == nil {
		t.Fatal("expected error for unknown column")
	}
}

func TestAnalyseInsertColumnCountMismatch(t *testing.T) {
	a := newTestAnalyzer()
	stmt := parseOne(t, "INSERT INTO users (id, name) VALUES (1, 'Alice', 99);")
	if err := a.Analyse(stmt); err == nil {
		t.Fatal("expected error for column/value count mismatch")
	}
}

func TestAnalyseUpdateValid(t *testing.T) {
	a := newTestAnalyzer()
	stmt := parseOne(t, "UPDATE users SET name = 'Bob' WHERE id = 1;")
	if err := a.Analyse(stmt); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestAnalyseUpdateUnknownColumn(t *testing.T) {
	a := newTestAnalyzer()
	stmt := parseOne(t, "UPDATE users SET bogus = 1;")
	if err := a.Analyse(stmt); err == nil {
		t.Fatal("expected error for unknown column")
	}
}

func TestAnalyseDeleteValid(t *testing.T) {
	a := newTestAnalyzer()
	stmt := parseOne(t, "DELETE FROM users WHERE id = 1;")
	if err := a.Analyse(stmt); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestAnalyseDeleteUnknownTable(t *testing.T) {
	a := newTestAnalyzer()
	stmt := parseOne(t, "DELETE FROM ghost WHERE id = 1;")
	if err := a.Analyse(stmt); err == nil {
		t.Fatal("expected error for unknown table")
	}
}

func TestAnalyseCreateTableDuplicateColumn(t *testing.T) {
	a := newTestAnalyzer()
	stmt := parseOne(t, "CREATE TABLE t (id INT, id VARCHAR(10));")
	if err := a.Analyse(stmt); err == nil {
		t.Fatal("expected error for duplicate column")
	}
}

func TestAnalyseCreateIndexUnknownColumn(t *testing.T) {
	a := newTestAnalyzer()
	stmt := parseOne(t, "CREATE INDEX idx ON users (nonexistent);")
	if err := a.Analyse(stmt); err == nil {
		t.Fatal("expected error for unknown index column")
	}
}

func TestAnalyseNoActiveDB(t *testing.T) {
	cat := storage.NewCatalog("")
	a := New(cat, "") // no active database
	stmt := parseOne(t, "SELECT * FROM anything;")
	// Without active DB, analyzer should be lenient
	if err := a.Analyse(stmt); err != nil {
		t.Fatalf("unexpected error with no active db: %v", err)
	}
}

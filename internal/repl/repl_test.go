package repl

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hemish/owldb/internal/executor"
	"github.com/hemish/owldb/internal/types"
)

// ---- History tests ----

func TestHistoryAddAndGet(t *testing.T) {
	h := NewHistory("", 10)
	h.Add("SELECT 1;")
	h.Add("SELECT 2;")
	h.Add("SELECT 3;")

	if h.Len() != 3 {
		t.Fatalf("expected 3, got %d", h.Len())
	}
	if h.Get(0) != "SELECT 1;" {
		t.Fatalf("expected 'SELECT 1;', got %q", h.Get(0))
	}
	if h.Get(2) != "SELECT 3;" {
		t.Fatalf("expected 'SELECT 3;', got %q", h.Get(2))
	}
}

func TestHistoryDeduplication(t *testing.T) {
	h := NewHistory("", 10)
	h.Add("SELECT 1;")
	h.Add("SELECT 1;") // duplicate — should not be added
	if h.Len() != 1 {
		t.Fatalf("expected 1 after dedup, got %d", h.Len())
	}
}

func TestHistoryMaxSize(t *testing.T) {
	h := NewHistory("", 3)
	h.Add("a")
	h.Add("b")
	h.Add("c")
	h.Add("d") // should evict "a"
	if h.Len() != 3 {
		t.Fatalf("expected 3, got %d", h.Len())
	}
	if h.Get(0) != "b" {
		t.Fatalf("expected 'b' at index 0, got %q", h.Get(0))
	}
}

func TestHistoryGetOutOfRange(t *testing.T) {
	h := NewHistory("", 10)
	if h.Get(0) != "" {
		t.Fatalf("expected empty string for out-of-range, got %q", h.Get(0))
	}
	if h.Get(-1) != "" {
		t.Fatalf("expected empty string for negative index")
	}
}

func TestHistoryAll(t *testing.T) {
	h := NewHistory("", 10)
	h.Add("x")
	h.Add("y")
	all := h.All()
	if len(all) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(all))
	}
	if all[0] != "x" || all[1] != "y" {
		t.Fatalf("unexpected entries: %v", all)
	}
}

func TestHistorySaveLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "history")

	h := NewHistory(path, 10)
	h.Add("CREATE TABLE t (id INT);")
	h.Add("INSERT INTO t VALUES (1);")
	if err := h.Save(); err != nil {
		t.Fatalf("save: %v", err)
	}

	h2, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if h2.Len() != 2 {
		t.Fatalf("expected 2 after load, got %d", h2.Len())
	}
	if h2.Get(0) != "CREATE TABLE t (id INT);" {
		t.Fatalf("entry 0 mismatch: %q", h2.Get(0))
	}
	if h2.Get(1) != "INSERT INTO t VALUES (1);" {
		t.Fatalf("entry 1 mismatch: %q", h2.Get(1))
	}
}

func TestHistorySaveEmptyPath(t *testing.T) {
	h := NewHistory("", 10)
	h.Add("test")
	// Save with empty path should return nil (no-op).
	if err := h.Save(); err != nil {
		t.Fatalf("save with empty path should succeed: %v", err)
	}
}

func TestHistoryLoadMissing(t *testing.T) {
	h, err := Load("/tmp/owldb_nonexistent_history_file_xyz")
	if err != nil {
		t.Fatalf("load missing file should not error: %v", err)
	}
	if h.Len() != 0 {
		t.Fatalf("expected 0 entries for missing file, got %d", h.Len())
	}
}

func TestHistorySaveRoundTripLarge(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hist")
	h := NewHistory(path, defaultHistorySize)
	for i := 0; i < 100; i++ {
		h.Add(strings.Repeat("x", i+1))
	}
	if err := h.Save(); err != nil {
		t.Fatalf("save: %v", err)
	}
	// Verify the file exists.
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("history file not created: %v", err)
	}
	h2, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if h2.Len() != 100 {
		t.Fatalf("expected 100, got %d", h2.Len())
	}
}

// ---- splitStatements tests ----

func TestSplitStatementsBasic(t *testing.T) {
	input := "SELECT 1; SELECT 2; SELECT 3;"
	stmts := splitStatements(input)
	if len(stmts) != 3 {
		t.Fatalf("expected 3 statements, got %d: %v", len(stmts), stmts)
	}
}

func TestSplitStatementsStringLiteral(t *testing.T) {
	input := "INSERT INTO t VALUES ('he;llo');"
	stmts := splitStatements(input)
	if len(stmts) != 1 {
		t.Fatalf("expected 1 statement (semicolon inside string), got %d", len(stmts))
	}
}

func TestSplitStatementsSingleLineComment(t *testing.T) {
	input := "-- comment\nSELECT 1; -- another\nSELECT 2;"
	stmts := splitStatements(input)
	if len(stmts) != 2 {
		t.Fatalf("expected 2 statements, got %d: %v", len(stmts), stmts)
	}
}

func TestSplitStatementsBlockComment(t *testing.T) {
	input := "/* ignore this ; */ SELECT 42;"
	stmts := splitStatements(input)
	if len(stmts) != 1 {
		t.Fatalf("expected 1 statement, got %d: %v", len(stmts), stmts)
	}
}

func TestSplitStatementsEmpty(t *testing.T) {
	stmts := splitStatements("")
	if len(stmts) != 0 {
		t.Fatalf("expected 0 for empty input, got %d", len(stmts))
	}
}

func TestSplitStatementsTrailingWhitespace(t *testing.T) {
	input := "SELECT 1;   \n  \t  "
	stmts := splitStatements(input)
	// Trailing whitespace-only fragment should not produce a statement.
	if len(stmts) != 1 {
		t.Fatalf("expected 1, got %d: %v", len(stmts), stmts)
	}
}

func TestSplitStatementsEscapedQuote(t *testing.T) {
	// '' inside a string is an escaped single quote.
	input := "SELECT 'it''s fine';"
	stmts := splitStatements(input)
	if len(stmts) != 1 {
		t.Fatalf("expected 1, got %d", len(stmts))
	}
}

// ---- PrintResultSet tests ----

func TestPrintResultSet(t *testing.T) {
	rs := &executor.ResultSet{
		Columns: []string{"id", "name"},
		Rows: [][]types.Value{
			{types.IntValue(1), types.StringValue("Alice")},
			{types.IntValue(2), types.StringValue("Bob")},
		},
		Timing: 3 * time.Millisecond,
	}
	var buf bytes.Buffer
	PrintResultSet(&buf, rs)
	out := buf.String()

	// Must contain column headers.
	if !strings.Contains(out, "id") || !strings.Contains(out, "name") {
		t.Errorf("output missing column headers: %s", out)
	}
	// Must contain row data.
	if !strings.Contains(out, "Alice") || !strings.Contains(out, "Bob") {
		t.Errorf("output missing row data: %s", out)
	}
	// Must contain row count.
	if !strings.Contains(out, "2 rows") {
		t.Errorf("output missing row count: %s", out)
	}
	// Must contain box-drawing separators.
	if !strings.Contains(out, "+") || !strings.Contains(out, "|") {
		t.Errorf("output missing box-drawing characters: %s", out)
	}
}

func TestPrintResultSetSingleRow(t *testing.T) {
	rs := &executor.ResultSet{
		Columns: []string{"x"},
		Rows:    [][]types.Value{{types.IntValue(42)}},
	}
	var buf bytes.Buffer
	PrintResultSet(&buf, rs)
	out := buf.String()
	if !strings.Contains(out, "1 row") {
		t.Errorf("expected '1 row', got: %s", out)
	}
}

func TestPrintResultSetEmpty(t *testing.T) {
	rs := &executor.ResultSet{}
	var buf bytes.Buffer
	PrintResultSet(&buf, rs)
	out := buf.String()
	if !strings.Contains(out, "Empty set") {
		t.Errorf("expected 'Empty set', got: %s", out)
	}
}

func TestPrintResultSetNullValue(t *testing.T) {
	rs := &executor.ResultSet{
		Columns: []string{"val"},
		Rows:    [][]types.Value{{types.NullValue()}},
	}
	var buf bytes.Buffer
	PrintResultSet(&buf, rs)
	out := buf.String()
	if !strings.Contains(out, "NULL") {
		t.Errorf("expected NULL in output, got: %s", out)
	}
}

// ---- PrintDML tests ----

func TestPrintDMLInsert(t *testing.T) {
	rs := &executor.ResultSet{RowsAffected: 1, Timing: time.Millisecond}
	var buf bytes.Buffer
	PrintDML(&buf, "INSERT", rs)
	out := buf.String()
	if !strings.Contains(out, "INSERT OK") {
		t.Errorf("expected 'INSERT OK', got: %s", out)
	}
	if !strings.Contains(out, "1 row inserted") {
		t.Errorf("expected '1 row inserted', got: %s", out)
	}
}

func TestPrintDMLUpdate(t *testing.T) {
	rs := &executor.ResultSet{RowsAffected: 3}
	var buf bytes.Buffer
	PrintDML(&buf, "UPDATE", rs)
	out := buf.String()
	if !strings.Contains(out, "UPDATE OK") {
		t.Errorf("expected 'UPDATE OK', got: %s", out)
	}
	if !strings.Contains(out, "3 rows affected") {
		t.Errorf("expected '3 rows affected', got: %s", out)
	}
}

func TestPrintDMLDelete(t *testing.T) {
	rs := &executor.ResultSet{RowsAffected: 0}
	var buf bytes.Buffer
	PrintDML(&buf, "DELETE", rs)
	out := buf.String()
	if !strings.Contains(out, "DELETE OK") {
		t.Errorf("expected 'DELETE OK', got: %s", out)
	}
	if !strings.Contains(out, "0 rows affected") {
		t.Errorf("expected '0 rows affected', got: %s", out)
	}
}

func TestPrintDMLUpsert(t *testing.T) {
	rs := &executor.ResultSet{RowsAffected: 2}
	var buf bytes.Buffer
	PrintDML(&buf, "UPSERT", rs)
	out := buf.String()
	if !strings.Contains(out, "UPSERT OK") {
		t.Errorf("expected 'UPSERT OK', got: %s", out)
	}
}

func TestPrintDMLPluralSingular(t *testing.T) {
	// 1 row → "row" (singular)
	rs1 := &executor.ResultSet{RowsAffected: 1}
	var buf1 bytes.Buffer
	PrintDML(&buf1, "INSERT", rs1)
	if !strings.Contains(buf1.String(), "1 row inserted") {
		t.Errorf("expected singular 'row', got: %s", buf1.String())
	}

	// 2 rows → "rows" (plural)
	rs2 := &executor.ResultSet{RowsAffected: 2}
	var buf2 bytes.Buffer
	PrintDML(&buf2, "INSERT", rs2)
	if !strings.Contains(buf2.String(), "2 rows inserted") {
		t.Errorf("expected plural 'rows', got: %s", buf2.String())
	}
}

// ---- PrintError tests ----

func TestPrintError(t *testing.T) {
	err := &testErr{msg: "table not found"}
	var buf bytes.Buffer
	PrintError(&buf, err)
	out := buf.String()
	if !strings.Contains(out, "ERROR:") {
		t.Errorf("expected 'ERROR:' prefix, got: %s", out)
	}
	if !strings.Contains(out, "table not found") {
		t.Errorf("expected error message in output, got: %s", out)
	}
}

// testErr is a simple error for testing.
type testErr struct{ msg string }

func (e *testErr) Error() string { return e.msg }

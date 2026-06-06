package owldb

import (
	"encoding/json"
	"testing"
)

// TestResultSetJSON verifies that ResultSet marshals/unmarshals correctly.
func TestResultSetJSON(t *testing.T) {
	rs := &ResultSet{
		Columns:      []string{"id", "name"},
		Rows:         [][]string{{"1", "Alice"}, {"2", "Bob"}},
		RowsAffected: 2,
	}

	data, err := json.Marshal(rs)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var got ResultSet
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if len(got.Columns) != 2 {
		t.Fatalf("columns: expected 2, got %d", len(got.Columns))
	}
	if got.Columns[0] != "id" || got.Columns[1] != "name" {
		t.Fatalf("columns mismatch: %v", got.Columns)
	}
	if len(got.Rows) != 2 {
		t.Fatalf("rows: expected 2, got %d", len(got.Rows))
	}
	if got.Rows[0][0] != "1" || got.Rows[0][1] != "Alice" {
		t.Fatalf("row0 mismatch: %v", got.Rows[0])
	}
	if got.Rows[1][0] != "2" || got.Rows[1][1] != "Bob" {
		t.Fatalf("row1 mismatch: %v", got.Rows[1])
	}
	if got.RowsAffected != 2 {
		t.Fatalf("rows_affected: expected 2, got %d", got.RowsAffected)
	}
}

// TestResultSetJSONEmpty verifies marshalling an empty ResultSet.
func TestResultSetJSONEmpty(t *testing.T) {
	rs := &ResultSet{}
	data, err := json.Marshal(rs)
	if err != nil {
		t.Fatalf("marshal empty: %v", err)
	}
	var got ResultSet
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("unmarshal empty: %v", err)
	}
	if got.Columns != nil && len(got.Columns) != 0 {
		t.Fatalf("expected nil/empty columns, got %v", got.Columns)
	}
	if got.RowsAffected != 0 {
		t.Fatalf("expected 0 rows_affected, got %d", got.RowsAffected)
	}
}

// TestResultSetJSONNullRows verifies that null rows field in JSON is handled.
func TestResultSetJSONNullRows(t *testing.T) {
	raw := `{"columns":["x"],"rows":null,"rows_affected":5}`
	var rs ResultSet
	if err := json.Unmarshal([]byte(raw), &rs); err != nil {
		t.Fatalf("unmarshal null rows: %v", err)
	}
	if rs.RowsAffected != 5 {
		t.Fatalf("expected rows_affected=5, got %d", rs.RowsAffected)
	}
	if len(rs.Rows) != 0 {
		t.Fatalf("expected 0 rows for null, got %d", len(rs.Rows))
	}
}

// TestConnectNoServer verifies that Connect returns an error when no server is running.
func TestConnectNoServer(t *testing.T) {
	// Port 1 is privileged and never used for OwlDB — connection must fail.
	_, err := Connect("127.0.0.1:19374", "root", "")
	if err == nil {
		t.Fatal("expected error connecting to a non-listening address, got nil")
	}
}

// TestResultSetJSONFieldNames verifies the json tags are correct.
func TestResultSetJSONFieldNames(t *testing.T) {
	rs := ResultSet{
		Columns:      []string{"col"},
		Rows:         [][]string{{"val"}},
		RowsAffected: 1,
	}
	data, _ := json.Marshal(rs)
	raw := string(data)
	for _, key := range []string{`"columns"`, `"rows"`, `"rows_affected"`} {
		found := false
		for i := 0; i+len(key) <= len(raw); i++ {
			if raw[i:i+len(key)] == key {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("json field %s not found in %s", key, raw)
		}
	}
}

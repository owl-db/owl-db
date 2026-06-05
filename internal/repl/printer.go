package repl

import (
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/hemish/owldb/internal/executor"
	"github.com/hemish/owldb/internal/types"
)

// PrintResultSet writes a SELECT result in box-drawing table format.
func PrintResultSet(w io.Writer, rs *executor.ResultSet) {
	if len(rs.Columns) == 0 {
		fmt.Fprintf(w, "Empty set (%.3fs)\n", rs.Timing.Seconds())
		return
	}

	widths := make([]int, len(rs.Columns))
	for i, col := range rs.Columns {
		widths[i] = utf8.RuneCountInString(col)
	}
	strRows := make([][]string, len(rs.Rows))
	for r, row := range rs.Rows {
		strRows[r] = make([]string, len(row))
		for c, val := range row {
			s := valueStr(val)
			strRows[r][c] = s
			if n := utf8.RuneCountInString(s); n > widths[c] {
				widths[c] = n
			}
		}
	}

	sep := buildSep(widths)
	fmt.Fprintln(w, sep)
	fmt.Fprint(w, "|")
	for i, col := range rs.Columns {
		fmt.Fprintf(w, " %-*s |", widths[i], col)
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, sep)

	for _, row := range strRows {
		fmt.Fprint(w, "|")
		for i, cell := range row {
			fmt.Fprintf(w, " %-*s |", widths[i], cell)
		}
		fmt.Fprintln(w)
	}
	fmt.Fprintln(w, sep)

	n := len(rs.Rows)
	word := "rows"
	if n == 1 {
		word = "row"
	}
	fmt.Fprintf(w, "%d %s in set (%.3fs)\n", n, word, rs.Timing.Seconds())
}

// PrintDML prints a DML result (INSERT/UPDATE/DELETE).
func PrintDML(w io.Writer, verb string, rs *executor.ResultSet) {
	n := rs.RowsAffected
	word := "rows"
	if n == 1 {
		word = "row"
	}
	switch verb {
	case "INSERT":
		fmt.Fprintf(w, "INSERT OK — %d %s inserted (%.3fs)\n", n, word, rs.Timing.Seconds())
	case "UPDATE":
		fmt.Fprintf(w, "UPDATE OK — %d %s affected (%.3fs)\n", n, word, rs.Timing.Seconds())
	case "DELETE":
		fmt.Fprintf(w, "DELETE OK — %d %s affected (%.3fs)\n", n, word, rs.Timing.Seconds())
	case "UPSERT":
		fmt.Fprintf(w, "UPSERT OK — %d %s affected (%.3fs)\n", n, word, rs.Timing.Seconds())
	default:
		fmt.Fprintf(w, "%s OK — %d %s affected (%.3fs)\n", verb, n, word, rs.Timing.Seconds())
	}
}

// PrintDDL prints a DDL completion line.
func PrintDDL(w io.Writer, stmt string) {
	fmt.Fprintf(w, "%s OK\n", strings.ToUpper(stmt))
}

// PrintError prints an error in OwlDB format.
func PrintError(w io.Writer, err error) {
	fmt.Fprintf(w, "ERROR: %s\n", err.Error())
}

func buildSep(widths []int) string {
	var b strings.Builder
	b.WriteByte('+')
	for _, w := range widths {
		b.WriteString(strings.Repeat("-", w+2))
		b.WriteByte('+')
	}
	return b.String()
}

func valueStr(v types.Value) string {
	if v.IsNull {
		return "NULL"
	}
	return v.String()
}

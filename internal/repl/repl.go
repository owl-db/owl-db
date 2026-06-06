package repl

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/hemish/owldb/internal/analyzer"
	"github.com/hemish/owldb/internal/auth"
	"github.com/hemish/owldb/internal/executor"
	"github.com/hemish/owldb/internal/lexer"
	"github.com/hemish/owldb/internal/parser"
	"github.com/hemish/owldb/internal/planner"
	"github.com/hemish/owldb/internal/storage"
	"github.com/hemish/owldb/internal/txn"
	"golang.org/x/term"
)

const (
	version = "OwlDB 1.0.0"

	// escape sequences
	keyUp    = "\x1b[A"
	keyDown  = "\x1b[B"
	keyRight = "\x1b[C"
	keyLeft  = "\x1b[D"
	keyHome  = "\x1b[H"
	keyEnd   = "\x1b[F"
	keyDel   = "\x1b[3~"
)

// REPL is the interactive query shell.
type REPL struct {
	engine   storage.StorageEngine
	exec     *executor.Executor
	analyzer *analyzer.Analyzer
	planner  *planner.Planner
	history  *History
	out      io.Writer
	timing   bool
	pager    bool
	fd       int
}

// New creates a REPL backed by engine, saving history to historyPath.
func New(engine storage.StorageEngine, historyPath string) (*REPL, error) {
	hist, err := Load(historyPath)
	if err != nil {
		hist = NewHistory(historyPath, defaultHistorySize)
	}
	cat := engine.GetCatalog()
	a := analyzer.New(cat, "")
	p := planner.New(cat, "")
	e := executor.New(engine)
	return &REPL{
		engine:   engine,
		exec:     e,
		analyzer: a,
		planner:  p,
		history:  hist,
		out:      os.Stdout,
		fd:       int(os.Stdin.Fd()),
	}, nil
}

// SetOutput redirects REPL output (used in tests).
func (r *REPL) SetOutput(w io.Writer) { r.out = w }

// SetTxnManager wires a TxnManager and LockManager into the executor.
func (r *REPL) SetTxnManager(tm *txn.TxnManager, lm *txn.LockManager) {
	r.exec.SetTxnManager(tm)
	r.exec.SetLockManager(lm)
}

// SetUserStore wires a UserStore into the REPL and executor for auth and privilege checking.
func (r *REPL) SetUserStore(us *auth.UserStore, username string) {
	r.exec.SetUserStore(us)
	r.exec.SetUser(username)
}

// Run starts the REPL loop. Returns when the user exits.
func (r *REPL) Run() error {
	defer r.history.Save()

	isTerminal := term.IsTerminal(r.fd)

	var buf strings.Builder
	histIdx := r.history.Len()

	for {
		prompt := r.prompt(buf.Len() > 0)
		fmt.Fprint(r.out, prompt)

		var line string
		var err error
		if isTerminal {
			line, err = r.readLineRaw(&histIdx, &buf)
		} else {
			line, err = readLineSimple()
		}

		if err == io.EOF {
			fmt.Fprintln(r.out)
			return nil
		}
		if err != nil {
			return err
		}

		// Ctrl+C: already handled inside readLineRaw; if we get an empty
		// line back with a special sentinel, clear buffer.
		if line == "\x03" {
			buf.Reset()
			histIdx = r.history.Len()
			fmt.Fprintln(r.out)
			continue
		}

		// Meta-commands start with \ and are single-line.
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "\\") && buf.Len() == 0 {
			if stop := r.execMeta(trimmed); stop {
				return nil
			}
			continue
		}

		buf.WriteString(line)
		buf.WriteByte('\n')

		// Execute when the accumulated buffer ends with a semicolon.
		full := strings.TrimSpace(buf.String())
		if strings.HasSuffix(full, ";") {
			r.history.Add(full)
			histIdx = r.history.Len()
			r.runQuery(full)
			buf.Reset()
		}
	}
}

// RunQuery executes a single OQL query string and prints the result.
// The input should include a trailing semicolon.
func (r *REPL) RunQuery(input string) {
	r.runQuery(input)
}

// RunScript executes a multi-statement OQL script from a reader.
func (r *REPL) RunScript(src io.Reader) error {
	data, err := io.ReadAll(src)
	if err != nil {
		return err
	}
	stmts := splitStatements(string(data))
	for _, s := range stmts {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		r.runQuery(s + ";")
	}
	return nil
}

func (r *REPL) runQuery(input string) {
	lx := lexer.New(input)
	tokens := lx.Tokenise()
	p := parser.New(tokens)
	stmts, err := p.ParseAll()
	if err != nil {
		PrintError(r.out, err)
		return
	}
	for _, stmt := range stmts {
		if err := r.analyzer.Analyse(stmt); err != nil {
			PrintError(r.out, err)
			continue
		}
		plan, err := r.planner.Plan(stmt)
		if err != nil {
			PrintError(r.out, err)
			continue
		}
		rs, err := r.exec.Execute(plan)
		if err != nil {
			PrintError(r.out, err)
			continue
		}
		r.printResult(stmt, rs)
		// Sync currentDB across components after USE.
		db := r.exec.GetDatabase()
		r.analyzer.SetDatabase(db)
		r.planner.SetDatabase(db)
	}
}

func (r *REPL) printResult(stmt interface{}, rs *executor.ResultSet) {
	switch s := stmt.(type) {
	case *parser.SelectStmt:
		_ = s
		PrintResultSet(r.out, rs)
	case *parser.InsertStmt:
		if !r.timing {
			rs.Timing = 0
		}
		if len(rs.Columns) > 0 {
			PrintResultSet(r.out, rs)
		} else {
			PrintDML(r.out, "INSERT", rs)
		}
	case *parser.UpdateStmt:
		if len(rs.Columns) > 0 {
			PrintResultSet(r.out, rs)
		} else {
			PrintDML(r.out, "UPDATE", rs)
		}
	case *parser.DeleteStmt:
		if len(rs.Columns) > 0 {
			PrintResultSet(r.out, rs)
		} else {
			PrintDML(r.out, "DELETE", rs)
		}
	case *parser.UpsertStmt:
		PrintDML(r.out, "UPSERT", rs)
	case *parser.CreateTableStmt:
		PrintDDL(r.out, "CREATE TABLE")
	case *parser.DropTableStmt:
		PrintDDL(r.out, "DROP TABLE")
	case *parser.CreateDatabaseStmt:
		PrintDDL(r.out, "CREATE DATABASE")
	case *parser.DropDatabaseStmt:
		PrintDDL(r.out, "DROP DATABASE")
	case *parser.AlterTableStmt:
		PrintDDL(r.out, "ALTER TABLE")
	case *parser.TruncateTableStmt:
		PrintDDL(r.out, "TRUNCATE TABLE")
	case *parser.CreateIndexStmt:
		PrintDDL(r.out, "CREATE INDEX")
	case *parser.DropIndexStmt:
		PrintDDL(r.out, "DROP INDEX")
	default:
		// Utility / TCL / DCL — show result set if present.
		if len(rs.Columns) > 0 || len(rs.Rows) > 0 {
			PrintResultSet(r.out, rs)
		} else if rs.RowsAffected > 0 {
			fmt.Fprintf(r.out, "OK — %d rows affected\n", rs.RowsAffected)
		} else {
			fmt.Fprintln(r.out, "OK")
		}
	}
}

// prompt returns the REPL prompt string.
func (r *REPL) prompt(continuation bool) string {
	if continuation {
		return "   ...> "
	}
	db := r.exec.GetDatabase()
	if db == "" {
		return "owldb> "
	}
	return fmt.Sprintf("owldb(%s)> ", db)
}

// execMeta handles \-prefixed meta-commands. Returns true to exit.
func (r *REPL) execMeta(cmd string) bool {
	parts := strings.Fields(cmd)
	if len(parts) == 0 {
		return false
	}
	switch parts[0] {
	case `\q`, `\quit`:
		return true
	case `\c`:
		if len(parts) < 2 {
			fmt.Fprintln(r.out, "usage: \\c <dbname>")
			return false
		}
		r.runQuery(fmt.Sprintf("USE %s;", parts[1]))
	case `\l`:
		r.runQuery("SHOW DATABASES;")
	case `\dt`:
		r.runQuery("SHOW TABLES;")
	case `\d`:
		if len(parts) < 2 {
			fmt.Fprintln(r.out, "usage: \\d <tablename>")
			return false
		}
		r.runQuery(fmt.Sprintf("DESCRIBE %s;", parts[1]))
	case `\i`:
		if len(parts) < 2 {
			fmt.Fprintln(r.out, "usage: \\i <filepath>")
			return false
		}
		f, err := os.Open(filepath.Clean(parts[1]))
		if err != nil {
			PrintError(r.out, err)
			return false
		}
		defer f.Close()
		if err := r.RunScript(f); err != nil {
			PrintError(r.out, err)
		}
	case `\timing`:
		if len(parts) >= 2 && parts[1] == "off" {
			r.timing = false
			fmt.Fprintln(r.out, "Timing off.")
		} else {
			r.timing = true
			fmt.Fprintln(r.out, "Timing on.")
		}
	case `\pager`:
		if len(parts) >= 2 && parts[1] == "off" {
			r.pager = false
			fmt.Fprintln(r.out, "Pager off.")
		} else {
			r.pager = true
			fmt.Fprintln(r.out, "Pager on.")
		}
	case `\clear`:
		fmt.Fprint(r.out, "\033[2J\033[H")
	case `\history`:
		entries := r.history.All()
		for i, e := range entries {
			fmt.Fprintf(r.out, "  %d  %s\n", i+1, e)
		}
	case `\indexes`:
		r.runQuery("SHOW INDEXES;")
	case `\version`:
		fmt.Fprintln(r.out, version)
	default:
		fmt.Fprintf(r.out, "unknown meta-command: %s\n", parts[0])
	}
	return false
}

// readLineRaw reads one logical line from a raw terminal, handling:
//   - printable characters (echo + append)
//   - backspace
//   - Ctrl+C (returns "\x03")
//   - Ctrl+D on empty line (returns io.EOF)
//   - arrow up/down (history navigation)
//   - Enter (returns accumulated line)
func (r *REPL) readLineRaw(histIdx *int, buf *strings.Builder) (string, error) {
	oldState, err := term.MakeRaw(r.fd)
	if err != nil {
		return readLineSimple()
	}
	defer term.Restore(r.fd, oldState)

	var lineBuf []rune
	cursor := 0

	writeByte := func(b byte) { os.Stdout.Write([]byte{b}) }
	writeStr := func(s string) { os.Stdout.WriteString(s) }

	redrawLine := func() {
		writeStr("\r\033[K")
		writeStr(r.prompt(buf.Len() > 0))
		writeStr(string(lineBuf))
		// Move cursor to correct position.
		if cursor < len(lineBuf) {
			fmt.Fprintf(os.Stdout, "\033[%dD", len(lineBuf)-cursor)
		}
	}

	b := make([]byte, 1)
	for {
		_, err := os.Stdin.Read(b)
		if err != nil {
			return "", io.EOF
		}
		ch := b[0]

		switch {
		case ch == '\r' || ch == '\n':
			writeStr("\r\n")
			return string(lineBuf), nil

		case ch == 3: // Ctrl+C
			writeStr("^C\r\n")
			return "\x03", nil

		case ch == 4: // Ctrl+D
			if len(lineBuf) == 0 && buf.Len() == 0 {
				return "", io.EOF
			}

		case ch == 127 || ch == 8: // backspace
			if cursor > 0 {
				lineBuf = append(lineBuf[:cursor-1], lineBuf[cursor:]...)
				cursor--
				redrawLine()
			}

		case ch == 0x1b: // escape sequence
			seq := make([]byte, 2)
			os.Stdin.Read(seq)
			if seq[0] != '[' {
				continue
			}
			switch seq[1] {
			case 'A': // up
				if *histIdx > 0 {
					*histIdx--
					entry := r.history.Get(*histIdx)
					lineBuf = []rune(entry)
					cursor = len(lineBuf)
					redrawLine()
				}
			case 'B': // down
				if *histIdx < r.history.Len()-1 {
					*histIdx++
					entry := r.history.Get(*histIdx)
					lineBuf = []rune(entry)
					cursor = len(lineBuf)
					redrawLine()
				} else {
					*histIdx = r.history.Len()
					lineBuf = lineBuf[:0]
					cursor = 0
					redrawLine()
				}
			case 'C': // right
				if cursor < len(lineBuf) {
					cursor++
					writeStr("\033[C")
				}
			case 'D': // left
				if cursor > 0 {
					cursor--
					writeStr("\033[D")
				}
			case 'H': // home
				cursor = 0
				redrawLine()
			case 'F': // end
				cursor = len(lineBuf)
				redrawLine()
			case '3': // DEL (0x1b[3~)
				extra := make([]byte, 1)
				os.Stdin.Read(extra)
				if extra[0] == '~' && cursor < len(lineBuf) {
					lineBuf = append(lineBuf[:cursor], lineBuf[cursor+1:]...)
					redrawLine()
				}
			}

		default:
			if ch >= 32 { // printable
				r := rune(ch)
				lineBuf = append(lineBuf[:cursor], append([]rune{r}, lineBuf[cursor:]...)...)
				cursor++
				// Efficient: if cursor is at end just write the char.
				if cursor == len(lineBuf) {
					writeByte(ch)
				} else {
					redrawLine()
				}
			}
		}
	}
}

// readLineSimple reads a line from stdin without raw mode (for pipes/scripts).
func readLineSimple() (string, error) {
	var b strings.Builder
	buf := make([]byte, 1)
	for {
		_, err := os.Stdin.Read(buf)
		if err != nil {
			if b.Len() > 0 {
				return b.String(), nil
			}
			return "", io.EOF
		}
		if buf[0] == '\n' {
			return b.String(), nil
		}
		b.WriteByte(buf[0])
	}
}

// splitStatements splits a script into individual statements on semicolons,
// respecting single-quoted strings and -- comments.
func splitStatements(src string) []string {
	var stmts []string
	var cur strings.Builder
	inStr := false
	i := 0
	for i < len(src) {
		ch := src[i]
		if inStr {
			cur.WriteByte(ch)
			if ch == '\'' {
				if i+1 < len(src) && src[i+1] == '\'' {
					cur.WriteByte(src[i+1])
					i += 2
					continue
				}
				inStr = false
			}
			i++
			continue
		}
		// Single-line comment.
		if ch == '-' && i+1 < len(src) && src[i+1] == '-' {
			for i < len(src) && src[i] != '\n' {
				i++
			}
			continue
		}
		// Block comment.
		if ch == '/' && i+1 < len(src) && src[i+1] == '*' {
			i += 2
			for i+1 < len(src) {
				if src[i] == '*' && src[i+1] == '/' {
					i += 2
					break
				}
				i++
			}
			continue
		}
		if ch == '\'' {
			inStr = true
			cur.WriteByte(ch)
			i++
			continue
		}
		if ch == ';' {
			stmts = append(stmts, cur.String())
			cur.Reset()
			i++
			continue
		}
		cur.WriteByte(ch)
		i++
	}
	if s := strings.TrimSpace(cur.String()); s != "" {
		stmts = append(stmts, s)
	}
	return stmts
}

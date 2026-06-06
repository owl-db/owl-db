// Command owldb is the OwlDB database server and interactive REPL.
package main

import (
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/hemish/owldb/internal/analyzer"
	"github.com/hemish/owldb/internal/auth"
	"github.com/hemish/owldb/internal/executor"
	"github.com/hemish/owldb/internal/lexer"
	"github.com/hemish/owldb/internal/parser"
	"github.com/hemish/owldb/internal/pgwire"
	"github.com/hemish/owldb/internal/planner"
	"github.com/hemish/owldb/internal/repl"
	"github.com/hemish/owldb/internal/storage"
	"github.com/hemish/owldb/internal/txn"
	"github.com/hemish/owldb/internal/types"
)

// Wire protocol message types (same as pkg/owldb/client.go).
const (
	msgQuery  uint16 = 0x0001
	msgAuth   uint16 = 0x0002
	msgPing   uint16 = 0x0003
	msgResult uint16 = 0x0010
	msgError  uint16 = 0x0011
	msgAuthOK uint16 = 0x0012
	msgPong   uint16 = 0x0013
)

// systemDB is the reserved database used to store user accounts.
const systemDB = "_system"

func main() {
	dataDir := flag.String("datadir", "./owldb_data", "data directory path")
	memory := flag.Bool("memory", false, "in-memory mode, no disk writes")
	server := flag.Bool("server", false, "start TCP server instead of REPL")
	port := flag.Int("port", 5678, "TCP port for server mode")
	pgPort := flag.Int("pgport", 5432, "PostgreSQL wire protocol port (0 to disable)")
	vacuumInterval := flag.Duration("vacuum-interval", 0, "auto-vacuum interval (0 = disabled, e.g. 30m)")
	file := flag.String("file", "", "path to .oql script file to execute")
	exec := flag.String("exec", "", "execute a single OQL statement and exit")
	user := flag.String("user", "root", "login username")
	password := flag.String("password", "", "login password (prompted if not set)")
	pageSize := flag.Int("pagesize", 4096, "storage page size in bytes (unused in memory mode)")
	bufferSize := flag.Int("buffersize", 256, "buffer pool size in pages (unused in memory mode)")
	loglevel := flag.String("loglevel", "info", "log level: debug, info, warn, error")
	logfile := flag.String("logfile", "", "log output file path (default: stderr)")
	flag.Parse()

	_ = pageSize
	_ = bufferSize

	setupLogging(*loglevel, *logfile)

	var engine storage.StorageEngine
	if *memory {
		engine = storage.NewMemEngine()
	} else {
		if err := os.MkdirAll(*dataDir, 0o750); err != nil {
			log.Fatalf("create data dir: %v", err)
		}
		var err error
		engine, err = storage.New(*dataDir)
		if err != nil {
			log.Fatalf("open storage: %v", err)
		}
	}

	// Ensure the system database exists for user storage.
	_ = engine.GetCatalog().CreateDatabase(systemDB)

	lockMgr := txn.NewLockManager()
	txnMgr := txn.NewTxnManager(lockMgr)
	userStore := auth.NewUserStore(engine.GetCatalog(), systemDB)

	if *vacuumInterval > 0 {
		go startAutoVacuum(engine, *vacuumInterval)
	}

	if *server {
		if *pgPort > 0 {
			go runPGServer(engine, txnMgr, lockMgr, userStore, *pgPort)
		}
		runServer(engine, txnMgr, lockMgr, userStore, *port)
		return
	}

	// Resolve the login password: flag > prompt.
	resolvedPassword := *password
	if resolvedPassword == "" && !*server {
		// Prompt interactively when a terminal is attached.
		fd := int(os.Stdin.Fd())
		if term.IsTerminal(fd) {
			fmt.Fprintf(os.Stderr, "Password for %s: ", *user)
			raw, err := term.ReadPassword(fd)
			fmt.Fprintln(os.Stderr) // newline after hidden input
			if err == nil {
				resolvedPassword = string(raw)
			}
		}
	}

	histPath := filepath.Join(os.Getenv("HOME"), ".owldb_history")
	r, err := repl.New(engine, histPath)
	if err != nil {
		log.Fatalf("create repl: %v", err)
	}
	r.SetTxnManager(txnMgr, lockMgr)

	// Authenticate user if a password was provided or prompted.
	if resolvedPassword != "" {
		ud, authErr := userStore.Authenticate(*user, resolvedPassword)
		if authErr != nil {
			// If authentication fails it may be because no users exist yet.
			// In that case we continue as an unauthenticated session.
			slog.Warn("authentication failed", "user", *user, "err", authErr)
		} else {
			r.SetUserStore(userStore, ud.Username)
		}
	}

	// --exec: run a single statement and exit (no REPL).
	if *exec != "" {
		q := strings.TrimSpace(*exec)
		if !strings.HasSuffix(q, ";") {
			q += ";"
		}
		r.RunQuery(q)
		return
	}

	if *file != "" {
		f, err := os.Open(filepath.Clean(*file))
		if err != nil {
			log.Fatalf("open script: %v", err)
		}
		defer f.Close()
		if err := r.RunScript(f); err != nil {
			log.Fatalf("run script: %v", err)
		}
		return
	}

	fmt.Printf("OwlDB 1.0.0\nType 'help;' or '\\version' for information.\n\n")
	if err := r.Run(); err != nil {
		log.Fatalf("repl: %v", err)
	}
}

// setupLogging configures slog based on flags.
func setupLogging(level, path string) {
	var w io.Writer = os.Stderr
	if path != "" {
		f, err := os.OpenFile(filepath.Clean(path), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
		if err != nil {
			log.Fatalf("open log file: %v", err)
		}
		w = f
	}

	var lvl slog.Level
	switch strings.ToLower(level) {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: lvl})))
}

// runServer starts a TCP server on the given port.
func runServer(engine storage.StorageEngine, txnMgr *txn.TxnManager, lockMgr *txn.LockManager, userStore *auth.UserStore, port int) {
	addr := fmt.Sprintf(":%d", port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatalf("listen %s: %v", addr, err)
	}
	slog.Info("owldb tcp server listening", "addr", addr)
	for {
		conn, err := ln.Accept()
		if err != nil {
			slog.Error("accept error", "err", err)
			continue
		}
		go handleConn(conn, engine, txnMgr, lockMgr, userStore)
	}
}

// handleConn handles one client TCP connection.
func handleConn(conn net.Conn, engine storage.StorageEngine, txnMgr *txn.TxnManager, lockMgr *txn.LockManager, userStore *auth.UserStore) {
	defer conn.Close()
	remote := conn.RemoteAddr().String()
	slog.Info("client connected", "remote", remote)
	defer slog.Info("client disconnected", "remote", remote)

	cat := engine.GetCatalog()
	a := analyzer.New(cat, "")
	p := planner.New(cat, "")
	e := executor.NewWithTxn(engine, txnMgr, lockMgr)

	// Expect AUTH as the first message.
	msgType, payload, err := recvMsg(conn)
	if err != nil || msgType != msgAuth {
		sendMsg(conn, msgError, []byte("authentication required"))
		return
	}
	if len(payload) < 2 {
		sendMsg(conn, msgError, []byte("malformed auth payload"))
		return
	}
	ulen := int(payload[0])
	if 1+ulen >= len(payload) {
		sendMsg(conn, msgError, []byte("malformed auth payload"))
		return
	}
	username := string(payload[1 : 1+ulen])
	password := string(payload[2+ulen:])

	if userStore != nil && password != "" {
		ud, authErr := userStore.Authenticate(username, password)
		if authErr != nil {
			sendMsg(conn, msgError, []byte("authentication failed"))
			return
		}
		e.SetUserStore(userStore)
		e.SetUser(ud.Username)
	}

	sendMsg(conn, msgAuthOK, nil)

	for {
		msgType, payload, err := recvMsg(conn)
		if err != nil {
			return
		}
		switch msgType {
		case msgPing:
			sendMsg(conn, msgPong, nil)

		case msgQuery:
			oql := string(payload)
			result, execErr := runQuery(oql, e, a, p)
			if execErr != nil {
				errData, _ := json.Marshal(map[string]string{"error": execErr.Error()})
				sendMsg(conn, msgError, errData)
				continue
			}
			data, _ := json.Marshal(result)
			sendMsg(conn, msgResult, data)

		default:
			sendMsg(conn, msgError, []byte("unknown message type"))
		}
	}
}

// wireResultSet is the JSON shape sent over the wire.
type wireResultSet struct {
	Columns      []string   `json:"columns"`
	Rows         [][]string `json:"rows"`
	RowsAffected int64      `json:"rows_affected"`
}

func runQuery(oql string, e *executor.Executor, a *analyzer.Analyzer, p *planner.Planner) (*wireResultSet, error) {
	lx := lexer.New(oql)
	tokens := lx.Tokenise()
	pr := parser.New(tokens)
	stmts, err := pr.ParseAll()
	if err != nil {
		return nil, err
	}

	var last *wireResultSet
	for _, stmt := range stmts {
		if err := a.Analyse(stmt); err != nil {
			return nil, err
		}
		plan, err := p.Plan(stmt)
		if err != nil {
			return nil, err
		}
		rs, err := e.Execute(plan)
		if err != nil {
			return nil, err
		}
		db := e.GetDatabase()
		a.SetDatabase(db)
		p.SetDatabase(db)

		wr := &wireResultSet{
			Columns:      rs.Columns,
			RowsAffected: rs.RowsAffected,
		}
		for _, row := range rs.Rows {
			strRow := make([]string, len(row))
			for i, v := range row {
				if v.IsNull {
					strRow[i] = "NULL"
				} else {
					strRow[i] = valueToString(v)
				}
			}
			wr.Rows = append(wr.Rows, strRow)
		}
		last = wr
	}
	if last == nil {
		last = &wireResultSet{}
	}
	return last, nil
}

func valueToString(v types.Value) string {
	return v.String()
}

func sendMsg(conn net.Conn, msgType uint16, payload []byte) {
	hdr := make([]byte, 6)
	binary.BigEndian.PutUint16(hdr[0:2], msgType)
	binary.BigEndian.PutUint32(hdr[2:6], uint32(len(payload)))
	conn.Write(hdr)
	if len(payload) > 0 {
		conn.Write(payload)
	}
}

func recvMsg(conn net.Conn) (uint16, []byte, error) {
	hdr := make([]byte, 6)
	if _, err := io.ReadFull(conn, hdr); err != nil {
		return 0, nil, err
	}
	msgType := binary.BigEndian.Uint16(hdr[0:2])
	length := binary.BigEndian.Uint32(hdr[2:6])
	payload := make([]byte, length)
	if length > 0 {
		if _, err := io.ReadFull(conn, payload); err != nil {
			return 0, nil, err
		}
	}
	return msgType, payload, nil
}

// runPGServer listens on port and speaks the PostgreSQL v3 wire protocol.
func runPGServer(engine storage.StorageEngine, txnMgr *txn.TxnManager, lockMgr *txn.LockManager, userStore *auth.UserStore, port int) {
	addr := fmt.Sprintf(":%d", port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		slog.Error("pgwire listen failed", "addr", addr, "err", err)
		return
	}
	slog.Info("owldb pgwire server listening", "addr", addr)
	for {
		conn, err := ln.Accept()
		if err != nil {
			slog.Error("pgwire accept error", "err", err)
			continue
		}
		go handlePGConn(conn, engine, txnMgr, lockMgr, userStore)
	}
}

// handlePGConn handles one PostgreSQL wire-protocol client connection.
func handlePGConn(raw net.Conn, engine storage.StorageEngine, txnMgr *txn.TxnManager, lockMgr *txn.LockManager, userStore *auth.UserStore) {
	defer raw.Close()
	pgConn := pgwire.NewConn(raw)

	username, dbName, err := pgConn.Handshake()
	if err != nil {
		slog.Warn("pgwire handshake failed", "err", err)
		return
	}
	slog.Info("pgwire client connected", "user", username, "db", dbName)

	// Authenticate — we accept any user when the user store is empty.
	if userStore != nil {
		if _, authErr := userStore.Authenticate(username, ""); authErr != nil {
			// Password auth not enforced in pgwire for now; log but continue.
			slog.Debug("pgwire user not in store", "user", username)
		}
	}

	cat := engine.GetCatalog()
	an := analyzer.New(cat, dbName)
	pl := planner.New(cat, dbName)
	ex := executor.NewWithTxn(engine, txnMgr, lockMgr)
	if dbName != "" {
		ex.SetDatabase(dbName)
	}
	if userStore != nil {
		ex.SetUserStore(userStore)
		ex.SetUser(username)
	}

	for {
		tag, payload, err := pgConn.ReadMessage()
		if err != nil {
			return
		}
		switch tag {
		case 'X': // Terminate
			return
		case 'Q': // SimpleQuery
			sql := pgwire.QueryPayload(payload)
			if strings.TrimSpace(sql) == "" {
				_ = pgConn.SendReadyForQuery()
				continue
			}
			wr, execErr := runQuery(sql, ex, an, pl)
			// Propagate database changes back to analyzer/planner.
			db := ex.GetDatabase()
			an.SetDatabase(db)
			pl.SetDatabase(db)

			if execErr != nil {
				_ = pgConn.SendError("ERROR", "XX000", execErr.Error())
				_ = pgConn.SendReadyForQuery()
				continue
			}
			if len(wr.Columns) > 0 {
				if err := pgConn.SendRowDescription(wr.Columns); err != nil {
					return
				}
				for _, row := range wr.Rows {
					if err := pgConn.SendDataRow(row); err != nil {
						return
					}
				}
				tag := fmt.Sprintf("SELECT %d", len(wr.Rows))
				_ = pgConn.SendCommandComplete(tag)
			} else {
				// DML / DDL
				tag := pgCommandTag(sql, wr.RowsAffected)
				_ = pgConn.SendCommandComplete(tag)
			}
			_ = pgConn.SendReadyForQuery()
		default:
			// Ignore unknown message types (Sync, Flush, etc.) and send RFQ.
			_ = pgConn.SendReadyForQuery()
		}
	}
}

// startAutoVacuum periodically vacuums every table in every database.
func startAutoVacuum(engine storage.StorageEngine, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for range ticker.C {
		cat := engine.GetCatalog()
		for _, dbName := range cat.ListDatabases() {
			for _, tblName := range cat.ListTables(dbName) {
				if err := engine.VacuumTable(dbName, tblName); err != nil {
					slog.Warn("auto-vacuum failed", "db", dbName, "table", tblName, "err", err)
				}
			}
		}
	}
}

// pgCommandTag returns the PostgreSQL command tag for a non-SELECT statement.
func pgCommandTag(sql string, rowsAffected int64) string {
	upper := strings.ToUpper(strings.TrimSpace(sql))
	switch {
	case strings.HasPrefix(upper, "INSERT"):
		return fmt.Sprintf("INSERT 0 %d", rowsAffected)
	case strings.HasPrefix(upper, "UPDATE"):
		return fmt.Sprintf("UPDATE %d", rowsAffected)
	case strings.HasPrefix(upper, "DELETE"):
		return fmt.Sprintf("DELETE %d", rowsAffected)
	case strings.HasPrefix(upper, "CREATE"):
		return "CREATE"
	case strings.HasPrefix(upper, "DROP"):
		return "DROP"
	case strings.HasPrefix(upper, "ALTER"):
		return "ALTER"
	default:
		return "OK"
	}
}

package pgwire_test

import (
	"encoding/binary"
	"io"
	"net"
	"testing"

	"github.com/hemish/owldb/internal/pgwire"
)

// dial creates an in-process net.Pipe() pair and returns a Conn wrapping
// the server side plus the raw client-side connection.
func newPipe(t *testing.T) (*pgwire.Conn, net.Conn) {
	t.Helper()
	server, client := net.Pipe()
	t.Cleanup(func() { server.Close(); client.Close() })
	return pgwire.NewConn(server), client
}

// ---- helpers for writing raw PG messages from the "client" side ----

func writeInt32(w io.Writer, v int32) {
	b := make([]byte, 4)
	binary.BigEndian.PutUint32(b, uint32(v))
	w.Write(b)
}

func writeMsg(w io.Writer, tag byte, body []byte) {
	b := make([]byte, 1+4+len(body))
	b[0] = tag
	binary.BigEndian.PutUint32(b[1:], uint32(4+len(body)))
	copy(b[5:], body)
	w.Write(b)
}

// writeStartup writes a standard PG startup message (no SSL).
func writeStartup(w io.Writer, user, db string) {
	kv := "user\x00" + user + "\x00database\x00" + db + "\x00\x00"
	total := 4 + 4 + len(kv) // length field + protocol + kv pairs
	writeInt32(w, int32(total))
	writeInt32(w, 196608) // protocol 3.0
	w.Write([]byte(kv))
}

// readServerMsg reads one backend message (tag + length + body).
func readServerMsg(t *testing.T, r io.Reader) (byte, []byte) {
	t.Helper()
	tag := make([]byte, 1)
	if _, err := io.ReadFull(r, tag); err != nil {
		t.Fatalf("readServerMsg tag: %v", err)
	}
	var length int32
	if err := binary.Read(r, binary.BigEndian, &length); err != nil {
		t.Fatalf("readServerMsg length: %v", err)
	}
	body := make([]byte, length-4)
	if len(body) > 0 {
		if _, err := io.ReadFull(r, body); err != nil {
			t.Fatalf("readServerMsg body: %v", err)
		}
	}
	return tag[0], body
}

// TestHandshake verifies that Handshake sends AuthOK and ReadyForQuery.
func TestHandshake(t *testing.T) {
	pgConn, client := newPipe(t)

	type hsResult struct{ u, d string; err error }
	done := make(chan hsResult, 1)
	go func() {
		u, d, err := pgConn.Handshake()
		done <- hsResult{u, d, err}
	}()

	// Write startup in a goroutine so this goroutine can immediately read responses.
	// (net.Pipe is synchronous: write blocks until the other side reads.)
	go writeStartup(client, "alice", "mydb")

	// Drain backend messages: R (AuthOK), S (×3 ParameterStatus), K (BackendKeyData), Z (ReadyForQuery).
	for _, wantTag := range []byte{'R', 'S', 'S', 'S', 'K', 'Z'} {
		got, _ := readServerMsg(t, client)
		if got != wantTag {
			t.Errorf("expected tag %c, got %c", wantTag, got)
		}
	}

	result := <-done
	if result.err != nil {
		t.Fatalf("Handshake error: %v", result.err)
	}
	if result.u != "alice" {
		t.Errorf("username: got %q want %q", result.u, "alice")
	}
	if result.d != "mydb" {
		t.Errorf("database: got %q want %q", result.d, "mydb")
	}
}

// TestHandshakeSSL verifies that an SSL request is declined and the real startup succeeds.
func TestHandshakeSSL(t *testing.T) {
	pgConn, client := newPipe(t)

	done := make(chan error, 1)
	go func() {
		_, _, err := pgConn.Handshake()
		done <- err
	}()

	// Client goroutine: write SSL then startup, no reads needed from client side.
	// The 'N' byte and PG responses flow in the server→client direction and are read
	// by the test goroutine below.
	go func() {
		writeInt32(client, 8)
		writeInt32(client, 80877103) // SSL magic
		// After server reads SSL and sends 'N' (test goroutine reads it), server calls
		// Handshake again and reads this startup.
		writeStartup(client, "bob", "testdb")
	}()

	// Read the SSL decline 'N' (raw byte, not PG-framed).
	nBuf := make([]byte, 1)
	if _, err := io.ReadFull(client, nBuf); err != nil {
		t.Fatalf("read 'N': %v", err)
	}
	if nBuf[0] != 'N' {
		t.Fatalf("expected 'N' SSL decline, got %c", nBuf[0])
	}

	// Drain backend PG responses: R, S, S, S, K, Z.
	for range 6 {
		readServerMsg(t, client)
	}

	if err := <-done; err != nil {
		t.Fatalf("Handshake after SSL: %v", err)
	}
}

// TestSendRowDescription verifies the RowDescription message structure.
func TestSendRowDescription(t *testing.T) {
	pgConn, client := newPipe(t)

	done := make(chan error, 1)
	go func() {
		done <- pgConn.SendRowDescription([]string{"id", "name"})
	}()

	tag, body := readServerMsg(t, client)
	if err := <-done; err != nil {
		t.Fatalf("SendRowDescription: %v", err)
	}
	if tag != 'T' {
		t.Errorf("expected tag T, got %c", tag)
	}
	// Field count is the first int16.
	count := int16(binary.BigEndian.Uint16(body[:2]))
	if count != 2 {
		t.Errorf("field count: got %d want 2", count)
	}
}

// TestSendDataRow verifies the DataRow message structure.
func TestSendDataRow(t *testing.T) {
	pgConn, client := newPipe(t)

	done := make(chan error, 1)
	go func() {
		done <- pgConn.SendDataRow([]string{"42", "Alice"})
	}()

	tag, body := readServerMsg(t, client)
	if err := <-done; err != nil {
		t.Fatalf("SendDataRow: %v", err)
	}
	if tag != 'D' {
		t.Errorf("expected tag D, got %c", tag)
	}
	count := int16(binary.BigEndian.Uint16(body[:2]))
	if count != 2 {
		t.Errorf("col count: got %d want 2", count)
	}
}

// TestSendCommandComplete checks the CommandComplete message.
func TestSendCommandComplete(t *testing.T) {
	pgConn, client := newPipe(t)

	done := make(chan error, 1)
	go func() {
		done <- pgConn.SendCommandComplete("SELECT 3")
	}()

	tag, body := readServerMsg(t, client)
	if err := <-done; err != nil {
		t.Fatalf("SendCommandComplete: %v", err)
	}
	if tag != 'C' {
		t.Errorf("expected tag C, got %c", tag)
	}
	// Body is null-terminated string.
	if string(body[:len(body)-1]) != "SELECT 3" {
		t.Errorf("command tag: got %q want %q", body, "SELECT 3")
	}
}

// TestSendReadyForQuery checks the ReadyForQuery message.
func TestSendReadyForQuery(t *testing.T) {
	pgConn, client := newPipe(t)

	done := make(chan error, 1)
	go func() {
		done <- pgConn.SendReadyForQuery()
	}()

	tag, body := readServerMsg(t, client)
	if err := <-done; err != nil {
		t.Fatalf("SendReadyForQuery: %v", err)
	}
	if tag != 'Z' {
		t.Errorf("expected tag Z, got %c", tag)
	}
	if len(body) < 1 || body[0] != 'I' {
		t.Errorf("expected status 'I', got %v", body)
	}
}

// TestSendError checks the ErrorResponse message.
func TestSendError(t *testing.T) {
	pgConn, client := newPipe(t)

	done := make(chan error, 1)
	go func() {
		done <- pgConn.SendError("ERROR", "42P01", "relation does not exist")
	}()

	tag, _ := readServerMsg(t, client)
	if err := <-done; err != nil {
		t.Fatalf("SendError: %v", err)
	}
	if tag != 'E' {
		t.Errorf("expected tag E, got %c", tag)
	}
}

// TestReadMessage verifies that ReadMessage parses a frontend Query message.
func TestReadMessage(t *testing.T) {
	pgConn, client := newPipe(t)

	done := make(chan struct {
		tag byte
		pay []byte
		err error
	}, 1)
	go func() {
		tag, pay, err := pgConn.ReadMessage()
		done <- struct {
			tag byte
			pay []byte
			err error
		}{tag, pay, err}
	}()

	writeMsg(client, 'Q', append([]byte("SELECT 1"), 0))

	res := <-done
	if res.err != nil {
		t.Fatalf("ReadMessage: %v", res.err)
	}
	if res.tag != 'Q' {
		t.Errorf("tag: got %c want Q", res.tag)
	}
	sql := pgwire.QueryPayload(res.pay)
	if sql != "SELECT 1" {
		t.Errorf("sql: got %q want %q", sql, "SELECT 1")
	}
}

// TestQueryPayload verifies QueryPayload strips the null terminator.
func TestQueryPayload(t *testing.T) {
	cases := []struct {
		input []byte
		want  string
	}{
		{[]byte("SELECT 1\x00"), "SELECT 1"},
		{[]byte("SELECT 1"), "SELECT 1"},
		{[]byte("\x00"), ""},
	}
	for _, c := range cases {
		got := pgwire.QueryPayload(c.input)
		if got != c.want {
			t.Errorf("QueryPayload(%q) = %q, want %q", c.input, got, c.want)
		}
	}
}

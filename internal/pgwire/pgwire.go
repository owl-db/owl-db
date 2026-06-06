// Package pgwire implements the PostgreSQL v3 simple query protocol.
// Only the subset needed for basic psql / driver compatibility is supported.
package pgwire

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"net"
)

const (
	// Frontend message tags (after startup).
	msgQuery      = 'Q'
	msgTerminate  = 'X'
	msgPassword   = 'p'
	msgSync       = 'S'
	msgFlush      = 'H'

	// Backend message tags.
	msgAuthOK         = 'R'
	msgParameterStatus = 'S'
	msgBackendKeyData  = 'K'
	msgReadyForQuery   = 'Z'
	msgRowDescription  = 'T'
	msgDataRow         = 'D'
	msgCommandComplete = 'C'
	msgErrorResponse   = 'E'
	msgNoticeResponse  = 'N'
)

// Conn wraps a net.Conn with buffered reading/writing for the PG wire protocol.
type Conn struct {
	conn   net.Conn
	reader *bufio.Reader
	writer *bufio.Writer
}

// NewConn creates a new protocol connection wrapper.
func NewConn(c net.Conn) *Conn {
	return &Conn{
		conn:   c,
		reader: bufio.NewReader(c),
		writer: bufio.NewWriter(c),
	}
}

// Handshake reads the StartupMessage, then sends AuthOK + ParameterStatus
// messages + BackendKeyData + ReadyForQuery.
// Returns the username and database requested by the client.
func (c *Conn) Handshake() (username, database string, err error) {
	// Read the 4-byte length of the startup message.
	var length int32
	if err = binary.Read(c.reader, binary.BigEndian, &length); err != nil {
		return "", "", fmt.Errorf("pgwire: read startup length: %w", err)
	}
	if length < 8 {
		return "", "", fmt.Errorf("pgwire: startup message too short: %d", length)
	}

	payload := make([]byte, length-4)
	if _, err = io.ReadFull(c.reader, payload); err != nil {
		return "", "", fmt.Errorf("pgwire: read startup payload: %w", err)
	}

	protocol := int32(binary.BigEndian.Uint32(payload[:4]))

	// SSLRequest has protocol 80877103 — decline with 'N'.
	if protocol == 80877103 {
		if _, err = c.conn.Write([]byte{'N'}); err != nil {
			return "", "", fmt.Errorf("pgwire: decline SSL: %w", err)
		}
		// Re-read the actual startup message.
		return c.Handshake()
	}

	// Parse key=value\0 pairs.
	params := parseStartupParams(payload[4:])
	username = params["user"]
	database = params["database"]
	if database == "" {
		database = username
	}

	// Send AuthenticationOk (type=0).
	if err = c.sendAuthOK(); err != nil {
		return "", "", err
	}
	// Send a few ParameterStatus messages.
	for _, kv := range [][2]string{
		{"server_version", "15.0 (OwlDB)"},
		{"client_encoding", "UTF8"},
		{"DateStyle", "ISO, MDY"},
	} {
		if err = c.sendParameterStatus(kv[0], kv[1]); err != nil {
			return "", "", err
		}
	}
	// BackendKeyData (pid=0, secret=0).
	if err = c.sendBackendKeyData(); err != nil {
		return "", "", err
	}
	// ReadyForQuery.
	if err = c.SendReadyForQuery(); err != nil {
		return "", "", err
	}
	return username, database, nil
}

// ReadMessage reads one frontend message after the startup phase.
// Returns (tag byte, payload, error).
func (c *Conn) ReadMessage() (byte, []byte, error) {
	tag, err := c.reader.ReadByte()
	if err != nil {
		return 0, nil, err
	}
	var length int32
	if err = binary.Read(c.reader, binary.BigEndian, &length); err != nil {
		return 0, nil, err
	}
	if length < 4 {
		return 0, nil, fmt.Errorf("pgwire: message length %d too short", length)
	}
	payload := make([]byte, length-4)
	if len(payload) > 0 {
		if _, err = io.ReadFull(c.reader, payload); err != nil {
			return 0, nil, err
		}
	}
	return tag, payload, nil
}

// SendRowDescription sends a RowDescription message for the given column names.
func (c *Conn) SendRowDescription(cols []string) error {
	body := make([]byte, 0, 64)
	body = appendInt16(body, int16(len(cols)))
	for _, col := range cols {
		body = append(body, []byte(col)...)
		body = append(body, 0) // null terminator
		body = appendInt32(body, 0)  // table OID
		body = appendInt16(body, 0)  // column attr number
		body = appendInt32(body, 25) // type OID 25 = TEXT
		body = appendInt16(body, -1) // type size
		body = appendInt32(body, -1) // type modifier
		body = appendInt16(body, 0)  // format (text)
	}
	return c.sendMsg(msgRowDescription, body)
}

// SendDataRow sends a DataRow message for one result row.
func (c *Conn) SendDataRow(vals []string) error {
	body := make([]byte, 0, 64)
	body = appendInt16(body, int16(len(vals)))
	for _, v := range vals {
		if v == "" {
			body = appendInt32(body, -1) // NULL
		} else {
			body = appendInt32(body, int32(len(v)))
			body = append(body, []byte(v)...)
		}
	}
	return c.sendMsg(msgDataRow, body)
}

// SendCommandComplete sends a CommandComplete message with the given tag.
func (c *Conn) SendCommandComplete(tag string) error {
	body := append([]byte(tag), 0)
	return c.sendMsg(msgCommandComplete, body)
}

// SendReadyForQuery sends a ReadyForQuery message with status 'I' (idle).
func (c *Conn) SendReadyForQuery() error {
	return c.sendMsg(msgReadyForQuery, []byte{'I'})
}

// SendError sends an ErrorResponse message.
func (c *Conn) SendError(severity, code, message string) error {
	body := []byte{}
	body = append(body, 'S')
	body = append(body, []byte(severity)...)
	body = append(body, 0)
	body = append(body, 'C')
	body = append(body, []byte(code)...)
	body = append(body, 0)
	body = append(body, 'M')
	body = append(body, []byte(message)...)
	body = append(body, 0)
	body = append(body, 0) // terminator
	return c.sendMsg(msgErrorResponse, body)
}

// ---- internal helpers ----

func (c *Conn) sendMsg(tag byte, body []byte) error {
	buf := make([]byte, 1+4+len(body))
	buf[0] = tag
	binary.BigEndian.PutUint32(buf[1:], uint32(4+len(body)))
	copy(buf[5:], body)
	_, err := c.writer.Write(buf)
	if err != nil {
		return err
	}
	return c.writer.Flush()
}

func (c *Conn) sendAuthOK() error {
	body := make([]byte, 4)
	binary.BigEndian.PutUint32(body, 0) // auth type 0 = OK
	return c.sendMsg(msgAuthOK, body)
}

func (c *Conn) sendParameterStatus(name, value string) error {
	body := append([]byte(name), 0)
	body = append(body, []byte(value)...)
	body = append(body, 0)
	return c.sendMsg(msgParameterStatus, body)
}

func (c *Conn) sendBackendKeyData() error {
	body := make([]byte, 8) // pid=0, secret=0
	return c.sendMsg(msgBackendKeyData, body)
}

func appendInt16(b []byte, v int16) []byte {
	return append(b, byte(v>>8), byte(v))
}

func appendInt32(b []byte, v int32) []byte {
	return append(b, byte(v>>24), byte(v>>16), byte(v>>8), byte(v))
}

func parseStartupParams(data []byte) map[string]string {
	params := make(map[string]string)
	for len(data) > 1 {
		end := 0
		for end < len(data) && data[end] != 0 {
			end++
		}
		if end == 0 {
			break
		}
		key := string(data[:end])
		data = data[end+1:]
		end = 0
		for end < len(data) && data[end] != 0 {
			end++
		}
		val := string(data[:end])
		data = data[end+1:]
		params[key] = val
	}
	return params
}

// QueryPayload extracts the SQL string from a Query message payload.
// The payload is a null-terminated UTF-8 string.
func QueryPayload(payload []byte) string {
	for i, b := range payload {
		if b == 0 {
			return string(payload[:i])
		}
	}
	return string(payload)
}

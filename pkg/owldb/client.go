// Package owldb provides a Go client library for connecting to an OwlDB TCP server.
package owldb

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
)

// Wire protocol message types.
const (
	msgQuery  uint16 = 0x0001
	msgAuth   uint16 = 0x0002
	msgPing   uint16 = 0x0003
	msgResult uint16 = 0x0010
	msgError  uint16 = 0x0011
	msgAuthOK uint16 = 0x0012
	msgPong   uint16 = 0x0013
)

// ResultSet contains the results of a query.
type ResultSet struct {
	Columns      []string   `json:"columns"`
	Rows         [][]string `json:"rows"`
	RowsAffected int64      `json:"rows_affected"`
}

// Client is a connection to an OwlDB TCP server.
type Client struct {
	conn net.Conn
}

// Connect opens a TCP connection to an OwlDB server, authenticates, and returns a Client.
func Connect(addr, user, password string) (*Client, error) {
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("connect to %s: %w", addr, err)
	}
	c := &Client{conn: conn}

	// AUTH message: [uint8 ulen][username][uint8 plen][password]
	uBytes := []byte(user)
	pBytes := []byte(password)
	payload := make([]byte, 1+len(uBytes)+1+len(pBytes))
	payload[0] = uint8(len(uBytes))
	copy(payload[1:], uBytes)
	payload[1+len(uBytes)] = uint8(len(pBytes))
	copy(payload[2+len(uBytes):], pBytes)

	if err := c.send(msgAuth, payload); err != nil {
		conn.Close()
		return nil, fmt.Errorf("send auth: %w", err)
	}

	msgType, _, err := c.recv()
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("recv auth response: %w", err)
	}
	if msgType != msgAuthOK {
		conn.Close()
		return nil, fmt.Errorf("authentication failed")
	}
	return c, nil
}

// Query sends an OQL query and returns the result set.
func (c *Client) Query(oql string) (*ResultSet, error) {
	if err := c.send(msgQuery, []byte(oql)); err != nil {
		return nil, fmt.Errorf("send query: %w", err)
	}
	msgType, payload, err := c.recv()
	if err != nil {
		return nil, fmt.Errorf("recv result: %w", err)
	}
	if msgType == msgError {
		return nil, fmt.Errorf("server error: %s", string(payload))
	}
	if msgType != msgResult {
		return nil, fmt.Errorf("unexpected message type 0x%04x", msgType)
	}
	var rs ResultSet
	if err := json.Unmarshal(payload, &rs); err != nil {
		return nil, fmt.Errorf("unmarshal result: %w", err)
	}
	return &rs, nil
}

// Exec sends an OQL statement and returns the number of rows affected.
func (c *Client) Exec(oql string) (int64, error) {
	rs, err := c.Query(oql)
	if err != nil {
		return 0, err
	}
	return rs.RowsAffected, nil
}

// Ping sends a ping and waits for a pong.
func (c *Client) Ping() error {
	if err := c.send(msgPing, nil); err != nil {
		return err
	}
	msgType, _, err := c.recv()
	if err != nil {
		return err
	}
	if msgType != msgPong {
		return fmt.Errorf("expected pong, got 0x%04x", msgType)
	}
	return nil
}

// Close closes the connection.
func (c *Client) Close() error {
	return c.conn.Close()
}

// send writes a framed message to the server.
func (c *Client) send(msgType uint16, payload []byte) error {
	hdr := make([]byte, 6)
	binary.BigEndian.PutUint16(hdr[0:2], msgType)
	binary.BigEndian.PutUint32(hdr[2:6], uint32(len(payload)))
	if _, err := c.conn.Write(hdr); err != nil {
		return err
	}
	if len(payload) > 0 {
		_, err := c.conn.Write(payload)
		return err
	}
	return nil
}

// recv reads one framed message from the server.
func (c *Client) recv() (uint16, []byte, error) {
	hdr := make([]byte, 6)
	if _, err := readFull(c.conn, hdr); err != nil {
		return 0, nil, err
	}
	msgType := binary.BigEndian.Uint16(hdr[0:2])
	length := binary.BigEndian.Uint32(hdr[2:6])
	payload := make([]byte, length)
	if length > 0 {
		if _, err := readFull(c.conn, payload); err != nil {
			return 0, nil, err
		}
	}
	return msgType, payload, nil
}

func readFull(r net.Conn, buf []byte) (int, error) {
	total := 0
	for total < len(buf) {
		n, err := r.Read(buf[total:])
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

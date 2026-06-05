package storage

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"sync"

	oerr "github.com/hemish/owldb/internal/errors"
)

// WAL record type constants.
const (
	WALBegin      = uint8(0x01)
	WALCommit     = uint8(0x02)
	WALRollback   = uint8(0x03)
	WALPageWrite  = uint8(0x04)
	WALCheckpoint = uint8(0x05)
)

// WALRecord is a single entry in the write-ahead log.
// Layout: [LSN:8][TxnID:8][Type:1][PageID:4][DataLen:4][Data:n][CRC32:4]
type WALRecord struct {
	LSN      uint64
	TxnID    uint64
	Type     uint8
	PageID   uint32
	Data     []byte
	Checksum uint32
}

// WAL manages an append-only write-ahead log file.
type WAL struct {
	mu      sync.Mutex
	f       *os.File
	nextLSN uint64
}

// OpenWAL opens or creates the WAL file at path.
func OpenWAL(path string) (*WAL, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0600)
	if err != nil {
		return nil, oerr.Wrap(err, fmt.Sprintf("open wal %q", path))
	}
	w := &WAL{f: f}
	// Determine next LSN by scanning existing records.
	_ = w.scanLSNs()
	return w, nil
}

func (w *WAL) scanLSNs() error {
	w.f.Seek(0, io.SeekStart)
	for {
		rec, err := w.readRecord()
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			break
		}
		if err != nil {
			break
		}
		if rec.LSN >= w.nextLSN {
			w.nextLSN = rec.LSN + 1
		}
	}
	return nil
}

// Write appends a WAL record and syncs.
func (w *WAL) Write(rec WALRecord) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	rec.LSN = w.nextLSN
	w.nextLSN++
	buf := encodeWALRecord(rec)
	if _, err := w.f.Write(buf); err != nil {
		return oerr.Wrap(err, "write wal record")
	}
	return w.f.Sync()
}

// Checkpoint calls flushFn to flush dirty pages, then writes a CHECKPOINT record and truncates.
func (w *WAL) Checkpoint(flushFn func() error) error {
	if err := flushFn(); err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	rec := WALRecord{
		LSN:  w.nextLSN,
		Type: WALCheckpoint,
	}
	w.nextLSN++
	buf := encodeWALRecord(rec)
	if _, err := w.f.Write(buf); err != nil {
		return oerr.Wrap(err, "write checkpoint record")
	}
	if err := w.f.Sync(); err != nil {
		return oerr.Wrap(err, "sync wal")
	}
	// Truncate — seek to start and truncate.
	if _, err := w.f.Seek(0, io.SeekStart); err != nil {
		return oerr.Wrap(err, "seek wal")
	}
	return w.f.Truncate(0)
}

// Replay reads all records and calls applyFn for each.
func (w *WAL) Replay(applyFn func(WALRecord) error) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, err := w.f.Seek(0, io.SeekStart); err != nil {
		return oerr.Wrap(err, "seek wal for replay")
	}
	for {
		rec, err := w.readRecord()
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			break
		}
		if err != nil {
			return oerr.Wrap(err, "replay wal")
		}
		if err := applyFn(rec); err != nil {
			return err
		}
	}
	return nil
}

// Close releases the file handle.
func (w *WAL) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.f.Close()
}

func encodeWALRecord(rec WALRecord) []byte {
	dataLen := len(rec.Data)
	// Header: LSN(8) + TxnID(8) + Type(1) + PageID(4) + DataLen(4) = 25 bytes
	// Trailer: CRC32(4) = 4 bytes
	buf := make([]byte, 25+dataLen+4)
	binary.LittleEndian.PutUint64(buf[0:], rec.LSN)
	binary.LittleEndian.PutUint64(buf[8:], rec.TxnID)
	buf[16] = rec.Type
	binary.LittleEndian.PutUint32(buf[17:], rec.PageID)
	binary.LittleEndian.PutUint32(buf[21:], uint32(dataLen))
	copy(buf[25:], rec.Data)
	crc := crc32.ChecksumIEEE(buf[:25+dataLen])
	binary.LittleEndian.PutUint32(buf[25+dataLen:], crc)
	return buf
}

func (w *WAL) readRecord() (WALRecord, error) {
	header := make([]byte, 25)
	if _, err := io.ReadFull(w.f, header); err != nil {
		return WALRecord{}, err
	}
	rec := WALRecord{}
	rec.LSN = binary.LittleEndian.Uint64(header[0:])
	rec.TxnID = binary.LittleEndian.Uint64(header[8:])
	rec.Type = header[16]
	rec.PageID = binary.LittleEndian.Uint32(header[17:])
	dataLen := int(binary.LittleEndian.Uint32(header[21:]))

	data := make([]byte, dataLen)
	if _, err := io.ReadFull(w.f, data); err != nil {
		return WALRecord{}, err
	}
	rec.Data = data

	crcBuf := make([]byte, 4)
	if _, err := io.ReadFull(w.f, crcBuf); err != nil {
		return WALRecord{}, err
	}
	storedCRC := binary.LittleEndian.Uint32(crcBuf)

	computed := crc32.ChecksumIEEE(header)
	computed = crc32.Update(computed, crc32.IEEETable, data)
	if computed != storedCRC {
		return WALRecord{}, oerr.New(oerr.ErrWALReplay, 0, 0,
			fmt.Sprintf("wal record CRC mismatch at LSN %d", rec.LSN), "")
	}
	rec.Checksum = storedCRC
	return rec, nil
}

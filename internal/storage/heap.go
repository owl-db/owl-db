package storage

import (
	"encoding/binary"
	"fmt"
	"os"
	"sync"

	oerr "github.com/hemish/owldb/internal/errors"
)

// RowPointer identifies a row by its page and slot.
type RowPointer struct {
	PageID uint32
	SlotID uint16
}

// HeapFile stores table rows as a sequence of fixed-size pages.
type HeapFile struct {
	path string
	mu   sync.RWMutex
	f    *os.File
}

// OpenHeapFile opens or creates the heap file at path.
func OpenHeapFile(path string) (*HeapFile, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, oerr.Wrap(err, fmt.Sprintf("open heap file %q", path))
	}
	return &HeapFile{path: path, f: f}, nil
}

// Close releases the file handle.
func (h *HeapFile) Close() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.f.Close()
}

// pageCount returns the number of pages in the file.
func (h *HeapFile) pageCount() (uint32, error) {
	info, err := h.f.Stat()
	if err != nil {
		return 0, oerr.Wrap(err, "stat heap file")
	}
	return uint32(info.Size() / PageSize), nil
}

// ReadPage reads page pageID from disk.
func (h *HeapFile) ReadPage(pageID uint32) (*Page, error) {
	buf := make([]byte, PageSize)
	offset := int64(pageID) * PageSize
	_, err := h.f.ReadAt(buf, offset)
	if err != nil {
		return nil, oerr.Wrap(err, fmt.Sprintf("read page %d", pageID))
	}
	return DecodePage(buf)
}

// WritePage serialises and writes a page to disk.
func (h *HeapFile) WritePage(p *Page) error {
	buf := p.Encode()
	offset := int64(p.PageID) * PageSize
	_, err := h.f.WriteAt(buf, offset)
	if err != nil {
		return oerr.Wrap(err, fmt.Sprintf("write page %d", p.PageID))
	}
	return nil
}

// appendPage writes a new page at the end of the file and returns it.
func (h *HeapFile) appendPage() (*Page, error) {
	count, err := h.pageCount()
	if err != nil {
		return nil, err
	}
	p := NewPage(count, PageTypeHeap)
	if err := h.WritePage(p); err != nil {
		return nil, err
	}
	return p, nil
}

// InsertRow finds a page with enough free space and inserts the row, returning its pointer.
func (h *HeapFile) InsertRow(data []byte) (RowPointer, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	count, err := h.pageCount()
	if err != nil {
		return RowPointer{}, err
	}

	// Try to find a page with space.
	for i := uint32(0); i < count; i++ {
		p, err := h.ReadPage(i)
		if err != nil {
			return RowPointer{}, err
		}
		if p.FreeSpace() >= len(data) {
			slotID, err := p.AllocSlot(data)
			if err != nil {
				continue
			}
			if err := h.WritePage(p); err != nil {
				return RowPointer{}, err
			}
			return RowPointer{PageID: i, SlotID: slotID}, nil
		}
	}

	// All pages full — append a new page.
	p, err := h.appendPage()
	if err != nil {
		return RowPointer{}, err
	}
	slotID, err := p.AllocSlot(data)
	if err != nil {
		return RowPointer{}, err
	}
	if err := h.WritePage(p); err != nil {
		return RowPointer{}, err
	}
	return RowPointer{PageID: p.PageID, SlotID: slotID}, nil
}

// ReadRow returns the raw data bytes for the given row pointer.
func (h *HeapFile) ReadRow(ptr RowPointer) ([]byte, error) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	p, err := h.ReadPage(ptr.PageID)
	if err != nil {
		return nil, err
	}
	return p.ReadSlot(ptr.SlotID)
}

// DeleteRow marks the row as a tombstone.
func (h *HeapFile) DeleteRow(ptr RowPointer) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	p, err := h.ReadPage(ptr.PageID)
	if err != nil {
		return err
	}
	if err := p.DeleteSlot(ptr.SlotID); err != nil {
		return err
	}
	return h.WritePage(p)
}

// UpdateRow overwrites an existing row. The new data must be the same length as the old.
func (h *HeapFile) UpdateRow(ptr RowPointer, data []byte) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	p, err := h.ReadPage(ptr.PageID)
	if err != nil {
		return err
	}
	if err := p.UpdateSlot(ptr.SlotID, data); err != nil {
		return err
	}
	return h.WritePage(p)
}

// Scan calls fn for every live row in the heap file. If fn returns an error, scanning stops.
func (h *HeapFile) Scan(fn func(ptr RowPointer, data []byte) error) error {
	h.mu.RLock()
	defer h.mu.RUnlock()

	count, err := h.pageCount()
	if err != nil {
		return err
	}
	for i := uint32(0); i < count; i++ {
		p, err := h.ReadPage(i)
		if err != nil {
			return err
		}
		for s := uint16(0); s < p.NumSlots; s++ {
			if !p.IsLive(s) {
				continue
			}
			data, err := p.ReadSlot(s)
			if err != nil {
				continue
			}
			ptr := RowPointer{PageID: i, SlotID: s}
			if err := fn(ptr, data); err != nil {
				return err
			}
		}
	}
	return nil
}

// Truncate removes all data from the heap file (truncates to zero bytes).
func (h *HeapFile) Truncate() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.f.Truncate(0)
}

// RowPointerBytes serialises a RowPointer to 6 bytes (little-endian).
func RowPointerBytes(ptr RowPointer) []byte {
	b := make([]byte, 6)
	binary.LittleEndian.PutUint32(b[0:4], ptr.PageID)
	binary.LittleEndian.PutUint16(b[4:6], ptr.SlotID)
	return b
}

// RowPointerFromBytes deserialises a RowPointer from 6 bytes.
func RowPointerFromBytes(b []byte) RowPointer {
	return RowPointer{
		PageID: binary.LittleEndian.Uint32(b[0:4]),
		SlotID: binary.LittleEndian.Uint16(b[4:6]),
	}
}

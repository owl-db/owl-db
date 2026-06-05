// Package storage implements the OwlDB storage engine: pages, heap files, catalog, B-Tree, WAL, and buffer pool.
package storage

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"

	oerr "github.com/hemish/owldb/internal/errors"
)

// Storage constants.
const (
	PageSize       = 4096
	PageHeaderSize = 32
	PageBodySize   = PageSize - PageHeaderSize
	MagicNumber    = uint32(0x4F574C44) // "OWLD"

	// Slot directory entry: 2-byte offset + 2-byte length + 1-byte flags = 5 bytes.
	SlotEntrySize = 5

	// Tombstone flag for deleted slots.
	FlagTombstone = byte(0x01)
	FlagLive      = byte(0x00)
)

// PageType identifies the kind of page.
type PageType uint8

// Page type constants.
const (
	PageTypeHeap     PageType = 0
	PageTypeIndex    PageType = 1
	PageTypeOverflow PageType = 2
	PageTypeMeta     PageType = 3
)

// Page is a fixed-size storage unit.
type Page struct {
	// Header fields (serialised into the first PageHeaderSize bytes)
	Magic      uint32
	PageID     uint32
	Type       PageType
	NumSlots   uint16
	FreeOffset uint16 // offset from start of body where next row data goes (grows backward)
	LSN        uint64
	Checksum   uint32

	// Body: slot directory at the start, row data packed from the end.
	Body [PageBodySize]byte
}

// NewPage allocates a fresh page with the given ID and type.
func NewPage(id uint32, pt PageType) *Page {
	p := &Page{
		Magic:      MagicNumber,
		PageID:     id,
		Type:       pt,
		FreeOffset: PageBodySize,
	}
	return p
}

// Encode serialises the page to a PageSize byte slice, computing the checksum.
func (p *Page) Encode() []byte {
	buf := make([]byte, PageSize)
	binary.LittleEndian.PutUint32(buf[0:4], p.Magic)
	binary.LittleEndian.PutUint32(buf[4:8], p.PageID)
	buf[8] = byte(p.Type)
	// pad bytes 9-11
	binary.LittleEndian.PutUint16(buf[12:14], p.NumSlots)
	binary.LittleEndian.PutUint16(buf[14:16], p.FreeOffset)
	binary.LittleEndian.PutUint64(buf[16:24], p.LSN)
	// checksum at [24:28] — compute over everything except the checksum field itself
	copy(buf[28:PageHeaderSize], make([]byte, 4)) // zero the checksum field
	copy(buf[PageHeaderSize:], p.Body[:])
	crc := crc32.ChecksumIEEE(buf[:PageHeaderSize-4])
	crc ^= crc32.ChecksumIEEE(buf[PageHeaderSize:])
	binary.LittleEndian.PutUint32(buf[24:28], crc)
	p.Checksum = crc
	// write checksum into buf
	binary.LittleEndian.PutUint32(buf[24:28], crc)
	return buf
}

// DecodePage deserialises a PageSize byte slice into a Page, verifying the checksum.
func DecodePage(b []byte) (*Page, error) {
	if len(b) < PageSize {
		return nil, oerr.New(oerr.ErrCorruptPage, 0, 0, "page too short", "")
	}
	p := &Page{}
	p.Magic = binary.LittleEndian.Uint32(b[0:4])
	if p.Magic != MagicNumber {
		return nil, oerr.New(oerr.ErrCorruptPage, 0, 0,
			fmt.Sprintf("invalid page magic: 0x%08X", p.Magic), "")
	}
	p.PageID = binary.LittleEndian.Uint32(b[4:8])
	p.Type = PageType(b[8])
	p.NumSlots = binary.LittleEndian.Uint16(b[12:14])
	p.FreeOffset = binary.LittleEndian.Uint16(b[14:16])
	p.LSN = binary.LittleEndian.Uint64(b[16:24])
	p.Checksum = binary.LittleEndian.Uint32(b[24:28])

	// Verify checksum: compute over all bytes except the stored checksum.
	tmp := make([]byte, PageSize)
	copy(tmp, b)
	binary.LittleEndian.PutUint32(tmp[24:28], 0)
	crc := crc32.ChecksumIEEE(tmp[:PageHeaderSize-4])
	crc ^= crc32.ChecksumIEEE(tmp[PageHeaderSize:])
	if crc != p.Checksum {
		return nil, oerr.New(oerr.ErrCorruptPage, 0, 0,
			fmt.Sprintf("checksum mismatch on page %d: got 0x%08X, want 0x%08X", p.PageID, crc, p.Checksum), "")
	}

	copy(p.Body[:], b[PageHeaderSize:])
	return p, nil
}

// FreeSpace returns the number of bytes available for new slot entries + row data.
func (p *Page) FreeSpace() int {
	// Used by slot directory from the front: NumSlots * SlotEntrySize bytes.
	// Used by row data from the back: (PageBodySize - FreeOffset) bytes.
	slotArea := int(p.NumSlots) * SlotEntrySize
	dataArea := PageBodySize - int(p.FreeOffset)
	used := slotArea + dataArea
	free := PageBodySize - used - SlotEntrySize // reserve space for one more slot entry
	if free < 0 {
		return 0
	}
	return free
}

// AllocSlot appends a row data blob to the page and creates a slot directory entry.
// Returns the slot ID (0-indexed).
func (p *Page) AllocSlot(data []byte) (uint16, error) {
	needed := len(data) + SlotEntrySize
	if p.FreeSpace() < len(data) {
		return 0, oerr.New(oerr.ErrInternal, 0, 0,
			fmt.Sprintf("page %d: not enough space (%d bytes needed, %d free)", p.PageID, needed, p.FreeSpace()), "")
	}
	// Write data at FreeOffset - len(data)
	newOffset := int(p.FreeOffset) - len(data)
	copy(p.Body[newOffset:], data)
	p.FreeOffset = uint16(newOffset)

	// Write slot entry at NumSlots * SlotEntrySize
	slotID := p.NumSlots
	slotPos := int(slotID) * SlotEntrySize
	binary.LittleEndian.PutUint16(p.Body[slotPos:], uint16(newOffset))
	binary.LittleEndian.PutUint16(p.Body[slotPos+2:], uint16(len(data)))
	p.Body[slotPos+4] = FlagLive
	p.NumSlots++
	return slotID, nil
}

// ReadSlot returns the raw data for the given slot. Returns an error if the slot is a tombstone.
func (p *Page) ReadSlot(slotID uint16) ([]byte, error) {
	if slotID >= p.NumSlots {
		return nil, oerr.New(oerr.ErrInternal, 0, 0,
			fmt.Sprintf("slot %d out of range (page has %d slots)", slotID, p.NumSlots), "")
	}
	slotPos := int(slotID) * SlotEntrySize
	flag := p.Body[slotPos+4]
	if flag == FlagTombstone {
		return nil, oerr.New(oerr.ErrInternal, 0, 0,
			fmt.Sprintf("slot %d is a tombstone", slotID), "")
	}
	offset := binary.LittleEndian.Uint16(p.Body[slotPos:])
	length := binary.LittleEndian.Uint16(p.Body[slotPos+2:])
	result := make([]byte, length)
	copy(result, p.Body[offset:int(offset)+int(length)])
	return result, nil
}

// IsLive reports whether a slot is live (not a tombstone).
func (p *Page) IsLive(slotID uint16) bool {
	if slotID >= p.NumSlots {
		return false
	}
	slotPos := int(slotID) * SlotEntrySize
	return p.Body[slotPos+4] == FlagLive
}

// DeleteSlot marks the slot as a tombstone.
func (p *Page) DeleteSlot(slotID uint16) error {
	if slotID >= p.NumSlots {
		return oerr.New(oerr.ErrInternal, 0, 0,
			fmt.Sprintf("slot %d out of range", slotID), "")
	}
	slotPos := int(slotID) * SlotEntrySize
	p.Body[slotPos+4] = FlagTombstone
	return nil
}

// UpdateSlot overwrites the data of an existing live slot. The new data must be the same length.
func (p *Page) UpdateSlot(slotID uint16, data []byte) error {
	if slotID >= p.NumSlots {
		return oerr.New(oerr.ErrInternal, 0, 0,
			fmt.Sprintf("slot %d out of range", slotID), "")
	}
	slotPos := int(slotID) * SlotEntrySize
	offset := binary.LittleEndian.Uint16(p.Body[slotPos:])
	length := binary.LittleEndian.Uint16(p.Body[slotPos+2:])
	if len(data) != int(length) {
		return oerr.New(oerr.ErrInternal, 0, 0,
			fmt.Sprintf("UpdateSlot: size mismatch: existing %d, new %d", length, len(data)), "")
	}
	copy(p.Body[offset:], data)
	return nil
}

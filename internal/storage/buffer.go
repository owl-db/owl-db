package storage

import (
	"container/list"
	"sync"

	oerr "github.com/hemish/owldb/internal/errors"
)

// bufferEntry is a cached page in the buffer pool.
type bufferEntry struct {
	page    *Page
	dirty   bool
	pinned  int // reference count
	element *list.Element
}

// BufferPool manages a fixed-size LRU cache of pages.
type BufferPool struct {
	mu        sync.Mutex
	capacity  int
	frames    map[uint32]*bufferEntry
	lru       *list.List // front = MRU, back = LRU
	readPage  func(uint32) (*Page, error)
	writePage func(*Page) error
}

// NewBufferPool creates a buffer pool of the given capacity.
// readPage and writePage are callbacks to the underlying storage.
func NewBufferPool(capacity int, readPage func(uint32) (*Page, error), writePage func(*Page) error) *BufferPool {
	return &BufferPool{
		capacity:  capacity,
		frames:    make(map[uint32]*bufferEntry),
		lru:       list.New(),
		readPage:  readPage,
		writePage: writePage,
	}
}

// FetchPage returns the page with the given ID, loading from disk if necessary.
func (bp *BufferPool) FetchPage(pageID uint32) (*Page, error) {
	bp.mu.Lock()
	defer bp.mu.Unlock()

	if entry, ok := bp.frames[pageID]; ok {
		bp.lru.MoveToFront(entry.element)
		return entry.page, nil
	}

	// Evict if at capacity.
	if len(bp.frames) >= bp.capacity {
		if err := bp.evictLocked(); err != nil {
			return nil, err
		}
	}

	page, err := bp.readPage(pageID)
	if err != nil {
		return nil, err
	}
	entry := &bufferEntry{page: page}
	entry.element = bp.lru.PushFront(pageID)
	bp.frames[pageID] = entry
	return page, nil
}

// PinPage increments the pin count, preventing eviction.
func (bp *BufferPool) PinPage(pageID uint32) {
	bp.mu.Lock()
	defer bp.mu.Unlock()
	if entry, ok := bp.frames[pageID]; ok {
		entry.pinned++
	}
}

// UnpinPage decrements the pin count.
func (bp *BufferPool) UnpinPage(pageID uint32) {
	bp.mu.Lock()
	defer bp.mu.Unlock()
	if entry, ok := bp.frames[pageID]; ok && entry.pinned > 0 {
		entry.pinned--
	}
}

// MarkDirty marks a cached page as needing to be written back.
func (bp *BufferPool) MarkDirty(pageID uint32) {
	bp.mu.Lock()
	defer bp.mu.Unlock()
	if entry, ok := bp.frames[pageID]; ok {
		entry.dirty = true
	}
}

// FlushAll writes all dirty pages to disk.
func (bp *BufferPool) FlushAll() error {
	bp.mu.Lock()
	defer bp.mu.Unlock()
	for _, entry := range bp.frames {
		if entry.dirty {
			if err := bp.writePage(entry.page); err != nil {
				return err
			}
			entry.dirty = false
		}
	}
	return nil
}

// evictLocked evicts the LRU unpinned page, flushing it first if dirty.
// Caller must hold bp.mu.
func (bp *BufferPool) evictLocked() error {
	for elem := bp.lru.Back(); elem != nil; elem = elem.Prev() {
		pageID := elem.Value.(uint32)
		entry := bp.frames[pageID]
		if entry.pinned > 0 {
			continue
		}
		if entry.dirty {
			if err := bp.writePage(entry.page); err != nil {
				return err
			}
		}
		bp.lru.Remove(elem)
		delete(bp.frames, pageID)
		return nil
	}
	return oerr.New(oerr.ErrInternal, 0, 0, "buffer pool: all pages pinned, cannot evict", "")
}

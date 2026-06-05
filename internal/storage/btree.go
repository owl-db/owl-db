package storage

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"sync"

	oerr "github.com/hemish/owldb/internal/errors"
)

// B-Tree constants.
const (
	BTreeOrder    = 4          // max keys per node = 2*BTreeOrder - 1
	BTreePageSize = 4096
	btreeNoNext   = ^uint32(0) // sentinel: no next leaf page
)

// btreeNodeType differentiates leaf and internal nodes.
const (
	btreeNodeLeaf     = byte(1)
	btreeNodeInternal = byte(0)
)

// BTree is an on-disk order-4 B-Tree storing (key → RowPointer) pairs.
// Keys are arbitrary byte slices; comparison is lexicographic.
type BTree struct {
	path       string
	mu         sync.RWMutex
	f          *os.File
	rootPageID uint32
	pageCount  uint32
}

// btNode is an in-memory representation of a B-Tree node.
type btNode struct {
	pageID   uint32
	isLeaf   bool
	keys     [][]byte
	vals     []RowPointer // only in leaf nodes
	children []uint32    // only in internal nodes
	next     uint32      // next leaf page (btreeNoNext = none)
}

// OpenBTree opens or creates a B-Tree file at path.
func OpenBTree(path string) (*BTree, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, oerr.Wrap(err, fmt.Sprintf("open btree %q", path))
	}
	bt := &BTree{path: path, f: f}
	info, err := f.Stat()
	if err != nil {
		return nil, oerr.Wrap(err, "stat btree")
	}
	if info.Size() == 0 {
		// Create root leaf node.
		root := &btNode{pageID: 0, isLeaf: true, next: btreeNoNext}
		if err := bt.writeNode(root); err != nil {
			return nil, err
		}
		bt.rootPageID = 0
		bt.pageCount = 1
	} else {
		bt.pageCount = uint32(info.Size() / BTreePageSize)
		bt.rootPageID = 0
	}
	return bt, nil
}

// Close releases the file handle.
func (bt *BTree) Close() {
	bt.mu.Lock()
	defer bt.mu.Unlock()
	_ = bt.f.Close()
}

// Insert inserts or replaces key → ptr in the tree.
func (bt *BTree) Insert(key []byte, ptr RowPointer) error {
	bt.mu.Lock()
	defer bt.mu.Unlock()

	root, err := bt.readNode(bt.rootPageID)
	if err != nil {
		return err
	}

	if bt.nodeIsFull(root) {
		// Split root: create new root.
		newRoot := &btNode{pageID: bt.pageCount, isLeaf: false}
		bt.pageCount++
		newRoot.children = []uint32{root.pageID}
		if err := bt.writeNode(newRoot); err != nil {
			return err
		}
		if err := bt.splitChild(newRoot, 0, root); err != nil {
			return err
		}
		bt.rootPageID = newRoot.pageID
		root = newRoot
	}

	return bt.insertNonFull(root, key, ptr)
}

// Lookup finds the RowPointer for key. Returns (ptr, true, nil) on success, (_, false, nil) if not found.
func (bt *BTree) Lookup(key []byte) (RowPointer, bool, error) {
	bt.mu.RLock()
	defer bt.mu.RUnlock()
	return bt.lookup(bt.rootPageID, key)
}

func (bt *BTree) lookup(pageID uint32, key []byte) (RowPointer, bool, error) {
	node, err := bt.readNode(pageID)
	if err != nil {
		return RowPointer{}, false, err
	}
	i := bt.findKey(node.keys, key)
	if node.isLeaf {
		if i < len(node.keys) && bytes.Equal(node.keys[i], key) {
			return node.vals[i], true, nil
		}
		return RowPointer{}, false, nil
	}
	// Internal node: recurse into correct child.
	if i < len(node.keys) && bytes.Equal(node.keys[i], key) {
		i++ // go right of equal key
	}
	if i >= len(node.children) {
		return RowPointer{}, false, nil
	}
	return bt.lookup(node.children[i], key)
}

// Delete removes key from the tree. Does nothing if key is not present.
func (bt *BTree) Delete(key []byte) error {
	bt.mu.Lock()
	defer bt.mu.Unlock()
	root, err := bt.readNode(bt.rootPageID)
	if err != nil {
		return err
	}
	return bt.delete(root, key)
}

// RangeScan iterates over all keys in [low, high] (inclusive when inclusive=true).
// Calls fn for each matching key/pointer pair. Stops if fn returns an error.
func (bt *BTree) RangeScan(low, high []byte, fn func(key []byte, ptr RowPointer) error) error {
	bt.mu.RLock()
	defer bt.mu.RUnlock()
	return bt.rangeScan(bt.rootPageID, low, high, fn)
}

func (bt *BTree) rangeScan(pageID uint32, low, high []byte, fn func(key []byte, ptr RowPointer) error) error {
	node, err := bt.readNode(pageID)
	if err != nil {
		return err
	}
	if node.isLeaf {
		for i, k := range node.keys {
			if low != nil && bytes.Compare(k, low) < 0 {
				continue
			}
			if high != nil && bytes.Compare(k, high) > 0 {
				break
			}
			if err := fn(k, node.vals[i]); err != nil {
				return err
			}
		}
		// Do NOT follow the next-leaf chain here: the internal-node traversal
		// already covers all leaves. Following next would cause duplicate visits.
		return nil
	}
	// Internal node: find first child to visit.
	start := 0
	if low != nil {
		start = bt.findKey(node.keys, low)
	}
	for i := start; i < len(node.children); i++ {
		if high != nil && i > 0 && i <= len(node.keys) && bytes.Compare(node.keys[i-1], high) > 0 {
			break
		}
		if err := bt.rangeScan(node.children[i], low, high, fn); err != nil {
			return err
		}
	}
	return nil
}

// IterForward iterates all keys in ascending order, calling fn for each.
func (bt *BTree) IterForward(fn func(key []byte, ptr RowPointer) error) error {
	return bt.RangeScan(nil, nil, fn)
}

// ---- Internal helpers ----

func (bt *BTree) nodeIsFull(n *btNode) bool {
	return len(n.keys) >= 2*BTreeOrder-1
}

func (bt *BTree) insertNonFull(n *btNode, key []byte, ptr RowPointer) error {
	i := bt.findKey(n.keys, key)
	if n.isLeaf {
		// Replace existing or insert at position i.
		if i < len(n.keys) && bytes.Equal(n.keys[i], key) {
			n.vals[i] = ptr
		} else {
			n.keys = append(n.keys, nil)
			n.vals = append(n.vals, RowPointer{})
			copy(n.keys[i+1:], n.keys[i:])
			copy(n.vals[i+1:], n.vals[i:])
			n.keys[i] = key
			n.vals[i] = ptr
		}
		return bt.writeNode(n)
	}
	// Adjust i for internal node: go right of equal keys.
	if i < len(n.keys) && bytes.Equal(n.keys[i], key) {
		i++
	}
	child, err := bt.readNode(n.children[i])
	if err != nil {
		return err
	}
	if bt.nodeIsFull(child) {
		if err := bt.splitChild(n, i, child); err != nil {
			return err
		}
		// After split, decide which of the two children to descend into.
		if bytes.Compare(key, n.keys[i]) >= 0 {
			i++
		}
	}
	child, err = bt.readNode(n.children[i])
	if err != nil {
		return err
	}
	return bt.insertNonFull(child, key, ptr)
}

func (bt *BTree) splitChild(parent *btNode, childIdx int, child *btNode) error {
	t := BTreeOrder
	sibling := &btNode{pageID: bt.pageCount, isLeaf: child.isLeaf}
	bt.pageCount++

	// Middle key (index t-1) goes up to parent.
	midKey := child.keys[t-1]

	if child.isLeaf {
		// Copy upper half to sibling (including the middle key for leaf-level).
		sibling.keys = append(sibling.keys, child.keys[t-1:]...)
		sibling.vals = append(sibling.vals, child.vals[t-1:]...)
		sibling.next = child.next
		child.next = sibling.pageID
		// Trim child.
		child.keys = child.keys[:t-1]
		child.vals = child.vals[:t-1]
	} else {
		// Internal node split.
		sibling.keys = append(sibling.keys, child.keys[t:]...)
		sibling.children = append(sibling.children, child.children[t:]...)
		child.keys = child.keys[:t-1]
		child.children = child.children[:t]
	}

	// Insert midKey and sibling pointer into parent.
	parent.keys = append(parent.keys, nil)
	copy(parent.keys[childIdx+1:], parent.keys[childIdx:])
	parent.keys[childIdx] = midKey

	parent.children = append(parent.children, 0)
	copy(parent.children[childIdx+2:], parent.children[childIdx+1:])
	parent.children[childIdx+1] = sibling.pageID

	if err := bt.writeNode(child); err != nil {
		return err
	}
	if err := bt.writeNode(sibling); err != nil {
		return err
	}
	return bt.writeNode(parent)
}

// findKey returns the smallest index i such that keys[i] >= key.
func (bt *BTree) findKey(keys [][]byte, key []byte) int {
	lo, hi := 0, len(keys)
	for lo < hi {
		mid := (lo + hi) / 2
		if bytes.Compare(keys[mid], key) < 0 {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo
}

func (bt *BTree) delete(n *btNode, key []byte) error {
	i := bt.findKey(n.keys, key)
	if n.isLeaf {
		if i < len(n.keys) && bytes.Equal(n.keys[i], key) {
			n.keys = append(n.keys[:i], n.keys[i+1:]...)
			n.vals = append(n.vals[:i], n.vals[i+1:]...)
			return bt.writeNode(n)
		}
		return nil // key not found
	}
	// Internal node.
	if i < len(n.keys) && bytes.Equal(n.keys[i], key) {
		i++ // go to right child
	}
	if i >= len(n.children) {
		return nil
	}
	child, err := bt.readNode(n.children[i])
	if err != nil {
		return err
	}
	return bt.delete(child, key)
}

// ---- Serialisation ----

// Node page format:
// [0]     isLeaf (1 byte)
// [1:5]   next (uint32, leaf only)
// [5:9]   numKeys (uint32)
// [9:13]  numChildren (uint32, internal only)
// Then: for each key: [uint32 len][bytes]
// For leaf: for each val: [6 bytes RowPointer]
// For internal: for each child: [uint32 pageID]

func (bt *BTree) writeNode(n *btNode) error {
	buf := make([]byte, BTreePageSize)
	off := 0

	if n.isLeaf {
		buf[0] = btreeNodeLeaf
	} else {
		buf[0] = btreeNodeInternal
	}
	off++

	binary.LittleEndian.PutUint32(buf[off:], n.next)
	off += 4

	binary.LittleEndian.PutUint32(buf[off:], uint32(len(n.keys)))
	off += 4

	if !n.isLeaf {
		binary.LittleEndian.PutUint32(buf[off:], uint32(len(n.children)))
	} else {
		binary.LittleEndian.PutUint32(buf[off:], 0)
	}
	off += 4

	for _, k := range n.keys {
		binary.LittleEndian.PutUint32(buf[off:], uint32(len(k)))
		off += 4
		copy(buf[off:], k)
		off += len(k)
	}
	if n.isLeaf {
		for _, v := range n.vals {
			binary.LittleEndian.PutUint32(buf[off:], v.PageID)
			off += 4
			binary.LittleEndian.PutUint16(buf[off:], v.SlotID)
			off += 2
		}
	} else {
		for _, c := range n.children {
			binary.LittleEndian.PutUint32(buf[off:], c)
			off += 4
		}
	}

	_, err := bt.f.WriteAt(buf, int64(n.pageID)*BTreePageSize)
	if err != nil {
		return oerr.Wrap(err, fmt.Sprintf("write btree node %d", n.pageID))
	}
	return nil
}

func (bt *BTree) readNode(pageID uint32) (*btNode, error) {
	buf := make([]byte, BTreePageSize)
	_, err := bt.f.ReadAt(buf, int64(pageID)*BTreePageSize)
	if err != nil {
		return nil, oerr.Wrap(err, fmt.Sprintf("read btree node %d", pageID))
	}

	n := &btNode{pageID: pageID}
	off := 0

	n.isLeaf = buf[off] == btreeNodeLeaf
	off++

	n.next = binary.LittleEndian.Uint32(buf[off:])
	off += 4

	numKeys := int(binary.LittleEndian.Uint32(buf[off:]))
	off += 4

	numChildren := int(binary.LittleEndian.Uint32(buf[off:]))
	off += 4

	n.keys = make([][]byte, numKeys)
	for i := range numKeys {
		klen := int(binary.LittleEndian.Uint32(buf[off:]))
		off += 4
		k := make([]byte, klen)
		copy(k, buf[off:off+klen])
		off += klen
		n.keys[i] = k
	}

	if n.isLeaf {
		n.vals = make([]RowPointer, numKeys)
		for i := range numKeys {
			n.vals[i].PageID = binary.LittleEndian.Uint32(buf[off:])
			off += 4
			n.vals[i].SlotID = binary.LittleEndian.Uint16(buf[off:])
			off += 2
		}
	} else {
		n.children = make([]uint32, numChildren)
		for i := range numChildren {
			n.children[i] = binary.LittleEndian.Uint32(buf[off:])
			off += 4
		}
	}
	return n, nil
}

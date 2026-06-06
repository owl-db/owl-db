package storage

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"

	oerr "github.com/hemish/owldb/internal/errors"
	"github.com/hemish/owldb/internal/types"
)

// StorageEngine is the interface all storage backends implement.
type StorageEngine interface {
	// Catalog access
	GetCatalog() *Catalog

	// Database operations
	CreateDatabase(name string) error
	DropDatabase(name string) error

	// Table operations
	CreateTable(dbName string, tbl *TableDef) error
	DropTable(dbName, tableName string) error
	TruncateTable(dbName, tableName string) error

	// Row operations
	Insert(dbName, tableName string, vals []types.Value) (RowPointer, error)
	Scan(dbName, tableName string, fn func(ptr RowPointer, vals []types.Value) error) error
	Delete(dbName, tableName string, ptr RowPointer) error
	UpdateRow(dbName, tableName string, ptr RowPointer, vals []types.Value) error

	// Index operations
	OpenIndex(dbName, tableName, colName string) (*BTree, error)
	CreateIndex(dbName, tableName string, idx IndexDef) error
	DropIndexFiles(dbName, tableName, indexName string) error

	// VacuumTable compacts the heap file and rebuilds indexes.
	VacuumTable(dbName, tableName string) error

	// Close releases all resources.
	Close() error
}

// DiskEngine implements StorageEngine using heap files on disk.
type DiskEngine struct {
	dataDir  string
	catalog  *Catalog
	mu       sync.Mutex
	heaps    map[string]*HeapFile // key: "dbName/tableName"
	btrees   map[string]*BTree    // key: "dbName/tableName/colName"
	tblMuMu  sync.Mutex
	tblMus   map[string]*sync.RWMutex // per-table RWMutex, key: "dbName/tableName"
}

// New creates or opens a DiskEngine rooted at dataDir.
func New(dataDir string) (*DiskEngine, error) {
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return nil, oerr.Wrap(err, "create data directory")
	}
	cat, err := LoadCatalog(dataDir)
	if err != nil {
		return nil, err
	}
	return &DiskEngine{
		dataDir: dataDir,
		catalog: cat,
		heaps:   make(map[string]*HeapFile),
		btrees:  make(map[string]*BTree),
		tblMus:  make(map[string]*sync.RWMutex),
	}, nil
}

func (e *DiskEngine) GetCatalog() *Catalog { return e.catalog }

func (e *DiskEngine) CreateDatabase(name string) error {
	if err := os.MkdirAll(filepath.Join(e.dataDir, name), 0700); err != nil {
		return oerr.Wrap(err, "create database directory")
	}
	return e.catalog.CreateDatabase(name)
}

func (e *DiskEngine) DropDatabase(name string) error {
	if err := e.catalog.DropDatabase(name); err != nil {
		return err
	}
	// Close open heaps for this database.
	e.mu.Lock()
	for key, h := range e.heaps {
		if len(key) > len(name) && key[:len(name)] == name {
			_ = h.Close()
			delete(e.heaps, key)
		}
	}
	e.mu.Unlock()
	return os.RemoveAll(filepath.Join(e.dataDir, name))
}

func (e *DiskEngine) CreateTable(dbName string, tbl *TableDef) error {
	if err := e.catalog.CreateTable(dbName, tbl); err != nil {
		return err
	}
	// Create the heap file.
	heapPath := e.heapPath(dbName, tbl.Name)
	if err := os.MkdirAll(filepath.Dir(heapPath), 0700); err != nil {
		return oerr.Wrap(err, "create table directory")
	}
	h, err := OpenHeapFile(heapPath)
	if err != nil {
		return err
	}
	e.mu.Lock()
	e.heaps[heapKey(dbName, tbl.Name)] = h
	e.mu.Unlock()
	return nil
}

func (e *DiskEngine) DropTable(dbName, tableName string) error {
	e.mu.Lock()
	key := heapKey(dbName, tableName)
	if h, ok := e.heaps[key]; ok {
		_ = h.Close()
		delete(e.heaps, key)
	}
	e.mu.Unlock()
	if err := e.catalog.DropTable(dbName, tableName); err != nil {
		return err
	}
	_ = os.Remove(e.heapPath(dbName, tableName))
	return nil
}

func (e *DiskEngine) TruncateTable(dbName, tableName string) error {
	h, err := e.getHeap(dbName, tableName)
	if err != nil {
		return err
	}
	return h.Truncate()
}

func (e *DiskEngine) Insert(dbName, tableName string, vals []types.Value) (RowPointer, error) {
	tbl, err := e.catalog.GetTable(dbName, tableName)
	if err != nil {
		return RowPointer{}, err
	}
	data, err := Serialise(tbl.Columns, vals)
	if err != nil {
		return RowPointer{}, err
	}
	h, err := e.getHeap(dbName, tableName)
	if err != nil {
		return RowPointer{}, err
	}
	mu := e.tableRWMu(dbName, tableName)
	mu.Lock()
	defer mu.Unlock()
	ptr, err := h.InsertRow(data)
	if err != nil {
		return RowPointer{}, err
	}
	e.updateIndexesOnInsert(dbName, tbl, vals, ptr)
	return ptr, nil
}

// updateIndexesOnInsert maintains B-Tree indexes after a heap insert.
func (e *DiskEngine) updateIndexesOnInsert(dbName string, tbl *TableDef, vals []types.Value, ptr RowPointer) {
	for _, idx := range tbl.Indexes {
		if len(idx.Columns) == 0 {
			continue
		}
		colName := idx.Columns[0]
		colIdx := tbl.ColIndex(colName)
		if colIdx < 0 || colIdx >= len(vals) {
			continue
		}
		key, err := SerialiseKey(tbl.Columns[colIdx], vals[colIdx])
		if err != nil {
			continue
		}
		bt, err := e.OpenIndex(dbName, tbl.Name, colName)
		if err != nil {
			continue
		}
		_ = bt.Insert(key, ptr)
	}
}

func (e *DiskEngine) Scan(dbName, tableName string, fn func(ptr RowPointer, vals []types.Value) error) error {
	tbl, err := e.catalog.GetTable(dbName, tableName)
	if err != nil {
		return err
	}
	h, err := e.getHeap(dbName, tableName)
	if err != nil {
		return err
	}
	mu := e.tableRWMu(dbName, tableName)
	mu.RLock()
	defer mu.RUnlock()
	return h.Scan(func(ptr RowPointer, data []byte) error {
		vals, err := Deserialise(tbl.Columns, data)
		if err != nil {
			return err
		}
		return fn(ptr, vals)
	})
}

func (e *DiskEngine) Delete(dbName, tableName string, ptr RowPointer) error {
	tbl, err := e.catalog.GetTable(dbName, tableName)
	if err != nil {
		return err
	}
	h, err := e.getHeap(dbName, tableName)
	if err != nil {
		return err
	}
	mu := e.tableRWMu(dbName, tableName)
	mu.Lock()
	defer mu.Unlock()
	// Read the row before deleting so we can remove index entries.
	rawData, _ := h.ReadRow(ptr)
	if rawData != nil {
		if oldVals, err2 := Deserialise(tbl.Columns, rawData); err2 == nil {
			e.removeFromIndexes(dbName, tbl, oldVals)
		}
	}
	return h.DeleteRow(ptr)
}

// removeFromIndexes removes a row's key from all B-Tree indexes.
func (e *DiskEngine) removeFromIndexes(dbName string, tbl *TableDef, vals []types.Value) {
	for _, idx := range tbl.Indexes {
		if len(idx.Columns) == 0 {
			continue
		}
		colName := idx.Columns[0]
		colIdx := tbl.ColIndex(colName)
		if colIdx < 0 || colIdx >= len(vals) {
			continue
		}
		key, err := SerialiseKey(tbl.Columns[colIdx], vals[colIdx])
		if err != nil {
			continue
		}
		bt, err := e.OpenIndex(dbName, tbl.Name, colName)
		if err != nil {
			continue
		}
		_ = bt.Delete(key)
	}
}

func (e *DiskEngine) UpdateRow(dbName, tableName string, ptr RowPointer, vals []types.Value) error {
	tbl, err := e.catalog.GetTable(dbName, tableName)
	if err != nil {
		return err
	}
	h, err := e.getHeap(dbName, tableName)
	if err != nil {
		return err
	}
	mu := e.tableRWMu(dbName, tableName)
	mu.Lock()
	defer mu.Unlock()
	// Remove old index entries before updating.
	rawData, _ := h.ReadRow(ptr)
	if rawData != nil {
		if oldVals, err2 := Deserialise(tbl.Columns, rawData); err2 == nil {
			e.removeFromIndexes(dbName, tbl, oldVals)
		}
	}
	data, err := Serialise(tbl.Columns, vals)
	if err != nil {
		return err
	}
	if err := h.UpdateRow(ptr, data); err != nil {
		return err
	}
	e.updateIndexesOnInsert(dbName, tbl, vals, ptr)
	return nil
}

func (e *DiskEngine) OpenIndex(dbName, tableName, colName string) (*BTree, error) {
	key := btreeKey(dbName, tableName, colName)
	e.mu.Lock()
	defer e.mu.Unlock()
	if bt, ok := e.btrees[key]; ok {
		return bt, nil
	}
	path := e.indexPath(dbName, tableName, colName)
	bt, err := OpenBTree(path)
	if err != nil {
		return nil, err
	}
	e.btrees[key] = bt
	return bt, nil
}

func (e *DiskEngine) CreateIndex(dbName, tableName string, idx IndexDef) error {
	if err := e.catalog.AddIndex(dbName, tableName, idx); err != nil {
		return err
	}
	if len(idx.Columns) == 0 {
		return nil
	}
	colName := idx.Columns[0]
	path := e.indexPath(dbName, tableName, colName)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return oerr.Wrap(err, "create index directory")
	}
	bt, err := OpenBTree(path)
	if err != nil {
		return err
	}
	bKey := btreeKey(dbName, tableName, colName)
	e.mu.Lock()
	e.btrees[bKey] = bt
	e.mu.Unlock()

	// Populate the BTree from existing heap data.
	tbl, err := e.catalog.GetTable(dbName, tableName)
	if err != nil {
		return nil // table may not exist yet; ignore
	}
	colIdx := tbl.ColIndex(colName)
	if colIdx < 0 {
		return nil
	}
	_ = e.Scan(dbName, tableName, func(ptr RowPointer, vals []types.Value) error {
		if colIdx >= len(vals) {
			return nil
		}
		key, err := SerialiseKey(tbl.Columns[colIdx], vals[colIdx])
		if err != nil {
			return nil
		}
		_ = bt.Insert(key, ptr)
		return nil
	})
	return nil
}

// VacuumTable compacts a table's heap file by rewriting only live rows and
// rebuilding all associated B-Tree indexes. Holds an exclusive lock for the
// full duration to prevent concurrent insert/scan/delete races.
func (e *DiskEngine) VacuumTable(dbName, tableName string) error {
	tbl, err := e.catalog.GetTable(dbName, tableName)
	if err != nil {
		return err
	}

	// Acquire exclusive table lock for the entire vacuum operation.
	mu := e.tableRWMu(dbName, tableName)
	mu.Lock()
	defer mu.Unlock()

	// Collect all live rows (bypass Scan's own RLock since we already hold the write lock).
	h, err := e.getHeap(dbName, tableName)
	if err != nil {
		return err
	}
	type liveRow struct{ vals []types.Value }
	var rows []liveRow
	if err := h.Scan(func(_ RowPointer, data []byte) error {
		vals, err := Deserialise(tbl.Columns, data)
		if err != nil {
			return err
		}
		cp := make([]types.Value, len(vals))
		copy(cp, vals)
		rows = append(rows, liveRow{vals: cp})
		return nil
	}); err != nil {
		return err
	}

	// Drop and recreate all index files.
	for _, idx := range tbl.Indexes {
		if len(idx.Columns) == 0 {
			continue
		}
		colName := idx.Columns[0]
		bKey := btreeKey(dbName, tableName, colName)
		e.mu.Lock()
		if bt, ok := e.btrees[bKey]; ok {
			bt.Close()
			delete(e.btrees, bKey)
		}
		e.mu.Unlock()
		idxPath := e.indexPath(dbName, tableName, colName)
		_ = os.Remove(idxPath)
	}

	// Truncate heap.
	if err := h.Truncate(); err != nil {
		return err
	}

	// Re-insert all live rows directly (bypassing Insert's own lock since we hold it).
	for _, row := range rows {
		data, err := Serialise(tbl.Columns, row.vals)
		if err != nil {
			return err
		}
		ptr, err := h.InsertRow(data)
		if err != nil {
			return err
		}
		e.updateIndexesOnInsert(dbName, tbl, row.vals, ptr)
	}
	return nil
}

func (e *DiskEngine) DropIndexFiles(dbName, tableName, indexName string) error {
	tbl, err := e.catalog.GetTable(dbName, tableName)
	if err != nil {
		return err
	}
	for _, idx := range tbl.Indexes {
		if idx.Name == indexName {
			if len(idx.Columns) > 0 {
				colName := idx.Columns[0]
				key := btreeKey(dbName, tableName, colName)
				e.mu.Lock()
				if bt, ok := e.btrees[key]; ok {
					bt.Close()
					delete(e.btrees, key)
				}
				e.mu.Unlock()
				_ = os.Remove(e.indexPath(dbName, tableName, colName))
			}
			break
		}
	}
	return e.catalog.DropIndex(dbName, tableName, indexName)
}

func (e *DiskEngine) Close() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, h := range e.heaps {
		_ = h.Close()
	}
	for _, bt := range e.btrees {
		bt.Close()
	}
	return nil
}

func (e *DiskEngine) heapPath(dbName, tableName string) string {
	return filepath.Join(e.dataDir, dbName, tableName+".heap")
}

func (e *DiskEngine) indexPath(dbName, tableName, colName string) string {
	return filepath.Join(e.dataDir, dbName, tableName+"_"+colName+".idx")
}

func (e *DiskEngine) getHeap(dbName, tableName string) (*HeapFile, error) {
	key := heapKey(dbName, tableName)
	e.mu.Lock()
	defer e.mu.Unlock()
	if h, ok := e.heaps[key]; ok {
		return h, nil
	}
	path := e.heapPath(dbName, tableName)
	h, err := OpenHeapFile(path)
	if err != nil {
		return nil, err
	}
	e.heaps[key] = h
	return h, nil
}

func heapKey(dbName, tableName string) string {
	return dbName + "/" + tableName
}

// tableRWMu returns (creating if necessary) the per-table RWMutex.
func (e *DiskEngine) tableRWMu(dbName, tableName string) *sync.RWMutex {
	key := heapKey(dbName, tableName)
	e.tblMuMu.Lock()
	defer e.tblMuMu.Unlock()
	if m, ok := e.tblMus[key]; ok {
		return m
	}
	m := &sync.RWMutex{}
	e.tblMus[key] = m
	return m
}

func btreeKey(dbName, tableName, colName string) string {
	return dbName + "/" + tableName + "/" + colName
}

// ---- MemEngine ----

// memRow holds an in-memory row.
type memRow struct {
	vals    []types.Value
	deleted bool
}

// MemEngine implements StorageEngine entirely in memory (no disk writes).
type MemEngine struct {
	mu      sync.RWMutex
	catalog *Catalog
	tables  map[string][]*memRow // key: "dbName/tableName"
	seqs    map[string]uint64    // key: "dbName/tableName/slotIdx"
}

// NewMemEngine creates an in-memory storage engine.
func NewMemEngine() *MemEngine {
	return &MemEngine{
		catalog: NewCatalog(""),
		tables:  make(map[string][]*memRow),
		seqs:    make(map[string]uint64),
	}
}

func (e *MemEngine) GetCatalog() *Catalog { return e.catalog }

func (e *MemEngine) CreateDatabase(name string) error {
	return e.catalog.CreateDatabase(name)
}

func (e *MemEngine) DropDatabase(name string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	db, err := e.catalog.GetDatabase(name)
	if err != nil {
		return err
	}
	for tbl := range db.Tables {
		delete(e.tables, heapKey(name, tbl))
	}
	return e.catalog.DropDatabase(name)
}

func (e *MemEngine) CreateTable(dbName string, tbl *TableDef) error {
	if err := e.catalog.CreateTable(dbName, tbl); err != nil {
		return err
	}
	e.mu.Lock()
	e.tables[heapKey(dbName, tbl.Name)] = nil
	e.mu.Unlock()
	return nil
}

func (e *MemEngine) DropTable(dbName, tableName string) error {
	e.mu.Lock()
	delete(e.tables, heapKey(dbName, tableName))
	e.mu.Unlock()
	return e.catalog.DropTable(dbName, tableName)
}

func (e *MemEngine) TruncateTable(dbName, tableName string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	key := heapKey(dbName, tableName)
	e.tables[key] = nil
	return nil
}

func (e *MemEngine) Insert(dbName, tableName string, vals []types.Value) (RowPointer, error) {
	if _, err := e.catalog.GetTable(dbName, tableName); err != nil {
		return RowPointer{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	key := heapKey(dbName, tableName)
	slotID := uint16(len(e.tables[key]))
	e.tables[key] = append(e.tables[key], &memRow{vals: vals})
	return RowPointer{PageID: 0, SlotID: slotID}, nil
}

func (e *MemEngine) Scan(dbName, tableName string, fn func(ptr RowPointer, vals []types.Value) error) error {
	if _, err := e.catalog.GetTable(dbName, tableName); err != nil {
		return err
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	key := heapKey(dbName, tableName)
	rows := e.tables[key]
	for i, r := range rows {
		if r.deleted {
			continue
		}
		ptr := RowPointer{PageID: 0, SlotID: uint16(i)}
		if err := fn(ptr, r.vals); err != nil {
			return err
		}
	}
	return nil
}

func (e *MemEngine) Delete(dbName, tableName string, ptr RowPointer) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	key := heapKey(dbName, tableName)
	rows := e.tables[key]
	idx := int(ptr.SlotID)
	if idx >= len(rows) {
		return oerr.New(oerr.ErrInternal, 0, 0,
			fmt.Sprintf("row %d not found in %s.%s", idx, dbName, tableName), "")
	}
	rows[idx].deleted = true
	return nil
}

func (e *MemEngine) UpdateRow(dbName, tableName string, ptr RowPointer, vals []types.Value) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	key := heapKey(dbName, tableName)
	rows := e.tables[key]
	idx := int(ptr.SlotID)
	if idx >= len(rows) {
		return oerr.New(oerr.ErrInternal, 0, 0,
			fmt.Sprintf("row %d not found in %s.%s", idx, dbName, tableName), "")
	}
	rows[idx].vals = vals
	return nil
}

func (e *MemEngine) OpenIndex(_, _, _ string) (*BTree, error) {
	// In-memory engine uses linear scan instead of B-Tree indexes.
	return nil, nil
}

func (e *MemEngine) CreateIndex(dbName, tableName string, idx IndexDef) error {
	return e.catalog.AddIndex(dbName, tableName, idx)
}

func (e *MemEngine) DropIndexFiles(dbName, tableName, indexName string) error {
	return e.catalog.DropIndex(dbName, tableName, indexName)
}

// VacuumTable is a no-op for the in-memory engine (no tombstones to reclaim).
func (e *MemEngine) VacuumTable(_, _ string) error { return nil }

func (e *MemEngine) Close() error { return nil }

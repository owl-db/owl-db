package storage

import (
	"os"
	"testing"
	"time"

	"github.com/hemish/owldb/internal/types"
)

// ---- Page tests ----

func TestPageEncodeDecode(t *testing.T) {
	p := NewPage(42, PageTypeHeap)
	data := []byte("hello storage")
	slotID, err := p.AllocSlot(data)
	if err != nil {
		t.Fatal(err)
	}
	if slotID != 0 {
		t.Fatalf("expected slotID=0, got %d", slotID)
	}

	buf := p.Encode()
	if len(buf) != PageSize {
		t.Fatalf("expected %d bytes, got %d", PageSize, len(buf))
	}

	p2, err := DecodePage(buf)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if p2.PageID != 42 {
		t.Fatalf("expected PageID=42, got %d", p2.PageID)
	}
	got, err := p2.ReadSlot(0)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "hello storage" {
		t.Fatalf("expected 'hello storage', got %q", string(got))
	}
}

func TestPageMultipleSlots(t *testing.T) {
	p := NewPage(0, PageTypeHeap)
	for i := 0; i < 5; i++ {
		data := []byte{byte(i), byte(i + 1)}
		_, err := p.AllocSlot(data)
		if err != nil {
			t.Fatalf("alloc slot %d: %v", i, err)
		}
	}
	if p.NumSlots != 5 {
		t.Fatalf("expected 5 slots, got %d", p.NumSlots)
	}
	for i := 0; i < 5; i++ {
		data, err := p.ReadSlot(uint16(i))
		if err != nil {
			t.Fatalf("read slot %d: %v", i, err)
		}
		if data[0] != byte(i) {
			t.Fatalf("slot %d: expected %d, got %d", i, i, data[0])
		}
	}
}

func TestPageTombstone(t *testing.T) {
	p := NewPage(0, PageTypeHeap)
	_, err := p.AllocSlot([]byte("row"))
	if err != nil {
		t.Fatal(err)
	}
	if err := p.DeleteSlot(0); err != nil {
		t.Fatal(err)
	}
	if p.IsLive(0) {
		t.Fatal("expected slot 0 to be tombstone")
	}
	_, err = p.ReadSlot(0)
	if err == nil {
		t.Fatal("expected error reading tombstone slot")
	}
}

func TestPageChecksumFailure(t *testing.T) {
	p := NewPage(1, PageTypeHeap)
	buf := p.Encode()
	buf[100] ^= 0xFF // corrupt the body
	_, err := DecodePage(buf)
	if err == nil {
		t.Fatal("expected checksum error")
	}
}

// ---- Serialiser tests ----

func colDefs() []ColumnDef {
	return []ColumnDef{
		{Name: "id", TypeSpec: DataTypeSpec{Type: types.TypeInt}},
		{Name: "name", TypeSpec: DataTypeSpec{Type: types.TypeVarchar}},
		{Name: "score", TypeSpec: DataTypeSpec{Type: types.TypeFloat}},
		{Name: "active", TypeSpec: DataTypeSpec{Type: types.TypeBool}},
	}
}

func TestSerialiseRoundTrip(t *testing.T) {
	cols := colDefs()
	vals := []types.Value{
		types.IntValue(42),
		types.StringValue("Alice"),
		types.FloatValue(9.5),
		types.BoolValue(true),
	}
	data, err := Serialise(cols, vals)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Deserialise(cols, data)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(vals) {
		t.Fatalf("length mismatch: %d vs %d", len(got), len(vals))
	}
	if !got[0].Equal(vals[0]) {
		t.Fatalf("id mismatch: %v != %v", got[0], vals[0])
	}
	if !got[1].Equal(vals[1]) {
		t.Fatalf("name mismatch: %v != %v", got[1], vals[1])
	}
}

func TestSerialiseWithNull(t *testing.T) {
	cols := colDefs()
	vals := []types.Value{
		types.IntValue(1),
		types.NullValue(),
		types.FloatValue(1.0),
		types.BoolValue(false),
	}
	data, err := Serialise(cols, vals)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Deserialise(cols, data)
	if err != nil {
		t.Fatal(err)
	}
	if !got[1].IsNull {
		t.Fatal("expected null for name")
	}
}

func TestSerialiseAllTypes(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	cols := []ColumnDef{
		{Name: "i", TypeSpec: DataTypeSpec{Type: types.TypeInt}},
		{Name: "f", TypeSpec: DataTypeSpec{Type: types.TypeFloat}},
		{Name: "b", TypeSpec: DataTypeSpec{Type: types.TypeBool}},
		{Name: "s", TypeSpec: DataTypeSpec{Type: types.TypeText}},
		{Name: "t", TypeSpec: DataTypeSpec{Type: types.TypeDatetime}},
		{Name: "bl", TypeSpec: DataTypeSpec{Type: types.TypeBlob}},
		{Name: "d", TypeSpec: DataTypeSpec{Type: types.TypeDecimal}},
	}
	u := [16]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	_ = u
	vals := []types.Value{
		types.IntValue(99),
		types.FloatValue(3.14),
		types.BoolValue(true),
		types.StringValue("hello"),
		types.TimeValue(now),
		types.BytesValue([]byte{0xDE, 0xAD}),
		types.DecimalValue("123.45", 5, 2),
	}
	data, err := Serialise(cols, vals)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Deserialise(cols, data)
	if err != nil {
		t.Fatal(err)
	}
	if !got[0].Equal(vals[0]) {
		t.Fatalf("int: %v != %v", got[0], vals[0])
	}
	if !got[2].Equal(vals[2]) {
		t.Fatalf("bool: %v != %v", got[2], vals[2])
	}
	if !got[3].Equal(vals[3]) {
		t.Fatalf("string: %v != %v", got[3], vals[3])
	}
	if !got[4].TimeVal.Equal(vals[4].TimeVal) {
		t.Fatalf("time: %v != %v", got[4], vals[4])
	}
}

// ---- HeapFile tests ----

func TestHeapFileInsertScan(t *testing.T) {
	path := t.TempDir() + "/test.heap"
	h, err := OpenHeapFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	data := []byte("row data")
	ptr, err := h.InsertRow(data)
	if err != nil {
		t.Fatal(err)
	}

	got, err := h.ReadRow(ptr)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "row data" {
		t.Fatalf("expected 'row data', got %q", string(got))
	}
}

func TestHeapFileScan(t *testing.T) {
	path := t.TempDir() + "/test.heap"
	h, err := OpenHeapFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	for i := 0; i < 5; i++ {
		_, err := h.InsertRow([]byte{byte(i)})
		if err != nil {
			t.Fatal(err)
		}
	}

	count := 0
	err = h.Scan(func(_ RowPointer, data []byte) error {
		count++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if count != 5 {
		t.Fatalf("expected 5 rows, got %d", count)
	}
}

func TestHeapFileDelete(t *testing.T) {
	path := t.TempDir() + "/test.heap"
	h, err := OpenHeapFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	ptr, _ := h.InsertRow([]byte("to delete"))
	_, _ = h.InsertRow([]byte("keep"))

	if err := h.DeleteRow(ptr); err != nil {
		t.Fatal(err)
	}

	count := 0
	_ = h.Scan(func(_ RowPointer, _ []byte) error {
		count++
		return nil
	})
	if count != 1 {
		t.Fatalf("expected 1 live row after delete, got %d", count)
	}
}

// ---- Catalog tests ----

func TestCatalogSaveLoad(t *testing.T) {
	dir := t.TempDir()
	cat, err := LoadCatalog(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := cat.CreateDatabase("testdb"); err != nil {
		t.Fatal(err)
	}
	tbl := &TableDef{
		Name: "users",
		Columns: []ColumnDef{
			{Name: "id", TypeSpec: DataTypeSpec{Type: types.TypeInt}},
			{Name: "name", TypeSpec: DataTypeSpec{Type: types.TypeText}},
		},
	}
	if err := cat.CreateTable("testdb", tbl); err != nil {
		t.Fatal(err)
	}

	// Reload
	cat2, err := LoadCatalog(dir)
	if err != nil {
		t.Fatal(err)
	}
	tbl2, err := cat2.GetTable("testdb", "users")
	if err != nil {
		t.Fatal(err)
	}
	if len(tbl2.Columns) != 2 {
		t.Fatalf("expected 2 columns, got %d", len(tbl2.Columns))
	}
}

func TestCatalogDropDatabase(t *testing.T) {
	dir := t.TempDir()
	cat, _ := LoadCatalog(dir)
	_ = cat.CreateDatabase("db1")
	if err := cat.DropDatabase("db1"); err != nil {
		t.Fatal(err)
	}
	if _, err := cat.GetDatabase("db1"); err == nil {
		t.Fatal("expected error after drop")
	}
}

func TestCatalogSequence(t *testing.T) {
	cat := NewCatalog("")
	_ = cat.CreateDatabase("db")
	tbl := &TableDef{Name: "t", Columns: []ColumnDef{{Name: "id", TypeSpec: DataTypeSpec{Type: types.TypeInt}, AutoIncr: true}}}
	_ = cat.CreateTable("db", tbl)

	v1, _ := cat.NextSeqVal("db", "t", "id")
	v2, _ := cat.NextSeqVal("db", "t", "id")
	if v1 != 1 || v2 != 2 {
		t.Fatalf("expected 1, 2 but got %d, %d", v1, v2)
	}
}

// ---- BTree tests ----

func TestBTreeInsertLookup(t *testing.T) {
	path := t.TempDir() + "/test.idx"
	bt, err := OpenBTree(path)
	if err != nil {
		t.Fatal(err)
	}
	defer bt.Close()

	key := []byte("hello")
	ptr := RowPointer{PageID: 1, SlotID: 2}
	if err := bt.Insert(key, ptr); err != nil {
		t.Fatal(err)
	}

	got, found, err := bt.Lookup(key)
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Fatal("key not found")
	}
	if got != ptr {
		t.Fatalf("expected %v, got %v", ptr, got)
	}
}

func TestBTreeManyInserts(t *testing.T) {
	path := t.TempDir() + "/test.idx"
	bt, err := OpenBTree(path)
	if err != nil {
		t.Fatal(err)
	}
	defer bt.Close()

	for i := 0; i < 50; i++ {
		key := []byte{byte(i)}
		ptr := RowPointer{PageID: uint32(i), SlotID: 0}
		if err := bt.Insert(key, ptr); err != nil {
			t.Fatalf("insert %d: %v", i, err)
		}
	}

	for i := 0; i < 50; i++ {
		key := []byte{byte(i)}
		got, found, err := bt.Lookup(key)
		if err != nil {
			t.Fatalf("lookup %d: %v", i, err)
		}
		if !found {
			t.Fatalf("key %d not found", i)
		}
		if got.PageID != uint32(i) {
			t.Fatalf("key %d: expected PageID=%d, got %d", i, i, got.PageID)
		}
	}
}

func TestBTreeRangeScan(t *testing.T) {
	path := t.TempDir() + "/test.idx"
	bt, err := OpenBTree(path)
	if err != nil {
		t.Fatal(err)
	}
	defer bt.Close()

	for i := 0; i < 10; i++ {
		key := []byte{byte(i * 10)}
		if err := bt.Insert(key, RowPointer{PageID: uint32(i)}); err != nil {
			t.Fatal(err)
		}
	}

	var found [][]byte
	err = bt.RangeScan([]byte{20}, []byte{60}, func(key []byte, _ RowPointer) error {
		found = append(found, key)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// keys 20, 30, 40, 50, 60
	if len(found) != 5 {
		t.Fatalf("expected 5 keys in range [20,60], got %d", len(found))
	}
}

func TestBTreeDelete(t *testing.T) {
	path := t.TempDir() + "/test.idx"
	bt, err := OpenBTree(path)
	if err != nil {
		t.Fatal(err)
	}
	defer bt.Close()

	key := []byte("mykey")
	_ = bt.Insert(key, RowPointer{PageID: 1})
	if err := bt.Delete(key); err != nil {
		t.Fatal(err)
	}
	_, found, _ := bt.Lookup(key)
	if found {
		t.Fatal("key should have been deleted")
	}
}

// ---- WAL tests ----

func TestWALWriteReplay(t *testing.T) {
	path := t.TempDir() + "/wal.log"
	w, err := OpenWAL(path)
	if err != nil {
		t.Fatal(err)
	}

	recs := []WALRecord{
		{TxnID: 1, Type: WALBegin},
		{TxnID: 1, Type: WALPageWrite, PageID: 5, Data: []byte("before-image")},
		{TxnID: 1, Type: WALCommit},
	}
	for _, r := range recs {
		if err := w.Write(r); err != nil {
			t.Fatal(err)
		}
	}
	w.Close()

	w2, err := OpenWAL(path)
	if err != nil {
		t.Fatal(err)
	}
	defer w2.Close()

	var replayed []WALRecord
	err = w2.Replay(func(rec WALRecord) error {
		replayed = append(replayed, rec)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(replayed) != 3 {
		t.Fatalf("expected 3 records, got %d", len(replayed))
	}
	if replayed[1].Type != WALPageWrite {
		t.Fatalf("expected PAGE_WRITE, got %d", replayed[1].Type)
	}
}

// ---- DiskEngine round-trip test ----

func TestDiskEngineRoundTrip(t *testing.T) {
	dir := t.TempDir()

	// Step 1: create engine, schema, insert rows, close.
	{
		eng, err := New(dir)
		if err != nil {
			t.Fatalf("open engine: %v", err)
		}
		if err := eng.CreateDatabase("testdb"); err != nil {
			t.Fatalf("create database: %v", err)
		}
		tbl := &TableDef{
			Name: "items",
			Columns: []ColumnDef{
				{Name: "id", TypeSpec: DataTypeSpec{Type: types.TypeInt}},
				{Name: "name", TypeSpec: DataTypeSpec{Type: types.TypeVarchar}},
			},
		}
		if err := eng.CreateTable("testdb", tbl); err != nil {
			t.Fatalf("create table: %v", err)
		}
		rows := [][]types.Value{
			{types.IntValue(1), types.StringValue("alpha")},
			{types.IntValue(2), types.StringValue("beta")},
			{types.IntValue(3), types.StringValue("gamma")},
		}
		for _, r := range rows {
			if _, err := eng.Insert("testdb", "items", r); err != nil {
				t.Fatalf("insert: %v", err)
			}
		}
		if err := eng.Close(); err != nil {
			t.Fatalf("close: %v", err)
		}
	}

	// Step 2: reopen engine, scan table, verify 3 rows.
	{
		eng2, err := New(dir)
		if err != nil {
			t.Fatalf("reopen engine: %v", err)
		}
		defer eng2.Close()

		var scanned [][]types.Value
		err = eng2.Scan("testdb", "items", func(_ RowPointer, vals []types.Value) error {
			cp := make([]types.Value, len(vals))
			copy(cp, vals)
			scanned = append(scanned, cp)
			return nil
		})
		if err != nil {
			t.Fatalf("scan: %v", err)
		}
		if len(scanned) != 3 {
			t.Fatalf("expected 3 rows after reopen, got %d", len(scanned))
		}
		// Verify row contents.
		if !scanned[0][0].Equal(types.IntValue(1)) {
			t.Fatalf("row0 id: expected 1, got %v", scanned[0][0])
		}
		if !scanned[1][1].Equal(types.StringValue("beta")) {
			t.Fatalf("row1 name: expected 'beta', got %v", scanned[1][1])
		}
		if !scanned[2][1].Equal(types.StringValue("gamma")) {
			t.Fatalf("row2 name: expected 'gamma', got %v", scanned[2][1])
		}
	}
}

// ---- BufferPool tests ----

func TestBufferPool(t *testing.T) {
	pages := map[uint32]*Page{
		0: NewPage(0, PageTypeHeap),
		1: NewPage(1, PageTypeHeap),
	}
	bp := NewBufferPool(2,
		func(id uint32) (*Page, error) {
			p, ok := pages[id]
			if !ok {
				return nil, os.ErrNotExist
			}
			return p, nil
		},
		func(p *Page) error {
			pages[p.PageID] = p
			return nil
		},
	)

	p0, err := bp.FetchPage(0)
	if err != nil {
		t.Fatal(err)
	}
	if p0.PageID != 0 {
		t.Fatal("wrong page")
	}

	// Fetch same page again — cache hit.
	p0b, _ := bp.FetchPage(0)
	if p0 != p0b {
		t.Fatal("expected same pointer on cache hit")
	}

	// Fetch page 1.
	_, err = bp.FetchPage(1)
	if err != nil {
		t.Fatal(err)
	}

	// Mark page 0 dirty and flush.
	bp.MarkDirty(0)
	if err := bp.FlushAll(); err != nil {
		t.Fatal(err)
	}
}

package storage

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	oerr "github.com/hemish/owldb/internal/errors"
	"github.com/hemish/owldb/internal/parser"
	"github.com/hemish/owldb/internal/types"
)

// FKAction mirrors parser.FKAction for use in storage.
type FKAction int

// FK action constants.
const (
	FKRestrict   FKAction = FKAction(parser.FKRestrict)
	FKCascade    FKAction = FKAction(parser.FKCascade)
	FKSetNull    FKAction = FKAction(parser.FKSetNull)
	FKSetDefault FKAction = FKAction(parser.FKSetDefault)
	FKNoAction   FKAction = FKAction(parser.FKNoAction)
)

// FKRef describes a foreign-key reference on a column.
type FKRef struct {
	Table    string   `json:"table"`
	Column   string   `json:"column"`
	OnDelete FKAction `json:"on_delete"`
	OnUpdate FKAction `json:"on_update"`
}

// DataTypeSpec describes a column's OQL type with optional length/precision.
type DataTypeSpec struct {
	Type      types.DataType `json:"type"`
	Length    int            `json:"length,omitempty"`
	Precision int            `json:"precision,omitempty"`
	Scale     int            `json:"scale,omitempty"`
}

// ColumnDef describes a table column.
type ColumnDef struct {
	Name       string       `json:"name"`
	TypeSpec   DataTypeSpec `json:"type_spec"`
	NotNull    bool         `json:"not_null,omitempty"`
	PrimaryKey bool         `json:"primary_key,omitempty"`
	Unique     bool         `json:"unique,omitempty"`
	AutoIncr   bool         `json:"auto_incr,omitempty"`
	DefaultVal *types.Value `json:"default,omitempty"`
	CheckExpr  string       `json:"check,omitempty"` // serialised check expression (not evaluated here)
	References *FKRef       `json:"references,omitempty"`
}

// ConstraintKind enumerates table-level constraint types.
type ConstraintKind int

// Constraint kind constants.
const (
	ConstraintPrimaryKey ConstraintKind = iota
	ConstraintUnique
	ConstraintCheck
	ConstraintForeignKey
)

// TableConstraint describes a table-level constraint.
type TableConstraint struct {
	Name      string         `json:"name,omitempty"`
	Kind      ConstraintKind `json:"kind"`
	Columns   []string       `json:"columns,omitempty"`
	CheckExpr string         `json:"check,omitempty"`
	FK        *FKRef         `json:"fk,omitempty"`
}

// IndexDef describes a table index.
type IndexDef struct {
	Name      string   `json:"name"`
	TableName string   `json:"table"`
	Columns   []string `json:"columns"`
	Unique    bool     `json:"unique"`
}

// TableDef holds the full schema of one table.
type TableDef struct {
	Name        string            `json:"name"`
	Columns     []ColumnDef       `json:"columns"`
	Indexes     []IndexDef        `json:"indexes,omitempty"`
	Constraints []TableConstraint `json:"constraints,omitempty"`
	Sequences   map[string]int64  `json:"sequences,omitempty"` // col → next value
}

// ColIndex returns the 0-based index of a column by name, or -1.
func (td *TableDef) ColIndex(name string) int {
	for i, c := range td.Columns {
		if c.Name == name {
			return i
		}
	}
	return -1
}

// PKCols returns the names of primary-key columns.
func (td *TableDef) PKCols() []string {
	var pks []string
	for _, c := range td.Columns {
		if c.PrimaryKey {
			pks = append(pks, c.Name)
		}
	}
	for _, tc := range td.Constraints {
		if tc.Kind == ConstraintPrimaryKey {
			pks = append(pks, tc.Columns...)
		}
	}
	return pks
}

// ViewDef stores a named view's SQL definition.
type ViewDef struct {
	Name       string `json:"name"`
	Definition string `json:"definition"` // original OQL SELECT string
}

// DatabaseDef holds all table definitions for one database.
type DatabaseDef struct {
	Name   string               `json:"name"`
	Tables map[string]*TableDef `json:"tables"`
	Views  map[string]*ViewDef  `json:"views,omitempty"`
	Users  []*UserRecord        `json:"users,omitempty"`
}

// UserRecord stores an authenticated user.
type UserRecord struct {
	Username     string              `json:"username"`
	PasswordHash []byte              `json:"password_hash"`
	Privileges   map[string][]string `json:"privileges"` // object → []privilege
	GrantOption  map[string][]string `json:"grant_option,omitempty"`
}

// Catalog is the in-memory metadata store for one OwlDB instance.
type Catalog struct {
	mu        sync.RWMutex
	DataDir   string
	Databases map[string]*DatabaseDef
}

// NewCatalog creates an empty Catalog rooted at dataDir.
func NewCatalog(dataDir string) *Catalog {
	return &Catalog{
		DataDir:   dataDir,
		Databases: make(map[string]*DatabaseDef),
	}
}

// GetDatabase returns the DatabaseDef for name, or an error if not found.
func (c *Catalog) GetDatabase(name string) (*DatabaseDef, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	db, ok := c.Databases[name]
	if !ok {
		return nil, oerr.New(oerr.ErrDatabaseNotFound, 0, 0,
			fmt.Sprintf("database %q not found", name), "")
	}
	return db, nil
}

// GetTable returns the TableDef for dbName.tableName, or an error if not found.
func (c *Catalog) GetTable(dbName, tableName string) (*TableDef, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	db, ok := c.Databases[dbName]
	if !ok {
		return nil, oerr.New(oerr.ErrDatabaseNotFound, 0, 0,
			fmt.Sprintf("database %q not found", dbName), "")
	}
	tbl, ok := db.Tables[tableName]
	if !ok {
		return nil, oerr.New(oerr.ErrTableNotFound, 0, 0,
			fmt.Sprintf("table %q not found in database %q", tableName, dbName), "")
	}
	return tbl, nil
}

// CreateDatabase adds a new database to the catalog and persists it.
func (c *Catalog) CreateDatabase(name string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.Databases[name]; ok {
		return oerr.New(oerr.ErrConstraintViolation, 0, 0,
			fmt.Sprintf("database %q already exists", name), "")
	}
	c.Databases[name] = &DatabaseDef{
		Name:   name,
		Tables: make(map[string]*TableDef),
	}
	return c.saveLocked()
}

// DropDatabase removes a database from the catalog and persists it.
func (c *Catalog) DropDatabase(name string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.Databases[name]; !ok {
		return oerr.New(oerr.ErrDatabaseNotFound, 0, 0,
			fmt.Sprintf("database %q not found", name), "")
	}
	delete(c.Databases, name)
	return c.saveLocked()
}

// CreateTable adds a table definition to the given database and persists.
func (c *Catalog) CreateTable(dbName string, tbl *TableDef) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	db, ok := c.Databases[dbName]
	if !ok {
		return oerr.New(oerr.ErrDatabaseNotFound, 0, 0,
			fmt.Sprintf("database %q not found", dbName), "")
	}
	if _, exists := db.Tables[tbl.Name]; exists {
		return oerr.New(oerr.ErrConstraintViolation, 0, 0,
			fmt.Sprintf("table %q already exists", tbl.Name), "")
	}
	if tbl.Sequences == nil {
		tbl.Sequences = make(map[string]int64)
	}
	db.Tables[tbl.Name] = tbl
	return c.saveLocked()
}

// DropTable removes a table from the catalog and persists.
func (c *Catalog) DropTable(dbName, tableName string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	db, ok := c.Databases[dbName]
	if !ok {
		return oerr.New(oerr.ErrDatabaseNotFound, 0, 0,
			fmt.Sprintf("database %q not found", dbName), "")
	}
	if _, ok := db.Tables[tableName]; !ok {
		return oerr.New(oerr.ErrTableNotFound, 0, 0,
			fmt.Sprintf("table %q not found", tableName), "")
	}
	delete(db.Tables, tableName)
	return c.saveLocked()
}

// AddIndex adds an index definition to the table.
func (c *Catalog) AddIndex(dbName, tableName string, idx IndexDef) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	db, ok := c.Databases[dbName]
	if !ok {
		return oerr.New(oerr.ErrDatabaseNotFound, 0, 0,
			fmt.Sprintf("database %q not found", dbName), "")
	}
	tbl, ok := db.Tables[tableName]
	if !ok {
		return oerr.New(oerr.ErrTableNotFound, 0, 0,
			fmt.Sprintf("table %q not found", tableName), "")
	}
	for _, existing := range tbl.Indexes {
		if existing.Name == idx.Name {
			return oerr.New(oerr.ErrIndexAlreadyExists, 0, 0,
				fmt.Sprintf("index %q already exists", idx.Name), "")
		}
	}
	tbl.Indexes = append(tbl.Indexes, idx)
	return c.saveLocked()
}

// DropIndex removes an index from the table.
func (c *Catalog) DropIndex(dbName, tableName, indexName string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	db, ok := c.Databases[dbName]
	if !ok {
		return oerr.New(oerr.ErrDatabaseNotFound, 0, 0,
			fmt.Sprintf("database %q not found", dbName), "")
	}
	tbl, ok := db.Tables[tableName]
	if !ok {
		return oerr.New(oerr.ErrTableNotFound, 0, 0,
			fmt.Sprintf("table %q not found", tableName), "")
	}
	for i, idx := range tbl.Indexes {
		if idx.Name == indexName {
			tbl.Indexes = append(tbl.Indexes[:i], tbl.Indexes[i+1:]...)
			return c.saveLocked()
		}
	}
	return oerr.New(oerr.ErrInternal, 0, 0,
		fmt.Sprintf("index %q not found on table %q", indexName, tableName), "")
}

// NextSeqVal increments and returns the next AUTOINCR value for a column.
func (c *Catalog) NextSeqVal(dbName, tableName, colName string) (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	db, ok := c.Databases[dbName]
	if !ok {
		return 0, oerr.New(oerr.ErrDatabaseNotFound, 0, 0,
			fmt.Sprintf("database %q not found", dbName), "")
	}
	tbl, ok := db.Tables[tableName]
	if !ok {
		return 0, oerr.New(oerr.ErrTableNotFound, 0, 0,
			fmt.Sprintf("table %q not found", tableName), "")
	}
	if tbl.Sequences == nil {
		tbl.Sequences = make(map[string]int64)
	}
	tbl.Sequences[colName]++
	val := tbl.Sequences[colName]
	_ = c.saveLocked()
	return val, nil
}

// ResetSeq resets the sequence for a column to 0.
func (c *Catalog) ResetSeq(dbName, tableName, colName string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	db, ok := c.Databases[dbName]
	if !ok {
		return oerr.New(oerr.ErrDatabaseNotFound, 0, 0,
			fmt.Sprintf("database %q not found", dbName), "")
	}
	tbl, ok := db.Tables[tableName]
	if !ok {
		return oerr.New(oerr.ErrTableNotFound, 0, 0,
			fmt.Sprintf("table %q not found", tableName), "")
	}
	if tbl.Sequences != nil {
		tbl.Sequences[colName] = 0
	}
	return c.saveLocked()
}

// UpdateTable replaces the full TableDef (used by ALTER TABLE operations).
func (c *Catalog) UpdateTable(dbName string, tbl *TableDef) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	db, ok := c.Databases[dbName]
	if !ok {
		return oerr.New(oerr.ErrDatabaseNotFound, 0, 0,
			fmt.Sprintf("database %q not found", dbName), "")
	}
	db.Tables[tbl.Name] = tbl
	return c.saveLocked()
}

// RenameTable renames a table in the catalog.
func (c *Catalog) RenameTable(dbName, oldName, newName string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	db, ok := c.Databases[dbName]
	if !ok {
		return oerr.New(oerr.ErrDatabaseNotFound, 0, 0,
			fmt.Sprintf("database %q not found", dbName), "")
	}
	tbl, ok := db.Tables[oldName]
	if !ok {
		return oerr.New(oerr.ErrTableNotFound, 0, 0,
			fmt.Sprintf("table %q not found", oldName), "")
	}
	delete(db.Tables, oldName)
	tbl.Name = newName
	db.Tables[newName] = tbl
	return c.saveLocked()
}

// ListDatabases returns the names of all databases.
func (c *Catalog) ListDatabases() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	names := make([]string, 0, len(c.Databases))
	for k := range c.Databases {
		names = append(names, k)
	}
	return names
}

// ListTables returns the names of all tables in a database.
func (c *Catalog) ListTables(dbName string) []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	db, ok := c.Databases[dbName]
	if !ok {
		return nil
	}
	names := make([]string, 0, len(db.Tables))
	for k := range db.Tables {
		names = append(names, k)
	}
	return names
}

// CreateView adds a view definition to the specified database.
func (c *Catalog) CreateView(dbName string, v *ViewDef) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	db, ok := c.Databases[dbName]
	if !ok {
		return oerr.New(oerr.ErrDatabaseNotFound, 0, 0,
			fmt.Sprintf("database %q not found", dbName), "")
	}
	if db.Views == nil {
		db.Views = make(map[string]*ViewDef)
	}
	db.Views[v.Name] = v
	return c.saveLocked()
}

// DropView removes a view definition.
func (c *Catalog) DropView(dbName, name string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	db, ok := c.Databases[dbName]
	if !ok {
		return oerr.New(oerr.ErrDatabaseNotFound, 0, 0,
			fmt.Sprintf("database %q not found", dbName), "")
	}
	if db.Views == nil || db.Views[name] == nil {
		return oerr.New(oerr.ErrTableNotFound, 0, 0,
			fmt.Sprintf("view %q not found", name), "")
	}
	delete(db.Views, name)
	return c.saveLocked()
}

// GetView returns the ViewDef for the named view, or an error if not found.
func (c *Catalog) GetView(dbName, name string) (*ViewDef, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	db, ok := c.Databases[dbName]
	if !ok {
		return nil, oerr.New(oerr.ErrDatabaseNotFound, 0, 0,
			fmt.Sprintf("database %q not found", dbName), "")
	}
	if db.Views != nil {
		if v, ok := db.Views[name]; ok {
			return v, nil
		}
	}
	return nil, oerr.New(oerr.ErrTableNotFound, 0, 0,
		fmt.Sprintf("view %q not found", name), "")
}

// ListViews returns the names of all views in dbName.
func (c *Catalog) ListViews(dbName string) []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	db, ok := c.Databases[dbName]
	if !ok {
		return nil
	}
	names := make([]string, 0, len(db.Views))
	for name := range db.Views {
		names = append(names, name)
	}
	return names
}

// GetUser looks up a user by name across all databases (stored in a designated DB or globally).
func (c *Catalog) GetUser(username string) (*UserRecord, string) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	for dbName, db := range c.Databases {
		for _, u := range db.Users {
			if u.Username == username {
				return u, dbName
			}
		}
	}
	return nil, ""
}

// AddUser adds a user record to the specified database.
func (c *Catalog) AddUser(dbName string, u *UserRecord) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	db, ok := c.Databases[dbName]
	if !ok {
		return oerr.New(oerr.ErrDatabaseNotFound, 0, 0,
			fmt.Sprintf("database %q not found", dbName), "")
	}
	for _, existing := range db.Users {
		if existing.Username == u.Username {
			return oerr.New(oerr.ErrConstraintViolation, 0, 0,
				fmt.Sprintf("user %q already exists", u.Username), "")
		}
	}
	db.Users = append(db.Users, u)
	return c.saveLocked()
}

// UpdateUser replaces a user record.
func (c *Catalog) UpdateUser(u *UserRecord) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, db := range c.Databases {
		for i, existing := range db.Users {
			if existing.Username == u.Username {
				db.Users[i] = u
				return c.saveLocked()
			}
		}
	}
	return oerr.New(oerr.ErrInternal, 0, 0,
		fmt.Sprintf("user %q not found", u.Username), "")
}

// RemoveUser deletes a user by name.
func (c *Catalog) RemoveUser(username string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, db := range c.Databases {
		for i, u := range db.Users {
			if u.Username == username {
				db.Users = append(db.Users[:i], db.Users[i+1:]...)
				return c.saveLocked()
			}
		}
	}
	return oerr.New(oerr.ErrInternal, 0, 0,
		fmt.Sprintf("user %q not found", username), "")
}

// Save persists the catalog to disk.
func (c *Catalog) Save() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.saveLocked()
}

// saveLocked writes the catalog to disk. Caller must hold c.mu.
func (c *Catalog) saveLocked() error {
	if c.DataDir == "" {
		return nil // in-memory mode
	}
	path := filepath.Join(c.DataDir, "catalog.owlcat")
	data, err := json.Marshal(c.Databases)
	if err != nil {
		return oerr.Wrap(err, "marshal catalog")
	}
	// Write with length prefix so we can detect truncation.
	buf := make([]byte, 4+len(data))
	binary.LittleEndian.PutUint32(buf, uint32(len(data)))
	copy(buf[4:], data)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, buf, 0600); err != nil {
		return oerr.Wrap(err, "write catalog")
	}
	return os.Rename(tmp, path)
}

// LoadCatalog reads the catalog from dataDir, or returns an empty catalog if none exists.
func LoadCatalog(dataDir string) (*Catalog, error) {
	c := NewCatalog(dataDir)
	if dataDir == "" {
		return c, nil
	}
	path := filepath.Join(dataDir, "catalog.owlcat")
	buf, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return c, nil
	}
	if err != nil {
		return nil, oerr.Wrap(err, "read catalog")
	}
	if len(buf) < 4 {
		return c, nil // empty / corrupt — start fresh
	}
	dataLen := binary.LittleEndian.Uint32(buf)
	if int(dataLen) > len(buf)-4 {
		return c, nil // truncated
	}
	if err := json.Unmarshal(buf[4:4+dataLen], &c.Databases); err != nil {
		return nil, oerr.Wrap(err, "unmarshal catalog")
	}
	// Re-initialise nil maps.
	for _, db := range c.Databases {
		if db.Tables == nil {
			db.Tables = make(map[string]*TableDef)
		}
		for _, tbl := range db.Tables {
			if tbl.Sequences == nil {
				tbl.Sequences = make(map[string]int64)
			}
		}
	}
	return c, nil
}

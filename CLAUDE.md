# OwlDB Project Specification

> **OwlDB** is a hand-built, SQL-inspired relational database engine written entirely in Go.
> It has its own query language (OWL Query Language — **OQL**), its own storage layer, its own runtime REPL, and its own type system.
> The goal is a working, self-contained database that can be used as a learning reference, a lightweight embedded DB, or a foundation for further extension.

---

## Table of Contents

1. [Project Overview](#1-project-overview)
2. [Goals & Non-Goals](#2-goals--non-goals)
3. [Architecture Overview](#3-architecture-overview)
4. [Directory Structure](#4-directory-structure)
5. [OQL — OwlDB Query Language](#5-oql--owldb-query-language)
6. [Data Types](#6-data-types)
7. [Storage Engine](#7-storage-engine)
8. [Query Pipeline](#8-query-pipeline)
9. [DDL — Data Definition Language](#9-ddl--data-definition-language)
10. [DML — Data Manipulation Language](#10-dml--data-manipulation-language)
11. [DQL — Data Query Language](#11-dql--data-query-language)
12. [DCL — Data Control Language](#12-dcl--data-control-language)
13. [TCL — Transaction Control Language](#13-tcl--transaction-control-language)
14. [Runtime REPL](#14-runtime-repl)
15. [Error Handling](#15-error-handling)
16. [Constraints & Indexes](#16-constraints--indexes)
17. [Joins](#17-joins)
18. [Aggregations & Functions](#18-aggregations--functions)
19. [Persistence & File Format](#19-persistence--file-format)
20. [Networking (Optional TCP Mode)](#20-networking-optional-tcp-mode)
21. [Testing Strategy](#21-testing-strategy)
22. [Build & Run Instructions](#22-build--run-instructions)
23. [Implementation Phases](#23-implementation-phases)
24. [Coding Rules for Claude Code](#24-coding-rules-for-claude-code)

---

## 1. Project Overview

**Name:** OwlDB
**Language:** Go (1.22+)
**Query Language:** OQL (OwlDB Query Language) — a derivative of SQL with OwlDB-specific extensions
**Storage:** Custom binary file format (`.owldb` files) with a WAL (Write-Ahead Log)
**Runtime:** Interactive REPL (`owldb` binary) and a library mode (`import owldb`)
**License:** MIT

OwlDB is a relational database management system (RDBMS) built from scratch in Go. It does **not** wrap SQLite, PostgreSQL, or any other existing database. Every component — parser, planner, executor, storage engine, and REPL — is written in Go from the ground up with minimal external dependencies.

---

## 2. Goals & Non-Goals

### Goals

- Full DDL support: `CREATE`, `DROP`, `ALTER`, `TRUNCATE`
- Full DML support: `INSERT`, `UPDATE`, `DELETE`, `MERGE`
- Full DQL support: `SELECT` with `WHERE`, `ORDER BY`, `GROUP BY`, `HAVING`, `LIMIT`, `OFFSET`, `JOIN`
- Basic DCL support: `GRANT`, `REVOKE`, user model
- Basic TCL support: `BEGIN`, `COMMIT`, `ROLLBACK`, savepoints
- Custom type system with strong typing
- Primary keys, foreign keys, unique constraints, NOT NULL, CHECK constraints
- B-Tree index implementation for primary keys and indexed columns
- Interactive REPL with command history, multiline query support, and formatted output
- Persistence via a custom binary file format
- WAL (Write-Ahead Log) for crash recovery
- In-memory mode (no disk persistence, for tests or embedded use)
- A clean Go library API so OwlDB can be embedded in other Go programs
- All important SQL keywords and clauses covered, with OQL-specific extensions

### Non-Goals

- Distributed / sharded operation (single-node only)
- Full ANSI SQL compliance
- Advanced query optimizer (cost-based)
- Stored procedures / PL/pgSQL equivalent (may be added later)
- Replication
- SSL/TLS networking
- Third-party ORM integration

---

## 3. Architecture Overview

```
┌──────────────────────────────────────────────────────┐
│                    REPL / TCP Server                 │
│              (cmd/owldb/main.go)                     │
└────────────────────────┬─────────────────────────────┘
                         │  raw OQL string
                         ▼
┌──────────────────────────────────────────────────────┐
│                     Lexer                            │
│         Tokenises OQL into token stream              │
│         (internal/lexer/)                            │
└────────────────────────┬─────────────────────────────┘
                         │  []Token
                         ▼
┌──────────────────────────────────────────────────────┐
│                     Parser                           │
│         Builds AST from token stream                 │
│         (internal/parser/)                           │
└────────────────────────┬─────────────────────────────┘
                         │  AST Node
                         ▼
┌──────────────────────────────────────────────────────┐
│                   Semantic Analyser                  │
│  Validates table/column names, types, constraints    │
│         (internal/analyzer/)                         │
└────────────────────────┬─────────────────────────────┘
                         │  Validated AST
                         ▼
┌──────────────────────────────────────────────────────┐
│                   Query Planner                      │
│    Produces a logical plan (rule-based optimiser)    │
│         (internal/planner/)                          │
└────────────────────────┬─────────────────────────────┘
                         │  LogicalPlan
                         ▼
┌──────────────────────────────────────────────────────┐
│                   Query Executor                     │
│   Walks the logical plan, calls storage primitives   │
│         (internal/executor/)                         │
└────────────────────────┬─────────────────────────────┘
                         │  ResultSet / Error
                         ▼
┌──────────────────────────────────────────────────────┐
│                  Storage Engine                      │
│  Table heap files, B-Tree indexes, WAL, Buffer pool  │
│         (internal/storage/)                          │
└──────────────────────────────────────────────────────┘
```

---

## 4. Directory Structure

```
owldb/
├── CLAUDE.md                     ← this file
├── README.md
├── go.mod
├── go.sum
│
├── cmd/
│   └── owldb/
│       └── main.go               ← REPL entry point & TCP server flag
│
├── internal/
│   ├── lexer/
│   │   ├── lexer.go              ← tokeniser
│   │   ├── token.go              ← Token type + constants
│   │   └── lexer_test.go
│   │
│   ├── parser/
│   │   ├── parser.go             ← recursive-descent parser
│   │   ├── ast.go                ← all AST node types
│   │   └── parser_test.go
│   │
│   ├── analyzer/
│   │   ├── analyzer.go           ← semantic validation
│   │   └── analyzer_test.go
│   │
│   ├── planner/
│   │   ├── planner.go            ← AST → LogicalPlan
│   │   ├── plan.go               ← LogicalPlan node types
│   │   └── planner_test.go
│   │
│   ├── executor/
│   │   ├── executor.go           ← plan walker + result builder
│   │   ├── join.go               ← join strategies
│   │   ├── aggregate.go          ← GROUP BY / aggregate functions
│   │   └── executor_test.go
│   │
│   ├── storage/
│   │   ├── engine.go             ← StorageEngine interface + factory
│   │   ├── catalog.go            ← database/table/column metadata
│   │   ├── heap.go               ← heap file (table row storage)
│   │   ├── page.go               ← fixed-size page management
│   │   ├── btree.go              ← B-Tree index implementation
│   │   ├── wal.go                ← Write-Ahead Log
│   │   ├── buffer.go             ← Buffer pool manager
│   │   ├── serialiser.go         ← row encode/decode (binary)
│   │   └── storage_test.go
│   │
│   ├── types/
│   │   ├── types.go              ← DataType enum + Value interface
│   │   ├── coerce.go             ← type coercion rules
│   │   └── types_test.go
│   │
│   ├── txn/
│   │   ├── txn.go                ← transaction manager
│   │   ├── lock.go               ← row-level & table-level locks
│   │   └── txn_test.go
│   │
│   ├── auth/
│   │   ├── auth.go               ← user store, privilege model
│   │   └── auth_test.go
│   │
│   └── repl/
│       ├── repl.go               ← interactive REPL loop
│       ├── printer.go            ← table-formatted result output
│       └── history.go            ← command history (no readline dep)
│
├── pkg/
│   └── owldb/
│       └── client.go             ← public Go library API
│
└── testdata/
    ├── schema.oql                ← sample schema script
    └── seed.oql                  ← sample data seed script
```

---

## 5. OQL — OwlDB Query Language

OQL is a case-insensitive, SQL-flavoured query language. It follows SQL's general grammar but has OwlDB-specific differences noted below.

### 5.1 Syntax Rules

- Statements end with a semicolon `;`
- String literals use single quotes: `'hello'`
- Identifiers (table/column names) are unquoted or backtick-quoted: `` `my table` ``
- Comments: `-- single line` and `/* multi line */`
- Keywords are case-insensitive: `SELECT` = `select` = `Select`
- Column aliases use `AS`: `SELECT name AS full_name`
- Wildcard is `*`

### 5.2 OQL-Specific Extensions

| Feature | OQL Syntax | Notes |
|---|---|---|
| Show databases | `SHOW DATABASES;` | Lists all `.owldb` files in the data directory |
| Show tables | `SHOW TABLES;` | Lists tables in the current database |
| Describe table | `DESCRIBE tablename;` or `DESC tablename;` | Shows columns, types, constraints |
| Use database | `USE dbname;` | Switches active database |
| Typed NULL | `NULL::INT` | Explicit typed null |
| Auto increment | `AUTOINCR` | OwlDB keyword (instead of `SERIAL` or `AUTO_INCREMENT`) |
| Upsert | `UPSERT INTO ... VALUES ...` | Insert or update on conflict |
| Print | `PRINT 'message';` | Print a string to REPL output (for scripting) |
| Row count | `COUNT(*)` | Standard, fully supported |
| Inline comment hint | `/*+ FULL_SCAN */` | Execution hint (no-op in v1, reserved) |

---

## 6. Data Types

All types are defined in `internal/types/types.go`.

### 6.1 Primitive Types

| OQL Keyword | Go Internal Type | Description |
|---|---|---|
| `INT` | `int64` | 64-bit signed integer |
| `SMALLINT` | `int16` | 16-bit signed integer |
| `BIGINT` | `int64` | Alias for INT |
| `FLOAT` | `float64` | 64-bit IEEE 754 floating point |
| `DOUBLE` | `float64` | Alias for FLOAT |
| `DECIMAL(p,s)` | custom `Decimal` struct | Fixed-precision decimal (p=precision, s=scale) |
| `BOOL` | `bool` | Boolean true/false |
| `CHAR(n)` | `string` | Fixed-length string, padded to n |
| `VARCHAR(n)` | `string` | Variable-length string, max n chars |
| `TEXT` | `string` | Unbounded string |
| `BLOB` | `[]byte` | Binary large object |
| `DATE` | `time.Time` | Calendar date (YYYY-MM-DD) |
| `TIME` | `time.Time` | Time of day (HH:MM:SS) |
| `DATETIME` | `time.Time` | Date + time |
| `TIMESTAMP` | `int64` | Unix timestamp (nanoseconds) |
| `UUID` | `[16]byte` | 128-bit UUID stored as raw bytes |
| `JSON` | `string` | JSON stored as text, with `->` accessor |
| `NULL` | `nil` | Null value (any column unless NOT NULL) |

### 6.2 Type Coercion Rules (`internal/types/coerce.go`)

- `INT` ↔ `FLOAT`: implicit widening, explicit narrowing
- `CHAR` → `VARCHAR`: implicit
- `VARCHAR` → `TEXT`: implicit
- `INT` → `DECIMAL`: implicit
- All other cross-type operations require explicit `CAST(expr AS type)`
- `NULL` propagates through all arithmetic/comparison operations

### 6.3 Value Interface

```go
// internal/types/types.go

type Kind int

const (
    KindNull Kind = iota
    KindInt
    KindFloat
    KindDecimal
    KindBool
    KindString
    KindBytes
    KindTime
    KindUUID
)

type Value struct {
    Kind    Kind
    IsNull  bool
    IntVal  int64
    FltVal  float64
    StrVal  string
    ByteVal []byte
    TimeVal time.Time
    // Decimal uses StrVal for storage + precision/scale metadata
    DecPrec int
    DecScal int
}
```

---

## 7. Storage Engine

### 7.1 Page Layout (`internal/storage/page.go`)

All data is stored in fixed-size **pages** of **4096 bytes** (configurable via a constant `PageSize`).

```
Page Layout (4096 bytes):
┌──────────────┬──────────────────────────────────────┐
│ Page Header  │ Slot Array → ... ← Free Space → Rows │
│  (32 bytes)  │                                      │
└──────────────┴──────────────────────────────────────┘

Page Header:
  [0:4]   Magic number (0x4F574C44 = "OWLD")
  [4:8]   Page ID (uint32)
  [8:12]  Page type (uint8): 0=heap, 1=index, 2=overflow, 3=meta
  [12:16] Number of slots (uint16)
  [16:20] Free space offset (uint16)
  [20:24] LSN - Log Sequence Number (uint64, for WAL)
  [24:32] Checksum (CRC32)
```

### 7.2 Heap File (`internal/storage/heap.go`)

- Each table is stored as one heap file: `<datadir>/<dbname>/<tablename>.heap`
- A heap file is a sequence of pages
- Rows are variable-length, stored in the page body using a slot-directory scheme
- Deleted rows are marked with a tombstone byte; space is reclaimed on `VACUUM`

### 7.3 Catalog (`internal/storage/catalog.go`)

The catalog is the system metadata store. It lives in:
- `<datadir>/<dbname>/catalog.owlcat` (binary format, same page layout)

The catalog stores:
- Database metadata
- Table definitions (name, columns, constraints)
- Index definitions
- User accounts (hashed passwords)
- Sequence counters (for AUTOINCR)

On startup, the catalog is loaded fully into memory as a `Catalog` struct. All schema operations update both the in-memory catalog and flush changes to disk.

### 7.4 B-Tree Index (`internal/storage/btree.go`)

- Order-4 B-Tree (configurable)
- Each index is stored as `<datadir>/<dbname>/<tablename>_<column>.idx`
- Keys are serialised `Value` bytes; values are `(pageID, slotID)` tuples pointing to the heap row
- Supports: point lookup, range scan, forward and backward iteration
- Used for: primary key enforcement, `UNIQUE` constraints, indexed columns

```go
type BTreeNode struct {
    IsLeaf   bool
    Keys     [][]byte      // serialised Value bytes
    Vals     []RowPointer  // only in leaf nodes
    Children []uint32      // page IDs of child nodes (internal nodes)
    Next     uint32        // next leaf page (for range scans)
}

type RowPointer struct {
    PageID uint32
    SlotID uint16
}
```

### 7.5 Buffer Pool (`internal/storage/buffer.go`)

- LRU buffer pool of configurable size (default: 256 pages = 1 MB)
- Dirty pages are flushed to disk before eviction
- All storage reads/writes go through the buffer pool — never directly to disk

### 7.6 WAL — Write-Ahead Log (`internal/storage/wal.go`)

- WAL file: `<datadir>/<dbname>/wal.log`
- Before any page is modified, a WAL record is written
- On crash, WAL is replayed to bring heap files to a consistent state
- WAL is truncated after a successful checkpoint (all dirty pages flushed)

WAL Record Layout:
```
[LSN: uint64][TxnID: uint64][RecordType: uint8][PageID: uint32][DataLen: uint32][Data: []byte][CRC32: uint32]
```

Record types:
- `0x01` BEGIN
- `0x02` COMMIT
- `0x03` ROLLBACK
- `0x04` PAGE_WRITE (contains before-image)
- `0x05` CHECKPOINT

---

## 8. Query Pipeline

The full pipeline for every query:

```
Raw OQL string
   → Lexer       → []Token
   → Parser      → AST
   → Analyzer    → Validated AST (+ resolved schema references)
   → Planner     → LogicalPlan tree
   → Executor    → ResultSet or error
```

### 8.1 Lexer (`internal/lexer/lexer.go`)

Scans the raw OQL string character by character and produces a flat `[]Token`.

Token types:
```go
const (
    // Literals
    TokInt        // 42
    TokFloat      // 3.14
    TokString     // 'hello'
    TokIdent      // table_name, column_name
    TokBlobHex    // 0x1F2A...

    // Keywords (all SQL + OQL keywords are tokenised as specific types)
    TokSelect
    TokInsert
    TokUpdate
    TokDelete
    TokCreate
    TokDrop
    TokAlter
    TokTruncate
    TokTable
    TokDatabase
    TokIndex
    TokView          // reserved
    TokFrom
    TokWhere
    TokAnd
    TokOr
    TokNot
    TokNull
    TokTrue
    TokFalse
    TokAs
    TokOn
    TokIn
    TokIs
    TokLike
    TokBetween
    TokExists
    TokCase
    TokWhen
    TokThen
    TokElse
    TokEnd
    TokJoin
    TokLeft
    TokRight
    TokInner
    TokOuter
    TokFull
    TokCross
    TokNatural
    TokUnion
    TokIntersect
    TokExcept
    TokAll
    TokDistinct
    TokOrderBy
    TokGroupBy
    TokHaving
    TokLimit
    TokOffset
    TokInsertInto
    TokValues
    TokSet
    TokPrimaryKey
    TokForeignKey
    TokReferences
    TokUnique
    TokCheck
    TokDefault
    TokNotNull
    TokAutoIncr
    TokConstraint
    TokBegin
    TokCommit
    TokRollback
    TokSavepoint
    TokRelease
    TokGrant
    TokRevoke
    TokOn
    TokTo
    TokFrom
    TokWith
    TokCast
    TokUpsert
    TokUse
    TokShow
    TokDescribe
    TokDesc
    TokAsc
    TokPrint
    TokVacuum

    // Operators
    TokEq        // =
    TokNeq       // != or <>
    TokLt        // <
    TokLte       // <=
    TokGt        // >
    TokGte       // >=
    TokPlus      // +
    TokMinus     // -
    TokStar      // *
    TokSlash     // /
    TokPercent   // %
    TokArrow     // ->  (JSON accessor)
    TokDblArrow  // ->> (JSON text accessor)
    TokDblColon  // ::  (type cast)
    TokConcat    // ||

    // Punctuation
    TokLParen    // (
    TokRParen    // )
    TokComma     // ,
    TokSemicolon // ;
    TokDot       // .
    TokStar      // * (reused for wildcard)

    // Special
    TokEOF
    TokIllegal
)
```

### 8.2 Parser (`internal/parser/parser.go`)

Recursive-descent parser. Produces an AST. Top-level parse produces a `Statement` which is one of:

```go
type Statement interface{ statementNode() }

// DDL
type CreateDatabaseStmt struct { Name string }
type DropDatabaseStmt   struct { Name string; IfExists bool }
type CreateTableStmt    struct { Name string; Columns []ColumnDef; Constraints []TableConstraint }
type DropTableStmt      struct { Name string; IfExists bool; Cascade bool }
type AlterTableStmt     struct { Name string; Action AlterAction }
type TruncateTableStmt  struct { Name string }
type CreateIndexStmt    struct { Name string; TableName string; Columns []string; Unique bool }
type DropIndexStmt      struct { Name string; IfExists bool }

// DML
type InsertStmt  struct { Table string; Columns []string; Values [][]Expr; SelectStmt *SelectStmt }
type UpdateStmt  struct { Table string; Alias string; Sets []SetClause; Where Expr; From *JoinClause }
type DeleteStmt  struct { Table string; Alias string; Where Expr }
type UpsertStmt  struct { Table string; Columns []string; Values [][]Expr; ConflictColumn string; SetClauses []SetClause }
type MergeStmt   struct { /* see section 10.5 */ }

// DQL
type SelectStmt struct {
    Distinct    bool
    Columns     []SelectExpr
    From        *FromClause
    Where       Expr
    GroupBy     []Expr
    Having      Expr
    OrderBy     []OrderByClause
    Limit       Expr
    Offset      Expr
    Unions      []UnionClause
}

// TCL
type BeginStmt     struct { Isolation string }
type CommitStmt    struct{}
type RollbackStmt  struct { Savepoint string }
type SavepointStmt struct { Name string }
type ReleaseStmt   struct { Name string }

// DCL
type GrantStmt  struct { Privileges []string; Object string; To string }
type RevokeStmt struct { Privileges []string; Object string; From string }

// Utility
type UseStmt        struct { Database string }
type ShowStmt        struct { What string } // DATABASES | TABLES | INDEXES
type DescribeStmt   struct { Table string }
type PrintStmt      struct { Message Expr }
type VacuumStmt     struct { Table string }
```

### 8.3 AST Expressions (`internal/parser/ast.go`)

```go
type Expr interface{ exprNode() }

type LiteralExpr    struct { Value types.Value }
type IdentExpr      struct { Name string }
type QualifiedIdent struct { Table string; Column string }   // tbl.col
type BinaryExpr     struct { Left Expr; Op string; Right Expr }
type UnaryExpr      struct { Op string; Expr Expr }
type CallExpr       struct { Name string; Args []Expr; Distinct bool }  // functions + aggregates
type CastExpr       struct { Expr Expr; Type types.DataType }
type IsNullExpr     struct { Expr Expr; IsNot bool }
type InExpr         struct { Expr Expr; List []Expr; SubQuery *SelectStmt; IsNot bool }
type BetweenExpr    struct { Expr Expr; Low Expr; High Expr; IsNot bool }
type LikeExpr       struct { Expr Expr; Pattern Expr; IsNot bool }
type ExistsExpr     struct { SubQuery *SelectStmt }
type SubQueryExpr   struct { Query *SelectStmt }
type CaseExpr       struct { Input Expr; Whens []WhenClause; Else Expr }
type JsonAccessExpr struct { Expr Expr; Key Expr; AsText bool }   // -> and ->>
type StarExpr       struct{}
```

---

## 9. DDL — Data Definition Language

### 9.1 CREATE DATABASE

```sql
CREATE DATABASE dbname;
CREATE DATABASE IF NOT EXISTS dbname;
```

Creates a new directory under `<datadir>/dbname/` and initialises a blank catalog file.

### 9.2 DROP DATABASE

```sql
DROP DATABASE dbname;
DROP DATABASE IF EXISTS dbname;
```

Deletes all files under `<datadir>/dbname/`. Fails if the database is currently in use.

### 9.3 CREATE TABLE

```sql
CREATE TABLE [IF NOT EXISTS] tablename (
    column_name data_type [column_constraints...],
    ...
    [table_constraints...]
);
```

Column constraint syntax:
```sql
col_name INT PRIMARY KEY AUTOINCR NOT NULL,
col_name VARCHAR(255) NOT NULL UNIQUE DEFAULT 'guest',
col_name FLOAT CHECK (col_name > 0),
col_name INT REFERENCES other_table(id) ON DELETE CASCADE ON UPDATE SET NULL,
```

Table constraint syntax:
```sql
PRIMARY KEY (col1, col2),
UNIQUE (col1, col2),
FOREIGN KEY (col) REFERENCES other(id) ON DELETE RESTRICT,
CHECK (col1 < col2),
CONSTRAINT constraint_name UNIQUE (col1),
```

### 9.4 DROP TABLE

```sql
DROP TABLE tablename;
DROP TABLE IF EXISTS tablename;
DROP TABLE tablename CASCADE;   -- drops dependent foreign keys/indexes too
```

### 9.5 ALTER TABLE

```sql
-- Add column
ALTER TABLE tablename ADD COLUMN col_name data_type [constraints];

-- Drop column
ALTER TABLE tablename DROP COLUMN col_name [CASCADE];

-- Rename column
ALTER TABLE tablename RENAME COLUMN old_name TO new_name;

-- Rename table
ALTER TABLE tablename RENAME TO new_table_name;

-- Modify column type
ALTER TABLE tablename ALTER COLUMN col_name TYPE new_type;

-- Set/drop default
ALTER TABLE tablename ALTER COLUMN col_name SET DEFAULT expr;
ALTER TABLE tablename ALTER COLUMN col_name DROP DEFAULT;

-- Add/drop NOT NULL
ALTER TABLE tablename ALTER COLUMN col_name SET NOT NULL;
ALTER TABLE tablename ALTER COLUMN col_name DROP NOT NULL;

-- Add constraint
ALTER TABLE tablename ADD CONSTRAINT name UNIQUE(col);

-- Drop constraint
ALTER TABLE tablename DROP CONSTRAINT name;
```

### 9.6 TRUNCATE TABLE

```sql
TRUNCATE TABLE tablename;
TRUNCATE TABLE tablename RESTART IDENTITY;  -- resets AUTOINCR sequences
```

### 9.7 CREATE INDEX

```sql
CREATE INDEX [IF NOT EXISTS] index_name ON tablename (col1 [ASC|DESC], col2, ...);
CREATE UNIQUE INDEX index_name ON tablename (col);
```

### 9.8 DROP INDEX

```sql
DROP INDEX index_name;
DROP INDEX IF EXISTS index_name ON tablename;
```

---

## 10. DML — Data Manipulation Language

### 10.1 INSERT

```sql
-- Single row
INSERT INTO tablename (col1, col2, col3) VALUES (val1, val2, val3);

-- Multiple rows
INSERT INTO tablename (col1, col2) VALUES
    (v1a, v2a),
    (v1b, v2b),
    (v1c, v2c);

-- Insert from SELECT
INSERT INTO tablename (col1, col2)
SELECT col1, col2 FROM other_table WHERE condition;

-- Insert all columns (column list optional if all are provided)
INSERT INTO tablename VALUES (v1, v2, v3);
```

### 10.2 UPDATE

```sql
UPDATE tablename
SET col1 = expr1, col2 = expr2
WHERE condition;

-- Update with JOIN (OwlDB extension)
UPDATE t1
SET t1.col = t2.col
FROM tablename t1
JOIN other_table t2 ON t1.id = t2.t1_id
WHERE t2.active = TRUE;

-- Update with subquery in SET
UPDATE tablename
SET col = (SELECT MAX(val) FROM other WHERE other.id = tablename.id)
WHERE condition;
```

### 10.3 DELETE

```sql
DELETE FROM tablename WHERE condition;

-- Delete all rows (does not reset sequences; use TRUNCATE for that)
DELETE FROM tablename;

-- Delete with subquery
DELETE FROM tablename WHERE id IN (SELECT id FROM other WHERE condition);
```

### 10.4 UPSERT (OQL Extension)

```sql
UPSERT INTO tablename (col1, col2, col3)
VALUES (v1, v2, v3)
ON CONFLICT (col1) DO UPDATE SET col2 = EXCLUDED.col2, col3 = EXCLUDED.col3;

-- Ignore on conflict
UPSERT INTO tablename (col1, col2)
VALUES (v1, v2)
ON CONFLICT (col1) DO NOTHING;
```

`EXCLUDED` is a pseudo-table referring to the row that was proposed for insertion.

### 10.5 MERGE (Advanced DML)

```sql
MERGE INTO target_table AS t
USING source_table AS s ON t.id = s.id
WHEN MATCHED THEN
    UPDATE SET t.col = s.col
WHEN NOT MATCHED THEN
    INSERT (col1, col2) VALUES (s.col1, s.col2)
WHEN NOT MATCHED BY SOURCE THEN
    DELETE;
```

---

## 11. DQL — Data Query Language

### 11.1 Basic SELECT

```sql
SELECT * FROM tablename;
SELECT col1, col2, col3 FROM tablename;
SELECT DISTINCT col FROM tablename;
SELECT col1 AS alias, col2 FROM tablename;
```

### 11.2 WHERE Clause

Supports: `=`, `!=`, `<>`, `<`, `<=`, `>`, `>=`, `AND`, `OR`, `NOT`, `IS NULL`, `IS NOT NULL`, `IN (...)`, `NOT IN (...)`, `BETWEEN ... AND ...`, `LIKE`, `NOT LIKE`, `EXISTS (subquery)`.

```sql
SELECT * FROM users WHERE age > 18 AND active = TRUE;
SELECT * FROM orders WHERE status IN ('pending', 'shipped');
SELECT * FROM products WHERE price BETWEEN 10.0 AND 50.0;
SELECT * FROM users WHERE name LIKE 'A%';
SELECT * FROM users WHERE email IS NOT NULL;
```

### 11.3 JOIN

```sql
-- INNER JOIN
SELECT u.name, o.total
FROM users u
INNER JOIN orders o ON u.id = o.user_id;

-- LEFT JOIN
SELECT u.name, o.total
FROM users u
LEFT JOIN orders o ON u.id = o.user_id;

-- RIGHT JOIN
SELECT u.name, o.total
FROM users u
RIGHT JOIN orders o ON u.id = o.user_id;

-- FULL OUTER JOIN
SELECT * FROM a FULL OUTER JOIN b ON a.id = b.id;

-- CROSS JOIN
SELECT * FROM a CROSS JOIN b;
```

### 11.4 Aggregate Functions & GROUP BY

Built-in aggregate functions:

| Function | Description |
|---|---|
| `COUNT(*)` | Row count |
| `COUNT(col)` | Non-null value count |
| `COUNT(DISTINCT col)` | Distinct non-null count |
| `SUM(col)` | Sum of numeric values |
| `AVG(col)` | Arithmetic mean |
| `MIN(col)` | Minimum value |
| `MAX(col)` | Maximum value |
| `GROUP_CONCAT(col, sep)` | Concatenate values into a string (OQL) |

```sql
SELECT department, COUNT(*), AVG(salary)
FROM employees
GROUP BY department
HAVING AVG(salary) > 50000
ORDER BY COUNT(*) DESC;
```

### 11.5 ORDER BY, LIMIT, OFFSET

```sql
SELECT * FROM products
ORDER BY price DESC, name ASC
LIMIT 10
OFFSET 20;
```

### 11.6 Subqueries

```sql
-- In WHERE
SELECT * FROM users WHERE id IN (SELECT user_id FROM orders WHERE total > 100);

-- Correlated subquery
SELECT * FROM employees e
WHERE salary > (SELECT AVG(salary) FROM employees WHERE department = e.department);

-- In FROM (derived table)
SELECT sub.dept, sub.avg_sal
FROM (SELECT department AS dept, AVG(salary) AS avg_sal FROM employees GROUP BY department) AS sub
WHERE sub.avg_sal > 60000;

-- Scalar subquery in SELECT
SELECT name, (SELECT COUNT(*) FROM orders WHERE user_id = u.id) AS order_count
FROM users u;
```

### 11.7 UNION / INTERSECT / EXCEPT

```sql
SELECT name FROM table_a
UNION
SELECT name FROM table_b;

SELECT id FROM a INTERSECT SELECT id FROM b;
SELECT id FROM a EXCEPT SELECT id FROM b;

-- Keep duplicates
SELECT name FROM a UNION ALL SELECT name FROM b;
```

### 11.8 CASE Expression

```sql
SELECT name,
       CASE
           WHEN age < 18 THEN 'minor'
           WHEN age < 65 THEN 'adult'
           ELSE 'senior'
       END AS age_group
FROM users;
```

### 11.9 Scalar Functions

Built-in scalar functions:

**String:**
| Function | Description |
|---|---|
| `UPPER(s)` | Uppercase |
| `LOWER(s)` | Lowercase |
| `LENGTH(s)` | Character count |
| `TRIM(s)` | Strip leading/trailing whitespace |
| `LTRIM(s)` / `RTRIM(s)` | Left/right trim |
| `SUBSTR(s, start, len)` | Substring |
| `REPLACE(s, from, to)` | Replace occurrences |
| `CONCAT(s1, s2, ...)` | Concatenate strings |
| `INSTR(s, sub)` | Index of first occurrence |
| `LPAD(s, n, pad)` / `RPAD(s, n, pad)` | Pad string |
| `REVERSE(s)` | Reverse string |
| `SPLIT_PART(s, delim, n)` | Split and take nth part |

**Numeric:**
| Function | Description |
|---|---|
| `ABS(n)` | Absolute value |
| `CEIL(n)` / `FLOOR(n)` | Ceiling / Floor |
| `ROUND(n, d)` | Round to d decimal places |
| `POWER(base, exp)` | Exponentiation |
| `SQRT(n)` | Square root |
| `MOD(a, b)` | Modulo |
| `TRUNC(n, d)` | Truncate to d decimal places |
| `SIGN(n)` | -1, 0, or 1 |
| `RANDOM()` | Random float 0–1 (OQL: non-deterministic) |
| `RANDOM_INT(min, max)` | Random integer in range (OQL) |

**Date/Time:**
| Function | Description |
|---|---|
| `NOW()` | Current datetime |
| `TODAY()` | Current date |
| `YEAR(d)` / `MONTH(d)` / `DAY(d)` | Extract components |
| `HOUR(t)` / `MINUTE(t)` / `SECOND(t)` | Extract time components |
| `DATE_ADD(d, n, unit)` | Add interval (unit: DAY, MONTH, YEAR, HOUR, MINUTE, SECOND) |
| `DATE_DIFF(d1, d2, unit)` | Difference between dates |
| `DATE_FORMAT(d, fmt)` | Format date as string |
| `UNIX_TIMESTAMP(d)` | Convert to Unix nanoseconds |
| `FROM_UNIXTIME(n)` | Convert from Unix nanoseconds |

**Type Conversion:**
| Function | Description |
|---|---|
| `CAST(expr AS type)` | Explicit type cast |
| `TO_INT(s)` | Parse string to INT |
| `TO_FLOAT(s)` | Parse string to FLOAT |
| `TO_TEXT(v)` | Convert any value to TEXT |
| `COALESCE(a, b, ...)` | First non-null value |
| `NULLIF(a, b)` | NULL if a = b, else a |
| `IFNULL(v, default)` | Default if NULL |
| `IIF(cond, t, f)` | Inline if (OQL extension) |

**JSON (for JSON columns):**
| Function | Description |
|---|---|
| `col->'key'` | Extract JSON value |
| `col->>'key'` | Extract JSON value as TEXT |
| `JSON_EXTRACT(col, path)` | JSONPath extraction |
| `JSON_SET(col, path, val)` | Set value at path |
| `JSON_KEYS(col)` | Return JSON object keys as array |

---

## 12. DCL — Data Control Language

### 12.1 User Model

OwlDB has a simple user model stored in the catalog. On first run, a `root` superuser is created with a prompted password.

```sql
-- Create user
CREATE USER username WITH PASSWORD 'secret';

-- Drop user
DROP USER username;

-- Change password
ALTER USER username WITH PASSWORD 'newsecret';
```

### 12.2 Privileges

Supported privilege types:

| Privilege | Applies To |
|---|---|
| `SELECT` | Table |
| `INSERT` | Table |
| `UPDATE` | Table |
| `DELETE` | Table |
| `CREATE` | Database |
| `DROP` | Database, Table |
| `ALL` | All of the above |

```sql
-- Grant privilege
GRANT SELECT, INSERT ON tablename TO username;
GRANT ALL ON tablename TO username;

-- Grant with delegation
GRANT SELECT ON tablename TO username WITH GRANT OPTION;

-- Revoke privilege
REVOKE INSERT ON tablename FROM username;

-- Revoke all
REVOKE ALL ON tablename FROM username;
```

### 12.3 Auth in REPL

The REPL prompts for username and password on startup (or accepts `--user` and `--password` flags). Every statement is executed in the context of the authenticated user. Insufficient privileges produce an `ErrPermissionDenied` error.

---

## 13. TCL — Transaction Control Language

### 13.1 Transaction Lifecycle

```sql
BEGIN;                          -- start transaction
BEGIN ISOLATION READ COMMITTED; -- with isolation level

-- ... DML statements ...

COMMIT;                         -- commit all changes
ROLLBACK;                       -- discard all changes

-- Savepoints
SAVEPOINT sp1;
-- ... more statements ...
ROLLBACK TO sp1;                -- roll back to savepoint
RELEASE SAVEPOINT sp1;          -- release (but keep changes)
```

### 13.2 Isolation Levels

| Level | OQL Keyword | Dirty Read | Non-Repeatable Read | Phantom Read |
|---|---|---|---|---|
| Read Uncommitted | `READ UNCOMMITTED` | Possible | Possible | Possible |
| Read Committed | `READ COMMITTED` | No | Possible | Possible |
| Repeatable Read | `REPEATABLE READ` | No | No | Possible |
| Serializable | `SERIALIZABLE` | No | No | No |

Default isolation level: `READ COMMITTED`.

### 13.3 Lock Model (`internal/txn/lock.go`)

- **Table-level locks**: `SHARE` (read) and `EXCLUSIVE` (write)
- **Row-level locks**: implemented as a lock map keyed by `(tableID, pageID, slotID)`
- Deadlock detection: timeout-based (if a lock isn't acquired within `LockTimeout` ms, the transaction is aborted)
- The lock manager is a global singleton within an OwlDB instance

---

## 14. Runtime REPL

### 14.1 Starting the REPL

```bash
# Interactive mode (default)
./owldb

# With a data directory
./owldb --datadir /var/owldb/data

# Run a script file
./owldb --file schema.oql

# TCP server mode (accepts connections like psql)
./owldb --server --port 5678

# In-memory mode (no disk writes)
./owldb --memory
```

### 14.2 REPL Behaviour

- Prompt: `owldb> ` (or `owldb(<dbname>)> ` when a database is selected)
- Multi-line: If the input doesn't end with `;`, the prompt changes to `   ...> ` and continues accumulating
- Statement execution: on `;` the accumulated input is sent to the query pipeline
- History: stored in `~/.owldb_history` (line-by-line, no external readline dependency; implement with raw terminal reads using `os.Stdin`)
- Ctrl+C clears the current input buffer; Ctrl+D exits
- Output: tabular format (see section 14.3)

### 14.3 Output Formatting (`internal/repl/printer.go`)

For SELECT results:
```
+---------+-------+-----------------------------+
| id      | name  | created_at                  |
+---------+-------+-----------------------------+
| 1       | Alice | 2024-01-15 09:30:00         |
| 2       | Bob   | 2024-01-16 11:45:22         |
+---------+-------+-----------------------------+
2 rows in set (0.003s)
```

For DML results:
```
INSERT OK — 1 row inserted (0.001s)
UPDATE OK — 3 rows affected (0.002s)
DELETE OK — 0 rows affected (0.001s)
```

For DDL:
```
CREATE TABLE OK
DROP DATABASE OK
```

For errors:
```
ERROR: table "users" does not exist [at line 1, col 15]
```

### 14.4 REPL Meta-Commands

In addition to OQL statements, the REPL accepts `\`-prefixed meta-commands:

| Command | Description |
|---|---|
| `\q` or `\quit` | Exit the REPL |
| `\c dbname` | Connect to (USE) a database |
| `\l` | List all databases |
| `\dt` | List all tables in current database |
| `\d tablename` | Describe a table |
| `\i filepath` | Execute a `.oql` script file |
| `\timing on/off` | Toggle query timing display |
| `\pager on/off` | Toggle paged output for large result sets |
| `\clear` | Clear the screen |
| `\history` | Show recent command history |
| `\version` | Print OwlDB version info |

---

## 15. Error Handling

### 15.1 Error Types (`internal/` various)

All errors implement the `OwlError` interface:

```go
type OwlError interface {
    error
    Code()    ErrorCode
    Line()    int
    Col()     int
    Detail()  string
}

type ErrorCode int

const (
    ErrSyntax            ErrorCode = 1001
    ErrUnknownTable      ErrorCode = 1002
    ErrUnknownColumn     ErrorCode = 1003
    ErrTypeMismatch      ErrorCode = 1004
    ErrConstraintViolation ErrorCode = 1005
    ErrDuplicateKey      ErrorCode = 1006
    ErrNullViolation     ErrorCode = 1007
    ErrCheckViolation    ErrorCode = 1008
    ErrForeignKeyViolation ErrorCode = 1009
    ErrPermissionDenied  ErrorCode = 1010
    ErrDatabaseNotFound  ErrorCode = 1011
    ErrTableNotFound     ErrorCode = 1012
    ErrIndexAlreadyExists ErrorCode = 1013
    ErrDivisionByZero    ErrorCode = 1014
    ErrDeadlock          ErrorCode = 1015
    ErrTransactionAborted ErrorCode = 1016
    ErrIO                ErrorCode = 2001
    ErrCorruptPage       ErrorCode = 2002
    ErrWALReplay         ErrorCode = 2003
    ErrInternal          ErrorCode = 9999
)
```

---

## 16. Constraints & Indexes

### 16.1 Constraint Types

| Constraint | Enforcement Point | Notes |
|---|---|---|
| `PRIMARY KEY` | B-Tree index, NOT NULL check | At most one per table; can be composite |
| `UNIQUE` | B-Tree index | Allows one NULL per column |
| `NOT NULL` | Executor on INSERT/UPDATE | Cheapest check |
| `CHECK(expr)` | Executor on INSERT/UPDATE | Expr evaluated per-row |
| `FOREIGN KEY` | Executor on INSERT/UPDATE/DELETE | Checks referenced table |
| `DEFAULT expr` | Executor on INSERT | Substituted when column is omitted |

### 16.2 Foreign Key Actions

```sql
ON DELETE CASCADE     -- delete child rows
ON DELETE SET NULL    -- set FK column to NULL
ON DELETE SET DEFAULT -- set FK column to its default
ON DELETE RESTRICT    -- error if child rows exist (default)
ON DELETE NO ACTION   -- same as RESTRICT, checked at commit

ON UPDATE CASCADE
ON UPDATE SET NULL
ON UPDATE SET DEFAULT
ON UPDATE RESTRICT
ON UPDATE NO ACTION
```

### 16.3 Index Types

- **Primary Index**: B-Tree, created automatically with `PRIMARY KEY`
- **Secondary Index**: B-Tree, created with `CREATE INDEX`
- **Unique Index**: B-Tree, created with `CREATE UNIQUE INDEX` or `UNIQUE` constraint

The query planner automatically uses indexes for:
- Equality filters on indexed columns: `WHERE col = val`
- Range filters on indexed columns: `WHERE col > val`
- Join conditions on indexed columns

---

## 17. Joins

### 17.1 Join Algorithms (`internal/executor/join.go`)

Two join strategies are implemented:

**Nested Loop Join** (default for small tables):
- For each row in the outer table, scan every row in the inner table
- O(n × m) — used when no index is available on the join key

**Index Nested Loop Join** (used when inner table has an index on the join key):
- For each row in the outer table, do a B-Tree lookup on the inner table
- O(n × log m) — significantly faster

The planner always checks for the index strategy first. No hash join or merge join in v1.

### 17.2 Join Planning

```go
type JoinPlan struct {
    Left      LogicalPlan
    Right     LogicalPlan
    JoinType  JoinType    // INNER, LEFT, RIGHT, FULL, CROSS
    Condition Expr        // ON condition
    Strategy  JoinStrategy // NESTED_LOOP | INDEX_NESTED_LOOP
}
```

---

## 18. Aggregations & Functions

### 18.1 Aggregate Execution (`internal/executor/aggregate.go`)

Steps:
1. Evaluate all non-aggregate expressions
2. For each `GROUP BY` key, maintain an accumulator map
3. Per row: update all aggregate accumulators in the relevant group
4. After all rows: emit one result row per group
5. Apply `HAVING` filter on the result rows

Accumulators:
```go
type Accumulator interface {
    Add(v types.Value)
    Result() types.Value
}

// Implementations: SumAcc, CountAcc, AvgAcc, MinAcc, MaxAcc, GroupConcatAcc
```

### 18.2 Scalar Function Registry

All scalar functions are registered in a global map:
```go
var ScalarFunctions = map[string]ScalarFunc{
    "upper":       upperFn,
    "lower":       lowerFn,
    "length":      lengthFn,
    // ... etc
}

type ScalarFunc func(args []types.Value) (types.Value, error)
```

---

## 19. Persistence & File Format

### 19.1 Data Directory Layout

```
<datadir>/
├── databases.owlcat    ← global catalog (list of databases)
└── <dbname>/
    ├── catalog.owlcat  ← table/index/user metadata
    ├── wal.log         ← write-ahead log
    └── tables/
        ├── <table>.heap
        ├── <table>_<col>.idx   ← B-Tree index
        └── ...
```

### 19.2 Catalog File Format

The catalog is itself stored as pages (same 4096-byte page layout). Page 0 is the catalog header. Subsequent pages store serialised catalog records using a custom binary encoding:

- All integers: little-endian
- Strings: `[uint32 length][bytes]`
- Arrays: `[uint32 count][...items]`

### 19.3 Row Serialisation (`internal/storage/serialiser.go`)

Each row is serialised as:
```
[null_bitmap: ceil(ncols/8) bytes][col1 bytes][col2 bytes]...
```

Per-column encoding:
- `INT`: 8 bytes little-endian int64
- `FLOAT`: 8 bytes IEEE 754
- `BOOL`: 1 byte
- `VARCHAR`/`TEXT`: uint32 length + UTF-8 bytes
- `BLOB`: uint32 length + bytes
- `DATE`/`DATETIME`/`TIMESTAMP`: 8 bytes int64 (Unix nanoseconds)
- `DECIMAL`: 2 bytes (precision, scale) + uint32 length + digit bytes as string
- `UUID`: 16 bytes raw
- `JSON`: uint32 length + UTF-8 bytes

---

## 20. Networking (Optional TCP Mode)

When started with `--server --port <port>`, OwlDB listens on a TCP socket. The wire protocol is deliberately simple (not the PostgreSQL wire protocol).

### 20.1 Wire Protocol

```
Client → Server:
  [2 bytes: message type][4 bytes: payload length][payload bytes]

Message types:
  0x01  QUERY    payload = UTF-8 OQL string
  0x02  AUTH     payload = [uint8 username_len][username][uint8 password_len][password]
  0x03  PING     payload = empty

Server → Client:
  [2 bytes: message type][4 bytes: payload length][payload bytes]

Message types:
  0x10  RESULT   payload = JSON-encoded ResultSet
  0x11  ERROR    payload = JSON-encoded OwlError
  0x12  AUTH_OK  payload = empty
  0x13  PONG     payload = empty
```

The `pkg/owldb/client.go` library wraps this protocol into a clean Go API:

```go
db, err := owldb.Connect("localhost:5678", "root", "secret")
rows, err := db.Query("SELECT * FROM users WHERE active = TRUE")
err = db.Exec("INSERT INTO users (name) VALUES ('Alice')")
db.Close()
```

---

## 21. Testing Strategy

### 21.1 Unit Tests

Every `internal/` package has a `*_test.go` file covering:
- Lexer: tokenisation of all token types, edge cases (empty input, illegal chars, unicode strings)
- Parser: valid and invalid OQL for all statement types
- Analyzer: type mismatches, unknown tables/columns, circular foreign keys
- Storage: page read/write, B-Tree insert/lookup/delete, WAL write/replay, buffer pool eviction
- Types: coercion rules, NULL propagation, DECIMAL arithmetic
- Executor: full query pipeline integration tests using in-memory storage

### 21.2 Integration Tests

Located in `testdata/`. Run with:
```bash
go test ./... -run Integration -v
```

Integration tests spin up an in-memory OwlDB instance, run the scripts in `testdata/`, and assert the results.

### 21.3 Test Utilities

```go
// internal/testutil/testutil.go
func NewTestDB() *storage.Engine          // in-memory engine
func MustExec(db, sql string)             // panics on error
func QueryRows(db, sql string) [][]Value  // returns all rows
```

---

## 22. Build & Run Instructions

```bash
# Clone and initialise
git clone https://github.com/hemish/owldb
cd owldb
go mod tidy

# Build
go build -o owldb ./cmd/owldb

# Run tests
go test ./...

# Start interactive REPL
./owldb --datadir ./data

# Run a script
./owldb --datadir ./data --file testdata/schema.oql

# Start TCP server
./owldb --datadir ./data --server --port 5678

# In-memory mode (resets on exit)
./owldb --memory
```

### 22.1 Flags

| Flag | Default | Description |
|---|---|---|
| `--datadir` | `./owldb_data` | Data directory path |
| `--memory` | false | In-memory mode, no disk writes |
| `--server` | false | Start TCP server instead of REPL |
| `--port` | `5678` | TCP port for server mode |
| `--file` | `` | Path to `.oql` script to execute |
| `--user` | `root` | Login username for REPL |
| `--password` | `` | Login password (prompted if not set) |
| `--pagesize` | `4096` | Storage page size in bytes |
| `--buffersize` | `256` | Buffer pool size in pages |
| `--loglevel` | `info` | Log level: debug, info, warn, error |
| `--logfile` | stderr | Log output file path |

---

## 23. Implementation Phases

Build OwlDB in the following order. Each phase must be fully working (tests passing) before moving to the next.

### Phase 1 — Foundation
- `internal/types/`: all data types, `Value` struct, coercion rules
- `internal/lexer/`: full tokeniser, all OQL tokens
- `internal/parser/`: full recursive-descent parser, all AST nodes

### Phase 2 — Storage Core
- `internal/storage/page.go`: page struct, header, read/write
- `internal/storage/serialiser.go`: row encode/decode for all types
- `internal/storage/heap.go`: heap file, insert row, scan rows, delete (tombstone)
- `internal/storage/catalog.go`: in-memory catalog, load/save to disk

### Phase 3 — Index & Buffer
- `internal/storage/btree.go`: B-Tree insert, lookup, range scan, delete
- `internal/storage/buffer.go`: LRU buffer pool
- `internal/storage/wal.go`: WAL write, checkpoint, replay

### Phase 4 — Query Engine (no transactions)
- `internal/analyzer/`: semantic validation
- `internal/planner/`: AST → LogicalPlan
- `internal/executor/`: sequential scan, index scan, filter, project
- Wire everything together: Lexer → Parser → Analyzer → Planner → Executor
- Support: SELECT (no joins), INSERT, UPDATE, DELETE, basic WHERE

### Phase 5 — DDL
- Full CREATE/DROP/ALTER TABLE
- CREATE/DROP INDEX
- CREATE/DROP DATABASE
- TRUNCATE

### Phase 6 — Joins & Aggregations
- `internal/executor/join.go`: nested loop, index nested loop
- `internal/executor/aggregate.go`: GROUP BY, HAVING, all aggregate functions
- All scalar functions
- Subqueries

### Phase 7 — Transactions & Locking
- `internal/txn/txn.go`: transaction manager
- `internal/txn/lock.go`: table-level + row-level locks
- BEGIN/COMMIT/ROLLBACK/SAVEPOINT
- Isolation levels

### Phase 8 — DCL & Auth
- `internal/auth/auth.go`: user store, privilege model
- GRANT/REVOKE
- Auth in REPL

### Phase 9 — REPL & Polish
- `internal/repl/`: full REPL loop, `\`-commands, history, formatted printer
- `cmd/owldb/main.go`: CLI flags, server mode
- `pkg/owldb/client.go`: public library API
- TCP server wire protocol

### Phase 10 — Advanced DML & Final Testing
- UPSERT
- MERGE
- UNION / INTERSECT / EXCEPT
- All integration tests green
- README and sample scripts

---

## 24. Coding Rules for Claude Code

These rules are non-negotiable and must be followed throughout the entire implementation.

### 24.1 Language & Dependencies

- Go version: **1.22 or later**
- The only allowed external packages are:
  - `golang.org/x/crypto` — for password hashing (bcrypt)
  - `golang.org/x/term` — for raw terminal mode in the REPL (for history/line editing without readline)
  - No other third-party packages. No ORMs, no query builder libraries, no existing DB engines.
- All other functionality must be written by hand in Go.

### 24.2 Code Style

- `gofmt`-formatted at all times
- All exported types and functions must have Go doc comments
- No `panic()` in library code — return errors instead
- Errors must use `fmt.Errorf("context: %w", err)` wrapping
- No global mutable state except the registered scalar function map and the lock manager singleton
- All concurrent code must use `sync.Mutex` or channels explicitly; no data races (run `go test -race ./...`)

### 24.3 File Naming

- One primary type per file (e.g. `btree.go` contains the `BTree` type)
- Test files mirror source files: `btree_test.go`
- Constants go in the same file as the type they relate to

### 24.4 No Placeholder Code

- Do not write stub functions that return `nil, nil` or `TODO` comments
- Every function that is written must be fully implemented
- If a feature is not yet in scope for the current phase, do not create the file at all

### 24.5 Error Messages

- All error messages must be lowercase and not end with a period (Go convention)
- Include the table/column name in error messages wherever relevant
- Include the line and column number for all syntax/semantic errors

### 24.6 Test Coverage

- Every exported function in `internal/` must have at least one test
- Every error path must have a test case that triggers it
- Run `go test ./...` before considering any phase complete

### 24.7 Constants & Magic Numbers

- All magic numbers (page size, B-Tree order, lock timeout, WAL magic bytes, etc.) must be named constants in the relevant package
- Do not hardcode numbers inline in logic

### 24.8 Commits

- After each phase is complete and all tests pass, create a single clean commit with message: `phase N: <description>`
- Do not mix phases in a single commit

---

*End of CLAUDE.md — OwlDB Project Specification*
*Author: Hemish Pancholi / KodamaMinds*
*Version: 1.0.0-draft*
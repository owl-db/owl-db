# OwlDB

OwlDB is a hand-built, SQL-inspired relational database engine written entirely in Go. It has its own query language (OQL — OwlDB Query Language), its own storage layer (heap files, B-Tree indexes, WAL), and an interactive REPL. No existing database engine is wrapped or embedded; every component is implemented from scratch.

---

## Quick Start

### Build

```bash
git clone https://github.com/hemish/owldb
cd owldb
go mod tidy
go build -o owldb ./cmd/owldb
```

### Run the REPL

```bash
./owldb --datadir ./data
```

```
OwlDB 1.0.0
Type 'help;' or '\version' for information.

owldb> CREATE DATABASE mydb;
CREATE DATABASE OK
owldb> USE mydb;
OK
owldb(mydb)> CREATE TABLE users (id INT PRIMARY KEY AUTOINCR, name VARCHAR(100) NOT NULL);
CREATE TABLE OK
owldb(mydb)> INSERT INTO users (name) VALUES ('Alice'), ('Bob');
INSERT OK — 2 rows inserted (0.001s)
owldb(mydb)> SELECT * FROM users;
+----+-------+
| id | name  |
+----+-------+
| 1  | Alice |
| 2  | Bob   |
+----+-------+
2 rows in set (0.000s)
owldb(mydb)> \q
```

### Run a Script

```bash
./owldb --datadir ./data --file testdata/schema.oql
```

### TCP Server Mode

```bash
./owldb --datadir ./data --server --port 5678
```

### In-Memory Mode (no disk writes)

```bash
./owldb --memory
```

---

## CLI Flags

| Flag | Default | Description |
|---|---|---|
| `--datadir` | `./owldb_data` | Data directory path |
| `--memory` | `false` | In-memory mode, no disk writes |
| `--server` | `false` | Start TCP server instead of REPL |
| `--port` | `5678` | TCP port for server mode |
| `--file` | `` | Path to `.oql` script to execute |
| `--user` | `root` | Login username |
| `--password` | `` | Login password (prompted if not set) |
| `--pagesize` | `4096` | Storage page size in bytes |
| `--buffersize` | `256` | Buffer pool size in pages |
| `--loglevel` | `info` | Log level: `debug`, `info`, `warn`, `error` |
| `--logfile` | stderr | Log output file path |

---

## OQL Syntax Overview

OQL is a case-insensitive SQL-flavoured query language. Statements end with `;`.

### DDL

```sql
CREATE DATABASE dbname;
USE dbname;
CREATE TABLE t (id INT PRIMARY KEY AUTOINCR, name VARCHAR(100) NOT NULL);
ALTER TABLE t ADD COLUMN score FLOAT DEFAULT 0.0;
DROP TABLE t;
CREATE INDEX idx_name ON t (name);
```

### DML

```sql
INSERT INTO t (name) VALUES ('Alice');
UPDATE t SET name = 'Bob' WHERE id = 1;
DELETE FROM t WHERE id = 2;
UPSERT INTO t (id, name) VALUES (1, 'Alice') ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name;
```

### DQL

```sql
SELECT * FROM t WHERE name LIKE 'A%';
SELECT t.name, COUNT(*) FROM t GROUP BY t.name HAVING COUNT(*) > 1;
SELECT * FROM a LEFT JOIN b ON a.id = b.a_id ORDER BY a.id DESC LIMIT 10 OFFSET 5;
SELECT * FROM t WHERE id IN (SELECT id FROM other WHERE active = TRUE);
```

### TCL

```sql
BEGIN;
-- ... statements ...
COMMIT;
ROLLBACK;
SAVEPOINT sp1;
ROLLBACK TO sp1;
```

### DCL

```sql
CREATE USER alice WITH PASSWORD 'secret';
GRANT SELECT, INSERT ON users TO alice;
REVOKE INSERT ON users FROM alice;
```

### REPL Meta-Commands

| Command | Description |
|---|---|
| `\q` | Exit |
| `\c dbname` | Connect to a database |
| `\l` | List databases |
| `\dt` | List tables |
| `\d tablename` | Describe a table |
| `\indexes` | Show indexes |
| `\i filepath` | Execute a script file |
| `\timing on/off` | Toggle query timing |
| `\history` | Show command history |
| `\version` | Print version |

For the full language specification and architecture documentation, see [CLAUDE.md](CLAUDE.md).

---

## Running Tests

```bash
go test ./...
go test -race ./...
```

---

## License

MIT — see [LICENSE](LICENSE) for details.

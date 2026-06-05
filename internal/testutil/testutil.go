// Package testutil provides helpers for OwlDB integration tests.
package testutil

import (
	"testing"

	"github.com/hemish/owldb/internal/analyzer"
	"github.com/hemish/owldb/internal/executor"
	"github.com/hemish/owldb/internal/lexer"
	"github.com/hemish/owldb/internal/parser"
	"github.com/hemish/owldb/internal/planner"
	"github.com/hemish/owldb/internal/storage"
	"github.com/hemish/owldb/internal/types"
)

// DB is a test database wrapping the full query pipeline.
type DB struct {
	engine   storage.StorageEngine
	exec     *executor.Executor
	analyzer *analyzer.Analyzer
	planner  *planner.Planner
}

// NewTestDB creates an in-memory OwlDB instance for testing.
func NewTestDB() *DB {
	engine := storage.NewMemEngine()
	cat := engine.GetCatalog()
	return &DB{
		engine:   engine,
		exec:     executor.New(engine),
		analyzer: analyzer.New(cat, ""),
		planner:  planner.New(cat, ""),
	}
}

// Exec runs an OQL statement and panics on error.
func (db *DB) MustExec(t testing.TB, oql string) {
	t.Helper()
	if err := db.exec_(oql); err != nil {
		t.Fatalf("MustExec(%q): %v", oql, err)
	}
}

// QueryRows runs an OQL SELECT and returns all rows as [][]Value.
func (db *DB) QueryRows(t testing.TB, oql string) [][]types.Value {
	t.Helper()
	lx := lexer.New(oql)
	tokens := lx.Tokenise()
	p := parser.New(tokens)
	stmts, err := p.ParseAll()
	if err != nil {
		t.Fatalf("parse(%q): %v", oql, err)
	}
	if len(stmts) != 1 {
		t.Fatalf("QueryRows expects exactly one statement, got %d", len(stmts))
	}
	if err := db.analyzer.Analyse(stmts[0]); err != nil {
		t.Fatalf("analyse(%q): %v", oql, err)
	}
	plan, err := db.planner.Plan(stmts[0])
	if err != nil {
		t.Fatalf("plan(%q): %v", oql, err)
	}
	rs, err := db.exec.Execute(plan)
	if err != nil {
		t.Fatalf("execute(%q): %v", oql, err)
	}
	db.syncDB()
	return rs.Rows
}

func (db *DB) exec_(oql string) error {
	lx := lexer.New(oql)
	tokens := lx.Tokenise()
	p := parser.New(tokens)
	stmts, err := p.ParseAll()
	if err != nil {
		return err
	}
	for _, stmt := range stmts {
		if err := db.analyzer.Analyse(stmt); err != nil {
			return err
		}
		plan, err := db.planner.Plan(stmt)
		if err != nil {
			return err
		}
		if _, err := db.exec.Execute(plan); err != nil {
			return err
		}
		db.syncDB()
	}
	return nil
}

func (db *DB) syncDB() {
	d := db.exec.GetDatabase()
	db.analyzer.SetDatabase(d)
	db.planner.SetDatabase(d)
}

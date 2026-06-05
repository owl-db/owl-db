package planner

import (
	"testing"

	"github.com/hemish/owldb/internal/lexer"
	"github.com/hemish/owldb/internal/parser"
	"github.com/hemish/owldb/internal/storage"
	"github.com/hemish/owldb/internal/types"
)

func newTestPlanner() *Planner {
	cat := storage.NewCatalog("")
	_ = cat.CreateDatabase("db")
	_ = cat.CreateTable("db", &storage.TableDef{
		Name: "users",
		Columns: []storage.ColumnDef{
			{Name: "id", TypeSpec: storage.DataTypeSpec{Type: types.TypeInt}},
			{Name: "name", TypeSpec: storage.DataTypeSpec{Type: types.TypeVarchar}},
		},
	})
	return New(cat, "db")
}

func parseStmt(t *testing.T, sql string) parser.Statement {
	t.Helper()
	toks := lexer.New(sql).Tokenise()
	stmt, err := parser.New(toks).Parse()
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return stmt
}

func TestPlanSelect(t *testing.T) {
	p := newTestPlanner()
	stmt := parseStmt(t, "SELECT id, name FROM users WHERE id > 0;")
	plan, err := p.Plan(stmt)
	if err != nil {
		t.Fatal(err)
	}
	// Expect: ProjectPlan → FilterPlan → SeqScanPlan
	proj, ok := plan.(*ProjectPlan)
	if !ok {
		t.Fatalf("expected ProjectPlan, got %T", plan)
	}
	filter, ok := proj.Input.(*FilterPlan)
	if !ok {
		t.Fatalf("expected FilterPlan, got %T", proj.Input)
	}
	_, ok = filter.Input.(*SeqScanPlan)
	if !ok {
		t.Fatalf("expected SeqScanPlan, got %T", filter.Input)
	}
}

func TestPlanSelectOrderByLimit(t *testing.T) {
	p := newTestPlanner()
	stmt := parseStmt(t, "SELECT * FROM users ORDER BY id DESC LIMIT 10 OFFSET 5;")
	plan, err := p.Plan(stmt)
	if err != nil {
		t.Fatal(err)
	}
	limit, ok := plan.(*LimitPlan)
	if !ok {
		t.Fatalf("expected LimitPlan, got %T", plan)
	}
	_, ok = limit.Input.(*SortPlan)
	if !ok {
		t.Fatalf("expected SortPlan under LimitPlan, got %T", limit.Input)
	}
}

func TestPlanSelectAggregate(t *testing.T) {
	p := newTestPlanner()
	stmt := parseStmt(t, "SELECT COUNT(*) FROM users;")
	plan, err := p.Plan(stmt)
	if err != nil {
		t.Fatal(err)
	}
	_, ok := plan.(*AggregatePlan)
	if !ok {
		t.Fatalf("expected AggregatePlan, got %T", plan)
	}
}

func TestPlanInsert(t *testing.T) {
	p := newTestPlanner()
	stmt := parseStmt(t, "INSERT INTO users (id, name) VALUES (1, 'Alice');")
	plan, err := p.Plan(stmt)
	if err != nil {
		t.Fatal(err)
	}
	ins, ok := plan.(*InsertPlan)
	if !ok {
		t.Fatalf("expected InsertPlan, got %T", plan)
	}
	if ins.Table != "users" {
		t.Fatalf("expected table=users, got %q", ins.Table)
	}
}

func TestPlanUpdate(t *testing.T) {
	p := newTestPlanner()
	stmt := parseStmt(t, "UPDATE users SET name = 'Bob' WHERE id = 1;")
	plan, err := p.Plan(stmt)
	if err != nil {
		t.Fatal(err)
	}
	upd, ok := plan.(*UpdatePlan)
	if !ok {
		t.Fatalf("expected UpdatePlan, got %T", plan)
	}
	_, ok = upd.Input.(*FilterPlan)
	if !ok {
		t.Fatalf("expected FilterPlan under UpdatePlan, got %T", upd.Input)
	}
}

func TestPlanDelete(t *testing.T) {
	p := newTestPlanner()
	stmt := parseStmt(t, "DELETE FROM users WHERE id = 1;")
	plan, err := p.Plan(stmt)
	if err != nil {
		t.Fatal(err)
	}
	del, ok := plan.(*DeletePlan)
	if !ok {
		t.Fatalf("expected DeletePlan, got %T", plan)
	}
	_, ok = del.Input.(*FilterPlan)
	if !ok {
		t.Fatalf("expected FilterPlan under DeletePlan, got %T", del.Input)
	}
}

func TestPlanDDL(t *testing.T) {
	p := newTestPlanner()
	stmt := parseStmt(t, "CREATE TABLE foo (id INT);")
	plan, err := p.Plan(stmt)
	if err != nil {
		t.Fatal(err)
	}
	_, ok := plan.(*DDLPlan)
	if !ok {
		t.Fatalf("expected DDLPlan, got %T", plan)
	}
}

func TestPlanUtility(t *testing.T) {
	p := newTestPlanner()
	stmt := parseStmt(t, "SHOW TABLES;")
	plan, err := p.Plan(stmt)
	if err != nil {
		t.Fatal(err)
	}
	_, ok := plan.(*UtilityPlan)
	if !ok {
		t.Fatalf("expected UtilityPlan, got %T", plan)
	}
}

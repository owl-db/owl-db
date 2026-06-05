package auth

import (
	"testing"

	"github.com/hemish/owldb/internal/storage"
)

func newTestStore() *UserStore {
	cat := storage.NewCatalog("")
	_ = cat.CreateDatabase("_users")
	return NewUserStore(cat, "_users")
}

func TestCreateAndAuthenticate(t *testing.T) {
	us := newTestStore()

	if err := us.CreateUser("alice", "secret"); err != nil {
		t.Fatal(err)
	}

	ud, err := us.Authenticate("alice", "secret")
	if err != nil {
		t.Fatalf("authenticate failed: %v", err)
	}
	if ud.Username != "alice" {
		t.Fatalf("expected alice, got %s", ud.Username)
	}
}

func TestAuthenticateWrongPassword(t *testing.T) {
	us := newTestStore()
	_ = us.CreateUser("bob", "correct")

	_, err := us.Authenticate("bob", "wrong")
	if err == nil {
		t.Fatal("expected error for wrong password")
	}
}

func TestAuthenticateUnknownUser(t *testing.T) {
	us := newTestStore()

	_, err := us.Authenticate("nobody", "pass")
	if err == nil {
		t.Fatal("expected error for unknown user")
	}
}

func TestDuplicateUserCreate(t *testing.T) {
	us := newTestStore()
	_ = us.CreateUser("carol", "pass")

	if err := us.CreateUser("carol", "other"); err == nil {
		t.Fatal("expected error for duplicate user")
	}
}

func TestGrantAndCheckPrivilege(t *testing.T) {
	us := newTestStore()
	_ = us.CreateUser("dave", "pass")

	if err := us.Grant("dave", "orders", []Privilege{PrivSelect, PrivInsert}, false); err != nil {
		t.Fatal(err)
	}

	if err := us.CheckPrivilege("dave", "orders", PrivSelect); err != nil {
		t.Fatal(err)
	}
	if err := us.CheckPrivilege("dave", "orders", PrivInsert); err != nil {
		t.Fatal(err)
	}
	if err := us.CheckPrivilege("dave", "orders", PrivDelete); err == nil {
		t.Fatal("expected permission denied for DELETE")
	}
}

func TestGrantAll(t *testing.T) {
	us := newTestStore()
	_ = us.CreateUser("eve", "pass")

	if err := us.Grant("eve", "products", []Privilege{PrivAll}, false); err != nil {
		t.Fatal(err)
	}
	if err := us.CheckPrivilege("eve", "products", PrivDelete); err != nil {
		t.Fatal(err)
	}
	if err := us.CheckPrivilege("eve", "products", PrivUpdate); err != nil {
		t.Fatal(err)
	}
}

func TestRevoke(t *testing.T) {
	us := newTestStore()
	_ = us.CreateUser("frank", "pass")
	_ = us.Grant("frank", "users", []Privilege{PrivSelect, PrivInsert}, false)

	if err := us.Revoke("frank", "users", []Privilege{PrivInsert}); err != nil {
		t.Fatal(err)
	}

	if err := us.CheckPrivilege("frank", "users", PrivSelect); err != nil {
		t.Fatal(err)
	}
	if err := us.CheckPrivilege("frank", "users", PrivInsert); err == nil {
		t.Fatal("expected permission denied after revoke")
	}
}

func TestRevokeAll(t *testing.T) {
	us := newTestStore()
	_ = us.CreateUser("grace", "pass")
	_ = us.Grant("grace", "logs", []Privilege{PrivSelect, PrivDelete}, false)

	if err := us.Revoke("grace", "logs", []Privilege{PrivAll}); err != nil {
		t.Fatal(err)
	}
	if err := us.CheckPrivilege("grace", "logs", PrivSelect); err == nil {
		t.Fatal("expected permission denied after revoke all")
	}
}

func TestUpdatePassword(t *testing.T) {
	us := newTestStore()
	_ = us.CreateUser("henry", "oldpass")

	if err := us.UpdatePassword("henry", "newpass"); err != nil {
		t.Fatal(err)
	}

	if _, err := us.Authenticate("henry", "oldpass"); err == nil {
		t.Fatal("old password should fail")
	}
	if _, err := us.Authenticate("henry", "newpass"); err != nil {
		t.Fatalf("new password should work: %v", err)
	}
}

func TestDropUser(t *testing.T) {
	us := newTestStore()
	_ = us.CreateUser("ivan", "pass")

	if err := us.DropUser("ivan"); err != nil {
		t.Fatal(err)
	}
	if _, err := us.Authenticate("ivan", "pass"); err == nil {
		t.Fatal("expected error after user drop")
	}
}

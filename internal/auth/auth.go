// Package auth manages users and privileges for OwlDB.
package auth

import (
	"fmt"
	"strings"
	"sync"

	oerr "github.com/hemish/owldb/internal/errors"
	"github.com/hemish/owldb/internal/storage"
	"golang.org/x/crypto/bcrypt"
)

// Privilege represents a database operation privilege.
type Privilege string

const (
	PrivSelect Privilege = "SELECT"
	PrivInsert Privilege = "INSERT"
	PrivUpdate Privilege = "UPDATE"
	PrivDelete Privilege = "DELETE"
	PrivCreate Privilege = "CREATE"
	PrivDrop   Privilege = "DROP"
	PrivAll    Privilege = "ALL"
)

// ParsePrivilege converts a string to a Privilege.
func ParsePrivilege(s string) (Privilege, bool) {
	switch strings.ToUpper(s) {
	case "SELECT":
		return PrivSelect, true
	case "INSERT":
		return PrivInsert, true
	case "UPDATE":
		return PrivUpdate, true
	case "DELETE":
		return PrivDelete, true
	case "CREATE":
		return PrivCreate, true
	case "DROP":
		return PrivDrop, true
	case "ALL":
		return PrivAll, true
	}
	return "", false
}

// UserStore manages users backed by the catalog.
// Users are stored in a reserved internal database called "_users".
type UserStore struct {
	mu      sync.RWMutex
	catalog *storage.Catalog
	userDB  string // database where users are stored
}

// NewUserStore creates a UserStore. userDB is the catalog database name used for user storage.
func NewUserStore(cat *storage.Catalog, userDB string) *UserStore {
	return &UserStore{catalog: cat, userDB: userDB}
}

// CreateUser creates a new user with a bcrypt-hashed password.
func (us *UserStore) CreateUser(name, password string) error {
	us.mu.Lock()
	defer us.mu.Unlock()
	if u, _ := us.catalog.GetUser(name); u != nil {
		return oerr.New(oerr.ErrConstraintViolation, 0, 0,
			fmt.Sprintf("user %q already exists", name), "")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return oerr.Wrap(err, "hash password")
	}
	u := &storage.UserRecord{
		Username:     name,
		PasswordHash: hash,
		Privileges:   make(map[string][]string),
		GrantOption:  make(map[string][]string),
	}
	return us.catalog.AddUser(us.userDB, u)
}

// Authenticate verifies credentials and returns the UserRecord on success.
func (us *UserStore) Authenticate(name, password string) (*storage.UserRecord, error) {
	us.mu.RLock()
	defer us.mu.RUnlock()
	ud, _ := us.catalog.GetUser(name)
	if ud == nil {
		return nil, oerr.New(oerr.ErrPermissionDenied, 0, 0,
			fmt.Sprintf("user %q not found", name), "")
	}
	if err := bcrypt.CompareHashAndPassword(ud.PasswordHash, []byte(password)); err != nil {
		return nil, oerr.New(oerr.ErrPermissionDenied, 0, 0, "invalid password", "")
	}
	return ud, nil
}

// Grant gives a user privileges on an object.
func (us *UserStore) Grant(grantee, object string, privs []Privilege, withGrant bool) error {
	us.mu.Lock()
	defer us.mu.Unlock()
	ud, _ := us.catalog.GetUser(grantee)
	if ud == nil {
		return oerr.New(oerr.ErrPermissionDenied, 0, 0,
			fmt.Sprintf("user %q not found", grantee), "")
	}
	existing := make(map[string]bool)
	for _, p := range ud.Privileges[object] {
		existing[p] = true
	}
	for _, p := range privs {
		s := string(p)
		if !existing[s] {
			ud.Privileges[object] = append(ud.Privileges[object], s)
		}
	}
	if withGrant {
		ud.GrantOption[object] = append(ud.GrantOption[object], "GRANT")
	}
	return us.catalog.UpdateUser(ud)
}

// Revoke removes privileges from a user on an object.
func (us *UserStore) Revoke(grantee, object string, privs []Privilege) error {
	us.mu.Lock()
	defer us.mu.Unlock()
	ud, _ := us.catalog.GetUser(grantee)
	if ud == nil {
		return oerr.New(oerr.ErrPermissionDenied, 0, 0,
			fmt.Sprintf("user %q not found", grantee), "")
	}
	for _, p := range privs {
		if p == PrivAll {
			ud.Privileges[object] = nil
			delete(ud.GrantOption, object)
			return us.catalog.UpdateUser(ud)
		}
	}
	remove := make(map[string]bool)
	for _, p := range privs {
		remove[string(p)] = true
	}
	var remaining []string
	for _, p := range ud.Privileges[object] {
		if !remove[p] {
			remaining = append(remaining, p)
		}
	}
	ud.Privileges[object] = remaining
	return us.catalog.UpdateUser(ud)
}

// CheckPrivilege verifies that user has the given privilege on object.
func (us *UserStore) CheckPrivilege(username, object string, priv Privilege) error {
	us.mu.RLock()
	defer us.mu.RUnlock()
	ud, _ := us.catalog.GetUser(username)
	if ud == nil {
		return oerr.New(oerr.ErrPermissionDenied, 0, 0,
			fmt.Sprintf("user %q not found", username), "")
	}
	for _, p := range ud.Privileges[object] {
		if Privilege(p) == PrivAll || Privilege(p) == priv {
			return nil
		}
	}
	return oerr.New(oerr.ErrPermissionDenied, 0, 0,
		fmt.Sprintf("user %q does not have %s privilege on %q", username, priv, object), "")
}

// DropUser removes a user.
func (us *UserStore) DropUser(name string) error {
	us.mu.Lock()
	defer us.mu.Unlock()
	return us.catalog.RemoveUser(name)
}

// UpdatePassword changes a user's password.
func (us *UserStore) UpdatePassword(name, newPassword string) error {
	us.mu.Lock()
	defer us.mu.Unlock()
	ud, _ := us.catalog.GetUser(name)
	if ud == nil {
		return oerr.New(oerr.ErrPermissionDenied, 0, 0,
			fmt.Sprintf("user %q not found", name), "")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return oerr.Wrap(err, "hash password")
	}
	ud.PasswordHash = hash
	return us.catalog.UpdateUser(ud)
}

// Package txn manages transactions and row/table-level locking.
package txn

import (
	"fmt"
	"sync"
	"time"

	oerr "github.com/hemish/owldb/internal/errors"
)

// LockTimeout is the maximum time to wait for a lock before detecting a deadlock.
const LockTimeout = 5000 * time.Millisecond

// LockMode indicates the type of lock requested.
type LockMode int

const (
	// LockShare allows concurrent reads.
	LockShare LockMode = iota
	// LockExclusive prevents all other access.
	LockExclusive
)

// LockKey uniquely identifies a row in the storage engine.
type LockKey struct {
	TableID string
	PageID  uint32
	SlotID  uint16
}

// tableLockEntry holds the state for a single table lock.
type tableLockEntry struct {
	mode    LockMode
	holders map[uint64]bool // txn IDs holding the lock
}

// rowLockEntry holds the state for a single row lock.
type rowLockEntry struct {
	mode    LockMode
	holders map[uint64]bool
}

// LockManager manages table-level and row-level locks for all active transactions.
// It is a process-wide singleton.
type LockManager struct {
	mu          sync.Mutex
	tableLocks  map[string]*tableLockEntry
	rowLocks    map[LockKey]*rowLockEntry
}

// NewLockManager creates a LockManager.
func NewLockManager() *LockManager {
	return &LockManager{
		tableLocks: make(map[string]*tableLockEntry),
		rowLocks:   make(map[LockKey]*rowLockEntry),
	}
}

// AcquireTableLock tries to acquire a table-level lock for txnID.
// It blocks until the lock is acquired or LockTimeout expires.
func (lm *LockManager) AcquireTableLock(txnID uint64, table string, mode LockMode) error {
	deadline := time.Now().Add(LockTimeout)
	for {
		lm.mu.Lock()
		entry, ok := lm.tableLocks[table]
		if !ok {
			lm.tableLocks[table] = &tableLockEntry{
				mode:    mode,
				holders: map[uint64]bool{txnID: true},
			}
			lm.mu.Unlock()
			return nil
		}
		// If we already hold the lock at the requested or higher mode, succeed.
		if entry.holders[txnID] {
			if mode == LockShare || entry.mode == LockExclusive {
				lm.mu.Unlock()
				return nil
			}
			// Upgrade to exclusive if only we hold it.
			if len(entry.holders) == 1 {
				entry.mode = LockExclusive
				lm.mu.Unlock()
				return nil
			}
		}
		// Compatible: multiple holders share-mode → grant share.
		if mode == LockShare && entry.mode == LockShare {
			entry.holders[txnID] = true
			lm.mu.Unlock()
			return nil
		}
		lm.mu.Unlock()

		if time.Now().After(deadline) {
			return oerr.New(oerr.ErrDeadlock, 0, 0,
				fmt.Sprintf("deadlock detected waiting for table lock on %q", table), "")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// AcquireRowLock tries to acquire a row-level lock.
func (lm *LockManager) AcquireRowLock(txnID uint64, key LockKey, mode LockMode) error {
	deadline := time.Now().Add(LockTimeout)
	for {
		lm.mu.Lock()
		entry, ok := lm.rowLocks[key]
		if !ok {
			lm.rowLocks[key] = &rowLockEntry{
				mode:    mode,
				holders: map[uint64]bool{txnID: true},
			}
			lm.mu.Unlock()
			return nil
		}
		if entry.holders[txnID] {
			if mode == LockShare || entry.mode == LockExclusive {
				lm.mu.Unlock()
				return nil
			}
			if len(entry.holders) == 1 {
				entry.mode = LockExclusive
				lm.mu.Unlock()
				return nil
			}
		}
		if mode == LockShare && entry.mode == LockShare {
			entry.holders[txnID] = true
			lm.mu.Unlock()
			return nil
		}
		lm.mu.Unlock()

		if time.Now().After(deadline) {
			return oerr.New(oerr.ErrDeadlock, 0, 0,
				fmt.Sprintf("deadlock detected waiting for row lock %v", key), "")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// ReleaseAll releases all locks held by txnID.
func (lm *LockManager) ReleaseAll(txnID uint64) {
	lm.mu.Lock()
	defer lm.mu.Unlock()

	for table, entry := range lm.tableLocks {
		delete(entry.holders, txnID)
		if len(entry.holders) == 0 {
			delete(lm.tableLocks, table)
		}
	}
	for key, entry := range lm.rowLocks {
		delete(entry.holders, txnID)
		if len(entry.holders) == 0 {
			delete(lm.rowLocks, key)
		}
	}
}

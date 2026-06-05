package txn

import (
	"fmt"
	"sync"

	oerr "github.com/hemish/owldb/internal/errors"
)

// IsolationLevel specifies the transaction isolation level.
type IsolationLevel int

const (
	// ReadUncommitted allows dirty reads.
	ReadUncommitted IsolationLevel = iota
	// ReadCommitted (default) prevents dirty reads.
	ReadCommitted
	// RepeatableRead prevents non-repeatable reads.
	RepeatableRead
	// Serializable prevents phantom reads.
	Serializable
)

// TxnState is the lifecycle state of a transaction.
type TxnState int

const (
	TxnActive TxnState = iota
	TxnCommitted
	TxnAborted
)

// Transaction represents an active database transaction.
type Transaction struct {
	ID         uint64
	Isolation  IsolationLevel
	State      TxnState
	Savepoints map[string]uint64 // name → LSN at savepoint
}

// TxnManager manages active transactions.
type TxnManager struct {
	mu      sync.Mutex
	txns    map[uint64]*Transaction
	nextID  uint64
	lockMgr *LockManager
}

// NewTxnManager creates a TxnManager with a shared LockManager.
func NewTxnManager(lockMgr *LockManager) *TxnManager {
	return &TxnManager{
		txns:    make(map[uint64]*Transaction),
		nextID:  1,
		lockMgr: lockMgr,
	}
}

// Begin starts a new transaction.
func (tm *TxnManager) Begin(isolation IsolationLevel) (*Transaction, error) {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	id := tm.nextID
	tm.nextID++
	txn := &Transaction{
		ID:         id,
		Isolation:  isolation,
		State:      TxnActive,
		Savepoints: make(map[string]uint64),
	}
	tm.txns[id] = txn
	return txn, nil
}

// Commit commits the transaction and releases all its locks.
func (tm *TxnManager) Commit(txn *Transaction) error {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	if txn.State != TxnActive {
		return oerr.New(oerr.ErrTransactionAborted, 0, 0,
			fmt.Sprintf("transaction %d is not active", txn.ID), "")
	}
	txn.State = TxnCommitted
	tm.lockMgr.ReleaseAll(txn.ID)
	delete(tm.txns, txn.ID)
	return nil
}

// Rollback aborts the transaction and releases all its locks.
func (tm *TxnManager) Rollback(txn *Transaction) error {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	if txn.State != TxnActive {
		return nil // already done
	}
	txn.State = TxnAborted
	tm.lockMgr.ReleaseAll(txn.ID)
	delete(tm.txns, txn.ID)
	return nil
}

// Savepoint records a named savepoint in the transaction.
func (tm *TxnManager) Savepoint(txn *Transaction, name string) error {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	if txn.State != TxnActive {
		return oerr.New(oerr.ErrTransactionAborted, 0, 0,
			fmt.Sprintf("transaction %d is not active", txn.ID), "")
	}
	// Store the current "position" (simplified: just record the name).
	txn.Savepoints[name] = txn.ID // LSN would come from WAL; use txn ID as placeholder
	return nil
}

// RollbackTo rolls the transaction back to a savepoint.
// In this implementation it is a partial rollback marker; full undo requires WAL.
func (tm *TxnManager) RollbackTo(txn *Transaction, name string) error {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	if txn.State != TxnActive {
		return oerr.New(oerr.ErrTransactionAborted, 0, 0,
			fmt.Sprintf("transaction %d is not active", txn.ID), "")
	}
	if _, ok := txn.Savepoints[name]; !ok {
		return oerr.New(oerr.ErrSyntax, 0, 0,
			fmt.Sprintf("savepoint %q not found", name), "")
	}
	return nil
}

// Release removes a named savepoint without rolling back.
func (tm *TxnManager) Release(txn *Transaction, name string) error {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	if _, ok := txn.Savepoints[name]; !ok {
		return oerr.New(oerr.ErrSyntax, 0, 0,
			fmt.Sprintf("savepoint %q not found", name), "")
	}
	delete(txn.Savepoints, name)
	return nil
}

// GetTransaction returns the active transaction by ID.
func (tm *TxnManager) GetTransaction(id uint64) (*Transaction, bool) {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	t, ok := tm.txns[id]
	return t, ok
}

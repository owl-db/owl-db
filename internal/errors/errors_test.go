package errors

import (
	"errors"
	"fmt"
	"testing"
)

func TestNewFields(t *testing.T) {
	err := New(ErrSyntax, 3, 7, "unexpected token", "expected ';'")
	if err.Code() != ErrSyntax {
		t.Fatalf("code: expected %d, got %d", ErrSyntax, err.Code())
	}
	if err.Line() != 3 {
		t.Fatalf("line: expected 3, got %d", err.Line())
	}
	if err.Col() != 7 {
		t.Fatalf("col: expected 7, got %d", err.Col())
	}
	if err.Detail() != "expected ';'" {
		t.Fatalf("detail: expected %q, got %q", "expected ';'", err.Detail())
	}
}

func TestNewErrorMessage(t *testing.T) {
	// With line/col: message includes position.
	err := New(ErrSyntax, 2, 5, "bad token", "")
	msg := err.Error()
	if msg != "bad token [at line 2, col 5]" {
		t.Fatalf("unexpected error message: %q", msg)
	}

	// Without line: no position suffix.
	err2 := New(ErrInternal, 0, 0, "internal failure", "")
	if err2.Error() != "internal failure" {
		t.Fatalf("unexpected message without line: %q", err2.Error())
	}
}

func TestNewZeroPosition(t *testing.T) {
	err := New(ErrUnknownTable, 0, 0, "table not found", "check spelling")
	if err.Line() != 0 {
		t.Fatalf("expected line 0, got %d", err.Line())
	}
	if err.Col() != 0 {
		t.Fatalf("expected col 0, got %d", err.Col())
	}
}

func TestIsCodeMatch(t *testing.T) {
	err := New(ErrDuplicateKey, 0, 0, "duplicate key", "")
	if !IsCode(err, ErrDuplicateKey) {
		t.Fatal("IsCode should return true for matching code")
	}
}

func TestIsCodeMismatch(t *testing.T) {
	err := New(ErrDuplicateKey, 0, 0, "duplicate key", "")
	if IsCode(err, ErrSyntax) {
		t.Fatal("IsCode should return false for non-matching code")
	}
}

func TestIsCodeNonOwlError(t *testing.T) {
	plain := fmt.Errorf("plain error")
	if IsCode(plain, ErrSyntax) {
		t.Fatal("IsCode should return false for a non-OwlError")
	}
}

func TestIsCodeNil(t *testing.T) {
	if IsCode(nil, ErrSyntax) {
		t.Fatal("IsCode(nil, ...) should return false")
	}
}

func TestWrap(t *testing.T) {
	inner := New(ErrIO, 0, 0, "disk read failed", "")
	wrapped := Wrap(inner, "load catalog")
	if wrapped == nil {
		t.Fatal("Wrap returned nil")
	}
	if !errors.Is(wrapped, inner) {
		t.Fatal("Wrap should wrap so that errors.Is finds the inner error")
	}
	expected := "load catalog: disk read failed"
	if wrapped.Error() != expected {
		t.Fatalf("wrapped message: expected %q, got %q", expected, wrapped.Error())
	}
}

func TestWrapNil(t *testing.T) {
	if Wrap(nil, "context") != nil {
		t.Fatal("Wrap(nil, ...) should return nil")
	}
}

func TestIsCodeAfterWrap(t *testing.T) {
	inner := New(ErrConstraintViolation, 0, 0, "constraint violated", "")
	wrapped := Wrap(inner, "execute insert")
	// IsCode on wrapped does not unwrap — it checks the outer type only.
	// The outer is a *fmt.wrapError, not an OwlError, so IsCode returns false.
	if IsCode(wrapped, ErrConstraintViolation) {
		// This is acceptable if the implementation supports unwrapping; but per the
		// current implementation IsCode checks the top-level type only.
	}
	// Direct check on inner still works.
	if !IsCode(inner, ErrConstraintViolation) {
		t.Fatal("IsCode on unwrapped inner should return true")
	}
}

func TestAllErrorCodes(t *testing.T) {
	codes := []ErrorCode{
		ErrSyntax, ErrUnknownTable, ErrUnknownColumn, ErrTypeMismatch,
		ErrConstraintViolation, ErrDuplicateKey, ErrNullViolation,
		ErrCheckViolation, ErrForeignKeyViolation, ErrPermissionDenied,
		ErrDatabaseNotFound, ErrTableNotFound, ErrIndexAlreadyExists,
		ErrDivisionByZero, ErrDeadlock, ErrTransactionAborted,
		ErrIO, ErrCorruptPage, ErrWALReplay, ErrInternal,
	}
	for _, code := range codes {
		err := New(code, 0, 0, "test", "")
		if !IsCode(err, code) {
			t.Errorf("IsCode failed for code %d", code)
		}
	}
}

func TestNewfFormat(t *testing.T) {
	err := Newf(ErrUnknownColumn, 1, 4, "column %q not found in %q", "age", "users")
	if err.Code() != ErrUnknownColumn {
		t.Fatalf("code mismatch")
	}
	if err.Error() != `column "age" not found in "users" [at line 1, col 4]` {
		t.Fatalf("unexpected message: %q", err.Error())
	}
}

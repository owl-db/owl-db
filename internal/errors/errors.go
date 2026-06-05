// Package errors defines the OwlError interface and all error codes used throughout OwlDB.
package errors

import "fmt"

// ErrorCode identifies the category of an OwlDB error.
type ErrorCode int

// Error code constants.
const (
	ErrSyntax              ErrorCode = 1001
	ErrUnknownTable        ErrorCode = 1002
	ErrUnknownColumn       ErrorCode = 1003
	ErrTypeMismatch        ErrorCode = 1004
	ErrConstraintViolation ErrorCode = 1005
	ErrDuplicateKey        ErrorCode = 1006
	ErrNullViolation       ErrorCode = 1007
	ErrCheckViolation      ErrorCode = 1008
	ErrForeignKeyViolation ErrorCode = 1009
	ErrPermissionDenied    ErrorCode = 1010
	ErrDatabaseNotFound    ErrorCode = 1011
	ErrTableNotFound       ErrorCode = 1012
	ErrIndexAlreadyExists  ErrorCode = 1013
	ErrDivisionByZero      ErrorCode = 1014
	ErrDeadlock            ErrorCode = 1015
	ErrTransactionAborted  ErrorCode = 1016
	ErrIO                  ErrorCode = 2001
	ErrCorruptPage         ErrorCode = 2002
	ErrWALReplay           ErrorCode = 2003
	ErrInternal            ErrorCode = 9999
)

// OwlError is the common interface for all OwlDB errors.
type OwlError interface {
	error
	Code() ErrorCode
	Line() int
	Col() int
	Detail() string
}

type owlErr struct {
	code   ErrorCode
	line   int
	col    int
	msg    string
	detail string
}

// New creates a new OwlError.
func New(code ErrorCode, line, col int, msg, detail string) OwlError {
	return &owlErr{code: code, line: line, col: col, msg: msg, detail: detail}
}

// Newf creates a new OwlError with a formatted message.
func Newf(code ErrorCode, line, col int, format string, args ...any) OwlError {
	return &owlErr{code: code, line: line, col: col, msg: fmt.Sprintf(format, args...)}
}

func (e *owlErr) Error() string {
	if e.line > 0 {
		return fmt.Sprintf("%s [at line %d, col %d]", e.msg, e.line, e.col)
	}
	return e.msg
}

func (e *owlErr) Code() ErrorCode   { return e.code }
func (e *owlErr) Line() int         { return e.line }
func (e *owlErr) Col() int          { return e.col }
func (e *owlErr) Detail() string    { return e.detail }

// Wrap wraps an existing error with additional context.
func Wrap(err error, context string) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", context, err)
}

// IsCode reports whether err has the given error code.
func IsCode(err error, code ErrorCode) bool {
	if oe, ok := err.(OwlError); ok {
		return oe.Code() == code
	}
	return false
}

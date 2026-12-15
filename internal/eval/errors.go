package eval

import (
	"errors"
	"fmt"

	"github.com/JDK8u341/soli/internal/token"
)

// ErrCode classifies runtime errors structurally so VM, IR, and AST execution
// paths report consistent, machine-checkable error categories.
type ErrCode string

const (
	ErrNone           ErrCode = ""
	ErrCycle          ErrCode = "cycle"
	ErrDivZero        ErrCode = "div_zero"
	ErrModZero        ErrCode = "mod_zero"
	ErrOutOfRange     ErrCode = "out_of_range"
	ErrType           ErrCode = "type_error"
	ErrNegShift       ErrCode = "neg_shift"
	ErrCompare        ErrCode = "compare_error"
	ErrBadTrigger     ErrCode = "bad_trigger"
	ErrUndefined      ErrCode = "undefined_ident"
	ErrArity          ErrCode = "arity_error"
	ErrInvalidArg     ErrCode = "invalid_arg"
	ErrGuardConflict  ErrCode = "guard_conflict"
	ErrGuardUncreated ErrCode = "guard_uncreated"
	ErrStackDepth     ErrCode = "stack_depth"
	ErrExit           ErrCode = "exit"
	ErrOther          ErrCode = "other"
)

// RuntimeError is a structured runtime error carrying a canonical ErrCode.
type RuntimeError struct {
	Code ErrCode
	Pos  token.Pos
	Msg  string
}

func (e *RuntimeError) Error() string {
	if e.Pos.Line > 0 {
		return fmt.Sprintf("%s: %s", e.Pos, e.Msg)
	}
	return e.Msg
}

func newRuntimeErr(code ErrCode, pos token.Pos, format string, args ...any) error {
	return &RuntimeError{
		Code: code,
		Pos:  pos,
		Msg:  fmt.Sprintf(format, args...),
	}
}

func wrapRuntimePos(pos token.Pos, err error) error {
	if err == nil {
		return nil
	}
	var re *RuntimeError
	if errors.As(err, &re) {
		if re.Pos.Line == 0 && pos.Line > 0 {
			return &RuntimeError{Code: re.Code, Pos: pos, Msg: re.Msg}
		}
		return err
	}
	return fmt.Errorf("%s: %w", pos, err)
}

// ErrorCode extracts the structured ErrCode from any runtime error.
func ErrorCode(err error) ErrCode {
	if err == nil {
		return ErrNone
	}
	var cyc *CycleError
	if errors.As(err, &cyc) {
		return ErrCycle
	}
	var exitErr *ExitError
	if errors.As(err, &exitErr) {
		return ErrExit
	}
	var re *RuntimeError
	if errors.As(err, &re) {
		return re.Code
	}
	return ErrOther
}

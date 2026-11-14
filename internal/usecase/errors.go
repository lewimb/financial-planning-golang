package usecase

import (
	"fmt"

	"github.com/financial-planning/internal/domain"
)

// validationError is input the use case rejected. Error() is a message safe
// to show the user; it unwraps to domain.ErrInvalidInput so handlers can
// answer 400 for it and 500 for everything else, without ever echoing a
// database or driver error back to the client.
type validationError struct{ msg string }

func (e *validationError) Error() string { return e.msg }
func (e *validationError) Unwrap() error { return domain.ErrInvalidInput }

func invalidInput(format string, args ...any) error {
	return &validationError{msg: fmt.Sprintf(format, args...)}
}

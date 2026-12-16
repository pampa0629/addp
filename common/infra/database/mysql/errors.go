package mysql

import (
	"errors"

	"github.com/go-sql-driver/mysql"
)

// Diagnostic follows a single cause, including a translated GORM constraint.
// A joined failure may also contain a transport error and cannot be attributed
// to one statement or constraint.
func Diagnostic(err error) *mysql.MySQLError {
	for cause := err; cause != nil; cause = errors.Unwrap(cause) {
		if e, ok := cause.(*mysql.MySQLError); ok {
			return e
		}
	}
	return nil
}

// Translate preserves the driver's details for callers without logging values.
func (d *platformDialector) Translate(err error) error {
	var translated *constraintError
	if errors.As(err, &translated) {
		return err
	}
	if e := Diagnostic(err); e != nil {
		if category := d.Dialector.Translate(e); category != e {
			return &constraintError{category: category, cause: err}
		}
	}
	return err
}

type constraintError struct {
	category error
	cause    error
}

func (e *constraintError) Error() string        { return e.category.Error() }
func (e *constraintError) Is(target error) bool { return target == e.category }
func (e *constraintError) Unwrap() error        { return e.cause }

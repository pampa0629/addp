package mysql

import (
	"errors"

	"github.com/go-sql-driver/mysql"
)

// Translate keeps the driver's errno, SQLSTATE and constraint detail available
// to repositories while exposing only the GORM category in error strings.
func (d *platformDialector) Translate(err error) error {
	// Follow single causes only. A joined failure can also contain a transport
	// error, in which case a constraint violation alone cannot explain it.
	for cause := err; cause != nil; cause = errors.Unwrap(cause) {
		switch e := cause.(type) {
		case *constraintError:
			return err
		case *mysql.MySQLError:
			if category := d.Dialector.Translate(e); category != e {
				return &constraintError{category: category, cause: err}
			}
			return err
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

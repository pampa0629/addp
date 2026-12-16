package databasetest

import (
	"errors"
	"fmt"
	"testing"

	mysql "github.com/go-sql-driver/mysql"
)

type pgLockState string

func (s pgLockState) SQLState() string { return string(s) }
func (s pgLockState) Error() string    { return string(s) }

func TestLockErrors(t *testing.T) {
	for _, tc := range []struct {
		err         error
		wait, cycle bool
	}{
		{&mysql.MySQLError{Number: 1205}, true, false}, {pgLockState("55P03"), true, false},
		{&mysql.MySQLError{Number: 1213}, false, true}, {pgLockState("40P01"), false, true},
		{&mysql.MySQLError{Number: 3572}, false, false}, {pgLockState("40001"), false, false},
		{errors.New("1213 1205 40P01 55P03"), false, false},
	} {
		e := fmt.Errorf("scan: %w", tc.err)
		if LockTimeout(e) != tc.wait || Deadlock(e) != tc.cycle {
			t.Fatal(tc.err)
		}
	}
}

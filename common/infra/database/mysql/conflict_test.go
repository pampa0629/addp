package mysql

import (
	"errors"
	"fmt"
	"testing"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
)

func TestMySQLDuplicateKey(t *testing.T) {
	const message = "Duplicate entry 'value' for key 'tasks.uq_task'"
	const observer = "\n[10.0.0.1:2882] [timestamp] [query]"
	for _, tc := range []struct {
		name, text string
		want       bool
	}{
		{"qualified", message, true},
		{"bare", "Duplicate entry 'value' for key 'uq_task'", true},
		{"observer", "Duplicate entry 'value' for key 'uq_task'" + observer, true},
		{"qualified observer", message + observer, true},
		{"wrong table", "Duplicate entry 'value' for key 'other.uq_task'", false},
		{"other key", "Duplicate entry 'tasks.uq_task' for key 'PRIMARY'" + observer, false},
		{"embedded diagnostic", "Duplicate entry 'value' for key 'uq_task'" + observer + "' for key 'PRIMARY'", false},
		{"not observer diagnostics", message + "\n[unrelated]", false},
		{"other suffix", message + " extra", false},
		{"no key", "Duplicate entry 'uq_task'", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := fmt.Errorf("insert: %w", &mysql.MySQLError{Number: 1062, Message: tc.text})
			if got := IsDuplicateKey(err, "tasks", "uq_task"); got != tc.want {
				t.Fatalf("conflict=%t, want %t", got, tc.want)
			}
		})
	}
	for _, err := range []error{nil, errors.New(message), gorm.ErrDuplicatedKey, &mysql.MySQLError{Number: 1213, Message: message}, &mysql.MySQLError{Number: 1205, Message: message}} {
		if IsDuplicateKey(err, "tasks", "uq_task") {
			t.Errorf("unexpected classification of %v", err)
		}
	}
}

func TestDuplicateSignal(t *testing.T) {
	const message = "overlap"
	for _, diagnostic := range []string{message, message + "\n[10.0.0.1:2882] [time] [trace]"} {
		err := fmt.Errorf("call: %w", &mysql.MySQLError{Number: 1062, Message: diagnostic})
		if !IsDuplicateSignal(err, message) || IsDuplicateSignal(err, "") {
			t.Fatalf("unexpected signal classification for %q", diagnostic)
		}
	}
	for _, err := range []error{nil, gorm.ErrDuplicatedKey, errors.New(message),
		&mysql.MySQLError{Number: 1644, Message: message},
		&mysql.MySQLError{Number: 1062, Message: message + "\n[other]"},
		&mysql.MySQLError{Number: 1062, Message: "Duplicate entry 'overlap' for key 'PRIMARY'"},
	} {
		if IsDuplicateSignal(err, message) {
			t.Errorf("unexpected match for %v", err)
		}
	}
}

func TestAmbiguousWriteNotClassifiedAsConflict(t *testing.T) {
	for _, tc := range []struct {
		number  uint16
		message string
	}{
		{1062, "Duplicate entry 'value' for key 'tasks.uq_task'"},
		{1062, "overlap"},
		{1644, "denied"},
		{3572, "busy"},
	} {
		err := fmt.Errorf("write: %w", errors.Join(&mysql.MySQLError{Number: tc.number, Message: tc.message}, errors.New("connection lost")))
		if IsDuplicateKey(err, "tasks", "uq_task") || IsDuplicateSignal(err, "overlap") || Signal(err) != "" || IsNowaitConflict(nil, err) {
			t.Errorf("ambiguous error classified by one of its causes: %v", err)
		}
	}
}

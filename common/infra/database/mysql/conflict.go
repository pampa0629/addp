package mysql

import (
	"net/netip"
	"strings"
)

// OceanBase may append observer diagnostics on a separate line.
func mysqlDiagnostic(s string) string {
	message, extra, ok := strings.Cut(s, "\n[")
	if !ok {
		return s
	}
	address, _, closed := strings.Cut(extra, "]")
	if _, err := netip.ParseAddrPort(address); !closed || err != nil {
		return s
	}
	return message
}

// Signal returns the application message of a SIGNAL, never the driver's
// formatted error or the text of another error code.
func Signal(err error) string {
	e := Diagnostic(err)
	if e != nil && e.Number == 1644 {
		return mysqlDiagnostic(e.Message)
	}
	return ""
}

// IsDuplicateSignal distinguishes a trigger's exact conflict message from
// a duplicate index entry, which also uses errno 1062.
func IsDuplicateSignal(err error, message string) bool {
	e := Diagnostic(err)
	return message != "" && e != nil && e.Number == 1062 && mysqlDiagnostic(e.Message) == message
}

// IsDuplicateKey matches only the named key on the table being written.
// The conflicting value may itself contain quotes, newlines or key names.
func IsDuplicateKey(err error, table, key string) bool {
	e := Diagnostic(err)
	if e == nil || e.Number != 1062 || table == "" || key == "" {
		return false
	}
	const marker = " for key '"
	i := strings.LastIndex(e.Message, marker)
	if i < 0 {
		return false
	}
	name := mysqlDiagnostic(e.Message[i+len(marker):])
	return name == key+"'" || name == table+"."+key+"'"
}

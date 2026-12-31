package repository

import "testing"

func TestStoppedManagerInstanceRequiresDownAndTerminalReason(t *testing.T) {
	for _, tc := range []struct {
		status, reason string
		want           bool
	}{
		{"down", "lease_expired", true},
		{"down", "graceful", true},
		{"up", "lease_expired", false},
		{"down", "", false},
		{"down", "unknown", false},
	} {
		if got := stoppedManagerInstance(tc.status, tc.reason); got != tc.want {
			t.Fatalf("stoppedManagerInstance(%q, %q)=%t, want %t", tc.status, tc.reason, got, tc.want)
		}
	}
}

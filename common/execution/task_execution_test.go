package execution

import (
	"strconv"
	"testing"

	"github.com/addp/common/events"
)

func TestStatusFromCleanupResult(t *testing.T) {
	t.Parallel()

	tests := []struct {
		cleanupStatus string
		want          string
	}{
		{cleanupStatus: events.CleanupResultSuccess, want: ExecutionStatusSuccess},
		{cleanupStatus: events.CleanupResultSkipped, want: ExecutionStatusSuccess},
		{cleanupStatus: events.CleanupResultFailed, want: ExecutionStatusFailed},
		{cleanupStatus: events.CleanupResultPartialSuccess, want: ExecutionStatusFailed},
		{cleanupStatus: events.CleanupResultTimeout, want: ExecutionStatusTimeout},
	}

	for _, test := range tests {
		if got := StatusFromCleanupResult(test.cleanupStatus); got != test.want {
			t.Errorf("StatusFromCleanupResult(%q) = %q, want %q", test.cleanupStatus, got, test.want)
		}
	}
}

func TestSourceTaskIDUintRoundTrip(t *testing.T) {
	for _, id := range []uint{1, 1<<32 - 1, ^uint(0)} {
		raw := NewSourceTaskIDFromUint(id)
		if got, err := ParseSourceTaskIDUint(raw); err != nil || got != id {
			t.Errorf("source task %d decoded as %d: %v", id, got, err)
		}
	}
	overflow := "18446744073709551616"
	if strconv.IntSize == 32 {
		overflow = "4294967296"
	}
	for _, raw := range []string{"", "-1", "1.0", overflow} {
		if _, err := ParseSourceTaskIDUint(&raw); err == nil {
			t.Errorf("accepted invalid source task %q", raw)
		}
	}
}

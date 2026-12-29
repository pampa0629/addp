package plugin

import "testing"

func TestSupportsServiceTableSourceGrant(t *testing.T) {
	for _, engineType := range []string{"postgresql", "clickhouse"} {
		if !SupportsServiceTableSourceGrant(engineType) {
			t.Fatalf("%s should support independent table service source grants", engineType)
		}
	}
	for _, engineType := range []string{"mysql", "nfs", ""} {
		if SupportsServiceTableSourceGrant(engineType) {
			t.Fatalf("%s should not be admitted without a relation identity adapter", engineType)
		}
	}
}

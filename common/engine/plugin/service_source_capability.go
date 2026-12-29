package plugin

// SupportsServiceTableSourceGrant reports whether a native table engine can
// be bound to an independent, immutable service source-read grant.
//
// Keep this list deliberately narrow. Adding an engine requires a live
// relation-identity check in System as well as a catalog path round-trip in
// Service. A query engine being readable is not sufficient evidence for this
// capability.
func SupportsServiceTableSourceGrant(engineType string) bool {
	switch engineType {
	case "postgresql", "clickhouse":
		return true
	default:
		return false
	}
}

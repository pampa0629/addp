package migrations

import "embed"

// FS contains Orchestrator module SQL migrations.
//
//go:embed [0-9]*.sql
var FS embed.FS

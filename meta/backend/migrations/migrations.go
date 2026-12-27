package migrations

import "embed"

// FS contains Meta module SQL migrations.
//
//go:embed [0-9]*.sql
var FS embed.FS

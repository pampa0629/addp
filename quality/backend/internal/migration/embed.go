package migration

import "embed"

// EmbeddedSQL contains the immutable Quality forward migrations.
//
//go:embed sql/[0-9]*.up.sql
var EmbeddedSQL embed.FS

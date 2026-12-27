package migration

import "embed"

// EmbeddedSQL contains the immutable IAM forward migrations shipped with System.
//
//go:embed sql/[0-9]*.up.sql
var EmbeddedSQL embed.FS

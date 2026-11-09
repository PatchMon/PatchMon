// Package migrations holds the EE schema migrations, applied after core and tracked in ee_schema_migrations.
package migrations

import "embed"

// FS is the embedded set of EE migration files.
//
//go:embed *.sql
var FS embed.FS

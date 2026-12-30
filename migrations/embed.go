// Package migrations embeds the SQL migration files so the binary carries its
// own schema — no external migration tool and nothing to copy at deploy time.
package migrations

import "embed"

// FS holds every *.sql migration, applied in filename order by
// store.Migrate. Name files NNNN_description.sql so the order is their number.
//
//go:embed *.sql
var FS embed.FS

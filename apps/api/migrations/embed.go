// Package migrations embeds the committed goose SQL migrations into the binary.
package migrations

import "embed"

// FS holds every *.sql migration of this folder.
//
//go:embed *.sql
var FS embed.FS

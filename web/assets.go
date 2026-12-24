package web

import "embed"

// Assets is built from TypeScript before the Go binary is compiled.
//
//go:embed public
var Assets embed.FS

//go:build industrypack

// Package embedded carries the generated industry pack. The file is built by
// cmd/industrypack and is not tracked.
package embedded

import _ "embed"

// Pack is the gzip of the pack JSON.
//
//go:embed pack.json.gz
var Pack []byte

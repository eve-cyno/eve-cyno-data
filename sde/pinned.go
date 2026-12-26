package sde

import (
	_ "embed"
	"strings"
)

// pinnedBuild is the SDE build the blocking CI job and the local gate test against. It lives in
// pinned_build.txt, the one place that names it: CI reads the file, cmd/sde -pinned builds it.
// A game patch therefore never changes what a push is tested against; a scheduled job tests the
// newest build and reports a drift without blocking.
//
//go:embed pinned_build.txt
var pinnedBuild string

// PinnedBuild returns the pinned SDE build id (for example "3857798_20261217").
func PinnedBuild() string { return strings.TrimSpace(pinnedBuild) }

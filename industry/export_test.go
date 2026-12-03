package industry

import "maps"

// WarningSeverities exposes the warning-code registry to the external shape
// test (shapes_test.go), which freezes it.
func WarningSeverities() map[string]string { return maps.Clone(warningSeverity) }

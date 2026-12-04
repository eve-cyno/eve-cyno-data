// Package memlimit sets the Go runtime's soft memory limit from the memory limit of the process's
// cgroup, so the garbage collector works harder before the container's hard limit kills the
// process. A GOMEMLIMIT in the environment always wins.
package memlimit

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
)

// DefaultPaths are the limit files read in order: cgroup v2 (memory.max, "max" when unlimited),
// then cgroup v1 (memory.limit_in_bytes, a number near 2^63 when unlimited). The first file that
// exists decides.
var DefaultPaths = []string{"/sys/fs/cgroup/memory.max", "/sys/fs/cgroup/memory/memory.limit_in_bytes"}

const (
	// percent of the cgroup limit the soft limit is set to; the rest is headroom for memory the
	// soft limit does not see (goroutine stacks outside the heap goal, C allocations, the page cache
	// of mapped files charged to the cgroup).
	percent = 80
	// minLimit and maxLimit bound a cgroup limit that is taken at its word: below 64 MiB the
	// collector would run without pause, above 1 PiB the value means "unlimited".
	minLimit = 64 << 20
	maxLimit = 1 << 50
)

// FromCgroup returns the soft limit (percent of the cgroup limit, in bytes) or 0 and the reason
// none is set: GOMEMLIMIT is set, no limit file exists, the file says "max", or its value cannot
// be read or is out of range.
func FromCgroup(getenv func(string) string, paths []string) (int64, string) {
	limit, _, reason := fromCgroup(getenv, paths)
	return limit, reason
}

// fromCgroup is FromCgroup that also returns the cgroup limit the soft limit was taken from.
func fromCgroup(getenv func(string) string, paths []string) (limit, cgroup int64, reason string) {
	if getenv("GOMEMLIMIT") != "" {
		return 0, 0, "GOMEMLIMIT is set"
	}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return 0, 0, "cgroup memory limit unreadable: " + p
		}
		v := strings.TrimSpace(string(b))
		if v == "max" {
			return 0, 0, "no cgroup memory limit: " + p
		}
		n, err := strconv.ParseUint(v, 10, 63)
		if err != nil {
			return 0, 0, "cgroup memory limit unreadable: " + p
		}
		if n < minLimit || n > maxLimit {
			return 0, 0, fmt.Sprintf("cgroup memory limit out of range: %s %d", p, n)
		}
		return int64(n) * percent / 100, int64(n), ""
	}
	return 0, 0, "no cgroup memory limit file"
}

// Apply sets the soft limit FromCgroup gives through set (debug.SetMemoryLimit), and logs one line
// with the limit in force. It returns the limit it set, or 0 when it left the runtime alone. It
// logs only the limits and the reason (which names the file read): never the environment.
func Apply(getenv func(string) string, paths []string, set func(int64) int64, log *slog.Logger) int64 {
	limit, cgroup, reason := fromCgroup(getenv, paths)
	if limit == 0 {
		log.Info("memory limit: left to the runtime", "reason", reason, "gomemlimit", set(-1))
		return 0
	}
	set(limit)
	log.Info("memory limit: set from the cgroup", "gomemlimit", limit, "cgroup_limit", cgroup, "percent", percent)
	return limit
}

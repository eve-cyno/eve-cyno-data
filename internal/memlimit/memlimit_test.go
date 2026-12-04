package memlimit

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func env(kv map[string]string) func(string) string {
	return func(k string) string { return kv[k] }
}

// cgroupFiles writes the v2 and v1 limit files that are not "" into a temporary directory and
// returns the two paths in the order Apply reads them.
func cgroupFiles(t *testing.T, v2, v1 string) []string {
	t.Helper()
	dir := t.TempDir()
	paths := []string{filepath.Join(dir, "memory.max"), filepath.Join(dir, "memory.limit_in_bytes")}
	for i, body := range []string{v2, v1} {
		if body != "" {
			require.NoError(t, os.WriteFile(paths[i], []byte(body), 0o600))
		}
	}
	return paths
}

func TestFromCgroup(t *testing.T) {
	const gib = int64(1) << 30
	for _, c := range []struct {
		name, v2, v1 string
		want         int64
		reason       string
	}{
		{name: "v2 numeric", v2: "1073741824\n", want: gib * 80 / 100},
		{name: "v2 numeric, v1 ignored", v2: "2147483648\n", v1: "1073741824\n", want: 2 * gib * 80 / 100},
		{name: "v2 max", v2: "max\n", reason: "no cgroup memory limit"},
		{name: "v2 max, v1 not read", v2: "max\n", v1: "1073741824\n", reason: "no cgroup memory limit"},
		{name: "v2 missing, v1 numeric", v1: "1073741824\n", want: gib * 80 / 100},
		{name: "v1 unlimited", v1: "9223372036854771712\n", reason: "cgroup memory limit out of range"},
		{name: "both missing", reason: "no cgroup memory limit file"},
		{name: "garbage", v2: "lots\n", reason: "cgroup memory limit unreadable"},
		{name: "empty", v2: "\n", reason: "cgroup memory limit unreadable"},
		{name: "negative", v2: "-1\n", reason: "cgroup memory limit unreadable"},
		{name: "zero", v2: "0\n", reason: "cgroup memory limit out of range"},
		{name: "too small", v2: "1048576\n", reason: "cgroup memory limit out of range"},
		{name: "too large", v2: "2251799813685248\n", reason: "cgroup memory limit out of range"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, reason := FromCgroup(env(nil), cgroupFiles(t, c.v2, c.v1))
			assert.Equal(t, c.want, got)
			if c.want == 0 {
				assert.Contains(t, reason, c.reason)
			} else {
				assert.Empty(t, reason)
			}
		})
	}
}

// A set GOMEMLIMIT wins: the cgroup file is not read and no limit is computed.
func TestFromCgroupKeepsGOMEMLIMIT(t *testing.T) {
	got, reason := FromCgroup(env(map[string]string{"GOMEMLIMIT": "700MiB"}), cgroupFiles(t, "1073741824\n", ""))
	assert.Zero(t, got)
	assert.Equal(t, "GOMEMLIMIT is set", reason)
}

// A directory in place of the file is a read error, not a missing file.
func TestFromCgroupReadError(t *testing.T) {
	dir := t.TempDir()
	got, reason := FromCgroup(env(nil), []string{dir})
	assert.Zero(t, got)
	assert.Contains(t, reason, "cgroup memory limit unreadable")
}

func TestApplySetsAndLogsOnce(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	var set []int64
	setter := func(n int64) int64 { set = append(set, n); return 0 }
	got := Apply(env(nil), cgroupFiles(t, "1073741824\n", ""), setter, log)
	want := (int64(1) << 30) * 80 / 100
	assert.Equal(t, want, got)
	assert.Equal(t, []int64{want}, set)
	assert.Equal(t, 1, strings.Count(buf.String(), "\n"), "one log line: %s", buf.String())
	assert.Contains(t, buf.String(), `"gomemlimit":858993459`)
	assert.Contains(t, buf.String(), `"cgroup_limit":1073741824`)
}

func TestApplyLeavesTheRuntimeAlone(t *testing.T) {
	for _, c := range []struct {
		name   string
		getenv func(string) string
		files  []string
	}{
		{"GOMEMLIMIT set", env(map[string]string{"GOMEMLIMIT": "700MiB", "SECRET_TOKEN": "s3cr3t"}), cgroupFiles(t, "1073741824\n", "")},
		{"max", env(map[string]string{"SECRET_TOKEN": "s3cr3t"}), cgroupFiles(t, "max\n", "")},
		{"missing", env(nil), cgroupFiles(t, "", "")},
		{"garbage", env(nil), cgroupFiles(t, "lots\n", "")},
	} {
		t.Run(c.name, func(t *testing.T) {
			var buf bytes.Buffer
			log := slog.New(slog.NewJSONHandler(&buf, nil))
			var set []int64
			setter := func(n int64) int64 { set = append(set, n); return 123 }
			got := Apply(c.getenv, c.files, setter, log)
			assert.Zero(t, got)
			assert.Equal(t, []int64{-1}, set, "only the current limit is read (a negative value changes nothing)")
			assert.Equal(t, 1, strings.Count(buf.String(), "\n"), "one log line: %s", buf.String())
			assert.Contains(t, buf.String(), `"gomemlimit":123`)
			assert.NotContains(t, buf.String(), "s3cr3t", "no environment in the log")
			assert.NotContains(t, buf.String(), "700MiB", "the variable's value is not echoed")
		})
	}
}

func TestDefaultPaths(t *testing.T) {
	assert.Equal(t, []string{"/sys/fs/cgroup/memory.max", "/sys/fs/cgroup/memory/memory.limit_in_bytes"}, DefaultPaths)
}

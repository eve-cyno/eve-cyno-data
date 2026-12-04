package industry_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
)

// TestTrackFactsGolden runs Track on a revision with no basis (the fallback,
// where the links reach the basis plan) and facts that exercise every fold
// rule: a link voided and restored by a correction of a correction, an
// unlink, a move of an ESI job id, a partial buy, a cancelled and a
// delivered job, and three ignored facts (an unknown ref, a job key and a
// step outside the lists). Rewrite with -update -run TestTrackFactsGolden.
func TestTrackFactsGolden(t *testing.T) {
	d := miniPack(t, "mini.json")
	dir := filepath.Join("testdata", "track")
	raw, err := os.ReadFile(filepath.Join(dir, "facts.json"))
	require.NoError(t, err)
	var in industry.TrackInput
	require.NoError(t, json.Unmarshal(raw, &in))
	r, err := industry.Track(d, in)
	require.NoError(t, err)
	got, err := json.MarshalIndent(r, "", "  ")
	require.NoError(t, err)
	got = append(got, '\n')
	path := filepath.Join(dir, "facts.golden.json")
	if *update {
		require.NoError(t, os.WriteFile(path, got, 0o644))
		return
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err, "missing %s: run with -update -run TestTrackFactsGolden", path)
	require.Equal(t, string(want), string(got))
}

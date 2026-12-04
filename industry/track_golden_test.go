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

// TestTrackMatchGolden runs Track on the matching fixtures (plan 4.1):
// match-rules.json is the rule table (a row started before the revision, a
// row linked by a fact, one linked elsewhere, a counted and an uncounted
// corporation row, ESI activity 9 on a reaction, a nil field and an unknown
// activity); ambiguous.json has three identical jobs with two exact rows
// (auto by jobId and ordinal), a job with two exact rows (several) and one
// with a row of other runs; batch.json is five 40-run jobs and a 27-run
// remainder with one row each, all linked (only an exact candidate of an
// outside job blocks a group). Rewrite with -update -run TestTrackMatchGolden.
func TestTrackMatchGolden(t *testing.T) {
	d := miniPack(t, "mini.json")
	dir := filepath.Join("testdata", "track")
	for _, name := range []string{"match-rules", "ambiguous", "batch"} {
		t.Run(name, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join(dir, name+".json"))
			require.NoError(t, err)
			var in industry.TrackInput
			require.NoError(t, json.Unmarshal(raw, &in))
			r, err := industry.Track(d, in)
			require.NoError(t, err)
			got, err := json.MarshalIndent(r, "", "  ")
			require.NoError(t, err)
			got = append(got, '\n')
			path := filepath.Join(dir, name+".golden.json")
			if *update {
				require.NoError(t, os.WriteFile(path, got, 0o644))
				return
			}
			want, err := os.ReadFile(path)
			require.NoError(t, err, "missing %s: run with -update -run TestTrackMatchGolden", path)
			require.Equal(t, string(want), string(got))
		})
	}
}

// TestTrackStatesGolden runs Track on a revision with a basis whose eleven
// jobs cover the job states of plan 3.3 rows 1-4: fact links to an active,
// a paused (past endAt), a ready, an active past its endAt, a delivered, a
// cancelled and a reverted row; a link whose row is gone (running,
// linked_job_missing) and one kept by a delivered_seen fact (delivered, no
// warning); a skipped job; and an open job a row of other runs asks about.
// Rewrite with -update -run TestTrackStatesGolden.
func TestTrackStatesGolden(t *testing.T) {
	d := miniPack(t, "mini.json")
	dir := filepath.Join("testdata", "track")
	raw, err := os.ReadFile(filepath.Join(dir, "states.json"))
	require.NoError(t, err)
	var in industry.TrackInput
	require.NoError(t, json.Unmarshal(raw, &in))
	r, err := industry.Track(d, in)
	require.NoError(t, err)
	got, err := json.MarshalIndent(r, "", "  ")
	require.NoError(t, err)
	got = append(got, '\n')
	path := filepath.Join(dir, "states.golden.json")
	if *update {
		require.NoError(t, os.WriteFile(path, got, 0o644))
		return
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err, "missing %s: run with -update -run TestTrackStatesGolden", path)
	require.Equal(t, string(want), string(got))
}

package industry

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func trackFixture(t *testing.T, name string) *TrackResult {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "track", name+".json"))
	require.NoError(t, err)
	var in TrackInput
	require.NoError(t, json.Unmarshal(raw, &in))
	r, err := Track(loadTestPack(t, "mini-track.json"), in)
	require.NoError(t, err)
	return r
}

// TestTrackSlotsBindSchedule: two open 6000 s jobs on character 90, who has
// one manufacturing slot, run one after the other. The first has no slack,
// because the second waits for its slot. A slot busy for another 5000 s
// moves both.
func TestTrackSlotsBindSchedule(t *testing.T) {
	for name, makespan := range map[string]int64{"slots": 12_000, "slots-busy": 17_000} {
		t.Run(name, func(t *testing.T) {
			r := trackFixture(t, name)
			require.Equal(t, makespan, r.Schedule.Makespan)
			require.Equal(t, []string{"1002:1:1", "1002:1:2"}, r.Schedule.CriticalPath)
			require.Len(t, r.Jobs, 2)
			for _, j := range r.Jobs {
				require.EqualValues(t, 0, j.Slack, j.ID)
				require.True(t, j.Critical, j.ID)
			}
		})
	}
}

// TestTrackSlotsSchedule: which jobs take a slot (B2). Two open 100 s jobs on
// character 90 share its one slot; a character with no slots entry is
// unlimited; a started job takes no slot, because busyUntil already counts it.
func TestTrackSlotsSchedule(t *testing.T) {
	jobs := []PlanJob{
		{ID: "10:1:1", TypeID: 10, Activity: 1, Seconds: 100, CharacterID: 90},
		{ID: "10:1:2", TypeID: 10, Activity: 1, Seconds: 100, CharacterID: 90},
	}
	one := &Snapshots{Slots: map[int64]SlotCount{90: {Manufacturing: 1}}}

	sch, slack, crit, start := trackSchedule(jobs, slackStates(jobs, nil), nil, 0, nil, one)
	require.Equal(t, int64(200), sch.Makespan)
	require.Equal(t, map[string]int64{"10:1:1": 0, "10:1:2": 100}, start)
	require.Equal(t, map[string]int64{"10:1:1": 0, "10:1:2": 0}, slack)
	require.Equal(t, map[string]bool{"10:1:1": true, "10:1:2": true}, crit)

	one.BusyUntil = map[int64]SlotBusy{90: {Manufacturing: []int64{5000}}}
	sch, _, _, _ = trackSchedule(jobs, slackStates(jobs, nil), nil, 0, nil, one)
	require.Equal(t, int64(5200), sch.Makespan)

	for name, snap := range map[string]*Snapshots{"no snapshot": {}, "another character": {Slots: map[int64]SlotCount{91: {Manufacturing: 1}}}} {
		sch, _, _, _ = trackSchedule(jobs, slackStates(jobs, nil), nil, 0, nil, snap)
		require.Equal(t, int64(100), sch.Makespan, name)
	}

	one.BusyUntil = nil
	states := slackStates(jobs, map[string]TrackJobState{"10:1:1": {State: "running", EndAt: 100_000}})
	sch, _, _, start = trackSchedule(jobs, states, nil, 0, nil, one)
	require.Equal(t, int64(100), sch.Makespan)
	require.EqualValues(t, 0, start["10:1:2"])
}

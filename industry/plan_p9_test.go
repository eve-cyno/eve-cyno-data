package industry_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
)

// p9Dir holds the Plan results of the P9 cases as engine 2.1.0 wrote them
// (generated with -update before 2.2.0 read assignmentUnit and assistPins).
const p9Dir = "testdata/p9"

// p9Input is a mini plan input: PI planned, a high-sec station for
// manufacturing and a null-sec one for reactions.
func p9Input(ts ...industry.Target) industry.PlanInput {
	return industry.PlanInput{Targets: industry.TargetInputs(ts...), PI: industry.PIPlanned,
		Manufacturing: industry.Facility{Security: "high"}, Reactions: industry.Facility{Security: "null"}}
}

// p9Case is one P9 input. file names its 2.1.0 golden when another case's
// golden is the expected result ("" is the case's own name).
type p9Case struct {
	in   industry.PlanInput
	snap industry.Snapshots
	file string
}

// p9Cases are 2.1.0 inputs with no assignment and no pins, on the mini pack.
func p9Cases() map[string]p9Case {
	inv := p9Input(industry.Target{1003, 3})
	inv.Invention = industry.InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
	slots := p9Input(industry.Target{1001, 10}, industry.Target{1101, 20})
	empty := p9Input(industry.Target{1001, 4})
	empty.AssignmentUnit = map[string]industry.AssignmentUnit{}
	slotsSnap := industry.Snapshots{
		Slots:  map[int64]industry.SlotCount{90: {Manufacturing: 1, Science: 1, Reactions: 1}},
		Skills: map[int64]industry.Skills{90: {Industry: 5, AdvancedIndustry: 5, Reactions: 5}},
	}
	busy := slotsSnap
	busy.BusyUntil = map[int64]industry.SlotBusy{90: {Manufacturing: []int64{500}, Reactions: []int64{900}}}
	return map[string]p9Case{
		"t1":           {p9Input(industry.Target{1001, 10}), industry.Snapshots{}, ""},
		"t2-invention": {inv, industry.Snapshots{}, ""},
		"reaction-pi":  {p9Input(industry.Target{1101, 20}, industry.Target{1201, 50}), industry.Snapshots{}, ""},
		// slots and skills of a character no job is assigned to are read
		// only for slots_short (D2).
		"slots": {slots, slotsSnap, ""},
		// busyUntil constrains only the pools of assigned jobs (ruling B of
		// C17): with no assignment the plan is the slots case's.
		"slots-busy":       {slots, busy, "slots"},
		"empty-assignment": {empty, industry.Snapshots{}, ""},
	}
}

// p9Strip removes what P9 lets differ between 2.1.0 and 2.2.0: the version,
// the pack hash and every node's stage (ruling A of C17).
func p9Strip(t *testing.T, b []byte) string {
	t.Helper()
	var v map[string]any
	require.NoError(t, json.Unmarshal(b, &v))
	delete(v, "engineVersion")
	delete(v, "packSha256")
	nodes, _ := v["nodes"].([]any)
	for _, n := range nodes {
		delete(n.(map[string]any), "stage")
	}
	out, err := json.Marshal(v)
	require.NoError(t, err)
	return string(out)
}

// P9: a 2.1.0 input with no assignment and no pins gives the 2.1.0 Plan bytes
// but for engineVersion, packSha256 and the stage of nodes.
func TestPlanBytesUnassigned(t *testing.T) {
	d := miniPack(t, "mini.json")
	for name, c := range p9Cases() {
		r, err := industry.Plan(d, c.in, c.snap)
		require.NoError(t, err, name)
		got, err := json.MarshalIndent(r, "", "  ")
		require.NoError(t, err, name)
		file := name
		if c.file != "" {
			file = c.file
		}
		path := filepath.Join(p9Dir, file+".plan.json")
		if *update {
			if file != name {
				continue
			}
			require.NoError(t, os.MkdirAll(p9Dir, 0o755))
			require.NoError(t, os.WriteFile(path, append(got, '\n'), 0o644))
			continue
		}
		want, err := os.ReadFile(path)
		require.NoError(t, err, "missing %s: run with -update -run TestPlanBytesUnassigned", path)
		require.Equal(t, p9Strip(t, want), p9Strip(t, got), name)
	}
}

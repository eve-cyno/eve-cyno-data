package industry

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// rigged is a null-sec profile on the mini structure 6001 with the mini rig
// 5001, whose filter 7 takes group 100 (1001 and 1003): its material terms
// differ from the plain npc facility's.
var rigged = Facility{StructureTypeID: 6001, RigTypeIDs: []int32{5001}, Security: "null"}

// facilityPlan is the mini plan of the facility tests: 1001 and 1003 (group
// 100), 1002 (group 101), the reaction 1101, the invention of 2003 and its
// copy, and the ME research of 2001.
func facilityPlan(t *testing.T, mod func(*PlanInput)) *PlanResult {
	t.Helper()
	in := miniInput(Target{1001, 10}, Target{1002, 10}, Target{1003, 1}, Target{1101, 200})
	in.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
	in.Research = []ResearchRequest{{Blueprint: 2001, Activity: 4, FromLevel: 0, ToLevel: 1}}
	if mod != nil {
		mod(&in)
	}
	r, err := Plan(costPack(t, 0), in, Snapshots{})
	require.NoError(t, err)
	return r
}

// facilityOf maps each (type, activity) of the plan's jobs to the one
// facility its jobs carry.
func facilityOf(t *testing.T, r *PlanResult) map[NodeKey]string {
	t.Helper()
	out := map[NodeKey]string{}
	for _, j := range r.Jobs {
		k := NodeKey{j.TypeID, ActivityID(j.Activity)}
		if f, ok := out[k]; ok {
			require.Equal(t, f, j.Facility, "jobs of node %v carry different facilities", k)
		}
		out[k] = j.Facility
	}
	return out
}

func TestFacilityDefaultProfiles(t *testing.T) {
	r := facilityPlan(t, nil)
	got := facilityOf(t, r)
	require.Equal(t, map[NodeKey]string{
		{1001, 1}: "manufacturing", {1002, 1}: "manufacturing", {1003, 1}: "manufacturing",
		{1101, 11}: "reactions", {2003, 8}: "manufacturing", {2001, 5}: "manufacturing",
		{2001, 4}: "manufacturing",
	}, got)
}

// Node beats group beats activity beats the default, and a reserved id may be
// assigned like any profile.
func TestFacilityAssignPrecedence(t *testing.T) {
	plain := Facility{Security: "high"}
	r := facilityPlan(t, func(in *PlanInput) {
		in.Facilities = map[string]Facility{"a": plain, "b": rigged, "c": plain, "lab": plain}
		in.Assign = map[string]string{
			"activity:1": "a", "group:100": "b", "node:1003:1": "c",
			"activity:8": "lab", "activity:5": "lab", "activity:4": "lab",
			"activity:11": "reactions",
		}
	})
	require.Equal(t, map[NodeKey]string{
		{1001, 1}: "b", {1002, 1}: "a", {1003, 1}: "c",
		{1101, 11}: "reactions", {2003, 8}: "lab", {2001, 5}: "lab", {2001, 4}: "lab",
	}, facilityOf(t, r))

	// The terms follow the profile: 1001 runs in the rigged profile, 1003 in
	// a plain one, and both are group 100, which the rig takes.
	d := costPack(t, 0)
	for _, j := range r.Jobs {
		if j.Activity != 1 {
			continue
		}
		fac := map[string]Facility{"a": plain, "b": rigged, "c": plain}[j.Facility]
		want := d.FacilityTermsOpt(j.TypeID, 1, fac, j.ME, j.TE, Skills{}, TermOptions{})
		require.Equal(t, want.MaterialBlock(), j.Material, "job %s", j.ID)
		require.Equal(t, want.TimeBlock(), j.Time, "job %s", j.ID)
	}
	require.NotEqual(t, jobsOf(r, 1001)[0].Material, jobsOf(r, 1003)[0].Material)
	require.Len(t, jobsOf(r, 1001)[0].Material.Rigs, 1)
	require.Equal(t, int32(5001), jobsOf(r, 1001)[0].Material.Rigs[0].TypeID)
}

// A node selector reaches the invention, copy and research nodes: they are
// keyed by their blueprint.
func TestFacilityAssignNodeSelectorReachesSciencePlans(t *testing.T) {
	r := facilityPlan(t, func(in *PlanInput) {
		in.Facilities = map[string]Facility{"lab": {Security: "high"}}
		in.Assign = map[string]string{"node:2003:8": "lab", "node:2001:5": "lab", "node:2001:4": "lab"}
	})
	got := facilityOf(t, r)
	require.Equal(t, "lab", got[NodeKey{2003, 8}])
	require.Equal(t, "lab", got[NodeKey{2001, 5}])
	require.Equal(t, "lab", got[NodeKey{2001, 4}])
	require.Equal(t, "manufacturing", got[NodeKey{1001, 1}])
}

// The fee is priced at the job's profile: the default manufacturing facility
// has no system (no index), the assigned profile has one.
func TestFacilityFeeUsesProfile(t *testing.T) {
	in := miniInput(Target{1001, 1})
	in.Facilities = map[string]Facility{"rait": raitaru(0)}
	in.Assign = map[string]string{"activity:1": "rait"}
	r, err := Plan(costPack(t, 100), in, feeSnap())
	require.NoError(t, err)
	require.Equal(t, onlyFee(t, feePlan(t, raitaru(0), false), 1001), onlyFee(t, r, 1001))
}

// A service rule judges the profile the node runs at.
func TestFacilityServiceRuleUsesProfile(t *testing.T) {
	r := facilityPlan(t, func(in *PlanInput) {
		in.Facilities = map[string]Facility{"lab": {Security: "high", Services: []int32{}}}
		in.Assign = map[string]string{"activity:4": "lab"}
	})
	got := facilityOf(t, r)
	require.NotContains(t, got, NodeKey{2001, 4}, "the research at lab, which lists no lab, is refused")
	require.Equal(t, "manufacturing", got[NodeKey{2001, 5}], "the copy at manufacturing (services not listed) runs")
	var codes []string
	for _, w := range r.Warnings {
		codes = append(codes, w.Code)
	}
	require.Contains(t, codes, "service_missing")
}

// The stock of the profile's place serves the job.
func TestFacilityPlaceUsesProfile(t *testing.T) {
	in := miniInput(Target{1001, 1})
	in.Facilities = map[string]Facility{"there": {Security: "high", PlaceID: placeA}}
	require.Equal(t, int64(placeA), (&planner{in: in}).placeOf(PlanJob{Activity: 1, Facility: "there"}))
	require.Equal(t, int64(0), (&planner{in: in}).placeOf(PlanJob{Activity: 1, Facility: "manufacturing"}))
}

func TestFacilityAndAssignAreNotCarried(t *testing.T) {
	r := facilityPlan(t, func(in *PlanInput) {
		in.Facilities = map[string]Facility{"lab": {Security: "high"}}
		in.Assign = map[string]string{"activity:8": "lab"}
	})
	for _, w := range r.Warnings {
		require.NotEqual(t, "input_not_used", w.Code, w.Detail)
	}
}

func TestFacilityAssignRejected(t *testing.T) {
	const marker = "zqxMARKERzqx"
	ok := map[string]Facility{"lab": {Security: "high"}}
	for _, c := range []struct {
		name   string
		facs   map[string]Facility
		assign map[string]string
	}{
		{"unknown profile", ok, map[string]string{"activity:1": marker}},
		{"selector kind", ok, map[string]string{marker + ":1": "lab"}},
		{"no colon", ok, map[string]string{marker: "lab"}},
		{"activity not a number", ok, map[string]string{"activity:" + marker: "lab"}},
		{"activity unknown", ok, map[string]string{"activity:7": "lab"}},
		{"activity PI", ok, map[string]string{"activity:0": "lab"}},
		{"activity leading zero", ok, map[string]string{"activity:01": "lab"}},
		{"activity sign", ok, map[string]string{"activity:+1": "lab"}},
		{"group zero", ok, map[string]string{"group:0": "lab"}},
		{"group negative", ok, map[string]string{"group:-5": "lab"}},
		{"group leading zero", ok, map[string]string{"group:0100": "lab"}},
		{"node short", ok, map[string]string{"node:1001": "lab"}},
		{"node bad activity", ok, map[string]string{"node:1001:7": "lab"}},
		{"node type zero", ok, map[string]string{"node:0:1": "lab"}},
		{"node leading zero", ok, map[string]string{"node:01001:1": "lab"}},
		{"node trailing", ok, map[string]string{"node:1001:1:" + marker: "lab"}},
		{"reserved profile id", map[string]Facility{"manufacturing": {Security: "high"}}, nil},
		{"reserved profile id reactions", map[string]Facility{"reactions": {Security: "null"}}, nil},
		{"profile id charset", map[string]Facility{marker + " !": {Security: "high"}}, nil},
		{"profile id empty", map[string]Facility{"": {Security: "high"}}, nil},
		{"profile id long", map[string]Facility{strings.Repeat("a", 65): {Security: "high"}}, nil},
		{"profile tax", map[string]Facility{"lab": {Security: "high", TaxE4: 10001}}, nil},
		{"profile activity tax", map[string]Facility{"lab": {Security: "high", ActivityTaxE4: map[int8]int64{1: -1}}}, nil},
		{"profile system", map[string]Facility{"lab": {Security: "high", SystemID: -1}}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := miniInput(Target{1001, 1})
			in.Facilities, in.Assign = c.facs, c.assign
			_, err := Plan(loadTestPack(t, "mini.json"), in, Snapshots{})
			require.Error(t, err)
			require.True(t, errors.Is(err, ErrBadInput), err.Error())
			require.NotContains(t, err.Error(), marker)
		})
	}
	// The longest valid id and every allowed character pass.
	in := miniInput(Target{1001, 1})
	id := "Az09_:-" + strings.Repeat("x", 57)
	in.Facilities = map[string]Facility{id: {Security: "high"}}
	in.Assign = map[string]string{"activity:1": id, "activity:11": "manufacturing"}
	_, err := Plan(loadTestPack(t, "mini.json"), in, Snapshots{})
	require.NoError(t, err)
}

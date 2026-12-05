package industry

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// assignPlanner plans in and returns the planner of the kept pass.
func assignPlanner(t *testing.T, in PlanInput) *planner {
	t.Helper()
	p, err := plan(loadTestPack(t, "mini.json"), in, Snapshots{})
	require.NoError(t, err)
	return p
}

// assignInput is a T2 plan of the mini pack: 1003:1 (hull-assembly, depth 0)
// from the invention 2003:8 and the copy 2001:5 (both invention). Job
// ordinals start at 1.
func assignInput() PlanInput {
	in := miniInput(Target{1003, 1})
	in.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
	return in
}

func pinsJSON(t *testing.T, pins ...AssistPin) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(pins)
	require.NoError(t, err)
	return b
}

func jobByID(t *testing.T, p *planner, id string) *PlanJob {
	t.Helper()
	for i := range p.res.Jobs {
		if p.res.Jobs[i].ID == id {
			return &p.res.Jobs[i]
		}
	}
	t.Fatalf("no job %s", id)
	return nil
}

// D1: a pin on the job id, on the node key, on the stage, then
// assignmentUnit by node key, by stage, then none.
func TestAssignResolve(t *testing.T) {
	const hull, inv = "1003:1:1", "2003:8:1"
	type want struct {
		cid    int64
		member string
		after  int64
	}
	steps := []struct {
		name  string
		units map[string]AssignmentUnit
		pins  []AssistPin
		job   string
		want  want
	}{
		{"none", nil, nil, hull, want{}},
		{"stage unit", map[string]AssignmentUnit{"hull-assembly": {Member: "s", CharacterID: 5}}, nil, hull, want{5, "s", 0}},
		{"node unit beats stage unit", map[string]AssignmentUnit{
			"hull-assembly": {Member: "s", CharacterID: 5}, "1003:1": {Member: "n", CharacterID: 6}}, nil, hull, want{6, "n", 0}},
		{"a unit with no character gives none", map[string]AssignmentUnit{
			"hull-assembly": {Member: "s", CharacterID: 5}, "1003:1": {Member: "n"}}, nil, hull, want{0, "n", 0}},
		{"stage pin beats node unit; member from the unit", map[string]AssignmentUnit{"1003:1": {Member: "n", CharacterID: 6}},
			[]AssistPin{{Target: "hull-assembly", CharacterID: 7, StartAfter: 30}}, hull, want{7, "n", 30}},
		{"node pin beats stage pin", nil, []AssistPin{
			{Target: "hull-assembly", CharacterID: 7, StartAfter: 30}, {Target: "1003:1", CharacterID: 8, StartAfter: 40}}, hull, want{8, "", 40}},
		{"job pin beats node pin", nil, []AssistPin{
			{Target: "1003:1", CharacterID: 8, StartAfter: 40}, {Target: hull, CharacterID: 9}}, hull, want{9, "", 0}},
		{"invention stage covers the invention job", map[string]AssignmentUnit{"invention": {Member: "i", CharacterID: 11}},
			[]AssistPin{{Target: "hull-assembly", CharacterID: 7}}, inv, want{11, "i", 0}},
		{"a negative unit is ignored", map[string]AssignmentUnit{
			"hull-assembly": {Member: "s", CharacterID: 5}, "1003:1": {Member: "n", CharacterID: -1}}, nil, hull, want{5, "s", 0}},
	}
	for _, s := range steps {
		in := assignInput()
		in.AssignmentUnit = s.units
		if s.pins != nil {
			in.AssistPins = pinsJSON(t, s.pins...)
		}
		p := assignPlanner(t, in)
		cid, member, after := p.resolveChar(jobByID(t, p, s.job))
		require.Equal(t, s.want, want{cid, member, after}, s.name)
		// nodeChar is the same order without the job pin.
		j := jobByID(t, p, s.job)
		ncid, nmember := p.nodeChar(NodeKey{j.TypeID, ActivityID(j.Activity)})
		if !strings.Contains(s.name, "job pin") {
			require.Equal(t, s.want.cid, ncid, s.name)
			require.Equal(t, s.want.member, nmember, s.name)
		} else {
			require.Equal(t, int64(8), ncid, s.name)
		}
	}
}

func TestPinsDecode(t *testing.T) {
	pins, w := decodePins(nil)
	require.Nil(t, pins)
	require.Nil(t, w)
	pins, w = decodePins(json.RawMessage(` [ ] `))
	require.Empty(t, pins)
	require.Nil(t, w)
	pins, w = decodePins(json.RawMessage(`[{"target":"1003:1","characterId":5,"startAfter":7},{"target":"pi","characterId":6}]`))
	require.Nil(t, w)
	require.Equal(t, []AssistPin{{"1003:1", 5, 7}, {"pi", 6, 0}}, pins)

	const sentinel = "SENTINEL<x>"
	many := "[" + strings.Repeat(`{"target":"pi","characterId":1},`, maxAssistPins) + `{"target":"pi","characterId":1}]`
	for _, bad := range []string{
		`{}`, `null`, `"pi"`, `5`, `[1]`, `[null]`, `[] []`, `[`,
		`[{"target":"pi","characterId":1,"` + sentinel + `":1}]`,
		`[{"target":"pi","characterId":0}]`,
		`[{"target":"pi","characterId":-3}]`,
		`[{"target":"pi"}]`,
		`[{"target":"","characterId":1}]`,
		`[{"characterId":1}]`,
		`[{"target":"pi","characterId":1,"startAfter":-1}]`,
		`[{"target":"pi","characterId":1,"startAfter":` + strconv.FormatInt(maxReadyAt+1, 10) + `}]`,
		`[{"target":"` + sentinel + `","characterId":1.5}]`,
		many,
	} {
		pins, w := decodePins(json.RawMessage(bad))
		require.Nil(t, pins, bad)
		require.NotNil(t, w, bad)
		require.Equal(t, "assist_pins_invalid", w.code, bad)
		require.NotContains(t, w.detail, "SENTINEL", bad)
	}
	// The bounds are valid.
	pins, w = decodePins(json.RawMessage(`[{"target":"x","characterId":1,"startAfter":` + strconv.FormatInt(maxReadyAt, 10) + `}]`))
	require.Nil(t, w)
	require.Len(t, pins, 1)
	pins, w = decodePins(json.RawMessage("[" + strings.Repeat(`{"target":"pi","characterId":1},`, maxAssistPins-1) + `{"target":"pi","characterId":1}]`))
	require.Nil(t, w)
	require.Len(t, pins, maxAssistPins)
}

func TestStageOf(t *testing.T) {
	n := func(k NodeKind, depth int, g, c int32) *PlanNode {
		return &PlanNode{Kind: k, Depth: depth, GroupID: g, CategoryID: c}
	}
	for _, c := range []struct {
		n    *PlanNode
		pi   PIPolicy
		want string
	}{
		{n(KindInvention, 3, 0, 0), "", "invention"},
		{n(KindCopy, 4, 0, 0), "", "invention"},
		{n(KindReaction, 2, 0, 0), "", "reactions"},
		{n(KindSchematic, 2, 0, 0), PIPlanned, "pi"},
		{n(KindSchematic, 2, 0, 0), PIBought, ""},
		{n(KindSchematic, 2, 0, 0), "", ""},
		{n(KindManufacturing, 0, 873, 6), "", "hull-assembly"},
		{n(KindManufacturing, 1, 873, 17), "", "capital-components"},
		{n(KindManufacturing, 1, 913, 17), "", "capital-components"},
		{n(KindManufacturing, 1, 334, 17), "", "components"},
		{n(KindManufacturing, 1, 332, 17), "", "components"},
		{n(KindManufacturing, 1, 1136, 17), "", "components"},
		{n(KindManufacturing, 1, 25, 6), "", "components"},
		{n(KindManufacturing, 1, 18, 4), "", ""},
		{n(KindLeaf, 1, 334, 17), "", ""},
		{n(KindResearch, 0, 0, 0), "", ""},
	} {
		require.Equal(t, c.want, stageOf(c.n, c.pi), "%+v %s", *c.n, c.pi)
	}
	// Every stage stageOf gives is a stage name.
	for _, s := range []string{"invention", "pi", "reactions", "components", "capital-components", "hull-assembly"} {
		require.True(t, isStage(s), s)
	}
	require.False(t, isStage(""))
	require.False(t, isStage("Invention"))
}

// stages.json is the engine's own C8 table test (no copy in the plugin).
func TestStageTable(t *testing.T) {
	raw, err := os.ReadFile("testdata/stages.json")
	require.NoError(t, err)
	var rows []struct {
		Kind       NodeKind `json:"kind"`
		Depth      int      `json:"depth"`
		GroupID    int32    `json:"groupId"`
		CategoryID int32    `json:"categoryId"`
		PI         PIPolicy `json:"pi"`
		Stage      string   `json:"stage"`
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	require.NoError(t, dec.Decode(&rows))
	require.GreaterOrEqual(t, len(rows), 20)
	seen := map[string]bool{}
	for i, r := range rows {
		n := PlanNode{Kind: r.Kind, Depth: r.Depth, GroupID: r.GroupID, CategoryID: r.CategoryID}
		require.Equal(t, r.Stage, stageOf(&n, r.PI), "row %d", i)
		seen[r.Stage] = true
	}
	for _, s := range stageNames {
		require.True(t, seen[s], "no row gives %s", s)
	}
	require.True(t, seen[""], "no row gives no stage")
}

// Every node of a plan carries its stage.
func TestPlanNodeStage(t *testing.T) {
	in := assignInput()
	in.Targets = TargetInputs(Target{1003, 1}, Target{1101, 5}, Target{1201, 10})
	p := assignPlanner(t, in)
	got := map[string]string{}
	for _, n := range p.res.Nodes {
		got[fmt.Sprint(n.Key.Type, ":", n.Key.Activity)] = n.Stage
	}
	require.Equal(t, "hull-assembly", got["1003:1"])
	require.Equal(t, "invention", got["2003:8"])
	require.Equal(t, "invention", got["2001:5"])
	require.Equal(t, "reactions", got["1101:11"])
	require.Equal(t, "pi", got["1201:0"])
	require.Equal(t, "", got["3006:0"])
	// PI bought: no PI node and no pi stage.
	in.PI = PIBought
	for _, n := range assignPlanner(t, in).res.Nodes {
		require.NotEqual(t, "pi", n.Stage)
	}
}

func TestAssignWarnings(t *testing.T) {
	const sentinel = "SENTINEL<x>"
	codes := func(r *PlanResult) []string {
		var out []string
		for _, w := range r.Warnings {
			if w.Code != "rule_unverified" && w.Code != "blueprint_assumed" && w.Code != "product_pick_default" {
				out = append(out, w.Code+"|"+w.Node+"|"+w.JobID+"|"+w.Severity)
			}
			require.NotContains(t, w.Detail, "SENTINEL")
			require.NotContains(t, w.Node, "SENTINEL")
			require.NotContains(t, w.JobID, "SENTINEL")
		}
		return out
	}
	d := loadTestPack(t, "mini.json")
	run := func(mod func(*PlanInput)) []string {
		in := assignInput()
		mod(&in)
		r, err := Plan(d, in, Snapshots{})
		require.NoError(t, err)
		return codes(r)
	}
	// assignmentUnit and assistPins are read: no input_not_used.
	require.Empty(t, run(func(in *PlanInput) {
		in.AssignmentUnit = map[string]AssignmentUnit{"1003:1": {Member: sentinel, CharacterID: 5}, "pi": {Member: "x"}}
		in.AssistPins = json.RawMessage(`[]`)
	}))
	// Too many entries: the map is ignored with one warning.
	require.Equal(t, []string{"assignment_invalid|||warn"}, run(func(in *PlanInput) {
		in.AssignmentUnit = map[string]AssignmentUnit{}
		for i := 0; i <= maxAssignmentUnits; i++ {
			in.AssignmentUnit[sentinel+strconv.Itoa(i)] = AssignmentUnit{CharacterID: 1}
		}
	}))
	// A negative character: that entry is ignored.
	require.Equal(t, []string{"assignment_invalid|||warn"}, run(func(in *PlanInput) {
		in.AssignmentUnit = map[string]AssignmentUnit{"1003:1": {Member: sentinel, CharacterID: -1}}
	}))
	// Unknown keys, by kind, never echoed: a node key not in the plan and a
	// key that is neither a node key nor a stage.
	require.Equal(t, []string{"assignment_key_unknown|||warn", "assignment_key_unknown|||warn"}, run(func(in *PlanInput) {
		in.AssignmentUnit = map[string]AssignmentUnit{"1101:11": {CharacterID: 5}, sentinel: {CharacterID: 5}, "components": {CharacterID: 5}}
	}))
	// A bad pin list warns once and drops every pin.
	require.Equal(t, []string{"assist_pins_invalid|||warn"}, run(func(in *PlanInput) {
		in.AssistPins = json.RawMessage(`{}`)
	}))
	// Pin targets that name nothing of this plan: a job, a node, a stage
	// with no node, a stage name that is not one.
	require.Equal(t, []string{"pin_target_unknown|||warn", "pin_target_unknown|||warn", "pin_target_unknown|||warn", "pin_target_unknown|||warn"},
		run(func(in *PlanInput) {
			in.AssistPins = pinsJSON(t, AssistPin{Target: "1003:1:9", CharacterID: 5}, AssistPin{Target: "1101:11", CharacterID: 5},
				AssistPin{Target: "reactions", CharacterID: 5}, AssistPin{Target: sentinel, CharacterID: 5})
		}))
	// A duplicate target: the first wins, the later warns.
	require.Equal(t, []string{"pin_duplicate|||warn"}, run(func(in *PlanInput) {
		in.AssistPins = pinsJSON(t, AssistPin{Target: "1003:1", CharacterID: 5}, AssistPin{Target: "1003:1", CharacterID: 6})
	}))
	// A pin naming another character than the assignment: info, per node
	// (a job pin: per job).
	require.Equal(t, []string{"pin_overrides_assignment|1003:1||info", "pin_overrides_assignment|2003:8|2003:8:1|info"}, run(func(in *PlanInput) {
		in.AssignmentUnit = map[string]AssignmentUnit{"hull-assembly": {CharacterID: 5}, "invention": {CharacterID: 5}}
		in.AssistPins = pinsJSON(t, AssistPin{Target: "1003:1", CharacterID: 6}, AssistPin{Target: "2003:8:1", CharacterID: 6},
			AssistPin{Target: "2001:5", CharacterID: 5})
	}))
	// Severities are registered.
	for c, s := range map[string]string{"assignment_invalid": SeverityWarn, "assignment_key_unknown": SeverityWarn,
		"assist_pins_invalid": SeverityWarn, "pin_target_unknown": SeverityWarn, "pin_duplicate": SeverityWarn,
		"pin_overrides_assignment": SeverityInfo} {
		require.Equal(t, s, warningSeverity[c], c)
	}
}

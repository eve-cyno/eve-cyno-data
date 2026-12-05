//go:build industrypack

package industry

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry/embedded"
	"eve-cyno.dev/go/data/industry/golden"
)

// G-real for Assist (plan task 3.3): the layer-5 properties P1-P8 on the five
// layer-7 targets of the real pack, with three synthetic characters, and the
// run time of the Avatar with 3 and with maxAssistCharacters characters.

// Facility types of the golden setups (SDE type ids), as oracle_layer7_test.go.
const (
	realRaitaru int32 = 35825
	realAzbel   int32 = 35826
	realSotiyo  int32 = 35827
	realTatara  int32 = 35836
)

// realAssistBound is the native run-time bound of one Assist call on the
// Avatar (plan task 3.3).
const realAssistBound = 60 * time.Second

// realCases are layer7Cases (oracle_layer7_test.go, package industry_test)
// rebuilt in this package, which the property helpers live in: every skill at
// 5, PI bought, null security, the target's own manufacturing structure, a
// Tatara for the reactions.
func realCases(t testing.TB) []struct {
	name string
	in   PlanInput
} {
	sk := Skills{Industry: 5, AdvancedIndustry: 5, Reactions: 5, Science: 5, Research: 5, Metallurgy: 5, Levels: realTimeSkillLevels(t, 5)}
	mk := func(typ int32, qty int64, mfg int32) PlanInput {
		in := PlanInput{
			Targets:       []TargetInput{{TypeID: typ, Quantity: qty}},
			PI:            PIBought,
			Manufacturing: Facility{StructureTypeID: mfg, Security: "null"},
			Reactions:     Facility{StructureTypeID: realTatara, Security: "null"},
			Skills:        sk,
		}
		if mfg == realSotiyo {
			in.Manufacturing.SovUpgradeConfirmed = true
		}
		return in
	}
	ish := mk(12005, 10, realRaitaru)
	ish.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
	return []struct {
		name string
		in   PlanInput
	}{
		{"avatar", mk(11567, 1, realSotiyo)},
		{"nyx", mk(23913, 1, realSotiyo)},
		{"revelation", mk(19720, 1, realAzbel)},
		{"ishtar", ish},
		{"fermionic", mk(17317, 20000, realRaitaru)},
	}
}

// realTimeSkillLevels sets every skill that carries a manufacturing time
// bonus in the embedded pack to lv (l7TimeSkillLevels at a chosen level).
func realTimeSkillLevels(t testing.TB, lv int64) map[int32]int64 {
	zr, err := gzip.NewReader(bytes.NewReader(embedded.Pack))
	require.NoError(t, err)
	raw, err := io.ReadAll(zr)
	require.NoError(t, err)
	var pk Pack
	require.NoError(t, json.Unmarshal(raw, &pk))
	out := map[int32]int64{}
	for _, bp := range pk.Blueprints {
		for _, a := range bp.Acts {
			for _, ts := range a.TimeSkills {
				out[ts.Type] = lv
			}
		}
	}
	return out
}

// realChars are the three synthetic characters: 101 with the input's skills
// and 11 slots of each family; 102 with every skill one level lower and
// fewer slots; 103 with no skills entry (skills_unknown) and slots of which
// some are busy (busyUntil).
func realChars(in PlanInput, lower map[int32]int64) (Snapshots, []AssistCharacter) {
	snap := Snapshots{
		Skills: map[int64]Skills{
			101: in.Skills,
			102: {Industry: 4, AdvancedIndustry: 4, Reactions: 4, Science: 4, Research: 4, Metallurgy: 4, Levels: lower},
		},
		Slots: map[int64]SlotCount{
			101: {Manufacturing: 11, Science: 11, Reactions: 11},
			102: {Manufacturing: 5, Science: 3, Reactions: 2},
			103: {Manufacturing: 10, Science: 5, Reactions: 5},
		},
		BusyUntil: map[int64]SlotBusy{
			103: {Manufacturing: []int64{3600, 86400, 3 * 86400}, Reactions: []int64{7200}},
		},
	}
	return snap, []AssistCharacter{{CharacterID: 101, Member: "m1"}, {CharacterID: 102, Member: "m2"}, {CharacterID: 103, Member: "m3"}}
}

// realManyChars are maxAssistCharacters characters: skills at 5, 4 or
// unknown, 1 to 11 slots of each family, every fourth with busy slots.
func realManyChars(in PlanInput, lower map[int32]int64) (Snapshots, []AssistCharacter) {
	snap := Snapshots{Skills: map[int64]Skills{}, Slots: map[int64]SlotCount{}, BusyUntil: map[int64]SlotBusy{}}
	var chars []AssistCharacter
	for i := int64(0); i < maxAssistCharacters; i++ {
		c := 2000 + i
		switch i % 3 {
		case 0:
			snap.Skills[c] = in.Skills
		case 1:
			snap.Skills[c] = Skills{Industry: 4, AdvancedIndustry: 4, Reactions: 4, Science: 4, Research: 4, Metallurgy: 4, Levels: lower}
		}
		n := 1 + i%11
		snap.Slots[c] = SlotCount{Manufacturing: n, Science: 1 + (i+3)%11, Reactions: 1 + (i+7)%11}
		if i%4 == 0 {
			snap.BusyUntil[c] = SlotBusy{Manufacturing: []int64{3600 * (1 + i%24)}}
		}
		chars = append(chars, AssistCharacter{CharacterID: c, Member: "m"})
	}
	return snap, chars
}

func realLoad(t *testing.T) *Data {
	t.Helper()
	d, err := LoadPack(embedded.Pack)
	require.NoError(t, err)
	golden.SkipIfBuildMoved(t, d.SDEBuild())
	return d
}

// singleWon is whether the result is the single-character schedule.
func singleWon(r *AssistResult) bool {
	for _, p := range r.Proposals {
		if slices.Contains(reasonCodes(p.Reasons), "single_character") {
			return true
		}
	}
	return false
}

// realPerChar counts the assign proposals of each character.
func realPerChar(r *AssistResult) map[int64]int {
	out := map[int64]int{}
	for _, p := range r.Proposals {
		if p.Kind == "assign" {
			out[p.Pin.CharacterID]++
		}
	}
	return out
}

// TestLayer5AssistReal runs P1-P8 on each layer-7 target with the three
// synthetic characters.
func TestLayer5AssistReal(t *testing.T) {
	d := realLoad(t)
	wins := 0
	cases := realCases(t)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			snap, chars := realChars(tc.in, realTimeSkillLevels(t, 4))
			ai := AssistInput{Input: tc.in, Snapshots: snap, Characters: chars}
			start := time.Now()
			r, err := Assist(d, ai)
			took := time.Since(start)
			require.NoError(t, err)
			if singleWon(r) {
				wins++
			}
			t.Logf("%s: %d proposals (assign per character %v), %d unplaced, finish %d all %d single %d (character %d), single wins %v, %v",
				tc.name, len(r.Proposals), realPerChar(r), len(r.Unplaced), r.Finish, r.FinishAll, r.FinishSingle, r.SingleCharacterID, singleWon(r), took)
			require.NotEmpty(t, r.Proposals, "the characters must be offered work")

			// P1, P2 on the accepted plan and on the input with busy pools.
			acc, err := Plan(d, assistAccepted(t, ai.Input, r), ai.Snapshots)
			require.NoError(t, err)
			require.Positive(t, l5PoolCheck(t, &ai.Snapshots, acc), "the accepted plan must use pools")
			l5PrefixCheck(t, acc)
			// P3: every accepted proposal pinned at a startAfter before its
			// inputs gives warnings, never an error, and P1, P2 still hold.
			conflict := ai.Input
			conflict.AssistPins = realConflictPins(t, ai.Input, r, acc)
			cr, err := Plan(d, conflict, ai.Snapshots)
			require.NoError(t, err)
			seen := map[string]int{}
			l5PinConflictCheck(t, conflict, cr, seen)
			require.Positive(t, seen["pin_dependency_conflict"], "the conflicting pins must warn")
			l5PoolCheck(t, &ai.Snapshots, cr)
			l5PrefixCheck(t, cr)
			// P4 on the unassigned input.
			l5ListEqualsCheck(t, d, ai.Input, Snapshots{})
			// P5, P6, P7, P8.
			counts := map[string]int{}
			assistFitsCheck(t, d, ai, r, counts)
			require.Positive(t, counts["has_skills"], "101 and 102 have skills entries")
			assistSingleCheck(t, d, ai, r)
			assistBytesCheck(t, d, ai, r)
			assistCodesCheck(t, r, "")
			assistSentinelCheck(t, d, ai, "SENTINEL-7c1e")
		})
	}
	t.Logf("single_character won %d of %d targets", wins, len(cases))
}

// realConflictPins are the input's pins plus every assign proposal whose node
// starts after 1 s in the accepted plan, with a startAfter of 1 second. The
// first start can be late because its inputs end later or because it waits
// for a slot, so the pin is only a candidate for a conflict, not a certain one.
func realConflictPins(t testing.TB, in PlanInput, r *AssistResult, acc *PlanResult) json.RawMessage {
	pins, _ := decodePins(in.AssistPins)
	starts := map[string]int64{}
	for _, j := range acc.Jobs {
		k := nodeText(jobNode(j))
		if s, ok := starts[k]; !ok || j.Start < s {
			starts[k] = j.Start
		}
	}
	for _, p := range r.Proposals {
		if p.Kind == "assign" && starts[p.Pin.Target] > 1 {
			pin := p.Pin
			pin.StartAfter = 1
			pins = append(pins, pin)
		}
	}
	b, err := json.Marshal(pins)
	require.NoError(t, err)
	return b
}

// TestLayer5AssistRealTime is the run-time bound on the Avatar: under
// realAssistBound natively with 3 characters and with maxAssistCharacters.
func TestLayer5AssistRealTime(t *testing.T) {
	d := realLoad(t)
	in := realCases(t)[0].in
	lower := realTimeSkillLevels(t, 4)
	for _, n := range []string{"3", "200"} {
		snap, chars := realChars(in, lower)
		if n == "200" {
			snap, chars = realManyChars(in, lower)
		}
		ai := AssistInput{Input: in, Snapshots: snap, Characters: chars}
		start := time.Now()
		r, err := Assist(d, ai)
		took := time.Since(start)
		require.NoError(t, err)
		var budget bool
		for _, w := range r.Warnings {
			budget = budget || w.Code == "assist_budget_exhausted"
		}
		t.Logf("avatar with %s characters: %v; %d proposals on %d characters, %d unplaced, finishAll %d single %d, single wins %v, budget exhausted %v",
			n, took, len(r.Proposals), len(realPerChar(r)), len(r.Unplaced), r.FinishAll, r.FinishSingle, singleWon(r), budget)
		require.Less(t, took, realAssistBound, "avatar with %s characters", n)
		assistCodesCheck(t, r, "")
	}
}

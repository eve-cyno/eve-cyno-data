package industry

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// assistRun runs Assist on a test pack.
func assistRun(t *testing.T, pack string, in AssistInput) *AssistResult {
	t.Helper()
	r, err := Assist(loadTestPack(t, pack), in)
	require.NoError(t, err)
	return r
}

// assistAccepted is the input with every proposal of r accepted: the decoded
// pins of in, then each proposal's pin (spec 11: accepting a proposal
// appends its pin to assistPins).
func assistAccepted(t testing.TB, in PlanInput, r *AssistResult) PlanInput {
	t.Helper()
	pins, note := decodePins(in.AssistPins)
	require.Nil(t, note, "the accepted input needs valid assistPins")
	for _, pr := range r.Proposals {
		pins = append(pins, pr.Pin)
	}
	b, err := json.Marshal(pins)
	require.NoError(t, err)
	in.AssistPins = b
	return in
}

// assistOf is the proposal of a kind for a target, or nil.
func assistOf(r *AssistResult, kind, target string) *AssistProposal {
	for i := range r.Proposals {
		if r.Proposals[i].Kind == kind && r.Proposals[i].Pin.Target == target {
			return &r.Proposals[i]
		}
	}
	return nil
}

// reasonCodes lists the codes of a reason list.
func reasonCodes(rs []AssistReason) []string {
	out := []string{}
	for _, r := range rs {
		out = append(out, r.Code)
	}
	return out
}

func assistChars(ids ...int64) []AssistCharacter {
	out := make([]AssistCharacter, len(ids))
	for i, id := range ids {
		out[i] = AssistCharacter{CharacterID: id, Member: "m" + strings.Repeat("x", i%3)}
	}
	return out
}

func TestAssistValidate(t *testing.T) {
	d := loadTestPack(t, "mini-assist.json")
	in := miniInput(Target{1001, 10})
	bad := func(chars []AssistCharacter) {
		t.Helper()
		_, err := Assist(d, AssistInput{Input: in, Characters: chars})
		require.True(t, errors.Is(err, ErrBadInput), "%v", err)
	}
	bad(nil)
	bad([]AssistCharacter{})
	many := make([]AssistCharacter, maxAssistCharacters+1)
	for i := range many {
		many[i] = AssistCharacter{CharacterID: int64(i + 1), Member: "m"}
	}
	bad(many)
	bad([]AssistCharacter{{CharacterID: 0, Member: "m"}})
	bad([]AssistCharacter{{CharacterID: -1, Member: "m"}})
	bad([]AssistCharacter{{CharacterID: 5, Member: "m"}, {CharacterID: 5, Member: "n"}})
	bad([]AssistCharacter{{CharacterID: 5, Member: ""}})
	bad([]AssistCharacter{{CharacterID: 5, Member: strings.Repeat("x", 65)}})
	// A bad plan input is the plan's error.
	_, err := Assist(d, AssistInput{Input: miniInput(Target{1001, -1}), Characters: assistChars(5)})
	require.True(t, errors.Is(err, ErrBadInput), "%v", err)
	// The edges pass.
	_, err = Assist(d, AssistInput{Input: in, Characters: []AssistCharacter{{CharacterID: 5, Member: strings.Repeat("x", 64)}}})
	require.NoError(t, err)
	_, err = Assist(d, AssistInput{Input: in, Characters: many[:maxAssistCharacters]})
	require.NoError(t, err)
}

// Invalid assistPins make Assist a bad request (coordinator ruling Q-B,
// 2026-12-05): accepting a proposal appends to the list, and Plan drops an
// invalid list whole, so no proposal could be accepted. Plan itself only
// warns (assist_pins_invalid). The error names no caller text.
func TestAssistPinsInvalid(t *testing.T) {
	d := loadTestPack(t, "mini-assist.json")
	for _, raw := range []string{`null`, `{}`, `[1]`, `[{"target":""}]`, `[{"target":"SENTINEL-7c1e","characterId":0}]`, `[{"target":"x","characterId":1,"zz":1}]`, `[] []`} {
		in := miniInput(Target{1001, 10})
		in.AssistPins = json.RawMessage(raw)
		_, err := Assist(d, AssistInput{Input: in, Characters: assistChars(90)})
		require.ErrorIs(t, err, ErrBadInput, raw)
		require.Contains(t, err.Error(), "assistPins", raw)
		require.NotContains(t, err.Error(), "SENTINEL", raw)
		p, err := Plan(d, in, Snapshots{})
		require.NoError(t, err, raw)
		require.Len(t, warnCodes(p, "assist_pins_invalid"), 1, raw)
	}
	// Absent and empty lists are valid.
	for _, raw := range []string{``, `[]`} {
		in := miniInput(Target{1001, 10})
		in.AssistPins = json.RawMessage(raw)
		_, err := Assist(d, AssistInput{Input: in, Characters: assistChars(90)})
		require.NoError(t, err, raw)
	}
}

// Accepting each proposal in turn (appending its pin to a valid assistPins
// list) and re-planning reproduces FinishAll once all are in, whatever the
// order of acceptance.
func TestAssistAcceptEachPin(t *testing.T) {
	d := loadTestPack(t, "mini-assist.json")
	in := miniInput(Target{1001, 40}, Target{1002, 10}, Target{1003, 1})
	in.AssistPins = pinsJSON(t, AssistPin{Target: "1002:1", CharacterID: 92})
	snap := Snapshots{
		Skills: map[int64]Skills{90: {Industry: 4}, 91: {Industry: 5, AdvancedIndustry: 1}},
		Slots:  map[int64]SlotCount{90: {Manufacturing: 1}, 91: {Manufacturing: 1}},
	}
	r := assistRun(t, "mini-assist.json", AssistInput{Input: in, Snapshots: snap, Characters: assistChars(91, 90)})
	require.NotEmpty(t, r.Proposals)
	for _, order := range [][]int{ascending(len(r.Proposals)), descending(len(r.Proposals))} {
		acc := in
		pins, note := decodePins(acc.AssistPins)
		require.Nil(t, note)
		for _, i := range order {
			pins = append(pins, r.Proposals[i].Pin)
			b, err := json.Marshal(pins)
			require.NoError(t, err)
			acc.AssistPins = b
			p, err := Plan(d, acc, snap)
			require.NoError(t, err)
			require.Empty(t, warnCodes(p, "assist_pins_invalid"))
			require.Empty(t, warnCodes(p, "pin_duplicate"))
			if len(pins) == len(r.Proposals)+1 {
				require.Equal(t, r.FinishAll, p.Makespan, "order %v", order)
			}
		}
	}
}

func ascending(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	return out
}

func descending(n int) []int {
	out := ascending(n)
	slices.Reverse(out)
	return out
}

func TestAssistAssignsAll(t *testing.T) {
	in := miniInput(Target{1001, 10}, Target{1002, 10})
	snap := Snapshots{Skills: map[int64]Skills{90: {Industry: 1}}, Slots: map[int64]SlotCount{90: {Manufacturing: 1}}}
	ai := AssistInput{Input: in, Snapshots: snap, Characters: []AssistCharacter{{CharacterID: 90, Member: "m90"}}}
	r := assistRun(t, "mini-assist.json", ai)
	base, err := Plan(loadTestPack(t, "mini-assist.json"), in, snap)
	require.NoError(t, err)
	require.Equal(t, EngineVersion, r.EngineVersion)
	require.Equal(t, base.PackSHA256, r.PackSHA256)
	require.Equal(t, base.Makespan, r.Finish)
	for _, k := range []string{"1001:1", "1002:1"} {
		p := assistOf(r, "assign", k)
		require.NotNil(t, p, k)
		require.Equal(t, int64(90), p.Pin.CharacterID)
		require.Zero(t, p.Pin.StartAfter)
		require.Equal(t, "m90", p.Member)
		require.Zero(t, p.FinishChange, "no other character")
		require.Contains(t, reasonCodes(p.Reasons), "only_candidate")
	}
	require.Empty(t, r.Unplaced)
	// One slot runs both nodes one after the other: later than the
	// unlimited plan, and still proposed.
	require.Greater(t, r.FinishAll, r.Finish)
	require.Equal(t, r.FinishAll-r.Finish, r.FinishChange)
	require.Equal(t, r.FinishAll, r.FinishSingle)
	require.Equal(t, int64(90), r.SingleCharacterID)
	acc, err := Plan(loadTestPack(t, "mini-assist.json"), assistAccepted(t, in, r), snap)
	require.NoError(t, err)
	require.Equal(t, r.FinishAll, acc.Makespan)
	require.Empty(t, warnCodes(acc, "pin_slot_conflict"))
	for _, j := range acc.Jobs {
		require.Equal(t, int64(90), j.CharacterID, j.ID)
	}
	require.NotNil(t, r.Proposals)
	require.NotNil(t, r.Unplaced)
	require.NotNil(t, r.Warnings)
}

func TestAssistUnplaced(t *testing.T) {
	in := miniInput(Target{1001, 10})
	run := func(snap Snapshots, ids ...int64) AssistUnplaced {
		t.Helper()
		r := assistRun(t, "mini-assist.json", AssistInput{Input: in, Snapshots: snap, Characters: assistChars(ids...)})
		require.Nil(t, assistOf(r, "assign", "1001:1"))
		require.Len(t, r.Unplaced, 1)
		require.Equal(t, "1001:1", r.Unplaced[0].Target)
		return r.Unplaced[0]
	}
	snap := Snapshots{
		Skills: map[int64]Skills{90: {}, 91: {Industry: 5}},
		Slots:  map[int64]SlotCount{90: {Manufacturing: 1}, 91: {Science: 2}},
	}
	// 90 has a pool and misses Industry (3380) at 1.
	u := run(snap, 90)
	require.Equal(t, int64(90), u.CharacterID)
	require.Equal(t, []AssistReason{{Code: "no_skill", SkillIDs: []int32{3380}}}, u.Reasons)
	// 91 has the skills and 0 manufacturing slots.
	u = run(snap, 91)
	require.Zero(t, u.CharacterID)
	require.Equal(t, []AssistReason{{Code: "no_pool"}}, u.Reasons)
	// Both kinds, no_skill first.
	u = run(snap, 91, 90)
	require.Equal(t, int64(90), u.CharacterID)
	require.Equal(t, []AssistReason{{Code: "no_skill", SkillIDs: []int32{3380}}, {Code: "no_pool"}}, u.Reasons)
	// The closest of two characters with pools: the fewest missing skills,
	// tie the lowest id.
	in = miniInput(Target{1003, 1})
	snap = Snapshots{
		Skills: map[int64]Skills{92: {AdvancedIndustry: 1}, 93: {}, 94: {Industry: 5}},
		Slots:  map[int64]SlotCount{92: {Manufacturing: 1}, 93: {Manufacturing: 1}, 94: {Manufacturing: 1}},
	}
	r := assistRun(t, "mini-assist.json", AssistInput{Input: in, Snapshots: snap, Characters: assistChars(93, 92, 94)})
	var got *AssistUnplaced
	for i := range r.Unplaced {
		if r.Unplaced[i].Target == "1003:1" {
			got = &r.Unplaced[i]
		}
	}
	require.NotNil(t, got)
	require.Equal(t, int64(92), got.CharacterID, "92 and 94 miss one skill each; 93 misses two")
	require.Equal(t, []AssistReason{{Code: "no_skill", SkillIDs: []int32{3380}}}, got.Reasons)
}

func TestAssistSingleBaseline(t *testing.T) {
	// 1001:1 (one job of 24000 s untrained) and 1003:1 (1200 s) wait for
	// nothing. 90 (Industry 4) cannot run 1003:1; 91 (Industry 5, Advanced
	// Industry 1) runs both, faster. Per-unit scheduling gives 1001:1 to 91,
	// and 1003:1 then waits for 91's one slot; the single-character schedule
	// of 90 (1001:1 on 90, 1003:1 stays on 91) ends sooner and wins.
	in := miniInput(Target{1001, 40}, Target{1003, 1})
	snap := Snapshots{
		Skills: map[int64]Skills{90: {Industry: 4}, 91: {Industry: 5, AdvancedIndustry: 1}},
		Slots:  map[int64]SlotCount{90: {Manufacturing: 1}, 91: {Manufacturing: 1}},
	}
	d := loadTestPack(t, "mini-assist.json")
	ai := AssistInput{Input: in, Snapshots: snap, Characters: assistChars(91, 90)}
	r := assistRun(t, "mini-assist.json", ai)
	require.Equal(t, int64(90), r.SingleCharacterID)
	require.Equal(t, r.FinishSingle, r.FinishAll)
	p := assistOf(r, "assign", "1001:1")
	require.NotNil(t, p)
	require.Equal(t, int64(90), p.Pin.CharacterID)
	require.Contains(t, reasonCodes(p.Reasons), "single_character")
	require.NotContains(t, reasonCodes(p.Reasons), "earliest_finish")
	require.Greater(t, p.FinishChange, int64(0), "90 ends 1001:1 later than 91 would")
	q := assistOf(r, "assign", "1003:1")
	require.NotNil(t, q)
	require.Equal(t, int64(91), q.Pin.CharacterID)
	require.Equal(t, []string{"only_candidate"}, reasonCodes(q.Reasons)[:1])
	acc, err := Plan(d, assistAccepted(t, in, r), snap)
	require.NoError(t, err)
	require.Equal(t, r.FinishAll, acc.Makespan)

	// The per-unit schedule, recomputed: later than the single one.
	perUnit := in
	perUnit.AssistPins = pinsJSON(t, AssistPin{Target: "1001:1", CharacterID: 91}, AssistPin{Target: "1003:1", CharacterID: 91})
	pu, err := Plan(d, perUnit, snap)
	require.NoError(t, err)
	require.Greater(t, pu.Makespan, r.FinishAll)

	// The tie: one character, so the single schedule is the per-unit one,
	// and the per-unit one is returned (no single_character).
	ai.Characters = assistChars(91)
	r = assistRun(t, "mini-assist.json", ai)
	require.Equal(t, r.FinishSingle, r.FinishAll)
	require.Equal(t, int64(91), r.SingleCharacterID)
	require.Equal(t, pu.Makespan, r.FinishAll)
	for _, p := range r.Proposals {
		require.NotContains(t, reasonCodes(p.Reasons), "single_character")
	}
}

// The per-unit trial ranks a character by the unit's own end first and the
// trial makespan second (3.5 step 4). 1002:1 (6000 s) is pinned to 90, which
// has one manufacturing slot; 91's one slot is busy until 1000. The unit
// 1001:1 (24000 s, the larger bottom level, so placed before 1002:1) ends at
// 24000 on 90 and pushes 1002:1 to 30000; on 91 it ends at 25000 and 1002:1
// ends at 6000. The unit's end picks 90 (makespan 30000); the single-character
// schedule of 91 (makespan 25000) then wins. A trial ranked by makespan first
// would pick 91 in the per-unit pass, with earliest_finish and no
// single_character.
func TestAssistUnitEndBeforeMakespan(t *testing.T) {
	in := miniInput(Target{1001, 40}, Target{1002, 10})
	in.AssistPins = pinsJSON(t, AssistPin{Target: "1002:1", CharacterID: 90})
	snap := Snapshots{
		Slots:     map[int64]SlotCount{90: {Manufacturing: 1}, 91: {Manufacturing: 1}},
		BusyUntil: map[int64]SlotBusy{91: {Manufacturing: []int64{1000}}},
	}
	r := assistRun(t, "mini-assist.json", AssistInput{Input: in, Snapshots: snap, Characters: assistChars(90, 91)})
	require.Equal(t, int64(91), r.SingleCharacterID)
	require.Equal(t, int64(25000), r.FinishSingle)
	require.Equal(t, int64(25000), r.FinishAll)
	p := assistOf(r, "assign", "1001:1")
	require.NotNil(t, p)
	require.Equal(t, int64(91), p.Pin.CharacterID)
	require.Equal(t, []string{"single_character", "free_slots"}, reasonCodes(p.Reasons)[:2])
	require.Equal(t, int64(1000), p.Reasons[1].Seconds, "91's slot frees at 1000")
	require.Equal(t, int64(1000), p.FinishChange, "25000 on 91 against 24000 on 90")
}

// A user startAfter pin that the proposals delay raises assist_pin_delayed
// (coordinator ruling Q-A, 2026-12-05; the layer 5 seed 277 shape). 1002:1
// is pinned to 90 with startAfter 1000; 90 has one manufacturing slot and is
// the only character, so 1001:1 (24000 s, ready at 0) goes to it and holds
// the slot until 24000. The base plan starts 1002:1 at 1000; the accepted
// plan starts it at 24000, a pin_slot_conflict that the warning names.
func TestAssistPinDelayed(t *testing.T) {
	d := loadTestPack(t, "mini-assist.json")
	in := miniInput(Target{1001, 40}, Target{1002, 10})
	in.AssistPins = pinsJSON(t, AssistPin{Target: "1002:1", CharacterID: 90, StartAfter: 1000})
	snap := Snapshots{Slots: map[int64]SlotCount{90: {Manufacturing: 1}}}
	ai := AssistInput{Input: in, Snapshots: snap, Characters: assistChars(90)}
	base, err := Plan(d, in, snap)
	require.NoError(t, err)
	require.Empty(t, warnCodes(base, "pin_slot_conflict"))
	r := assistRun(t, "mini-assist.json", ai)
	require.NotNil(t, assistOf(r, "assign", "1001:1"))
	acc, err := Plan(d, assistAccepted(t, in, r), snap)
	require.NoError(t, err)
	conf := warnCodes(acc, "pin_slot_conflict")
	require.Len(t, conf, 1)
	var got []PlanWarning
	for _, w := range r.Warnings {
		if w.Code == "assist_pin_delayed" {
			got = append(got, w)
		}
	}
	require.Len(t, got, 1)
	require.Equal(t, SeverityWarn, got[0].Severity)
	require.Equal(t, conf[0].JobID, got[0].JobID)
	require.Equal(t, "1002:1", got[0].Node)
	require.Equal(t, int32(1002), got[0].TypeID)
	require.Equal(t, "started 23000 s after its inputs and startAfter", got[0].Detail)
	assistSingleCheck(t, d, ai, r)

	// The same pin with 90 free of 1001:1 (a second character takes it):
	// nothing is delayed.
	snap.Slots[91] = SlotCount{Manufacturing: 1}
	ai = AssistInput{Input: in, Snapshots: snap, Characters: assistChars(91)}
	r = assistRun(t, "mini-assist.json", ai)
	for _, w := range r.Warnings {
		require.NotEqual(t, "assist_pin_delayed", w.Code)
	}
	assistSingleCheck(t, d, ai, r)

	// A pin the base plan already delays is no new delay: 90's slot is busy
	// until 5000, so 1002:1 (startAfter 1) waits in the base plan too, and
	// its pin_slot_conflict is not Assist's doing, however long it grows.
	snap = Snapshots{Slots: map[int64]SlotCount{90: {Manufacturing: 1}},
		BusyUntil: map[int64]SlotBusy{90: {Manufacturing: []int64{5000}}}}
	in.AssistPins = pinsJSON(t, AssistPin{Target: "1002:1", CharacterID: 90, StartAfter: 1})
	ai = AssistInput{Input: in, Snapshots: snap, Characters: assistChars(90)}
	base, err = Plan(d, in, snap)
	require.NoError(t, err)
	require.Len(t, warnCodes(base, "pin_slot_conflict"), 1)
	r = assistRun(t, "mini-assist.json", ai)
	for _, w := range r.Warnings {
		require.NotEqual(t, "assist_pin_delayed", w.Code)
	}
	assistSingleCheck(t, d, ai, r)
}

// free_slots is the slot wait past the job's ready time, and the ready time
// includes the WIP floor (p.ready). 1001:1 takes all 158 of 3001 from WIP
// ready at 3600, so it is ready at 3600; 90's one slot frees at 5000, so the
// job waits 1400 s for the slot, not 5000.
func TestAssistFreeSlotsWIPFloor(t *testing.T) {
	in := miniInput(Target{1001, 1})
	in.ME = 9
	snap := Snapshots{
		WIP:       map[string]WIPEntry{"3001:1:1": {Done: 158, ReadyAt: 3600}},
		Slots:     map[int64]SlotCount{90: {Manufacturing: 1}},
		BusyUntil: map[int64]SlotBusy{90: {Manufacturing: []int64{5000}}},
	}
	r, err := Assist(buildable3001(t), AssistInput{Input: in, Snapshots: snap, Characters: assistChars(90)})
	require.NoError(t, err)
	p := assistOf(r, "assign", "1001:1")
	require.NotNil(t, p)
	var wait *AssistReason
	for i := range p.Reasons {
		if p.Reasons[i].Code == "free_slots" {
			wait = &p.Reasons[i]
		}
	}
	require.NotNil(t, wait)
	require.Equal(t, int64(1400), wait.Seconds)
}

// A retime that changes only the units' seconds keeps the fast mode: the
// seconds check in sameJobs skips the unit jobs.
func TestAssistRetimeKeepsFastMode(t *testing.T) {
	d := loadTestPack(t, "mini-assist.json")
	in := miniInput(Target{1001, 10}, Target{1002, 10})
	snap := Snapshots{Skills: map[int64]Skills{90: {Industry: 5, Implants: []int32{7101}}, 91: {Industry: 1}}}
	base, err := plan(d, in, snap)
	require.NoError(t, err)
	a := newAssister(d, AssistInput{Input: in, Snapshots: snap, Characters: assistChars(90, 91)}, base)
	require.NoError(t, a.retime())
	require.False(t, a.full)
	require.Len(t, a.secs, 2)
	var keys []string
	for k := range a.secs {
		keys = append(keys, k)
	}
	require.NotEqual(t, a.secs[keys[0]], a.secs[keys[1]], "the two skill sets time the units apart")
}

func TestAssistBudget(t *testing.T) {
	defer func(b int64) { assistBudget = b }(assistBudget)
	assistBudget = 0
	in := miniInput(Target{1001, 10}, Target{1002, 20})
	snap := Snapshots{Slots: map[int64]SlotCount{90: {Manufacturing: 1}, 91: {Manufacturing: 1}}}
	r := assistRun(t, "mini-assist.json", AssistInput{Input: in, Snapshots: snap, Characters: assistChars(91, 90)})
	// The first unit (the longer one, 1002:1) is tried; the second goes to
	// the lowest id without a trial.
	first, second := assistOf(r, "assign", "1002:1"), assistOf(r, "assign", "1001:1")
	require.NotNil(t, first)
	require.NotNil(t, second)
	require.NotContains(t, reasonCodes(first.Reasons), "budget_exhausted")
	require.Contains(t, reasonCodes(second.Reasons), "budget_exhausted")
	require.Equal(t, int64(90), second.Pin.CharacterID)
	require.Zero(t, second.FinishChange, "nothing compared past the budget")
	var w []PlanWarning
	for _, x := range r.Warnings {
		if x.Code == "assist_budget_exhausted" {
			w = append(w, x)
		}
	}
	require.Len(t, w, 1)
	require.Equal(t, SeverityInfo, w[0].Severity)
	require.LessOrEqual(t, r.FinishAll, r.FinishSingle)
}

// A full-mode trial runs Plan, so it charges the budget Plan's work (its jobs
// times its graph nodes), not the base job count a fast-mode trial charges.
// With the budget at exactly the first unit's two fast-mode trials, the fast
// run tries both units and the full run hits the budget after the first,
// with the same bytes on every full run.
func TestAssistBudgetFullMode(t *testing.T) {
	defer func(b int64) { assistBudget = b }(assistBudget)
	defer func() { assistFullMode = false }()
	d := loadTestPack(t, "mini-assist.json")
	in := miniInput(Target{1001, 10}, Target{1002, 20})
	snap := Snapshots{Slots: map[int64]SlotCount{90: {Manufacturing: 1}, 91: {Manufacturing: 1}}}
	ai := AssistInput{Input: in, Snapshots: snap, Characters: assistChars(91, 90)}
	base, err := plan(d, in, snap)
	require.NoError(t, err)
	require.Greater(t, len(base.g.Nodes), 1, "the charge must differ from the job count")
	assistBudget = 2 * int64(len(base.res.Jobs))
	budgetHit := func(r *AssistResult) bool {
		hit := false
		for _, w := range r.Warnings {
			hit = hit || w.Code == "assist_budget_exhausted"
		}
		return hit
	}

	fast, err := Assist(d, ai)
	require.NoError(t, err)
	require.False(t, budgetHit(fast), "two fast trials charge exactly the budget")
	require.NotContains(t, reasonCodes(assistOf(fast, "assign", "1001:1").Reasons), "budget_exhausted")

	assistFullMode = true
	full, err := Assist(d, ai)
	require.NoError(t, err)
	require.True(t, budgetHit(full), "two full trials charge past the budget")
	second := assistOf(full, "assign", "1001:1")
	require.NotNil(t, second)
	require.Contains(t, reasonCodes(second.Reasons), "budget_exhausted")
	require.Equal(t, int64(90), second.Pin.CharacterID)
	require.NotContains(t, reasonCodes(assistOf(full, "assign", "1002:1").Reasons), "budget_exhausted")
	again, err := Assist(d, ai)
	require.NoError(t, err)
	b1, err := json.Marshal(full)
	require.NoError(t, err)
	b2, err := json.Marshal(again)
	require.NoError(t, err)
	require.Equal(t, string(b1), string(b2), "the full-mode budget is deterministic")
}

// Pin proposals past the pin cap of the accepted input are cut, with one
// info warning assist_pins_capped that counts them (coordinator ruling,
// 2026-12-05). The cap is lowered so the cut is reachable.
func TestAssistPinsCapped(t *testing.T) {
	defer func(c int) { assistPinCap = c }(assistPinCap)
	in := miniInput(Target{1001, 10}, Target{1002, 10})
	in.AssistPins = pinsJSON(t, AssistPin{Target: "1003:1", CharacterID: 92})
	snap := Snapshots{Slots: map[int64]SlotCount{90: {Manufacturing: 1}}}
	ai := AssistInput{Input: in, Snapshots: snap, Characters: assistChars(90)}
	pins := func(r *AssistResult) int {
		n := 0
		for _, p := range r.Proposals {
			if p.Kind == "pin" {
				n++
			}
		}
		return n
	}
	capped := func(r *AssistResult) []PlanWarning {
		var out []PlanWarning
		for _, w := range r.Warnings {
			if w.Code == "assist_pins_capped" {
				out = append(out, w)
			}
		}
		return out
	}
	full := assistRun(t, "mini-assist.json", ai)
	all := pins(full)
	require.GreaterOrEqual(t, all, 2, "the case needs two pin proposals")
	require.Empty(t, capped(full))
	// 1 input pin + 2 assign proposals + all pins fit exactly: no cut.
	assistPinCap = 3 + all
	require.Empty(t, capped(assistRun(t, "mini-assist.json", ai)))
	// One pin fewer fits: the last pin is cut.
	assistPinCap = 3 + all - 1
	r := assistRun(t, "mini-assist.json", ai)
	require.Equal(t, all-1, pins(r))
	require.Equal(t, full.Proposals[:len(full.Proposals)-1], r.Proposals)
	w := capped(r)
	require.Len(t, w, 1)
	require.Equal(t, SeverityInfo, w[0].Severity)
	require.Equal(t, fmt.Sprintf("pin proposals dropped at the %d-pin cap of assistPins: 1", 3+all-1), w[0].Detail)
	// No room at all: every pin is cut.
	assistPinCap = 3
	r = assistRun(t, "mini-assist.json", ai)
	require.Zero(t, pins(r))
	require.Equal(t, fmt.Sprintf("pin proposals dropped at the 3-pin cap of assistPins: %d", all), capped(r)[0].Detail)
	// The cap below the input pins and the units is a bad request.
	assistPinCap = 2
	_, err := Assist(loadTestPack(t, "mini-assist.json"), ai)
	require.ErrorIs(t, err, ErrBadInput)
}

func TestAssistReqSkillsUnavailable(t *testing.T) {
	in := miniInput(Target{1001, 10}, Target{1003, 1})
	snap := Snapshots{Skills: map[int64]Skills{90: {}}, Slots: map[int64]SlotCount{90: {Manufacturing: 1}}}
	r := assistRun(t, "mini.json", AssistInput{Input: in, Snapshots: snap, Characters: assistChars(90)})
	n := 0
	for _, w := range r.Warnings {
		if w.Code == "assist_req_skills_unavailable" {
			n++
			require.Equal(t, SeverityWarn, w.Severity)
		}
	}
	require.Equal(t, 1, n)
	require.Empty(t, r.Unplaced, "no ReqSkills: every character has the skills")
	require.NotNil(t, assistOf(r, "assign", "1001:1"))
	require.NotNil(t, assistOf(r, "assign", "1003:1"))
	// The same input on a pack with ReqSkills warns nothing of the kind.
	r = assistRun(t, "mini-assist.json", AssistInput{Input: in, Snapshots: snap, Characters: assistChars(90)})
	for _, w := range r.Warnings {
		require.NotEqual(t, "assist_req_skills_unavailable", w.Code)
	}
}

// assistGen adds Assist characters to a generated input with characters
// (l5Assign): a non-empty subset of 90..93, where 93 has 0 slots of every
// family and skills that meet nothing.
func assistGen(s l5Src, snap *Snapshots) []AssistCharacter {
	if s.intn(2) == 0 {
		if snap.Slots == nil {
			snap.Slots = map[int64]SlotCount{}
		}
		snap.Slots[93] = SlotCount{}
		if snap.Skills == nil {
			snap.Skills = map[int64]Skills{}
		}
		snap.Skills[93] = Skills{}
	}
	var out []AssistCharacter
	for _, c := range []int64{93, 91, 90, 92} {
		if s.intn(3) > 0 {
			out = append(out, AssistCharacter{CharacterID: c, Member: "m" + string(rune('0'+c%10))})
		}
	}
	if len(out) == 0 {
		out = append(out, AssistCharacter{CharacterID: 90, Member: "m0"})
	}
	return out
}

// l5EachAssist runs f over tame generated inputs with characters on a pack
// with ReqSkills.
func l5EachAssist(t *testing.T, f func(t *testing.T, d *Data, ai AssistInput, r *AssistResult)) {
	d := loadTestPack(t, "mini-assist.json")
	var proposed, unplaced, single, pinned int
	for seed := int64(1); seed <= l5Cases; seed++ {
		s := l5Rand{rand.New(rand.NewSource(seed))}
		in, snap := l5Gen(s, false)
		l5Assign(s, &in, &snap)
		if _, note := decodePins(in.AssistPins); note != nil {
			in.AssistPins = nil
		}
		chars := assistGen(s, &snap)
		ai := AssistInput{Input: in, Snapshots: snap, Characters: chars}
		r, err := Assist(d, ai)
		require.NoError(t, err, "seed %d: %s", seed, l5JSON(in, snap))
		for _, p := range r.Proposals {
			if p.Kind == "assign" {
				proposed++
				if len(p.Reasons) > 0 && strings.Contains(strings.Join(reasonCodes(p.Reasons), ","), "single_character") {
					single++
				}
			} else {
				pinned++
			}
		}
		unplaced += len(r.Unplaced)
		f(t, d, ai, r)
		if t.Failed() {
			t.Logf("seed %d: input %s characters %v", seed, l5JSON(in, snap), ai.Characters)
			return
		}
	}
	require.Greater(t, proposed, l5Cases/4, "the generator must reach proposals")
	require.Greater(t, unplaced, 0, "the generator must reach unplaced units")
	require.Greater(t, single, 0, "the generator must reach a single-character win")
	_ = pinned
}

// P6: never later than the single-best baseline, which is no later than any
// character's baseline, and the accepted proposals reproduce FinishAll.
func TestLayer5AssistSingleBound(t *testing.T) {
	undelayed, delayed := 0, 0
	defer func() {
		if !t.Failed() {
			require.Greater(t, undelayed, l5Cases/4, "the generator must reach inputs without startAfter pins")
			require.Positive(t, delayed, "the generator must reach assist_pin_delayed")
		}
	}()
	l5EachAssist(t, func(t *testing.T, d *Data, ai AssistInput, r *AssistResult) {
		if assistSingleCheck(t, d, ai, r) {
			undelayed++
		}
		for _, w := range r.Warnings {
			if w.Code == "assist_pin_delayed" {
				delayed++
			}
		}
	})
}

// assistSingleCheck is P6 on one result; it says whether the input had no
// startAfter pin and the result proposals.
func assistSingleCheck(t testing.TB, d *Data, ai AssistInput, r *AssistResult) (undelayed bool) {
	require.LessOrEqual(t, r.FinishAll, r.FinishSingle)
	acc, err := Plan(d, assistAccepted(t, ai.Input, r), ai.Snapshots)
	require.NoError(t, err)
	require.Equal(t, r.FinishAll, acc.Makespan, "Plan(input + every proposal)")
	for _, p := range r.Proposals {
		require.Zero(t, p.Pin.StartAfter)
	}
	base, err := Plan(d, ai.Input, ai.Snapshots)
	require.NoError(t, err)
	assistDelayCheck(t, base, acc, r)
	undelayed = len(r.Proposals) > 0
	pins, _ := decodePins(ai.Input.AssistPins)
	for _, p := range pins {
		undelayed = undelayed && p.StartAfter == 0
	}
	for _, p := range r.Proposals {
		if strings.Contains(strings.Join(reasonCodes(p.Reasons), ","), "single_character") {
			return undelayed // the per-unit assignment is not in the result
		}
	}
	// A_c for every character that can do a unit (3.5 step 5): the
	// per-unit assignment with every unit c can do moved to c.
	for _, ch := range ai.Characters {
		pins, _ := decodePins(ai.Input.AssistPins)
		capable := false
		for _, p := range r.Proposals {
			if p.Kind != "assign" {
				continue
			}
			pin := p.Pin
			if assistCanDo(d, ai, pin.Target, ch.CharacterID) {
				capable = true
				pin.CharacterID = ch.CharacterID
			}
			pins = append(pins, pin)
		}
		if !capable {
			continue
		}
		b, err := json.Marshal(pins)
		require.NoError(t, err)
		in := ai.Input
		in.AssistPins = b
		ac, err := Plan(d, in, ai.Snapshots)
		require.NoError(t, err)
		require.LessOrEqual(t, r.FinishSingle, ac.Makespan, "character %d", ch.CharacterID)
	}
	return undelayed
}

// assistDelayCheck is ruling Q-A on one result: proposals carry no
// startAfter, so every pin_slot_conflict of the accepted plan that the base
// plan does not have is on a job with a user startAfter pin that the
// proposals delayed, and Assist names exactly those jobs with
// assist_pin_delayed. It returns how many it named.
func assistDelayCheck(t testing.TB, base, acc *PlanResult, r *AssistResult) int {
	t.Helper()
	ids := func(ws []PlanWarning) map[string]bool {
		out := map[string]bool{}
		for _, w := range ws {
			out[w.JobID] = true
		}
		return out
	}
	before := ids(warnCodes(base, "pin_slot_conflict"))
	fresh := map[string]bool{}
	for id := range ids(warnCodes(acc, "pin_slot_conflict")) {
		if !before[id] {
			fresh[id] = true
		}
	}
	named := map[string]bool{}
	for _, w := range r.Warnings {
		if w.Code == "assist_pin_delayed" {
			require.False(t, named[w.JobID], "two warnings for %s", w.JobID)
			named[w.JobID] = true
			require.True(t, strings.HasSuffix(w.Detail, " s after its inputs and startAfter"), w.Detail)
		}
	}
	require.Equal(t, fresh, named, "new pin_slot_conflict jobs against assist_pin_delayed")
	return len(named)
}

// assistCanDo is the test's own reading of 3.5 step 3: c's skills meet the
// node's ReqSkills (no entry or an invalid one counts as met), and c has a
// pool of the node's family (no slots entry is one slot).
func assistCanDo(d *Data, ai AssistInput, target string, c int64) bool {
	var k NodeKey
	if err := k.UnmarshalText([]byte(target)); err != nil {
		return false
	}
	fam := slotFamily(int8(k.Activity))
	if sc, ok := ai.Snapshots.Slots[c]; ok && sc.of(fam) <= 0 {
		return false
	}
	sk, ok := ai.Snapshots.Skills[c]
	if !ok || !validSnapSkills(sk) {
		return true
	}
	g := assistBlueprintOf(d, ai, k)
	for _, rs := range d.reqSkills(g, k.Activity) {
		if trainedLevel(sk, rs.Type) < int64(rs.Level) {
			return false
		}
	}
	return true
}

// assistBlueprintOf is the blueprint that runs a node: the graph node's
// (nodeBlueprint), else a research node's own type.
func assistBlueprintOf(d *Data, ai AssistInput, k NodeKey) int32 {
	p, err := plan(d, ai.Input, ai.Snapshots)
	if err != nil {
		return 0
	}
	for _, gn := range p.g.Nodes {
		if gn.Key() == k {
			return nodeBlueprint(gn)
		}
	}
	return k.Type
}

// Full mode (every trial runs Plan) and fast mode (runSlots on the base job
// list with retimed seconds) give the same bytes.
func TestLayer5AssistFullMode(t *testing.T) {
	l5EachAssist(t, func(t *testing.T, d *Data, ai AssistInput, r *AssistResult) {
		fast, err := json.Marshal(r)
		require.NoError(t, err)
		assistFullMode = true
		defer func() { assistFullMode = false }()
		rf, err := Assist(d, ai)
		require.NoError(t, err)
		full, err := json.Marshal(rf)
		require.NoError(t, err)
		require.JSONEq(t, string(fast), string(full))
		require.Equal(t, string(fast), string(full))
	})
}

// assistReasonOrder is the 3.6 reason set in its fixed order: the proposal
// codes, then the two unplaced codes.
var assistReasonOrder = []string{"critical_path", "earliest_finish", "only_candidate", "single_character",
	"budget_exhausted", "free_slots", "has_skills", "skills_unknown", "slots_unknown", "shortens_node",
	"no_skill", "no_pool"}

// assistSkillsOf is the test's reading of the skill half of 3.5 step 3:
// whether c meets the node's ReqSkills, the missing ones (ascending), and
// whether c's skills are unknown (no entry or an invalid one).
func assistSkillsOf(d *Data, ai AssistInput, k NodeKey, c int64) (ok bool, miss []int32, unknown bool) {
	if !d.hasReqSkills() {
		return true, nil, false
	}
	sk, has := ai.Snapshots.Skills[c]
	if !has || !validSnapSkills(sk) {
		return true, nil, true
	}
	need := map[int32]int64{}
	for _, rs := range d.reqSkills(assistBlueprintOf(d, ai, k), k.Activity) {
		need[rs.Type] = max64(need[rs.Type], int64(rs.Level))
	}
	for id, lv := range need {
		if trainedLevel(sk, id) < lv {
			miss = append(miss, id)
		}
	}
	slices.Sort(miss)
	return len(miss) == 0, miss, false
}

// assistPoolOf is the pool half: c has a slot of the node's family (no
// slots entry is one slot).
func assistPoolOf(ai AssistInput, k NodeKey, c int64) bool {
	sc, ok := ai.Snapshots.Slots[c]
	return !ok || sc.of(slotFamily(int8(k.Activity))) > 0
}

// P5: every unit is proposed to a capable character from Characters or is
// unplaced with the right reason, and nothing else is proposed.
func TestLayer5AssistFits(t *testing.T) {
	n := map[string]int{}
	l5EachAssist(t, func(t *testing.T, d *Data, ai AssistInput, r *AssistResult) {
		assistFitsCheck(t, d, ai, r, n)
	})
	require.Positive(t, n["pin"], "the generator must reach pin proposals")
	require.Positive(t, n["skills_unknown"], "the generator must reach skills_unknown")
	require.Positive(t, n["slots_unknown"], "the generator must reach slots_unknown")
	require.Positive(t, n["has_skills"], "the generator must reach has_skills")
}

// assistFitsCheck is P5 on one result; it counts pin proposals and the
// skills_unknown, slots_unknown and has_skills reasons in n.
func assistFitsCheck(t testing.TB, d *Data, ai AssistInput, r *AssistResult, n map[string]int) {
	base, err := Plan(d, ai.Input, ai.Snapshots)
	require.NoError(t, err)
	units := map[string]bool{}
	for _, j := range base.Jobs {
		if j.CharacterID == 0 && slotFamily(j.Activity) != "" {
			units[nodeText(jobNode(j))] = true
		}
	}
	chars := map[int64]bool{}
	for _, c := range ai.Characters {
		chars[c.CharacterID] = true
	}
	seen := map[string]bool{}
	for _, p := range r.Proposals {
		if p.Kind == "pin" {
			n["pin"]++
			continue
		}
		require.Equal(t, "assign", p.Kind)
		require.True(t, units[p.Pin.Target], "proposal for %s, not a unit", p.Pin.Target)
		require.False(t, seen[p.Pin.Target], "two entries for %s", p.Pin.Target)
		seen[p.Pin.Target] = true
		require.True(t, chars[p.Pin.CharacterID], "character %d not in Characters", p.Pin.CharacterID)
		require.True(t, assistCanDo(d, ai, p.Pin.Target, p.Pin.CharacterID), "%s on %d", p.Pin.Target, p.Pin.CharacterID)
		var k NodeKey
		require.NoError(t, k.UnmarshalText([]byte(p.Pin.Target)))
		_, _, unknown := assistSkillsOf(d, ai, k, p.Pin.CharacterID)
		codes := reasonCodes(p.Reasons)
		require.Equal(t, unknown, slices.Contains(codes, "skills_unknown"), p.Pin.Target)
		_, noSlots := ai.Snapshots.Slots[p.Pin.CharacterID]
		require.Equal(t, !noSlots, slices.Contains(codes, "slots_unknown"), p.Pin.Target)
		for _, c := range []string{"skills_unknown", "slots_unknown", "has_skills"} {
			if slices.Contains(codes, c) {
				n[c]++
			}
		}
	}
	for _, u := range r.Unplaced {
		require.True(t, units[u.Target], "unplaced %s, not a unit", u.Target)
		require.False(t, seen[u.Target], "two entries for %s", u.Target)
		seen[u.Target] = true
		var k NodeKey
		require.NoError(t, k.UnmarshalText([]byte(u.Target)))
		var skilled, pooled []int64
		for _, c := range ai.Characters {
			require.False(t, assistCanDo(d, ai, u.Target, c.CharacterID), "%s unplaced, %d can do it", u.Target, c.CharacterID)
			if ok, _, _ := assistSkillsOf(d, ai, k, c.CharacterID); ok {
				skilled = append(skilled, c.CharacterID)
			}
			if assistPoolOf(ai, k, c.CharacterID) {
				pooled = append(pooled, c.CharacterID)
			}
		}
		var want []string
		if len(pooled) > 0 || len(skilled) == 0 {
			want = append(want, "no_skill")
			from := pooled
			if len(from) == 0 {
				for _, c := range ai.Characters {
					from = append(from, c.CharacterID)
				}
			}
			slices.Sort(from)
			var best int64
			var bestMiss []int32
			for _, c := range from {
				_, miss, _ := assistSkillsOf(d, ai, k, c)
				if best == 0 || len(miss) < len(bestMiss) {
					best, bestMiss = c, miss
				}
			}
			require.Equal(t, best, u.CharacterID, u.Target)
			require.Equal(t, bestMiss, u.Reasons[0].SkillIDs, u.Target)
		} else {
			require.Zero(t, u.CharacterID, u.Target)
		}
		if len(skilled) > 0 || len(pooled) == 0 {
			want = append(want, "no_pool")
		}
		require.Equal(t, want, reasonCodes(u.Reasons), u.Target)
	}
	require.Len(t, seen, len(units), "every unit is proposed or unplaced")
	// Pin proposals keep a critical-path job of the accepted plan on its
	// character.
	acc, err := Plan(d, assistAccepted(t, ai.Input, r), ai.Snapshots)
	require.NoError(t, err)
	at := map[string]PlanJob{}
	for _, j := range acc.Jobs {
		at[j.ID] = j
	}
	for _, p := range r.Proposals {
		if p.Kind == "pin" {
			require.Contains(t, acc.CriticalPath, p.Pin.Target)
			require.Equal(t, at[p.Pin.Target].CharacterID, p.Pin.CharacterID, p.Pin.Target)
		}
	}
}

// P7: two runs give the same bytes, and so do a shuffled Characters list and
// maps rebuilt in another insertion order.
func TestLayer5AssistBytes(t *testing.T) {
	l5EachAssist(t, func(t *testing.T, d *Data, ai AssistInput, r *AssistResult) {
		assistBytesCheck(t, d, ai, r)
	})
}

// assistBytesCheck is P7 on one result.
func assistBytesCheck(t testing.TB, d *Data, ai AssistInput, r *AssistResult) {
	want, err := json.Marshal(r)
	require.NoError(t, err)
	r2, err := Assist(d, ai)
	require.NoError(t, err)
	got, err := json.Marshal(r2)
	require.NoError(t, err)
	require.Equal(t, string(want), string(got), "two runs")

	rng := rand.New(rand.NewSource(int64(len(want))))
	p := ai
	p.Characters = slices.Clone(ai.Characters)
	rng.Shuffle(len(p.Characters), func(i, j int) { p.Characters[i], p.Characters[j] = p.Characters[j], p.Characters[i] })
	p.Input.AssignmentUnit = reinsert(rng, ai.Input.AssignmentUnit)
	p.Snapshots.Skills = reinsert(rng, ai.Snapshots.Skills)
	p.Snapshots.Slots = reinsert(rng, ai.Snapshots.Slots)
	p.Snapshots.BusyUntil = reinsert(rng, ai.Snapshots.BusyUntil)
	r3, err := Assist(d, p)
	require.NoError(t, err)
	got, err = json.Marshal(r3)
	require.NoError(t, err)
	require.Equal(t, string(want), string(got), "shuffled characters and maps")
}

// reinsert copies a map, inserting its keys in a shuffled order; nil stays
// nil.
func reinsert[K comparable, V any](rng *rand.Rand, m map[K]V) map[K]V {
	if m == nil {
		return nil
	}
	keys := make([]K, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	rng.Shuffle(len(keys), func(i, j int) { keys[i], keys[j] = keys[j], keys[i] })
	out := make(map[K]V, len(m))
	for _, k := range keys {
		out[k] = m[k]
	}
	return out
}

// assistCodesCheck is P8 on one result: every reason code is in the 3.6 set
// and in its order, and no reason, warning or unplaced entry holds the
// sentinel. It returns the codes seen.
func assistCodesCheck(t testing.TB, r *AssistResult, sentinel string) []string {
	var seen []string
	check := func(rs []AssistReason) {
		last := -1
		for _, x := range rs {
			i := slices.Index(assistReasonOrder, x.Code)
			require.GreaterOrEqual(t, i, 0, "code %q not in 3.6", x.Code)
			require.Greater(t, i, last, "reason %q out of order", x.Code)
			last = i
			require.True(t, slices.IsSorted(x.SkillIDs), x.Code)
			seen = append(seen, x.Code)
		}
	}
	for _, p := range r.Proposals {
		check(p.Reasons)
		require.NotEmpty(t, p.Reasons)
	}
	for _, u := range r.Unplaced {
		check(u.Reasons)
		require.NotEmpty(t, u.Reasons)
	}
	for _, w := range r.Warnings {
		require.Contains(t, []string{"assist_budget_exhausted", "assist_pin_delayed", "assist_pins_capped", "assist_req_skills_unavailable"}, w.Code)
	}
	if sentinel != "" {
		for _, x := range []any{r.Unplaced, r.Warnings} {
			b, err := json.Marshal(x)
			require.NoError(t, err)
			require.NotContains(t, string(b), sentinel)
		}
		for _, p := range r.Proposals {
			b, err := json.Marshal(p.Reasons)
			require.NoError(t, err)
			require.NotContains(t, string(b), sentinel)
		}
	}
	return seen
}

// P8: every reason code is in the 3.6 set, in order, and no caller string
// (a sentinel member and assignment key) reaches a reason, a warning or an
// error.
func TestLayer5AssistCodes(t *testing.T) {
	const sentinel = "SENTINEL-7c1e"
	seen := map[string]bool{}
	l5EachAssist(t, func(t *testing.T, d *Data, ai AssistInput, r *AssistResult) {
		for _, c := range assistSentinelCheck(t, d, ai, sentinel) {
			seen[c] = true
		}
	})
	for _, c := range assistReasonOrder {
		if c == "budget_exhausted" {
			continue // TestAssistBudget
		}
		require.True(t, seen[c], "the generator must reach %s", c)
	}
}

// assistSentinelCheck is P8 on one input: it reruns Assist with the sentinel
// in every member and in an assignment key, checks the result with
// assistCodesCheck, and returns the codes seen.
func assistSentinelCheck(t testing.TB, d *Data, ai AssistInput, sentinel string) (codes []string) {
	ai.Characters = slices.Clone(ai.Characters)
	for i := range ai.Characters {
		ai.Characters[i].Member = sentinel + ai.Characters[i].Member
	}
	units := make(map[string]AssignmentUnit, len(ai.Input.AssignmentUnit)+1)
	for k, u := range ai.Input.AssignmentUnit {
		units[k] = u
	}
	units[sentinel] = AssignmentUnit{Member: sentinel, CharacterID: 90}
	ai.Input.AssignmentUnit = units
	rs, err := Assist(d, ai)
	require.NoError(t, err)
	codes = assistCodesCheck(t, rs, sentinel)
	for _, p := range rs.Proposals {
		require.True(t, strings.HasPrefix(p.Member, sentinel) || p.Kind == "pin", "member of %s", p.Pin.Target)
	}
	bad := slices.Clone(ai.Characters)
	bad[0].Member = strings.Repeat(sentinel, 8)
	_, err = Assist(d, AssistInput{Input: ai.Input, Snapshots: ai.Snapshots, Characters: bad})
	require.ErrorIs(t, err, ErrBadInput)
	require.NotContains(t, err.Error(), sentinel)
	return codes
}

// FuzzAssist: no panic on wild inputs, and P1, P2, P6 and P8 on every result.
func FuzzAssist(f *testing.F) {
	raw, err := os.ReadFile("testdata/mini-assist.json")
	require.NoError(f, err)
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, err = zw.Write(raw)
	require.NoError(f, err)
	require.NoError(f, zw.Close())
	d, err := LoadPack(buf.Bytes())
	require.NoError(f, err)
	for _, s := range l5Seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		src := &l5Bytes{b: b}
		in, snap := l5Gen(src, true)
		l5Assign(src, &in, &snap)
		if src.intn(8) == 0 {
			in.AssistPins = json.RawMessage(l5Pick(src, `{}`, `null`, `[{"target":""}]`, `[1]`))
		}
		// assistGen may add snapshot maps, so it runs before the input is
		// built from snap.
		chars := assistGen(src, &snap)
		ai := AssistInput{Input: in, Snapshots: snap, Characters: chars}
		r, err := Assist(d, ai)
		if _, note := decodePins(in.AssistPins); note != nil {
			require.ErrorIs(t, err, ErrBadInput, "invalid assistPins are a bad request")
			return
		}
		if err != nil {
			require.ErrorIs(t, err, ErrBadInput)
			return
		}
		assistCodesCheck(t, r, "")
		require.LessOrEqual(t, r.FinishAll, r.FinishSingle)
		acc, err := Plan(d, assistAccepted(t, in, r), snap)
		require.NoError(t, err)
		require.Equal(t, r.FinishAll, acc.Makespan, "Plan(input + every proposal)")
		base, err := Plan(d, in, snap)
		require.NoError(t, err)
		assistDelayCheck(t, base, acc, r)
		l5PoolCheck(t, &snap, acc)
		l5PrefixCheck(t, acc)
	})
}

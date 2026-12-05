package industry

import (
	"encoding/json"
	"errors"
	"math/rand"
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
		ai := AssistInput{Input: in, Snapshots: snap, Characters: assistGen(s, &snap)}
		ai.Snapshots = snap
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
	undelayed := 0
	defer func() {
		if !t.Failed() {
			require.Greater(t, undelayed, l5Cases/4, "the generator must reach inputs without startAfter pins")
		}
	}()
	l5EachAssist(t, func(t *testing.T, d *Data, ai AssistInput, r *AssistResult) {
		require.LessOrEqual(t, r.FinishAll, r.FinishSingle)
		acc, err := Plan(d, assistAccepted(t, ai.Input, r), ai.Snapshots)
		require.NoError(t, err)
		require.Equal(t, r.FinishAll, acc.Makespan, "Plan(input + every proposal)")
		// Proposals carry no startAfter, so they raise no pin_slot_conflict of
		// their own (the warning fires only on a pinned start); the input's
		// own startAfter pins may still wait for a slot.
		delayed := false
		pins, _ := decodePins(ai.Input.AssistPins)
		for _, p := range pins {
			delayed = delayed || p.StartAfter > 0
		}
		for _, p := range r.Proposals {
			require.Zero(t, p.Pin.StartAfter)
		}
		if !delayed && len(r.Proposals) > 0 {
			undelayed++
			require.Empty(t, warnCodes(acc, "pin_slot_conflict"))
		}
		for _, p := range r.Proposals {
			if strings.Contains(strings.Join(reasonCodes(p.Reasons), ","), "single_character") {
				return // the per-unit assignment is not in the result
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
	})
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

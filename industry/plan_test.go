package industry

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

var npc = Facility{Security: "high"}

// npcReact is the facility of the reaction jobs of the mini plans: reactions
// never run in high security space (reaction_highsec), so it is a null-sec
// station-like facility with no structure.
var npcReact = Facility{Security: "null"}

func miniInput(ts ...Target) PlanInput {
	return PlanInput{Targets: TargetInputs(ts...), PI: PIPlanned, Manufacturing: npc, Reactions: npcReact}
}

func jobsOf(r *PlanResult, typ int32) []PlanJob {
	var out []PlanJob
	for _, j := range r.Jobs {
		if j.TypeID == typ {
			out = append(out, j)
		}
	}
	return out
}

func qtyOf(qs []PlanQty, typ int32) int64 {
	for _, q := range qs {
		if q.TypeID == typ {
			return q.Quantity
		}
	}
	return -1
}

func buyOf(bs []BuyItem, typ int32) int64 {
	for _, b := range bs {
		if b.TypeID == typ {
			return b.Quantity
		}
	}
	return -1
}

func TestPlanMiniPerJobRounding(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := miniInput(Target{1001, 427})
	in.ME = 9
	in.Split = SplitPolicy{MaxProductionLimit: true}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	js := jobsOf(r, 1001)
	require.Len(t, js, 11)
	for i, j := range js {
		if i < 10 {
			require.Equal(t, int64(40), j.Runs)
			require.Equal(t, int64(6298), qtyOf(j.Inputs, 3001))
		} else {
			require.Equal(t, int64(27), j.Runs)
			require.Equal(t, int64(4251), qtyOf(j.Inputs, 3001))
		}
	}
	require.Equal(t, "1001:1:1", js[0].ID)
	require.Equal(t, "1001:1:11", js[10].ID)
	require.Equal(t, int64(67231), buyOf(r.BuyList, 3001))
	require.Equal(t, 11, r.Totals.Jobs)
	require.Equal(t, int64(427), r.Totals.ManufacturingRuns)
}

func pad2(i int) string {
	if i < 10 {
		return "0" + string(rune('0'+i))
	}
	return string(rune('0'+i/10)) + string(rune('0'+i%10))
}

func TestPlanDeterministicUnderPermutation(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	a, err := Plan(d, miniInput(Target{1001, 1}, Target{1002, 1}), Snapshots{})
	require.NoError(t, err)
	b, err := Plan(d, miniInput(Target{1002, 1}, Target{1001, 1}), Snapshots{})
	require.NoError(t, err)
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	require.Equal(t, string(ja), string(jb))
	for i := 0; i < 10; i++ {
		c, err := Plan(d, miniInput(Target{1002, 1}, Target{1001, 1}), Snapshots{})
		require.NoError(t, err)
		jc, _ := json.Marshal(c)
		require.Equal(t, string(ja), string(jc))
	}
}

func TestUnsourcedAreMarketOnly(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	r, err := Plan(d, miniInput(Target{1002, 1}), Snapshots{})
	require.NoError(t, err)
	var m57442, m3001 *BuyItem
	for i := range r.BuyList {
		switch r.BuyList[i].TypeID {
		case 57442:
			m57442 = &r.BuyList[i]
		case 3001:
			m3001 = &r.BuyList[i]
		}
	}
	require.NotNil(t, m57442)
	require.Equal(t, int64(3), m57442.Quantity)
	require.True(t, m57442.MarketOnly)
	require.NotNil(t, m3001)
	require.Equal(t, int64(50), m3001.Quantity)
	require.False(t, m3001.MarketOnly)
	n := 0
	for _, w := range r.Warnings {
		if w.Code == "market_only" {
			n++
			require.Equal(t, int32(57442), w.TypeID)
		}
	}
	require.Equal(t, 1, n)
}

func TestPlanRejectsBadInput(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := miniInput(Target{1001, 0})
	_, err := Plan(d, in, Snapshots{})
	require.True(t, errors.Is(err, ErrBadInput), "%v", err)
	in = miniInput(Target{1001, 1})
	in.ME = -1
	_, err = Plan(d, in, Snapshots{})
	require.True(t, errors.Is(err, ErrBadInput), "%v", err)
	in = miniInput(Target{1001, 1})
	in.PI = "maybe"
	_, err = Plan(d, in, Snapshots{})
	require.True(t, errors.Is(err, ErrBadInput), "%v", err)
}

func TestPlanMiniInventionAndSchematicAndReaction(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := miniInput(Target{1003, 3}, Target{1201, 12}, Target{1101, 250})
	in.ME = 5
	in.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	// invention: P = 0.26*(1+10/30+5/40) = 91/240, copies 3, attempts ceil(3*240/91)=8
	var inv *PlanNode
	for i := range r.Nodes {
		if r.Nodes[i].Kind == KindInvention {
			inv = &r.Nodes[i]
		}
	}
	require.NotNil(t, inv)
	require.Equal(t, int64(91), inv.Invention.ProbNum)
	require.Equal(t, int64(240), inv.Invention.ProbDen)
	require.Equal(t, int64(3), inv.Invention.Copies)
	require.Equal(t, int64(8), inv.Invention.Attempts)
	ij := jobsOf(r, 2003)
	require.Len(t, ij, 1)
	require.Equal(t, int64(8*8), qtyOf(ij[0].Inputs, 3005))
	require.Equal(t, int64(2), jobsOf(r, 1003)[0].ME)
	require.Equal(t, int64(4), jobsOf(r, 1003)[0].TE)
	require.Contains(t, jobsOf(r, 1003)[0].Needs, Need{Node: "2003:8", Through: 0})
	// schematic: ceil(12/5)=3 cycles x 40
	sj := jobsOf(r, 1201)
	require.Len(t, sj, 1)
	require.Equal(t, int64(3), sj[0].Runs)
	require.Equal(t, int64(120), qtyOf(sj[0].Inputs, 3004))
	require.Equal(t, int64(3), r.Totals.SchematicCycles)
	// reaction: 250/200 -> 2 runs, ME ignored
	rj := jobsOf(r, 1101)
	require.Len(t, rj, 1)
	require.Equal(t, int64(2), rj[0].Runs)
	require.Equal(t, int64(200), qtyOf(rj[0].Inputs, 3002))
	require.Equal(t, int64(8), r.Totals.InventionAttempts)
}

func TestPlanPad(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := miniInput(Target{1001, 1})
	in.Pad = true
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.NotNil(t, r.Jobs[0].Pad)
	in.Pad = false
	r, _ = Plan(d, in, Snapshots{})
	require.Nil(t, r.Jobs[0].Pad)
}

func TestRequiredMaterialCheckedOverflow(t *testing.T) {
	_, ok := RequiredMaterialChecked(1<<62, 1<<10, NoBonus)
	require.False(t, ok)
	v, ok := RequiredMaterialChecked(7, 173, MaterialModifier{})
	require.True(t, ok)
	require.Equal(t, RequiredMaterial(7, 173, MaterialModifier{}), v)
}

// miniInvention plans one Mini T2 Product (1003, 2003 is its blueprint) on the
// mini pack with science 5/5/5. Two Tech I blueprints invent 2003: 2001 (P
// 0.26, 8 Material E) and 2002 (P 0.21, 9 Material E).
func miniInvention(t *testing.T, qty int64, mod func(*PlanInput)) (*PlanResult, error) {
	t.Helper()
	d := loadTestPack(t, "mini.json")
	in := miniInput(Target{1003, qty})
	in.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
	if mod != nil {
		mod(&in)
	}
	return Plan(d, in, Snapshots{})
}

func warnCodes(r *PlanResult, code string) []PlanWarning {
	var out []PlanWarning
	for _, w := range r.Warnings {
		if w.Code == code {
			out = append(out, w)
		}
	}
	return out
}

func inventionNode(t *testing.T, r *PlanResult) PlanNode {
	t.Helper()
	for _, n := range r.Nodes {
		if n.Kind == KindInvention {
			return n
		}
	}
	require.FailNow(t, "no invention node")
	return PlanNode{}
}

func TestInventionDecryptorMini(t *testing.T) {
	// Decryptor 7001: probability x1.2, ME +2, TE +10, runs +1. Demand is 3
	// runs of 1003, a copy has 1+1 = 2 runs, so copies = ceil(3/2) = 2.
	// P = 0.26 x (1 + 10/30 + 5/40) x 1.2 = 91/240 x 6/5 = 91/200.
	// Attempts = ceil(2 x 200 / 91) = ceil(4.40) = 5.
	// Material E: 8 x 5 = 40. ME 2+2 = 4, TE 4+10 = 14.
	r, err := miniInvention(t, 3, func(in *PlanInput) { in.Invention.DecryptorTypeID = 7001 })
	require.NoError(t, err)
	n := inventionNode(t, r)
	require.Equal(t, PlanInventionInfo{ProbNum: 91, ProbDen: 200, Copies: 2, Attempts: 5}, *n.Invention)
	require.Equal(t, int64(2), n.UnitsPerRun)
	require.Equal(t, int64(4), n.Produced)
	require.Equal(t, int64(1), n.Surplus)
	require.Equal(t, int64(40), buyOf(r.BuyList, 3005))
	require.Equal(t, int64(5), buyOf(r.BuyList, 7001))
	j := jobsOf(r, 1003)[0]
	require.Equal(t, int64(4), j.ME)
	require.Equal(t, int64(14), j.TE)
	require.Empty(t, warnCodes(r, "decryptor_ignored"))
	require.Empty(t, warnCodes(r, "invention_stub"))
	ij := jobsOf(r, 2003)
	require.Len(t, ij, 1)
	require.Equal(t, int64(5), qtyOf(ij[0].Inputs, 7001))
}

func TestInventionNoDecryptorMini(t *testing.T) {
	// No decryptor: ME 2, TE 4, copy of 1 run, P 91/240, copies 3, attempts
	// ceil(3 x 240 / 91) = ceil(7.91) = 8, and no decryptor line.
	r, err := miniInvention(t, 3, nil)
	require.NoError(t, err)
	n := inventionNode(t, r)
	require.Equal(t, PlanInventionInfo{ProbNum: 91, ProbDen: 240, Copies: 3, Attempts: 8}, *n.Invention)
	require.Equal(t, int64(2), jobsOf(r, 1003)[0].ME)
	require.Equal(t, int64(4), jobsOf(r, 1003)[0].TE)
	require.Equal(t, int64(-1), buyOf(r.BuyList, 7001))
}

func TestInventionUnknownDecryptorBadRequest(t *testing.T) {
	for _, id := range []int32{99999, 3001, -5} {
		_, err := miniInvention(t, 1, func(in *PlanInput) { in.Invention.DecryptorTypeID = id })
		require.True(t, errors.Is(err, ErrBadInput), "decryptor %d: %v", id, err)
	}
}

func TestUnknownDecryptorIgnoredWhenInventionOff(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := miniInput(Target{1003, 3})
	in.Invention = InventionInput{Enabled: false, DecryptorTypeID: 99999}
	_, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	in.Invention.Enabled = true
	_, err = Plan(d, in, Snapshots{})
	require.True(t, errors.Is(err, ErrBadInput), "%v", err)
}

func TestInventionProductPickDefaultWarns(t *testing.T) {
	// 2003 is invented by 2001 (P 0.26) and 2002 (P 0.21); nothing names one.
	// Default: lowest blueprint id 2001, warning product_pick_default.
	// 2001: P 91/240, copies 3, attempts 8, Material E 8 x 8 = 64.
	r, err := miniInvention(t, 3, nil)
	require.NoError(t, err)
	ws := warnCodes(r, "product_pick_default")
	require.Len(t, ws, 1)
	require.Equal(t, int32(2003), ws[0].TypeID)
	require.Contains(t, ws[0].Detail, "several inventors")
	require.Contains(t, ws[0].Detail, "lowest id")
	require.NotContains(t, ws[0].Detail, "Tech I blueprints")
	require.Equal(t, int64(64), buyOf(r.BuyList, 3005))

	// Picked 2002 for the T2 blueprint 2003 (or its item 1003): no warning.
	// 2002: P = 0.21 x 35/24 = 49/160, attempts ceil(3 x 160 / 49) = ceil(9.80) = 10,
	// Material E 9 x 10 = 90.
	for _, pick := range []int32{2003, 1003} {
		r, err = miniInvention(t, 3, func(in *PlanInput) { in.Invention.Products = map[int32]int32{2002: pick} })
		require.NoError(t, err)
		require.Empty(t, warnCodes(r, "product_pick_default"), "pick %d", pick)
		require.Equal(t, PlanInventionInfo{ProbNum: 49, ProbDen: 160, Copies: 3, Attempts: 10}, *inventionNode(t, r).Invention)
		require.Equal(t, int64(90), buyOf(r.BuyList, 3005))
	}

	// An explicit pick of the lowest inventor: no warning either.
	r, err = miniInvention(t, 3, func(in *PlanInput) { in.Invention.Products = map[int32]int32{2001: 2003} })
	require.NoError(t, err)
	require.Empty(t, warnCodes(r, "product_pick_default"))
	require.Equal(t, int64(64), buyOf(r.BuyList, 3005))

	// A pick that names another product does not decide this one.
	r, err = miniInvention(t, 3, func(in *PlanInput) { in.Invention.Products = map[int32]int32{2002: 1001} })
	require.NoError(t, err)
	require.Len(t, warnCodes(r, "product_pick_default"), 1)
	require.Equal(t, int64(64), buyOf(r.BuyList, 3005))
}

func TestInventionConfidence(t *testing.T) {
	// One copy at P = 91/240: expected attempts ceil(240/91) = 3. Confidence
	// 0.9: (149/240)^4 = 0.1486 > 0.1 and (149/240)^5 = 0.0922 <= 0.1, so 5.
	r, err := miniInvention(t, 1, nil)
	require.NoError(t, err)
	require.Equal(t, int64(3), inventionNode(t, r).Invention.Attempts)
	j := jobsOf(r, 2003)[0]
	require.Equal(t, "expected", j.AttemptsRule)
	require.Equal(t, int32(0), j.ConfidenceE4)
	require.Equal(t, int64(3), j.Runs)

	r, err = miniInvention(t, 1, func(in *PlanInput) { in.Invention.ConfidenceE4 = 9000 })
	require.NoError(t, err)
	require.Equal(t, int64(5), inventionNode(t, r).Invention.Attempts)
	j = jobsOf(r, 2003)[0]
	require.Equal(t, "confidence", j.AttemptsRule)
	require.Equal(t, int32(9000), j.ConfidenceE4)
	require.Equal(t, int64(5), j.Runs)
	require.Equal(t, int64(40), qtyOf(j.Inputs, 3005))
	require.Equal(t, int64(5), r.Totals.InventionAttempts)

	// Confidence 1/10000: one copy needs n with 1-(149/240)^n >= 0.0001; n = 1.
	r, err = miniInvention(t, 1, func(in *PlanInput) { in.Invention.ConfidenceE4 = 1 })
	require.NoError(t, err)
	require.Equal(t, int64(1), inventionNode(t, r).Invention.Attempts)
}

func TestInventionConfidenceOutOfRangeBadRequest(t *testing.T) {
	for _, c := range []int32{10000, -1} {
		_, err := miniInvention(t, 1, func(in *PlanInput) { in.Invention.ConfidenceE4 = c })
		require.True(t, errors.Is(err, ErrBadInput), "confidence %d: %v", c, err)
	}
	_, err := miniInvention(t, 1, func(in *PlanInput) { in.Invention.ConfidenceE4 = 9999 })
	require.NoError(t, err)
}

// With one copy the confidence search still refuses when it has no answer:
// the refusal guard is copies > 0, not copies > 1. Decryptor 7001 is changed
// to a probability multiplier of 0.1 and the T1 inventor's base to 0.0001, so
// P = 0.0001 x 0.1 = 1/100000 with no skills; one copy at confidence 9000 needs
// 230259 attempts, past the 20000-attempt bound (confNoAnswer). The invention
// node gets a blocking confidence_unreachable warning, no job and no copy;
// the plan has no error (ruling 1).
func TestInventionConfidenceOneCopyBlocks(t *testing.T) {
	raw, err := os.ReadFile("testdata/mini.json")
	require.NoError(t, err)
	s := string(raw)
	require.Equal(t, 1, strings.Count(s, `"ProbE4":2600`))
	require.Equal(t, 1, strings.Count(s, `"ProbE4":12000`))
	s = strings.Replace(s, `"ProbE4":2600`, `"ProbE4":1`, 1)
	s = strings.Replace(s, `"ProbE4":12000`, `"ProbE4":1000`, 1)
	d, err := LoadPack(gz(t, []byte(s)))
	require.NoError(t, err)
	in := miniInput(Target{1003, 1})
	in.Invention = InventionInput{Enabled: true, DecryptorTypeID: 7001, ConfidenceE4: 9000,
		Products: map[int32]int32{2001: 2003}}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	requireBlocked(t, r, "confidence_unreachable", 2003)
	w := blockingCodes(r, "confidence_unreachable")[0]
	require.Contains(t, w.Detail, "for 1 copies")
	require.Contains(t, w.Detail, confNoAnswer)
	require.Empty(t, jobsOf(r, 2001), "no copy job for a blocked invention")
	require.NotEmpty(t, jobsOf(r, 1003), "the T2 product still plans its jobs")
	// The expected rule at the same size still plans: 1 copy, 100000 attempts.
	in.Invention.ConfidenceE4 = 0
	r, err = Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.False(t, r.Totals.Incomplete)
	require.Equal(t, int64(100000), inventionNode(t, r).Invention.Attempts)
}

func TestInventionConfidenceBeyondBoundBlocks(t *testing.T) {
	// 30000 copies exceed the 20000-copy bound of AttemptsForConfidence, so
	// the rule has no answer: a blocking warning, not a bad request. The
	// expected rule at the same size still plans.
	r, err := miniInvention(t, 30000, func(in *PlanInput) { in.Invention.ConfidenceE4 = 9000 })
	require.NoError(t, err)
	requireBlocked(t, r, "confidence_unreachable", 2003)
	// The detail names the bound that was hit, not a generic range error.
	w := blockingCodes(r, "confidence_unreachable")[0]
	require.Contains(t, w.Detail, "copies count exceeds the attempt bound")
	require.Contains(t, w.Detail, "confidence 9000/10000")
	require.Zero(t, r.Totals.InventionAttempts)
	r, err = miniInvention(t, 30000, nil)
	require.NoError(t, err)
	require.False(t, r.Totals.Incomplete)
}

func TestInventionTimeAdvancedIndustryMini(t *testing.T) {
	// Skill 3388 (attr 1961, -3 percent a level) applies to invention, effect
	// 5906. Mini: 8 attempts x 3600 s = 28800 s before the skill.
	// Level 5: x 0.85 = 24480. Level 3: x 0.91 = 26208. Level 0: 28800.
	for _, c := range []struct {
		lvl  int64
		secs int64
	}{{0, 28800}, {3, 26208}, {5, 24480}} {
		// Industry 5 is a manufacturing-time skill: it never touches the
		// invention (activity 8) time.
		r, err := miniInvention(t, 3, func(in *PlanInput) {
			in.Skills.AdvancedIndustry = c.lvl
			in.Skills.Industry = 5
		})
		require.NoError(t, err)
		require.Equal(t, c.secs, jobsOf(r, 2003)[0].Seconds, "AdvInd %d", c.lvl)
	}
}

func TestCopySplitBalanced(t *testing.T) {
	// n = ceil(runs / max) copies, sizes as equal as possible, larger first.
	// 27/10: n 3, 27 = 3 x 9. 21/10: n 3, 21 = 3 x 7. 11/10: n 2, 11 = 6 + 5.
	// 10/10 fits one copy; 1/10 is one copy of 1; a zero or negative cap is
	// one copy of everything; zero runs gives no copy.
	cases := []struct {
		runs, max int64
		want      []int64
	}{
		{27, 10, []int64{9, 9, 9}},
		{21, 10, []int64{7, 7, 7}},
		{11, 10, []int64{6, 5}},
		{10, 10, []int64{10}},
		{1, 10, []int64{1}},
		{25, 10, []int64{9, 8, 8}},
		{27, 0, []int64{27}},
		{0, 10, nil},
	}
	for _, c := range cases {
		require.Equal(t, c.want, splitBalanced(c.runs, c.max), "%d/%d", c.runs, c.max)
	}
}

// miniCopyPlan plans 1003 x qty on the mini pack with the copy limit of
// blueprint 2001 set to maxRuns.
func miniCopyPlan(t *testing.T, qty, maxRuns int64, mod func(*PlanInput)) *PlanResult {
	t.Helper()
	d := patchedPack(t, func(tree map[string]any) {
		blueprintOf(tree, 2001)["MaxRuns"] = float64(maxRuns)
	})
	in := miniInput(Target{1003, qty})
	in.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
	if mod != nil {
		mod(&in)
	}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	return r
}

// A consumer of an invention node waits for the last invention job of the
// node, not for the job whose maximum yield covers its runs. 1003 x 25 splits
// into 25 jobs of 1 run (an invented copy has 1 run, T24). At the default copy
// limit the invention node has 2 jobs, at a copy limit of 2 it has 33. Each T2
// job needs the last invention job: index 1, and index 32.
func TestInventionConsumerWaitsForLastJob(t *testing.T) {
	split := func(in *PlanInput) { in.Split = SplitPolicy{MaxProductionLimit: true} }
	// Default copy limit: two invention jobs, each with a maximum yield of 33
	// runs, more than any T2 job's runs; the old yield allocation gave 0.
	r, err := miniInvention(t, 25, split)
	require.NoError(t, err)
	require.Len(t, jobsOf(r, 2003), 2)
	require.Len(t, jobsOf(r, 1003), 25)
	for _, j := range jobsOf(r, 1003) {
		require.Equal(t, 1, throughOf(r, j.ID, "2003:8"), j.ID)
	}
	// Copy limit 2: 33 invention jobs of 2 runs; a T2 job past the first
	// job's yield (2) still waits for the last (32).
	r = miniCopyPlan(t, 25, 2, split)
	require.Len(t, jobsOf(r, 2003), 33)
	require.Len(t, jobsOf(r, 1003), 25)
	for _, j := range jobsOf(r, 1003) {
		require.Equal(t, 32, throughOf(r, j.ID, "2003:8"), j.ID)
	}
}

func TestCopyNodeMini(t *testing.T) {
	// 1003 x 3 needs 3 copies of the T2 blueprint; P = 91/240 gives
	// ceil(3 x 240 / 91) = 8 attempts. The copy node of 2001 is demanded 8
	// runs; max 5 per copy gives n = 2 copies of 4 runs. Copy time is 480 s
	// per run: 4 x 480 = 1920 s per copy job, no skills or structure.
	// Each invention job runs one copy: 4 attempts, 3600 x 4 = 14400 s,
	// 8 x 4 = 32 Material E.
	r := miniCopyPlan(t, 3, 5, nil)
	var cn PlanNode
	for _, n := range r.Nodes {
		if n.Kind == KindCopy {
			cn = n
		}
	}
	require.Equal(t, int32(2001), cn.TypeID)
	require.Equal(t, int64(8), cn.Demand)
	require.Equal(t, int64(8), cn.Runs)
	require.Equal(t, []string{"2001:5:1", "2001:5:2"}, cn.JobIDs)
	cj := jobsOf(r, 2001)
	require.Len(t, cj, 2)
	for i, j := range cj {
		require.Equal(t, int8(5), j.Activity)
		require.Equal(t, int64(4), j.Runs)
		require.Equal(t, int64(1920), j.Seconds)
		require.Equal(t, int32(2001), j.BlueprintTypeID)
		require.Equal(t, fmt.Sprintf("2001:5:%d", i+1), j.ID)
		require.Empty(t, j.Inputs)
		require.Equal(t, []PlanQty{{2001, 1}}, j.Outputs)
	}
	ij := jobsOf(r, 2003)
	require.Len(t, ij, 2)
	for i, j := range ij {
		require.Equal(t, fmt.Sprintf("2003:8:%d", i+1), j.ID)
		require.Equal(t, int64(4), j.Runs)
		require.Equal(t, int64(14400), j.Seconds)
		require.Equal(t, int64(32), qtyOf(j.Inputs, 3005))
		require.Equal(t, int64(-1), qtyOf(j.Inputs, 2001), "the T1 original is no job input")
		require.Equal(t, []Need{{Node: "2001:5", Through: i}}, j.Needs, "invention job %d waits for its own copy", i+1)
	}
	require.Equal(t, int64(8), inventionNode(t, r).Runs)
	require.Equal(t, int64(8), r.Totals.InventionAttempts)
	require.Empty(t, warnCodes(r, "product_type_unknown"), "a blueprint is not a product type")
	require.Equal(t, int64(64), buyOf(r.BuyList, 3005))
}

func TestCopyJobCarriesAdvancedIndustry(t *testing.T) {
	// One copy of 8 runs (max 40): 480 x 8 = 3840 s. The mini pack lists
	// activity 5 for its one skill (attr 1961, -6 % a level): Advanced
	// Industry 5 gives x0.85, so 3840 x 0.85 = 3264 s. The Science skill is
	// covered on the real pack (TestCopyNodeIshtar).
	r := miniCopyPlan(t, 3, 40, func(in *PlanInput) { in.Skills = Skills{AdvancedIndustry: 5} })
	cj := jobsOf(r, 2001)
	require.Len(t, cj, 1)
	require.Equal(t, int64(3264), cj[0].Seconds)
	r = miniCopyPlan(t, 3, 40, nil)
	require.Equal(t, int64(3840), jobsOf(r, 2001)[0].Seconds)
}

func TestNoT1BlueprintOnBuyListMini(t *testing.T) {
	// The T1 original is never bought: not 2001, not 2002.
	r := miniCopyPlan(t, 3, 5, nil)
	for _, id := range []int32{2001, 2002} {
		require.Equal(t, int64(-1), buyOf(r.BuyList, id), "blueprint %d on the buy list", id)
	}
	require.Equal(t, int64(64), buyOf(r.BuyList, 3005))
}

func TestBlueprintAssumedWarns(t *testing.T) {
	// No blueprint snapshot: the original is assumed at ME 0 TE 0, with one
	// warning naming it, and it costs nothing in the totals.
	r := miniCopyPlan(t, 3, 5, nil)
	var cn PlanNode
	for _, n := range r.Nodes {
		if n.Kind == KindCopy {
			cn = n
		}
	}
	require.Equal(t, &PlanBlueprint{TypeID: 2001, Source: "assumed"}, cn.Blueprint)
	ws := warnCodes(r, "blueprint_assumed")
	require.Len(t, ws, 1)
	require.Equal(t, int32(2001), ws[0].TypeID)
	for _, n := range r.Nodes {
		if n.Kind != KindCopy {
			require.Nil(t, n.Blueprint)
		}
	}
	require.Empty(t, warnCodes(r, "invention_stub"))
}

func TestNoInventionNoBlueprintWarning(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	r, err := Plan(d, miniInput(Target{1001, 5}), Snapshots{})
	require.NoError(t, err)
	require.Empty(t, warnCodes(r, "blueprint_assumed"))
}

func TestCopyZeroAttemptsPlansNoCopy(t *testing.T) {
	// A decryptor with probability 0 leaves P = 0: zero attempts. The one
	// invention job has 0 runs and waits for nothing; the copy node has no
	// demand, so no copy job and no blueprint requirement.
	d := patchedPack(t, func(tree map[string]any) {
		tree["Decryptors"].([]any)[0].(map[string]any)["ProbE4"] = float64(0)
	})
	in := miniInput(Target{1003, 3})
	in.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5, DecryptorTypeID: 7001}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.Len(t, warnCodes(r, "invention_probability_zero"), 1)
	// The T2 node still plans and buys, so the totals are not complete.
	require.True(t, r.Totals.Incomplete)
	ij := jobsOf(r, 2003)
	require.Len(t, ij, 1)
	require.Equal(t, int64(0), ij[0].Runs)
	require.Empty(t, ij[0].Needs)
	require.Empty(t, jobsOf(r, 2001))
	require.Empty(t, warnCodes(r, "blueprint_assumed"))
	for _, n := range r.Nodes {
		require.Nil(t, n.Blueprint)
	}
}

// With probability zero no attempt runs, so the invention node produces
// nothing: Produced follows the attempts, and there is no surplus (no
// negative one either), whatever the demand for copies is.
func TestInventionZeroProbabilityProducesNothing(t *testing.T) {
	d := patchedPack(t, func(tree map[string]any) {
		tree["Decryptors"].([]any)[0].(map[string]any)["ProbE4"] = float64(0)
	})
	in := miniInput(Target{1003, 3})
	in.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5, DecryptorTypeID: 7001}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	n := inventionNode(t, r)
	require.Equal(t, int64(0), n.Runs)
	require.Equal(t, int64(0), n.Invention.Attempts)
	require.Greater(t, n.Invention.Copies, int64(0))
	require.Equal(t, int64(0), n.Produced)
	require.Equal(t, int64(0), n.Surplus)
	for _, j := range jobsOf(r, 2003) {
		for _, o := range j.Outputs {
			require.Equal(t, int64(0), o.Quantity)
		}
	}
}

func TestCopySplitWithDecryptorAndOutputs(t *testing.T) {
	// Decryptor 7001 (P x1.2, runs +1, ME +2, TE +10): a copy has 2 runs,
	// demand 3 gives 2 copies; P = 91/200, attempts ceil(2 x 200 / 91) = 5.
	// Copy limit 3: 5 attempts split 3 + 2, so jobs of 3 and 2 attempts. Each
	// job takes one decryptor per attempt (3 and 2) and 8 Material E per
	// attempt (24 and 16), and outputs runs x 2 runs of the T2 blueprint
	// (6 and 4). The copy node is demanded the 5 runs and produces them.
	r := miniCopyPlan(t, 3, 3, func(in *PlanInput) { in.Invention.DecryptorTypeID = 7001 })
	ij := jobsOf(r, 2003)
	require.Len(t, ij, 2)
	require.Equal(t, []int64{3, 2}, []int64{ij[0].Runs, ij[1].Runs})
	require.Equal(t, []int64{3, 2}, []int64{qtyOf(ij[0].Inputs, 7001), qtyOf(ij[1].Inputs, 7001)})
	require.Equal(t, []int64{24, 16}, []int64{qtyOf(ij[0].Inputs, 3005), qtyOf(ij[1].Inputs, 3005)})
	require.Equal(t, []PlanQty{{2003, 6}}, ij[0].Outputs)
	require.Equal(t, []PlanQty{{2003, 4}}, ij[1].Outputs)
	for _, n := range r.Nodes {
		if n.Kind == KindCopy {
			require.Equal(t, int64(5), n.Produced)
			require.Equal(t, int64(5), n.Runs)
			require.Equal(t, int64(1), n.UnitsPerRun)
			require.Equal(t, int64(0), n.Surplus)
		}
	}
}

// copyConsumers checks the copy contract: every invention job that runs
// consumes exactly one copy job of its blueprint with as many runs, and every
// copy job has exactly one consumer.
func copyConsumers(t *testing.T, r *PlanResult) {
	t.Helper()
	copies := map[string]PlanJob{}
	for _, j := range r.Jobs {
		if j.Activity == 5 {
			copies[j.ID] = j
		}
	}
	require.NotEmpty(t, copies)
	used := map[string][]string{}
	for _, j := range r.Jobs {
		if j.Activity != 8 || j.Runs == 0 {
			continue
		}
		var mine []PlanJob
		for _, nd := range j.Needs {
			dep := fmt.Sprintf("%s:%d", nd.Node, nd.Through+1)
			if c, ok := copies[dep]; ok {
				mine = append(mine, c)
				used[dep] = append(used[dep], j.ID)
			}
		}
		require.Len(t, mine, 1, "invention job %s consumes exactly one copy", j.ID)
		require.Equal(t, mine[0].Runs, j.Runs, "invention job %s runs match copy %s", j.ID, mine[0].ID)
	}
	for id := range copies {
		require.Len(t, used[id], 1, "copy %s has exactly one consumer", id)
	}
}

func TestCopyOneBlueprintTwoInventionsMini(t *testing.T) {
	// Blueprint 2001 invents two T2 blueprints, 2003 and 2004 (1003 and 1004
	// are their products). 1003 x 7: 7 copies, P 91/240, attempts
	// ceil(7 x 240 / 91) = 19, copy limit 5 gives 5, 5, 5, 4. 1004 x 1: 3
	// attempts, one job of 3. The copy node of 2001 is demanded 22 runs and
	// cuts exactly the invention jobs' sizes: 5, 5, 5, 4, 3, so each invention
	// job has its own copy of its own size. A split of the summed 22 attempts
	// would give 5, 5, 4, 4, 4 instead.
	d := patchedPack(t, func(tree map[string]any) {
		tree["Types"] = append(tree["Types"].([]any),
			map[string]any{"ID": 1004, "Group": 100, "Category": 10, "Name": "Mini T2 Product B"},
			map[string]any{"ID": 2004, "Group": 104, "Category": 9, "Name": "Mini T2 Blueprint B"})
		bp := blueprintOf(tree, 2001)
		bp["MaxRuns"] = float64(5)
		inv := activityOf(bp, 8)
		inv["Prods"] = append(inv["Prods"].([]any), map[string]any{"Type": 2004, "N": 1})
		tree["Blueprints"] = append(tree["Blueprints"].([]any), map[string]any{"ID": 2004, "MaxRuns": 10, "Acts": []any{
			map[string]any{"ID": 1, "Time": 1200, "Mats": []any{map[string]any{"Type": 3006, "N": 4}},
				"Prods": []any{map[string]any{"Type": 1004, "N": 1}}, "ProbE4": 0}}})
	})
	in := miniInput(Target{1003, 7}, Target{1004, 1})
	in.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	copyConsumers(t, r)
	var cruns, iruns [][2]any
	for _, j := range r.Jobs {
		switch j.Activity {
		case 5:
			cruns = append(cruns, [2]any{j.ID, j.Runs})
		case 8:
			iruns = append(iruns, [2]any{j.ID, j.Runs})
		}
	}
	require.Equal(t, [][2]any{{"2001:5:1", int64(5)}, {"2001:5:2", int64(5)}, {"2001:5:3", int64(5)},
		{"2001:5:4", int64(4)}, {"2001:5:5", int64(3)}}, cruns)
	require.Equal(t, [][2]any{{"2003:8:1", int64(5)}, {"2003:8:2", int64(5)}, {"2003:8:3", int64(5)},
		{"2003:8:4", int64(4)}, {"2004:8:1", int64(3)}}, iruns)
	for _, n := range r.Nodes {
		if n.Kind == KindCopy {
			require.Equal(t, int64(22), n.Demand)
			require.Equal(t, int64(22), n.Runs)
		}
	}
	for _, j := range r.Jobs {
		if j.Activity == 5 {
			require.Equal(t, []PlanQty{{2001, 1}}, j.Outputs)
		}
	}
}

func TestInventorWithoutCopyRecipeConsumesItMini(t *testing.T) {
	// A copy activity of time 0 is no copy recipe (the loader skips it). The
	// inventor 2001 is then consumed by each attempt, like a relic: 8
	// attempts take 8 of it, a buy line, no copy node, one warning
	// copy_recipe_missing, and the invention job waits for nothing.
	d := patchedPack(t, func(tree map[string]any) {
		activityOf(blueprintOf(tree, 2001), 5)["Time"] = float64(0)
		tree["Types"] = append(tree["Types"].([]any), map[string]any{"ID": 2001, "Group": 104, "Category": 9, "Name": "Mini T1 Blueprint"})
	})
	in := miniInput(Target{1003, 3})
	in.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.Equal(t, int64(8), inventionNode(t, r).Invention.Attempts)
	require.Equal(t, int64(8), buyOf(r.BuyList, 2001))
	require.Equal(t, int64(64), buyOf(r.BuyList, 3005))
	ij := jobsOf(r, 2003)
	require.Len(t, ij, 1)
	require.Equal(t, int64(8), qtyOf(ij[0].Inputs, 2001))
	require.Empty(t, ij[0].Needs)
	for _, n := range r.Nodes {
		require.NotEqual(t, KindCopy, n.Kind)
	}
	require.Empty(t, jobsOf(r, 2001))
	ws := warnCodes(r, "copy_recipe_missing")
	require.Len(t, ws, 1)
	require.Equal(t, int32(2001), ws[0].TypeID)
	require.Empty(t, warnCodes(r, "blueprint_assumed"))
}

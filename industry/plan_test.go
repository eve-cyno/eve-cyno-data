package industry

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

var npc = Facility{Security: "high"}

func miniInput(ts ...Target) PlanInput {
	return PlanInput{Targets: ts, PI: PIPlanned, Manufacturing: npc, Reactions: npc}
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
	r, err := Plan(d, in)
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
	a, err := Plan(d, miniInput(Target{1001, 1}, Target{1002, 1}))
	require.NoError(t, err)
	b, err := Plan(d, miniInput(Target{1002, 1}, Target{1001, 1}))
	require.NoError(t, err)
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	require.Equal(t, string(ja), string(jb))
	for i := 0; i < 10; i++ {
		c, err := Plan(d, miniInput(Target{1002, 1}, Target{1001, 1}))
		require.NoError(t, err)
		jc, _ := json.Marshal(c)
		require.Equal(t, string(ja), string(jc))
	}
}

func TestUnsourcedAreMarketOnly(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	r, err := Plan(d, miniInput(Target{1002, 1}))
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
	_, err := Plan(d, in)
	require.True(t, errors.Is(err, ErrBadInput), "%v", err)
	in = miniInput(Target{1001, 1})
	in.ME = -1
	_, err = Plan(d, in)
	require.True(t, errors.Is(err, ErrBadInput), "%v", err)
	in = miniInput(Target{1001, 1})
	in.PI = "maybe"
	_, err = Plan(d, in)
	require.True(t, errors.Is(err, ErrBadInput), "%v", err)
	in.PI = ""
	_, err = Plan(d, in)
	require.True(t, errors.Is(err, ErrBadInput), "%v", err)
}

func TestPlanMiniInventionAndSchematicAndReaction(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := miniInput(Target{1003, 3}, Target{1201, 12}, Target{1101, 250})
	in.ME = 5
	in.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
	r, err := Plan(d, in)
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
	require.Contains(t, jobsOf(r, 1003)[0].DependsOn, ij[0].ID)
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
	r, err := Plan(d, in)
	require.NoError(t, err)
	require.NotNil(t, r.Jobs[0].Pad)
	in.Pad = false
	r, _ = Plan(d, in)
	require.Nil(t, r.Jobs[0].Pad)
}

func TestPlanRejectsTooManyJobs(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := miniInput(Target{1001, 1_000_000_000_000})
	in.Split = SplitPolicy{MaxProductionLimit: true}
	_, err := Plan(d, in)
	require.True(t, errors.Is(err, ErrBadInput), "%v", err)
}

func TestPlanRejectsInt64Overflow(t *testing.T) {
	// The mini pack with Mini Product needing 1e8 Material A per run: one job
	// (no split cap) whose material quantity passes MaxInt64.
	raw, err := os.ReadFile("testdata/mini.json")
	require.NoError(t, err)
	big := strings.Replace(string(raw), `"Mats":[{"Type":3001,"N":173}]`, `"Mats":[{"Type":3001,"N":100000000}]`, 1)
	require.NotEqual(t, string(raw), big)
	d, err := LoadPack(gz(t, []byte(big)))
	require.NoError(t, err)
	in := miniInput(Target{1001, 1_000_000_000_000})
	_, err = Plan(d, in)
	require.True(t, errors.Is(err, ErrBadInput), "%v", err)
}

func TestRequiredMaterialCheckedOverflow(t *testing.T) {
	_, ok := RequiredMaterialChecked(1<<62, 1<<10, NoBonus)
	require.False(t, ok)
	v, ok := RequiredMaterialChecked(7, 173, MaterialModifier{})
	require.True(t, ok)
	require.Equal(t, RequiredMaterial(7, 173, MaterialModifier{}), v)
}

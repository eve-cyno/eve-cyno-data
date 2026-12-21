//go:build industrypack

package industry_test

import (
	"encoding/json"
	"os"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
)

// Revelation Blueprint 19721 on the real pack: the research fee with the level
// term (IND-RESEARCH, plan D2 and D7). The hand values come from exact
// rational arithmetic (HalfUp at the same points as the engine).
//
// Inputs: one-run manufacturing EIV 1,615,026,218.90 ISK (the adjusted prices
// of testdata/research/revelation-prices.json, in hundredths; each is the
// ESI adjusted price rounded to hundredths, and the price of 57487 is lowered
// by 0.85 ISK so the sum is the round hand EIV: the unmodified fixture sums to
// 1,615,026,219.75 ISK, the cut gives 1,615,026,218.90; the ESI fetch date of
// the fixture prices is not recorded); a null-sec Raitaru 35825
// with the research accelerators 43883 and 43889; Metallurgy, Research and
// Advanced Industry V; the -5 % ME and TE implants found by attribute;
// index 0.14 % (14 E4); Raitaru cost 0.97; tax 0; research SCC 2 %: rate =
// 0.0014 x 0.97 + 0.02 = 0.021358.
// Time = ceil(28000 x dT / 105 x 0.85 x 0.58 x 0.75 x 0.85 x 0.95).
//
//	range   job EIV (ISK)        fee (ISK)            seconds
//	0 to 8   13,921,526,006.92     297,335,952.46     3,603,181
//	0 to 10  78,751,754,673.98   1,681,979,976.33    20,382,592
//	8 to 10  64,830,228,667.06   1,384,644,023.87    16,779,412
//	9 to 10  45,620,645,383.40     974,365,744.10    11,807,572
const revelationSystem = int64(30000142)

func revelationPrices(t *testing.T) map[int32]int64 {
	t.Helper()
	b, err := os.ReadFile("testdata/research/revelation-prices.json")
	require.NoError(t, err)
	raw := map[string]int64{}
	require.NoError(t, json.Unmarshal(b, &raw))
	out := map[int32]int64{}
	for k, v := range raw {
		id, err := strconv.ParseInt(k, 10, 32)
		require.NoError(t, err)
		out[int32(id)] = v
	}
	return out
}

// implantFor finds the first -5 % implant of an activity by attribute.
func implantFor(t *testing.T, d *industry.Data, activity int8) int32 {
	t.Helper()
	for _, im := range d.Implants() {
		if im.E4 != -50000 {
			continue
		}
		for _, a := range im.Activities {
			if a == activity {
				return im.Type
			}
		}
	}
	require.Failf(t, "no implant", "activity %d", activity)
	return 0
}

func revelationResearch(t *testing.T, d *industry.Data, build bool, rq ...industry.ResearchRequest) *industry.PlanResult {
	t.Helper()
	fac := industry.Facility{StructureTypeID: 35825, RigTypeIDs: []int32{43883, 43889}, Security: "null", SystemID: revelationSystem}
	in := industry.PlanInput{
		Targets:       []industry.TargetInput{{TypeID: 19720, Quantity: 1}},
		PI:            industry.PIBought,
		Manufacturing: fac, Reactions: fac,
		Skills: industry.Skills{Metallurgy: 5, Research: 5, AdvancedIndustry: 5,
			Implants: []int32{implantFor(t, d, 4), implantFor(t, d, 3)}},
		Research: rq,
	}
	if !build {
		in.Decisions = map[industry.NodeKey]industry.NodeDecision{{Type: 19720, Activity: 1}: {Choice: industry.ChoiceBuy}}
	}
	snap := industry.Snapshots{AdjustedPrices: revelationPrices(t),
		Indices: map[int64]map[int8]int64{revelationSystem: {3: 14, 4: 14}}}
	r, err := industry.Plan(d, in, snap)
	require.NoError(t, err)
	return r
}

func researchJob(t *testing.T, r *industry.PlanResult, activity int8) industry.PlanJob {
	t.Helper()
	for _, j := range r.Jobs {
		if j.BlueprintTypeID == 19721 && j.Activity == activity {
			return j
		}
	}
	require.Failf(t, "no research job", "activity %d", activity)
	return industry.PlanJob{}
}

func TestRealResearchFeeRevelation(t *testing.T) {
	d := realPack(t)
	for _, c := range []struct {
		from, to      int64
		eiv, fee, sec int64
	}{
		{0, 8, 1_392_152_600_692, 29_733_595_246, 3_603_181},
		{0, 10, 7_875_175_467_398, 168_197_997_633, 20_382_592},
		{8, 10, 6_483_022_866_706, 138_464_402_387, 16_779_412},
		{9, 10, 4_562_064_538_340, 97_436_574_410, 11_807_572},
	} {
		r := revelationResearch(t, d, false, industry.ResearchRequest{Blueprint: 19721, Activity: 4, FromLevel: c.from, ToLevel: c.to})
		j := researchJob(t, r, 4)
		require.NotNil(t, j.Fee, "ME %d to %d", c.from, c.to)
		require.Equal(t, c.eiv, j.Fee.EIV, "job EIV, ME %d to %d", c.from, c.to)
		require.Equal(t, c.fee, j.Fee.Total, "fee, ME %d to %d", c.from, c.to)
		require.Equal(t, c.sec, j.Seconds, "seconds, ME %d to %d", c.from, c.to)
		require.Equal(t, int64(14), j.Fee.Index)
		require.Equal(t, int64(9700), j.Fee.StructureCost)
	}
}

// The TE job of levels 0 to 10 (TE 0 to 20 %) has the same base time and the
// same terms as the ME job, so the same seconds and the same fee.
func TestRealResearchFeeTEEqualsME(t *testing.T) {
	d := realPack(t)
	r := revelationResearch(t, d, false,
		industry.ResearchRequest{Blueprint: 19721, Activity: 4, FromLevel: 0, ToLevel: 10},
		industry.ResearchRequest{Blueprint: 19721, Activity: 3, FromLevel: 0, ToLevel: 10})
	me, te := researchJob(t, r, 4), researchJob(t, r, 3)
	require.Equal(t, int64(20_382_592), te.Seconds)
	require.Equal(t, me.Seconds, te.Seconds)
	require.Equal(t, *me.Fee, *te.Fee)
}

// Guard: the target's buy or build decision does not leak into a research
// job; its seconds and fee are the same either way.
func TestRealResearchFeeIgnoresTargetDecision(t *testing.T) {
	d := realPack(t)
	rq := industry.ResearchRequest{Blueprint: 19721, Activity: 4, FromLevel: 0, ToLevel: 10}
	bought := researchJob(t, revelationResearch(t, d, false, rq), 4)
	built := researchJob(t, revelationResearch(t, d, true, rq), 4)
	require.Equal(t, bought.Seconds, built.Seconds)
	require.Equal(t, *bought.Fee, *built.Fee)
}

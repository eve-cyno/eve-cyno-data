package industry

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// The research fee carries the level term (T(to) - T(from)) / T(1) of the
// research table (IND-RESEARCH, plan D2). The fee base of a research job is
// HalfUp(full x research_base x (T(to) - T(from)) / (10000 x T(1))), with full
// the manufacturing EIV of the job's runs.

// researchFee plans one research job of blueprint 2001 in the cost mini pack
// (one input 3001 at the given adjusted price, in hundredths) and returns its
// fee.
func researchFee(t *testing.T, price int64, sccE4 float64, from, to int64) PlanJobFee {
	t.Helper()
	pk := costPack(t, 1, func(tree map[string]any) {
		// The mini pack has three levels; the fee needs the real ten.
		tree["Research"].(map[string]any)["Levels"] = []any{105.0, 250.0, 595.0, 1414.0, 3360.0, 8000.0, 19000.0, 45255.0, 107700.0, 256000.0}
		for _, f := range tree["Fees"].([]any) {
			if m := f.(map[string]any); m["Key"] == "research_scc" {
				m["E4"] = sccE4
			}
		}
	})
	in := miniInput(Target{1001, 1})
	in.Manufacturing = Facility{Security: "high", SystemID: costSystem}
	in.Research = []ResearchRequest{{Blueprint: 2001, Activity: 4, FromLevel: from, ToLevel: to}}
	snap := Snapshots{AdjustedPrices: map[int32]int64{3001: price},
		Indices: map[int64]map[int8]int64{costSystem: {1: 500, 4: 500}}}
	r, err := Plan(pk, in, snap)
	require.NoError(t, err)
	var res []PlanJob
	for _, j := range jobsOf(r, 2001) {
		if j.Activity == 4 {
			res = append(res, j)
		}
	}
	require.Len(t, res, 1)
	require.NotNil(t, res[0].Fee)
	return *res[0].Fee
}

// The forum case (EVE Forums thread 420677, post 3, stefnia Freir,
// 2023-09-16): "cost to research ME10 = 2438.1 x 0.02 x EIV x (index + 1.5 +
// 0.25) / 100"; for EIV 52,891,564 at index 5 % the game showed 174.5M.
// Hand: job EIV = HalfUp(52,891,564.00 x 200 x 256000 / (10000 x 105)) =
// 2,579,093,406.48; rate = 0.05 + 0.0025 + 0.015 = 0.0675; total =
// 174,088,804.94 ISK (0.24 % under the game's 174.5M, within the forum's own
// EIV drift).
func TestResearchFeeForumCase(t *testing.T) {
	f := researchFee(t, 5_289_156_400, 150, 0, 10)
	require.Equal(t, PlanJobFee{EIV: 257_909_340_648, Index: 500, StructureCost: 10000, RigCost: 10000,
		Tax: 25, SCC: 150, Total: 17_408_880_494}, f)
}

// One level costs what it cost before the level term: (105 - 0) / 105 = 1.
func TestResearchFeeLevelOneUnchanged(t *testing.T) {
	f := researchFee(t, 1001*1, 200, 0, 1)
	// full = 1001, base 2 %: HalfUp(1001 x 200 / 10000) = 20.
	require.Equal(t, int64(20), f.EIV)
}

// ME 8 to 10 is (256000 - 45255) / 105 = 2007.1 times the 0-to-1 job EIV; the
// 0-to-1 value is rounded, so the ratio holds to within half a unit times the
// factor. The exact value is one half-up division, not a ratio.
func TestResearchFeeLevelDelta(t *testing.T) {
	const price = 5_289_156_400
	one := researchFee(t, price, 200, 0, 1).EIV
	got := researchFee(t, price, 200, 8, 10).EIV
	want := float64(one) * float64(256000-45255) / 105
	require.InDelta(t, want, float64(got), 2008*0.5+1, "ME 8 to 10")
	n, d := int64(price)*200*(256000-45255), int64(10000*105)
	require.Equal(t, (2*n+d)/(2*d), got)
}

// A rejected request (from 5 to 3) must not set the fee levels of the accepted
// duplicate (0 to 10) of the same blueprint and activity: the fee is the 0 to
// 10 fee, never negative.
func TestResearchFeeRejectedRequestDoesNotLeak(t *testing.T) {
	pk := costPack(t, 1, func(tree map[string]any) {
		tree["Research"].(map[string]any)["Levels"] = []any{105.0, 250.0, 595.0, 1414.0, 3360.0, 8000.0, 19000.0, 45255.0, 107700.0, 256000.0}
	})
	in := miniInput(Target{1001, 1})
	in.Manufacturing = Facility{Security: "high", SystemID: costSystem}
	in.Research = []ResearchRequest{
		{Blueprint: 2001, Activity: 4, FromLevel: 5, ToLevel: 3},
		{Blueprint: 2001, Activity: 4, FromLevel: 0, ToLevel: 10},
	}
	snap := Snapshots{AdjustedPrices: map[int32]int64{3001: 5_289_156_400},
		Indices: map[int64]map[int8]int64{costSystem: {1: 500, 4: 500}}}
	r, err := Plan(pk, in, snap)
	require.NoError(t, err)
	var fee *PlanJobFee
	for _, j := range jobsOf(r, 2001) {
		if j.Activity == 4 {
			fee = j.Fee
		}
	}
	require.NotNil(t, fee)
	require.Equal(t, int64(257_909_340_648), fee.EIV)
	require.Greater(t, fee.Total, int64(0))
}

//go:build industrypack

package industry_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
	"eve-cyno.dev/go/data/industry/embedded"
	"eve-cyno.dev/go/data/industry/golden"
)

func ishtarInvention(t *testing.T, mod func(*industry.PlanInput)) (*industry.PlanResult, *industry.PlanNode) {
	t.Helper()
	d, err := industry.LoadPack(embedded.Pack)
	require.NoError(t, err)
	golden.SkipIfBuildMoved(t, d.SDEBuild())
	npc := industry.Facility{Security: "high"}
	in := industry.PlanInput{
		Targets: []industry.Target{{TypeID: 12005, Quantity: 10}}, PI: industry.PIBought,
		Manufacturing: npc, Reactions: npc,
		Skills:    industry.Skills{AdvancedIndustry: 5},
		Invention: industry.InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5},
	}
	if mod != nil {
		mod(&in)
	}
	r, err := industry.Plan(d, in)
	require.NoError(t, err)
	for i := range r.Nodes {
		if r.Nodes[i].Kind == industry.KindInvention {
			return r, &r.Nodes[i]
		}
	}
	require.FailNow(t, "no invention node")
	return nil, nil
}

func inventionJob(t *testing.T, r *industry.PlanResult) industry.PlanJob {
	t.Helper()
	for _, j := range r.Jobs {
		if j.Activity == 8 {
			return j
		}
	}
	require.FailNow(t, "no invention job")
	return industry.PlanJob{}
}

func TestInventionNoDecryptorIshtar(t *testing.T) {
	// Ishtar x10, skills 5/5/5, no decryptor: P = 0.26 x (1 + 10/30 + 5/40)
	// = 0.26 x 35/24 = 91/240; 10 runs need 10 copies of 1 run; attempts
	// ceil(10 x 240 / 91) = ceil(26.37) = 27; 8 of each datacore per attempt:
	// 27 x 8 = 216 each; ME 2, TE 4. Time 27 x 128100 = 3458700 s x 0.85
	// (Advanced Industry 5) = 2939895 s.
	r, n := ishtarInvention(t, nil)
	require.Equal(t, industry.PlanInventionInfo{ProbNum: 91, ProbDen: 240, Copies: 10, Attempts: 27}, *n.Invention)
	require.Equal(t, int64(1), n.UnitsPerRun)
	j := inventionJob(t, r)
	require.Equal(t, int64(216), inQty(j, 20410))
	require.Equal(t, int64(216), inQty(j, 20424))
	require.Equal(t, int64(2939895), j.Seconds)
	require.Equal(t, int64(216), buyQty(r, 20410))
	require.Equal(t, int64(216), buyQty(r, 20424))
	var runs int64
	for _, jb := range r.Jobs {
		if jb.TypeID == 12005 {
			require.Equal(t, int64(2), jb.ME)
			require.Equal(t, int64(4), jb.TE)
			runs += jb.Runs
		}
	}
	require.Equal(t, int64(10), runs)
	for _, w := range r.Warnings {
		require.NotEqual(t, "product_pick_default", w.Code, "a single inventor leaves nothing to pick")
		require.NotEqual(t, "invention_stub", w.Code)
	}
}

func TestInventionAttainmentIshtar(t *testing.T) {
	// Attainment 34202: probability x1.8, ME -1, TE +4, runs +4.
	// P = 91/240 x 9/5 = 273/400. A copy has 1+4 = 5 runs: copies
	// ceil(10/5) = 2; attempts ceil(2 x 400 / 273) = ceil(2.93) = 3.
	// Datacores 3 x 8 = 24 each; 3 decryptors; ME 2-1 = 1, TE 4+4 = 8.
	// Time 3 x 128100 = 384300 x 0.85 = 326655 s.
	r, n := ishtarInvention(t, func(in *industry.PlanInput) { in.Invention.DecryptorTypeID = 34202 })
	require.Equal(t, industry.PlanInventionInfo{ProbNum: 273, ProbDen: 400, Copies: 2, Attempts: 3}, *n.Invention)
	require.Equal(t, int64(5), n.UnitsPerRun)
	require.Equal(t, int64(10), n.Produced)
	j := inventionJob(t, r)
	require.Equal(t, int64(24), inQty(j, 20410))
	require.Equal(t, int64(24), inQty(j, 20424))
	require.Equal(t, int64(3), inQty(j, 34202))
	require.Equal(t, int64(3), buyQty(r, 34202))
	require.Equal(t, int64(326655), j.Seconds)
	for _, jb := range r.Jobs {
		if jb.TypeID == 12005 {
			require.Equal(t, int64(1), jb.ME)
			require.Equal(t, int64(8), jb.TE)
		}
	}
}

func TestInventionAdvancedIndustryPerLevelIshtar(t *testing.T) {
	// Layer 4, invention (S4): effect 5906 on skill 3388 applies attribute
	// 1961, -3 percent a level. 27 attempts x 128100 s = 3458700 s; 3 percent
	// of it is 103761 s a level: level 0 3458700, 1 3354939, 2 3251178,
	// 3 3147417, 4 3043656, 5 2939895.
	want := []int64{3458700, 3354939, 3251178, 3147417, 3043656, 2939895}
	for lvl, secs := range want {
		r, _ := ishtarInvention(t, func(in *industry.PlanInput) { in.Skills.AdvancedIndustry = int64(lvl) })
		require.Equal(t, secs, inventionJob(t, r).Seconds, "AdvInd %d", lvl)
	}
}

func TestInventionConfidenceIshtar(t *testing.T) {
	// 10 copies at 0.9 confidence need more than the 27 expected attempts.
	r, n := ishtarInvention(t, func(in *industry.PlanInput) { in.Invention.ConfidenceE4 = 9000 })
	require.Greater(t, n.Invention.Attempts, int64(27))
	require.Equal(t, "confidence", inventionJob(t, r).AttemptsRule)
}

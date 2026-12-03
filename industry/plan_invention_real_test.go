//go:build industrypack

package industry_test

import (
	"fmt"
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
		Targets: []industry.TargetInput{{TypeID: 12005, Quantity: 10}}, PI: industry.PIBought,
		Manufacturing: npc, Reactions: industry.Facility{Security: "null"},
		Skills:    industry.Skills{AdvancedIndustry: 5},
		Invention: industry.InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5},
	}
	if mod != nil {
		mod(&in)
	}
	r, err := industry.Plan(d, in, industry.Snapshots{})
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

// The Ishtar jobs wait for the last of the 3 invention jobs (index 2), not
// for the job whose maximum yield covers their runs (the invention yield is
// not allocated: invention succeeds only by chance).
func TestInventionConsumersWaitForLastJobIshtar(t *testing.T) {
	r, _ := ishtarInvention(t, nil)
	require.Len(t, inventionJobs(r), 3)
	n := 0
	for _, j := range r.Jobs {
		if j.TypeID != 12005 {
			continue
		}
		n++
		var got []industry.Need
		for _, nd := range j.Needs {
			if nd.Node == "12006:8" {
				got = append(got, nd)
			}
		}
		require.Equal(t, []industry.Need{{Node: "12006:8", Through: 2}}, got, j.ID)
	}
	require.Positive(t, n)
}

func TestInventionNoDecryptorIshtar(t *testing.T) {
	// Ishtar x10, skills 5/5/5, no decryptor: P = 0.26 x (1 + 10/30 + 5/40)
	// = 0.26 x 35/24 = 91/240; 10 runs need 10 copies of 1 run; attempts
	// ceil(10 x 240 / 91) = ceil(26.37) = 27; 8 of each datacore per attempt:
	// 27 x 8 = 216 each; ME 2, TE 4. The 27 attempts run as 3 copies of 9
	// (copy limit 10): 3 jobs of 9 x 8 = 72 datacores each, 9 x 128100 =
	// 1152900 s x 0.85 (Advanced Industry 5) = 979965 s each, 2939895 s in
	// all.
	r, n := ishtarInvention(t, nil)
	require.Equal(t, industry.PlanInventionInfo{ProbNum: 91, ProbDen: 240, Copies: 10, Attempts: 27}, *n.Invention)
	require.Equal(t, int64(1), n.UnitsPerRun)
	ij := inventionJobs(r)
	require.Len(t, ij, 3)
	var secs int64
	for _, j := range ij {
		require.Equal(t, int64(9), j.Runs)
		require.Equal(t, int64(72), inQty(j, 20410))
		require.Equal(t, int64(72), inQty(j, 20424))
		require.Equal(t, int64(979965), j.Seconds)
		secs += j.Seconds
	}
	require.Equal(t, int64(2939895), secs)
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
	// 1961, -3 percent a level. 27 attempts x 128100 s = 3458700 s over 3 jobs
	// of 9 (1152900 s each); 3 percent of it is 103761 s a level, an exact
	// 34587 s a job: level 0 3458700, 1 3354939, 2 3251178,
	// 3 3147417, 4 3043656, 5 2939895.
	want := []int64{3458700, 3354939, 3251178, 3147417, 3043656, 2939895}
	for lvl, secs := range want {
		// Industry 5 shortens manufacturing time only: the invention time
		// (activity 8) must not move with it.
		r, _ := ishtarInvention(t, func(in *industry.PlanInput) {
			in.Skills.AdvancedIndustry = int64(lvl)
			in.Skills.Industry = 5
		})
		var sum int64
		for _, j := range inventionJobs(r) {
			sum += j.Seconds
		}
		require.Equal(t, secs, sum, "AdvInd %d", lvl)
	}
}

func TestInventionConfidenceIshtar(t *testing.T) {
	// 10 copies at P = 91/240 (0.379) and confidence 0.9: the least n with
	// P(X >= 10) >= 0.9 for X ~ Binomial(n, 91/240) is 35 (the mean at 35 is
	// 13.3; at 34 the chance is below 0.9).
	r, n := ishtarInvention(t, func(in *industry.PlanInput) { in.Invention.ConfidenceE4 = 9000 })
	require.Equal(t, industry.PlanInventionInfo{ProbNum: 91, ProbDen: 240, Copies: 10, Attempts: 35}, *n.Invention)
	require.Equal(t, "confidence", inventionJob(t, r).AttemptsRule)
}

func copyJobs(r *industry.PlanResult) []industry.PlanJob {
	var out []industry.PlanJob
	for _, j := range r.Jobs {
		if j.Activity == 5 {
			out = append(out, j)
		}
	}
	return out
}

func inventionJobs(r *industry.PlanResult) []industry.PlanJob {
	var out []industry.PlanJob
	for _, j := range r.Jobs {
		if j.Activity == 8 {
			out = append(out, j)
		}
	}
	return out
}

func TestCopyNodeIshtar(t *testing.T) {
	// Ishtar x10, skills 5/5/5: 27 attempts, so 27 copy runs of blueprint 971
	// (max 10 runs per copy): n = ceil(27/10) = 3 copies of 9 runs. Copy base
	// 9600 s per run: 9600 x 9 = 86400 s a copy; Science 5 x0.75 and
	// Advanced Industry 5 x0.85 (skill 3388 lists activity 5): 86400 x 0.6375
	// = 55080 s each, 165240 s in all. Invention: 128100 x 9 x 0.85 = 979965 s
	// a job, 3 jobs; 72 of each datacore a job (8 x 9).
	r, n := ishtarInvention(t, func(in *industry.PlanInput) {
		in.Skills = industry.Skills{AdvancedIndustry: 5, Science: 5}
	})
	require.Equal(t, int64(27), n.Invention.Attempts)
	var cn industry.PlanNode
	for _, nd := range r.Nodes {
		if nd.Kind == industry.KindCopy {
			cn = nd
		}
	}
	require.Equal(t, int32(971), cn.TypeID)
	require.Equal(t, int64(27), cn.Demand)
	require.Equal(t, int64(27), cn.Runs)
	require.Equal(t, []string{"971:5:1", "971:5:2", "971:5:3"}, cn.JobIDs)
	require.Equal(t, &industry.PlanBlueprint{TypeID: 971, Source: "assumed"}, cn.Blueprint)
	cj := copyJobs(r)
	require.Len(t, cj, 3)
	for _, j := range cj {
		require.Equal(t, int64(9), j.Runs)
		require.Equal(t, int64(55080), j.Seconds)
		require.Equal(t, int32(971), j.BlueprintTypeID)
	}
	ij := inventionJobs(r)
	require.Len(t, ij, 3)
	for i, j := range ij {
		require.Equal(t, fmt.Sprintf("12006:8:%d", i+1), j.ID)
		require.Equal(t, int64(9), j.Runs)
		require.Equal(t, int64(979965), j.Seconds)
		require.Equal(t, int64(72), inQty(j, 20410))
		require.Equal(t, int64(72), inQty(j, 20424))
		require.Equal(t, int64(-1), inQty(j, 971))
		require.Equal(t, []industry.Need{{Node: "971:5", Through: i}}, j.Needs)
	}
	require.Equal(t, int64(216), buyQty(r, 20410))
	require.Equal(t, int64(27), r.Totals.InventionAttempts)
	for _, j := range cj {
		require.Equal(t, []industry.PlanQty{{TypeID: 971, Quantity: 1}}, j.Outputs)
	}
	for _, w := range r.Warnings {
		require.NotEqual(t, "product_type_unknown", w.Code, "a blueprint is not a product type")
	}
}

func TestInventionOutputsAreMaximumYieldIshtar(t *testing.T) {
	// The Outputs of an invention job are the maximum yield: runs x runs per
	// copy, as if every attempt succeeded. The node's Produced is the
	// expectation: 10 copies of 1 run. 3 jobs of 9 attempts give 27.
	r, n := ishtarInvention(t, nil)
	var sum int64
	for _, j := range inventionJobs(r) {
		require.Equal(t, []industry.PlanQty{{TypeID: 12006, Quantity: 9}}, j.Outputs)
		sum += j.Outputs[0].Quantity
	}
	require.Equal(t, int64(27), sum)
	require.Equal(t, int64(10), n.Produced)
}

func TestCopyNodeIshtarScienceOnly(t *testing.T) {
	// Science 5 alone: 9600 x 9 x 0.75 = 64800 s per copy job; no Advanced
	// Industry leaves the invention job at 128100 x 9 = 1152900 s.
	r, _ := ishtarInvention(t, func(in *industry.PlanInput) {
		in.Skills = industry.Skills{Science: 5}
	})
	cj := copyJobs(r)
	require.Len(t, cj, 3)
	for _, j := range cj {
		require.Equal(t, int64(64800), j.Seconds)
	}
	for _, j := range inventionJobs(r) {
		require.Equal(t, int64(1152900), j.Seconds)
	}
}

func TestNoT1BlueprintOnBuyList(t *testing.T) {
	r, _ := ishtarInvention(t, nil)
	require.Equal(t, int64(-1), buyQty(r, 971), "the T1 original is no buy line")
	var assumed int
	for _, w := range r.Warnings {
		if w.Code == "blueprint_assumed" {
			require.Equal(t, int32(971), w.TypeID)
			assumed++
		}
	}
	require.Equal(t, 1, assumed)
}

// Rig 43880 (a standard science rig, security attributes 1.0 / 1.9 / 2.1) has
// one invention row: kind time, filter 0 ("all blueprints"), bonus -20
// percent. A Raitaru's invention time factor is 0.85, Advanced Industry 5 is
// 0.85. A job of 9 attempts is 1152900 s before modifiers. High sec: x 0.85 x
// 0.85 x (1 - 0.20 x 1.0) = 0.578, 1152900 x 0.578 = 666376.2, ceiled to
// 666377 s a job, 1999131 s over 3 jobs. Null sec: x 0.7225 x (1 - 0.20 x
// 2.1 = 0.58), 1152900 x 0.41905 = 483122.745, ceiled to 483123 s a job,
// 1449369 s over 3 jobs. No rig_unmodelled.
func TestInventionScienceRigFilterZeroIshtar(t *testing.T) {
	for _, c := range []struct {
		sec  string
		want int64
	}{{"high", 1999131}, {"null", 1449369}} {
		r, _ := ishtarInvention(t, func(in *industry.PlanInput) {
			in.Manufacturing = industry.Facility{StructureTypeID: 35825, RigTypeIDs: []int32{43880}, Security: c.sec}
		})
		var sum int64
		for _, j := range inventionJobs(r) {
			sum += j.Seconds
			require.Equal(t, []int32{43880}, termRigIDs(j.Time.Rigs), c.sec)
		}
		require.Equal(t, c.want, sum, c.sec)
		require.NotEqual(t, int64(2939895), sum, c.sec)
		for _, w := range r.Warnings {
			require.NotEqual(t, "rig_unmodelled", w.Code, c.sec)
		}
	}
}

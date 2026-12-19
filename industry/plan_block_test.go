package industry

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// requireBlocked checks that the plan has exactly one blocking warning of the
// code, on typ, that typ has no jobs, and that the totals are incomplete.
func requireBlocked(t *testing.T, r *PlanResult, code string, typ int32) {
	t.Helper()
	ws := blockingCodes(r, code)
	require.Len(t, ws, 1, "%+v", r.Warnings)
	require.Equal(t, typ, ws[0].TypeID)
	require.Equal(t, SeverityBlocking, ws[0].Severity)
	require.Empty(t, jobsOf(r, typ))
	require.True(t, r.Totals.Incomplete)
	for _, n := range r.Nodes {
		if n.TypeID == typ && n.Kind != KindResearch {
			require.Empty(t, n.JobIDs)
			require.Zero(t, n.Runs)
			require.Zero(t, n.Produced)
		}
	}
}

// requireBlockedNode checks that the plan has exactly one blocking warning of
// the code on typ (other nodes may carry the same code), that typ has no jobs
// and that the totals are incomplete.
func requireBlockedNode(t *testing.T, r *PlanResult, code string, typ int32) {
	t.Helper()
	n := 0
	for _, w := range blockingCodes(r, code) {
		if w.TypeID == typ {
			n++
			require.Equal(t, SeverityBlocking, w.Severity)
		}
	}
	require.Equal(t, 1, n, "%+v", r.Warnings)
	require.Empty(t, jobsOf(r, typ))
	require.True(t, r.Totals.Incomplete)
	for _, nd := range r.Nodes {
		if nd.TypeID == typ && nd.Kind != KindResearch {
			require.Empty(t, nd.JobIDs)
			require.Zero(t, nd.Runs)
			require.Zero(t, nd.Produced)
		}
	}
}

// miniWithMat is the mini pack with Mini Product (1001) needing n Material A
// (3001) per run instead of 173.
func miniWithMat(t *testing.T, n string) *Data {
	t.Helper()
	raw, err := os.ReadFile("testdata/mini.json")
	require.NoError(t, err)
	s := strings.Replace(string(raw), `"Mats":[{"Type":3001,"N":173}]`, `"Mats":[{"Type":3001,"N":`+n+`}]`, 1)
	require.NotEqual(t, string(raw), s)
	d, err := LoadPack(gz(t, []byte(s)))
	require.NoError(t, err)
	return d
}

// 1e12 Mini Products at 40 runs a job need 2.5e10 jobs, past maxJobsPerNode:
// a blocking job_limit warning on 1001 and no error (ruling 1).
func TestPlanWarnsTooManyJobs(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := miniInput(Target{1001, 1_000_000_000_000})
	in.Split = SplitPolicy{MaxProductionLimit: true}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	requireBlocked(t, r, "job_limit", 1001)
	require.Contains(t, blockingCodes(r, "job_limit")[0].Detail, "100000")
	// The blocked node pushes no demand: Material A has no buy line.
	require.Equal(t, int64(-1), buyOf(r.BuyList, 3001))
	require.Zero(t, r.Totals.ManufacturingRuns)
	require.Equal(t, int64(maxJobsPerNode), r.Rules.MaxJobsPerNode)
	require.Equal(t, int64(maxDemand), r.Rules.MaxDemand)
}

// 1e12 runs x 1e7 Material A is 1e19, past MaxInt64 (9.2e18): the material
// quantity of the one job leaves int64, so the node gets int64_overflow (not
// demand_implausible, which needs a sum that still fits).
func TestPlanWarnsInt64Overflow(t *testing.T) {
	d := miniWithMat(t, "10000000")
	r, err := Plan(d, miniInput(Target{1001, 1_000_000_000_000}), Snapshots{})
	require.NoError(t, err)
	requireBlocked(t, r, "int64_overflow", 1001)
	require.Empty(t, blockingCodes(r, "demand_implausible"))
	require.Equal(t, int64(-1), buyOf(r.BuyList, 3001))
}

// demandAdd reports a sum that leaves int64 and leaves the demand as it was.
func TestDemandAddOverflow(t *testing.T) {
	p := &planner{demand: []int64{math.MaxInt64 - 1, 5}, byType: map[int32]int{7: 0, 8: 1}}
	be := p.demandAdd(PlanQty{7, 2})
	require.NotNil(t, be)
	require.Equal(t, "int64_overflow", be.code)
	require.Contains(t, be.detail, "type 7")
	require.Equal(t, int64(math.MaxInt64-1), p.demand[0])
	// The sum that fits is added and journalled; rollback restores it.
	require.Nil(t, p.demandAdd(PlanQty{8, 3}))
	require.Equal(t, int64(8), p.demand[1])
	require.Nil(t, p.demandAdd(PlanQty{8, math.MaxInt64 - 8}))
	require.Equal(t, int64(math.MaxInt64), p.demand[1])
	p.rollbackDemand()
	require.Equal(t, int64(5), p.demand[1])
	// A type outside byType (an invention or copy input) adds nothing.
	require.Nil(t, p.demandAdd(PlanQty{9, math.MaxInt64}))
}

// 1e12 runs x 10000 Material A is 1e16, over maxDemand (1e15) but inside
// int64: the leaf 3001 gets demand_implausible and is not bought; 1001 itself
// plans its job.
func TestDemandImplausible(t *testing.T) {
	d := miniWithMat(t, "10000")
	r, err := Plan(d, miniInput(Target{1001, 1_000_000_000_000}), Snapshots{})
	require.NoError(t, err)
	ws := blockingCodes(r, "demand_implausible")
	require.Len(t, ws, 1)
	require.Equal(t, int32(3001), ws[0].TypeID)
	require.True(t, r.Totals.Incomplete)
	require.Equal(t, int64(-1), buyOf(r.BuyList, 3001))
	require.Len(t, jobsOf(r, 1001), 1)
	require.Empty(t, blockingCodes(r, "int64_overflow"))
	// Exactly maxDemand is still plausible.
	d = miniWithMat(t, "1000")
	r, err = Plan(d, miniInput(Target{1001, 1_000_000_000_000}), Snapshots{})
	require.NoError(t, err)
	require.Empty(t, blockingCodes(r, "demand_implausible"))
	require.False(t, r.Totals.Incomplete)
	require.Equal(t, int64(maxDemand), buyOf(r.BuyList, 3001))
}

// Two targets share Material A; 1001 is blocked by job_limit. The jobs, buy
// list, surplus and run totals of 1002 equal its single-target plan byte for
// byte.
func TestBlockingNodeDoesNotStarveOthers(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	split := SplitPolicy{MaxProductionLimit: true}
	both := miniInput(Target{1001, 1_000_000_000_000}, Target{1002, 7})
	both.Split = split
	one := miniInput(Target{1002, 7})
	one.Split = split
	rb, err := Plan(d, both, Snapshots{})
	require.NoError(t, err)
	ro, err := Plan(d, one, Snapshots{})
	require.NoError(t, err)
	requireBlocked(t, rb, "job_limit", 1001)
	require.False(t, ro.Totals.Incomplete)
	js := func(v any) string {
		b, err := json.Marshal(v)
		require.NoError(t, err)
		return string(b)
	}
	require.NotEmpty(t, ro.Jobs)
	require.Equal(t, js(ro.Jobs), js(rb.Jobs))
	require.Equal(t, js(ro.BuyList), js(rb.BuyList))
	require.Equal(t, js(ro.Surplus), js(rb.Surplus))
	tb, to := rb.Totals, ro.Totals
	tb.Incomplete = false
	require.Equal(t, to, tb)
}

// A node blocked after it pushed demand takes that demand back, and only its
// own: 1001 and 1002 each need a private material (3001, 3002) and 5e6 of a
// shared one (3003) per run. At 1e12 runs each, the second node decided
// overflows 3003 after pushing its private material; that material is not
// bought, while the first node's private material is.
func TestBlockedNodeRollsBackItsDemand(t *testing.T) {
	raw, err := os.ReadFile("testdata/mini.json")
	require.NoError(t, err)
	s := string(raw)
	for old, repl := range map[string]string{
		`"Mats":[{"Type":3001,"N":173}]`:                     `"Mats":[{"Type":3001,"N":1},{"Type":3003,"N":5000000}]`,
		`"Mats":[{"Type":3001,"N":50},{"Type":57442,"N":3}]`: `"Mats":[{"Type":3002,"N":1},{"Type":3003,"N":5000000}]`,
	} {
		require.Equal(t, 1, strings.Count(s, old))
		s = strings.Replace(s, old, repl, 1)
	}
	d, err := LoadPack(gz(t, []byte(s)))
	require.NoError(t, err)
	r, err := Plan(d, miniInput(Target{1001, 1_000_000_000_000}, Target{1002, 1_000_000_000_000}), Snapshots{})
	require.NoError(t, err)
	ws := blockingCodes(r, "int64_overflow")
	require.Len(t, ws, 1, "%+v", r.Warnings)
	blocked, other := ws[0].TypeID, int32(1001)
	if blocked == 1001 {
		other = 1002
	}
	require.Contains(t, []int32{1001, 1002}, blocked)
	requireBlocked(t, r, "int64_overflow", blocked)
	require.Len(t, jobsOf(r, other), 1)
	private := map[int32]int32{1001: 3001, 1002: 3002}
	require.Equal(t, int64(-1), buyOf(r.BuyList, private[blocked]))
	require.Positive(t, buyOf(r.BuyList, private[other]))
}

// A split node blocked partway through its jobs drops the jobs and run totals
// it had already added. 1001 (40 runs a job) and 1002 (100 runs a job) each
// push 5e18 of Material C over 1000 jobs; the second node decided overflows
// int64 after some of its jobs are planned.
func TestBlockedSplitNodeDropsItsJobs(t *testing.T) {
	raw, err := os.ReadFile("testdata/mini.json")
	require.NoError(t, err)
	s := string(raw)
	for old, repl := range map[string]string{
		`"Mats":[{"Type":3001,"N":173}]`:                     `"Mats":[{"Type":3003,"N":125000000000000}]`,
		`"Mats":[{"Type":3001,"N":50},{"Type":57442,"N":3}]`: `"Mats":[{"Type":3003,"N":50000000000000}]`,
	} {
		require.Equal(t, 1, strings.Count(s, old))
		s = strings.Replace(s, old, repl, 1)
	}
	d, err := LoadPack(gz(t, []byte(s)))
	require.NoError(t, err)
	in := miniInput(Target{1001, 40_000}, Target{1002, 100_000})
	in.Split = SplitPolicy{MaxProductionLimit: true}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	ws := blockingCodes(r, "int64_overflow")
	require.Len(t, ws, 1, "%+v", r.Warnings)
	blocked := ws[0].TypeID
	runs := map[int32]int64{1001: 40_000, 1002: 100_000}
	require.Contains(t, runs, blocked)
	requireBlocked(t, r, "int64_overflow", blocked)
	other := int32(1001)
	if blocked == 1001 {
		other = 1002
	}
	require.Len(t, jobsOf(r, other), 1000)
	require.Len(t, r.Jobs, 1000)
	require.Equal(t, runs[other], r.Totals.ManufacturingRuns)
}

// The invention node splits its attempts into jobs of at most the copy limit
// (patched to 1 for 2001): 40,000 Tech II runs are 40,000 copies of 1 run, so
// manufacturing is 40,000 jobs (inside the limit), and ceil(40,000 x 240 / 91)
// = 105,495 attempts are just past 1 x 100,000, so the invention node is
// blocked with job_limit and the copy node gets no demand. The size is just
// past the limit so that a regression of the guard fails cleanly instead of
// building millions of jobs.
func TestInventionJobLimit(t *testing.T) {
	d := patchedPack(t, func(tree map[string]any) { blueprintOf(tree, 2001)["MaxRuns"] = 1.0 })
	in := miniInput(Target{1003, 40_000})
	in.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	ws := blockingCodes(r, "job_limit")
	require.Len(t, ws, 1, "%+v", r.Warnings)
	require.Equal(t, int32(2003), ws[0].TypeID)
	require.True(t, r.Totals.Incomplete)
	for _, j := range r.Jobs {
		require.NotEqual(t, int8(8), j.Activity)
		require.NotEqual(t, int8(5), j.Activity)
	}
	require.Len(t, jobsOf(r, 1003), 40_000)
}

// The copy node blocks when the invention jobs it serves need more copies
// than maxJobsPerNode. One invention node never asks for that many; several
// sharing one Tech I blueprint can, so it is driven directly.
func TestCopyJobLimit(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	p := &planner{d: d, res: &PlanResult{}, warns: warnSet{}, rules: map[string]string{},
		copySizes: map[int32][]int64{2001: make([]int64, maxJobsPerNode+1)}}
	be := p.copyRuns(GraphNode{TypeID: 2001, Kind: KindCopy}, &PlanNode{}, 1)
	require.NotNil(t, be)
	require.Equal(t, "job_limit", be.code)
	require.Empty(t, p.res.Jobs)
}

// A recipe that needs its own product (directly or through other recipes)
// is well-formed input: the re-entered node gets a blocking recipe_cycle
// warning instead of ErrCycle, and pushes no demand.
func TestPlanWarnsRecipeCycle(t *testing.T) {
	d := loadTestPack(t, "mini-cycle.json")
	r, err := Plan(d, PlanInput{Targets: TargetInputs(Target{1, 3}), Manufacturing: npc, Reactions: npc}, Snapshots{})
	require.NoError(t, err)
	requireBlocked(t, r, "recipe_cycle", 1)
	require.Empty(t, jobsOf(r, 2))
	require.Empty(t, r.Jobs)
	// Expand without the option keeps refusing a cycle.
	_, err = Expand(d, []Target{{1, 3}}, ExpandOptions{})
	require.ErrorIs(t, err, ErrCycle)
}

// runCap blocks only past maxJobsPerNode: exactly the limit fits. Driven
// directly, as a plan of 100,000 jobs is too slow for a unit test.
func TestRunCapJobLimitEdge(t *testing.T) {
	p := &planner{rules: map[string]string{}}
	p.in.Split.MaxProductionLimit = true
	gn := GraphNode{TypeID: 1001, Kind: KindManufacturing, Producer: &Producer{MaxRuns: 1, Time: 60}}
	c, be := p.runCap(gn, maxJobsPerNode, 0, Terms{}, 0, 0)
	require.Nil(t, be)
	require.Equal(t, int64(1), c)
	_, be = p.runCap(gn, maxJobsPerNode+1, 0, Terms{}, 0, 0)
	require.NotNil(t, be)
	require.Equal(t, "job_limit", be.code)
}

func TestCeilDiv64(t *testing.T) {
	for _, c := range []struct{ n, d, want int64 }{
		{0, 3, 0}, {1, 3, 1}, {3, 3, 1}, {4, 3, 2},
		{math.MaxInt64, 1, math.MaxInt64},
		{math.MaxInt64, 2, math.MaxInt64/2 + 1},
		{math.MaxInt64, math.MaxInt64, 1},
		{-1, 2, 0}, {-3, 2, -1}, {-4, 2, -2}, {math.MinInt64, 2, math.MinInt64 / 2},
		{5, 0, 0}, {5, -1, 0},
	} {
		require.Equal(t, c.want, ceilDiv64(c.n, c.d), "%d/%d", c.n, c.d)
	}
}

func TestJobSecondsChecked(t *testing.T) {
	s, ok := JobSecondsChecked(10, 600, TimeModifier{StructureE4: 10000})
	require.True(t, ok)
	require.Equal(t, int64(6000), s)
	require.Equal(t, JobSeconds(10, 600, TimeModifier{StructureE4: 10000}), s)
	_, ok = JobSecondsChecked(math.MaxInt64, 600, TimeModifier{StructureE4: 10000})
	require.False(t, ok)
}

// bareMulAllowed lists the products in plan_*.go that scale by a constant or
// compute in another domain than quantities; every other product of the
// planner goes through mulChecked or a checked rule (RequiredMaterialChecked,
// JobSecondsChecked).
var bareMulAllowed = map[string]bool{}

// TestNoBareMultiplication scans plan_*.go (tests excluded) for a binary * or
// *= that is not on the allow-list.
func TestNoBareMultiplication(t *testing.T) {
	files, err := filepath.Glob("plan_*.go")
	require.NoError(t, err)
	require.NotEmpty(t, files)
	var bad []string
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		require.NoError(t, err)
		fs := token.NewFileSet()
		af, err := parser.ParseFile(fs, f, src, 0)
		require.NoError(t, err)
		text := func(n ast.Node) string {
			return string(src[fs.Position(n.Pos()).Offset:fs.Position(n.End()).Offset])
		}
		ast.Inspect(af, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.BinaryExpr:
				if x.Op == token.MUL && !bareMulAllowed[text(x)] {
					bad = append(bad, fs.Position(x.Pos()).String()+": "+text(x))
				}
			case *ast.AssignStmt:
				if x.Tok == token.MUL_ASSIGN {
					bad = append(bad, fs.Position(x.Pos()).String()+": "+text(x))
				}
			}
			return true
		})
	}
	require.Empty(t, bad, "bare multiplications; use mulChecked")
}

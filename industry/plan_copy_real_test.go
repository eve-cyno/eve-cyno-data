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

func realInvention(t *testing.T, targets ...industry.Target) *industry.PlanResult {
	t.Helper()
	return realInventionWith(t, nil, targets...)
}

// realInventionWith plans the targets with invention on, after edit has
// changed the input (nil for none).
func realInventionWith(t *testing.T, edit func(*industry.PlanInput), targets ...industry.Target) *industry.PlanResult {
	t.Helper()
	d, err := industry.LoadPack(embedded.Pack)
	require.NoError(t, err)
	golden.SkipIfBuildMoved(t, d.SDEBuild())
	npc := industry.Facility{Security: "high"}
	in := industry.PlanInput{
		Targets: industry.TargetInputs(targets...), PI: industry.PIBought, Manufacturing: npc, Reactions: industry.Facility{Security: "null"},
		Skills:    industry.Skills{AdvancedIndustry: 5},
		Invention: industry.InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5},
	}
	if edit != nil {
		edit(&in)
	}
	r, err := industry.Plan(d, in, industry.Snapshots{})
	require.NoError(t, err)
	return r
}

// buyRDb decides both R.Db types of blueprint 13000's copy materials as bought.
func buyRDb(in *industry.PlanInput) {
	in.Decisions = map[industry.NodeKey]industry.NodeDecision{
		{Type: 11463, Activity: 1}: {Choice: industry.ChoiceBuy},
		{Type: 11466, Activity: 1}: {Choice: industry.ChoiceBuy},
	}
}

// nodesOf returns the plan nodes of a type.
func nodesOf(r *industry.PlanResult, typ int32) []industry.PlanNode {
	var out []industry.PlanNode
	for _, n := range r.Nodes {
		if n.TypeID == typ {
			out = append(out, n)
		}
	}
	return out
}

func TestCopyCrowAndRaptorShareOneInventor(t *testing.T) {
	// Blueprint 684 invents both the Crow blueprint (11177) and the Raptor
	// blueprint (11179), copy limit 30. Crow x11: 26 attempts, Raptor x5: 12
	// attempts (P 3000/10000 x 35/24 = 7/16: ceil(11 x 16 / 7) = 26 and
	// ceil(5 x 16 / 7) = 12). Each invention job consumes one copy of its own
	// size: the copies are 26 and 12 runs, not the 19 and 19 that cutting
	// the summed 38 runs would give.
	r := realInvention(t, industry.Target{TypeID: 11176, Quantity: 11}, industry.Target{TypeID: 11178, Quantity: 5})
	for _, n := range r.Nodes {
		if n.Kind == industry.KindInvention {
			require.Contains(t, []int64{26, 12}, n.Invention.Attempts)
		}
	}
	require.Equal(t, int64(38), r.Totals.InventionAttempts)
	copies := copyJobs(r)
	require.NotEmpty(t, copies)
	used := map[string]int{}
	var iruns, cruns int64
	for _, j := range inventionJobs(r) {
		var mine []industry.PlanJob
		for _, c := range copies {
			for _, nd := range j.Needs {
				if fmt.Sprintf("%s:%d", nd.Node, nd.Through+1) == c.ID {
					mine = append(mine, c)
					used[c.ID]++
				}
			}
		}
		require.Len(t, mine, 1, j.ID)
		require.Equal(t, mine[0].Runs, j.Runs, "%s vs %s", j.ID, mine[0].ID)
		iruns += j.Runs
	}
	for _, c := range copies {
		require.Equal(t, 1, used[c.ID], "copy %s has exactly one consumer", c.ID)
		cruns += c.Runs
		require.LessOrEqual(t, c.Runs, int64(30))
	}
	require.Equal(t, int64(38), iruns)
	require.Equal(t, int64(38), cruns)
}

func TestInventorRelicIsConsumedTengu(t *testing.T) {
	// The Tengu blueprint 29985 is invented from relic 30752 (20 runs per
	// copy), which has no copy activity: each attempt consumes one relic. It
	// is a buy line of as many as there are attempts, with the warning
	// copy_recipe_missing and no copy node.
	r := realInvention(t, industry.Target{TypeID: 29984, Quantity: 1})
	var attempts int64
	for _, n := range r.Nodes {
		require.NotEqual(t, industry.KindCopy, n.Kind)
		if n.Kind == industry.KindInvention {
			require.Equal(t, int32(29985), n.TypeID)
			attempts = n.Invention.Attempts
		}
	}
	require.Positive(t, attempts)
	require.Equal(t, attempts, buyQty(r, 30752))
	require.Equal(t, int64(attempts*3), buyQty(r, 20412))
	var ws int
	for _, w := range r.Warnings {
		if w.Code == "copy_recipe_missing" {
			require.Equal(t, int32(30752), w.TypeID)
			ws++
		}
	}
	require.Equal(t, 1, ws)
	require.Empty(t, copyJobs(r))
	for _, j := range inventionJobs(r) {
		require.Empty(t, j.Needs)
	}
}

// Blueprint 13000 (Prototype Cloaking Device I) has copy materials in the SDE:
// 20 Data Sheets (3812), 1 R.Db - Ishukone (11463) and 1 R.Db - CreoDron
// (11466) per copy job. Copying is never free (spec 6.3): the copy job lists
// them and they are inputs like any other. Data Sheets have no producer and
// are bought; the R.Db types have manufacturing blueprints (11885, 11878), so
// they are bought under a buy decision and built under the default policy.
func TestCopyMaterialsOfBlueprint13000(t *testing.T) {
	d, err := industry.LoadPack(embedded.Pack)
	require.NoError(t, err)
	golden.SkipIfBuildMoved(t, d.SDEBuild())
	cr, ok := d.CopyRecipe(13000)
	require.True(t, ok)
	require.Equal(t, []industry.Qty{{Type: 3812, N: 20}, {Type: 11463, N: 1}, {Type: 11466, N: 1}}, cr.Mats)
	r := realInventionWith(t, buyRDb, industry.Target{TypeID: 11577, Quantity: 5})
	var found bool
	for _, j := range r.Jobs {
		if j.Activity == 5 && j.BlueprintTypeID == 13000 {
			found = true
			require.Equal(t, []industry.PlanQty{{TypeID: 3812, Quantity: 20}, {TypeID: 11463, Quantity: 1}, {TypeID: 11466, Quantity: 1}}, j.Inputs)
		}
	}
	require.True(t, found)
	require.Equal(t, int64(20), buyQty(r, 3812))
	require.Equal(t, int64(1), buyQty(r, 11463))
	require.Equal(t, int64(1), buyQty(r, 11466))

	built := realInvention(t, industry.Target{TypeID: 11577, Quantity: 5})
	require.Equal(t, int64(20), buyQty(built, 3812))
	for _, typ := range []int32{11463, 11466} {
		require.Equal(t, int64(-1), buyQty(built, typ), "type %d is built, not bought", typ)
		ns := nodesOf(built, typ)
		require.Len(t, ns, 1, "type %d", typ)
		require.Equal(t, industry.KindManufacturing, ns[0].Kind)
		require.Equal(t, int64(1), ns[0].Demand, "type %d", typ)
		require.NotEmpty(t, ns[0].JobIDs)
	}
}

// A copy material that is also a target is one demand: R.Db - Ishukone
// (11463) and R.Db - CreoDron (11466) as targets of a plan that copies
// blueprint 13000 get one node each, whose demand is the target plus the copy
// jobs' need. Decided as bought, that node is one buy line with one
// market_only warning when the type is market-only.
func TestCopyMaterialAlsoTargetOneBuyLineReal(t *testing.T) {
	d, err := industry.LoadPack(embedded.Pack)
	require.NoError(t, err)
	golden.SkipIfBuildMoved(t, d.SDEBuild())
	targets := []industry.Target{{TypeID: 11577, Quantity: 5}, {TypeID: 11463, Quantity: 3}, {TypeID: 11466, Quantity: 2}}
	r := realInventionWith(t, buyRDb, targets...)
	var copies int64
	for _, j := range copyJobs(r) {
		require.Equal(t, int32(13000), j.BlueprintTypeID, j.ID)
		copies++
	}
	require.Positive(t, copies)
	requireUniqueBuyLines(t, r)
	require.Equal(t, 3+copies, buyQty(r, 11463))
	require.Equal(t, 2+copies, buyQty(r, 11466))
	require.Equal(t, 20*copies, buyQty(r, 3812))

	built := realInvention(t, targets...)
	requireUniqueBuyLines(t, built)
	for typ, want := range map[int32]int64{11463: 3 + copies, 11466: 2 + copies} {
		ns := nodesOf(built, typ)
		require.Len(t, ns, 1, "type %d", typ)
		require.Equal(t, industry.KindManufacturing, ns[0].Kind)
		require.Equal(t, want, ns[0].Demand, "type %d", typ)
		require.Equal(t, int64(-1), buyQty(built, typ))
	}
	for _, typ := range []int32{3812, 11463, 11466} {
		var mo int
		for _, w := range r.Warnings {
			if w.Code == "market_only" && w.TypeID == typ {
				mo++
			}
		}
		want := 0
		if d.IsMarketOnly(typ) {
			want = 1
		}
		require.Equal(t, want, mo, "type %d", typ)
	}
}

// requireUniqueBuyLines checks that no type has two buy lines and that each
// market-only line has exactly one market_only warning.
func requireUniqueBuyLines(t *testing.T, r *industry.PlanResult) {
	t.Helper()
	seen := map[int32]bool{}
	for _, b := range r.BuyList {
		require.False(t, seen[b.TypeID], "type %d has two buy lines", b.TypeID)
		seen[b.TypeID] = true
	}
	mo := map[int32]int{}
	for _, w := range r.Warnings {
		if w.Code == "market_only" {
			mo[w.TypeID]++
		}
	}
	for _, b := range r.BuyList {
		if b.MarketOnly {
			require.Equal(t, 1, mo[b.TypeID], "type %d", b.TypeID)
		}
	}
}

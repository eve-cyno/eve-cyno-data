//go:build industrypack

package industry_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
	"eve-cyno.dev/go/data/industry/embedded"
	"eve-cyno.dev/go/data/industry/golden"
)

func realInvention(t *testing.T, targets ...industry.Target) *industry.PlanResult {
	t.Helper()
	d, err := industry.LoadPack(embedded.Pack)
	require.NoError(t, err)
	golden.SkipIfBuildMoved(t, d.SDEBuild())
	npc := industry.Facility{Security: "high"}
	r, err := industry.Plan(d, industry.PlanInput{
		Targets: industry.TargetInputs(targets...), PI: industry.PIBought, Manufacturing: npc, Reactions: npc,
		Skills:    industry.Skills{AdvancedIndustry: 5},
		Invention: industry.InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5},
	})
	require.NoError(t, err)
	return r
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
			for _, dep := range j.DependsOn {
				if dep == c.ID {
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
		require.Empty(t, j.DependsOn)
	}
}

// Blueprint 13000 (Prototype Cloaking Device I) has copy materials in the SDE:
// 20 Data Sheets (3812), 1 R.Db - Ishukone (11466) and 1 R.Db - CreoDron
// (11463) per copy job. Copying is never free (spec 6.3): the copy job lists
// them and the plan buys them once for the one copy of the plan.
func TestCopyMaterialsOfBlueprint13000(t *testing.T) {
	d, err := industry.LoadPack(embedded.Pack)
	require.NoError(t, err)
	golden.SkipIfBuildMoved(t, d.SDEBuild())
	cr, ok := d.CopyRecipe(13000)
	require.True(t, ok)
	require.Equal(t, []industry.Qty{{Type: 3812, N: 20}, {Type: 11463, N: 1}, {Type: 11466, N: 1}}, cr.Mats)
	r := realInvention(t, industry.Target{TypeID: 11577, Quantity: 5})
	var found bool
	for _, j := range r.Jobs {
		if j.Activity == 5 && j.BlueprintTypeID == 13000 {
			found = true
			require.Equal(t, []industry.PlanQty{{TypeID: 3812, Quantity: 20}, {TypeID: 11463, Quantity: 1}, {TypeID: 11466, Quantity: 1}}, j.Inputs)
		}
	}
	require.True(t, found)
	for _, b := range r.BuyList {
		switch b.TypeID {
		case 3812:
			require.Equal(t, int64(20), b.Quantity)
		case 11463, 11466:
			require.Equal(t, int64(1), b.Quantity)
		}
	}
}

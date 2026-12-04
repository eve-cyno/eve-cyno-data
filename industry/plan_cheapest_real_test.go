//go:build industrypack

package industry_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
	"eve-cyno.dev/go/data/industry/embedded"
	"eve-cyno.dev/go/data/industry/golden"
)

// (e) The Ishtar plan of the layer-7 goldens under the cheapest policy, with
// fees (every activity's index in one system, an adjusted price on every type)
// and a price on every type: leaves at 1.00 ISK; a buildable product at 0.01
// ISK (bought) or 10,000,000 ISK (built) by the parity of its type id, so the
// plan mixes both choices. It completes, and every node carries its costs:
// a buyCost on every market node, a buildCost on every built node and on
// every manufacturing or reaction node pass 2 bought.
func TestCheapestRealIshtar(t *testing.T) {
	d, err := industry.LoadPack(embedded.Pack)
	require.NoError(t, err)
	golden.SkipIfBuildMoved(t, d.SDEBuild())
	var in industry.PlanInput
	for _, c := range layer7Cases() {
		if c.name == "ishtar" {
			in = c.in
		}
	}
	require.NotEmpty(t, in.Targets)
	const sys int64 = 30000142
	in.Manufacturing.SystemID = sys
	in.Reactions.SystemID = sys
	bare := realPlan(t, d, in)

	snap := industry.Snapshots{
		Prices:         map[int32]industry.PriceEntry{},
		AdjustedPrices: map[int32]int64{},
		Indices:        map[int64]map[int8]int64{sys: {1: 500, 5: 500, 8: 500, 11: 500}},
	}
	for _, n := range bare.Nodes {
		snap.AdjustedPrices[n.TypeID] = 100
		price := int64(100)
		if n.Kind == industry.KindManufacturing || n.Kind == industry.KindReaction {
			price = 1_000_000_000
			if n.TypeID%2 == 1 {
				price = 1
			}
		}
		if n.Kind != industry.KindInvention && n.Kind != industry.KindCopy {
			snap.Prices[n.TypeID] = industry.PriceEntry{Unit: price}
		}
	}
	for _, j := range bare.Jobs {
		for _, q := range j.Inputs {
			snap.AdjustedPrices[q.TypeID] = 100
			if _, ok := snap.Prices[q.TypeID]; !ok {
				snap.Prices[q.TypeID] = industry.PriceEntry{Unit: 100}
			}
		}
	}

	in.DefaultPolicy = industry.PolicyCheapest
	r, err := industry.Plan(d, in, snap)
	require.NoError(t, err)
	for _, w := range r.Warnings {
		require.NotEqual(t, industry.SeverityBlocking, w.Severity, "%s %d %s", w.Code, w.TypeID, w.Detail)
	}
	require.False(t, r.Totals.Incomplete)

	bought, built := 0, 0
	for _, n := range r.Nodes {
		switch n.Kind {
		case industry.KindInvention, industry.KindCopy, industry.KindResearch:
			require.Nil(t, n.BuyCost, "%s", n.Key)
			require.NotNil(t, n.BuildCost, "%s", n.Key)
			continue
		case industry.KindManufacturing, industry.KindReaction:
			require.NotNil(t, n.BuildCost, "%s", n.Key)
			built++
		case industry.KindLeaf:
			if n.RebuildKey != nil && n.RebuildKey.Activity != 0 {
				require.NotNil(t, n.BuildCost, "%s", n.Key)
				bought++
			}
		}
		require.NotNil(t, n.BuyCost, "%s", n.Key)
	}
	require.Positive(t, bought, "some node is bought")
	require.Greater(t, built, 1, "some node besides the target is built")

	again, err := industry.Plan(d, in, snap)
	require.NoError(t, err)
	a, err := json.Marshal(r)
	require.NoError(t, err)
	b, err := json.Marshal(again)
	require.NoError(t, err)
	require.Equal(t, string(a), string(b), "two runs give the same bytes")
}

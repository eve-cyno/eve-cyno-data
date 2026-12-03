//go:build industrypack

package industry_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
)

// The M0 regression: an Avatar planned with PI "planned" takes 1,817,861
// schematic cycles in total, each schematic node rounded up once.
func TestRealAvatarPICycles(t *testing.T) {
	d := realPack(t)
	npc := industry.Facility{Security: "high"}
	in := industry.PlanInput{Targets: []industry.TargetInput{{TypeID: 11567, Quantity: 1}},
		PI: industry.PIPlanned, Manufacturing: npc, Reactions: industry.Facility{Security: "null"}}
	r := realPlan(t, d, in)
	require.Equal(t, int64(1817861), r.Totals.SchematicCycles)
	var sum, nodes int64
	for _, n := range r.Nodes {
		if n.Kind == industry.KindSchematic {
			nodes++
			sum += n.Runs
			require.Equal(t, (n.Demand+n.UnitsPerRun-1)/n.UnitsPerRun, n.Runs, "type %d", n.TypeID)
		}
	}
	require.Equal(t, int64(1817861), sum)
	require.Positive(t, nodes)

	// Bought globally with every schematic node planned by decision gives the
	// same plan.
	in.PI = industry.PIBought
	in.Decisions = map[industry.NodeKey]industry.NodeDecision{}
	for _, n := range r.Nodes {
		if n.Kind == industry.KindSchematic {
			in.Decisions[industry.NodeKey{Type: n.TypeID}] = industry.NodeDecision{Choice: industry.ChoiceBuild}
		}
	}
	r2 := realPlan(t, d, in)
	require.Equal(t, int64(1817861), r2.Totals.SchematicCycles)

	// One schematic above the leaves (Depth > 0) bought by decision leaves its
	// subtree out.
	var top int32
	for _, n := range r.Nodes {
		if n.Kind == industry.KindSchematic && n.Depth > 0 {
			top = n.TypeID
			break
		}
	}
	require.NotZero(t, top)
	in.PI = industry.PIPlanned
	in.Decisions = map[industry.NodeKey]industry.NodeDecision{{Type: top}: {Choice: industry.ChoiceBuy}}
	r3 := realPlan(t, d, in)
	require.Less(t, r3.Totals.SchematicCycles, int64(1817861))
}

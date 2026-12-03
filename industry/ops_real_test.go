//go:build industrypack

package industry_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
)

// Ishtar (12005) is built from Ishtar Blueprint (12006): one run, 240000 s,
// inputs start with 626 x1 and 3828 x150.
// The blueprint id lists the same manufacturing activity first, then the
// research and copying activities.
func TestRecipeIshtarBlueprint(t *testing.T) {
	d := realPack(t)

	ship, err := industry.Recipe(d, industry.RecipeInput{TypeID: 12005})
	require.NoError(t, err)
	require.Equal(t, "Ishtar", ship.Name)
	require.False(t, ship.Blueprint)
	require.Len(t, ship.Activities, 1)
	m := ship.Activities[0]
	require.Equal(t, "manufacturing", m.Kind)
	require.Equal(t, int32(12006), m.BlueprintID)
	require.Equal(t, "Ishtar Blueprint", m.BlueprintName)
	require.Equal(t, int64(240000), m.Seconds)
	require.Equal(t, []industry.PlanQty{{TypeID: 12005, Quantity: 1}}, m.Outputs)
	require.Equal(t, industry.PlanQty{TypeID: 626, Quantity: 1}, m.Inputs[0])
	require.Equal(t, industry.PlanQty{TypeID: 3828, Quantity: 150}, m.Inputs[1])

	bp, err := industry.Recipe(d, industry.RecipeInput{TypeID: 12006})
	require.NoError(t, err)
	require.True(t, bp.Blueprint, "a blueprint is a type too; it must still answer as a blueprint")
	require.Equal(t, "Ishtar Blueprint", bp.Name)
	require.GreaterOrEqual(t, len(bp.Activities), 4)
	require.Equal(t, m, bp.Activities[0])
	kinds := []string{}
	for _, a := range bp.Activities {
		kinds = append(kinds, a.Kind)
	}
	require.Equal(t, []string{"manufacturing", "research", "research", "copy"}, kinds[:4])
	require.Equal(t, []int8{1, 3, 4, 5}, []int8{bp.Activities[0].Activity, bp.Activities[1].Activity,
		bp.Activities[2].Activity, bp.Activities[3].Activity})

	// A blueprint id is never a search hit, under any kind.
	for _, kind := range []string{"", "buildable", "plannable", "any"} {
		hits, err := industry.Search(d, industry.SearchInput{Text: "ishtar blueprint", Kind: kind})
		require.NoError(t, err)
		for _, h := range hits {
			require.NotEqual(t, int32(12006), h.TypeID, kind)
		}
	}
}

package industry

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestInfoFields(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	got := Info(d)
	require.Equal(t, EngineVersion, got.EngineVersion)
	require.Equal(t, "mini", got.SDEBuild)
	require.Equal(t, d.SHA256(), got.PackSHA256)
	require.Equal(t, 2, got.PackFormat)
	require.Equal(t, Rules(), got.Rules)
	require.NotNil(t, got.LoadWarnings)
	// Fees come in pack order with the patch and source of each.
	require.Equal(t, []InfoFee{
		{"scc_surcharge", 400, "21.06", "spec s6"},
		{"research_scc", 200, "2025-07-17", "UNVERIFIED analysis 34"},
	}, got.Fees)
	raw, err := json.Marshal(got)
	require.NoError(t, err)
	require.Contains(t, string(raw), `"packFormat":2`)
	require.Contains(t, string(raw), `"fees":[{"key":"scc_surcharge","e4":400,"patch":"21.06","source":"spec s6"}`)
}

func TestCatalogMini(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	c := Catalog(d, CatalogInput{})
	require.Equal(t, []CatalogStructure{{6001, "Mini Engineering Complex", 1404, 2, 9900, 9700, 8500, 0}}, c.Structures)
	// Rig 5001: one material row, filter 7, bonus attr 2594 = -20000.
	require.Equal(t, []CatalogRig{{TypeID: 5001, Name: "Mini Rig", Size: 2, NullE4: 21000,
		Sources: []CatalogRigSource{{Activity: 1, Kind: "material", StructAttr: 2592, FilterID: 7, BonusE4: -20000}}}}, c.Rigs)
	require.Equal(t, []CatalogFilter{{7, "Mini G1", []int32{100}, []int32{}}}, c.Filters)
	require.Equal(t, []CatalogDecryptor{{7001, "", 12000, 2, 10, 1}}, c.Decryptors)
	require.Equal(t, []CatalogBonus{{7101, "", 440, -10000, []int8{1}}}, c.Implants)
	require.Equal(t, []CatalogBonus{{7201, "", 1961, -30000, []int8{1, 5, 8, 3, 4}}}, c.Skills)
	require.Equal(t, []CatalogServiceModule{
		{35877, "", "supercap_shipyard"}, {35881, "", "cap_shipyard"}, {81623, "", "sov_upgrade"}}, c.ServiceModules)
	require.Equal(t, []CatalogActivity{{0, "planetary"}, {1, "manufacturing"}, {3, "te_research"},
		{4, "me_research"}, {5, "copying"}, {8, "invention"}, {11, "reactions"}}, c.Activities)
	require.Empty(t, c.Unknown)
	raw, err := json.Marshal(c)
	require.NoError(t, err)
	require.NotContains(t, string(raw), ":null", "every list is [], never null")
}

// Rig 5001 is the only rig of the mini pack; 6001 is a structure and 99 is
// nothing. Unknown ids come back in request order, once each.
func TestCatalogUnknownRig(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	c := Catalog(d, CatalogInput{RigTypeIDs: []int32{99, 5001, 6001, 99, 5001}})
	require.Len(t, c.Rigs, 1)
	require.Equal(t, int32(5001), c.Rigs[0].TypeID)
	require.Equal(t, []int32{99, 6001}, c.Unknown)

	// An empty list is a request for no rigs, not for all of them.
	c = Catalog(d, CatalogInput{RigTypeIDs: []int32{}})
	require.Empty(t, c.Rigs)
	require.Empty(t, c.Unknown)
	require.NotEmpty(t, c.Structures)
}

func searchPack(t *testing.T, types []TypeRow, marketOnly ...int32) *Data {
	t.Helper()
	raw, err := json.Marshal(Pack{Format: 2, SDEBuild: "s", Types: types, MarketOnly: marketOnly})
	require.NoError(t, err)
	d, err := LoadPack(gz(t, raw))
	require.NoError(t, err)
	return d
}

func hitIDs(h []SearchHit) []int32 {
	out := []int32{}
	for _, x := range h {
		out = append(out, x.TypeID)
	}
	return out
}

// Text "rig": exact is 1 ("Rig"); prefixes are 3 ("RIGEL", folded "rigel")
// and 5 ("Rigid"), by folded name; substrings are 2 ("Big Rig") and 4
// ("Frig"); 7 and 8 share the name "Rigx" (prefix) and sort by id; 6's id
// is not the text.
func TestSearchOrder(t *testing.T) {
	d := searchPack(t, []TypeRow{
		{ID: 1, Name: "Rig"}, {ID: 2, Name: "Big Rig"}, {ID: 3, Name: "RIGEL"}, {ID: 4, Name: "Frig"},
		{ID: 5, Name: "Rigid"}, {ID: 6, Name: "Other"}, {ID: 8, Name: "Rigx"}, {ID: 7, Name: "Rigx"},
	})
	got, err := Search(d, SearchInput{Text: " rig "})
	require.NoError(t, err)
	require.Equal(t, []int32{1, 3, 5, 7, 8, 2, 4}, hitIDs(got))
	require.Equal(t, SearchHit{TypeID: 1, Name: "Rig"}, got[0])

	got, err = Search(d, SearchInput{Text: "rig", Limit: 3})
	require.NoError(t, err)
	require.Equal(t, []int32{1, 3, 5}, hitIDs(got))
}

// The id bucket comes last: type 6 is named "Six" and type 55 "Item 6x";
// the text "6" matches 55 by substring and 6 by id, and the id match is after.
func TestSearchIDBucketLast(t *testing.T) {
	d := searchPack(t, []TypeRow{{ID: 6, Name: "Six"}, {ID: 55, Name: "Item 6x"}, {ID: 7, Name: ""}})
	got, err := Search(d, SearchInput{Text: "6"})
	require.NoError(t, err)
	require.Equal(t, []int32{55, 6}, hitIDs(got))
	got, err = Search(d, SearchInput{Text: "7"})
	require.NoError(t, err)
	require.Equal(t, []int32{7}, hitIDs(got), "an unnamed type is found by id")
}

func TestSearchKindsMini(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	for _, c := range []struct {
		text, kind string
		want       []int32
	}{
		// 1001 is exact ("Mini Product"), 1002 a prefix; no other name holds it.
		{"mini product", "buildable", []int32{1001, 1002}},
		{"product", "buildable", []int32{1201, 1001, 1002, 1101, 1003}},
		{"mini unsourced", "buildable", []int32{}},
		{"mini unsourced", "plannable", []int32{57442}},
		{"mini unsourced", "any", []int32{57442}},
		{"mini unsourced", "", []int32{57442}},
		// Material D (3004) is market-only; A, B, C, E, F are not producible.
		{"material", "plannable", []int32{3004}},
		{"material", "any", []int32{3001, 3002, 3003, 3004, 3005, 3006}},
		// 2003 is a type row and a blueprint (the invented T2 one): a
		// blueprint is not searchable under any kind, not even by id.
		{"blueprint", "any", []int32{}},
		{"blueprint", "", []int32{}},
		{"blueprint", "plannable", []int32{}},
		{"2003", "any", []int32{}},
	} {
		got, err := Search(d, SearchInput{Text: c.text, Kind: c.kind})
		require.NoError(t, err)
		require.Equal(t, c.want, hitIDs(got), c.text+"/"+c.kind)
	}
}

func TestSearchLimitAndErrors(t *testing.T) {
	var types []TypeRow
	for i := int32(1); i <= 60; i++ {
		types = append(types, TypeRow{ID: i, Name: fmt.Sprintf("T%02d", i)})
	}
	d := searchPack(t, types)
	got, err := Search(d, SearchInput{Text: "t"})
	require.NoError(t, err)
	require.Len(t, got, 20, "default limit")
	got, err = Search(d, SearchInput{Text: "t", Limit: 1000})
	require.NoError(t, err)
	require.Len(t, got, 50, "limit is cut to 50")
	require.Equal(t, int32(1), got[0].TypeID)
	require.Equal(t, int32(50), got[49].TypeID)

	for _, in := range []SearchInput{{Text: ""}, {Text: "  "}, {Text: "t", Limit: -1}, {Text: "t", Kind: "all"}} {
		_, err := Search(d, in)
		require.ErrorIs(t, err, ErrBadInput, fmt.Sprint(in))
	}
}

func TestRecipeMini(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	adv := []RecipeSkill{{7201, "", 1961, -30000}}

	r, err := Recipe(d, RecipeInput{TypeID: 1001})
	require.NoError(t, err)
	require.Equal(t, &RecipeResult{TypeID: 1001, Name: "Mini Product", Activities: []RecipeActivity{{
		Kind: "manufacturing", Activity: 1, BlueprintID: 2001, BlueprintName: "Mini Blueprint", Seconds: 600,
		Inputs: []PlanQty{{3001, 173}}, Outputs: []PlanQty{{1001, 1}}, RunsPerCopy: 40, Skills: adv}}}, r)

	r, err = Recipe(d, RecipeInput{TypeID: 1101})
	require.NoError(t, err)
	require.Len(t, r.Activities, 1)
	a := r.Activities[0]
	require.Equal(t, "reaction", a.Kind)
	require.Equal(t, int8(11), a.Activity)
	require.Equal(t, int32(2101), a.BlueprintID)
	require.Equal(t, int64(10800), a.Seconds)
	require.Equal(t, []PlanQty{{3002, 100}, {3003, 5}}, a.Inputs)
	require.Equal(t, []PlanQty{{1101, 200}}, a.Outputs)
	require.Equal(t, []RecipeSkill{}, a.Skills, "no pack skill shortens reactions")

	r, err = Recipe(d, RecipeInput{TypeID: 1201})
	require.NoError(t, err)
	require.Len(t, r.Activities, 1)
	a = r.Activities[0]
	require.Equal(t, "schematic", a.Kind)
	require.Equal(t, int32(4001), a.BlueprintID)
	require.Equal(t, int64(3600), a.Seconds)
	require.Equal(t, []PlanQty{{3004, 40}}, a.Inputs)
	require.Equal(t, []PlanQty{{1201, 5}}, a.Outputs)
	require.Zero(t, a.RunsPerCopy)

	// A market-only leaf has no activity.
	r, err = Recipe(d, RecipeInput{TypeID: 3004})
	require.NoError(t, err)
	require.True(t, r.MarketOnly)
	require.Equal(t, []RecipeActivity{}, r.Activities)

	_, err = Recipe(d, RecipeInput{TypeID: 999999})
	require.ErrorIs(t, err, ErrUnknownType)
}

// The same activity has the same kind whether asked by product or by blueprint.
func TestRecipeKindsAgree(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	byProduct, err := Recipe(d, RecipeInput{TypeID: 1101})
	require.NoError(t, err)
	byFormula, err := Recipe(d, RecipeInput{TypeID: 2101})
	require.NoError(t, err)
	require.Equal(t, "reaction", byProduct.Activities[0].Kind)
	require.Equal(t, byProduct.Activities[0].Kind, byFormula.Activities[0].Kind)
	require.Equal(t, int8(11), byFormula.Activities[0].Activity)

	byProduct, err = Recipe(d, RecipeInput{TypeID: 1001})
	require.NoError(t, err)
	byBP, err := Recipe(d, RecipeInput{TypeID: 2001})
	require.NoError(t, err)
	require.Equal(t, byProduct.Activities[0].Kind, byBP.Activities[0].Kind)
	require.Equal(t, "copy", byBP.Activities[1].Kind)
	require.Equal(t, int8(5), byBP.Activities[1].Activity)
}

// Research (3 and 4) share the kind "research"; the activity id tells them
// apart. An id outside the table falls back to "activity_N".
func TestRecipeResearchAndFallbackKinds(t *testing.T) {
	act := func(id int8) Activity { return Activity{ID: id, Time: 100} }
	raw, err := json.Marshal(Pack{Format: 2, SDEBuild: "s",
		Types:      []TypeRow{{ID: 1, Name: "X"}},
		Blueprints: []Blueprint{{ID: 50, MaxRuns: 1, Acts: []Activity{act(3), act(4), act(9)}}}})
	require.NoError(t, err)
	d, err := LoadPack(gz(t, raw))
	require.NoError(t, err)
	r, err := Recipe(d, RecipeInput{TypeID: 50})
	require.NoError(t, err)
	require.Len(t, r.Activities, 3)
	require.Equal(t, []string{"research", "research", "activity_9"},
		[]string{r.Activities[0].Kind, r.Activities[1].Kind, r.Activities[2].Kind})
	require.Equal(t, []int8{3, 4, 9}, []int8{r.Activities[0].Activity, r.Activities[1].Activity, r.Activities[2].Activity})
}

// A zero or negative type id is bad input, not an unknown type.
func TestRecipeRejectsZeroID(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	for _, id := range []int32{0, -5} {
		_, err := Recipe(d, RecipeInput{TypeID: id})
		require.ErrorIs(t, err, ErrBadInput)
		require.NotErrorIs(t, err, ErrUnknownType)
	}
}

// Blueprint 2001 lists its activities in pack order: manufacturing, copying
// (480 s, no products) and invention (3600 s, 8 of 3005 into 2003, 2600).
func TestRecipeBlueprintMini(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	r, err := Recipe(d, RecipeInput{TypeID: 2001})
	require.NoError(t, err)
	require.True(t, r.Blueprint)
	require.Equal(t, "Mini Blueprint", r.Name)
	require.Len(t, r.Activities, 3)
	require.Equal(t, []string{"manufacturing", "copy", "invention"},
		[]string{r.Activities[0].Kind, r.Activities[1].Kind, r.Activities[2].Kind})
	cp := r.Activities[1]
	require.Equal(t, int64(480), cp.Seconds)
	require.Equal(t, []PlanQty{}, cp.Inputs)
	require.Equal(t, []PlanQty{}, cp.Outputs)
	inv := r.Activities[2]
	require.Equal(t, int64(3600), inv.Seconds)
	require.Equal(t, []PlanQty{{3005, 8}}, inv.Inputs)
	require.Equal(t, []PlanQty{{2003, 1}}, inv.Outputs)
	require.Equal(t, int64(2600), inv.ProbE4)
	require.Equal(t, int64(40), inv.RunsPerCopy)
	require.Len(t, inv.Skills, 1, "skill 7201 applies to invention")
}

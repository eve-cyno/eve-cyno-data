package tools

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"eve-cyno.dev/go/data/industry"
	"github.com/stretchr/testify/require"
)

// packForRequestTest loads the built industry pack without the industrypack build tag, so the
// request tests run in the plain ./tools/ package run. The pack is git-ignored (build it with
// go run ./cmd/industrypack); on a checkout without it the tests that need it skip.
func packForRequestTest(t *testing.T) *industry.Data {
	t.Helper()
	b, err := os.ReadFile("../industry/embedded/pack.json.gz")
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("industry/embedded/pack.json.gz is not built (go run ./cmd/industrypack -sde ... -out industry/embedded/pack.json.gz)")
	}
	require.NoError(t, err)
	d, err := industry.LoadPack(b)
	require.NoError(t, err)
	return d
}

func TestProductionRequestDefaults(t *testing.T) {
	for _, in := range []map[string]any{
		{"item_name": "Rifter"},
		// null, "", false, {} and [] count as absent.
		{"item_name": "Rifter", "runs": nil, "me_level": nil, "te_level": nil, "system": "  ", "system_cost_index": nil,
			"facility": map[string]any{}, "reaction_facility": nil, "reactions": "", "pi": "", "policy": "",
			"invention": false, "decryptor": "", "skills": map[string]any{}, "alpha": false, "include_cost": false,
			"facility_tax_pct": nil, "station_rig_level": nil},
	} {
		r, removed, err := parseProductionRequest(in)
		require.NoError(t, err)
		require.Empty(t, removed)
		require.Equal(t, "Rifter", r.Item)
		require.Equal(t, 1, r.Runs)
		require.Equal(t, 10, r.ME)
		require.Equal(t, 20, r.TE)
		require.False(t, r.MESet)
		require.False(t, r.TESet)
		require.Equal(t, "buy", r.Reactions)
		require.Equal(t, "buy", r.PI)
		require.Equal(t, "build", r.Policy)
		require.False(t, r.Invention)
		require.False(t, r.SkillsSet)
		require.False(t, r.CostIndexSet)
		require.False(t, r.TaxSet)
		require.Nil(t, r.Facility)
		require.Nil(t, r.ReactionFacility)
	}
}

func TestProductionRequestExplicitValues(t *testing.T) {
	r, _, err := parseProductionRequest(map[string]any{
		"item_name": " Rifter ", "runs": float64(5), "me_level": float64(0), "te_level": float64(4),
		"system": "Jita", "system_cost_index": 0.05, "facility_tax_pct": 2.5, "include_cost": true, "alpha": true,
		"reactions": "build", "pi": "build", "policy": "buy", "invention": true, "decryptor": "Process Decryptor",
		"facility":          map[string]any{"structure": "Raitaru", "rigs": []any{"A", "B"}, "security": "low"},
		"reaction_facility": map[string]any{"structure": "Athanor"},
		"skills":            map[string]any{"industry": float64(5), "implants": []any{"X"}, "levels": map[string]any{"Foo": float64(3)}},
	})
	require.NoError(t, err)
	require.Equal(t, "Rifter", r.Item)
	require.Equal(t, 5, r.Runs)
	require.Equal(t, 0, r.ME)
	require.True(t, r.MESet)
	require.Equal(t, 4, r.TE)
	require.True(t, r.TESet)
	require.True(t, r.CostIndexSet)
	require.InDelta(t, 0.05, r.CostIndex, 1e-12)
	require.True(t, r.TaxSet)
	require.InDelta(t, 2.5, r.TaxPct, 1e-12)
	require.True(t, r.IncludeCost && r.Alpha && r.Invention)
	require.Equal(t, "Raitaru", r.Facility.Structure)
	require.Equal(t, []string{"A", "B"}, r.Facility.Rigs)
	require.Equal(t, "low", r.Facility.Security)
	require.Equal(t, "Athanor", r.ReactionFacility.Structure)
	require.True(t, r.SkillsSet)
	require.EqualValues(t, 5, r.Skills.Industry)
	require.Equal(t, []string{"X"}, r.Skills.Implants)
	require.Equal(t, map[string]int{"Foo": 3}, r.Skills.Levels)
}

func TestProductionRequestErrors(t *testing.T) {
	longList := func(n int) []any {
		out := make([]any, n)
		for i := range out {
			out[i] = "x"
		}
		return out
	}
	levels := func(n int) map[string]any {
		out := map[string]any{}
		for i := 0; i < n; i++ {
			out["s"+strings.Repeat("a", i)] = float64(1)
		}
		return out
	}
	cases := []struct {
		name string
		in   map[string]any
		want string
	}{
		{"no item", map[string]any{}, "item_name"},
		{"blank item", map[string]any{"item_name": "  "}, "item_name"},
		{"runs low", map[string]any{"item_name": "R", "runs": float64(0)}, "runs"},
		{"runs high", map[string]any{"item_name": "R", "runs": float64(10001)}, "runs"},
		{"me low", map[string]any{"item_name": "R", "me_level": float64(-1)}, "me_level"},
		{"me high", map[string]any{"item_name": "R", "me_level": float64(11)}, "me_level"},
		{"te high", map[string]any{"item_name": "R", "te_level": float64(21)}, "te_level"},
		{"te low", map[string]any{"item_name": "R", "te_level": float64(-1)}, "te_level"},
		{"runs fractional", map[string]any{"item_name": "R", "runs": 1.5}, "runs"},
		{"runs string", map[string]any{"item_name": "R", "runs": "many"}, "runs"},
		{"runs bool", map[string]any{"item_name": "R", "runs": true}, "runs"},
		{"level null skill", map[string]any{"item_name": "R", "skills": map[string]any{"levels": map[string]any{"Science": nil}}}, "skills.levels"},
		{"index high", map[string]any{"item_name": "R", "system_cost_index": 1.5}, "system_cost_index"},
		{"index negative", map[string]any{"item_name": "R", "system_cost_index": -0.1}, "system_cost_index"},
		{"tax high", map[string]any{"item_name": "R", "facility_tax_pct": 10.5}, "facility_tax_pct"},
		{"tax negative", map[string]any{"item_name": "R", "facility_tax_pct": -1.0}, "facility_tax_pct"},
		{"levels count", map[string]any{"item_name": "R", "skills": map[string]any{"levels": levels(65)}}, "skills.levels"},
		{"level value", map[string]any{"item_name": "R", "skills": map[string]any{"levels": map[string]any{"A": float64(6)}}}, "skills.levels"},
		{"implants count", map[string]any{"item_name": "R", "skills": map[string]any{"implants": longList(11)}}, "skills.implants"},
		{"skill range", map[string]any{"item_name": "R", "skills": map[string]any{"industry": float64(6)}}, "skills.industry"},
		{"rigs count", map[string]any{"item_name": "R", "facility": map[string]any{"rigs": longList(4)}}, "facility.rigs"},
		{"bad security", map[string]any{"item_name": "R", "facility": map[string]any{"security": "wormhole"}}, "facility.security"},
		{"bad reactions", map[string]any{"item_name": "R", "reactions": "maybe"}, "reactions"},
		{"bad pi", map[string]any{"item_name": "R", "pi": "maybe"}, "pi"},
		{"bad policy", map[string]any{"item_name": "R", "policy": "maybe"}, "policy"},
		{"reactions build without facility", map[string]any{"item_name": "R", "reactions": "build"}, "reaction_facility"},
		{"cheapest without cost", map[string]any{"item_name": "R", "policy": "cheapest"}, "include_cost"},
		{"cheapest without index", map[string]any{"item_name": "R", "policy": "cheapest", "include_cost": true}, "system_cost_index"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, _, err := parseProductionRequest(c.in)
			require.Error(t, err)
			var be *badRequestError
			require.True(t, errors.As(err, &be), "want a bad_request error, got %v", err)
			require.Contains(t, err.Error(), c.want)
		})
	}
	// The Q3 message names the parameter and its fields.
	_, _, err := parseProductionRequest(map[string]any{"item_name": "R", "reactions": "build"})
	require.ErrorContains(t, err, "reaction_facility")
	require.ErrorContains(t, err, "structure")
	require.ErrorContains(t, err, "rigs")
	require.ErrorContains(t, err, "security")
	// cheapest is fine with include_cost plus either index source.
	for _, extra := range []map[string]any{{"system": "Jita"}, {"system_cost_index": 0.03}} {
		in := map[string]any{"item_name": "R", "policy": "cheapest", "include_cost": true}
		for k, v := range extra {
			in[k] = v
		}
		_, _, err := parseProductionRequest(in)
		require.NoError(t, err)
	}
	// me_level 10 and te_level 20 are the edges.
	_, _, err = parseProductionRequest(map[string]any{"item_name": "R", "me_level": float64(10), "te_level": float64(20)})
	require.NoError(t, err)
}

func TestProductionRequestRemovedParams(t *testing.T) {
	r, removed, err := parseProductionRequest(map[string]any{
		"item_name": "Rifter", "station_rig_level": float64(4),
		"industry_skills": map[string]any{"production_efficiency": float64(5)},
	})
	require.NoError(t, err)
	require.Equal(t, "Rifter", r.Item)
	require.Len(t, removed, 2)
	names := []string{removed[0].Name, removed[1].Name}
	require.ElementsMatch(t, []string{"station_rig_level", "industry_skills"}, names)
	for _, rp := range removed {
		require.Contains(t, rp.Message, rp.Name)
		require.Contains(t, rp.Message, "describe the facility instead")
	}
	// null, "" and false count as absent, like every other parameter.
	_, removed, err = parseProductionRequest(map[string]any{"item_name": "R", "station_rig_level": nil, "industry_skills": map[string]any{}})
	require.NoError(t, err)
	require.Empty(t, removed)
	for _, v := range []any{"", "  ", false} {
		_, removed, err = parseProductionRequest(map[string]any{"item_name": "R", "station_rig_level": v, "industry_skills": v})
		require.NoError(t, err)
		require.Empty(t, removed, "%#v", v)
	}
	// A removed parameter with an invalid value is still just ignored.
	_, removed, err = parseProductionRequest(map[string]any{"item_name": "R", "station_rig_level": "lots"})
	require.NoError(t, err)
	require.Len(t, removed, 1)
}

func TestProductionRequestSecurityBand(t *testing.T) {
	for _, c := range []struct {
		raw  float64
		id   int
		want string
	}{
		{0.9, 30000142, "high"},
		{0.5, 30000001, "high"},
		{0.45, 30000001, "high"}, // displays as 0.5
		{0.44, 30000001, "low"},
		{0.04, 30000001, "low"}, // displays as 0.1, never 0.0
		{0.0, 30000001, "null"},
		{-0.3, 30000001, "null"},
		{0.9, 31000005, "null"}, // J-space is null whatever the table says
		{-1.0, 31999999, "null"},
		{0.9, 32000000, "high"},
	} {
		require.Equal(t, c.want, securityBand(c.id, c.raw), "id %d raw %v", c.id, c.raw)
	}
}

func TestProductionRequestResolve(t *testing.T) {
	s := testSDE(t)
	d := packForRequestTest(t)
	ctx := context.Background()
	rigs := d.RigAttrs()
	require.GreaterOrEqual(t, len(rigs), 3)
	sdeName := func(id int32) string { return s.GetTypeNames([]int{int(id)})[int(id)] }
	rig := func(i int) string { return sdeName(rigs[i].Type) }
	implant := sdeName(d.Implants()[0].Type)
	decryptor := sdeName(d.Decryptors()[0].Type)
	require.NotEmpty(t, implant)
	require.NotEmpty(t, decryptor)

	resolve := func(in map[string]any) (resolved, error) {
		r, _, err := parseProductionRequest(in)
		require.NoError(t, err)
		return resolveProductionRequest(ctx, s, d, r)
	}

	t.Run("baseline NPC station", func(t *testing.T) {
		res, err := resolve(map[string]any{"item_name": "Rifter"})
		require.NoError(t, err)
		require.EqualValues(t, 0, res.Manufacturing.StructureTypeID)
		require.Empty(t, res.Manufacturing.RigTypeIDs)
		require.Equal(t, "", res.Manufacturing.Security)
		require.EqualValues(t, 0, res.Manufacturing.SystemID)
		require.EqualValues(t, 0, res.Manufacturing.TaxE4)
		require.Nil(t, res.Manufacturing.Services)
		require.Equal(t, industry.Facility{}, res.Reactions)
		require.Equal(t, industry.Skills{}, res.Skills)
		require.False(t, res.Invention.Enabled)
	})

	t.Run("structure, rigs and tax", func(t *testing.T) {
		res, err := resolve(map[string]any{"item_name": "R", "system": "Jita", "facility_tax_pct": 0.285,
			"facility": map[string]any{"structure": "raitaru", "rigs": []any{rig(0), rig(1)}}})
		require.NoError(t, err)
		require.Equal(t, d.Name(res.Manufacturing.StructureTypeID), "Raitaru")
		require.Len(t, res.Manufacturing.RigTypeIDs, 2)
		require.Equal(t, "high", res.Manufacturing.Security)
		require.EqualValues(t, 30000142, res.Manufacturing.SystemID)
		require.EqualValues(t, 29, res.Manufacturing.TaxE4) // 0.285 % = 28.5 E4, half up
		require.Nil(t, res.Manufacturing.Services)
	})

	t.Run("tax at NPC station is ignored with a note", func(t *testing.T) {
		res, err := resolve(map[string]any{"item_name": "R", "facility_tax_pct": 3.0})
		require.NoError(t, err)
		require.EqualValues(t, 0, res.Manufacturing.TaxE4)
		require.Len(t, res.Notes, 1)
		require.Contains(t, res.Notes[0], "NPC")
	})

	t.Run("system bands", func(t *testing.T) {
		res, err := resolve(map[string]any{"item_name": "R", "system": "1DQ1-A"})
		require.NoError(t, err)
		require.Equal(t, "null", res.Manufacturing.Security)
		require.EqualValues(t, 30004759, res.Manufacturing.SystemID)
	})

	t.Run("explicit index without system uses the placeholder", func(t *testing.T) {
		res, err := resolve(map[string]any{"item_name": "R", "system_cost_index": 0.03})
		require.NoError(t, err)
		require.EqualValues(t, explicitIndexSystemID, res.Manufacturing.SystemID)
		// system plus index: the real system id, and the index flag stays on the request.
		res, err = resolve(map[string]any{"item_name": "R", "system": "Jita", "system_cost_index": 0.03})
		require.NoError(t, err)
		require.EqualValues(t, 30000142, res.Manufacturing.SystemID)
	})

	t.Run("security without system", func(t *testing.T) {
		res, err := resolve(map[string]any{"item_name": "R", "facility": map[string]any{"security": "low"}})
		require.NoError(t, err)
		require.Equal(t, "low", res.Manufacturing.Security)
	})

	t.Run("reactions build", func(t *testing.T) {
		res, err := resolve(map[string]any{"item_name": "R", "reactions": "build", "system": "1DQ1-A",
			"reaction_facility": map[string]any{"structure": "Athanor"}})
		require.NoError(t, err)
		require.Equal(t, "Athanor", d.Name(res.Reactions.StructureTypeID))
		require.Equal(t, "null", res.Reactions.Security)
		require.EqualValues(t, 30004759, res.Reactions.SystemID)
		// reaction_facility is unused while reactions are bought.
		res, err = resolve(map[string]any{"item_name": "R", "reaction_facility": map[string]any{"structure": "Athanor"}})
		require.NoError(t, err)
		require.Equal(t, industry.Facility{}, res.Reactions)
	})

	t.Run("skills, implants, invention", func(t *testing.T) {
		res, err := resolve(map[string]any{"item_name": "R", "invention": true, "decryptor": decryptor,
			"skills": map[string]any{"industry": float64(5), "advanced_industry": float64(4), "reactions": float64(3),
				"science": float64(2), "research": float64(1), "metallurgy": float64(5),
				"implants": []any{implant}, "levels": map[string]any{"Industry": float64(4)}}})
		require.NoError(t, err)
		require.EqualValues(t, 5, res.Skills.Industry)
		require.EqualValues(t, 4, res.Skills.AdvancedIndustry)
		require.EqualValues(t, 3, res.Skills.Reactions)
		require.EqualValues(t, 2, res.Skills.Science)
		require.EqualValues(t, 1, res.Skills.Research)
		require.EqualValues(t, 5, res.Skills.Metallurgy)
		require.Len(t, res.Skills.Implants, 1)
		require.Len(t, res.Skills.Levels, 1)
		require.True(t, res.Invention.Enabled)
		require.Equal(t, decryptor, sdeName(res.Invention.DecryptorTypeID))
	})

	errCases := []struct {
		name string
		in   map[string]any
		want []string
	}{
		{"unknown structure", map[string]any{"facility": map[string]any{"structure": "Deathstar"}}, []string{"structure", "Raitaru", "NPC station"}},
		{"unknown rig", map[string]any{"facility": map[string]any{"structure": "Raitaru", "rigs": []any{"Nonsense Rig"}}}, []string{"rig"}},
		{"not a rig", map[string]any{"facility": map[string]any{"structure": "Raitaru", "rigs": []any{"Tritanium"}}}, []string{"rig"}},
		{"rigs without structure", map[string]any{"facility": map[string]any{"rigs": []any{rig(0)}}}, []string{"rigs", "structure"}},
		{"unknown system", map[string]any{"system": "Nowhereville"}, []string{"system"}},
		{"security contradicts system", map[string]any{"system": "Jita", "facility": map[string]any{"security": "null"}}, []string{"security", "Jita"}},
		{"reaction facility security contradicts system", map[string]any{"reactions": "build", "system": "Jita", "reaction_facility": map[string]any{"structure": "Athanor", "security": "null"}}, []string{"reaction_facility.security", "Jita"}},
		{"unknown skill id in levels", map[string]any{"skills": map[string]any{"levels": map[string]any{"Tritanium": float64(3)}}}, []string{"skill"}},
		{"reaction facility not a refinery", map[string]any{"reactions": "build", "reaction_facility": map[string]any{"structure": "Raitaru"}}, []string{"reaction_facility", "Athanor", "Tatara"}},
		{"reaction facility NPC station", map[string]any{"reactions": "build", "reaction_facility": map[string]any{"structure": "NPC station"}}, []string{"reaction_facility", "Athanor"}},
		{"unknown implant", map[string]any{"skills": map[string]any{"implants": []any{"Nonsense"}}}, []string{"implant"}},
		{"unknown decryptor", map[string]any{"invention": true, "decryptor": "Nonsense"}, []string{"decryptor"}},
		{"unknown skill", map[string]any{"skills": map[string]any{"levels": map[string]any{"Nonsense Skill": float64(3)}}}, []string{"skill"}},
	}
	for _, c := range errCases {
		t.Run(c.name, func(t *testing.T) {
			c.in["item_name"] = "R"
			_, err := resolve(c.in)
			require.Error(t, err)
			var be *badRequestError
			require.True(t, errors.As(err, &be), "got %v", err)
			for _, w := range c.want {
				require.Contains(t, strings.ToLower(err.Error()), strings.ToLower(w))
			}
		})
	}

	t.Run("services never set for any structure", func(t *testing.T) {
		names := []string{"NPC station"}
		for _, st := range d.Structures() {
			names = append(names, d.Name(st.Type))
		}
		for _, n := range names {
			res, err := resolve(map[string]any{"item_name": "R", "facility": map[string]any{"structure": n}})
			require.NoError(t, err, n)
			require.Nil(t, res.Manufacturing.Services, n)
		}
	})
}

func TestIsRefineryByGroup(t *testing.T) {
	d := packForRequestTest(t)
	refineries := 0
	for _, st := range d.Structures() {
		require.Equal(t, st.Group == 1406, isRefinery(d, st.Type), "structure %d", st.Type)
		if isRefinery(d, st.Type) {
			refineries++
		}
	}
	require.GreaterOrEqual(t, refineries, 2, "Athanor and Tatara")
	require.False(t, isRefinery(d, 0))
}

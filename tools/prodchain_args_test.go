package tools

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A 1 MiB string in any text argument is refused, and the refusal does not repeat it.
func TestProductionChainStringArgsAreCapped(t *testing.T) {
	useIndustryPack(t)
	deps := &Deps{SDE: testSDE(t)}
	big := strings.Repeat("x", 1<<20)
	for name, args := range map[string]map[string]any{
		"item_name":    {"item_name": big},
		"system":       {"item_name": "Rifter", "system": big},
		"structure":    {"item_name": "Rifter", "facility": map[string]any{"structure": big}},
		"rig":          {"item_name": "Rifter", "facility": map[string]any{"structure": "Raitaru", "rigs": []any{big}}},
		"implant":      {"item_name": "Rifter", "skills": map[string]any{"implants": []any{big}}},
		"skill":        {"item_name": "Rifter", "skills": map[string]any{"levels": map[string]any{big: 3}}},
		"skill_value":  {"item_name": "Rifter", "skills": map[string]any{"levels": map[string]any{big: 99}}},
		"decryptor":    {"item_name": "Rifter", "invention": true, "decryptor": big},
		"just_over":    {"item_name": strings.Repeat("y", maxArgStringLen+1)},
		"unknown_item": {"item_name": strings.Repeat("z", maxArgStringLen)},
		"unknown_sys":  {"item_name": "Rifter", "system": strings.Repeat("s", maxArgStringLen)},
	} {
		res, err := chainCall(t, deps, args)
		require.NoError(t, err, name)
		assert.Nil(t, res.Data, name)
		assert.Less(t, len(res.Text), 2000, "%s: the answer must not echo the input", name)
		assert.NotContains(t, res.Text, strings.Repeat("x", maxEchoLen+1), name)
		assert.NotContains(t, res.Text, strings.Repeat("y", maxEchoLen+1), name)
		assert.NotContains(t, res.Text, strings.Repeat("z", maxEchoLen+1), name)
		assert.NotContains(t, res.Text, strings.Repeat("s", maxEchoLen+1), name)
	}
	res, err := chainCall(t, deps, map[string]any{"item_name": big})
	require.NoError(t, err)
	assert.Contains(t, res.Text, "at most 200 characters")
}

// A structure that is not text is a bad_request, not an NPC station.
func TestProductionChainNonStringStructureIsRefused(t *testing.T) {
	useIndustryPack(t)
	deps := &Deps{SDE: testSDE(t)}
	for _, v := range []any{12, 1.5, true, []any{"Sotiyo"}, map[string]any{"a": 1}} {
		res, err := chainCall(t, deps, map[string]any{"item_name": "Rifter", "facility": map[string]any{"structure": v}})
		require.NoError(t, err)
		assert.Nil(t, res.Data, "%v", v)
		assert.Contains(t, res.Text, "facility.structure", "%v", v)
	}
}

// A skill level out of range names the skill.
func TestProductionChainLevelRangeErrorNamesTheSkill(t *testing.T) {
	useIndustryPack(t)
	deps := &Deps{SDE: testSDE(t)}
	for _, lvl := range []any{9, "x"} {
		res, err := chainCall(t, deps, map[string]any{"item_name": "Rifter", "skills": map[string]any{"levels": map[string]any{"Mechanical Engineering": lvl}}})
		require.NoError(t, err)
		assert.Nil(t, res.Data)
		assert.Contains(t, res.Text, "skills.levels[Mechanical Engineering]", "%v", lvl)
	}
}

// The same rig named three times counts once: the engine installs a set of rig types, so the plan
// equals the one with the rig named once (not three stacked bonuses). The tool accepts the list.
func TestProductionChainDuplicateRigsCountOnce(t *testing.T) {
	useIndustryPack(t)
	deps := &Deps{SDE: testSDE(t)}
	rig := "Standup M-Set Basic Small Ship Manufacturing Material Efficiency I"
	call := func(rigs ...any) *ProductionChain {
		res, err := chainCall(t, deps, map[string]any{"item_name": "Rifter", "system": "1DQ1-A", "system_cost_index": 0.05,
			"facility": map[string]any{"structure": "Raitaru", "rigs": rigs}})
		require.NoError(t, err)
		chain, ok := res.Data.(*ProductionChain)
		require.True(t, ok, "%s", res.Text)
		return chain
	}
	none, one, three := call(), call(rig), call(rig, rig, rig)
	assert.NotEqual(t, none.Materials, one.Materials, "the rig must matter, or this test proves nothing")
	assert.Equal(t, one.Materials, three.Materials)
}

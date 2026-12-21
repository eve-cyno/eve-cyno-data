package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// revelationPricesBody is the ESI /markets/prices body of the Revelation fixture (hundredths in the
// fixture, ISK on the wire); inputs the fixture lacks get a flat 100 ISK.
func revelationPricesBody(t *testing.T) string {
	t.Helper()
	type row struct {
		TypeID   int32   `json:"type_id"`
		Adjusted float64 `json:"adjusted_price"`
		Average  float64 `json:"average_price"`
	}
	var rows []row
	for id, h := range researchFixturePrices(t) {
		rows = append(rows, row{id, float64(h) / 100, float64(h) / 100})
	}
	b, err := json.Marshal(rows)
	require.NoError(t, err)
	return string(b)
}

const researchSystemsBody = `[{"solar_system_id":30004751,"cost_indices":[{"activity":"researching_time_efficiency","cost_index":0.0100},` +
	`{"activity":"researching_material_efficiency","cost_index":0.0014}]}]`

func researchCall(t *testing.T, deps *Deps, args map[string]any) (Result, error) {
	t.Helper()
	return ExecuteToolResult(context.Background(), deps, "get_blueprint_research", args)
}

func researchArgs(t *testing.T, extra map[string]any) map[string]any {
	t.Helper()
	d, s := packForRequestTest(t), testSDE(t)
	name := func(id int32) string { return s.GetTypeNames([]int{int(id)})[int(id)] }
	a := map[string]any{
		"blueprints":        []any{"Revelation"},
		"te_to":             0,
		"system_cost_index": 0.0014,
		"facility": map[string]any{"structure": "Raitaru", "security": "null",
			"rigs": []any{name(43883), name(43889)}},
		"skills": map[string]any{"metallurgy": 5, "research": 5, "advanced_industry": 5,
			"implants": []any{name(researchImplant(t, d, 4)), name(researchImplant(t, d, 3))}},
	}
	for k, v := range extra {
		a[k] = v
	}
	return a
}

func researchDeps(t *testing.T) *Deps {
	t.Helper()
	useIndustryPack(t)
	c, _ := newFakeESIClient(t, industryHandler(revelationPricesBody(t), researchSystemsBody, http.StatusOK))
	return &Deps{SDE: testSDE(t), Client: c}
}

func TestBlueprintResearchDispatchRevelation(t *testing.T) {
	deps := researchDeps(t)
	res, err := researchCall(t, deps, researchArgs(t, nil))
	require.NoError(t, err)
	out, ok := res.Data.(*BlueprintResearch)
	require.True(t, ok, "typed data: %T, text: %s", res.Data, res.Text)
	require.Len(t, out.Blueprints, 1)
	e := out.Blueprints[0]
	require.Empty(t, e.Error)
	require.NotNil(t, e.ME)
	assert.Nil(t, e.TE, "te_from equals te_to: no TE block")
	assert.Equal(t, 10, len(e.ME.Levels))
	assert.NotEmpty(t, out.EngineVersion)
	assert.NotEmpty(t, out.Rules)
	assert.NotEmpty(t, out.Unverified)
	assert.Contains(t, res.Text, "Revelation")
	assert.NotContains(t, res.Text, "index not given")
}

func TestBlueprintResearchDispatchBadRequests(t *testing.T) {
	deps := researchDeps(t)
	many := make([]any, 21)
	for i := range many {
		many[i] = fmt.Sprintf("Rifter %d", i)
	}
	for name, extra := range map[string]map[string]any{
		"21 blueprints":   {"blueprints": many},
		"empty list":      {"blueprints": []any{}},
		"odd te_to":       {"te_to": 19},
		"me_from > me_to": {"me_from": 8, "me_to": 3},
		"batch_runs 0":    {"batch_runs": 0},
		"index above 1":   {"system_cost_index": 2},
		"nothing to do":   {"me_from": 4, "me_to": 4, "te_from": 6, "te_to": 6},
	} {
		res, err := researchCall(t, deps, researchArgs(t, extra))
		require.NoError(t, err, name)
		assert.Nil(t, res.Data, name)
		assert.NotEmpty(t, res.Text, name)
	}
}

// Without a system or an index the ISK has no index part, and the answer says what one percent adds.
func TestBlueprintResearchDispatchNoIndex(t *testing.T) {
	deps := researchDeps(t)
	args := researchArgs(t, nil)
	delete(args, "system_cost_index")
	res, err := researchCall(t, deps, args)
	require.NoError(t, err)
	out := res.Data.(*BlueprintResearch)
	require.NotNil(t, out.Totals.IskPerIndexPct)
	assert.Greater(t, *out.Totals.IskPerIndexPct, 0.0)
	require.NotNil(t, out.Blueprints[0].IskPerIndexPct)
	assert.Contains(t, strings.Join(out.Notes, "\n"), "index not given: ISK without the system index part; add ")
	assert.Contains(t, res.Text, "index not given")
}

// A name with no research recipe is an entry error next to valid entries; request order is kept.
func TestBlueprintResearchDispatchEntryError(t *testing.T) {
	deps := researchDeps(t)
	res, err := researchCall(t, deps, researchArgs(t, map[string]any{"blueprints": []any{"Tritanium", "Revelation"}}))
	require.NoError(t, err)
	out := res.Data.(*BlueprintResearch)
	require.Len(t, out.Blueprints, 2)
	assert.Equal(t, "Tritanium", out.Blueprints[0].Query)
	assert.NotEmpty(t, out.Blueprints[0].Error)
	assert.Empty(t, out.Blueprints[1].Error)
	assert.NotNil(t, out.Blueprints[1].ME)
}

// With a system and no index the live indices are read: the ME index prices ME, the TE index TE.
func TestBlueprintResearchDispatchLiveIndex(t *testing.T) {
	deps := researchDeps(t)
	args := researchArgs(t, map[string]any{"system": "K-6K16", "te_to": 20})
	delete(args, "system_cost_index")
	res, err := researchCall(t, deps, args)
	require.NoError(t, err)
	out, ok := res.Data.(*BlueprintResearch)
	require.True(t, ok, "text: %s", res.Text)
	require.NotNil(t, out.System)
	assert.Equal(t, "K-6K16", *out.System)
	assert.NotEmpty(t, out.IndexAsOf)
	e := out.Blueprints[0]
	require.NotNil(t, e.ME)
	require.NotNil(t, e.TE)
	assert.Nil(t, e.IskPerIndexPct)
	// The same ME range at a given 0.0014 index equals the live ME index.
	given, err := researchCall(t, deps, researchArgs(t, map[string]any{"system": "K-6K16"}))
	require.NoError(t, err)
	gd, ok := given.Data.(*BlueprintResearch)
	require.True(t, ok, "text: %s", given.Text)
	ge := gd.Blueprints[0]
	assert.Equal(t, iskV(t, ge.ME.ISK), iskV(t, e.ME.ISK), "ME priced at the ME index, not the TE index")
	assert.Equal(t, 1681979976.33, iskV(t, e.ME.ISK))
	assert.Equal(t, int64(20382592), e.ME.TimeS)
}

// The planner is full: the answer is the busy text, not an error, and the slot count stays right.
func TestBlueprintResearchDispatchBusy(t *testing.T) {
	deps := researchDeps(t)
	l := useChainLimiter(t, 1, 20*time.Millisecond)
	l.slots <- struct{}{}
	res, err := researchCall(t, deps, researchArgs(t, nil))
	require.NoError(t, err)
	assert.Equal(t, prodChainBusyText, res.Text)
	assert.Nil(t, res.Data)
	<-l.slots
	requireIdle(t, l)
}

// Twelve blueprints in one call: one planner slot, held and given back; the bound is a loose
// backstop against a hang, not a performance claim.
func TestBlueprintResearchDispatchTwelve(t *testing.T) {
	deps := researchDeps(t)
	l := useChainLimiter(t, 1, 5*time.Second)
	names := []any{"Revelation", "Apostle", "Minokawa", "Archon", "Thanatos", "Raven", "Apocalypse", "Caracal", "Augoror", "Osprey", "Guardian", "Basilisk"}
	start := time.Now()
	res, err := researchCall(t, deps, researchArgs(t, map[string]any{"blueprints": names, "te_to": 20}))
	el := time.Since(start)
	require.NoError(t, err)
	out := res.Data.(*BlueprintResearch)
	require.Len(t, out.Blueprints, 12)
	t.Logf("12 blueprints: %v", el)
	requireIdle(t, l)
	assert.Less(t, el, 60*time.Second)
}

// A system given but no ESI client: the live index cannot come, and the output says so.
func TestBlueprintResearchSystemWithoutClientNotes(t *testing.T) {
	useIndustryPack(t)
	deps := &Deps{SDE: testSDE(t)}
	args := researchArgs(t, map[string]any{"system": "K-6K16"})
	delete(args, "system_cost_index")
	res, err := researchCall(t, deps, args)
	require.NoError(t, err)
	out, ok := res.Data.(*BlueprintResearch)
	require.True(t, ok, "text: %s", res.Text)
	assert.Contains(t, strings.Join(out.Notes, "\n"), "research cost index of the system is unavailable")
}

// ESI prices down: the levels and the time stay, the ISK is null, and the text does not say 0 ISK.
func TestBlueprintResearchDispatchPricesDown(t *testing.T) {
	useIndustryPack(t)
	c, _ := newFakeESIClient(t, func(w http.ResponseWriter, r *http.Request, rec esiRec) {
		writeJSON(w, http.StatusInternalServerError, `{"error":"down"}`, nil)
	})
	deps := &Deps{SDE: testSDE(t), Client: c}
	args := researchArgs(t, nil)
	delete(args, "system_cost_index")
	res, err := researchCall(t, deps, args)
	require.NoError(t, err)
	out, ok := res.Data.(*BlueprintResearch)
	require.True(t, ok, "text: %s", res.Text)
	e := out.Blueprints[0]
	require.NotNil(t, e.ME, "the ME block survives")
	assert.Equal(t, int64(20382592), e.ME.TimeS)
	assert.NotContains(t, res.Text, "Total: 0.00 d")
	assert.NotContains(t, res.Text, ", 0.00 ISK")
	assert.Contains(t, res.Text, "ISK unavailable")
	assert.Nil(t, e.IskPerIndexPct)
	assert.NotContains(t, strings.Join(out.Notes, "\n"), "add 0.00 ISK")
	assert.Equal(t, int64(20382592), out.Totals.TimeOneSlotS)
}

// A product name and its blueprint name are one blueprint: the second is an entry error and is not
// counted twice.
func TestBlueprintResearchDispatchDuplicate(t *testing.T) {
	deps := researchDeps(t)
	res, err := researchCall(t, deps, researchArgs(t, map[string]any{"blueprints": []any{"Revelation", "Revelation Blueprint"}}))
	require.NoError(t, err)
	out := res.Data.(*BlueprintResearch)
	require.Len(t, out.Blueprints, 2)
	assert.Empty(t, out.Blueprints[0].Error)
	assert.Equal(t, "duplicate of Revelation", out.Blueprints[1].Error)
	assert.Nil(t, out.Blueprints[1].ME)
	single, err := researchCall(t, deps, researchArgs(t, nil))
	require.NoError(t, err)
	assert.Equal(t, single.Data.(*BlueprintResearch).Totals, out.Totals)
}

// A structure with rigs and neither a system nor a security band is not rejected; the engine's
// security_unknown warning reaches the entry.
func TestBlueprintResearchDispatchRigsNoSecurity(t *testing.T) {
	deps := researchDeps(t)
	args := researchArgs(t, nil)
	fac := args["facility"].(map[string]any)
	delete(fac, "security")
	res, err := researchCall(t, deps, args)
	require.NoError(t, err)
	out, ok := res.Data.(*BlueprintResearch)
	require.True(t, ok, "text: %s", res.Text)
	var codes []string
	for _, w := range out.Blueprints[0].Warnings {
		codes = append(codes, w.Code)
	}
	assert.Contains(t, codes, "security_unknown")
	assert.Contains(t, res.Text, "security_unknown")
}

// Every rig name the schema quotes for get_blueprint_research must resolve to a real rig: a
// made-up example sends the model to a name the tool then refuses.
func TestBlueprintResearchSchemaRigNamesResolve(t *testing.T) {
	raw, err := os.ReadFile("tool_schemas.json")
	require.NoError(t, err)
	var defs []struct {
		Function struct {
			Name       string         `json:"name"`
			Parameters map[string]any `json:"parameters"`
		} `json:"function"`
	}
	require.NoError(t, json.Unmarshal(raw, &defs))
	var text string
	for _, d := range defs {
		if d.Function.Name == "get_blueprint_research" {
			b, _ := json.Marshal(d.Function.Parameters)
			text = string(b)
		}
	}
	require.NotEmpty(t, text)
	names := regexp.MustCompile(`'(Standup [^']+)'`).FindAllStringSubmatch(text, -1)
	require.GreaterOrEqual(t, len(names), 3)
	deps := researchDeps(t)
	for _, m := range names {
		args := researchArgs(t, nil)
		args["facility"].(map[string]any)["rigs"] = []any{m[1]}
		res, err := researchCall(t, deps, args)
		require.NoError(t, err, m[1])
		_, ok := res.Data.(*BlueprintResearch)
		assert.True(t, ok, "rig %q does not resolve: %s", m[1], res.Text)
	}
}

package tools

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"eve-cyno.dev/go/data/esi"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// useIndustryPack publishes the built pack as the startup-built industry data, so the dispatch
// tests run in the plain ./tools/ run; under the industrypack tag the embedded pack is used anyway.
func useIndustryPack(t *testing.T) {
	t.Helper()
	d := packForRequestTest(t)
	resetIndustryDataForTest(t)
	SetIndustryData(d)
}

func chainCall(t *testing.T, deps *Deps, args map[string]any) (Result, error) {
	t.Helper()
	return ExecuteToolResult(context.Background(), deps, "get_production_chain", args)
}

// The Rifter through the dispatch: the engine's buy list (invariant I1), typed data, no ESI read.
func TestProductionChainDispatchRifter(t *testing.T) {
	useIndustryPack(t)
	res, err := chainCall(t, &Deps{SDE: testSDE(t)}, map[string]any{"item_name": "Rifter"})
	require.NoError(t, err)
	chain, ok := res.Data.(*ProductionChain)
	require.True(t, ok, "typed data: %T", res.Data)
	got := map[int]int{}
	for _, m := range chain.Materials {
		got[m.TypeID] = m.Quantity
	}
	assert.Equal(t, map[int]int{34: 28800, 35: 5400, 36: 2250, 37: 450}, got)
	assert.Contains(t, res.Text, "Rifter")
	assert.Nil(t, chain.Cost, "no include_cost, no system: no cost block")
}

// The startup build is still running, failed, or never started: a text answer, not an error.
func TestProductionChainDispatchDataStates(t *testing.T) {
	if len(embeddedPackForTest()) > 0 {
		t.Skip("the embedded pack wins over the startup build")
	}
	deps := &Deps{SDE: testSDE(t)}
	args := map[string]any{"item_name": "Rifter"}

	resetIndustryDataForTest(t)
	BeginIndustryDataBuild()
	res, err := chainCall(t, deps, args)
	require.NoError(t, err)
	assert.Equal(t, "industry data is loading", strings.ToLower(strings.TrimSuffix(res.Text, ".")))
	assert.Nil(t, res.Data)

	FailIndustryData(errors.New("open /srv/secret/path: boom"))
	res, err = chainCall(t, deps, args)
	require.NoError(t, err)
	assert.Equal(t, "industry data failed to build", res.Text)
	assert.NotContains(t, res.Text, "/srv")

	resetIndustryDataForTest(t)
	res, err = chainCall(t, deps, args)
	require.NoError(t, err)
	assert.Equal(t, industryDataMessage(errIndustryDataMissing), res.Text)
}

// The removed parameters are ignored and answered with a param_removed warning (ruling Q1).
func TestProductionChainRemovedParamsWarn(t *testing.T) {
	useIndustryPack(t)
	res, err := chainCall(t, &Deps{SDE: testSDE(t)}, map[string]any{
		"item_name": "Rifter", "station_rig_level": 3,
		"industry_skills": map[string]any{"production_efficiency": 5},
	})
	require.NoError(t, err)
	chain := res.Data.(*ProductionChain)
	var removed int
	for _, w := range chain.Warnings {
		if w.Code == "param_removed" {
			removed++
		}
	}
	assert.Equal(t, 2, removed)
	assert.Equal(t, 28800, chain.Materials[0].Quantity, "the removed rig and skill change nothing")
}

// A rejected argument is a plain text answer with no typed data.
func TestProductionChainDispatchBadRequestIsText(t *testing.T) {
	useIndustryPack(t)
	deps := &Deps{SDE: testSDE(t)}
	for _, args := range []map[string]any{
		{"item_name": "Rifter", "runs": 0},
		{"item_name": "Rifter", "runs": 10001},
		{"item_name": "Rifter", "system": "Zzzzqq"},
		{"item_name": "Rifter", "system_cost_index": 1.5},
		{"item_name": "Rifter", "facility_tax_pct": 11.0},
		{"item_name": "Zzzzqq"},
	} {
		res, err := chainCall(t, deps, args)
		require.NoError(t, err, "%v", args)
		assert.NotEmpty(t, res.Text, "%v", args)
		assert.Nil(t, res.Data, "%v", args)
	}
}

// The engine's info warnings stay in the JSON; the text names only what the caller can act on.
func TestProductionChainDispatchInfoNoise(t *testing.T) {
	useIndustryPack(t)
	res, err := chainCall(t, &Deps{SDE: testSDE(t)}, map[string]any{"item_name": "Rifter"})
	require.NoError(t, err)
	chain := res.Data.(*ProductionChain)
	var tie bool
	for _, w := range chain.Warnings {
		if w.Code == "rule_unverified" && strings.HasPrefix(w.Detail, "material_tie:") {
			tie = true
		}
	}
	assert.True(t, tie, "the warning stays in the JSON: %+v", chain.Warnings)
	assert.NotContains(t, res.Text, "material_tie")
	assert.NotContains(t, res.Text, "rule_unverified")
}

// include_cost and system read ESI prices and the live cost index once each.
func TestProductionChainDispatchCostInJita(t *testing.T) {
	useIndustryPack(t)
	c, fake := newFakeESIClient(t, industryHandler(industryPricesBody, industrySystemsBody, http.StatusOK))
	deps := &Deps{SDE: testSDE(t), Client: c}
	res, err := chainCall(t, deps, map[string]any{"item_name": "Rifter", "system": "Jita", "include_cost": true})
	require.NoError(t, err)
	chain := res.Data.(*ProductionChain)
	require.NotNil(t, chain.Cost)
	require.NotNil(t, chain.Cost.MaterialsValue)
	assert.InDelta(t, 358200.0, *chain.Cost.MaterialsValue, 0.005)
	require.NotNil(t, chain.Cost.ProductAveragePrice)
	assert.InDelta(t, 900000.0, *chain.Cost.ProductAveragePrice, 0.005)
	require.NotNil(t, chain.Cost.JobFee)
	assert.Greater(t, *chain.Cost.JobFee, 0.0)
	require.NotNil(t, chain.Cost.CostIndex)
	assert.InDelta(t, 0.0512, *chain.Cost.CostIndex, 1e-9)
	assert.Equal(t, []string{"/industry/systems", "/markets/prices"}, sortedPaths(fake.requests()))
}

// A system alone, without include_cost: the fee line is in the text, there is no cost block and
// no value column.
func TestProductionChainDispatchSystemAloneShowsFeeLine(t *testing.T) {
	useIndustryPack(t)
	c, _ := newFakeESIClient(t, industryHandler(industryPricesBody, industrySystemsBody, http.StatusOK))
	res, err := chainCall(t, &Deps{SDE: testSDE(t), Client: c}, map[string]any{"item_name": "Rifter", "system": "Jita"})
	require.NoError(t, err)
	chain := res.Data.(*ProductionChain)
	assert.Nil(t, chain.Cost)
	assert.Contains(t, res.Text, "Job fees in Jita")
	assert.NotContains(t, res.Text, "Value (ISK)")
	assert.NotContains(t, res.Text, "Total:")
}

// An explicit system_cost_index reads no /industry/systems.
func TestProductionChainDispatchExplicitIndexReadsNoSystems(t *testing.T) {
	useIndustryPack(t)
	c, fake := newFakeESIClient(t, industryHandler(industryPricesBody, industrySystemsBody, http.StatusOK))
	res, err := chainCall(t, &Deps{SDE: testSDE(t), Client: c}, map[string]any{
		"item_name": "Rifter", "include_cost": true, "system_cost_index": 0.05,
	})
	require.NoError(t, err)
	chain := res.Data.(*ProductionChain)
	require.NotNil(t, chain.Cost)
	require.NotNil(t, chain.Cost.CostIndex)
	assert.InDelta(t, 0.05, *chain.Cost.CostIndex, 1e-9)
	assert.Equal(t, []string{"/markets/prices"}, sortedPaths(fake.requests()))
}

// A back-off of ESI is an error (upstream_busy); the first 429 itself arms it.
func TestProductionChainDispatchBackoffIsAnError(t *testing.T) {
	useIndustryPack(t)
	c, f := newFakeESIClient(t, func(w http.ResponseWriter, r *http.Request, rec esiRec) {
		writeJSON(w, 429, `{}`, map[string]string{"Retry-After": "600", "X-Ratelimit-Group": "g", "X-Ratelimit-Limit": "600/15m"})
	})
	e, err := esi.New(esi.Config{BaseURL: f.srv.URL, HTTPClient: f.srv.Client(), MaxWait: -1})
	require.NoError(t, err)
	c.ESI = e
	deps := &Deps{SDE: testSDE(t), Client: c}
	args := map[string]any{"item_name": "Rifter", "system": "Jita", "include_cost": true}
	_, _ = chainCall(t, deps, args)
	_, err = chainCall(t, deps, args)
	require.ErrorIs(t, err, esi.ErrBackedOff)
	_, busy := UpstreamBusy(err)
	assert.True(t, busy)
}

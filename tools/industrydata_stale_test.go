package tools

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// While the SDE build is past the pack's, every answer warns and names both builds; the swap clears it.
func TestProductionChainStalePackWarns(t *testing.T) {
	d := packForRequestTest(t)
	resetIndustryDataForTest(t)
	SetIndustryData(d)
	deps := &Deps{SDE: testSDE(t)}
	args := map[string]any{"item_name": "Rifter"}

	res, err := chainCall(t, deps, args)
	require.NoError(t, err)
	assert.NotContains(t, res.Text, "industry_data_stale")

	MarkIndustryDataStale(d.SDEBuild()) // the same build is not stale
	res, err = chainCall(t, deps, args)
	require.NoError(t, err)
	assert.NotContains(t, res.Text, "industry_data_stale")

	MarkIndustryDataStale("9999999_20300101")
	res, err = chainCall(t, deps, args)
	require.NoError(t, err)
	chain := res.Data.(*ProductionChain)
	var detail string
	for _, w := range chain.Warnings {
		if w.Code == "industry_data_stale" {
			detail = w.Detail
		}
	}
	require.NotEmpty(t, detail, "a stale warning in the JSON")
	assert.Contains(t, detail, d.SDEBuild())
	assert.Contains(t, detail, "9999999_20300101")
	assert.Contains(t, res.Text, "industry_data_stale")
	assert.Contains(t, res.Text, "9999999_20300101")
	assert.NotContains(t, res.Text, "/")

	SetIndustryData(d) // the rebuilt pack replaces the old one and clears the mark
	res, err = chainCall(t, deps, args)
	require.NoError(t, err)
	assert.NotContains(t, res.Text, "industry_data_stale")
}

// A pack published with SetIndustryData wins over the embedded one (an embedded pack cannot follow
// a new SDE); IndustryDataBuild names the pack in use.
func TestPublishedPackReplacesTheEmbeddedPack(t *testing.T) {
	resetIndustryDataForTest(t)
	d := packForRequestTest(t)
	SetIndustryData(d)
	got, err := industryData()
	require.NoError(t, err)
	assert.Same(t, d, got)
	assert.Equal(t, d.SDEBuild(), IndustryDataBuild())
}

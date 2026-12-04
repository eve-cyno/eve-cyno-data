package tools

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIndustryCostIndex(t *testing.T) {
	body := `[{"solar_system_id":30000142,"cost_indices":[{"activity":"invention","cost_index":0.03},{"activity":"manufacturing","cost_index":0.0512}]},` +
		`{"solar_system_id":30002187,"cost_indices":[{"activity":"invention","cost_index":0.01}]}]`
	c, fake := newFakeESIClient(t, industryHandler(industryPricesBody, body, http.StatusOK))
	ctx := context.Background()

	idx, asOf, ok, err := industryCostIndex(ctx, c, 30000142)
	require.NoError(t, err)
	require.True(t, ok)
	require.InDelta(t, 0.0512, idx, 1e-9)
	require.False(t, asOf.IsZero())

	_, _, ok, err = industryCostIndex(ctx, c, 30002187) // listed, but no manufacturing entry
	require.NoError(t, err)
	require.False(t, ok)
	_, _, ok, err = industryCostIndex(ctx, c, 1) // not listed
	require.NoError(t, err)
	require.False(t, ok)

	for _, r := range fake.requests() {
		require.Equal(t, "/industry/systems", r.Path)
	}
}

func TestIndustryCostIndex_Errors(t *testing.T) {
	c, _ := newFakeESIClient(t, industryHandler(industryPricesBody, "", http.StatusServiceUnavailable))
	_, _, ok, err := industryCostIndex(context.Background(), c, 30000142)
	require.Error(t, err)
	require.False(t, ok)

	c, _ = newFakeESIClient(t, industryHandler(industryPricesBody, `{"not":"a list"}`, http.StatusOK))
	_, _, _, err = industryCostIndex(context.Background(), c, 30000142)
	require.ErrorContains(t, err, "decode")
}

// The routes the build cost and the loyalty store tools read are in the ESI spec the client is
// pinned to (esi/testdata/openapi.yaml): a spec refresh that drops one fails here.
func TestESIRoutesExistInTheContract(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "esi", "testdata", "openapi.yaml"))
	require.NoError(t, err)
	spec := string(b)
	for _, route := range []string{"\n  /industry/systems:\n", "\n  /loyalty/stores/{corporation_id}/offers:\n"} {
		require.True(t, strings.Contains(spec, route), "route missing from the pinned spec: %q", route)
	}
}

// The E4 map of a system: manufacturing 1, copying 5, invention 8, reaction 11; an activity the
// engine does not know (duplicating) is ignored; values round half up (0.00005 is 1 in E4).
func TestIndustryCostIndices(t *testing.T) {
	c, fake := newFakeESIClient(t, industryHandler(industryPricesBody, industrySystemsBody, http.StatusOK))
	ctx := context.Background()

	got, asOf, ok, err := industryCostIndices(ctx, c, 30000142)
	require.NoError(t, err)
	require.True(t, ok)
	require.False(t, asOf.IsZero())
	require.Equal(t, map[int8]int64{1: 512, 5: 200, 8: 300, 11: 1}, got)

	_, _, ok, err = industryCostIndices(ctx, c, 1) // not listed
	require.NoError(t, err)
	require.False(t, ok)
	for _, r := range fake.requests() {
		require.Equal(t, "/industry/systems", r.Path)
	}
}

func TestIndustryCostIndices_RoundsHalfUp(t *testing.T) {
	body := `[{"solar_system_id":7,"cost_indices":[{"activity":"manufacturing","cost_index":0.00005},` +
		`{"activity":"invention","cost_index":0.00004},{"activity":"copying","cost_index":0.00015},{"activity":"reaction","cost_index":0}]}]`
	c, _ := newFakeESIClient(t, industryHandler(industryPricesBody, body, http.StatusOK))
	got, _, ok, err := industryCostIndices(context.Background(), c, 7)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, map[int8]int64{1: 1, 5: 2, 8: 0, 11: 0}, got)
}

// A listed system without any known activity is listed (ok) with an empty map; a null cost_index is skipped.
func TestIndustryCostIndices_NoKnownActivity(t *testing.T) {
	body := `[{"solar_system_id":7,"cost_indices":[{"activity":"duplicating","cost_index":0.1},{"activity":"manufacturing","cost_index":null}]}]`
	c, _ := newFakeESIClient(t, industryHandler(industryPricesBody, body, http.StatusOK))
	got, _, ok, err := industryCostIndices(context.Background(), c, 7)
	require.NoError(t, err)
	require.True(t, ok)
	require.Empty(t, got)
}

func TestIndustryCostIndices_Errors(t *testing.T) {
	c, _ := newFakeESIClient(t, industryHandler(industryPricesBody, "", http.StatusServiceUnavailable))
	_, _, ok, err := industryCostIndices(context.Background(), c, 30000142)
	require.Error(t, err)
	require.False(t, ok)

	c, _ = newFakeESIClient(t, industryHandler(industryPricesBody, `{"not":"a list"}`, http.StatusOK))
	_, _, _, err = industryCostIndices(context.Background(), c, 30000142)
	require.ErrorContains(t, err, "decode")
}

func TestIndustryCostIndices_ResearchActivities(t *testing.T) {
	body := `[{"solar_system_id":30000142,"cost_indices":[{"activity":"researching_time_efficiency","cost_index":0.0123},` +
		`{"activity":"researching_material_efficiency","cost_index":0.0456}]}]`
	c, _ := newFakeESIClient(t, industryHandler(industryPricesBody, body, http.StatusOK))
	got, _, ok, err := industryCostIndices(context.Background(), c, 30000142)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, map[int8]int64{3: 123, 4: 456}, got)
}

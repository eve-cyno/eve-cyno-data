package tools

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

// The legacy recorder keeps what the pre-engine get_production_chain answered (code at 5a730ea) for
// the layer-6 differential test of M1b (docs/superpowers/plans/2026-12-04-ind-m1b-plan.md section 6).
// It is skipped unless RECORD_LEGACY=1 is set, and needs the real SDE. The old production code is
// deleted in P2-6, so these files are the only record of its answers.

const (
	legacySystemName = "1DQ1-A"
	legacySystemID   = 30004759
	// legacyLastModified is the fixed Last-Modified of the fixture ESI answers, so the "as of" dates
	// in the recorded text do not move.
	legacyLastModified = "Fri, 04 Dec 2026 10:00:00 GMT"
)

// legacyFixtureDir holds the synthetic ESI fixture both sides of the layer-6 test read.
var legacyFixtureDir = filepath.Join("testdata", "prodchain-fixture")

// legacyPriceRow is one /markets/prices row of the fixture.
type legacyPriceRow struct {
	TypeID        int     `json:"type_id"`
	AdjustedPrice float64 `json:"adjusted_price"`
	AveragePrice  float64 `json:"average_price"`
}

// legacyFixturePrices builds the deterministic price list over every published type of the SDE:
// average = 1 + id mod 97 ISK and adjusted = 1 + id mod 89 ISK.
func legacyFixturePrices(t *testing.T, sdePath string) []legacyPriceRow {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+sdePath+"?mode=ro")
	require.NoError(t, err)
	defer db.Close()
	rows, err := db.Query(`SELECT typeID FROM invTypes WHERE published = 1 ORDER BY typeID`)
	require.NoError(t, err)
	defer rows.Close()
	var out []legacyPriceRow
	for rows.Next() {
		var id int
		require.NoError(t, rows.Scan(&id))
		out = append(out, legacyPriceRow{TypeID: id, AdjustedPrice: float64(1 + id%89), AveragePrice: float64(1 + id%97)})
	}
	require.NoError(t, rows.Err())
	require.NotEmpty(t, out)
	return out
}

// legacyFixtureSystems is the /industry/systems fixture: the cost indices of 1DQ1-A.
func legacyFixtureSystems() []map[string]any {
	return []map[string]any{{
		"solar_system_id": legacySystemID,
		"cost_indices": []map[string]any{
			{"activity": "manufacturing", "cost_index": 0.05},
			{"activity": "reaction", "cost_index": 0.04},
			{"activity": "invention", "cost_index": 0.03},
			{"activity": "copying", "cost_index": 0.02},
		},
	}}
}

func writeLegacyJSON(t *testing.T, path string, v any) []byte {
	t.Helper()
	var b []byte
	var err error
	if _, big := v.([]legacyPriceRow); big {
		b, err = json.Marshal(v) // 27k rows: compact
	} else {
		b, err = json.MarshalIndent(v, "", " ")
	}
	require.NoError(t, err)
	b = append(b, '\n')
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, b, 0o644))
	return b
}

// legacyCase is one recorded call of the old tool.
type legacyCase struct {
	File string
	Req  productionRequest
	// Args is the call as the tool's arguments spell it, kept in the record for the reader.
	Args map[string]any
}

func legacyCases() []legacyCase {
	return []legacyCase{
		{"L1-avatar", productionRequest{Item: "Avatar", Runs: 1, ME: 10}, map[string]any{"item_name": "Avatar"}},
		{"L2-nyx", productionRequest{Item: "Nyx", Runs: 1, ME: 10}, map[string]any{"item_name": "Nyx"}},
		{"L3-revelation-1dq1a", productionRequest{Item: "Revelation", Runs: 10, ME: 10, System: legacySystemName, IncludeCost: true},
			map[string]any{"item_name": "Revelation", "runs": 10, "system": legacySystemName, "include_cost": true}},
		{"L3-revelation-1dq1a-rig4-pe5", productionRequest{Item: "Revelation", Runs: 10, ME: 10, System: legacySystemName, IncludeCost: true, StationRig: 4, PESkill: 5},
			map[string]any{"item_name": "Revelation", "runs": 10, "system": legacySystemName, "include_cost": true,
				"station_rig_level": 4, "industry_skills": map[string]any{"production_efficiency": 5}}},
		{"L4-ishtar", productionRequest{Item: "Ishtar", Runs: 10, ME: 10}, map[string]any{"item_name": "Ishtar", "runs": 10}},
		{"L5-fermionic-condensates", productionRequest{Item: "Fermionic Condensates", Runs: 1, ME: 10}, map[string]any{"item_name": "Fermionic Condensates"}},
		{"L6-damage-control-i", productionRequest{Item: "Damage Control I", Runs: 10, ME: 10, IncludeCost: true, CostIndex: 0.05},
			map[string]any{"item_name": "Damage Control I", "runs": 10, "include_cost": true, "system_cost_index": 0.05}},
		{"L7-robotics", productionRequest{Item: "Robotics", Runs: 1, ME: 10}, map[string]any{"item_name": "Robotics"}},
	}
}

func TestRecordLegacyProductionChain(t *testing.T) {
	if os.Getenv("RECORD_LEGACY") != "1" {
		t.Skip("set RECORD_LEGACY=1 to record the legacy get_production_chain answers")
	}
	sdePath := realSDEPathOrSkip(t)
	s := testSDE(t)
	id := s.ResolveSystemName(legacySystemName)
	require.NotNil(t, id, "the SDE must know %s", legacySystemName)
	require.Equal(t, legacySystemID, *id)

	prices := legacyFixturePrices(t, sdePath)
	systems := legacyFixtureSystems()
	writeLegacyJSON(t, filepath.Join(legacyFixtureDir, "prices.json"), prices)
	writeLegacyJSON(t, filepath.Join(legacyFixtureDir, "systems.json"), systems)
	pricesBody, err := json.Marshal(prices)
	require.NoError(t, err)
	systemsBody, err := json.Marshal(systems)
	require.NoError(t, err)

	handler := func(w http.ResponseWriter, r *http.Request, rec esiRec) {
		hdr := map[string]string{"Last-Modified": legacyLastModified}
		switch rec.Path {
		case "/markets/prices":
			writeJSON(w, http.StatusOK, string(pricesBody), hdr)
		case "/industry/systems":
			writeJSON(w, http.StatusOK, string(systemsBody), hdr)
		default:
			writeJSON(w, http.StatusNotFound, `{"error":"not found"}`, nil)
		}
	}

	for _, tc := range legacyCases() {
		t.Run(tc.File, func(t *testing.T) {
			c, _ := newFakeESIClient(t, handler)
			text, chain, err := getProductionChain(context.Background(), c, s, tc.Req)
			require.NoError(t, err)
			require.NotEmpty(t, text)
			// L5 is recorded as the old tool answered it: no manufacturing blueprint (plan R8).
			if tc.File != "L5-fermionic-condensates" {
				require.False(t, strings.HasPrefix(text, "Unknown") || strings.HasPrefix(text, "No blueprint"), "case %s: %s", tc.File, text)
			}
			rec := map[string]any{
				"case":   tc.File,
				"call":   tc.Args,
				"commit": "5a730ea",
				"text":   text,
				"result": chain,
			}
			path := filepath.Join("testdata", "prodchain-legacy", tc.File+".json")
			writeLegacyJSON(t, path, rec)
			fmt.Printf("recorded %s (%d chars)\n", path, len(text))
		})
	}
}

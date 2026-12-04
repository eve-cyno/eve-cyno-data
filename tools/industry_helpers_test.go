package tools

import (
	"net/http"
	"sort"
)

// A synthetic price list: Tritanium, Pyerite, Mexallon, Isogen and the Rifter hull. The Rifter at
// ME 10 needs 28,800 / 5,400 / 2,250 / 450 of them (ME 0: 32,000 / 6,000 / 2,500 / 500).
const industryPricesBody = `[{"type_id":34,"adjusted_price":3,"average_price":4},{"type_id":35,"adjusted_price":8,"average_price":10},` +
	`{"type_id":36,"adjusted_price":50,"average_price":60},{"type_id":37,"adjusted_price":100,"average_price":120},` +
	`{"type_id":587,"adjusted_price":450000,"average_price":900000}]`
const industrySystemsBody = `[{"solar_system_id":30000142,"cost_indices":[{"activity":"manufacturing","cost_index":0.0512},{"activity":"invention","cost_index":0.03},` +
	`{"activity":"reaction","cost_index":0.00005},{"activity":"copying","cost_index":0.02},{"activity":"duplicating","cost_index":0.5}]}]`

// industryHandler serves /markets/prices and /industry/systems; systemsStatus is the status of the
// second (its body is systemsBody when 200).
func industryHandler(pricesBody, systemsBody string, systemsStatus int) func(w http.ResponseWriter, r *http.Request, rec esiRec) {
	return func(w http.ResponseWriter, r *http.Request, rec esiRec) {
		switch rec.Path {
		case "/markets/prices":
			writeJSON(w, http.StatusOK, pricesBody, nil)
		case "/industry/systems":
			if systemsStatus != http.StatusOK {
				writeJSON(w, systemsStatus, `{"error":"down"}`, nil)
				return
			}
			writeJSON(w, http.StatusOK, systemsBody, nil)
		default:
			writeJSON(w, http.StatusNotFound, `{"error":"not found"}`, nil)
		}
	}
}

// sortedPaths is the distinct request paths, sorted.
func sortedPaths(recs []esiRec) []string {
	seen := map[string]bool{}
	var out []string
	for _, r := range recs {
		if !seen[r.Path] {
			seen[r.Path] = true
			out = append(out, r.Path)
		}
	}
	sort.Strings(out)
	return out
}

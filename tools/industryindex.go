package tools

import (
	"context"
	"fmt"
	"math"
	"time"

	"eve-cyno.dev/go/data/esi"
)

// esiIndustrySystemsPath is ESI's list of the cost indices of every solar system (OpenAPI
// "List solar system cost indices"; ESI caches it for an hour). Every call goes through the
// shared ESI client, which keeps one cached copy until its Expires and revalidates it with
// If-None-Match, so the list is read at most once an hour per process.
const esiIndustrySystemsPath = "/industry/systems"

// Activity IDs of the engine (industry.ActManufacturing and the others), keyed by ESI's activity name.
// ESI also lists "duplicating", which the engine has no use for: it is ignored.
var costIndexActivities = map[string]int8{
	"manufacturing":                   1,
	"researching_time_efficiency":     3,
	"researching_material_efficiency": 4,
	"copying":                         5,
	"invention":                       8,
	"reaction":                        11,
}

// industryCostIndices returns every cost index of a system the engine uses, in E4 (0.0512 is
// 512), keyed by activity ID (1 manufacturing, 3 and 4 research, 5 copying, 8 invention, 11 reaction), from the same
// shared ESI list. Values round half up; an index ESI sends as null is left out.
// asOf is the list's Last-Modified (the read time when ESI sends none). ok is false when the
// system is not in the list; a listed system with no known activity is ok with an empty map.
func industryCostIndices(ctx context.Context, c *Client, systemID int) (indices map[int8]int64, asOf time.Time, ok bool, err error) {
	resp, err := c.esiClient().Do(ctx, esi.Request{Path: esiIndustrySystemsPath})
	if err != nil {
		return nil, time.Time{}, false, fmt.Errorf("GET %s: %w", esiIndustrySystemsPath, err)
	}
	if err := resp.Err(); err != nil {
		return nil, time.Time{}, false, fmt.Errorf("GET %s: %w", esiIndustrySystemsPath, err)
	}
	var systems []struct {
		SolarSystemID int `json:"solar_system_id"`
		CostIndices   []struct {
			Activity  string   `json:"activity"`
			CostIndex *float64 `json:"cost_index"`
		} `json:"cost_indices"`
	}
	if err := resp.DecodeJSON(&systems); err != nil {
		return nil, time.Time{}, false, fmt.Errorf("GET %s: decode: %w", esiIndustrySystemsPath, err)
	}
	asOf = resp.LastModified
	if asOf.IsZero() {
		asOf = time.Now().UTC()
	}
	for _, sys := range systems {
		if sys.SolarSystemID != systemID {
			continue
		}
		indices = map[int8]int64{}
		for _, ci := range sys.CostIndices {
			act, known := costIndexActivities[ci.Activity]
			if !known || ci.CostIndex == nil {
				continue
			}
			indices[act] = indexToE4(*ci.CostIndex)
		}
		return indices, asOf, true, nil
	}
	return nil, asOf, false, nil
}

// indexToE4 converts a cost index to E4 (ten-thousandths), rounding half up. The 1e-9 absorbs
// the binary error of a decimal like 0.00015, which is 1.4999999999999998 after the multiply.
func indexToE4(v float64) int64 {
	return int64(math.Floor(v*10000 + 0.5 + 1e-9))
}

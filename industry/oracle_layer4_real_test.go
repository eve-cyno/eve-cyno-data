//go:build industrypack

package industry_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
)

// The real-pack rows of oracle layer 4 (testdata/goldens/layer4.json, rows
// with real:true). The wanted values and their derivations are in the JSON;
// the plan is the Ishtar x10 case of TestScheduleIshtarCriticalPath.
func TestLayer4RealPackRows(t *testing.T) {
	raw, err := os.ReadFile("testdata/goldens/layer4.json")
	require.NoError(t, err)
	var f struct {
		Rows []struct {
			ID   string  `json:"id"`
			Kind string  `json:"kind"`
			Real bool    `json:"real"`
			Want []int64 `json:"want"`
			Why  string  `json:"why"`
		} `json:"rows"`
	}
	require.NoError(t, json.Unmarshal(raw, &f))
	r, n := ishtarInvention(t, func(in *industry.PlanInput) {
		in.DefaultPolicy = industry.PolicyBuy
		in.Skills.Industry = 5
		in.Skills.Science = 5
	})
	ran := 0
	for _, row := range f.Rows {
		if !row.Real {
			continue
		}
		ran++
		t.Run(row.ID, func(t *testing.T) {
			require.NotEmpty(t, row.Why, "a layer 4 row names its derivation")
			var got []int64
			switch row.Kind {
			case "datacores":
				got = []int64{buyQty(r, 20410), buyQty(r, 20424)}
			case "copy_runs":
				for _, j := range copyJobs(r) {
					got = append(got, j.Runs)
				}
			case "plan_attempts":
				got = []int64{n.Invention.Attempts}
			case "plan_makespan":
				got = []int64{r.Makespan}
			default:
				require.Failf(t, "unknown layer 4 kind", "%s", row.Kind)
			}
			require.Equal(t, row.Want, got, row.Why)
		})
	}
	require.Equal(t, 4, ran)
}

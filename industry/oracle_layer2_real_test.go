//go:build industrypack

package industry_test

import (
	"encoding/json"
	"os"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
	"eve-cyno.dev/go/data/industry/embedded"
	"eve-cyno.dev/go/data/industry/golden"
)

type layer2Job struct {
	TypeID  int32            `json:"typeId"`
	Runs    int64            `json:"runs"`
	Seconds int64            `json:"seconds"`
	ME      int64            `json:"me"`
	TE      int64            `json:"te"`
	Inputs  map[string]int64 `json:"inputs"`
	// InputLines is the number of input lines of the job, when recorded.
	InputLines int `json:"inputLines"`
}

type layer2Row struct {
	ID       string    `json:"id"`
	Source   string    `json:"source"`
	Target   int32     `json:"target"`
	Quantity int64     `json:"quantity"`
	ME       int64     `json:"me"`
	TE       int64     `json:"te"`
	Job      layer2Job `json:"job"`
	// Rigs replaces the setup's manufacturing rigs for this row.
	Rigs    []int32 `json:"rigs"`
	ProbNum int64   `json:"probNum"`
	ProbDen int64   `json:"probDen"`
	Seconds *struct {
		Recorded   int64  `json:"recorded"`
		Engine     int64  `json:"engine"`
		Divergence string `json:"divergence"`
	} `json:"seconds"`
	Why string `json:"why"`
}

// Oracle layer 2 (spec 13): the values EVE Ref returned on 2026-12-01,
// recorded in testdata/goldens/layer2.json and asserted as constants. The
// Fermionic time is a known divergence: the row records EVE Ref's value and
// the test asserts the engine's.
func TestLayer2EVERefRecorded(t *testing.T) {
	raw, err := os.ReadFile("testdata/goldens/layer2.json")
	require.NoError(t, err)
	var f struct {
		SDEBuild string `json:"sdeBuild"`
		Setup    struct {
			Manufacturing industry.Facility `json:"manufacturing"`
			Reactions     industry.Facility `json:"reactions"`
			Skills        industry.Skills   `json:"skills"`
		} `json:"setup"`
		Rows []layer2Row `json:"rows"`
	}
	require.NoError(t, json.Unmarshal(raw, &f))
	d, err := industry.LoadPack(embedded.Pack)
	require.NoError(t, err)
	golden.SkipIfBuildMoved(t, d.SDEBuild())
	require.Equal(t, golden.PinnedSDEBuild, f.SDEBuild)
	require.Len(t, f.Rows, 4)
	for _, row := range f.Rows {
		t.Run(row.ID, func(t *testing.T) {
			require.NotEmpty(t, row.Why, "a layer 2 row names its source")
			require.NotEmpty(t, row.Source)
			in := industry.PlanInput{
				Targets: industry.TargetInputs(industry.Target{TypeID: row.Target, Quantity: row.Quantity}),
				PI:      industry.PIBought, ME: row.ME, TE: row.TE,
				Manufacturing: f.Setup.Manufacturing, Reactions: f.Setup.Reactions, Skills: f.Setup.Skills,
			}
			if len(row.Rigs) > 0 {
				in.Manufacturing.RigTypeIDs = row.Rigs
			}
			if row.Target == 12005 {
				in.Invention = industry.InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
			}
			r := realPlan(t, d, in)
			if row.ProbNum != 0 {
				var inv *industry.PlanNode
				for i := range r.Nodes {
					if r.Nodes[i].TypeID == 12006 && r.Nodes[i].Kind == industry.KindInvention {
						inv = &r.Nodes[i]
					}
				}
				require.NotNil(t, inv)
				require.Equal(t, row.ProbNum, inv.Invention.ProbNum)
				require.Equal(t, row.ProbDen, inv.Invention.ProbDen)
			}
			require.False(t, r.Totals.Incomplete)
			var jobs []industry.PlanJob
			for _, j := range r.Jobs {
				if j.TypeID == row.Job.TypeID && j.Activity != 8 && j.Activity != 5 {
					jobs = append(jobs, j)
				}
			}
			require.Len(t, jobs, 1)
			j := jobs[0]
			if row.Job.Runs != 0 {
				require.Equal(t, row.Job.Runs, j.Runs)
			}
			if row.Job.InputLines != 0 {
				require.Len(t, j.Inputs, row.Job.InputLines)
			}
			for k, want := range row.Job.Inputs {
				id, err := strconv.ParseInt(k, 10, 32)
				require.NoError(t, err)
				require.Equal(t, want, inQty(j, int32(id)), "input %s", k)
			}
			if row.Job.ME != 0 || row.Job.TE != 0 {
				require.Equal(t, row.Job.ME, j.ME)
				require.Equal(t, row.Job.TE, j.TE)
			}
			if row.Seconds != nil {
				require.Equal(t, "known, analysis 35", row.Seconds.Divergence)
				require.NotEqual(t, row.Seconds.Recorded, row.Seconds.Engine)
				require.Equal(t, row.Seconds.Recorded*3, row.Seconds.Engine*4, "the 0.75 Tatara factor is the whole divergence")
				require.Equal(t, row.Seconds.Engine, j.Seconds, "engine time; EVE Ref recorded %d", row.Seconds.Recorded)
			} else if row.Job.Seconds != 0 {
				require.Equal(t, row.Job.Seconds, j.Seconds)
			}
		})
	}
}

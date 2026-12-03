//go:build industrypack

package industry_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
)

// fableEnvelope is one request line of the bridge: {id, op, params}.
type fableEnvelope struct {
	ID     string          `json:"id"`
	Op     string          `json:"op"`
	Params json.RawMessage `json:"params"`
}

// fableParams mirrors the Plan params of cmd/industry-wasm/bridge.go.
type fableParams struct {
	industry.PlanInput
	Snapshots industry.Snapshots `json:"snapshots"`
}

// fableEnvelopes reads every non-empty line of testdata/fable/<file>.
func fableEnvelopes(t *testing.T, file string) []fableEnvelope {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "fable", file))
	require.NoError(t, err)
	defer f.Close()
	var out []fableEnvelope
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for sc.Scan() {
		if len(bytes.TrimSpace(sc.Bytes())) == 0 {
			continue
		}
		var e fableEnvelope
		require.NoError(t, json.Unmarshal(sc.Bytes(), &e))
		out = append(out, e)
	}
	require.NoError(t, sc.Err())
	return out
}

// fableLine returns the plan input and snapshots of the request with the
// given id in testdata/fable/<file>.
func fableLine(t *testing.T, file, id string) (industry.PlanInput, industry.Snapshots) {
	t.Helper()
	for _, e := range fableEnvelopes(t, file) {
		if e.ID != id {
			continue
		}
		require.Equal(t, "Plan", e.Op)
		var p fableParams
		dec := json.NewDecoder(bytes.NewReader(e.Params))
		dec.DisallowUnknownFields()
		require.NoError(t, dec.Decode(&p))
		return p.PlanInput, p.Snapshots
	}
	t.Fatalf("no request %q in %s", id, file)
	return industry.PlanInput{}, industry.Snapshots{}
}

func TestFableLinesDecode(t *testing.T) {
	for file, n := range map[string]int{"req.jsonl": 5, "req2.jsonl": 4} {
		envs := fableEnvelopes(t, file)
		require.Len(t, envs, n, file)
		for _, e := range envs {
			require.Equal(t, "Plan", e.Op, "%s id %s", file, e.ID)
			in, _ := fableLine(t, file, e.ID)
			require.NotEmpty(t, in.Targets, "%s id %s", file, e.ID)
		}
	}
}

// fableOutSeconds returns the seconds per job id of the 1.0.0 answer with the
// given id in testdata/fable/<file>.
func fableOutSeconds(t *testing.T, file, id string) (map[string]int64, int64) {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "fable", file))
	require.NoError(t, err)
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for sc.Scan() {
		var o struct {
			ID     string `json:"id"`
			Result struct {
				Jobs []struct {
					ID      string `json:"id"`
					Seconds int64  `json:"seconds"`
				} `json:"jobs"`
				Makespan int64 `json:"makespan"`
			} `json:"result"`
		}
		if len(bytes.TrimSpace(sc.Bytes())) == 0 {
			continue
		}
		require.NoError(t, json.Unmarshal(sc.Bytes(), &o))
		if o.ID != id {
			continue
		}
		out := map[string]int64{}
		for _, j := range o.Result.Jobs {
			out[j.ID] = j.Seconds
		}
		return out, o.Result.Makespan
	}
	t.Fatalf("no answer %q in %s", id, file)
	return nil, 0
}

// Fable I1: two time rigs in null sec summed past -100 % gave negative job
// seconds. Under the default overlap (multiply, C9) every job of requests 1,
// 3, 4 and 5 has positive seconds and the plan is complete.
func TestFableRigOverlapDefaultPositive(t *testing.T) {
	d := realPack(t)
	for _, id := range []string{"1", "3", "4", "5"} {
		in, snap := fableLine(t, "req.jsonl", id)
		require.Empty(t, in.RigOverlap, "id %s", id)
		r, err := industry.Plan(d, in, snap)
		require.NoError(t, err, "id %s", id)
		require.NotEmpty(t, r.Jobs, "id %s", id)
		for _, j := range r.Jobs {
			require.Positive(t, j.Seconds, "id %s job %s", id, j.ID)
		}
		require.Positive(t, r.Makespan, "id %s", id)
		require.False(t, r.Totals.Incomplete, "id %s: %v", id, r.Warnings)
	}
}

// Fable request 2 sets strongest: one rig counts, so its 1.0.0 seconds stay.
func TestFableRigOverlapStrongestUnchanged(t *testing.T) {
	d := realPack(t)
	in, snap := fableLine(t, "req.jsonl", "2")
	require.Equal(t, industry.RigOverlapStrongest, in.RigOverlap)
	r, err := industry.Plan(d, in, snap)
	require.NoError(t, err)
	want, span := fableOutSeconds(t, "out.jsonl", "2")
	require.Len(t, r.Jobs, len(want))
	for _, j := range r.Jobs {
		require.Equal(t, want[j.ID], j.Seconds, "job %s", j.ID)
	}
	require.Equal(t, int64(68806), want["89607:1:1"])
	require.Equal(t, span, r.Makespan)
	require.False(t, r.Totals.Incomplete)
}

// fableNode returns the plan node of a type.
func fableNode(t *testing.T, r *industry.PlanResult, typ int32) industry.PlanNode {
	t.Helper()
	for _, n := range r.Nodes {
		if n.TypeID == typ {
			return n
		}
	}
	t.Fatalf("no node for type %d", typ)
	return industry.PlanNode{}
}

// Fable I2a (C10): the WIP entry 89607:8:1 is the work of an invention job,
// not of the manufacturing of 89607, so it nets neither the manufacturing node
// {89607, 1} nor, when a decision buys the target, the bought leaf whose
// rebuild key is {89607, 1}. The plan equals the plan with no WIP.
func TestFableWIPOtherActivityKey(t *testing.T) {
	d := realPack(t)
	in, snap := fableLine(t, "req2.jsonl", "wip-other-activity-key")
	require.Contains(t, snap.WIP, "89607:8:1")
	base, err := industry.Plan(d, in, industry.Snapshots{})
	require.NoError(t, err)
	r, err := industry.Plan(d, in, snap)
	require.NoError(t, err)
	n := fableNode(t, r, 89607)
	require.Equal(t, industry.KindManufacturing, n.Kind)
	require.Equal(t, int64(25), n.Demand)
	require.Zero(t, n.WIP)
	require.Equal(t, fableNode(t, base, 89607).Runs, n.Runs)
	require.Equal(t, base.Jobs, r.Jobs)

	in.Decisions = map[industry.NodeKey]industry.NodeDecision{{Type: 89607, Activity: 1}: {Choice: industry.ChoiceBuy}}
	r, err = industry.Plan(d, in, snap)
	require.NoError(t, err)
	n = fableNode(t, r, 89607)
	require.Equal(t, industry.KindLeaf, n.Kind)
	require.Equal(t, &industry.NodeKey{Type: 89607, Activity: 1}, n.RebuildKey)
	require.Zero(t, n.WIP)
	var bought int64 = -1
	for _, b := range r.BuyList {
		if b.TypeID == 89607 {
			bought = b.Quantity
		}
	}
	require.Equal(t, int64(25), bought)
}

func fableJobIDs(r *industry.PlanResult, typ int32) []string {
	var out []string
	for _, j := range r.Jobs {
		if j.TypeID == typ {
			out = append(out, j.ID)
		}
	}
	return out
}

// Fable I2b (C10): 25 hulls plan as jobs 89607:1:1..3 (10, 10, 5 runs). On
// the re-plan with job 1 done (made, or made and delivered) the WIP covers
// it: it keeps its id and is reported in coveredJobs with its 10 units, and
// the new jobs continue at 89607:1:2, never reusing :1.
func TestFableStableJobOrdinals(t *testing.T) {
	d := realPack(t)
	in, snap := fableLine(t, "req2.jsonl", "rev1")
	r, err := industry.Plan(d, in, snap)
	require.NoError(t, err)
	require.Equal(t, []string{"89607:1:1", "89607:1:2", "89607:1:3"}, fableJobIDs(r, 89607))
	require.Empty(t, r.CoveredJobs)

	for _, id := range []string{"rev2-wip-job1-done", "rev2-wip-job1-delivered"} {
		in, snap = fableLine(t, "req2.jsonl", id)
		r, err = industry.Plan(d, in, snap)
		require.NoError(t, err, id)
		require.Equal(t, []string{"89607:1:2", "89607:1:3"}, fableJobIDs(r, 89607), id)
		var runs []int64
		for _, j := range r.Jobs {
			if j.TypeID == 89607 {
				runs = append(runs, j.Runs)
			}
		}
		require.Equal(t, []int64{10, 5}, runs, id)
		require.Equal(t, []industry.PlanCoveredJob{{ID: "89607:1:1", TypeID: 89607, Activity: 1, Units: 10}},
			r.CoveredJobs, id)
		require.Equal(t, int64(10), fableNode(t, r, 89607).WIP, id)
	}
}

// Request 1 with rigOverlap sum: the two null-sec time rigs give a factor at
// or below zero, so the node is blocked with rig_factor_nonpositive and has
// no job.
func TestFableRigOverlapSumBlocks(t *testing.T) {
	d := realPack(t)
	in, snap := fableLine(t, "req.jsonl", "1")
	in.RigOverlap = industry.RigOverlapSum
	r, err := industry.Plan(d, in, snap)
	require.NoError(t, err)
	require.True(t, r.Totals.Incomplete)
	var hit *industry.PlanWarning
	for i, w := range r.Warnings {
		if w.Code == "rig_factor_nonpositive" {
			hit = &r.Warnings[i]
		}
	}
	require.NotNil(t, hit, "%v", r.Warnings)
	require.Equal(t, industry.SeverityBlocking, hit.Severity)
	require.Equal(t, int32(89607), hit.TypeID)
	require.Contains(t, hit.Detail, "37153")
	require.Contains(t, hit.Detail, "43861")
	for _, j := range r.Jobs {
		require.NotEqual(t, int32(89607), j.TypeID, "job %s", j.ID)
	}
}

package industry

import (
	"encoding/json"
	"errors"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

// trackInput is a valid Track call on the mini pack: one target, a basis
// with one claim, two facts and two job rows.
func trackInput() TrackInput {
	in := netInput("")
	in.StockPlaces = []int64{placeA}
	return TrackInput{
		Input:     in,
		Snapshots: Snapshots{Stock: stockAt(placeA, 3001, 5000)},
		Revision: TrackRevision{Rev: 2, CreatedAt: 1_000, Basis: &TrackBasis{
			Claims: []StockClaim{{TypeID: 3001, Place: placeA, Quantity: 1000}},
		}},
		Facts: []TrackFact{
			{ID: "f1", At: 2_000, Kind: "job_linked", JobKey: "1001:1:1", ESIJobID: 77},
			{ID: "f2", At: 3_000, Kind: "step_done_manual", Step: "buy:3001", Quantity: ptr(int64(10))},
		},
		Jobs: []TrackJob{
			{JobID: 77, Activity: 1, Status: "active", Holder: "character", StartAt: ptr(int64(2_500)), Runs: ptr(int64(10))},
			{JobID: 78, Activity: 1, Status: "ready", Holder: "character", EndAt: ptr(int64(9_000))},
		},
		Now:       10_000,
		StockAsOf: 4_000,
		JobsAsOf:  5_000,
	}
}

func TestTrackValidate(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	_, err := Track(d, trackInput())
	require.NoError(t, err, "the base input is valid")

	cases := []struct {
		name string
		mut  func(in *TrackInput)
	}{
		{"negative now", func(in *TrackInput) { in.Now = -1 }},
		{"negative stockAsOf", func(in *TrackInput) { in.StockAsOf = -1 }},
		{"negative jobsAsOf", func(in *TrackInput) { in.JobsAsOf = -1 }},
		{"negative rev", func(in *TrackInput) { in.Revision.Rev = -1 }},
		{"negative createdAt", func(in *TrackInput) { in.Revision.CreatedAt = -1 }},
		{"negative claim", func(in *TrackInput) { in.Revision.Basis.Claims[0].Quantity = -1 }},
		{"claim above maxDemand", func(in *TrackInput) { in.Revision.Basis.Claims[0].Quantity = maxDemand + 1 }},
		{"duplicate claim", func(in *TrackInput) {
			in.Revision.Basis.Claims = append(in.Revision.Basis.Claims, in.Revision.Basis.Claims[0])
		}},
		{"too many claims", func(in *TrackInput) {
			cs := make([]StockClaim, maxTrackClaims+1)
			for i := range cs {
				cs[i] = StockClaim{TypeID: int32(i + 1), Place: placeA, Quantity: 1}
			}
			in.Revision.Basis.Claims = cs
		}},
		{"carried bad key", func(in *TrackInput) { in.Revision.Basis.Carried = map[string]int64{"1001:1:01": 5} }},
		{"carried zero ordinal", func(in *TrackInput) { in.Revision.Basis.Carried = map[string]int64{"1001:1:0": 5} }},
		{"carried negative", func(in *TrackInput) { in.Revision.Basis.Carried = map[string]int64{"1001:1:1": -5} }},
		{"fact negative at", func(in *TrackInput) { in.Facts[0].At = -1 }},
		{"fact negative quantity", func(in *TrackInput) { in.Facts[1].Quantity = ptr(int64(-1)) }},
		{"fact negative esiJobId", func(in *TrackInput) { in.Facts[0].ESIJobID = -1 }},
		{"fact jobKey not canonical", func(in *TrackInput) { in.Facts[0].JobKey = "+1001:1:1" }},
		{"fact jobKey two parts", func(in *TrackInput) { in.Facts[0].JobKey = "1001:1" }},
		{"fact jobKey zero ordinal", func(in *TrackInput) { in.Facts[0].JobKey = "1001:1:0" }},
		{"fact unknown kind", func(in *TrackInput) { in.Facts[0].Kind = "job_eaten" }},
		{"fact empty kind", func(in *TrackInput) { in.Facts[0].Kind = "" }},
		{"fact empty id", func(in *TrackInput) { in.Facts[0].ID = "" }},
		{"duplicate fact id", func(in *TrackInput) { in.Facts[1].ID = in.Facts[0].ID }},
		{"too many facts", func(in *TrackInput) {
			fs := make([]TrackFact, maxTrackFacts+1)
			for i := range fs {
				fs[i] = TrackFact{ID: "f" + strconv.Itoa(i), Kind: "step_skipped", Step: "buy:3001"}
			}
			in.Facts = fs
		}},
		{"job negative runs", func(in *TrackInput) { in.Jobs[0].Runs = ptr(int64(-1)) }},
		{"job negative licensedRuns", func(in *TrackInput) { in.Jobs[0].LicensedRuns = ptr(int64(-1)) }},
		{"job negative successfulRuns", func(in *TrackInput) { in.Jobs[0].SuccessfulRuns = ptr(int64(-1)) }},
		{"job negative startAt", func(in *TrackInput) { in.Jobs[0].StartAt = ptr(int64(-1)) }},
		{"job negative endAt", func(in *TrackInput) { in.Jobs[1].EndAt = ptr(int64(-1)) }},
		{"job negative completedAt", func(in *TrackInput) { in.Jobs[1].CompletedAt = ptr(int64(-1)) }},
		{"job negative me", func(in *TrackInput) { in.Jobs[1].ME = ptr(int64(-1)) }},
		{"job negative id", func(in *TrackInput) { in.Jobs[1].JobID = -1 }},
		{"job duplicate id", func(in *TrackInput) { in.Jobs[1].JobID = in.Jobs[0].JobID }},
		{"too many jobs", func(in *TrackInput) {
			js := make([]TrackJob, maxTrackJobs+1)
			for i := range js {
				js[i] = TrackJob{JobID: int64(i + 1), Activity: 1, Status: "active"}
			}
			in.Jobs = js
		}},
		{"reservedElsewhere negative", func(in *TrackInput) {
			in.ReservedElsewhere = map[int64]map[int32]int64{placeA: {3001: -1}}
		}},
		{"plan input invalid", func(in *TrackInput) { in.Input.Targets = nil }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := trackInput()
			c.mut(&in)
			r, err := Track(d, in)
			require.Error(t, err)
			require.Nil(t, r)
			require.True(t, errors.Is(err, ErrBadInput), "want bad_request, got %v", err)
		})
	}
}

// A caller string (a fact id, a jobKey) is never echoed in an error.
func TestTrackValidateNoEcho(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := trackInput()
	in.Facts[0].JobKey = "SECRET-key"
	_, err := Track(d, in)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "SECRET")
	in = trackInput()
	in.Facts[0].Kind = "SECRET-kind"
	_, err = Track(d, in)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "SECRET")
}

func TestTrackDeterministic(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	enc := func(in TrackInput) []byte {
		r, err := Track(d, in)
		require.NoError(t, err)
		b, err := json.Marshal(r)
		require.NoError(t, err)
		return b
	}
	a := enc(trackInput())
	require.Equal(t, a, enc(trackInput()), "the same input twice")
	sh := trackInput()
	sh.Jobs[0], sh.Jobs[1] = sh.Jobs[1], sh.Jobs[0]
	require.Equal(t, a, enc(sh), "a shuffled jobs order")

	var m map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(a, &m))
	for _, k := range []string{"jobs", "steps", "next", "record", "ask", "insideJobs", "drift", "claimsOpen", "warnings"} {
		require.Equal(t, "[", string(m[k][:1]), "%s is a list on the wire, never null", k)
	}
	require.JSONEq(t, `{"makespan":0,"criticalPath":[]}`, string(m["schedule"]))
	require.Contains(t, m, "plan")
}

// The basis plan is the revision's input netted against the claims, not the
// live stock: more live stock does not change it.
func TestTrackBasisFromClaims(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := trackInput()
	r, err := Track(d, in)
	require.NoError(t, err)
	require.Equal(t, EngineVersion, r.EngineVersion)
	require.Equal(t, int64(2), r.Rev)
	require.Equal(t, int64(4_000), r.StockAsOf)
	require.Equal(t, int64(5_000), r.JobsAsOf)
	want := planSnap(t, in.Input, Snapshots{Stock: stockAt(placeA, 3001, 1000)})
	require.Equal(t, want.Jobs, r.Plan.Jobs)
	require.Equal(t, want.BuyList, r.Plan.BuyList)

	in.Snapshots.Stock = stockAt(placeA, 3001, 50_000)
	r2, err := Track(d, in)
	require.NoError(t, err)
	require.Equal(t, r.Plan.Jobs, r2.Plan.Jobs)
}

// Snapshots.WIP is not read by Track: it warns track_wip_ignored.
func TestTrackWIPIgnored(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := trackInput()
	base, err := Track(d, in)
	require.NoError(t, err)
	in.Snapshots.WIP = map[string]WIPEntry{"1001:1:1": {Done: 100}}
	r, err := Track(d, in)
	require.NoError(t, err)
	require.Equal(t, base.Plan.Jobs, r.Plan.Jobs)
	var codes []string
	for _, w := range r.Warnings {
		codes = append(codes, w.Code)
	}
	require.Contains(t, codes, "track_wip_ignored")
	require.Equal(t, SeverityWarn, warningSeverity["track_wip_ignored"])
}

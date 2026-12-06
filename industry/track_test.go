package industry

import (
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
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
		{"too many carried", func(in *TrackInput) {
			cs := make(map[string]int64, maxTrackJobs+1)
			for i := range maxTrackJobs + 1 {
				cs["1001:1:"+strconv.Itoa(i+1)] = 1
			}
			in.Revision.Basis.Carried = cs
		}},
		{"carried bad key", func(in *TrackInput) { in.Revision.Basis.Carried = map[string]int64{"1001:1:01": 5} }},
		{"carried zero ordinal", func(in *TrackInput) { in.Revision.Basis.Carried = map[string]int64{"1001:1:0": 5} }},
		{"carried negative", func(in *TrackInput) { in.Revision.Basis.Carried = map[string]int64{"1001:1:1": -5} }},
		{"too many jobFloors", func(in *TrackInput) {
			fl := make(map[string]int64, maxTrackJobs+1)
			for i := range maxTrackJobs + 1 {
				fl["1001:1:"+strconv.Itoa(i+1)] = 1
			}
			in.Revision.JobFloors = fl
		}},
		{"jobFloors bad key", func(in *TrackInput) { in.Revision.JobFloors = map[string]int64{"x": 5} }},
		{"jobFloors zero ordinal", func(in *TrackInput) { in.Revision.JobFloors = map[string]int64{"1001:1:0": 5} }},
		{"jobFloors negative", func(in *TrackInput) { in.Revision.JobFloors = map[string]int64{"1001:1:1": -1} }},
		{"too many takenFacts", func(in *TrackInput) { in.Revision.TakenFacts = make([]string, maxTrackFacts+1) }},
		{"takenFacts empty id", func(in *TrackInput) { in.Revision.TakenFacts = []string{"a", ""} }},
		{"takenFacts id too long", func(in *TrackInput) {
			in.Revision.TakenFacts = []string{strings.Repeat("i", maxFactString+1)}
		}},
		{"frozen attempts not invention", func(in *TrackInput) {
			in.Revision.Basis.Frozen = &PlanFrozen{Attempts: map[NodeKey]int64{{Type: 1001, Activity: 1}: 3}}
		}},
		{"frozen run cap zero", func(in *TrackInput) {
			in.Revision.Basis.Frozen = &PlanFrozen{RunCaps: map[NodeKey][]int64{{Type: 1001, Activity: 1}: {0}}}
		}},
		{"fact negative at", func(in *TrackInput) { in.Facts[0].At = -1 }},
		{"fact negative quantity", func(in *TrackInput) { in.Facts[1].Quantity = ptr(int64(-1)) }},
		{"fact negative esiJobId", func(in *TrackInput) { in.Facts[0].ESIJobID = -1 }},
		{"fact jobKey not canonical", func(in *TrackInput) { in.Facts[0].JobKey = "+1001:1:1" }},
		{"fact jobKey two parts", func(in *TrackInput) { in.Facts[0].JobKey = "1001:1" }},
		{"fact jobKey zero ordinal", func(in *TrackInput) { in.Facts[0].JobKey = "1001:1:0" }},
		{"fact unknown kind", func(in *TrackInput) { in.Facts[0].Kind = "job_eaten" }},
		{"fact empty kind", func(in *TrackInput) { in.Facts[0].Kind = "" }},
		{"fact empty id", func(in *TrackInput) { in.Facts[0].ID = "" }},
		{"fact id too long", func(in *TrackInput) { in.Facts[0].ID = strings.Repeat("i", maxFactString+1) }},
		{"fact step too long", func(in *TrackInput) { in.Facts[1].Step = strings.Repeat("s", maxFactString+1) }},
		{"fact nodeKey too long", func(in *TrackInput) { in.Facts[1].NodeKey = strings.Repeat("n", maxFactString+1) }},
		{"fact ref too long", func(in *TrackInput) { in.Facts[1].Ref = strings.Repeat("r", maxFactString+1) }},
		{"fact note too long", func(in *TrackInput) { in.Facts[1].Note = strings.Repeat("x", maxFactString+1) }},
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
		{"reservedElsewhere over maxDemand", func(in *TrackInput) {
			in.ReservedElsewhere = map[int64]map[int32]int64{placeA: {3001: maxDemand + 1}}
		}},
		{"stock negative", func(in *TrackInput) { in.Snapshots.Stock[placeA][3001] = -1 }},
		{"stock over maxDemand", func(in *TrackInput) { in.Snapshots.Stock[placeA][3001] = maxDemand + 1 }},
		{"too many linkedElsewhere", func(in *TrackInput) {
			in.LinkedElsewhere = make([]int64, maxTrackLinkedElsewhere+1)
		}},
		{"too many reservedElsewhere lines", func(in *TrackInput) {
			in.ReservedElsewhere = map[int64]map[int32]int64{placeA: {}, placeA + 1: {}}
			// bound+1 lines over two places
			for i := range maxTrackReservedLines/2 + 1 {
				in.ReservedElsewhere[placeA][int32(i)] = 1
			}
			for i := range maxTrackReservedLines / 2 {
				in.ReservedElsewhere[placeA+1][int32(i)] = 1
			}
		}},
		{"too many places", func(in *TrackInput) {
			in.Places = make(map[int64]TrackPlace, maxTrackPlaces+1)
			for i := range maxTrackPlaces + 1 {
				in.Places[int64(i)] = TrackPlace{}
			}
		}},
		{"plan input invalid", func(in *TrackInput) { in.Input.Targets = nil }},
		{"empty stockAsOfByOwner key", func(in *TrackInput) { in.StockAsOfByOwner = map[string]int64{"": 1} }},
		{"long stockAsOfByOwner key", func(in *TrackInput) {
			in.StockAsOfByOwner = map[string]int64{strings.Repeat("k", maxFactString+1): 1}
		}},
		{"negative stockAsOfByOwner value", func(in *TrackInput) { in.StockAsOfByOwner = map[string]int64{"c1": -1} }},
		{"too many stockAsOfByOwner", func(in *TrackInput) {
			in.StockAsOfByOwner = make(map[string]int64, maxTrackOwners+1)
			for i := range maxTrackOwners + 1 {
				in.StockAsOfByOwner["c"+strconv.Itoa(i)] = 1
			}
		}},
	}
	// Each over-cap case names its own cap in the error, so it fails on that
	// cap and not on another check.
	capMsg := map[string]string{
		"too many claims":                  "revision.basis.claims has more than 20000 lines",
		"too many facts":                   "facts has more than 10000 entries",
		"too many jobs":                    "jobs has more than 5000 rows",
		"too many carried":                 "revision.basis.carried has more than 5000 jobs",
		"too many jobFloors":               "revision.jobFloors has more than 5000 jobs",
		"too many takenFacts":              "revision.takenFacts has more than 10000 entries",
		"takenFacts empty id":              "revision.takenFacts: an id must be 1..256 bytes",
		"takenFacts id too long":           "revision.takenFacts: an id must be 1..256 bytes",
		"too many linkedElsewhere":         "linkedElsewhere has more than 100000 job ids",
		"too many reservedElsewhere lines": "reservedElsewhere has more than 200000 lines",
		"too many places":                  "places has more than 10000 entries",
		"too many stockAsOfByOwner":        "stockAsOfByOwner has more than 1000 owners",
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := trackInput()
			c.mut(&in)
			r, err := Track(d, in)
			require.Error(t, err)
			require.Nil(t, r)
			require.True(t, errors.Is(err, ErrBadInput), "want bad_request, got %v", err)
			if msg, ok := capMsg[c.name]; ok {
				require.ErrorContains(t, err, msg)
			}
		})
	}
	named := 0
	for _, c := range cases {
		if _, ok := capMsg[c.name]; ok {
			named++
		}
	}
	require.Equal(t, len(capMsg), named, "every capMsg entry names a case")
}

// The live stock is range-checked by Track itself: the basis Plan replaces
// snapshots.stock with the claims, so Plan's own check never sees it. The
// bounds 0 and maxDemand are accepted.
func TestTrackValidateLiveStock(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := trackInput()
	in.Snapshots.Stock[placeA][3001] = -1
	_, err := Track(d, in)
	require.ErrorIs(t, err, ErrBadInput)
	require.Contains(t, err.Error(), "snapshots.stock[")
	require.Contains(t, err.Error(), "out of range")
	for _, q := range []int64{0, maxDemand} {
		in = trackInput()
		in.Snapshots.Stock[placeA][3001] = q
		_, err = Track(d, in)
		require.NoError(t, err, "stock %d", q)
	}
}

// Each list cap accepts exactly its bound.
func TestTrackListCapsAtBound(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := trackInput()
	in.LinkedElsewhere = make([]int64, maxTrackLinkedElsewhere)
	for i := range in.LinkedElsewhere {
		in.LinkedElsewhere[i] = int64(1_000_000 + i)
	}
	in.ReservedElsewhere = map[int64]map[int32]int64{placeA: {}}
	for i := range maxTrackReservedLines {
		in.ReservedElsewhere[placeA][int32(i)] = 1
	}
	in.Places = make(map[int64]TrackPlace, maxTrackPlaces)
	for i := range maxTrackPlaces {
		in.Places[int64(i)] = TrackPlace{}
	}
	in.Revision.JobFloors = make(map[string]int64, maxTrackJobs)
	for i := range maxTrackJobs {
		in.Revision.JobFloors["1001:1:"+strconv.Itoa(i+1)] = int64(i)
	}
	in.StockAsOfByOwner = make(map[string]int64, maxTrackOwners)
	for i := range maxTrackOwners {
		in.StockAsOfByOwner["c"+strconv.Itoa(i)] = int64(i)
	}
	// One key of exactly maxFactString bytes is accepted.
	delete(in.StockAsOfByOwner, "c0")
	in.StockAsOfByOwner[strings.Repeat("k", maxFactString)] = 0
	// takenFacts at its bound, one id of exactly maxFactString bytes, ids
	// no fact has and repeated ids are accepted.
	in.Revision.TakenFacts = make([]string, maxTrackFacts)
	for i := range in.Revision.TakenFacts {
		in.Revision.TakenFacts[i] = "t" + strconv.Itoa(i%7)
	}
	in.Revision.TakenFacts[0] = strings.Repeat("i", maxFactString)
	_, err := Track(d, in)
	require.NoError(t, err)
}

// Claims, facts, jobs and carried jobs each accept exactly their bound; the
// over-bound cases are in TestTrackValidate.
func TestTrackBasisListCapsAtBound(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := trackInput()
	cs := make([]StockClaim, maxTrackClaims)
	for i := range cs {
		cs[i] = StockClaim{TypeID: int32(i + 1), Place: placeA, Quantity: 1}
	}
	in.Revision.Basis.Claims = cs
	carried := make(map[string]int64, maxTrackJobs)
	for i := range maxTrackJobs {
		carried["1001:1:"+strconv.Itoa(i+1)] = 1
	}
	in.Revision.Basis.Carried = carried
	fs := make([]TrackFact, maxTrackFacts)
	for i := range fs {
		fs[i] = TrackFact{ID: "f" + strconv.Itoa(i), Kind: "step_skipped", Step: "buy:3001"}
	}
	in.Facts = fs
	js := make([]TrackJob, maxTrackJobs)
	for i := range js {
		js[i] = TrackJob{JobID: int64(i + 1), Activity: 1, Status: "active"}
	}
	in.Jobs = js
	_, err := Track(d, in)
	require.NoError(t, err)
}

// A fact string of exactly maxFactString bytes is accepted.
func TestTrackFactStringCap(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := trackInput()
	in.Facts[0].ID = strings.Repeat("i", maxFactString)
	in.Facts[1].Step = strings.Repeat("s", maxFactString)
	in.Facts[1].NodeKey = strings.Repeat("n", maxFactString)
	in.Facts[1].Ref = strings.Repeat("r", maxFactString)
	in.Facts[1].Note = strings.Repeat("x", maxFactString)
	_, err := Track(d, in)
	require.NoError(t, err)
	in.Facts[1].Note += "x"
	_, err = Track(d, in)
	require.True(t, errors.Is(err, ErrBadInput))
	require.NotContains(t, err.Error(), "xxxx", "the note is not echoed")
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
	in = trackInput()
	in.Revision.JobFloors = map[string]int64{"SECRET-key": 1}
	_, err = Track(d, in)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "SECRET")
	in = trackInput()
	in.StockAsOfByOwner = map[string]int64{"SECRET-owner": -1}
	_, err = Track(d, in)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "SECRET")
	in = trackInput()
	in.StockAsOfByOwner = map[string]int64{"SECRET-" + strings.Repeat("o", maxFactString): 1}
	_, err = Track(d, in)
	require.Error(t, err)
	require.NotContains(t, err.Error(), "SECRET")
}

// A bad revision.basis.frozen is named as the revision's, not the plan
// input's: the stored input itself is valid.
func TestTrackValidateBasisFrozen(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := trackInput()
	in.Revision.Basis.Frozen = &PlanFrozen{Attempts: map[NodeKey]int64{{Type: 1001, Activity: 1}: 3}}
	_, err := Track(d, in)
	require.ErrorIs(t, err, ErrBadInput)
	require.Contains(t, err.Error(), "revision.basis.frozen.attempts[1001:1]")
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
	// The live schedule (T10): nothing started, the basis schedule.
	require.JSONEq(t, `{"makespan":24000,"criticalPath":["1001:1:2"],"finishUnknownBy":[]}`, string(m["schedule"]))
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

// requireNoShared walks a and b, two values of one type, and fails where a
// non-empty map or slice of b is the same storage as a's (3.9: the basis Plan
// call gets copies, never the caller's maps).
func requireNoShared(t *testing.T, a, b reflect.Value, path string) {
	t.Helper()
	switch a.Kind() {
	case reflect.Map:
		if a.Len() == 0 {
			return
		}
		require.Equal(t, a.Len(), b.Len(), path)
		require.NotEqual(t, a.UnsafePointer(), b.UnsafePointer(), "%s is shared", path)
		for _, k := range a.MapKeys() {
			requireNoShared(t, a.MapIndex(k), b.MapIndex(k), path+"[k]")
		}
	case reflect.Slice:
		if a.Len() == 0 {
			return
		}
		require.Equal(t, a.Len(), b.Len(), path)
		require.NotEqual(t, a.UnsafePointer(), b.UnsafePointer(), "%s is shared", path)
		for i := 0; i < a.Len(); i++ {
			requireNoShared(t, a.Index(i), b.Index(i), path+"[i]")
		}
	case reflect.Pointer:
		if a.IsNil() {
			return
		}
		require.NotEqual(t, a.Pointer(), b.Pointer(), "%s is shared", path)
		requireNoShared(t, a.Elem(), b.Elem(), path)
	case reflect.Struct:
		for i := 0; i < a.NumField(); i++ {
			requireNoShared(t, a.Field(i), b.Field(i), path+"."+a.Type().Field(i).Name)
		}
	}
}

// The basis Plan call gets copies of the input and the snapshots: every map
// and slice, nested ones included, equal in value and never shared.
func TestTrackBasisCopies(t *testing.T) {
	in := trackInput()
	fac := Facility{RigTypeIDs: []int32{1}, ActivityTaxE4: map[int8]int64{1: 5}, Services: []int32{}}
	pi := &in.Input
	pi.Decisions = map[NodeKey]NodeDecision{{Type: 1001, Activity: 1}: {Choice: "build"}}
	pi.Manufacturing.RigTypeIDs, pi.Manufacturing.ActivityTaxE4 = []int32{1}, map[int8]int64{1: 5}
	pi.Manufacturing.Services = []int32{35878}
	pi.Reactions = fac
	pi.Skills = Skills{Implants: []int32{1}, Levels: map[int32]int64{3380: 5}}
	pi.Invention.Products = map[int32]int32{1: 2}
	pi.Research = []ResearchRequest{{Blueprint: 2001, Activity: 4, ToLevel: 1}}
	pi.Facilities = map[string]Facility{"x": fac}
	pi.Assign = map[string]string{"activity:1": "x"}
	pi.Blueprints = map[int32]BlueprintInput{2001: {ME: 1}}
	pi.Splits = map[NodeKey]SplitPolicy{{Type: 1001, Activity: 1}: {Jobs: 2}}
	pi.Reserve = &ReserveInput{Priority: 1}
	pi.AssignmentUnit = map[string]AssignmentUnit{"1001:1": {Member: "m"}}
	pi.AssistPins = json.RawMessage(`{}`)
	pi.Frozen = &PlanFrozen{
		Attempts: map[NodeKey]int64{{Type: 2003, Activity: 8}: 3},
		RunCaps:  map[NodeKey][]int64{{Type: 1001, Activity: 1}: {5, 7}},
		Blueprints: map[int32]FrozenOwned{
			2001: {Copies: []FrozenCopy{{Runs: 10, ME: 1, TE: 2}}},
			2002: {Original: &FrozenLevels{ME: 3, TE: 4}},
		},
	}
	sn := &in.Snapshots
	sn.Blueprints = []BlueprintSnap{{Type: 2001, Place: placeA}}
	sn.Prices = map[int32]PriceEntry{3001: {Unit: 5, Ladder: []PriceStep{{Price: 5, Qty: 1}}}}
	sn.AdjustedPrices = map[int32]int64{3001: 5}
	sn.Indices = map[int64]map[int8]int64{30000142: {1: 10}}
	sn.Skills = map[int64]Skills{7: {Implants: []int32{1}, Levels: map[int32]int64{1: 1}}}
	sn.Slots = map[int64]SlotCount{7: {Manufacturing: 1}}

	gotIn := copyPlanInput(in.Input)
	require.Equal(t, in.Input, gotIn)
	requireNoShared(t, reflect.ValueOf(in.Input), reflect.ValueOf(gotIn), "input")
	require.NotNil(t, gotIn.Reactions.Services, "an empty services list stays judged")

	got := basisSnapshots(in, nil)
	want := in.Snapshots
	want.Stock, want.WIP = claimsStock(in.Revision.Basis.Claims), nil
	require.Equal(t, want, got)
	requireNoShared(t, reflect.ValueOf(in.Snapshots), reflect.ValueOf(got), "snapshots")

	in.Revision.Basis = nil
	got = basisSnapshots(in, nil)
	require.Equal(t, in.Snapshots.Stock, got.Stock)
	requireNoShared(t, reflect.ValueOf(in.Snapshots), reflect.ValueOf(got), "snapshots")
}

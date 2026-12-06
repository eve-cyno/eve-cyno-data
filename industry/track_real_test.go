//go:build industrypack

package industry_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
	"eve-cyno.dev/go/data/industry/embedded"
	"eve-cyno.dev/go/data/industry/golden"
)

// The fixed frame of the oracle Track inputs (plan 4.2). The facility places
// are synthetic structure ids; the times are Unix milliseconds.
const (
	trackRealMfgPlace int64 = 1_040_000_000_001 // the manufacturing profile's structure
	trackRealReaPlace int64 = 1_040_000_000_002 // the reactions profile's structure
	trackRealT0       int64 = 1_800_000_000_000 // revision createdAt and stockAsOf
	trackRealNow      int64 = trackRealT0 + 600_000
	trackRealJobID0   int64 = 7_000_000_001 // the first ESI job id of the live rows
)

// trackRealPlace is the structure a job runs at: its facility profile's
// PlaceID in trackRealInput.
func trackRealPlace(t *testing.T, j industry.PlanJob) int64 {
	t.Helper()
	switch j.Facility {
	case "manufacturing":
		return trackRealMfgPlace
	case "reactions":
		return trackRealReaPlace
	}
	t.Fatalf("job %s runs at facility %q, not a layer-7 profile", j.ID, j.Facility)
	return 0
}

// trackRealInput is a layer-7 request with the two facility profiles placed
// at their structures, which are the stock places.
func trackRealInput(in industry.PlanInput) industry.PlanInput {
	in.Manufacturing.PlaceID = trackRealMfgPlace
	in.Reactions.PlaceID = trackRealReaPlace
	in.StockPlaces = []int64{trackRealMfgPlace, trackRealReaPlace}
	return in
}

// trackRealStock is the fixed stock of the revision: for every second job
// of the stockless plan (job order, from the first), the bought inputs of
// that job at the job's facility. Only bought types are stocked, so the
// built nodes, and the job list, are the stockless plan's.
func trackRealStock(t *testing.T, base *industry.PlanResult) map[int64]map[int32]int64 {
	t.Helper()
	bought := map[int32]bool{}
	for _, b := range base.BuyList {
		bought[b.TypeID] = true
	}
	st := map[int64]map[int32]int64{trackRealMfgPlace: {}, trackRealReaPlace: {}}
	for i, j := range base.Jobs {
		if i%2 != 0 {
			continue
		}
		pl := trackRealPlace(t, j)
		for _, q := range j.Inputs {
			if bought[q.TypeID] && q.TypeID != j.BlueprintTypeID {
				st[pl][q.TypeID] += q.Quantity
			}
		}
	}
	return st
}

// trackRealRevision plans the revision on the fixed stock with frozen {} and
// returns that plan and the zero-progress Track call: the basis is the plan's
// claims, carried units and decisions as Plan returned them (a JSON round
// trip), the live stock is the revision's stock, there are no live rows and
// no facts.
func trackRealRevision(t *testing.T, d *industry.Data, in industry.PlanInput) (*industry.PlanResult, industry.TrackInput) {
	t.Helper()
	snap := industry.Snapshots{Stock: trackRealStock(t, realPlan(t, d, in))}
	in.Frozen = &industry.PlanFrozen{}
	r, err := industry.Plan(d, in, snap)
	require.NoError(t, err)
	raw, err := json.Marshal(industry.TrackBasis{Claims: r.StockTaken, Carried: r.Carried, Frozen: r.Frozen})
	require.NoError(t, err)
	var b industry.TrackBasis
	require.NoError(t, json.Unmarshal(raw, &b))
	stored := in
	stored.Frozen = nil
	return r, industry.TrackInput{
		Input:     stored,
		Snapshots: snap,
		Revision:  industry.TrackRevision{Rev: 1, CreatedAt: trackRealT0, Basis: &b},
		Now:       trackRealNow,
		StockAsOf: trackRealT0,
		JobsAsOf:  trackRealNow,
	}
}

// TestTrackRealLeafFirstJobs pins the helper on a synthetic plan: the five
// real targets have no leaf node with a second job, so they alone cannot.
func TestTrackRealLeafFirstJobs(t *testing.T) {
	jobs := []industry.PlanJob{
		{ID: "10:1:1", Activity: 1},
		{ID: "10:1:2", Activity: 1},
		{ID: "11:1:1", Activity: 1, Needs: []industry.Need{{Node: "10:1", Through: 1}}},
		{ID: "12:11:1", Activity: 11},
		{ID: "13:1:1", Activity: 1, Needs: []industry.Need{{Node: "12:11", Through: 0}}},
	}
	var ids []string
	for _, j := range trackRealLeafFirstJobs(jobs, 1) {
		ids = append(ids, j.ID)
	}
	require.Equal(t, []string{"10:1:1", "13:1:1"}, ids)
}

// trackRealLeafFirstJobs is the first job (ordinal 1) of each leaf-most node
// of activity act: a node none of whose jobs needs a node of the same
// activity. Plan job order.
func trackRealLeafFirstJobs(jobs []industry.PlanJob, act int8) []industry.PlanJob {
	node := func(j industry.PlanJob) string { return j.ID[:strings.LastIndexByte(j.ID, ':')] }
	of := map[string]bool{}
	for _, j := range jobs {
		if j.Activity == act {
			of[node(j)] = true
		}
	}
	inner := map[string]bool{}
	for _, j := range jobs {
		if j.Activity != act {
			continue
		}
		for _, nd := range j.Needs {
			if of[nd.Node] {
				inner[node(j)] = true
			}
		}
	}
	var out []industry.PlanJob
	for _, j := range jobs {
		if j.Activity == act && !inner[node(j)] && strings.HasSuffix(j.ID, ":1") {
			out = append(out, j)
		}
	}
	return out
}

// trackRealMid turns the zero-progress call into the mid-progress one: a live
// row for the first job of each leaf-most manufacturing node (reaction node
// when the plan has no manufacturing job, as for the Fermionic Condensates),
// all started after stockAsOf and matched by the rules, not by facts. The
// first row is delivered, the second ready, the rest active with half their
// time left.
func trackRealMid(t *testing.T, zero industry.TrackInput, basis []industry.PlanJob) (industry.TrackInput, []industry.PlanJob) {
	t.Helper()
	linked := trackRealLeafFirstJobs(basis, 1)
	esiAct := int32(1)
	if len(linked) == 0 {
		linked = trackRealLeafFirstJobs(basis, 11)
		esiAct = 9 // ESI's reaction activity
	}
	require.GreaterOrEqual(t, len(linked), 2, "a delivered and a ready row need two leaf-most jobs")
	ptr := func(v int64) *int64 { return &v }
	mid := zero
	mid.Jobs = make([]industry.TrackJob, 0, len(linked))
	for i, j := range linked {
		bp, prod := j.BlueprintTypeID, j.TypeID
		pl := trackRealPlace(t, j)
		row := industry.TrackJob{
			JobID:           trackRealJobID0 + int64(i),
			Activity:        esiAct,
			BlueprintTypeID: &bp,
			ProductTypeID:   &prod,
			Runs:            ptr(j.Runs),
			StartAt:         ptr(trackRealT0 + 60_000),
			FacilityID:      ptr(pl),
			PlaceID:         ptr(pl),
			Holder:          "character",
			OwnerKey:        "c1",
		}
		switch i {
		case 0:
			row.Status = "delivered"
			row.EndAt = ptr(trackRealT0 + 120_000)
			row.CompletedAt = ptr(trackRealT0 + 180_000)
		case 1:
			row.Status = "ready"
			row.EndAt = ptr(trackRealT0 + 240_000)
		default:
			row.Status = "active"
			row.EndAt = ptr(trackRealNow + j.Seconds*500)
		}
		mid.Jobs = append(mid.Jobs, row)
	}
	return mid, linked
}

// trackRealGolden is one golden file: the zero-progress result, and the
// mid-progress result less its plan, which equals the zero-progress plan
// (the same basis; asserted before writing).
type trackRealGolden struct {
	ZeroProgress *industry.TrackResult      `json:"zeroProgress"`
	MidProgress  map[string]json.RawMessage `json:"midProgress"`
}

// trackRealChecks are the plan 4.2 checks on one result: the basis jobs are
// the revision's (C1 on real data), the start steps put critical jobs
// first, and every blocked job and step has a reason and an action.
func trackRealChecks(t *testing.T, rev *industry.PlanResult, r *industry.TrackResult) {
	t.Helper()
	ids := func(js []industry.PlanJob) []string {
		out := make([]string, len(js))
		for i, j := range js {
			out[i] = j.ID
		}
		return out
	}
	require.Equal(t, ids(rev.Jobs), ids(r.Plan.Jobs), "the basis job ids are the revision's")
	nonCritical := false
	for _, n := range r.Next {
		if n.Kind == "start" {
			require.False(t, n.Critical && nonCritical, "a critical start step after a non-critical one: %v", n.JobIDs)
			nonCritical = nonCritical || !n.Critical
		}
		if n.Kind == "blocked" {
			require.NotEmpty(t, n.Reason, "blocked step %v", n.JobIDs)
			require.NotEmpty(t, n.Action, "blocked step %v", n.JobIDs)
		}
	}
	for _, s := range r.Jobs {
		if s.State == "blocked" {
			require.NotEmpty(t, s.Reason, "blocked job %s", s.ID)
			require.NotEmpty(t, s.Action, "blocked job %s", s.ID)
		}
	}
}

func trackRealRun(t *testing.T, d *industry.Data, in industry.TrackInput) *industry.TrackResult {
	t.Helper()
	r, err := industry.Track(d, in)
	require.NoError(t, err)
	again, err := industry.Track(d, in)
	require.NoError(t, err)
	require.Equal(t, l7JSON(t, r), l7JSON(t, again), "Track is deterministic")
	return r
}

// TestTrackReal is the oracle Track golden per layer-7 target (plan 4.2,
// T12): testdata/goldens/track/<build>/<name>.json holds a zero-progress and
// a mid-progress Track result of one revision. Rewrite with
// go test -tags industrypack ./industry -run TestTrackReal -update.
func TestTrackReal(t *testing.T) {
	d, err := industry.LoadPack(embedded.Pack)
	require.NoError(t, err)
	golden.SkipIfBuildMoved(t, d.SDEBuild())
	dir := filepath.Join("testdata", "goldens", "track", golden.PinnedSDEBuild)
	if *update {
		require.NoError(t, os.MkdirAll(dir, 0o755))
	}
	for _, c := range layer7Cases() {
		t.Run(c.name, func(t *testing.T) {
			rev, zeroIn := trackRealRevision(t, d, trackRealInput(c.in))
			require.NotEmpty(t, rev.StockTaken, "the fixed stock is claimed")

			zero := trackRealRun(t, d, zeroIn)
			trackRealChecks(t, rev, zero)
			require.Empty(t, zero.Record, "no live row, nothing to record")
			require.Empty(t, zero.Ask)
			for _, s := range zero.Jobs {
				require.Contains(t, []string{"planned", "blocked", "materials_ready"}, s.State, "job %s", s.ID)
			}

			midIn, linked := trackRealMid(t, zeroIn, rev.Jobs)
			mid := trackRealRun(t, d, midIn)
			trackRealChecks(t, rev, mid)
			require.Equal(t, l7JSON(t, zero.Plan), l7JSON(t, mid.Plan), "one basis, one plan")
			require.Empty(t, mid.Ask, "every row matches by the rules")
			state := map[string]industry.TrackJobState{}
			for _, s := range mid.Jobs {
				state[s.ID] = s
			}
			want := map[string]int{"delivered": 1, "ready": 1}
			if len(linked) > 2 {
				want["running"] = len(linked) - 2
			}
			got := map[string]int{}
			for i, j := range linked {
				s := state[j.ID]
				require.Equal(t, "match", s.LinkedBy, "job %s", j.ID)
				require.Equal(t, trackRealJobID0+int64(i), s.ESIJobID, "job %s", j.ID)
				got[s.State]++
			}
			require.Equal(t, want, got)
			records := map[string]int{}
			for _, rc := range mid.Record {
				records[rc.Kind]++
			}
			require.Equal(t, map[string]int{"job_linked": len(linked), "delivered_seen": 1}, records)
			require.Equal(t, "deliver", mid.Next[0].Kind)
			require.Equal(t, []int64{trackRealJobID0 + 1}, mid.Next[0].ESIJobIDs)
			t.Logf("%s: %d jobs, %d linked; next zero %d mid %d", c.name, len(rev.Jobs), len(linked), len(zero.Next), len(mid.Next))

			var midMap map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(l7JSON(t, mid), &midMap))
			delete(midMap, "plan")
			got1 := l7JSON(t, trackRealGolden{ZeroProgress: zero, MidProgress: midMap})
			path := filepath.Join(dir, c.name+".json")
			if *update {
				require.NoError(t, os.WriteFile(path, got1, 0o644))
			}
			want1, err := os.ReadFile(path)
			require.NoError(t, err, "missing golden; run go test -tags industrypack ./industry -run TestTrackReal -update")
			if diff := l7FirstDiff(want1, got1); diff != "" {
				t.Fatalf("%s differs: %s; if the change is intended, run with -update and review the diff", path, diff)
			}
		})
	}
}

// requestsPath is the layer-8 request file (cmd/industry-wasm/oracle): the
// native and the WASM engine must answer its Track lines byte for byte.
const requestsPath = "../cmd/industry-wasm/testdata/requests.ndjson"

// trackRealScenario builds one of the four M7 exit scenarios on the Fermionic
// chain (plan 4.2, Q15) from its zero-progress input. mfg is the first job of
// the manufacturing node that makes 4312, the Fermionic components of three
// reactions.
func trackRealScenario(t *testing.T, name string, zero industry.TrackInput, basis []industry.PlanJob) industry.TrackInput {
	t.Helper()
	ptr := func(v int64) *int64 { return &v }
	var comp industry.PlanJob
	for _, j := range basis {
		if j.ID == "4312:1:1" {
			comp = j
		}
	}
	require.NotEmpty(t, comp.ID, "the Fermionic chain has a 4312 manufacturing job")
	bp, prod := comp.BlueprintTypeID, comp.TypeID
	row := func(id int64, status string) industry.TrackJob {
		r := industry.TrackJob{JobID: id, Activity: 1, BlueprintTypeID: &bp, ProductTypeID: &prod,
			Runs: ptr(comp.Runs), Status: status, StartAt: ptr(trackRealT0 + 60_000),
			FacilityID: ptr(trackRealMfgPlace), PlaceID: ptr(trackRealMfgPlace), Holder: "character", OwnerKey: "c1"}
		if status == "delivered" {
			r.EndAt, r.CompletedAt = ptr(trackRealT0+120_000), ptr(trackRealT0+180_000)
		} else {
			r.EndAt = ptr(trackRealNow + comp.Seconds*500)
		}
		return r
	}
	link := industry.TrackFact{ID: "f1", At: trackRealT0 + 30_000, Kind: "job_linked", JobKey: comp.ID, ESIJobID: trackRealJobID0}
	in := zero
	// Own the stock maps: the scenarios change them.
	in.Snapshots.Stock = map[int64]map[int32]int64{}
	for pl, m := range zero.Snapshots.Stock {
		in.Snapshots.Stock[pl] = map[int32]int64{}
		for k, v := range m {
			in.Snapshots.Stock[pl][k] = v
		}
	}
	switch name {
	case "track-start-gap":
		// The row started after the stock was read: the read still holds its
		// inputs, which are taken out.
		in.Facts = []industry.TrackFact{link}
		in.Jobs = []industry.TrackJob{row(trackRealJobID0, "active")}
	case "track-delivered-gap":
		// The row delivered after the stock was read: its output is not in the
		// read and is added at the row's place.
		in.Facts = []industry.TrackFact{link}
		in.Jobs = []industry.TrackJob{row(trackRealJobID0, "delivered")}
	case "track-ambiguous":
		// Two identical rows, no fact: neither is taken, the plugin is asked.
		in.Jobs = []industry.TrackJob{row(trackRealJobID0, "active"), row(trackRealJobID0+1, "active")}
	case "track-reservation-input":
		// Another project reserved bought input of the first Fermionic
		// component job; the live stock is that much short.
		in.Facts, in.Jobs = nil, nil
		var first industry.PlanQty
		for _, q := range comp.Inputs {
			if q.TypeID != comp.BlueprintTypeID && in.Snapshots.Stock[trackRealMfgPlace][q.TypeID] >= q.Quantity {
				first = q
				break
			}
		}
		require.NotZero(t, first.TypeID)
		in.Snapshots.Stock[trackRealMfgPlace][first.TypeID] -= first.Quantity
		in.ReservedElsewhere = map[int64]map[int32]int64{trackRealMfgPlace: {first.TypeID: first.Quantity}}
	case "track-owner-asof":
		// The row's owner read the stock after the row started (stockAsOf
		// is before it): the read already shows the start, so the inputs
		// are not taken again and the claim is released (E3, E4).
		in.Facts = []industry.TrackFact{link}
		in.Jobs = []industry.TrackJob{row(trackRealJobID0, "active")}
		in.StockAsOfByOwner = map[string]int64{"c1": trackRealT0 + 120_000}
	case "track-no-read":
		// No stock read: every event counts, and a done buy that came before
		// the stated read time lands at place 0 (E2). The delivered row's
		// output is added too.
		in.Facts = []industry.TrackFact{link, trackRealBuyDone(t, zero, trackRealT0-10_000)}
		in.Jobs = []industry.TrackJob{row(trackRealJobID0, "delivered")}
		in.StockAsOf = 0
	case "track-job-floors":
		// The row started before the revision's createdAt; the job's own
		// floor is earlier, so the row matches that job (E5).
		r := row(trackRealJobID0, "active")
		r.StartAt = ptr(trackRealT0 - 60_000)
		in.Jobs = []industry.TrackJob{r}
		in.Revision.JobFloors = map[string]int64{comp.ID: trackRealT0 - 120_000}
	case "track-activity-11":
		// A reaction row that reports ESI activity 11 (E6).
		react := trackRealLeafFirstJobs(basis, 11)
		require.NotEmpty(t, react, "the Fermionic chain has reaction jobs")
		rj := react[0]
		rbp, rprod := rj.BlueprintTypeID, rj.TypeID
		in.Jobs = []industry.TrackJob{{JobID: trackRealJobID0, Activity: 11, BlueprintTypeID: &rbp, ProductTypeID: &rprod,
			Runs: ptr(rj.Runs), Status: "active", StartAt: ptr(trackRealT0 + 60_000), EndAt: ptr(trackRealNow + rj.Seconds*500),
			FacilityID: ptr(trackRealReaPlace), PlaceID: ptr(trackRealReaPlace), Holder: "character", OwnerKey: "c1"}}
	case "track-busy-until":
		// The unit of 4312:1 runs on character 90, whose only manufacturing
		// slot is busy until 5000 s (E8). Needs the stored input's
		// assignment and the live slots.
		in.Input.AssignmentUnit = map[string]industry.AssignmentUnit{"4312:1": {Member: "m1", CharacterID: 90}}
		in.Snapshots.Slots = map[int64]industry.SlotCount{90: {Manufacturing: 1}}
		in.Snapshots.BusyUntil = map[int64]industry.SlotBusy{90: {Manufacturing: []int64{5000}}}
	case "track-cancelled-schedule":
		// A job-level cancel: the job restarts, after its producers, and the
		// finish time is unknown (E7).
		in.Facts = []industry.TrackFact{link}
		in.Jobs = []industry.TrackJob{row(trackRealJobID0, "cancelled")}
	case "track-node-skip":
		// A node-level skip of the 4312 manufacturing node: its jobs are
		// cancelled and replanned, its consumers blocked producer_skipped
		// (E7 ruling).
		in.Facts = []industry.TrackFact{{ID: "f1", At: trackRealT0 + 30_000, Kind: "step_skipped", NodeKey: "4312:1"}}
		in.Jobs = nil
	default:
		t.Fatalf("unknown scenario %s", name)
	}
	return in
}

// trackRealBuyDone is a step_done_manual of the first buy step the
// zero-progress Track shows, at the given time.
func trackRealBuyDone(t *testing.T, zero industry.TrackInput, at int64) industry.TrackFact {
	t.Helper()
	d, err := industry.LoadPack(embedded.Pack)
	require.NoError(t, err)
	r := trackRealRun(t, d, zero)
	for _, s := range r.Steps {
		if s.Kind == "buy" {
			return industry.TrackFact{ID: "f2", At: at, Kind: "step_done_manual", Step: s.Step}
		}
	}
	t.Fatal("the zero-progress Track has no buy step")
	return industry.TrackFact{}
}

// trackRealWithout is the input of a new scenario with its feature removed:
// the same rows and facts, as 2.2.0 would have read them (or, for the
// activity line, a row 2.2.0 could not match).
func trackRealWithout(name string, in industry.TrackInput) industry.TrackInput {
	out := in
	switch name {
	case "track-owner-asof":
		out.StockAsOfByOwner = nil
	case "track-no-read":
		out.StockAsOf = trackRealT0
	case "track-job-floors":
		out.Revision.JobFloors = nil
	case "track-activity-11":
		out.Jobs = append([]industry.TrackJob(nil), in.Jobs...)
		out.Jobs[0].Activity = 99 // an id ActivityFromESI does not know: no match
	case "track-busy-until":
		out.Snapshots.BusyUntil = nil
	case "track-cancelled-schedule":
		out.Jobs = append([]industry.TrackJob(nil), in.Jobs...)
		out.Jobs[0].Status = "active"
	case "track-node-skip":
		out.Facts = nil
	}
	return out
}

// TestTrackRequests keeps the sixteen Track lines of the layer-8 request file
// (the five oracle targets, mid-progress, the four exit scenarios and the
// seven 2.3.0 input lines) equal to what the engine inputs of this file give.
// Each 2.3.0 line must show its feature: its answer differs from the answer
// to the same input without the feature, and the field it fixes says so. Rewrite with
// go test -tags industrypack ./industry -run TestTrackRequests -update.
func TestTrackRequests(t *testing.T) {
	d, err := industry.LoadPack(embedded.Pack)
	require.NoError(t, err)
	golden.SkipIfBuildMoved(t, d.SDEBuild())
	var lines []string
	add := func(name string, in industry.TrackInput) {
		params, err := json.Marshal(in)
		require.NoError(t, err)
		lines = append(lines, `{"id":"`+name+`","op":"Track","params":`+string(params)+`}`)
	}
	for _, c := range layer7Cases() {
		rev, zeroIn := trackRealRevision(t, d, trackRealInput(c.in))
		mid, _ := trackRealMid(t, zeroIn, rev.Jobs)
		add("track-"+c.name, mid)
		if c.name != "fermionic" {
			continue
		}
		zero := trackRealRun(t, d, zeroIn)
		for _, name := range []string{"track-start-gap", "track-delivered-gap", "track-ambiguous", "track-reservation-input"} {
			in := trackRealScenario(t, name, zeroIn, rev.Jobs)
			r := trackRealRun(t, d, in)
			trackRealChecks(t, rev, r)
			require.NotEqual(t, string(l7JSON(t, zero.Jobs)), string(l7JSON(t, r.Jobs))+string(l7JSON(t, r.Ask)), name+" changes the answer")
			switch name {
			case "track-ambiguous":
				require.NotEmpty(t, r.Ask, name)
			case "track-reservation-input":
				found := false
				for _, s := range r.Jobs {
					found = found || s.Reason == "reserved_elsewhere"
				}
				require.True(t, found, "a job is blocked by the reservation")
			default:
				want := map[string]string{"track-start-gap": "running", "track-delivered-gap": "delivered"}[name]
				found := false
				for _, s := range r.Jobs {
					found = found || (s.ID == "4312:1:1" && s.State == want)
				}
				require.True(t, found, "%s: 4312:1:1 is %s", name, want)
			}
			add(name, in)
		}
		for _, name := range []string{"track-owner-asof", "track-no-read", "track-job-floors", "track-activity-11",
			"track-busy-until", "track-cancelled-schedule", "track-node-skip"} {
			in := trackRealScenario(t, name, zeroIn, rev.Jobs)
			r := trackRealRun(t, d, in)
			without := trackRealRun(t, d, trackRealWithout(name, in))
			require.NotEqual(t, string(l7JSON(t, r)), string(l7JSON(t, without)), name+" differs from the run without its feature")
			state := func(res *industry.TrackResult, id string) industry.TrackJobState {
				for _, s := range res.Jobs {
					if s.ID == id {
						return s
					}
				}
				t.Fatalf("%s: no job %s", name, id)
				return industry.TrackJobState{}
			}
			switch name {
			case "track-owner-asof":
				// The read shows the start: the row's inputs stay out of the
				// stock correction and the claim is released.
				require.NotEqual(t, string(l7JSON(t, r.ClaimsOpen)), string(l7JSON(t, without.ClaimsOpen)), "claimsOpen")
				require.NotEqual(t, string(l7JSON(t, r.ReplanBase.Stock)), string(l7JSON(t, without.ReplanBase.Stock)), "replanBase.stock")
			case "track-no-read":
				_, atZero := r.ReplanBase.Stock[0]
				_, withoutZero := without.ReplanBase.Stock[0]
				require.True(t, atZero, "a done buy is at place 0 with no read")
				require.False(t, withoutZero, "a done buy before the read is not counted")
			case "track-job-floors":
				require.Equal(t, "running", state(r, "4312:1:1").State)
				require.Equal(t, "match", state(r, "4312:1:1").LinkedBy)
				require.Empty(t, state(without, "4312:1:1").LinkedBy, "the row is before createdAt without the floor")
			case "track-activity-11":
				var key string
				for _, s := range r.Jobs {
					if s.LinkedBy == "match" {
						key = s.ID
					}
				}
				require.NotEmpty(t, key, "the activity 11 row is matched")
				require.Equal(t, int64(7_000_000_001), state(r, key).ESIJobID)
				require.Equal(t, "running", state(r, key).State)
				require.Empty(t, state(without, key).LinkedBy)
				nine := in
				nine.Jobs = append([]industry.TrackJob(nil), in.Jobs...)
				nine.Jobs[0].Activity = 9
				require.Equal(t, string(l7JSON(t, r)), string(l7JSON(t, trackRealRun(t, d, nine))), "11 reads as the reaction activity 9")
			case "track-busy-until":
				first := func(res *industry.TrackResult) int64 {
					for _, j := range res.Plan.Jobs {
						if j.ID == "4312:1:1" {
							return j.Start
						}
					}
					t.Fatal("no job 4312:1:1")
					return 0
				}
				require.Equal(t, int64(5000), first(r), "the busy slot delays the first job of 4312:1")
				require.NotEqual(t, int64(5000), first(without))
			case "track-cancelled-schedule":
				s := state(r, "4312:1:1")
				require.Equal(t, "cancelled", s.State)
				require.Equal(t, "restart", s.Action)
				require.Contains(t, r.Schedule.FinishUnknownBy, "4312:1:1")
				require.NotContains(t, without.Schedule.FinishUnknownBy, "4312:1:1")
				var seconds int64
				for _, j := range r.Plan.Jobs {
					if j.ID == "4312:1:1" {
						seconds = j.Seconds
					}
				}
				require.Positive(t, seconds)
				require.Contains(t, r.Schedule.CriticalPath, "4312:1:1", "the restart is scheduled with its full seconds, on the path")
			case "track-node-skip":
				cons := map[string]bool{}
				for _, j := range rev.Jobs {
					for _, n := range j.Needs {
						if n.Node == "4312:1" {
							cons[j.ID] = true
						}
					}
				}
				require.NotEmpty(t, cons, "4312:1 has consumers")
				skipped := 0
				for _, s := range r.Jobs {
					switch {
					case strings.HasPrefix(s.ID, "4312:1:"):
						skipped++
						require.Equal(t, "cancelled", s.State, s.ID)
						require.Equal(t, "replan", s.Action, s.ID)
						require.False(t, s.Critical, s.ID)
						require.Contains(t, r.Schedule.FinishUnknownBy, s.ID)
						require.NotContains(t, r.Schedule.CriticalPath, s.ID)
					case cons[s.ID]:
						require.Equal(t, "blocked", s.State, s.ID)
						require.Equal(t, "producer_skipped", s.Reason, s.ID)
						require.Equal(t, "replan", s.Action, s.ID)
					}
				}
				require.Positive(t, skipped)
			}
			add(name, in)
		}
	}
	require.Len(t, lines, 16)

	raw, err := os.ReadFile(requestsPath)
	require.NoError(t, err)
	var keep []string
	var have []string
	for _, l := range strings.Split(strings.TrimRight(string(raw), "\n"), "\n") {
		if strings.HasPrefix(l, `{"id":"track-`) {
			have = append(have, l)
		} else {
			keep = append(keep, l)
		}
	}
	if *update {
		out := strings.Join(append(keep, lines...), "\n") + "\n"
		require.NoError(t, os.WriteFile(requestsPath, []byte(out), 0o644))
		return
	}
	require.Equal(t, lines, have, "requests.ndjson Track lines differ; run go test -tags industrypack ./industry -run TestTrackRequests -update")
}

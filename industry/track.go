package industry

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// Track derives one project's progress from its revision, its facts, the
// live ESI job rows and the live stock (spec 10). Pure: no clock, no I/O.
//
// Engine 2.1.0, frozen (Track plan, option C): the revision's job list is
// fixed by re-planning its input against a frozen basis (the stock the
// revision claimed and the units it carried), then the live jobs, stock and
// facts are laid over it. Errors are ErrBadInput (bad_request) for a
// malformed input, and whatever the internal Plan calls return: ErrUnknownType
// (unknown_type) for a target type the pack does not hold; ErrCycle (cycle)
// stays possible in the mapping, though Plan never returns it today. An error
// never echoes a caller string; an unknown fact ref, jobKey or ESI activity is
// not an error.
func Track(d *Data, in TrackInput) (*TrackResult, error) {
	if err := validateTrack(in); err != nil {
		return nil, err
	}
	warns := warnSet{}
	if len(in.Snapshots.WIP) > 0 {
		warns.add("track_wip_ignored", 0, "", "snapshots.wip is not read by Track: the basis carries the revision's units and the live job rows give the rest")
	}
	// The links come from the facts and the job matching (T5); the netting
	// fills the open states (rows 5-7) and the drift plan follows (T8).
	r, err := trackCore(d, in)
	if err != nil {
		return nil, err
	}
	plan, info, match, states, net := r.plan, r.info, r.match, r.states, r.net
	for _, i := range r.folded.Ignored {
		warns.add("fact_ignored", 0, "", "fact "+strconv.Itoa(i))
	}
	for _, i := range r.folded.TakenCorrections {
		warns.add("fact_correction_taken", 0, "", "fact "+strconv.Itoa(i))
	}
	drifts, dws := drift(info.Jobs, states.States, match.Links, plan, r.live, match.Asks, match.UnmatchedNodes)
	inside, iws := insideJobs(d, in.Jobs, match.Unmatched)
	for _, ws := range [][]PlanWarning{plan.Warnings, info.Warnings, match.Warnings, states.Warnings, net.Warnings, dws, iws} {
		for _, w := range ws {
			warns[warnKey{w.Code, w.TypeID, w.JobID, w.Node, w.Detail}] = w
		}
	}
	// The live schedule and each job's slack (T10), on the jobs with the open
	// producers' runs cut by the consumers that already started (netRuns).
	sched := info.Jobs
	if !info.Missing {
		sched = netRuns(d, plan.Nodes, &r.nc, states.Skipped)
	}
	sch, slack, crit, start := trackSchedule(sched, states.States, r.nc.carriedReady(net.Carried), in.Now, states.Skipped, &in.Snapshots)
	for i := range states.States {
		states.States[i].Slack = slack[states.States[i].ID]
		states.States[i].Critical = crit[states.States[i].ID]
	}
	// The steps with their looks-done hints, and the next steps (T11).
	steps := r.nc.trackSteps(stepHints(plan.BuyList, r.live.BuyList, r.folded))
	next := nextSteps(&r.nc, steps, start, net.MaterialsAt, sch.Makespan)
	return &TrackResult{
		EngineVersion: EngineVersion,
		Rev:           in.Revision.Rev,
		Plan:          *plan,
		Jobs:          states.States,
		Steps:         steps,
		Next:          next,
		Record:        trackRecords(info.Jobs, match.Records, states.Records),
		Ask:           nonNil(match.Asks),
		InsideJobs:    inside,
		Drift:         drifts,
		ReplanBase:    replanBase(&r.nc, r.snap, r.places, match),
		ClaimsOpen:    net.ClaimsOpen,
		Schedule:      sch,
		Warnings:      warns.sorted(),
		StockAsOf:     in.StockAsOf,
		JobsAsOf:      in.JobsAsOf,
	}, nil
}

// trackRecords is the matching's records and the states' records in one
// list, by the job's place in the list; one job's link comes before what its
// row showed (stable). Never nil.
func trackRecords(jobs []PlanJob, lists ...[]TrackRecord) []TrackRecord {
	at := make(map[string]int, len(jobs))
	for i, j := range jobs {
		at[j.ID] = i
	}
	out := []TrackRecord{}
	for _, l := range lists {
		out = append(out, l...)
	}
	slices.SortStableFunc(out, func(a, b TrackRecord) int {
		return cmp.Compare(at[a.JobKey], at[b.JobKey])
	})
	return out
}

// copyNested copies a map of maps (stock, indices).
func copyNested[K, K2 ordered, V any](s map[K]map[K2]V) map[K]map[K2]V {
	if s == nil {
		return nil
	}
	out := make(map[K]map[K2]V, len(s))
	for _, k := range sortedMapKeys(s) {
		out[k] = maps.Clone(s[k])
	}
	return out
}

func copyPrices(s map[int32]PriceEntry) map[int32]PriceEntry {
	if s == nil {
		return nil
	}
	out := make(map[int32]PriceEntry, len(s))
	for _, typ := range sortedMapKeys(s) {
		e := s[typ]
		e.Ladder = slices.Clone(e.Ladder)
		if e.Rest != nil {
			r := *e.Rest
			r.Ladder = slices.Clone(r.Ladder)
			e.Rest = &r
		}
		out[typ] = e
	}
	return out
}

func copySkills(s Skills) Skills {
	s.Implants = slices.Clone(s.Implants)
	s.Levels = maps.Clone(s.Levels)
	return s
}

func copySkillsMap(s map[int64]Skills) map[int64]Skills {
	if s == nil {
		return nil
	}
	out := make(map[int64]Skills, len(s))
	for _, id := range sortedMapKeys(s) {
		out[id] = copySkills(s[id])
	}
	return out
}

// copyBusy copies the busy slots, each family's times included; nil stays
// nil.
func copyBusy(b map[int64]SlotBusy) map[int64]SlotBusy {
	if b == nil {
		return nil
	}
	out := make(map[int64]SlotBusy, len(b))
	for id, sb := range b {
		out[id] = SlotBusy{Manufacturing: slices.Clone(sb.Manufacturing),
			Science: slices.Clone(sb.Science), Reactions: slices.Clone(sb.Reactions)}
	}
	return out
}

// copyFacility keeps a nil Services nil and an empty one empty: nil is not
// judged, empty is judged.
func copyFacility(f Facility) Facility {
	f.RigTypeIDs = slices.Clone(f.RigTypeIDs)
	f.ActivityTaxE4 = maps.Clone(f.ActivityTaxE4)
	f.Services = slices.Clone(f.Services)
	return f
}

// copyPlanInput copies every map and slice of a plan input, nested ones
// included, for the basis Plan call (3.9).
func copyPlanInput(in PlanInput) PlanInput {
	in.Targets = slices.Clone(in.Targets)
	in.Decisions = maps.Clone(in.Decisions)
	in.Manufacturing = copyFacility(in.Manufacturing)
	in.Reactions = copyFacility(in.Reactions)
	in.Skills = copySkills(in.Skills)
	in.Invention.Products = maps.Clone(in.Invention.Products)
	in.Research = slices.Clone(in.Research)
	if in.Facilities != nil {
		fs := make(map[string]Facility, len(in.Facilities))
		for _, id := range sortedMapKeys(in.Facilities) {
			fs[id] = copyFacility(in.Facilities[id])
		}
		in.Facilities = fs
	}
	in.Assign = maps.Clone(in.Assign)
	in.Blueprints = maps.Clone(in.Blueprints)
	in.Splits = maps.Clone(in.Splits)
	in.StockPlaces = slices.Clone(in.StockPlaces)
	if in.Reserve != nil {
		r := *in.Reserve
		in.Reserve = &r
	}
	in.AssignmentUnit = maps.Clone(in.AssignmentUnit)
	in.AssistPins = slices.Clone(in.AssistPins)
	in.Frozen = copyFrozen(in.Frozen)
	return in
}

// The bounds of one Track call. A project has at most a few thousand jobs;
// a fact log past ten thousand entries or a claim list past twenty thousand
// lines is no project anyone tracks.
const (
	maxTrackFacts  = 10_000
	maxTrackJobs   = 5_000
	maxTrackClaims = 20_000
	// maxTrackLinkedElsewhere bounds the job ids other projects linked:
	// twenty projects of maxTrackJobs each.
	maxTrackLinkedElsewhere = 100_000
	// maxTrackReservedLines bounds the (place, type) lines of
	// reservedElsewhere, over all places: ten times maxTrackClaims, as the
	// other projects' claims together.
	maxTrackReservedLines = 200_000
	// maxTrackPlaces bounds the facility and structure ids of places.
	maxTrackPlaces = 10_000
	// maxTrackOwners bounds the owners of stockAsOfByOwner: characters and
	// corporations whose stock the plugin reads.
	maxTrackOwners = 1_000
	// maxFactString bounds each string of a fact (id, nodeKey, step, ref,
	// note), in bytes.
	maxFactString = 256
)

// trackFactKinds are the fact kinds of spec 7.2.
var trackFactKinds = map[string]bool{
	"job_linked": true, "job_unlinked": true, "step_done_manual": true,
	"step_skipped": true, "delivered_seen": true, "correction": true,
}

// validateTrack checks the shape of a Track call. Like validate, an error
// names the field path and the rule, never the value of a string field.
func validateTrack(in TrackInput) error {
	if in.Now < 0 {
		return badf("now must be >= 0")
	}
	if in.StockAsOf < 0 {
		return badf("stockAsOf must be >= 0")
	}
	if in.JobsAsOf < 0 {
		return badf("jobsAsOf must be >= 0")
	}
	if err := validateOwnerReads(in.StockAsOfByOwner); err != nil {
		return err
	}
	if err := validateRevision(in.Revision); err != nil {
		return err
	}
	if err := validateFacts(in.Facts); err != nil {
		return err
	}
	if err := validateTrackJobs(in.Jobs); err != nil {
		return err
	}
	if err := validateStock(in.Snapshots.Stock); err != nil {
		return err
	}
	if len(in.Places) > maxTrackPlaces {
		return badf("places has more than %d entries", maxTrackPlaces)
	}
	if len(in.LinkedElsewhere) > maxTrackLinkedElsewhere {
		return badf("linkedElsewhere has more than %d job ids", maxTrackLinkedElsewhere)
	}
	lines := 0
	for _, m := range in.ReservedElsewhere {
		lines += len(m)
	}
	if lines > maxTrackReservedLines {
		return badf("reservedElsewhere has more than %d lines", maxTrackReservedLines)
	}
	for _, id := range in.LinkedElsewhere {
		if id < 0 {
			return badf("linkedElsewhere: a job id must be >= 0")
		}
	}
	for _, pl := range sortedMapKeys(in.ReservedElsewhere) {
		for _, typ := range sortedMapKeys(in.ReservedElsewhere[pl]) {
			if n := in.ReservedElsewhere[pl][typ]; n < 0 || n > maxDemand {
				return badf("reservedElsewhere[%d][%d] out of range 0..%d", pl, typ, int64(maxDemand))
			}
		}
	}
	return nil
}

// validateOwnerReads checks stockAsOfByOwner: at most maxTrackOwners keys,
// each non-empty and at most maxFactString bytes, each time >= 0. The key is
// a caller string and is never echoed.
func validateOwnerReads(m map[string]int64) error {
	if len(m) > maxTrackOwners {
		return badf("stockAsOfByOwner has more than %d owners", maxTrackOwners)
	}
	for _, k := range sortedMapKeys(m) {
		if k == "" || len(k) > maxFactString {
			return badf("stockAsOfByOwner: an owner key must be 1..%d bytes", maxFactString)
		}
		if m[k] < 0 {
			return badf("stockAsOfByOwner: a read time must be >= 0")
		}
	}
	return nil
}

func validateRevision(r TrackRevision) error {
	if r.Rev < 0 {
		return badf("revision.rev must be >= 0")
	}
	if r.CreatedAt < 0 {
		return badf("revision.createdAt must be >= 0")
	}
	if len(r.JobFloors) > maxTrackJobs {
		return badf("revision.jobFloors has more than %d jobs", maxTrackJobs)
	}
	for _, k := range sortedMapKeys(r.JobFloors) {
		if !validJobKey(k) {
			return badf("revision.jobFloors: a key is not a job key <typeId>:<activity>:<ordinal>")
		}
		if r.JobFloors[k] < 0 {
			return badf("revision.jobFloors: a floor must be >= 0")
		}
	}
	if len(r.TakenFacts) > maxTrackFacts {
		return badf("revision.takenFacts has more than %d entries", maxTrackFacts)
	}
	for _, id := range r.TakenFacts {
		if id == "" || len(id) > maxFactString {
			return badf("revision.takenFacts: an id must be 1..%d bytes", maxFactString)
		}
	}
	if r.Basis == nil {
		return nil
	}
	b := r.Basis
	if len(b.Claims) > maxTrackClaims {
		return badf("revision.basis.claims has more than %d lines", maxTrackClaims)
	}
	type pt struct {
		place int64
		typ   int32
	}
	seen := make(map[pt]int, len(b.Claims))
	for i, c := range b.Claims {
		if c.Quantity < 0 || c.Quantity > maxDemand {
			return badf("revision.basis.claims[%d].quantity out of range 0..%d", i, int64(maxDemand))
		}
		if j, dup := seen[pt{c.Place, c.TypeID}]; dup {
			return badf("revision.basis.claims[%d] repeats the place and type of claims[%d]", i, j)
		}
		seen[pt{c.Place, c.TypeID}] = i
	}
	if len(b.Carried) > maxTrackJobs {
		return badf("revision.basis.carried has more than %d jobs", maxTrackJobs)
	}
	for _, k := range sortedMapKeys(b.Carried) {
		if !validJobKey(k) {
			return badf("revision.basis.carried: a key is not a job key <typeId>:<activity>:<ordinal>")
		}
		if n := b.Carried[k]; n < 0 || n > maxDemand {
			return badf("revision.basis.carried: units out of range 0..%d", int64(maxDemand))
		}
	}
	if err := validateFrozen(b.Frozen); err != nil {
		// The message names the frozen field; put it under the basis.
		return badf("revision.basis.%s", strings.TrimPrefix(err.Error(), ErrBadInput.Error()+": "))
	}
	return nil
}

// validJobKey is a canonical job key with an ordinal in 1..maxWIPOrdinal, as
// validateSnap asks of a WIP key.
func validJobKey(s string) bool {
	_, _, ord, ok := wipKey(s)
	return ok && ord >= 1 && ord <= maxWIPOrdinal
}

func validateFacts(fs []TrackFact) error {
	if len(fs) > maxTrackFacts {
		return badf("facts has more than %d entries", maxTrackFacts)
	}
	ids := make(map[string]int, len(fs))
	for i, f := range fs {
		if f.ID == "" {
			return badf("facts[%d].id is empty", i)
		}
		for _, v := range []string{f.ID, f.NodeKey, f.Step, f.Ref, f.Note} {
			if len(v) > maxFactString {
				return badf("facts[%d]: id, nodeKey, step, ref and note are at most %d bytes each", i, maxFactString)
			}
		}
		if j, dup := ids[f.ID]; dup {
			return badf("facts[%d].id repeats facts[%d].id", i, j)
		}
		ids[f.ID] = i
		if !trackFactKinds[f.Kind] {
			return badf("facts[%d].kind is not a known fact kind", i)
		}
		if f.At < 0 {
			return badf("facts[%d].at must be >= 0", i)
		}
		if f.Quantity != nil && (*f.Quantity < 0 || *f.Quantity > maxDemand) {
			return badf("facts[%d].quantity out of range 0..%d", i, int64(maxDemand))
		}
		if f.ESIJobID < 0 {
			return badf("facts[%d].esiJobId must be >= 0", i)
		}
		if f.JobKey != "" && !validJobKey(f.JobKey) {
			return badf("facts[%d].jobKey is not a job key <typeId>:<activity>:<ordinal>", i)
		}
	}
	return nil
}

func validateTrackJobs(js []TrackJob) error {
	if len(js) > maxTrackJobs {
		return badf("jobs has more than %d rows", maxTrackJobs)
	}
	ids := make(map[int64]int, len(js))
	for i, j := range js {
		if j.JobID < 0 {
			return badf("jobs[%d].jobId must be >= 0", i)
		}
		if k, dup := ids[j.JobID]; dup {
			return badf("jobs[%d].jobId repeats jobs[%d].jobId", i, k)
		}
		ids[j.JobID] = i
		for _, f := range []struct {
			name string
			v    *int64
		}{
			{"runs", j.Runs}, {"licensedRuns", j.LicensedRuns}, {"successfulRuns", j.SuccessfulRuns},
			{"startAt", j.StartAt}, {"endAt", j.EndAt}, {"completedAt", j.CompletedAt},
			{"facilityId", j.FacilityID}, {"placeId", j.PlaceID}, {"me", j.ME},
		} {
			if f.v != nil && *f.v < 0 {
				return badf("jobs[%d].%s must be >= 0", i, f.name)
			}
		}
		if j.InstallerID < 0 {
			return badf("jobs[%d].installerId must be >= 0", i)
		}
	}
	return nil
}

// TrackInput is one Track call. Times ending in At and Now are Unix
// milliseconds, like ESI and the Assets rows (M3).
type TrackInput struct {
	Input PlanInput `json:"input"` // the revision's input, as stored
	// Snapshots is live: the free stock after the plugin's reservation step
	// (10.4), blueprints, prices, indices, skills and slots. WIP is not read
	// (track_wip_ignored).
	Snapshots Snapshots     `json:"snapshots"`
	Revision  TrackRevision `json:"revision"`
	Facts     []TrackFact   `json:"facts,omitempty"`
	Jobs      []TrackJob    `json:"jobs,omitempty"` // assets.industry.jobs rows (M3), any order
	Now       int64         `json:"now"`
	// StockAsOf is when the stock was read. An event (a job start or
	// delivery, a done haul side) counts against the read when it came
	// after it, or when its place is known but not a stock place (an
	// unread place: the read cannot hold it). 0 = no read: every event
	// counts, and a done buy's units sit at place 0, which any placed
	// consumer may draw from (track_net.go); an empty StockPlaces is no
	// read too. A caller that sends stock must send its read time: 0 with
	// a non-empty snapshots.stock counts every event on top of that stock
	// (accepted, not rejected, as in 2.2.0). With StockAsOfByOwner, this is
	// the oldest owner read (the meaning of assets.stock 1.0.0 asOf), and
	// buys and hauls, which have no owner, are judged against it.
	StockAsOf int64 `json:"stockAsOf"`
	// StockAsOfByOwner maps a row's ownerKey to when that owner's stock was
	// read (since 2.3.0): the events of a row whose owner is a key are
	// judged against that time instead of StockAsOf, and a value of 0 is no
	// read for that owner. Buys, hauls, carried keys with no row and owners
	// not in the map use StockAsOf. Facts carry no owner.
	StockAsOfByOwner map[string]int64 `json:"stockAsOfByOwner,omitempty"`
	JobsAsOf         int64            `json:"jobsAsOf"` // carried into the result
	// Places maps a facility or structure id to where it is (C2).
	Places map[int64]TrackPlace `json:"places,omitempty"`
	// LinkedElsewhere are the ESI job ids other projects linked.
	LinkedElsewhere []int64 `json:"linkedElsewhere,omitempty"`
	// ReservedElsewhere maps place -> type -> units other projects reserved
	// (10.4); read only for a blocked reason.
	ReservedElsewhere map[int64]map[int32]int64 `json:"reservedElsewhere,omitempty"`
	Options           TrackOptions              `json:"options"`
}

// TrackRevision is the stored revision's frame. CreatedAt (ms) is the
// matching floor of every job JobFloors does not name. Basis nil is a
// revision written before 2.1.0.
type TrackRevision struct {
	Rev       int64       `json:"rev"`
	CreatedAt int64       `json:"createdAt"`
	Basis     *TrackBasis `json:"basis,omitempty"`
	// JobFloors maps a job key to its own matching floor (ms): the creation
	// time of the revision that introduced the key, which may be earlier
	// than CreatedAt. Rule 4 links a row to the job only if the row started
	// at or after the floor. A key the plan does not have is ignored.
	JobFloors map[string]int64 `json:"jobFloors,omitempty"`
	// TakenFacts (since 2.3.0, E1 review 2) lists the ids of the facts
	// whose done work the revision's plan already took in: the plugin
	// copies replanBase.facts of the Track it re-planned on. The fold skips
	// a listed fact silently (no fact_ignored, no warning), so its done
	// units are not counted again on top of the Stock that carries them;
	// a correction that targets a listed fact is skipped too, and a listed
	// correction voids nothing. An id no fact has and a repeated id are
	// allowed and harmless. A listed fact this Track does not pass on in
	// replanBase.facts (its read does not show the fact's work, E1 review
	// 3) folds again on the next revision's own step. At most
	// maxTrackFacts entries, each 1..256 bytes.
	TakenFacts []string `json:"takenFacts,omitempty"`
}

// TrackBasis is the plan data that fixed the revision's job list: the stock
// it claimed (PlanResult.StockTaken at the revision, bounded by demand, C12),
// the units it carried (PlanResult.Carried at the revision: every key of
// the revision-time snapshots.wip, jobKey -> units taken, 0 for a key that
// gave none, so the ordinals of the new jobs are kept) and the decisions it
// took (PlanResult.Frozen of a revision planned with frozen {}, C13: the
// attempts, run caps and owned blueprints, never the skill levels). The
// plugin copies all three exactly as Plan returned them. Frozen nil replays
// the decisions from the live skills and blueprints; a Frozen the stored
// input carries is never used. Inside Frozen an absent map means "derive":
// an absent blueprints key reads the live blueprint snapshots, so the plugin
// must keep the maps on the wire as Plan returned them, empty ones included
// (an empty blueprints map means "owned nothing").
type TrackBasis struct {
	Claims  []StockClaim     `json:"claims"`
	Carried map[string]int64 `json:"carried,omitempty"`
	Frozen  *PlanFrozen      `json:"frozen,omitempty"`
}

// StockClaim is a quantity of one type at one place.
type StockClaim struct {
	TypeID   int32 `json:"typeId"`
	Place    int64 `json:"place"`
	Quantity int64 `json:"quantity"`
}

// TrackFact is the spec 7.2 fact. Step names a buy or haul step, which has no
// jobKey: "buy:<typeId>" or "haul:<typeId>:<from>:<to>". NodeKey is read only
// for a step_skipped of a whole node; Ref only by a correction (the corrected
// fact's id); Note is carried and never read.
type TrackFact struct {
	ID       string `json:"id"`
	At       int64  `json:"at"`
	Kind     string `json:"kind"` // job_linked | job_unlinked | step_done_manual | step_skipped | delivered_seen | correction
	JobKey   string `json:"jobKey,omitempty"`
	NodeKey  string `json:"nodeKey,omitempty"`
	Step     string `json:"step,omitempty"`
	Quantity *int64 `json:"quantity,omitempty"`
	ESIJobID int64  `json:"esiJobId,omitempty"`
	Ref      string `json:"ref,omitempty"`
	Note     string `json:"note,omitempty"`
}

// TrackJob is one assets.industry.jobs row (M3 as built). A nil field never
// matches automatically. Activity is the ESI activity id (ActivityFromESI).
// LicensedRuns and SuccessfulRuns exist for invention (activity 8) only.
// InstallerID and ME are optional: they are not in assets.industry 1.0.0, so
// M7 cannot fill them without an Assets change.
type TrackJob struct {
	JobID                       int64  `json:"jobId"`
	Activity                    int32  `json:"activity"`
	BlueprintTypeID             *int32 `json:"blueprintTypeId,omitempty"`
	ProductTypeID               *int32 `json:"productTypeId,omitempty"`
	Runs                        *int64 `json:"runs,omitempty"`
	LicensedRuns                *int64 `json:"licensedRuns,omitempty"`
	SuccessfulRuns              *int64 `json:"successfulRuns,omitempty"`
	Status                      string `json:"status"` // active | paused | ready | delivered | cancelled | reverted
	StartAt                     *int64 `json:"startAt,omitempty"`
	EndAt                       *int64 `json:"endAt,omitempty"`
	CompletedAt                 *int64 `json:"completedAt,omitempty"`
	FacilityID                  *int64 `json:"facilityId,omitempty"`
	PlaceID                     *int64 `json:"placeId,omitempty"` // the output location (M3)
	Holder                      string `json:"holder"`            // character | corporation
	OwnerKey                    string `json:"ownerKey"`          // read for stockAsOfByOwner
	InstalledByCountedCharacter bool   `json:"installedByCountedCharacter"`
	InstallerID                 int64  `json:"installerId,omitempty"`
	ME                          *int64 `json:"me,omitempty"`
}

// TrackPlace is where a facility is; StructureTypeID 0 is an NPC station.
type TrackPlace struct {
	SystemID        int64 `json:"systemId"`
	StructureTypeID int32 `json:"structureTypeId"`
}

// TrackOptions: OtherWIP counts unmatched running jobs in the drift plan
// (10.3 step 3), off by default.
type TrackOptions struct {
	OtherWIP bool `json:"otherWip,omitempty"`
}

// TrackResult is the derived view of one project. Every list is on the wire,
// empty when there is nothing.
type TrackResult struct {
	EngineVersion string     `json:"engineVersion"`
	Rev           int64      `json:"rev"`
	Plan          PlanResult `json:"plan"` // the basis plan; its jobs are the fixed list
	// Jobs is one state per job of the list facts and matching work on, in
	// its order: Plan.Jobs with a basis; in the fallback the jobs planned
	// before the links, so a linked job that left Plan.Jobs for
	// Plan.CoveredJobs keeps its state. State "" is a job no link and no fact
	// decided, open until the netting makes it planned, blocked or
	// materials_ready.
	Jobs       []TrackJobState `json:"jobs"`
	Steps      []TrackStep     `json:"steps"`      // buy then haul steps
	Next       []TrackNext     `json:"next"`       // the ordered list of 10.5
	Record     []TrackRecord   `json:"record"`     // facts the caller should record
	Ask        []TrackAsk      `json:"ask"`        // "Is this your job?"
	InsideJobs []TrackInside   `json:"insideJobs"` // unmatched running jobs, input estimate
	Drift      []TrackDrift    `json:"drift"`      // node-level difference to the live plan
	// ReplanBase is the stock and WIP the drift plan used, for the
	// plugin's re-plan (since 2.3.0).
	ReplanBase TrackReplanBase `json:"replanBase"`
	// ClaimsOpen are the basis claims less the inputs this project's linked
	// started jobs took (floor 0), sorted by place then type (ruling C12): the
	// stock the project still reserves. A started job's inputs stay claimed
	// while its start is after the stock read of its row's owner
	// (stockAsOfByOwner, else stockAsOf; 0 is no read, so any start after 0
	// holds), since the read still shows them; a row with no startAt releases
	// them (since 2.3.0).
	ClaimsOpen []StockClaim  `json:"claimsOpen"`
	Schedule   TrackSchedule `json:"schedule"`
	Warnings   []PlanWarning `json:"warnings"` // the basis plan's, then Track's, one sort
	StockAsOf  int64         `json:"stockAsOf"`
	JobsAsOf   int64         `json:"jobsAsOf"`
}

// TrackJobState is the state of one basis job. Action is what the user
// should do: a cancelled job restarts, or replans when a node-level
// step_skipped cancelled it (since 2.3.0); a blocked job takes its reason's
// action (producer_cancelled restart, producer_skipped and node_blocked
// replan, input_short buy, reserved_elsewhere change_priority, no_blueprint
// buy_instead).
type TrackJobState struct {
	ID       string    `json:"id"`    // PlanJob.ID
	State    string    `json:"state"` // planned | blocked | materials_ready | running | ready | delivered | cancelled
	Paused   bool      `json:"paused,omitempty"`
	ESIJobID int64     `json:"esiJobId,omitempty"`
	LinkedBy string    `json:"linkedBy,omitempty"` // fact | match
	Reason   string    `json:"reason,omitempty"`
	Action   string    `json:"action,omitempty"`
	Slack    int64     `json:"slack"` // seconds
	Critical bool      `json:"critical,omitempty"`
	Short    []PlanQty `json:"short,omitempty"` // inputs missing at the facility
	EndAt    int64     `json:"endAt,omitempty"` // ms, from the matched row
}

// TrackStep is one buy or haul step. Step is its fact key.
type TrackStep struct {
	Kind     string `json:"kind"` // buy | haul
	Step     string `json:"step"`
	TypeID   int32  `json:"typeId"`
	Quantity int64  `json:"quantity"`
	From     int64  `json:"from,omitempty"`
	To       int64  `json:"to,omitempty"`
	State    string `json:"state"`          // planned | done | skipped
	Hint     string `json:"hint,omitempty"` // looks_done | partly (buy only)
}

// TrackNext is one entry of the next-steps list. Fee is hundredths of ISK.
type TrackNext struct {
	Kind        string       `json:"kind"` // deliver | start | haul | buy | blocked
	JobIDs      []string     `json:"jobIds,omitempty"`
	Node        string       `json:"node,omitempty"`
	TypeID      int32        `json:"typeId"`
	Quantity    int64        `json:"quantity,omitempty"`
	Runs        int64        `json:"runs,omitempty"`    // per job
	Seconds     int64        `json:"seconds,omitempty"` // per job
	Fee         *int64       `json:"fee,omitempty"`     // per job
	Facility    string       `json:"facility,omitempty"`
	CharacterID int64        `json:"characterId,omitempty"`
	Member      string       `json:"member,omitempty"`
	From        int64        `json:"from,omitempty"`
	To          int64        `json:"to,omitempty"`
	MaterialsAt []StockClaim `json:"materialsAt,omitempty"`
	ESIJobIDs   []int64      `json:"esiJobIds,omitempty"`
	Reason      string       `json:"reason,omitempty"`
	Action      string       `json:"action,omitempty"`
	Critical    bool         `json:"critical,omitempty"`
	Slack       int64        `json:"slack"`
}

// TrackRecord is a fact the caller should record; the engine never invents
// one. At is Now.
type TrackRecord struct {
	Kind     string `json:"kind"` // job_linked | delivered_seen
	JobKey   string `json:"jobKey"`
	ESIJobID int64  `json:"esiJobId"`
	At       int64  `json:"at"`
}

// TrackAsk is an "Is this your job?" question; Candidates ascend.
type TrackAsk struct {
	JobKey     string  `json:"jobKey"`
	Reason     string  `json:"reason"` // several | other_runs | facility_unknown
	Candidates []int64 `json:"candidates"`
}

// TrackInside is an unmatched running job and its estimated inputs.
type TrackInside struct {
	ESIJobID int64     `json:"esiJobId"`
	Inputs   []PlanQty `json:"inputs"`
	Estimate bool      `json:"estimate"`
}

// TrackReplanBase is what the plugin re-plans on (spec C10, C19): Plan on
// the revision's input with stockPlaces set to StockPlaces, Stock as
// snapshots.stock and WIP as snapshots.wip continues where the project
// stands, with the stock the drift plan read (the stock read corrected by
// the gaps) and its WIP (each delivered unit only as far as the stock
// still holds it, each linked job scaled to its row's runs, a carried key
// delivered or cancelled in game by its row's status). Every map and the
// list are copies and on the wire ({} and [] when empty).
//
//   - StockPlaces (since 2.3.0, E1 review) is the drift plan's stock
//     places: the input's stockPlaces in their order, then every other
//     place with units in Stock in ascending id order, then 0 when Stock
//     has units with no place. Place 0 means "arrived, place unknown":
//     Plan nets it like any stock place and never hauls from it.
//   - Stock is the drift plan's snapshots.stock: at each StockPlaces place
//     the positive units the pool holds, each at most maxDemand. It
//     carries the read at the stock places, a done haul's units at its
//     destination (a place nobody read included), a delivered output at
//     its place (place 0 when it has none and was delivered after the
//     read), and a done buy's units at place 0 when the buy came after the
//     read or there was no read (a buy names no place). It does not carry
//     what a started job of the project took, a haul's units at its source
//     (drawn from the source's own units, then from place 0, since 2.3.0),
//     nor a place the gaps took below zero
//     (it reads as empty, never negative). A unit the read shows stays at
//     its read place, never also at place 0.
//   - WIP is the drift plan's snapshots.wip plus a 0-unit entry for each
//     key whose ordinal a re-plan must not reuse (C10): a cancelled linked
//     job, every basis carried key, and an unlinked job a fact marks
//     delivered or cancelled. The 0-unit entries are not in the drift plan;
//     they change no runs, only the ordinals of new jobs.
//   - Rows maps each WIP key backed by an ESI row to the row's job id: the
//     linked keys (by a fact or the matching) and, with Options.OtherWIP,
//     the keys of the unmatched running rows, which the plugin records as
//     job_linked facts so the next revision links them.
//   - Facts (since 2.3.0, E1 review 2) is the sorted ids of the facts
//     whose done work Stock counts: every step fact the fold applied (not
//     voided, ignored or taken) to a buy or haul step that ends done, a
//     superseded done or skip fact on that step included, plus each
//     revision.takenFacts id inherited (since 2.3.0, E1 review 3): a taken
//     id is inherited only when this Track's read shows its work, or its
//     destination is a place nobody read. The rule, per fact: the input
//     still has a fact with the id; it is a step fact (step_done_manual
//     or step_skipped with a buy or haul step key and no job key); and its
//     destination (place 0 for a buy, the haul's to) is not one of the
//     input's stock places (place 0 is one only when listed), or
//     stockAsOf is not 0 and the fact is at or before it (stockAsOfByOwner
//     never applies). Every other taken id is dropped, and the next
//     revision folds that fact again on its own step, the way the
//     revision that took it in judged it. The plugin copies it into the
//     next revision's takenFacts, so the next Track does not count a done
//     buy or haul twice (a partly done buy of 120 of 200 is re-planned as
//     a buy of 80; its fact would otherwise mark that step done). It is a
//     subset of the input's fact ids, so it never has more than
//     maxTrackFacts entries. Job-level facts are not listed: a job a
//     step_done_manual delivers is a WIP key here (a 0-unit guard when
//     unlinked), so the next revision has no such job and its basis
//     carries the key, on which the fact is ignored (fact_ignored), as in
//     2.2.0; no job fact can count twice. A step that ends skipped is not
//     listed: its skip carries over to the next revision's step.
//
// The plugin must pass StockPlaces as stockPlaces (the input's own list
// misses the added places, so their units would be bought again) and keep
// snapshots.blueprints to the blueprints at the input's own stock places,
// as the drift plan does: a blueprint at an added place was never read.
// Plan accepts place 0 as a stock place: it nets it in StockPlaces order,
// claims it in stockTaken (place 0) and never emits a haul line from it,
// so a unit at place 0 gives no haul step the plugin could show.
//
// Limit: no stock read shows place 0. A revision planned on a Stock with
// place 0 claims those units at place 0; its Track sees them only once a
// stock read shows them at one of its stock places (a claim at place 0
// draws from every stock place). Until then its jobs that need them are
// blocked and its own replanBase lacks them, so the plugin re-reads the
// stock before it re-plans such a revision again. On a stale read the
// states of a revision planned on replanBase miss the work of a taken
// fact replanBase.facts dropped (its own step is open) until the next
// read; the revision after it folds the fact again. A fact inherited at a
// destination nobody read can leave Stock wrong: the destination misses any
// units still there, and for a haul whose source read predates it, the
// source still shows the units hauled away. Each heals once a fresh read
// covers that place. A dropped buy whose units a job has since consumed,
// while place 0 still holds other units, counts again until a fresh read.
// Reads are assumed monotone: stockAsOf never goes backwards. The plugin
// re-plans only on a replanBase: to re-plan on a fresh read it first Tracks the
// current revision on that read and plans on that call's replanBase
// (stock, stockPlaces, wip), with its facts as takenFacts. A revision
// planned on a raw read with no takenFacts folds every fact again on its
// own steps, so a done fact closes a new step it did not do.
type TrackReplanBase struct {
	Stock       map[int64]map[int32]int64 `json:"stock"`
	StockPlaces []int64                   `json:"stockPlaces"`
	WIP         map[string]WIPEntry       `json:"wip"`
	Rows        map[string]int64          `json:"rows"`
	Facts       []string                  `json:"facts"`
}

// TrackDrift is a node whose remaining runs or choice differ in the live plan.
type TrackDrift struct {
	Node      string `json:"node"`
	BasisRuns int64  `json:"basisRuns"`
	LiveRuns  int64  `json:"liveRuns"`
	Choice    string `json:"choice,omitempty"`
}

// TrackSchedule is the live schedule: Makespan in seconds from Now and the
// critical path's job ids. FinishUnknownBy lists the ids of the blocked and
// cancelled jobs, in job order (always present, [] when empty; since 2.3.0):
// a blocked job keeps its Seconds and a cancelled one restarts with its full
// Seconds, but neither has a known start, so when the list is non-empty
// Makespan is a lower bound. A job a node-level skip cancelled is listed too
// but takes 0 s: it is not restarted (action replan; its consumers are
// blocked producer_skipped).
type TrackSchedule struct {
	Makespan        int64    `json:"makespan"`
	CriticalPath    []string `json:"criticalPath"`
	FinishUnknownBy []string `json:"finishUnknownBy"`
}

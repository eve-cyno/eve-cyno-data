package industry

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
)

// Assist proposes characters for work that has none, and pins for the
// critical path (spec 11, C17 section 3.5). Proposals are data; the engine
// never applies one: accepting a proposal appends its Pin to
// input.assistPins.
//
// The unit is the node: each node of Plan(input) with a job of a slot family
// and no character. Units are decided one at a time in critical-path order
// (the largest bottom level first), each going to the capable character whose
// pool ends it soonest (list scheduling, plan_slots.go). The result is never
// later than the best single-character schedule, where one character takes
// every unit it can do and the others keep their per-unit character (ruling
// E): when that one ends sooner it is returned instead. Plan(input with every
// proposal appended) runs the same scheduler on the same assignment, so it
// ends at FinishAll.
func Assist(d *Data, in AssistInput) (*AssistResult, error) {
	if err := validateAssistCharacters(in.Characters); err != nil {
		return nil, err
	}
	// Accepting a proposal appends its pin to input.assistPins, and Plan
	// drops an invalid list whole (assist_pins_invalid), so invalid pins
	// are a bad request here (coordinator ruling Q-B, 2026-12-05). The
	// detail names an index, never caller text.
	if _, note := decodePins(in.Input.AssistPins); note != nil {
		return nil, badf("%s", strings.TrimSuffix(note.detail, "; every pin is ignored"))
	}
	base, err := plan(d, in.Input, in.Snapshots)
	if err != nil {
		return nil, err
	}
	a := newAssister(d, in, base)
	if len(a.basePins)+len(a.units) > assistPinCap {
		return nil, badf("assistPins: %d pins and %d unassigned nodes exceed %d pins", len(a.basePins), len(a.units), assistPinCap)
	}
	return a.run()
}

// AssistInput is the input of Assist: a plan input, its snapshots and the
// characters Assist may propose.
type AssistInput struct {
	Input      PlanInput         `json:"input"`
	Snapshots  Snapshots         `json:"snapshots"`
	Characters []AssistCharacter `json:"characters"`
}

// AssistCharacter is one character Assist may propose. Its pools and skills
// are in Snapshots, keyed by CharacterID: slots (total slots per family),
// busyUntil (when each slot held by a job outside the plan frees) and skills.
type AssistCharacter struct {
	CharacterID int64  `json:"characterId"`
	Member      string `json:"member"`
}

// maxAssistCharacters bounds Characters; maxAssistMember bounds a member's
// bytes.
const (
	maxAssistCharacters = 200
	maxAssistMember     = 64
)

// assistBudget bounds the job placements of the per-unit trials (3.5 step
// 10). A fast-mode trial charges the base job count; a full-mode trial, which
// runs all of Plan, charges fullTrialCost. Past it, every unit not yet
// decided goes to its lowest-id capable character without a trial. It is a
// variable only so a test can lower it.
var assistBudget int64 = 20_000_000

// assistPinCap is the pin cap of the accepted input (maxAssistPins, which
// Plan enforces). It is a variable only so a test can lower it.
var assistPinCap = maxAssistPins

// assistFullMode makes every trial run Plan (full mode), as when a retime
// moves the job list. It is set only by a test, which checks that both modes
// give the same bytes.
var assistFullMode bool

// AssistResult is the result of Assist.
type AssistResult struct {
	EngineVersion string `json:"engineVersion"`
	PackSHA256    string `json:"packSha256"`
	// Finish is the makespan of Plan(input), where unassigned work runs on
	// unlimited slots (D2). FinishAll is the makespan of the schedule Assist
	// returns, which equals that of Plan(input with every proposal appended
	// to assistPins). FinishSingle is the makespan of the best
	// single-character schedule, SingleCharacterID its character (0 when no
	// character can do any unit). FinishAll <= FinishSingle by construction.
	// FinishChange = FinishAll - Finish; it may be above 0, because real
	// pools are slower than unlimited slots.
	Finish            int64            `json:"finish"`
	FinishAll         int64            `json:"finishAll"`
	FinishSingle      int64            `json:"finishSingle"`
	SingleCharacterID int64            `json:"singleCharacterId,omitempty"`
	FinishChange      int64            `json:"finishChange"`
	Proposals         []AssistProposal `json:"proposals"`
	Unplaced          []AssistUnplaced `json:"unplaced"`
	// Warnings are Assist's own (input checks, budget, a pack without
	// ReqSkills); the plan's warnings are Plan's to report.
	Warnings []PlanWarning `json:"warnings"`
}

// AssistProposal is one proposal: a character for a node ("assign") or a pin
// that keeps a critical-path job on its character ("pin").
type AssistProposal struct {
	Kind   string    `json:"kind"`   // "assign" (a node key) or "pin" (a job id)
	Pin    AssistPin `json:"pin"`    // accepting = appending Pin to input.assistPins
	Member string    `json:"member"` // the character's member, from Characters
	// FinishChange is the unit's end with this character minus its end with
	// the next-best capable character (3.5 step 4). It is 0 when nothing was
	// compared: a unit only one character can do (only_candidate), a unit
	// decided past the trial budget (budget_exhausted), and every pin
	// proposal. It is <= 0 when the per-unit schedule won, and may be > 0
	// when the single-character schedule won (reason single_character).
	FinishChange int64          `json:"finishChange"`
	Reasons      []AssistReason `json:"reasons"`
}

// AssistReason is one reason of a proposal or an unplaced unit: a code of
// the fixed list (C17 3.6) and its payload.
type AssistReason struct {
	Code     string  `json:"code"`
	SkillIDs []int32 `json:"skillIds,omitempty"` // ascending
	Seconds  int64   `json:"seconds,omitempty"`
}

// AssistUnplaced is a unit no character can do. It keeps no character and
// runs on unlimited slots.
type AssistUnplaced struct {
	Target string `json:"target"` // node key
	// CharacterID is, for no_skill, the character with the fewest missing
	// skills (tie: lowest id); 0 for no_pool.
	CharacterID int64          `json:"characterId,omitempty"`
	Reasons     []AssistReason `json:"reasons"`
}

// validateAssistCharacters checks Characters: 1..maxAssistCharacters
// entries, each characterId > 0 and unique, each member 1..maxAssistMember
// bytes. An error names an index, never caller text.
func validateAssistCharacters(cs []AssistCharacter) error {
	switch {
	case len(cs) == 0:
		return badf("characters: none given")
	case len(cs) > maxAssistCharacters:
		return badf("characters: more than %d entries", maxAssistCharacters)
	}
	seen := make(map[int64]int, len(cs))
	for i, c := range cs {
		if c.CharacterID <= 0 {
			return badf("characters[%d].characterId: must be > 0", i)
		}
		if j, ok := seen[c.CharacterID]; ok {
			return badf("characters[%d].characterId: repeats characters[%d]", i, j)
		}
		seen[c.CharacterID] = i
		if len(c.Member) == 0 || len(c.Member) > maxAssistMember {
			return badf("characters[%d].member: must be 1..%d bytes", i, maxAssistMember)
		}
	}
	return nil
}

// assistUnit is one unit: a node of the base plan with a job of a slot
// family and no character.
type assistUnit struct {
	key  NodeKey
	fam  string
	bp   int32 // the blueprint whose activity the node runs (ReqSkills)
	jobs []int // the node's jobs in the base job list, in job order
	bl   int64 // the largest bottom level of its jobs
	secs int64 // the base seconds of its jobs (under input.skills)
	// capable is the characters that can do it, ascending; can marks them.
	capable []int64
	can     map[int64]assistCap
}

// assistCap is what a character brings to a unit (3.5 step 3).
type assistCap struct {
	skills, pool                bool
	skillsUnknown, slotsUnknown bool
	met, miss                   []int32 // ascending skill ids of the ReqSkills
}

// assister holds one Assist call.
type assister struct {
	d    *Data
	in   AssistInput
	base *planner
	// basePins is the decoded assistPins of the input (nil when absent; Assist
	// rejects an invalid list).
	basePins []AssistPin
	// jobs, char, after and ref are the base job list, each job's character
	// and startAfter (resolveChar) and reference seconds.
	jobs              []PlanJob
	char, after, ref  []int64
	units             []assistUnit
	chars             []int64 // Characters' ids, ascending
	member            map[int64]string
	secs              map[string][]int64 // job seconds per skills (fast mode)
	skillsKey         map[int64]string
	full              bool  // a retime moved the job list: every trial runs Plan
	placements        int64 // job placements of the trials so far
	warns             warnSet
	budgetWarned      bool
	singleWon         bool
	singleCharacterID int64
}

func newAssister(d *Data, in AssistInput, base *planner) *assister {
	a := &assister{d: d, in: in, base: base, basePins: base.as.pins, warns: warnSet{},
		member: make(map[int64]string, len(in.Characters)), secs: map[string][]int64{}, skillsKey: map[int64]string{}}
	for _, c := range in.Characters {
		a.chars = append(a.chars, c.CharacterID)
		a.member[c.CharacterID] = c.Member
	}
	slices.Sort(a.chars)
	a.jobs = base.res.Jobs
	n := len(a.jobs)
	a.char, a.after, a.ref = make([]int64, n), make([]int64, n), make([]int64, n)
	for i := range a.jobs {
		a.char[i], _, a.after[i] = base.resolveChar(&a.jobs[i])
		a.ref[i] = a.jobs[i].Seconds
		if v, ok := base.as.refSecs[a.jobs[i].ID]; ok {
			a.ref[i] = v
		}
	}
	a.findUnits()
	return a
}

// findUnits lists the units in critical-path order (3.5 step 2): the largest
// job bottom level first, then the node key as numbers.
func (a *assister) findUnits() {
	gnodes := make(map[NodeKey]GraphNode, len(a.base.g.Nodes))
	for _, gn := range a.base.g.Nodes {
		gnodes[gn.Key()] = gn
	}
	prod := producerJobs(a.jobs)
	bl := bottomLevels(a.jobs, a.ref)
	for _, n := range a.base.res.Nodes {
		fam := slotFamily(int8(n.Key.Activity))
		if fam == "" {
			continue
		}
		u := assistUnit{key: n.Key, fam: fam, jobs: prod[nodeText(n.Key)]}
		open := false
		for _, j := range u.jobs {
			open = open || a.char[j] == 0
			u.bl = max64(u.bl, bl[j])
			u.secs = satAdd(u.secs, a.jobs[j].Seconds)
		}
		if !open {
			continue
		}
		if gn, ok := gnodes[n.Key]; ok {
			u.bp = nodeBlueprint(gn)
		} else {
			u.bp = n.TypeID // a research node runs its own blueprint
		}
		a.units = append(a.units, u)
	}
	sort.SliceStable(a.units, func(i, j int) bool {
		x, y := a.units[i], a.units[j]
		if x.bl != y.bl {
			return x.bl > y.bl
		}
		if x.key.Type != y.key.Type {
			return x.key.Type < y.key.Type
		}
		return x.key.Activity < y.key.Activity
	})
	for i := range a.units {
		u := &a.units[i]
		u.can = map[int64]assistCap{}
		for _, c := range a.chars {
			cp := a.capOf(u, c)
			u.can[c] = cp
			if cp.skills && cp.pool {
				u.capable = append(u.capable, c)
			}
		}
	}
}

// capOf is what character c brings to unit u (3.5 step 3): the skills when
// its snapshot skills meet each ReqSkill of the node's activity (no entry or
// an invalid one counts as met, skills_unknown; a pack with no ReqSkills
// meets every one), and a pool when it has slots of the node's family (no
// slots entry is one slot, slots_unknown).
func (a *assister) capOf(u *assistUnit, c int64) assistCap {
	var cp assistCap
	if sc, ok := a.in.Snapshots.Slots[c]; ok {
		cp.pool = sc.of(u.fam) > 0
	} else {
		cp.pool, cp.slotsUnknown = true, true
	}
	if !a.d.hasReqSkills() {
		cp.skills = true
		return cp
	}
	sk, ok := a.in.Snapshots.Skills[c]
	if !ok || !validSnapSkills(sk) {
		cp.skills, cp.skillsUnknown = true, true
		return cp
	}
	need := map[int32]int64{}
	for _, rs := range a.d.reqSkills(u.bp, u.key.Activity) {
		need[rs.Type] = max64(need[rs.Type], int64(rs.Level))
	}
	for _, id := range sortedMapKeys(need) {
		if trainedLevel(sk, id) >= need[id] {
			cp.met = append(cp.met, id)
		} else {
			cp.miss = append(cp.miss, id)
		}
	}
	cp.skills = len(cp.miss) == 0
	return cp
}

// assistSched is one schedule of the plan under an assignment.
type assistSched struct {
	jobs        []PlanJob
	char, after []int64
	floor       []int64 // the WIP floor per job, or nil
	start, end  []int64
	critical    []int // job indexes
	makespan    int64
	unitJobs    [][]int
	uEnd, uSecs []int64 // per unit: the last end and the seconds of its jobs
	uWait       []int64 // per unit: the time its jobs waited for a slot
}

// pinsWith is the base pins plus a node pin for each assigned unit, in unit
// order.
func (a *assister) pinsWith(assign []int64) json.RawMessage {
	pins := append([]AssistPin(nil), a.basePins...)
	for u, c := range assign {
		if c != 0 {
			pins = append(pins, AssistPin{Target: nodeText(a.units[u].key), CharacterID: c})
		}
	}
	b, err := json.Marshal(pins)
	if err != nil {
		panic(err) // a pin list always marshals
	}
	return b
}

// retime fills the job seconds of each distinct valid skills entry of a
// capable character: Plan with every unit pinned to it. When a retime moves
// anything but the units' seconds (the job list, the WIP floor), every trial
// runs Plan instead (full mode).
func (a *assister) retime() error {
	if assistFullMode {
		a.full = true
		return nil
	}
	for _, c := range a.chars {
		sk, ok := a.in.Snapshots.Skills[c]
		if !ok || !validSnapSkills(sk) || !a.capableAny(c) {
			continue
		}
		kb, err := json.Marshal(sk)
		if err != nil {
			return fmt.Errorf("industry: assist: skills: %w", err)
		}
		key := string(kb)
		a.skillsKey[c] = key
		if _, ok := a.secs[key]; ok {
			continue
		}
		all := make([]int64, len(a.units))
		for u := range all {
			all[u] = c
		}
		in := a.in.Input
		in.AssistPins = a.pinsWith(all)
		q, err := plan(a.d, in, a.in.Snapshots)
		if err != nil {
			return fmt.Errorf("industry: assist: retime: %w", err)
		}
		if !a.sameJobs(q) {
			a.full = true
			return nil
		}
		sec := make([]int64, len(a.jobs))
		for j := range sec {
			sec[j] = q.res.Jobs[j].Seconds
		}
		a.secs[key] = sec
	}
	return nil
}

// sameJobs says whether a retimed plan keeps the base job list, floor and
// seconds outside the units.
func (a *assister) sameJobs(q *planner) bool {
	if len(q.res.Jobs) != len(a.jobs) || q.wipReady != a.base.wipReady || !slices.Equal(q.ready, a.base.ready) {
		return false
	}
	inUnit := make([]bool, len(a.jobs))
	for _, u := range a.units {
		for _, j := range u.jobs {
			inUnit[j] = true
		}
	}
	for j := range a.jobs {
		x, y := &a.jobs[j], &q.res.Jobs[j]
		if x.ID != y.ID || x.Runs != y.Runs || x.Activity != y.Activity || !slices.Equal(x.Needs, y.Needs) {
			return false
		}
		// Defensive: no input reaches this today. A job's seconds read only
		// its own node's skills (planner.skillsFor via nodeChar), and a
		// retime adds node pins only to unit nodes, so a job outside the
		// units keeps its base seconds; dropping this check survives every
		// test (mutation run of 2026-12-05). It guards a future seconds rule
		// that reads another node's character.
		if !inUnit[j] && x.Seconds != y.Seconds {
			return false
		}
	}
	return true
}

// capableAny says whether c can do at least one unit.
func (a *assister) capableAny(c int64) bool {
	for _, u := range a.units {
		if _, ok := slices.BinarySearch(u.capable, c); ok {
			return true
		}
	}
	return false
}

// canDo says whether c can do unit u.
func (a *assister) canDo(u int, c int64) bool {
	_, ok := slices.BinarySearch(a.units[u].capable, c)
	return ok
}

// eval schedules the plan under an assignment (a character per unit, 0 for
// none): the base job list with each assigned unit's jobs on its character
// and timed with its skills, by the Plan scheduler (runSlots). In full mode
// it runs Plan. With no unit assigned it is the base plan.
func (a *assister) eval(assign []int64) (*assistSched, error) {
	if !slices.ContainsFunc(assign, func(c int64) bool { return c != 0 }) {
		return a.stats(a.schedOf(a.base)), nil
	}
	if a.full {
		in := a.in.Input
		in.AssistPins = a.pinsWith(assign)
		q, err := plan(a.d, in, a.in.Snapshots)
		if err != nil {
			return nil, fmt.Errorf("industry: assist: trial: %w", err)
		}
		a.placements += fullTrialCost(q)
		return a.stats(a.schedOf(q)), nil
	}
	a.placements += int64(len(a.jobs))
	jobs := slices.Clone(a.jobs)
	char := slices.Clone(a.char)
	for u, c := range assign {
		if c == 0 {
			continue
		}
		sec := a.secs[a.skillsKey[c]]
		for _, j := range a.units[u].jobs {
			if sec != nil {
				jobs[j].Seconds = sec[j]
			}
			if a.char[j] == 0 {
				char[j] = c
			}
		}
	}
	pools := map[poolKey]*pool{}
	for i := range jobs {
		fam := slotFamily(jobs[i].Activity)
		if char[i] <= 0 || jobs[i].Seconds <= 0 || fam == "" {
			continue
		}
		k := poolKey{char[i], fam}
		if _, ok := pools[k]; ok {
			continue
		}
		if size, free, _ := poolInit(&a.in.Snapshots, k.char, k.fam); size > 0 {
			pools[k] = newPool(free)
		} else {
			pools[k] = nil
		}
	}
	for k, p := range pools {
		if p == nil {
			delete(pools, k)
		}
	}
	s := runSlots(jobs, a.ref, a.base.ready, a.after, char, pools)
	r := &assistSched{jobs: jobs, char: char, after: a.after, floor: a.base.ready,
		start: s.start, end: s.end, critical: s.critical, makespan: max64(s.makespan, a.base.wipReady)}
	r.unitJobs = make([][]int, len(a.units))
	for u := range a.units {
		r.unitJobs[u] = a.units[u].jobs
	}
	return a.stats(r), nil
}

// fullTrialCost is the budget charge of one full-mode trial: the trial plan's
// jobs times its graph nodes (at least 1 each). A full trial runs all of Plan
// (graph, decisions, netting, splits, links and the schedule), not only the
// scheduler a fast trial charges by its job count. On the Avatar with
// ThirtyDays and 200 characters a full trial takes about 16 times a fast one
// natively; this charge is stricter than that ratio, so the budget bounds a
// full-mode run well below a fast-mode one. It reads no clock, so the budget
// stays deterministic.
func fullTrialCost(q *planner) int64 {
	return max64(int64(len(q.res.Jobs)), 1) * max64(int64(len(q.g.Nodes)), 1)
}

// schedOf is the schedule a planner placed.
func (a *assister) schedOf(q *planner) *assistSched {
	jobs := q.res.Jobs
	n := len(jobs)
	r := &assistSched{jobs: jobs, char: make([]int64, n), after: make([]int64, n), floor: q.ready,
		start: make([]int64, n), end: make([]int64, n), makespan: q.res.Makespan}
	at := make(map[string]int, n)
	for i := range jobs {
		r.char[i], _, r.after[i] = q.resolveChar(&jobs[i])
		r.start[i], r.end[i] = jobs[i].Start, jobs[i].End
		at[jobs[i].ID] = i
	}
	for _, id := range q.res.CriticalPath {
		r.critical = append(r.critical, at[id])
	}
	prod := producerJobs(jobs)
	r.unitJobs = make([][]int, len(a.units))
	for u := range a.units {
		r.unitJobs[u] = prod[nodeText(a.units[u].key)]
	}
	return r
}

// stats fills the per-unit end, seconds and slot wait of a schedule. A job's
// wait is its start minus its ready time: max(floor, startAfter, the latest
// end of its Need prefixes).
func (a *assister) stats(r *assistSched) *assistSched {
	prod := producerJobs(r.jobs)
	r.uEnd, r.uSecs, r.uWait = make([]int64, len(a.units)), make([]int64, len(a.units)), make([]int64, len(a.units))
	for u, js := range r.unitJobs {
		for _, j := range js {
			r.uEnd[u] = max64(r.uEnd[u], r.end[j])
			r.uSecs[u] = satAdd(r.uSecs[u], r.jobs[j].Seconds)
			if w := r.wait(prod, j); w > 0 {
				r.uWait[u] = satAdd(r.uWait[u], w)
			}
		}
	}
	return r
}

// wait is how long job j started after its ready time: max(floor,
// startAfter, the latest end of its Need prefixes), as pinConflicts reads
// it. prod is producerJobs(r.jobs).
func (r *assistSched) wait(prod map[string][]int, j int) int64 {
	ready := r.after[j]
	if r.floor != nil {
		ready = max64(ready, r.floor[j])
	}
	for _, nd := range r.jobs[j].Needs {
		for _, p := range needProducers(prod, nd) {
			ready = max64(ready, r.end[p])
		}
	}
	return r.start[j] - ready
}

// pinDelays raises assist_pin_delayed (coordinator ruling Q-A, 2026-12-05)
// on each job with a startAfter pin of the input that the chosen schedule
// starts later than its inputs and its startAfter while the base plan did
// not: the proposals took the slot the pinned job would have used, and the
// accepted plan raises a pin_slot_conflict on it. Proposals carry no
// startAfter, so only the input's pins can be delayed. 2.2.0 reserves no
// slot for a pinned start.
func (a *assister) pinDelays(chosen *assistSched) {
	base := a.schedOf(a.base)
	baseAt := make(map[string]int, len(base.jobs))
	for i := range base.jobs {
		baseAt[base.jobs[i].ID] = i
	}
	bprod, cprod := producerJobs(base.jobs), producerJobs(chosen.jobs)
	for j := range chosen.jobs {
		if chosen.after[j] <= 0 {
			continue
		}
		d := chosen.wait(cprod, j)
		if d <= 0 {
			continue
		}
		if i, ok := baseAt[chosen.jobs[j].ID]; ok && base.after[i] > 0 && base.wait(bprod, i) > 0 {
			// The base plan raised pin_slot_conflict on it too: no delay of
			// Assist's. base.after[i] > 0 mirrors pinConflicts' rule; today
			// it always holds here (a job keeps its input pin when the
			// proposals add theirs), so dropping it survives every test.
			continue
		}
		job := &chosen.jobs[j]
		a.warns.addNode("assist_pin_delayed", job.TypeID, jobNode(*job), job.ID,
			fmt.Sprintf("started %d s after its inputs and startAfter", d))
	}
}

// run is 3.5 steps 3-10.
func (a *assister) run() (*AssistResult, error) {
	res := &AssistResult{EngineVersion: EngineVersion, PackSHA256: a.base.res.PackSHA256,
		Finish: a.base.res.Makespan, Proposals: []AssistProposal{}, Unplaced: []AssistUnplaced{}}
	if !a.d.hasReqSkills() {
		a.warns.add("assist_req_skills_unavailable", 0, "",
			"the pack has no required skills (ReqSkills); every character counts as having the skills")
	}
	if err := a.retime(); err != nil {
		return nil, err
	}

	// Step 4: the per-unit pass.
	assign := make([]int64, len(a.units))
	ends := make([]map[int64]int64, len(a.units))
	budget := make([]bool, len(a.units))
	for u := range a.units {
		cs := a.units[u].capable
		if len(cs) == 0 {
			continue
		}
		if a.placements > assistBudget {
			assign[u], budget[u] = cs[0], true
			if !a.budgetWarned {
				a.budgetWarned = true
				a.warns.add("assist_budget_exhausted", 0, "",
					fmt.Sprintf("past %d job placements the remaining units go to their lowest-id capable character without a trial", assistBudget))
			}
			continue
		}
		if len(cs) == 1 {
			assign[u] = cs[0]
			continue
		}
		ends[u] = make(map[int64]int64, len(cs))
		var best [4]int64
		for i, c := range cs {
			assign[u] = c
			r, err := a.eval(assign)
			if err != nil {
				return nil, err
			}
			ends[u][c] = r.uEnd[u]
			sc := [4]int64{r.uEnd[u], r.makespan, r.uSecs[u], c}
			if i == 0 || slices.Compare(sc[:], best[:]) < 0 {
				best = sc
			}
		}
		assign[u] = best[3]
	}
	perUnit, err := a.eval(assign)
	if err != nil {
		return nil, err
	}

	// Steps 5-6: the single-character baselines, and the choice.
	chosen, chosenAssign := perUnit, assign
	res.FinishSingle = perUnit.makespan
	var single *assistSched
	var singleAssign []int64
	for _, c := range a.chars {
		if !a.capableAny(c) {
			continue
		}
		ac := slices.Clone(assign)
		for u := range ac {
			if a.canDo(u, c) {
				ac[u] = c
			}
		}
		r, err := a.eval(ac)
		if err != nil {
			return nil, err
		}
		if single == nil || r.makespan < res.FinishSingle {
			single, singleAssign, res.FinishSingle, a.singleCharacterID = r, ac, r.makespan, c
		}
	}
	res.SingleCharacterID = a.singleCharacterID
	if single != nil && perUnit.makespan > res.FinishSingle {
		chosen, chosenAssign, a.singleWon = single, singleAssign, true
	}
	res.FinishAll = chosen.makespan
	res.FinishChange = res.FinishAll - res.Finish
	a.pinDelays(chosen)

	// Step 7: assign proposals and unplaced units, in unit order.
	for u := range a.units {
		unit := &a.units[u]
		c := chosenAssign[u]
		if c == 0 {
			res.Unplaced = append(res.Unplaced, a.unplaced(unit))
			continue
		}
		fromSingle := a.singleWon && c == a.singleCharacterID && a.canDo(u, c)
		var other int64
		hasOther := false
		for _, oc := range sortedMapKeys(ends[u]) {
			if oc == c {
				continue
			}
			if e := ends[u][oc]; !hasOther || e < other {
				other, hasOther = e, true
			}
		}
		p := AssistProposal{Kind: "assign", Pin: AssistPin{Target: nodeText(unit.key), CharacterID: c},
			Member: a.member[c], Reasons: []AssistReason{}}
		if hasOther {
			p.FinishChange = chosen.uEnd[u] - other
		}
		cp := unit.can[c]
		if !fromSingle && !budget[u] && hasOther {
			p.Reasons = append(p.Reasons, AssistReason{Code: "earliest_finish", Seconds: max64(other-ends[u][c], 0)})
		}
		if len(unit.capable) == 1 {
			p.Reasons = append(p.Reasons, AssistReason{Code: "only_candidate"})
		}
		if fromSingle {
			p.Reasons = append(p.Reasons, AssistReason{Code: "single_character"})
		}
		if !fromSingle && budget[u] {
			p.Reasons = append(p.Reasons, AssistReason{Code: "budget_exhausted"})
		}
		p.Reasons = append(p.Reasons, AssistReason{Code: "free_slots", Seconds: chosen.uWait[u]})
		if a.d.hasReqSkills() && !cp.skillsUnknown && len(cp.met) > 0 {
			p.Reasons = append(p.Reasons, AssistReason{Code: "has_skills", SkillIDs: cp.met})
		}
		if cp.skillsUnknown {
			p.Reasons = append(p.Reasons, AssistReason{Code: "skills_unknown"})
		}
		if cp.slotsUnknown {
			p.Reasons = append(p.Reasons, AssistReason{Code: "slots_unknown"})
		}
		if d := unit.secs - chosen.uSecs[u]; d > 0 {
			p.Reasons = append(p.Reasons, AssistReason{Code: "shortens_node", Seconds: d})
		}
		res.Proposals = append(res.Proposals, p)
	}

	// Step 8: pin proposals along the chosen critical path, within the pin
	// cap of the accepted input; the pins past it are cut and counted
	// (assist_pins_capped).
	room := assistPinCap - len(a.basePins) - len(res.Proposals)
	cut := 0
	for _, j := range chosen.critical {
		job := &chosen.jobs[j]
		c := chosen.char[j]
		if c == 0 || chosen.after[j] > 0 {
			continue // no character, or a pinned start a job pin would drop
		}
		if _, ok := a.base.as.pinAt[job.ID]; ok {
			continue
		}
		if room <= 0 {
			cut++
			continue
		}
		m, ok := a.member[c]
		if !ok {
			m = job.Member
		}
		res.Proposals = append(res.Proposals, AssistProposal{Kind: "pin",
			Pin: AssistPin{Target: job.ID, CharacterID: c}, Member: m,
			Reasons: []AssistReason{{Code: "critical_path"}}})
		room--
	}
	if cut > 0 {
		a.warns.add("assist_pins_capped", 0, "",
			fmt.Sprintf("pin proposals dropped at the %d-pin cap of assistPins: %d", assistPinCap, cut))
	}
	res.Warnings = a.warns.sorted()
	return res, nil
}

// unplaced is the entry of a unit no character can do (3.5 step 3): no_skill
// when no character with a pool has the skills, no_pool when some character
// has the skills but none of those has a pool; no_skill first.
func (a *assister) unplaced(u *assistUnit) AssistUnplaced {
	var skilled, pooled []int64
	for _, c := range a.chars {
		cp := u.can[c]
		if cp.skills {
			skilled = append(skilled, c)
		}
		if cp.pool {
			pooled = append(pooled, c)
		}
	}
	out := AssistUnplaced{Target: nodeText(u.key), Reasons: []AssistReason{}}
	if len(pooled) > 0 || len(skilled) == 0 {
		from := pooled
		if len(from) == 0 {
			from = a.chars
		}
		var best int64
		for _, c := range from {
			if best == 0 || len(u.can[c].miss) < len(u.can[best].miss) {
				best = c
			}
		}
		out.CharacterID = best
		out.Reasons = append(out.Reasons, AssistReason{Code: "no_skill", SkillIDs: u.can[best].miss})
	}
	if len(skilled) > 0 || len(pooled) == 0 {
		out.Reasons = append(out.Reasons, AssistReason{Code: "no_pool"})
	}
	return out
}

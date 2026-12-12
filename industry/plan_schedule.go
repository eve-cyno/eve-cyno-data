package industry

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// The schedule pass (spec section 8, M1 part): every job starts as soon as the
// jobs it waits for have ended, on unlimited slots. There is no assignment and
// no character slot in M1; a slots snapshot is only compared with the peak
// load (slots_short, info).
//
// Rules, all deterministic:
//   - a game job starts only when all its inputs are in the hangar, so a Need
//     waits for every producer job of its prefix, jobs 0..Through of the
//     node, not only job Through (a remainder job split last can end before
//     the full jobs ahead of it). start of a job = the largest END over the
//     prefix jobs of all its Needs, and no earlier than the ReadyAt of the WIP
//     units it takes (WIPEntry); a job with neither starts at 0 (the plan has
//     no start time of its own). end = start + Seconds. Track's live schedule
//     uses the same rule (needProducers).
//   - the makespan is the largest end, and no earlier than the latest
//     ReadyAt of the WIP units the plan takes (a target or a job).
//   - the critical path ends at the job with the largest end and walks back
//     through the prefix job (of any of its Needs) that ends exactly at the
//     job's start. A tie, at the last job and at each step back, goes to the
//     lowest job key: type id, then activity, then ordinal, each compared as a
//     number.
//   - the slot load of a family is a step function: one point (Time, Running)
//     where the number of running jobs changes. Starts and ends at one instant
//     are applied together, so a job that ends as another starts leaves no
//     point; a job of zero seconds never runs.
//
// Consumers are fed in top-down graph order (see Need), so with limited slots a
// deeper feeder can lengthen the schedule; on unlimited slots it cannot.

// The slot families of a job's activity; a job of another activity (a
// planetary schematic) holds no slot.
const (
	SlotManufacturing = "manufacturing"
	SlotScience       = "science"
	SlotReactions     = "reactions"
)

// slotFamilies lists the families in the order warnings are made.
var slotFamilies = []string{SlotManufacturing, SlotReactions, SlotScience}

// slotFamily is the slot family of an industry activity, or "" for none.
func slotFamily(activity int8) string {
	if a, ok := ActivityFromESI(int32(activity)); ok {
		activity = a
	}
	switch activity {
	case 1:
		return SlotManufacturing
	case 3, 4, 5, 8:
		return SlotScience
	case 11:
		return SlotReactions
	}
	return ""
}

// SlotPoint is one step of a slot load: from Time on, Running jobs run.
type SlotPoint struct {
	Time    int64 `json:"time"`
	Running int64 `json:"running"`
}

// SlotCount is the job slots of one character per family (a snapshot).
type SlotCount struct {
	Manufacturing int64 `json:"manufacturing"`
	Science       int64 `json:"science"`
	Reactions     int64 `json:"reactions"`
}

// maxSlotCount bounds one character's slots per family; the game allows 11.
const maxSlotCount = 1000

// schedule is the result of the schedule pass over a list of jobs.
type schedule struct {
	start, end []int64
	overflow   []int // jobs whose start + seconds does not fit int64 (end saturated)
	makespan   int64
	critical   []int // job indexes, first job first
	// slotPred is, by job, the job whose end freed the slot it took, or -1;
	// nil when no job took a slot another job had freed.
	slotPred []int
}

// jobKeyLess orders two jobs by type id, activity and ordinal (numbers), then
// by id text.
func jobKeyLess(a, b *PlanJob) bool {
	if a.TypeID != b.TypeID {
		return a.TypeID < b.TypeID
	}
	if a.Activity != b.Activity {
		return a.Activity < b.Activity
	}
	oa, ob := ordinalOf(a.ID), ordinalOf(b.ID)
	if oa != ob {
		return oa < ob
	}
	return a.ID < b.ID
}

// ordinalOf is the number after the last colon of a job id, or 0.
func ordinalOf(id string) int64 {
	i := strings.LastIndexByte(id, ':')
	if i < 0 {
		return 0
	}
	n, err := strconv.ParseInt(id[i+1:], 10, 64)
	if err != nil {
		return 0
	}
	return n
}

// producerJobs groups the jobs by node key text (the job id without its
// ordinal), in job order: a Need's Through indexes the list of its node.
func producerJobs(jobs []PlanJob) map[string][]int {
	m := make(map[string][]int)
	for i := range jobs {
		id := jobs[i].ID
		if k := strings.LastIndexByte(id, ':'); k >= 0 {
			m[id[:k]] = append(m[id[:k]], i)
		}
	}
	return m
}

// needProducers is the producer jobs a Need waits for: jobs 0..Through of its
// node, in job order. It is nil for a Need the plan does not carry (no such
// node, or a Through past its jobs).
func needProducers(prod map[string][]int, nd Need) []int {
	l := prod[nd.Node]
	if nd.Through < 0 || nd.Through >= len(l) {
		return nil
	}
	return l[:nd.Through+1]
}

// runSchedule schedules the jobs on unlimited slots. floor, when not nil,
// is the earliest start of each job.
func runSchedule(jobs []PlanJob, floor []int64) schedule {
	n := len(jobs)
	s := schedule{start: make([]int64, n), end: make([]int64, n)}
	prod := producerJobs(jobs)
	const (
		todo = iota
		busy
		done
	)
	state := make([]uint8, n)
	var visit func(i int)
	visit = func(i int) {
		state[i] = busy
		var st int64
		if floor != nil {
			st = floor[i]
		}
		for _, nd := range jobs[i].Needs {
			for _, p := range needProducers(prod, nd) {
				if state[p] == busy { // a cycle cannot occur in a plan; ignore it
					continue
				}
				if state[p] == todo {
					visit(p)
				}
				if s.end[p] > st {
					st = s.end[p]
				}
			}
		}
		s.start[i] = st
		e, ok := addChecked(st, jobs[i].Seconds)
		if !ok {
			e = math.MaxInt64
			s.overflow = append(s.overflow, i)
		}
		s.end[i] = e
		state[i] = done
	}
	for i := range jobs {
		if state[i] == todo {
			visit(i)
		}
	}
	sort.Ints(s.overflow)
	last := -1
	for i := range jobs {
		if last < 0 || s.end[i] > s.end[last] || (s.end[i] == s.end[last] && jobKeyLess(&jobs[i], &jobs[last])) {
			last = i
		}
	}
	if last < 0 {
		return s
	}
	s.makespan = s.end[last]
	for i := last; i >= 0; {
		s.critical = append(s.critical, i)
		next := -1
		for _, nd := range jobs[i].Needs {
			for _, p := range needProducers(prod, nd) {
				if s.end[p] != s.start[i] {
					continue
				}
				if next < 0 || jobKeyLess(&jobs[p], &jobs[next]) {
					next = p
				}
			}
		}
		i = next
	}
	for a, b := 0, len(s.critical)-1; a < b; a, b = a+1, b-1 {
		s.critical[a], s.critical[b] = s.critical[b], s.critical[a]
	}
	return s
}

// slotLoadOf builds the step points and the peak of every family that has a
// running job.
func slotLoadOf(jobs []PlanJob, s schedule) (load map[string][]SlotPoint, peak map[string]int64) {
	load = map[string][]SlotPoint{}
	peak = map[string]int64{}
	deltas := map[string]map[int64]int64{}
	for i := range jobs {
		fam := slotFamily(jobs[i].Activity)
		if fam == "" || s.end[i] <= s.start[i] {
			continue
		}
		d := deltas[fam]
		if d == nil {
			d = map[int64]int64{}
			deltas[fam] = d
		}
		d[s.start[i]]++
		d[s.end[i]]--
	}
	for fam, d := range deltas {
		times := make([]int64, 0, len(d))
		for t := range d {
			times = append(times, t)
		}
		sort.Slice(times, func(a, b int) bool { return times[a] < times[b] })
		var run int64
		pts := []SlotPoint{}
		for _, t := range times {
			before := run
			run += d[t]
			if run == before {
				continue
			}
			pts = append(pts, SlotPoint{Time: t, Running: run})
			if run > peak[fam] {
				peak[fam] = run
			}
		}
		load[fam] = pts
	}
	return load, peak
}

// slotCapacity sums the snapshot's slots per family over its characters, and
// reports whether the snapshot lists any.
func slotCapacity(slots map[int64]SlotCount) (map[string]int64, bool) {
	if len(slots) == 0 {
		return nil, false
	}
	c := map[string]int64{}
	for _, id := range sortedMapKeys(slots) {
		sc := slots[id]
		c[SlotManufacturing] += sc.Manufacturing
		c[SlotScience] += sc.Science
		c[SlotReactions] += sc.Reactions
	}
	return c, true
}

// schedule runs the schedule pass: start and end of every job, the plan's
// makespan and critical path, the slot load, and slots_short when the slots
// snapshot holds fewer slots than the peak load of a family.
func (p *planner) schedule() {
	res := p.res
	char := make([]int64, len(res.Jobs))
	startAfter := make([]int64, len(res.Jobs))
	slotted := false
	for i := range res.Jobs {
		cid, member, after := p.resolveChar(&res.Jobs[i])
		res.Jobs[i].CharacterID, res.Jobs[i].Member = cid, member
		char[i], startAfter[i] = cid, after
		if cid > 0 || after > 0 {
			slotted = true
		}
	}
	var s schedule
	if slotted {
		s = p.scheduleSlots(char, startAfter)
	} else {
		s = runSchedule(res.Jobs, p.ready)
	}
	for i := range res.Jobs {
		res.Jobs[i].Start, res.Jobs[i].End = s.start[i], s.end[i]
	}
	p.pinConflicts(s, startAfter)
	for _, i := range s.overflow {
		j := res.Jobs[i]
		p.warns.addNode("int64_overflow", j.TypeID, jobNode(j), j.ID, "the job's start and seconds leave int64; its end is not exact")
		res.Totals.Incomplete = true
	}
	// WIP units that a target takes directly, with no job waiting for them,
	// still end the plan no earlier than when they are there.
	res.Makespan = max64(s.makespan, p.wipReady)
	res.CriticalPath = make([]string, 0, len(s.critical))
	for _, i := range s.critical {
		res.CriticalPath = append(res.CriticalPath, res.Jobs[i].ID)
	}
	res.SlotLoad, res.SlotPeak = slotLoadOf(res.Jobs, s)
	if capacity, ok := slotCapacity(p.snap.Slots); ok {
		for _, fam := range slotFamilies {
			if peak := res.SlotPeak[fam]; peak > capacity[fam] {
				p.warns.add("slots_short", 0, "", fmt.Sprintf("%s: peak %d running jobs, %d slots in the snapshot",
					fam, peak, capacity[fam]))
			}
		}
	}
}

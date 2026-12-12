package industry

import (
	"container/heap"
	"fmt"
	"math"
	"sort"
)

// The per-character schedule (spec 11, C17 section 3.1). A job with a
// character (a pin or its assignment unit) runs in that character's slot pool
// of its family: total slots, each busy slot of snapshots.busyUntil freeing at
// its time. Jobs are placed one at a time by list scheduling:
//   - a job is eligible once every job of each Need prefix is placed;
//   - of the eligible jobs, the one with the largest bottom level goes first
//     (a tie goes to jobKeyLess); the bottom level is a job's reference
//     seconds (under input.skills, so the order does not move with who is
//     assigned) plus the largest bottom level of the jobs that wait for it;
//   - it is ready at max(floor, startAfter, the latest end of its Need
//     prefixes), and starts at max(ready, the earliest free slot of its pool);
//     a job with no character, zero seconds, no slot family or no pool takes
//     no slot and starts when ready;
//   - each slot holds its jobs one after another, so no pool runs more jobs
//     than its size; there is no backfilling.
//
// With no character and no startAfter the plan takes runSchedule, the 2.1.0
// unlimited schedule, unchanged (D2).

// poolKey names a slot pool: one character's slots of one family.
type poolKey struct {
	char int64
	fam  string
}

// slotEntry is one slot of a pool: when it frees, and the job whose end frees
// it (-1 for a slot free at the start or freed by busyUntil).
type slotEntry struct {
	free int64
	job  int
}

// pool is a min-heap of the slots of one pool, earliest free first (a tie
// goes to the lower job index, -1 first).
type pool []slotEntry

func (p pool) Len() int { return len(p) }
func (p pool) Less(a, b int) bool {
	if p[a].free != p[b].free {
		return p[a].free < p[b].free
	}
	return p[a].job < p[b].job
}
func (p pool) Swap(a, b int) { p[a], p[b] = p[b], p[a] }
func (p *pool) Push(x any)   { *p = append(*p, x.(slotEntry)) }
func (p *pool) Pop() any {
	old := *p
	e := old[len(old)-1]
	*p = old[:len(old)-1]
	return e
}

// newPool is a pool of len(free) slots, each free at its time.
func newPool(free []int64) *pool {
	p := make(pool, len(free))
	for i, f := range free {
		p[i] = slotEntry{free: f, job: -1}
	}
	heap.Init(&p)
	return &p
}

// of is the slot count of one family.
func (c SlotCount) of(fam string) int64 {
	switch fam {
	case SlotManufacturing:
		return c.Manufacturing
	case SlotScience:
		return c.Science
	case SlotReactions:
		return c.Reactions
	}
	return 0
}

// of is the busy list of one family.
func (b SlotBusy) of(fam string) []int64 {
	switch fam {
	case SlotManufacturing:
		return b.Manufacturing
	case SlotScience:
		return b.Science
	case SlotReactions:
		return b.Reactions
	}
	return nil
}

// poolInit is the pool of a character and family (D5): its size (the total
// slots, or 1 with slots_unknown when the character has no slots entry) and
// the free time of each slot, ascending: the busyUntil entries, the rest 0. A
// list longer than the size keeps the size latest entries (slots_busy_invalid).
// A size of 0 is no pool (assignment_no_slots). warns lists the codes to
// raise, in order.
func poolInit(snap *Snapshots, cid int64, fam string) (size int64, free []int64, warns []string) {
	sc, ok := snap.Slots[cid]
	if ok {
		size = sc.of(fam)
	} else {
		size = 1
		warns = append(warns, "slots_unknown")
	}
	if size <= 0 {
		return 0, nil, append(warns, "assignment_no_slots")
	}
	busy := append([]int64(nil), snap.BusyUntil[cid].of(fam)...)
	sort.Slice(busy, func(a, b int) bool { return busy[a] < busy[b] })
	if int64(len(busy)) > size {
		warns = append(warns, "slots_busy_invalid")
		busy = busy[int64(len(busy))-size:]
	}
	free = make([]int64, size)
	copy(free[size-int64(len(busy)):], busy)
	return size, free, warns
}

// jobNodes is the node key text of every job in producerJobs ("" for a job
// it does not list).
func jobNodes(prod map[string][]int, n int) []string {
	node := make([]string, n)
	for k, l := range prod {
		for _, j := range l {
			node[j] = k
		}
	}
	return node
}

// bottomLevels is each job's bottom level: its reference seconds (ref, or
// the job seconds when ref is nil) plus the largest bottom level of the jobs
// whose Need prefix holds it, saturated at MaxInt64. Per producer node it
// takes the largest consumer level of each prefix end, then a suffix max over
// the node's jobs, so the pass is linear in jobs and Needs.
func bottomLevels(jobs []PlanJob, ref []int64) []int64 {
	n := len(jobs)
	refOf := func(i int) int64 {
		if ref != nil {
			return ref[i]
		}
		return jobs[i].Seconds
	}
	prod := producerJobs(jobs)
	node := jobNodes(prod, n)
	type cons struct{ job, through int }
	consumers := map[string][]cons{}
	for i := range jobs {
		for _, nd := range jobs[i].Needs {
			if needProducers(prod, nd) != nil {
				consumers[nd.Node] = append(consumers[nd.Node], cons{i, nd.Through})
			}
		}
	}
	bl := make([]int64, n)
	for i := range jobs {
		bl[i] = refOf(i)
	}
	const (
		todo = iota
		busy
		done
	)
	state := map[string]uint8{}
	var visit func(k string)
	visit = func(k string) {
		state[k] = busy
		l := prod[k]
		best := make([]int64, len(l))
		for _, c := range consumers[k] {
			if nk := node[c.job]; nk != "" {
				switch state[nk] {
				case busy: // a cycle cannot occur in a plan; ignore it
					continue
				case todo:
					visit(nk)
				}
			}
			if bl[c.job] > best[c.through] {
				best[c.through] = bl[c.job]
			}
		}
		var suf int64
		for t := len(l) - 1; t >= 0; t-- {
			if best[t] > suf {
				suf = best[t]
			}
			bl[l[t]] = satAdd(refOf(l[t]), suf)
		}
		state[k] = done
	}
	keys := make([]string, 0, len(prod))
	for k := range prod {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if state[k] == todo {
			visit(k)
		}
	}
	return bl
}

// readyQueue is a max-heap of eligible jobs: the largest bottom level first,
// a tie to jobKeyLess.
type readyQueue struct {
	idx  []int
	bl   []int64
	jobs []PlanJob
}

func (q *readyQueue) Len() int { return len(q.idx) }
func (q *readyQueue) Less(a, b int) bool {
	i, j := q.idx[a], q.idx[b]
	if q.bl[i] != q.bl[j] {
		return q.bl[i] > q.bl[j]
	}
	return jobKeyLess(&q.jobs[i], &q.jobs[j])
}
func (q *readyQueue) Swap(a, b int) { q.idx[a], q.idx[b] = q.idx[b], q.idx[a] }
func (q *readyQueue) Push(x any)    { q.idx = append(q.idx, x.(int)) }
func (q *readyQueue) Pop() any {
	i := q.idx[len(q.idx)-1]
	q.idx = q.idx[:len(q.idx)-1]
	return i
}

// runSlots schedules the jobs by list scheduling with slot pools. ref is the
// reference seconds of each job (nil: the job seconds), floor the earliest
// start (the WIP ready times), startAfter each job's pin start, char each
// job's character (0: none); a nil slice is all zeros. A job takes a slot of
// pools[{char, family}] when it has a character, seconds, a family and that
// pool exists. With no pool in use it gives runSchedule's schedule.
func runSlots(jobs []PlanJob, ref, floor, startAfter, char []int64, pools map[poolKey]*pool) schedule {
	n := len(jobs)
	s := schedule{start: make([]int64, n), end: make([]int64, n)}
	at := func(v []int64, i int) int64 {
		if v == nil {
			return 0
		}
		return v[i]
	}
	prod := producerJobs(jobs)
	node := jobNodes(prod, n)
	bl := bottomLevels(jobs, ref)

	// Per node: which jobs are placed, the length of the placed prefix, the
	// running max end over that prefix, and the jobs waiting on a prefix end.
	type waiter struct{ job, through int }
	placed := make([]bool, n)
	order := make([]int, n) // placement sequence, for the critical path
	prefixLen := map[string]int{}
	prefixMax := map[string][]int64{}
	waiters := map[string][]waiter{}
	pending := make([]int, n)
	for i := range jobs {
		for _, nd := range jobs[i].Needs {
			if needProducers(prod, nd) == nil {
				continue
			}
			waiters[nd.Node] = append(waiters[nd.Node], waiter{i, nd.Through})
			pending[i]++
		}
	}
	released := map[string]int{}
	for k, w := range waiters {
		sort.SliceStable(w, func(a, b int) bool { return w[a].through < w[b].through })
		waiters[k] = w
	}
	q := &readyQueue{bl: bl, jobs: jobs}
	for i := range jobs {
		if pending[i] == 0 {
			q.idx = append(q.idx, i)
		}
	}
	heap.Init(q)

	slotPred := make([]int, n)
	for i := range slotPred {
		slotPred[i] = -1
	}
	readyOf := func(i int) int64 {
		st := max64(at(floor, i), at(startAfter, i))
		for _, nd := range jobs[i].Needs {
			ps := needProducers(prod, nd)
			if ps == nil {
				continue
			}
			if prefixLen[nd.Node] > nd.Through {
				st = max64(st, prefixMax[nd.Node][nd.Through])
				continue
			}
			for _, p := range ps { // a cycle: read the producers placed so far
				if placed[p] {
					st = max64(st, s.end[p])
				}
			}
		}
		return st
	}
	for seq := 0; seq < n; seq++ {
		var i int
		if q.Len() > 0 {
			i = heap.Pop(q).(int)
		} else {
			// A cycle cannot occur in a plan; place the best unplaced job.
			i = -1
			for j := range jobs {
				if !placed[j] && (i < 0 || q.lessJob(j, i)) {
					i = j
				}
			}
		}
		st := readyOf(i)
		var pl *pool
		if c := at(char, i); c > 0 && jobs[i].Seconds > 0 {
			if fam := slotFamily(jobs[i].Activity); fam != "" {
				pl = pools[poolKey{c, fam}]
			}
		}
		var top slotEntry
		if pl != nil {
			top = heap.Pop(pl).(slotEntry)
			st = max64(st, top.free)
			slotPred[i] = top.job
			if top.job >= 0 {
				s.slotPred = slotPred
			}
		}
		s.start[i] = st
		e, ok := addChecked(st, jobs[i].Seconds)
		if !ok {
			e = math.MaxInt64
			s.overflow = append(s.overflow, i)
		}
		s.end[i] = e
		if pl != nil {
			heap.Push(pl, slotEntry{free: e, job: i})
		}
		placed[i], order[i] = true, seq
		k := node[i]
		if k == "" {
			continue
		}
		// Advance the node's placed prefix and release the jobs waiting on it.
		l := prod[k]
		for prefixLen[k] < len(l) && placed[l[prefixLen[k]]] {
			m := s.end[l[prefixLen[k]]]
			if pm := prefixMax[k]; len(pm) > 0 {
				m = max64(m, pm[len(pm)-1])
			}
			prefixMax[k] = append(prefixMax[k], m)
			prefixLen[k]++
		}
		w := waiters[k]
		for released[k] < len(w) && w[released[k]].through < prefixLen[k] {
			c := w[released[k]].job
			released[k]++
			if pending[c]--; pending[c] == 0 && !placed[c] {
				heap.Push(q, c)
			}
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
		take := func(p int) {
			if p < 0 || order[p] >= order[i] || s.end[p] != s.start[i] {
				return
			}
			if next < 0 || jobKeyLess(&jobs[p], &jobs[next]) {
				next = p
			}
		}
		for _, nd := range jobs[i].Needs {
			for _, p := range needProducers(prod, nd) {
				take(p)
			}
		}
		take(slotPred[i])
		i = next
	}
	for a, b := 0, len(s.critical)-1; a < b; a, b = a+1, b-1 {
		s.critical[a], s.critical[b] = s.critical[b], s.critical[a]
	}
	return s
}

// lessJob is the ready order of two jobs.
func (q *readyQueue) lessJob(i, j int) bool {
	if q.bl[i] != q.bl[j] {
		return q.bl[i] > q.bl[j]
	}
	return jobKeyLess(&q.jobs[i], &q.jobs[j])
}

// scheduleSlots is the schedule of a plan with characters: it opens the pool
// of every (character, family) a job uses, raises the pool warnings once per
// pool on the pool's first job (jobKeyLess), and runs runSlots.
func (p *planner) scheduleSlots(char, startAfter []int64) schedule {
	jobs := p.res.Jobs
	first := map[poolKey]int{}
	for i := range jobs {
		fam := slotFamily(jobs[i].Activity)
		if char[i] <= 0 || jobs[i].Seconds <= 0 || fam == "" {
			continue
		}
		k := poolKey{char[i], fam}
		if f, ok := first[k]; !ok || jobKeyLess(&jobs[i], &jobs[f]) {
			first[k] = i
		}
	}
	keys := make([]poolKey, 0, len(first))
	for k := range first {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(a, b int) bool {
		if keys[a].char != keys[b].char {
			return keys[a].char < keys[b].char
		}
		return keys[a].fam < keys[b].fam
	})
	pools := make(map[poolKey]*pool, len(keys))
	for _, k := range keys {
		size, free, warns := poolInit(&p.snap, k.char, k.fam)
		j := jobs[first[k]]
		for _, w := range warns {
			switch w {
			case "slots_unknown":
				p.warns.addNode("slots_unknown", j.TypeID, jobNode(j), j.ID,
					fmt.Sprintf("%s: the character has no snapshots.slots entry; its jobs share 1 slot", k.fam))
			case "slots_busy_invalid":
				p.warns.addNode("slots_busy_invalid", j.TypeID, jobNode(j), j.ID,
					fmt.Sprintf("%s: snapshots.busyUntil lists more busy slots than the character's %d; the %d latest are used", k.fam, size, size))
			case "assignment_no_slots":
				p.warns.addNode("assignment_no_slots", j.TypeID, jobNode(j), j.ID,
					fmt.Sprintf("%s: the character has 0 slots; its jobs run outside any slot pool", k.fam))
			}
		}
		if size > 0 {
			pools[k] = newPool(free)
		}
	}
	ref := make([]int64, len(jobs))
	for i := range jobs {
		ref[i] = jobs[i].Seconds
		if v, ok := p.as.refSecs[jobs[i].ID]; ok {
			ref[i] = v
		}
	}
	return runSlots(jobs, ref, p.ready, startAfter, char, pools)
}

// pinned says whether a pin sets the character of a job: a pin on its job
// id, its node key or its stage (resolveChar).
func (p *planner) pinned(job *PlanJob) bool {
	if _, ok := p.as.pinAt[job.ID]; ok {
		return true
	}
	_, ok := p.nodePin(jobNode(*job))
	return ok
}

// pinConflicts raises the pin conflicts of a schedule (D8, spec 3.2), after
// it is placed: a pin is a constraint, never an override, so a pinned job
// whose inputs are ready after its startAfter starts with its inputs
// (pin_dependency_conflict), and a job pinned with a startAfter that starts
// later than its inputs and its startAfter waited for its pool
// (pin_slot_conflict). A pin with no startAfter sets no start, so its job
// waiting for a slot is no conflict (coordinator ruling 2026-12-05). The
// inputs are ready at the latest end of the producer prefix of its Needs and
// no earlier than the WIP units it takes.
func (p *planner) pinConflicts(s schedule, startAfter []int64) {
	jobs := p.res.Jobs
	var prod map[string][]int
	for i := range jobs {
		j := &jobs[i]
		if !p.pinned(j) {
			continue
		}
		if prod == nil {
			prod = producerJobs(jobs)
		}
		var ready int64
		if p.ready != nil {
			ready = p.ready[i]
		}
		for _, nd := range j.Needs {
			for _, q := range needProducers(prod, nd) {
				ready = max64(ready, s.end[q])
			}
		}
		after := startAfter[i]
		if after > 0 && ready > after {
			p.warns.addNode("pin_dependency_conflict", j.TypeID, jobNode(*j), j.ID,
				fmt.Sprintf("inputs ready %d s after startAfter", ready-after))
		}
		if base := max64(ready, after); after > 0 && s.start[i] > base {
			p.warns.addNode("pin_slot_conflict", j.TypeID, jobNode(*j), j.ID,
				fmt.Sprintf("waited %d s for a %s slot", s.start[i]-base, slotFamily(j.Activity)))
		}
	}
}

// refTime is the time modifier a job of node would have under input.skills,
// when the node's character's snapshot skills time it instead (D6); ok is
// false when the job's seconds already are its reference seconds. It raises
// no warning.
func (p *planner) refTime(node NodeKey, typeID int32, act int8, fac Facility, me, te int64) (TimeModifier, bool) {
	cid, _ := p.nodeChar(node)
	if cid == 0 {
		return TimeModifier{}, false
	}
	sk, ok := p.snap.Skills[cid]
	if !ok || !validSnapSkills(sk) {
		return TimeModifier{}, false
	}
	p.inputSkills = true
	defer func() { p.inputSkills = false }()
	return p.facilityTerms(node, typeID, act, fac, me, te).Time, true
}

// setRef records a job's reference seconds (MaxInt64 when they leave int64).
func (p *planner) setRef(id string, secs int64, ok bool) {
	if !ok {
		secs = math.MaxInt64
	}
	if p.as.refSecs == nil {
		p.as.refSecs = map[string]int64{}
	}
	p.as.refSecs[id] = secs
}

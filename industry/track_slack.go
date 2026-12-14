package industry

// trackSchedule is the live schedule of the revision's jobs (plan 3.6): the
// basis schedule rerun with each job's remaining time on the live slot pools,
// then a backward pass for each job's slack. Pure: now is the caller's clock,
// in ms.
//
// Remaining time, in seconds: a running job takes max(0, endAt-now)/1000
// rounded up, and starts now whatever its producers (it holds its inputs); a
// ready or delivered job takes 0 and starts now; any other job, a cancelled
// one included (it must restart), takes its Seconds after its producers. A
// job a node-level skip cancelled (skipped[i], nil means none) is not
// restarted (action replan; its consumers are blocked producer_skipped): it
// takes 0 s with no Needs and no WIP floor and is never on the critical path
// or critical. A blocked or cancelled job has no known start, so its id goes
// to FinishUnknownBy (in job order), the node-skipped ones included, and the
// makespan is then a lower bound.
//
// wip is the carried units' seconds to go by type (carriedReady): an open job
// that takes such a type starts no earlier, and the makespan is at least the
// latest of them (as Plan's wipReady). UNVERIFIED approximation: Plan holds a
// job back only for the WIP units its own take used, which the revision does
// not keep; Track holds back every open job that takes the type.
//
// Slots (since 2.5.0): an open job whose character has a snapshots.slots
// entry takes one of the character's slots of its family, as in runSlots
// (poolInit, busyUntil included). A running, ready, delivered or node-skipped
// job takes none: busyUntil already counts every running row of the
// character, the project's own included. A character with no Slots entry is
// unlimited here (Plan assumes 1 slot and warns slots_unknown): Track invents
// no limit it cannot see. The pool warnings are the basis plan's.
//
// Slack is how long a job may slip without moving the makespan: the latest
// finish is the makespan for a job no job needs or follows in a slot, else the
// earliest latest start of those jobs. It is an approximation under slot
// limits: it keeps the slot order, and a slip can change that order. With
// several slots on one character it is a lower bound: a job that takes the
// earliest-free slot follows the job that freed it, although another slot may
// be free too. Known pessimism: an open job whose running ESI row is not
// linked yet takes a pool slot while busyUntil also counts that row. A job is
// critical when it is on the critical path and has no slack. start is each
// job's live start, in seconds from now. An open job waits for the whole prefix
// its Needs mean, jobs 0..Through of the node (needProducers, Plan's rule): in Track a later
// ordinal can be ready or running while an earlier one is still open. The
// basis jobs are not changed.
//
// jobs is the list netRuns cut (since 2.5.1): an open producer job keeps only
// the runs the consumers that did not start yet need, and a job cut to 0 runs
// takes 0 s, is never on the critical path or critical, and has the makespan
// as slack (it has nothing left to do, so no slip of it moves the finish).
//
// When the makespan comes only from carried WIP that no open job takes, the
// critical path (the schedule's, over the jobs) is non-empty but no job is
// critical: every job then has the WIP's lead as slack. This matches Plan,
// whose wipReady also floors the makespan without making a job critical.
func trackSchedule(jobs []PlanJob, states []TrackJobState, wip map[int32]int64, now int64, skipped []bool, snap *Snapshots) (TrackSchedule, map[string]int64, map[string]bool, map[string]int64) {
	n := len(jobs)
	live := make([]PlanJob, n)
	floor := make([]int64, n)
	unknown := []string{}
	char := make([]int64, n)
	pools := map[poolKey]*pool{}
	for i, j := range jobs {
		lj := j
		st := ""
		if i < len(states) {
			st = states[i].State
		}
		switch {
		case i < len(skipped) && skipped[i]:
			// Not restarted (action replan): the node was skipped, so the
			// job takes no time; its finish stays unknown.
			lj.Seconds = 0
			lj.Needs = nil
			unknown = append(unknown, j.ID)
		case st == "running":
			lj.Seconds = ceilDiv64(max(0, states[i].EndAt-now), 1000)
			lj.Needs = nil
		case st == "ready" || st == "delivered":
			lj.Seconds = 0
			lj.Needs = nil
		default:
			if st == "blocked" || st == "cancelled" {
				unknown = append(unknown, j.ID)
			}
			for _, in := range j.Inputs {
				floor[i] = max(floor[i], wip[in.TypeID])
			}
			fam := slotFamily(j.Activity)
			if snap == nil || j.CharacterID <= 0 || j.Seconds <= 0 || fam == "" {
				break
			}
			if _, ok := snap.Slots[j.CharacterID]; !ok {
				break
			}
			char[i] = j.CharacterID
			k := poolKey{j.CharacterID, fam}
			if _, ok := pools[k]; !ok {
				if size, free, _ := poolInit(snap, k.char, k.fam); size > 0 {
					pools[k] = newPool(free)
				}
			}
		}
		live[i] = lj
	}
	s := runSlots(live, nil, floor, nil, char, pools)
	makespan := s.makespan
	for _, t := range sortedMapKeys(wip) {
		makespan = max(makespan, wip[t])
	}
	sch := TrackSchedule{Makespan: makespan, CriticalPath: make([]string, 0, len(s.critical)), FinishUnknownBy: unknown}
	onPath := make(map[int]bool, len(s.critical))
	for _, i := range s.critical {
		if (i < len(skipped) && skipped[i]) || cutToZero(&jobs[i]) { // takes no time: not a step to watch
			continue
		}
		sch.CriticalPath = append(sch.CriticalPath, jobs[i].ID)
		onPath[i] = true
	}

	// The jobs that need each job (by the prefix jobs the schedule waits on),
	// and the job that takes its slot after it.
	prod := producerJobs(live)
	users := make([][]int, n)
	for i := range live {
		for _, nd := range live[i].Needs {
			for _, p := range needProducers(prod, nd) {
				users[p] = append(users[p], i)
			}
		}
	}
	for i, p := range s.slotPred {
		if p >= 0 {
			users[p] = append(users[p], i)
		}
	}
	const (
		todo = iota
		busy
		done
	)
	state := make([]uint8, n)
	latestStart := make([]int64, n)
	var visit func(i int)
	visit = func(i int) {
		state[i] = busy
		lf := makespan
		for _, u := range users[i] {
			if state[u] == busy { // a cycle cannot occur in a plan; ignore it
				continue
			}
			if state[u] == todo {
				visit(u)
			}
			lf = min(lf, latestStart[u])
		}
		latestStart[i] = lf - live[i].Seconds
		state[i] = done
	}
	slack := make(map[string]int64, n)
	crit := map[string]bool{}
	start := make(map[string]int64, n)
	for i := range live {
		if state[i] == todo {
			visit(i)
		}
		sl := max(0, latestStart[i]-s.start[i])
		if cutToZero(&jobs[i]) { // nothing to do: no urgency
			sl = makespan
		}
		slack[jobs[i].ID] = sl
		start[jobs[i].ID] = s.start[i]
		if onPath[i] && sl == 0 {
			crit[jobs[i].ID] = true
		}
	}
	return sch, slack, crit, start
}

// carriedReady is the seconds to go of the carried units by type: for each
// live overlay key, max(0, ReadyAt-now)/1000 rounded up, the latest per type.
// A key cancelled or delivered (by a fact or its row) gives nothing; a key
// with no row or no end time counts as ready now.
func (c *netCtx) carriedReady(carried []carriedLive) map[int32]int64 {
	out := map[int32]int64{}
	for _, cl := range carried {
		status := ""
		if r := c.row(cl.Key); r != nil {
			status = r.Status
		}
		mark := c.facts.Jobs[cl.Key].State
		switch {
		case mark == "cancelled" || mark == "delivered":
			continue
		case status == "cancelled" || status == "reverted" || status == "delivered":
			continue
		}
		out[cl.TypeID] = max(out[cl.TypeID], ceilDiv64(max(0, cl.ReadyAt-c.in.Now), 1000))
	}
	return out
}

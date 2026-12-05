package industry

// trackSchedule is the live schedule of the revision's jobs (plan 3.6): the
// basis schedule rerun with each job's remaining time, then a backward pass
// for each job's slack. Pure: now is the caller's clock, in ms.
//
// Remaining time, in seconds: a running job takes max(0, endAt-now)/1000
// rounded up, and starts now whatever its producers (it holds its inputs); a
// ready, delivered or cancelled job takes 0 and starts now; any other job
// takes its Seconds after its producers.
//
// wip is the carried units' seconds to go by type (carriedReady): an open job
// that takes such a type starts no earlier, and the makespan is at least the
// latest of them (as Plan's wipReady). UNVERIFIED approximation: Plan holds a
// job back only for the WIP units its own take used, which the revision does
// not keep; Track holds back every open job that takes the type.
//
// Slack is how long a job may slip without moving the makespan: the latest
// finish is the makespan for a job no job needs, else the earliest latest
// start of the jobs that need it. A job is critical when it is on the
// critical path and has no slack. start is each job's live start, in
// seconds from now. An open job waits for the whole prefix its Needs mean
// (prefixNeeds). The basis jobs are not changed.
//
// When the makespan comes only from carried WIP that no open job takes, the
// critical path (runSchedule's, over the jobs) is non-empty but no job is
// critical: every job then has the WIP's lead as slack. This matches Plan,
// whose wipReady also floors the makespan without making a job critical.
func trackSchedule(jobs []PlanJob, states []TrackJobState, wip map[int32]int64, now int64) (TrackSchedule, map[string]int64, map[string]bool, map[string]int64) {
	n := len(jobs)
	live := make([]PlanJob, n)
	floor := make([]int64, n)
	for i, j := range jobs {
		lj := j
		st := ""
		if i < len(states) {
			st = states[i].State
		}
		switch st {
		case "running":
			lj.Seconds = ceilDiv64(max(0, states[i].EndAt-now), 1000)
			lj.Needs = nil
		case "ready", "delivered", "cancelled":
			lj.Seconds = 0
			lj.Needs = nil
		default:
			for _, in := range j.Inputs {
				floor[i] = max(floor[i], wip[in.TypeID])
			}
		}
		live[i] = lj
	}
	prefixNeeds(live)
	s := runSchedule(live, floor)
	makespan := s.makespan
	for _, t := range sortedMapKeys(wip) {
		makespan = max(makespan, wip[t])
	}
	sch := TrackSchedule{Makespan: makespan, CriticalPath: make([]string, 0, len(s.critical))}
	onPath := make(map[int]bool, len(s.critical))
	for _, i := range s.critical {
		sch.CriticalPath = append(sch.CriticalPath, jobs[i].ID)
		onPath[i] = true
	}

	// The jobs that need each job (by the producer index runSchedule waits on).
	prod := producerJobs(live)
	users := make([][]int, n)
	for i := range live {
		for _, nd := range live[i].Needs {
			l := prod[nd.Node]
			if nd.Through < 0 || nd.Through >= len(l) {
				continue
			}
			p := l[nd.Through]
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
		slack[jobs[i].ID] = sl
		start[jobs[i].ID] = s.start[i]
		if onPath[i] && sl == 0 {
			crit[jobs[i].ID] = true
		}
	}
	return sch, slack, crit, start
}

// prefixNeeds expands each job's Needs into the whole prefix they mean
// (Need{Node, k} for k = 0..Through, once each), so runSchedule and the
// backward pass wait for every producer job of the prefix, not only the last.
// In a plan the prefix ends last, so Plan's own schedule reads only
// l[Through]; in Track a later ordinal can be ready or running while an
// earlier one is still open. A Need runSchedule cannot resolve (no such node,
// or a Through past its jobs) is kept as it is, so it stays ignored. The
// jobs' Needs are replaced, never written through.
func prefixNeeds(jobs []PlanJob) {
	prod := producerJobs(jobs)
	for i := range jobs {
		if len(jobs[i].Needs) == 0 {
			continue
		}
		var out []Need
		seen := map[Need]bool{}
		put := func(nd Need) {
			if !seen[nd] {
				seen[nd] = true
				out = append(out, nd)
			}
		}
		for _, nd := range jobs[i].Needs {
			if nd.Through < 0 || nd.Through >= len(prod[nd.Node]) {
				put(nd)
				continue
			}
			for k := 0; k <= nd.Through; k++ {
				put(Need{Node: nd.Node, Through: k})
			}
		}
		jobs[i].Needs = out
	}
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

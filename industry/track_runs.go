package industry

import (
	"cmp"
	"slices"
)

// netRuns is the job list the live schedule runs (since 2.5.1): the basis
// jobs with each open producer job's runs cut by what consumers that already
// started (running, ready or delivered) took. Such a consumer holds its
// inputs: it took them from the stock, a purchase or the project's own
// output, and an open producer job no longer has to make what came from
// outside. Without the cut the schedule keeps every basis run, and a project
// whose consumers started on bought inputs finishes months too late.
//
// Per manufacturing or reaction node N of type T with runs (and no other node
// making T), consumers first, so a cut consumer lowers its own producers' need
// (a chain). S is Stock + WIP + Bought, D = Produced - Surplus + S the basis
// demand on T (the consumers' inputs and the target), drop the T the open
// consumers no longer take after their own cut, closed the output of N's
// started jobs (row runs, rounded down) and closedBasis the same at the basis
// runs. Each started consumer u took H_u (its row's runs, rounded up per run
// as the netting does) against a basis demand Cs_u. The open jobs of N make
//
//	need = D - drop - sum(Cs_u - left_u) - max(0, S + closed - P)
//
// ceil(need / UnitsPerRun) runs (0 when need is negative). P is what the
// started consumers took from the pool, in time order: in order of start,
// each took what it could of S plus N's output delivered at or before its
// start, less what earlier ones took. Output still running or ready, or
// delivered after a consumer started, was not there for it, so it goes to
// the open consumers. A consumer with no known start comes last and may take
// all of S + closed, and a delivery with no known time counts as there before
// every start (the conservative order, which keeps runs). The rest a started
// consumer took came from outside (a purchase): it lowers nothing here. Its
// runs beyond the basis (H_u > Cs_u) cut its own node's open jobs, which
// drop counts; they lower need only through that and the pool they emptied
// (left_u is 0).
//
// A consumer row that ran fewer runs than its job (H_u < Cs_u) did not make
// their output. Its own node M then needs that much more from its open jobs
// (its closed is short, its closedBasis is not), and what they take on they
// make with inputs the open jobs keep, so drop no longer holds them. left_u,
// the part of Cs_u - H_u still owed to N, is only the part M's open jobs did
// not take on: none when M's need fits its open jobs (M cut, or kept with
// need within their output); Cs_u - H_u when M is not netted (no record: not
// the sole maker, a skipped job, a cycle, overflow) or its open jobs fall
// short by at least what its started jobs did not make; else Cs_u - H_u
// scaled by that fall-short over M's shortfall, rounded up per node. The
// owed part is drift (the drift plan reports it, not this schedule), and the
// rest is counted once, in M's open jobs' inputs.
//
// So the open jobs make what the open consumers and the target still need,
// less what the pool still holds for them; once the player starts the runs
// the netting kept, their output goes to the open consumers and no cut run
// comes back. This is not a fresh Plan for what is left: it keeps the
// basis jobs' split and terms, and a fresh Plan would net the live stock.
//
// The excess runs come off the last open jobs first, so the jobs a consumer's
// Needs prefix waits on keep theirs; no job grows and none is added. A cut job
// gets its Seconds, Inputs and Outputs again from its producer and terms, as
// Plan computes them; a job cut to 0 runs takes 0 s and needs nothing. A job
// already started is never cut. N is not cut when one of its jobs is
// node-skipped, when its jobs do not sum to Produced, when the pack's producer
// does not give back a job's basis Seconds and Inputs, or on int64 overflow.
// A cancelled or skipped consumer is open: it takes its inputs again.
//
// Only the schedule reads the result: Plan, the states, the steps and the
// drift keep the basis jobs, which are never changed. The list keeps the
// basis order and ids.
func netRuns(d *Data, nodes []PlanNode, nc *netCtx, skipped []bool) []PlanJob {
	base := nc.jobs
	jobs := append([]PlanJob(nil), base...)
	idx := make(map[string]int, len(base))
	for i := range base {
		idx[base[i].ID] = i
	}
	byKey := make(map[NodeKey]*PlanNode, len(nodes))
	makers := map[int32]int{}
	for i := range nodes {
		byKey[nodes[i].Key] = &nodes[i]
		if nodes[i].Runs > 0 {
			makers[nodes[i].TypeID]++
		}
	}
	users := map[int32][]int{}
	for i := range base {
		for _, q := range base[i].Inputs {
			if q.TypeID != base[i].BlueprintTypeID {
				users[q.TypeID] = append(users[q.TypeID], i)
			}
		}
	}
	isSkipped := func(i int) bool { return i < len(skipped) && skipped[i] }
	const (
		todo = iota
		busy
		done
	)
	state := map[NodeKey]uint8{}
	left := map[NodeKey]nodeLeft{}
	var visit func(k NodeKey)
	visit = func(k NodeKey) {
		n, ok := byKey[k]
		if !ok || state[k] != todo {
			return // a cycle (busy) keeps the consumer's basis runs
		}
		state[k] = busy
		for _, u := range users[n.TypeID] {
			visit(jobNode(base[u]))
		}
		if cut, ok := cutNode(d, n, nc, jobs, idx, users[n.TypeID], isSkipped, makers[n.TypeID] == 1, left); ok {
			for i, j := range cut {
				jobs[i] = j
			}
		}
		state[k] = done
	}
	for i := range nodes {
		visit(nodes[i].Key)
	}
	return jobs
}

// nodeLeft is what a node's open jobs left unmade (netRuns): drift is the
// output its need asks beyond its open jobs' output, short what its started
// jobs did not make of their basis output.
type nodeLeft struct{ drift, short int64 }

// owedLeft is the part of owed, a T demand of node m's started jobs for the
// runs they did not make, still owed after m's open jobs took those runs on:
// all of it when m has no record (not netted, or a cycle), none when m's
// need fits its open jobs, else owed scaled by drift/short, rounded up.
func owedLeft(owed int64, m nodeLeft, found bool) (int64, bool) {
	switch {
	case !found:
		return owed, true
	case m.drift <= 0:
		return 0, true
	case m.drift >= m.short:
		return owed, true
	}
	n, ok := mulChecked(owed, m.drift)
	return ceilDiv64(n, m.short), ok
}

// cutNode is the cut jobs of node n by index, ok false when n is not cut
// (netRuns). jobs holds the consumers' cut jobs already, and left what their
// nodes left unmade; cutNode adds n's when it nets n.
func cutNode(d *Data, n *PlanNode, nc *netCtx, jobs []PlanJob, idx map[string]int, users []int, isSkipped func(int) bool, sole bool, left map[NodeKey]nodeLeft) (map[int]PlanJob, bool) {
	if (n.Activity != 1 && n.Activity != 11) || n.Runs <= 0 || n.UnitsPerRun <= 0 || !sole {
		return nil, false
	}
	t := n.TypeID
	var open []int
	var openOut, openRuns, total, closed, closedBasis, short int64
	ok := true
	add := func(s *int64, v int64) {
		var k bool
		*s, k = addChecked(*s, v)
		ok = ok && k
	}
	// made is the output of one of N's started jobs and when the started
	// consumers could take it: at the time at (a delivered job), at any time
	// (any: delivered at no known time, the conservative order) or never
	// (neither: still running or ready, not in the stock).
	type made struct {
		out, at int64
		known   bool
		any     bool
	}
	var outs []made
	for _, id := range n.JobIDs {
		i, found := idx[id]
		if !found || isSkipped(i) {
			return nil, false
		}
		j := &nc.jobs[i]
		q := sumOf(j.Outputs, t)
		add(&total, q)
		if nc.started(i) {
			o := scaleOut(q, j.Runs, rowRuns(nc.row(j.ID)))
			add(&closedBasis, q)
			add(&closed, o)
			add(&short, max(0, q-o))
			m := made{out: o}
			if nc.states[i].State == "delivered" {
				m.at, m.known = nc.deliveredTime(j.ID)
				m.any = !m.known
			}
			outs = append(outs, m)
			continue
		}
		open = append(open, i)
		add(&openOut, q)
		add(&openRuns, j.Runs)
	}
	if !ok || total != n.Produced {
		return nil, false
	}
	pool := int64(0)
	for _, v := range []int64{n.Stock, n.WIP, n.Bought} {
		add(&pool, v)
	}
	// The started consumers, in start order (no known start last).
	type held struct {
		took, at int64
		known    bool
	}
	var hs []held
	var drop, share int64
	// owed is, per consumer node, the T its started jobs did not take for
	// the runs they did not make, in the order the nodes first appear.
	var owedAt []NodeKey
	owed := map[NodeKey]int64{}
	for _, u := range users {
		if nc.started(u) && !isSkipped(u) {
			cs := sumOf(nc.jobs[u].Inputs, t)
			h := sumOf(inputs(&nc.jobs[u], rowRuns(nc.row(nc.jobs[u].ID))), t)
			add(&share, min(h, cs))
			if cs > h {
				m := jobNode(nc.jobs[u])
				if _, seen := owed[m]; !seen {
					owedAt = append(owedAt, m)
				}
				v := owed[m]
				add(&v, cs-h)
				owed[m] = v
			}
			at, known := nc.startedAt(u)
			hs = append(hs, held{h, at, known})
			continue
		}
		add(&drop, sumOf(nc.jobs[u].Inputs, t)-sumOf(jobs[u].Inputs, t))
	}
	// A shortfall the consumer node's open jobs took on is in their inputs
	// (kept, so not in drop): it is not owed a second time.
	for _, m := range owedAt {
		rec, found := left[m]
		v, k := owedLeft(owed[m], rec, found)
		ok = ok && k
		add(&share, owed[m]-v)
	}
	slices.SortStableFunc(hs, func(a, b held) int {
		if a.known != b.known {
			if a.known {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.at, b.at)
	})
	// Each started consumer took what it could from the pool as it stood at
	// its start: S, plus N's output delivered at or before then (all of it
	// when its start is not known).
	var drawn int64
	for _, h := range hs {
		avail := pool
		for _, m := range outs {
			if !h.known || m.any || (m.known && m.at <= h.at) {
				add(&avail, m.out)
			}
		}
		add(&drawn, min(h.took, max(0, avail-drawn)))
	}
	all := pool
	add(&all, closed)
	base := openOut
	for _, v := range []int64{-n.Surplus, n.Stock, n.WIP, n.Bought, closedBasis} {
		add(&base, v)
	}
	if !ok {
		return nil, false
	}
	need, k1 := addChecked(base, -drop)
	need, k2 := addChecked(need, -share)
	need, k3 := addChecked(need, -max(0, all-drawn))
	if !k1 || !k2 || !k3 {
		return nil, false
	}
	drift, k4 := addChecked(need, -openOut)
	if !k4 {
		return nil, false
	}
	left[n.Key] = nodeLeft{max(0, drift), short}
	runs := ceilDiv64(max(0, need), n.UnitsPerRun)
	if runs >= openRuns {
		return nil, false
	}
	excess := openRuns - runs
	out := map[int]PlanJob{}
	for k := len(open) - 1; k >= 0 && excess > 0; k-- {
		i := open[k]
		c := min(excess, jobs[i].Runs)
		j, ok := rerun(d, jobs[i], jobs[i].Runs-c)
		if !ok {
			return nil, false
		}
		out[i] = j
		excess -= c
	}
	return out, true
}

// rerun is job j with runs runs: Seconds, the producer's Inputs and the
// Outputs as Plan's produce computes them from the job's terms. ok is false
// when the pack has not exactly one producer of the job's blueprint and
// activity, when that producer does not give back j's own Seconds, Inputs and
// Outputs at j.Runs (a job Plan did not make this way), or on overflow.
func rerun(d *Data, j PlanJob, runs int64) (PlanJob, bool) {
	var pr *Producer
	for _, p := range d.Producers(j.TypeID) {
		if p.BlueprintID == j.BlueprintTypeID && p.Activity == j.Activity {
			if pr != nil {
				return j, false
			}
			pr = &p
		}
	}
	if pr == nil || pr.OutQty <= 0 {
		return j, false
	}
	mm := MaterialModifier{ME: j.Material.ME, StructureE4: j.Material.StructureE4, RigFactorsE10: j.Material.RigFactorsE10}
	tm := TimeModifier{TE: j.Time.TE, SkillsE4: j.Time.SkillsE4, StructureE4: j.Time.StructureE4, RigFactorsE10: j.Time.RigFactorsE10}
	type made struct {
		secs, out int64
		ins       map[int32]int64
	}
	at := func(r int64) (made, bool) {
		secs, ok := JobSecondsChecked(r, pr.Time, tm)
		if !ok {
			return made{}, false
		}
		out, ok := mulChecked(r, pr.OutQty)
		if !ok {
			return made{}, false
		}
		ins := map[int32]int64{}
		for _, q := range pr.Inputs {
			rq, ok := RequiredMaterialChecked(r, q.N, mm)
			if !ok {
				return made{}, false
			}
			if ins[q.Type], ok = addChecked(ins[q.Type], rq); !ok {
				return made{}, false
			}
		}
		return made{secs, out, ins}, true
	}
	was, ok := at(j.Runs)
	if !ok || was.secs != j.Seconds || len(j.Outputs) != 1 || j.Outputs[0] != (PlanQty{j.TypeID, was.out}) {
		return j, false
	}
	for typ, n := range was.ins {
		if sumOf(j.Inputs, typ) != n {
			return j, false
		}
	}
	now, ok := at(runs)
	if !ok {
		return j, false
	}
	j.Runs, j.Seconds = runs, now.secs
	j.Outputs = []PlanQty{{j.TypeID, now.out}}
	ins := make([]PlanQty, len(j.Inputs))
	for k, q := range j.Inputs {
		if n, mine := now.ins[q.TypeID]; mine {
			q.Quantity = n
		}
		ins[k] = q
	}
	j.Inputs = ins
	if runs == 0 {
		j.Needs = nil
	}
	return j, true
}

// sumOf is the quantity of typ in qs, summed.
func sumOf(qs []PlanQty, typ int32) int64 {
	var n int64
	for _, q := range qs {
		if q.TypeID == typ {
			n += q.Quantity
		}
	}
	return n
}

// cutToZero is a job netRuns cut to 0 runs: it makes nothing and takes no
// time. Plan never returns one (every job has runs and an output).
func cutToZero(j *PlanJob) bool {
	if j.Runs != 0 || j.Seconds != 0 || len(j.Outputs) == 0 {
		return false
	}
	for _, q := range j.Outputs {
		if q.Quantity != 0 {
			return false
		}
	}
	return true
}

package industry

import (
	"cmp"
	"slices"
)

// trackSteps is the revision's buy and haul steps (spec 10.5): the buy steps
// then the haul steps, one per step key in list order (quantities summed, as
// the fold does). A step's state is its fact mark, done (a partial done
// included) or skipped, else planned; hints (stepHints) are the buy steps'
// only. Never nil.
func (c *netCtx) trackSteps(hints map[string]string) []TrackStep {
	buys, hauls := netSteps(c.buy, c.haul)
	out := make([]TrackStep, 0, len(buys)+len(hauls))
	state := func(key string) string {
		switch m := c.facts.Steps[key]; m.State {
		case "done", "skipped":
			return m.State
		}
		return "planned"
	}
	for _, b := range buys {
		out = append(out, TrackStep{Kind: "buy", Step: b.key, TypeID: b.typ, Quantity: b.qty, State: state(b.key), Hint: hints[b.key]})
	}
	for _, h := range hauls {
		out = append(out, TrackStep{Kind: "haul", Step: h.key, TypeID: h.typ, Quantity: h.qty, From: h.from, To: h.to, State: state(h.key)})
	}
	return out
}

// nextSteps is the next-steps list (plan 3.7), in sections: deliver, start,
// haul, buy, blocked. start is each job's live start (trackSchedule), mat
// what each materials_ready job takes (netOut.MaterialsAt), makespan the
// live schedule's. Each section's order is total; a step's action is its
// kind, a blocked job's its state's action. A haul or buy step lists what is
// left of it (stepLeft): a partial done step reads done in the steps list but
// still gives its remainder here, as pool counts it pending. Never nil.
func nextSteps(c *netCtx, steps []TrackStep, start map[string]int64, mat map[string][]StockClaim, makespan int64) []TrackNext {
	out := []TrackNext{}
	keyCmp := func(a, b int) int {
		switch {
		case jobKeyLess(&c.jobs[a], &c.jobs[b]):
			return -1
		case jobKeyLess(&c.jobs[b], &c.jobs[a]):
			return 1
		}
		return 0
	}
	inState := func(state string) []int {
		var l []int
		for i := range c.jobs {
			if i < len(c.states) && c.states[i].State == state {
				l = append(l, i)
			}
		}
		return l
	}

	// deliver: ready jobs by end time, then job key.
	ready := inState("ready")
	slices.SortStableFunc(ready, func(a, b int) int {
		return cmp.Or(cmp.Compare(c.states[a].EndAt, c.states[b].EndAt), keyCmp(a, b))
	})
	for _, i := range ready {
		j, s := &c.jobs[i], &c.states[i]
		n := TrackNext{Kind: "deliver", Action: "deliver", JobIDs: []string{j.ID}, Node: nodeOfJob(j.ID), TypeID: j.TypeID,
			Slack: s.Slack, Critical: s.Critical}
		if s.ESIJobID != 0 {
			n.ESIJobIDs = []int64{s.ESIJobID}
		}
		out = append(out, n)
	}

	// start: critical first, then slack, then job key; identical jobs are
	// one step at the first member's place. A group's Runs, Seconds and Fee
	// are per job; its MaterialsAt is summed over the group's jobs.
	todo := inState("materials_ready")
	slices.SortStableFunc(todo, func(a, b int) int {
		sa, sb := &c.states[a], &c.states[b]
		if sa.Critical != sb.Critical {
			if sa.Critical {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(sa.Slack, sb.Slack), keyCmp(a, b))
	})
	type groupKey struct {
		node     string
		runs     int64
		facility string
		char     int64
	}
	var groups [][]int
	at := map[groupKey]int{}
	for _, i := range todo {
		j := &c.jobs[i]
		node := nodeOfJob(j.ID)
		k := groupKey{node, j.Runs, j.Facility, c.assign(node).CharacterID}
		if g, ok := at[k]; ok {
			groups[g] = append(groups[g], i)
			continue
		}
		at[k] = len(groups)
		groups = append(groups, []int{i})
	}
	for _, g := range groups {
		first := g[0]
		j, s := &c.jobs[first], &c.states[first]
		node := nodeOfJob(j.ID)
		a := c.assign(node)
		n := TrackNext{Kind: "start", Action: "start", Node: node, TypeID: j.TypeID, Runs: j.Runs, Seconds: j.Seconds,
			Facility: j.Facility, CharacterID: a.CharacterID, Member: a.Member, Slack: s.Slack, Critical: s.Critical}
		if j.Fee != nil {
			fee := j.Fee.Total
			n.Fee = &fee
		}
		slices.SortStableFunc(g, keyCmp)
		var took []StockClaim
		for _, i := range g {
			n.JobIDs = append(n.JobIDs, c.jobs[i].ID)
			took = append(took, mat[c.jobs[i].ID]...)
		}
		if len(took) > 0 {
			n.MaterialsAt = mergeClaims(took)
		}
		out = append(out, n)
	}

	// The jobs not yet started that take a step's type (at its to place for
	// a haul): their earliest start, least slack and whether any is critical.
	type feed struct {
		any      bool
		start    int64
		slack    int64
		critical bool
	}
	feeds := func(t int32, to int64, anyPlace bool) feed {
		var f feed
		for i := range c.jobs {
			if i >= len(c.states) {
				break
			}
			switch c.states[i].State {
			case "planned", "blocked", "materials_ready":
			default:
				continue
			}
			j := &c.jobs[i]
			if !anyPlace && c.placeOf(j) != to {
				continue
			}
			if !slices.ContainsFunc(inputs(j, nil), func(q PlanQty) bool { return q.TypeID == t }) {
				continue
			}
			st, s := start[j.ID], &c.states[i]
			if !f.any {
				f = feed{true, st, s.Slack, s.Critical}
				continue
			}
			f.start, f.slack, f.critical = min(f.start, st), min(f.slack, s.Slack), f.critical || s.Critical
		}
		return f
	}
	type open struct {
		step TrackStep
		feed feed
	}

	// haul: open steps that feed a job not yet started, by its earliest
	// start, then the step key.
	var hauls []open
	for _, st := range steps {
		if st.Kind != "haul" {
			continue
		}
		if st.Quantity = c.stepLeft(st); st.Quantity <= 0 {
			continue
		}
		if f := feeds(st.TypeID, st.To, false); f.any {
			hauls = append(hauls, open{st, f})
		}
	}
	slices.SortStableFunc(hauls, func(a, b open) int {
		return cmp.Or(cmp.Compare(a.feed.start, b.feed.start), cmp.Compare(a.step.Step, b.step.Step))
	})
	for _, h := range hauls {
		out = append(out, TrackNext{Kind: "haul", Action: "haul", TypeID: h.step.TypeID, Quantity: h.step.Quantity,
			From: h.step.From, To: h.step.To, Slack: h.feed.slack, Critical: h.feed.critical})
	}

	// buy: open steps not looking done, by their consumers' earliest start,
	// then the type; a step no job still to start takes comes last, with the
	// makespan as its slack (nothing waits on it) and not critical.
	var buys []open
	for _, st := range steps {
		if st.Kind != "buy" || st.Hint == "looks_done" {
			continue
		}
		if st.Quantity = c.stepLeft(st); st.Quantity <= 0 {
			continue
		}
		f := feeds(st.TypeID, 0, true)
		if !f.any {
			f.slack = makespan
		}
		buys = append(buys, open{st, f})
	}
	slices.SortStableFunc(buys, func(a, b open) int {
		if a.feed.any != b.feed.any {
			if a.feed.any {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(a.feed.start, b.feed.start), cmp.Compare(a.step.TypeID, b.step.TypeID))
	})
	for _, b := range buys {
		out = append(out, TrackNext{Kind: "buy", Action: "buy", TypeID: b.step.TypeID, Quantity: b.step.Quantity,
			Slack: b.feed.slack, Critical: b.feed.critical})
	}

	// blocked: by slack, then job key, each with its reason and action.
	blocked := inState("blocked")
	slices.SortStableFunc(blocked, func(a, b int) int {
		return cmp.Or(cmp.Compare(c.states[a].Slack, c.states[b].Slack), keyCmp(a, b))
	})
	for _, i := range blocked {
		j, s := &c.jobs[i], &c.states[i]
		out = append(out, TrackNext{Kind: "blocked", JobIDs: []string{j.ID}, Node: nodeOfJob(j.ID), TypeID: j.TypeID,
			Reason: s.Reason, Action: s.Action, Slack: s.Slack, Critical: s.Critical})
	}
	return out
}

// stepLeft is what is left to do of a step: all of a planned step, nothing
// of a skipped one, and of a done one its quantity less the units the fact
// marked done (a partial done leaves the remainder, which pool still counts
// pending).
func (c *netCtx) stepLeft(st TrackStep) int64 {
	switch st.State {
	case "planned":
		return st.Quantity
	case "done":
		return max(0, st.Quantity-c.facts.Steps[st.Step].Quantity)
	}
	return 0
}

// assign is the worker of a node: input.assignmentUnit by node key. Since
// 2.2.0 Plan also reads a stage entry (PlanNode.stage, D3); this lookup does
// not yet, so a node assigned by stage only has a step with no member
// (UNVERIFIED: open question Q13).
func (c *netCtx) assign(node string) AssignmentUnit {
	return c.in.Input.AssignmentUnit[node]
}

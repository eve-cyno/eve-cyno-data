package industry

import (
	"maps"
	"slices"
	"strconv"
	"strings"
)

// replanBase is TrackResult.ReplanBase (TrackReplanBase): snap is the drift
// plan's snapshots (trackCore), copied, with the 0-unit guard keys added to
// the WIP copy only, the ESI job id of each WIP key a row backs, and the
// facts whose done work the base counted (replanFacts).
func replanBase(c *netCtx, snap Snapshots, places []int64, match trackMatch) TrackReplanBase {
	out := TrackReplanBase{Stock: copyNested(snap.Stock), StockPlaces: slices.Clone(places), WIP: maps.Clone(snap.WIP), Rows: map[string]int64{}}
	if out.StockPlaces == nil {
		out.StockPlaces = []int64{}
	}
	if out.Stock == nil {
		out.Stock = map[int64]map[int32]int64{}
	}
	if out.WIP == nil {
		out.WIP = map[string]WIPEntry{}
	}
	// guard keeps a key's ordinal from being reused (C10, I5): 0 units, and
	// never over an entry the drift plan had.
	guard := func(k string) {
		if _, ok := out.WIP[k]; !ok {
			out.WIP[k] = WIPEntry{}
		}
	}
	for i := range c.jobs {
		j := &c.jobs[i]
		_, linked := c.links[j.ID]
		mark := c.facts.Jobs[j.ID].State
		switch {
		case linked && c.states[i].State == "cancelled":
			guard(j.ID)
		case !linked && (mark == "delivered" || mark == "cancelled"):
			guard(j.ID)
		}
	}
	if b := c.in.Revision.Basis; b != nil {
		for k := range b.Carried {
			guard(k)
		}
	}
	for k := range out.WIP {
		if l, ok := c.links[k]; ok && l.ESIJobID != 0 {
			out.Rows[k] = l.ESIJobID
		}
	}
	// The otherWIP keys are the drift plan's (snap.WIP), the same call on a
	// scratch map gives their rows.
	if c.in.Options.OtherWIP {
		for k, id := range c.otherWIP(match, map[string]WIPEntry{}) {
			if _, ok := out.WIP[k]; ok {
				out.Rows[k] = id
			}
		}
	}
	out.Facts = replanFacts(c, c.facts)
	return out
}

// replanFacts is TrackReplanBase.Facts: the step facts the fold counted
// (foldedFacts.Counted), plus each revision.takenFacts id the input still
// has whose work this Track's read shows (E1 review 3, rule A). A taken
// fact is inherited only when it is a step fact (a buy or a haul step key)
// and its destination (place 0 for a buy, to for a haul) is not one of
// the stock places (readPlaces, place 0 included only when listed), or the
// stock read (StockAsOf, never a per-owner read) is at or after the fact.
// Every other taken id is dropped, so the next revision folds it again on
// its own step, the way the revision that took it in judged it. The rule
// is per fact: a superseded fact of a step is at or before the decisive
// one and has its destination. Sorted, each id once, never nil; a subset
// of the input's fact ids, so within maxTrackFacts.
func replanFacts(c *netCtx, f foldedFacts) []string {
	byID := make(map[string]int, len(c.in.Facts))
	for i, x := range c.in.Facts {
		byID[x.ID] = i
	}
	asOf := c.asOfRow(nil)
	out := slices.Clone(f.Counted)
	for _, id := range c.in.Revision.TakenFacts {
		i, ok := byID[id]
		if !ok {
			continue
		}
		x := &c.in.Facts[i]
		dest, ok := stepDest(x)
		if !ok {
			continue
		}
		if !c.readPlaces()[dest] || (asOf != 0 && x.At <= asOf) {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	out = slices.Compact(out)
	if out == nil {
		out = []string{}
	}
	return out
}

// stepDest is the destination of a step fact (a step_done_manual or
// step_skipped naming a step and no job): place 0 for a buy step key
// (buyStepKey), to for a haul step key (haulStepKey). ok is false for any
// other fact, and for a step key that is not exactly one of the two forms.
func stepDest(x *TrackFact) (int64, bool) {
	if (x.Kind != "step_done_manual" && x.Kind != "step_skipped") || x.Step == "" || x.JobKey != "" {
		return 0, false
	}
	parts := strings.Split(x.Step, ":")
	switch {
	case parts[0] == "buy" && len(parts) == 2:
		t, err := strconv.ParseInt(parts[1], 10, 32)
		if err != nil || buyStepKey(int32(t)) != x.Step {
			return 0, false
		}
		return 0, true
	case parts[0] == "haul" && len(parts) == 4:
		t, err1 := strconv.ParseInt(parts[1], 10, 32)
		from, err2 := strconv.ParseInt(parts[2], 10, 64)
		to, err3 := strconv.ParseInt(parts[3], 10, 64)
		if err1 != nil || err2 != nil || err3 != nil || haulStepKey(int32(t), from, to) != x.Step {
			return 0, false
		}
		return to, true
	}
	return 0, false
}

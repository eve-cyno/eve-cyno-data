package industry

import (
	"maps"
	"slices"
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
	out.Facts = replanFacts(c.in, c.facts)
	return out
}

// replanFacts is TrackReplanBase.Facts: the step facts the fold counted
// (foldedFacts.Counted) and the revision's taken facts the input still
// has, whose work the base counts through the stock it was planned on (a
// later revision must not fold them either). Sorted, each id once, never
// nil; a subset of the input's fact ids, so within maxTrackFacts.
func replanFacts(in *TrackInput, f foldedFacts) []string {
	ids := make(map[string]bool, len(in.Facts))
	for _, x := range in.Facts {
		ids[x.ID] = true
	}
	out := slices.Clone(f.Counted)
	for _, id := range in.Revision.TakenFacts {
		if ids[id] {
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

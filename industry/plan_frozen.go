package industry

import "sort"

// PlanFrozen is the decisions a plan took that the live skills and the live
// blueprint snapshots would otherwise re-derive (ruling C13: the decisions
// are stored, never the skill levels). Track replays a revision from them,
// so a skill trained or a copy used up after the revision leaves its job
// ids, runs and inputs where they were.
//
// In PlanInput, a nil Frozen changes nothing and the plan returns no Frozen.
// A non-nil Frozen (even {}) makes the plan use each decision it holds,
// derive the rest as usual, and return every decision it took in
// PlanResult.Frozen, which is a fixed point: planning again with it, the
// claims as stock and the carried WIP gives the same decisions.
//
//   - Attempts maps an invention node (activity 8) to its attempts, in place
//     of the attempts the invention skills and the confidence give. A node
//     not named derives them.
//   - RunCaps maps a manufacturing or reaction node (activity 1 or 11) to
//     the run cap of each blueprint segment, in segment order (owned
//     original or copies, then the invented or assumed blueprint), in place
//     of the cap the split policy and the skills (the thirty-day cap) give.
//     A list whose length is not the node's segment count is not used, and
//     the node derives its caps.
//   - Blueprints, when non-nil, is the whole ownership the plan reads in
//     place of Snapshots.Blueprints: a blueprint it does not name is not
//     owned. It holds only what the plan used (C12: bounded by the plan's
//     demand, C13: levels, never item ids, places or the runs a copy has
//     left): per blueprint type, the original's levels when a node of the
//     plan uses it, or one entry per owned copy a node of the plan uses with
//     the runs it takes from that copy (recorded when the node's segments
//     are built, so a node blocked later keeps them; replay is
//     unaffected). A blueprint or a copy the plan does not use has no
//     entry. The levels are the raw ones of the snapshot; PlanInput.
//     Blueprints still overrides them.
//
// Every map is on the wire in the output, also when empty.
type PlanFrozen struct {
	Attempts   map[NodeKey]int64     `json:"attempts"`
	RunCaps    map[NodeKey][]int64   `json:"runCaps"`
	Blueprints map[int32]FrozenOwned `json:"blueprints"`
}

// FrozenOwned is what the plan used of one owned blueprint: the original
// (nil when no node of the plan uses one) or the copies a node of the plan
// uses, in snapshot order; never both, since an owned original makes every
// run of its node.
type FrozenOwned struct {
	Original *FrozenLevels `json:"original,omitempty"`
	Copies   []FrozenCopy  `json:"copies,omitempty"`
}

// FrozenLevels is the material and time efficiency of an owned original.
type FrozenLevels struct {
	ME int64 `json:"me"`
	TE int64 `json:"te"`
}

// FrozenCopy is one owned copy the plan uses: the runs the plan takes from
// it (at most the runs of the jobs it covers, not the runs it has left), and
// its levels.
type FrozenCopy struct {
	Runs int64 `json:"runs"`
	ME   int64 `json:"me"`
	TE   int64 `json:"te"`
}

// maxFrozenCopies bounds the copies of PlanFrozen.Blueprints together. Each
// maps to one owned copy of the snapshot, so it never exceeds the snapshot's
// own bound (a node blocked later with job_limit keeps its copies, and the
// copies of all nodes add up, so maxJobsPerNode would be too small).
const maxFrozenCopies = maxSnapBlueprints

// validateFrozen checks the shape of PlanInput.Frozen.
func validateFrozen(fz *PlanFrozen) error {
	if fz == nil {
		return nil
	}
	for _, k := range sortedNodeKeys(fz.Attempts) {
		if k.Activity != 8 {
			return badf("frozen.attempts[%d:%d] is not an invention node", k.Type, k.Activity)
		}
		if v := fz.Attempts[k]; v < 0 || v > maxDemand {
			return badf("frozen.attempts[%d:%d] %d out of range 0..%d", k.Type, k.Activity, v, int64(maxDemand))
		}
	}
	for _, k := range sortedNodeKeys(fz.RunCaps) {
		if k.Activity != 1 && k.Activity != 11 {
			return badf("frozen.runCaps[%d:%d] is not a manufacturing or reaction node", k.Type, k.Activity)
		}
		caps := fz.RunCaps[k]
		if len(caps) == 0 || len(caps) > maxJobsPerNode {
			return badf("frozen.runCaps[%d:%d] has %d caps, 1..%d", k.Type, k.Activity, len(caps), maxJobsPerNode)
		}
		for i, c := range caps {
			if c < 1 || c > maxDemand {
				return badf("frozen.runCaps[%d:%d][%d] %d out of range 1..%d", k.Type, k.Activity, i, c, int64(maxDemand))
			}
		}
	}
	bps := make([]int32, 0, len(fz.Blueprints))
	for bp := range fz.Blueprints {
		bps = append(bps, bp)
	}
	sort.Slice(bps, func(i, j int) bool { return bps[i] < bps[j] })
	copies := 0
	for _, bp := range bps {
		if bp <= 0 {
			return badf("frozen.blueprints: blueprint type id %d is not valid", bp)
		}
		o := fz.Blueprints[bp]
		if o.Original == nil && len(o.Copies) == 0 {
			return badf("frozen.blueprints[%d] names no original and no copy", bp)
		}
		if o.Original != nil && len(o.Copies) > 0 {
			return badf("frozen.blueprints[%d] names an original and copies; a plan uses one or the other", bp)
		}
		if o.Original != nil {
			if f, v, hi, ok := frozenLevels(o.Original.ME, o.Original.TE); !ok {
				return badf("frozen.blueprints[%d].original.%s %d out of range 0..%d", bp, f, v, hi)
			}
		}
		if copies += len(o.Copies); copies > maxFrozenCopies {
			return badf("frozen.blueprints: more than %d copies", maxFrozenCopies)
		}
		for i, c := range o.Copies {
			if c.Runs < 1 || c.Runs > maxDemand {
				return badf("frozen.blueprints[%d].copies[%d].runs %d out of range 1..%d", bp, i, c.Runs, int64(maxDemand))
			}
			if f, v, hi, ok := frozenLevels(c.ME, c.TE); !ok {
				return badf("frozen.blueprints[%d].copies[%d].%s %d out of range 0..%d", bp, i, f, v, hi)
			}
		}
	}
	return nil
}

// frozenLevels reports the first level out of range as (field, value,
// upper bound, false), so the caller formats the name only on the error
// path and valid input allocates no per-copy strings.
func frozenLevels(me, te int64) (string, int64, int64, bool) {
	if me < 0 || me > 10 {
		return "me", me, 10, false
	}
	if te < 0 || te > 20 {
		return "te", te, 20, false
	}
	return "", 0, 0, true
}

// ownedFrozen is the ownership PlanFrozen.Blueprints names, in the form
// initSnap builds from the snapshots.
func ownedFrozen(bps map[int32]FrozenOwned) map[int32]*ownedBP {
	out := make(map[int32]*ownedBP, len(bps))
	for bp, fo := range bps {
		o := &ownedBP{}
		if fo.Original != nil {
			o.bpo = &BlueprintSnap{Type: bp, ME: fo.Original.ME, TE: fo.Original.TE}
		}
		for _, c := range fo.Copies {
			o.copies = append(o.copies, BlueprintSnap{Type: bp, ME: c.ME, TE: c.TE, Runs: c.Runs, IsCopy: true})
		}
		out[bp] = o
	}
	return out
}

// frozenOriginal records in the frozen output that a job of the plan uses
// the owned original of blueprint bp, at its raw levels.
func (p *planner) frozenOriginal(bp int32, b *BlueprintSnap) {
	if p.fz == nil {
		return
	}
	fo := p.fz.Blueprints[bp]
	fo.Original = &FrozenLevels{ME: b.ME, TE: b.TE}
	p.fz.Blueprints[bp] = fo
}

// frozenCopy records in the frozen output that the plan takes runs runs
// from the owned copy c of blueprint bp (at most the runs it has left, never
// what it keeps), at its raw levels.
func (p *planner) frozenCopy(bp int32, c BlueprintSnap, runs int64) {
	if p.fz == nil || runs <= 0 {
		return
	}
	fo := p.fz.Blueprints[bp]
	fo.Copies = append(fo.Copies, FrozenCopy{Runs: runs, ME: c.ME, TE: c.TE})
	p.fz.Blueprints[bp] = fo
}

// frozenCaps is the frozen run caps of a node with n segments, or nil.
func (p *planner) frozenCaps(k NodeKey, n int) []int64 {
	if p.in.Frozen == nil {
		return nil
	}
	if caps := p.in.Frozen.RunCaps[k]; len(caps) == n {
		return caps
	}
	return nil
}

// frozenAttempts is the frozen attempts of an invention node.
func (p *planner) frozenAttempts(k NodeKey) (int64, bool) {
	if p.in.Frozen == nil {
		return 0, false
	}
	v, ok := p.in.Frozen.Attempts[k]
	return v, ok
}

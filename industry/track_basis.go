package industry

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// basisInfo is what trackBasis learned besides the basis plan.
type basisInfo struct {
	// Missing is a revision with no basis (written before 2.1.0): the basis
	// plan is the fallback on the live stock and the linked WIP.
	Missing bool
	// Live is the drift plan (10.3): the revision's input on the live stock
	// and the linked WIP, with no frozen decisions and without the decisions
	// the defaults took, so a node the user never chose follows the live data.
	// trackFold sets it once the links are known; trackBasis leaves it nil.
	Live *PlanResult
	// Warnings are the basis warnings: basis_missing, claims_not_ticked and
	// claim_beyond_demand.
	Warnings []PlanWarning
	// Jobs is the job list facts, matching and states work on: the basis
	// plan's jobs, and in the fallback the jobs planned before the links
	// (pass 1, what the revision showed), whose keys stay stable while the
	// basis plan, re-planned with the linked WIP (pass 2), renumbers its own.
	Jobs []PlanJob
	// KeyOf maps a pass-2 job id to the pass-1 key it stands for (passKeys);
	// nil with a basis or with no link.
	KeyOf map[string]string
}

// passKeys maps the fallback's pass-2 jobs to the pass-1 keys: per (type,
// activity), the k-th pass-2 job in ordinal order to the k-th pass-1 job not
// in linked, in ordinal order. A job left over on either side stays
// unmapped. Nil with no link (pass 2 is pass 1 then).
func passKeys(pass1, pass2 []PlanJob, linked map[string]WIPEntry) map[string]string {
	if len(linked) == 0 {
		return nil
	}
	group := func(jobs []PlanJob, skip map[string]WIPEntry) map[NodeKey][]*PlanJob {
		out := map[NodeKey][]*PlanJob{}
		for i := range jobs {
			j := &jobs[i]
			if _, ok := skip[j.ID]; ok {
				continue
			}
			k := NodeKey{Type: j.TypeID, Activity: ActivityID(j.Activity)}
			out[k] = append(out[k], j)
		}
		for _, js := range out {
			slices.SortFunc(js, func(a, b *PlanJob) int { return cmp.Compare(ordinalOf(a.ID), ordinalOf(b.ID)) })
		}
		return out
	}
	from, to := group(pass1, linked), group(pass2, nil)
	out := map[string]string{}
	for k, js := range to {
		for i, j := range js {
			if i < len(from[k]) {
				out[j.ID] = from[k][i].ID
			}
		}
	}
	return out
}

// relabelPlan renames the fallback's pass-2 jobs to the pass-1 keys, so the
// returned plan, the states, the records and the asks share one key space:
// each job in keyOf takes its pass-1 key; a job with no pass-1 key (pass 2
// planned more jobs of its node than pass 1 left unlinked, or a node pass 1
// did not have) takes a fresh key, per node in ordinal order, past the
// largest pass-1 ordinal of the node (max + 1, max + 2, ...), so it never
// reuses a linked key or a key a fact names. Both maps are monotone in the
// ordinal within a node, so the job order and every Need.Through stay valid.
// The job ids are renamed in Jobs, Nodes[].JobIDs, CriticalPath and the
// warnings' JobID (re-sorted); CoveredJobs already holds pass-1 keys. A nil
// keyOf (a basis, or no link) leaves the plan as it is.
func relabelPlan(plan *PlanResult, pass1 []PlanJob, keyOf map[string]string) {
	if keyOf == nil {
		return
	}
	maxOrd := map[string]int64{}
	for _, j := range pass1 {
		n := nodeOfJob(j.ID)
		maxOrd[n] = max(maxOrd[n], ordinalOf(j.ID))
	}
	rename := make(map[string]string, len(plan.Jobs))
	fresh := map[string][]string{}
	for _, j := range plan.Jobs {
		if k, ok := keyOf[j.ID]; ok {
			rename[j.ID] = k
			continue
		}
		n := nodeOfJob(j.ID)
		fresh[n] = append(fresh[n], j.ID)
	}
	for _, n := range sortedMapKeys(fresh) {
		ids := fresh[n]
		slices.SortFunc(ids, func(a, b string) int { return cmp.Compare(ordinalOf(a), ordinalOf(b)) })
		for i, id := range ids {
			rename[id] = n + ":" + strconv.FormatInt(maxOrd[n]+int64(i)+1, 10)
		}
	}
	to := func(id string) string {
		if k, ok := rename[id]; ok {
			return k
		}
		return id
	}
	for i := range plan.Jobs {
		plan.Jobs[i].ID = to(plan.Jobs[i].ID)
	}
	for i := range plan.Nodes {
		for k, id := range plan.Nodes[i].JobIDs {
			plan.Nodes[i].JobIDs[k] = to(id)
		}
	}
	for i, id := range plan.CriticalPath {
		plan.CriticalPath[i] = to(id)
	}
	if len(plan.Warnings) == 0 {
		return
	}
	ws := make(warnSet, len(plan.Warnings))
	for _, w := range plan.Warnings {
		w.JobID = to(w.JobID)
		ws[warnKey{w.Code, w.TypeID, w.JobID, w.Node, w.Detail}] = w
	}
	plan.Warnings = ws.sorted()
}

// nodeOfJob is the node key text of a job id: the id without its ordinal.
func nodeOfJob(id string) string {
	if i := strings.LastIndexByte(id, ':'); i >= 0 {
		return id[:i]
	}
	return id
}

// trackBasis plans the revision's basis (Track plan, option C): the stored
// input with the revision's frozen decisions, the claims as the only stock
// and the carried units as done WIP, on the live blueprints, prices, indices,
// skills and slots. linked is the WIP of the jobs the project linked; only
// the fallback and the drift plan read it.
func trackBasis(d *Data, in TrackInput, linked map[string]WIPEntry) (*PlanResult, basisInfo, error) {
	var info basisInfo
	warns := warnSet{}
	pin := copyPlanInput(in.Input)
	// The frozen decisions come from the basis only (TrackBasis): a Frozen
	// the caller left in the stored input is never replayed, neither with a
	// basis without frozen nor in the basis_missing fallback.
	pin.Frozen = nil
	snap := basisSnapshots(in, linked)
	if b := in.Revision.Basis; b != nil {
		pin.Frozen = copyFrozen(b.Frozen)
	} else {
		info.Missing = true
		warns.add("basis_missing", 0, "", "the revision has no basis (written before engine 2.1.0): its jobs are planned on the live stock and the linked jobs, so they can move")
	}
	plan, err := Plan(d, pin, snap)
	if err != nil {
		return nil, info, err
	}
	if b := in.Revision.Basis; b != nil {
		claimWarnings(warns, in.Input.StockPlaces, b.Claims, plan.StockTaken)
	}

	info.Warnings = warns.sorted()
	return plan, info, nil
}

// livePlan is the drift plan (basisInfo.Live): the revision's input with no
// frozen decisions and without the defaults' decisions, on the live snapshot
// and the linked WIP.
func livePlan(d *Data, in TrackInput, linked map[string]WIPEntry) (*PlanResult, error) {
	lin := copyPlanInput(in.Input)
	lin.Frozen = nil
	for k, dc := range lin.Decisions {
		if dc.DecidedBy == "default" {
			delete(lin.Decisions, k)
		}
	}
	return Plan(d, lin, liveSnapshots(in, linked))
}

// claimWarnings checks the claims against the basis plan, whose stockTaken
// is the fixed point of the claims (a plan takes at most what it needs): a
// claim at a place outside StockPlaces is never read (claims_not_ticked); a
// claim above what the plan took at its place is above the demand, or of a
// type the plan does not need (claim_beyond_demand).
func claimWarnings(warns warnSet, places []int64, claims, taken []StockClaim) {
	type pt struct {
		place int64
		typ   int32
	}
	got := make(map[pt]int64, len(taken))
	for _, c := range taken {
		got[pt{c.Place, c.TypeID}] += c.Quantity
	}
	for _, c := range claims {
		if c.Quantity == 0 {
			continue
		}
		if !slices.Contains(places, c.Place) {
			warns.add("claims_not_ticked", c.TypeID, "", fmt.Sprintf("a claim at place %d, which is not in stockPlaces, is not read", c.Place))
			continue
		}
		if n := got[pt{c.Place, c.TypeID}]; c.Quantity > n {
			warns.add("claim_beyond_demand", c.TypeID, "", fmt.Sprintf("the claim at place %d is %d units, the plan takes %d", c.Place, c.Quantity, n))
		}
	}
}

// liveSnapshots is the live snapshot of a Track call with the linked WIP:
// the blueprints, prices, indices, skills, slots and stock, each a copy,
// never the caller's (3.9).
func liveSnapshots(in TrackInput, linked map[string]WIPEntry) Snapshots {
	s := in.Snapshots
	return Snapshots{
		Stock:          copyNested(s.Stock),
		WIP:            maps.Clone(linked),
		Blueprints:     slices.Clone(s.Blueprints),
		Prices:         copyPrices(s.Prices),
		AdjustedPrices: maps.Clone(s.AdjustedPrices),
		Indices:        copyNested(s.Indices),
		Skills:         copySkillsMap(s.Skills),
		Slots:          maps.Clone(s.Slots),
	}
}

// basisSnapshots is the snapshot of the basis plan: the live one with the
// revision's claims as the stock and its carried units as the WIP. With no
// basis it is the live one, linked WIP included (the fallback).
func basisSnapshots(in TrackInput, linked map[string]WIPEntry) Snapshots {
	snap := liveSnapshots(in, linked)
	if b := in.Revision.Basis; b != nil {
		snap.Stock, snap.WIP = claimsSnapshot(b.Claims), carriedWIP(b.Carried)
	}
	return snap
}

// claimsSnapshot is the claims as stock; a zero claim is no stock.
func claimsSnapshot(cs []StockClaim) map[int64]map[int32]int64 {
	var out map[int64]map[int32]int64
	for _, c := range cs {
		if c.Quantity == 0 {
			continue
		}
		if out == nil {
			out = map[int64]map[int32]int64{}
		}
		if out[c.Place] == nil {
			out[c.Place] = map[int32]int64{}
		}
		out[c.Place][c.TypeID] = c.Quantity
	}
	return out
}

// carriedWIP is the carried units as done WIP, nothing delivered; a key
// with 0 units stays, so its ordinal is not reused.
func carriedWIP(c map[string]int64) map[string]WIPEntry {
	var out map[string]WIPEntry
	for _, k := range sortedMapKeys(c) {
		if out == nil {
			out = map[string]WIPEntry{}
		}
		out[k] = WIPEntry{Done: c[k]}
	}
	return out
}

// copyFrozen copies a PlanFrozen, nested maps and slices included.
func copyFrozen(f *PlanFrozen) *PlanFrozen {
	if f == nil {
		return nil
	}
	out := &PlanFrozen{Attempts: maps.Clone(f.Attempts)}
	if f.RunCaps != nil {
		out.RunCaps = make(map[NodeKey][]int64, len(f.RunCaps))
		for _, k := range sortedNodeKeys(f.RunCaps) {
			out.RunCaps[k] = slices.Clone(f.RunCaps[k])
		}
	}
	if f.Blueprints != nil {
		out.Blueprints = make(map[int32]FrozenOwned, len(f.Blueprints))
		for _, bp := range sortedMapKeys(f.Blueprints) {
			o := f.Blueprints[bp]
			if o.Original != nil {
				l := *o.Original
				o.Original = &l
			}
			o.Copies = slices.Clone(o.Copies)
			out.Blueprints[bp] = o
		}
	}
	return out
}

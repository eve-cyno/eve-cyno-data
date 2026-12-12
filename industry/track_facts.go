package industry

import (
	"cmp"
	"slices"
	"strconv"
)

// factMark is the latest mark a fact put on a step or a job. A step is
// "done" (Quantity the units done) or "skipped"; a job is "delivered" or
// "cancelled". At is the time of the fact that set it. Node is set on a job
// a node-level step_skipped cancelled: the node was skipped, so a restart
// cannot bring the job back (its consumers are blocked producer_skipped).
type factMark struct {
	State    string
	Quantity int64
	At       int64
	Node     bool
}

// foldedFacts is the state the facts leave (plan 3.1): the ESI job id linked
// to each job key, the marks on the steps (by step key) and the jobs (by job
// key), and the indices, in the sorted list, of the facts that were ignored.
// Counted is the ids, sorted, of every step fact the fold applied (not
// voided, not ignored, not taken) to a step whose mark ends "done": the
// facts whose done work the netting counts, a done one it replaced and a
// skip it overrode included (TrackReplanBase.Facts, since 2.3.0). The maps,
// Ignored and Counted are never nil. TakenCorrections is the indices, in the
// sorted list, of the corrections that name a taken fact and that no later
// correction voided (since 2.5.0); nil with none.
type foldedFacts struct {
	Links   map[string]int64
	Steps   map[string]factMark
	Jobs    map[string]factMark
	Ignored []int
	Counted []string

	TakenCorrections []int
}

// buyStepKey and haulStepKey are the step keys of a buy and a haul step.
func buyStepKey(t int32) string { return "buy:" + strconv.FormatInt(int64(t), 10) }

func haulStepKey(t int32, from, to int64) string {
	return "haul:" + strconv.FormatInt(int64(t), 10) + ":" + strconv.FormatInt(from, 10) + ":" + strconv.FormatInt(to, 10)
}

// foldFacts folds a project's facts over the basis list (plan 3.1, rules
// 1-8). jobs, buy and haul are the basis plan's jobs, buy list and haul list;
// carried is the basis WIP (basis.Carried, nil with none), whose keys a fact
// may name too (a link gives the overlay its row). A fact naming a job key or
// a step outside them is ignored. A fact whose id taken lists
// (revision.takenFacts, since 2.3.0) is skipped: it acts on nothing, voids
// nothing and is never ignored; it keeps its place in the sorted list, so the
// fact_ignored index of every other fact stays. The caller's facts are never
// written to.
func foldFacts(facts []TrackFact, taken []string, jobs []PlanJob, carried map[string]int64, buy []BuyItem, haul []HaulItem) foldedFacts {
	out := foldedFacts{Links: map[string]int64{}, Steps: map[string]factMark{}, Jobs: map[string]factMark{}, Ignored: []int{}, Counted: []string{}}
	skip := make(map[string]bool, len(taken))
	for _, id := range taken {
		skip[id] = true
	}

	// Rule 1: the facts fold in (at, id) order.
	fs := slices.Clone(facts)
	slices.SortStableFunc(fs, func(a, b TrackFact) int {
		return cmp.Or(cmp.Compare(a.At, b.At), cmp.Compare(a.ID, b.ID))
	})

	inList := make(map[string]bool, len(jobs))
	manual := map[string]bool{}
	for _, j := range jobs {
		inList[j.ID] = true
		if j.Facility == "" {
			manual[j.ID] = true
		}
	}
	for k := range carried {
		inList[k] = true
	}
	stepQty := map[string]int64{}
	for _, b := range buy {
		stepQty[buyStepKey(b.TypeID)] += b.Quantity
	}
	for _, h := range haul {
		stepQty[haulStepKey(h.TypeID, h.From, h.To)] += h.Quantity
	}

	ignored := map[int]bool{}

	// Rule 2: a correction voids the fact its ref names, which must be a
	// strictly earlier fact in the sorted list (so no cycle); a correction of
	// a correction restores the original. Walking from the last fact, a
	// correction acts only when no later correction voided it.
	pos := make(map[string]int, len(fs))
	for i, f := range fs {
		pos[f.ID] = i
	}
	target := make([]int, len(fs))
	for i, f := range fs {
		target[i] = -1
		if f.Kind != "correction" || skip[f.ID] {
			continue
		}
		if k, ok := pos[f.Ref]; ok && k < i {
			target[i] = k
		} else {
			ignored[i] = true
		}
	}
	voided := make([]bool, len(fs))
	for i := len(fs) - 1; i >= 0; i-- {
		if !voided[i] && target[i] >= 0 {
			voided[target[i]] = true
		}
	}
	for i := range fs {
		if !voided[i] && target[i] >= 0 && skip[fs[target[i]].ID] {
			out.TakenCorrections = append(out.TakenCorrections, i)
		}
	}

	byESI := map[int64]string{}
	markJob := func(key string, m factMark) { out.Jobs[key] = m }
	stepFacts := map[string][]string{}
	for i, f := range fs {
		if voided[i] || f.Kind == "correction" || skip[f.ID] {
			continue
		}
		// Rule 8: a job key outside the basis list is ignored.
		if f.JobKey != "" && !inList[f.JobKey] {
			ignored[i] = true
			continue
		}
		switch f.Kind {
		case "job_linked":
			// Rule 3: a later link of a key replaces it; a link of an ESI job
			// id linked to another key moves it.
			if f.JobKey == "" || f.ESIJobID == 0 {
				ignored[i] = true
				continue
			}
			if old, ok := out.Links[f.JobKey]; ok {
				delete(byESI, old)
			}
			if other, ok := byESI[f.ESIJobID]; ok {
				delete(out.Links, other)
			}
			out.Links[f.JobKey] = f.ESIJobID
			byESI[f.ESIJobID] = f.JobKey
		case "job_unlinked":
			// Rule 4.
			if f.JobKey == "" {
				ignored[i] = true
				continue
			}
			if old, ok := out.Links[f.JobKey]; ok {
				delete(byESI, old)
				delete(out.Links, f.JobKey)
			}
		case "step_done_manual", "step_skipped":
			// Rules 5 and 6: a step, or a job, never both.
			switch {
			case f.Step != "" && f.JobKey != "":
				ignored[i] = true
			case f.Step != "":
				q, ok := stepQty[f.Step]
				if !ok {
					ignored[i] = true
					continue
				}
				stepFacts[f.Step] = append(stepFacts[f.Step], f.ID)
				if f.Kind == "step_skipped" {
					out.Steps[f.Step] = factMark{State: "skipped", At: f.At}
					continue
				}
				// A done quantity is clamped to 0..the step's quantity: 0 is
				// done with nothing moved (the rest stays pending), and more
				// than the step asked moves only the step's quantity (the
				// surplus is the stock read's business, not the plan's).
				if f.Quantity != nil {
					q = min(max(*f.Quantity, 0), q)
				}
				out.Steps[f.Step] = factMark{State: "done", Quantity: q, At: f.At}
			case f.JobKey != "":
				// A step_done_manual delivers only a PI or manual job (no
				// facility, plan 3.1 rule 5 and 3.3 row 2): a job at a
				// facility, or a basis WIP key, is ESI's to deliver, and a
				// row ESI no longer lists is delivered by delivered_seen
				// (rule 7).
				switch {
				case f.Kind == "step_skipped":
					markJob(f.JobKey, factMark{State: "cancelled", At: f.At})
				case manual[f.JobKey]:
					markJob(f.JobKey, factMark{State: "delivered", At: f.At})
				default:
					ignored[i] = true
				}
			case f.Kind == "step_skipped" && f.NodeKey != "":
				var nk NodeKey
				if nk.UnmarshalText([]byte(f.NodeKey)) != nil {
					ignored[i] = true
					continue
				}
				n := 0
				for _, j := range jobs {
					if j.TypeID == nk.Type && j.Activity == int8(nk.Activity) {
						markJob(j.ID, factMark{State: "cancelled", At: f.At, Node: true})
						n++
					}
				}
				if n == 0 {
					ignored[i] = true
				}
			default:
				ignored[i] = true
			}
		case "delivered_seen":
			// Rule 7.
			if f.JobKey == "" {
				ignored[i] = true
				continue
			}
			markJob(f.JobKey, factMark{State: "delivered", At: f.At})
		}
	}
	for i := range fs {
		if ignored[i] {
			out.Ignored = append(out.Ignored, i)
		}
	}
	for k, ids := range stepFacts {
		if out.Steps[k].State == "done" {
			out.Counted = append(out.Counted, ids...)
		}
	}
	slices.Sort(out.Counted)
	return out
}

// basisCarried is the revision's basis WIP, nil with no basis.
func basisCarried(in TrackInput) map[string]int64 {
	if in.Revision.Basis == nil {
		return nil
	}
	return in.Revision.Basis.Carried
}

// linkedWIP is the WIP of the linked jobs: each linked job of the list as
// done units of its product, delivered too when a fact marked it delivered;
// a cancelled job feeds nothing. The place stays unset (the sync owns it).
// Nil with no link.
func linkedWIP(jobs []PlanJob, f foldedFacts) map[string]WIPEntry {
	var out map[string]WIPEntry
	for _, j := range jobs {
		if _, ok := f.Links[j.ID]; !ok {
			continue
		}
		m := f.Jobs[j.ID]
		if m.State == "cancelled" {
			continue
		}
		var e WIPEntry
		for _, o := range j.Outputs {
			if o.TypeID == j.TypeID {
				e.Done += o.Quantity
			}
		}
		if m.State == "delivered" {
			e.Delivered = e.Done
		}
		if out == nil {
			out = map[string]WIPEntry{}
		}
		out[j.ID] = e
	}
	return out
}

// trackPlans is the basis plan and the drift plan (info.Live) of a Track
// call with the links the facts and the matching made.
func trackPlans(d *Data, in TrackInput) (*PlanResult, basisInfo, error) {
	r, err := trackCore(d, in)
	if err != nil {
		return nil, basisInfo{}, err
	}
	return r.plan, r.info, nil
}

// trackFold plans the basis with no link, folds the facts over its list,
// matches the job rows to the jobs left open, then re-plans with the linked
// WIP of both: with a basis only the drift plan reads it; with none (the
// fallback) the basis plan reads it too, so the linked jobs leave its job
// list and become WIP. info.Jobs is the list the facts and the matching
// worked on (pass 1) and info.KeyOf maps the re-planned jobs to its keys;
// the returned plan carries those keys (relabelPlan). info.Live stays nil:
// the drift plan needs the netting (trackCore).
func trackFold(d *Data, in TrackInput) (*PlanResult, basisInfo, foldedFacts, trackMatch, error) {
	plan, info, err := trackBasis(d, in, nil)
	if err != nil {
		return nil, info, foldedFacts{}, trackMatch{}, err
	}
	info.Jobs = plan.Jobs
	f := foldFacts(in.Facts, in.Revision.TakenFacts, plan.Jobs, basisCarried(in), plan.BuyList, plan.HaulList)
	m := matchJobs(plan.Jobs, f, in)
	all := f
	all.Links = make(map[string]int64, len(m.Links))
	for k, l := range m.Links {
		all.Links[k] = l.ESIJobID
	}
	linked := linkedWIP(plan.Jobs, all)
	if linked != nil && in.Revision.Basis == nil {
		pass1 := plan.Jobs
		plan, info, err = trackBasis(d, in, linked)
		if err != nil {
			return nil, info, f, m, err
		}
		info.Jobs, info.KeyOf = pass1, passKeys(pass1, plan.Jobs, linked)
		relabelPlan(plan, pass1, info.KeyOf)
	}
	return plan, info, f, m, nil
}

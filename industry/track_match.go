package industry

import (
	"cmp"
	"slices"
	"strconv"
)

// trackLink is the ESI job linked to a job key, and what linked it: "fact"
// (a job_linked fact) or "match" (this Track call, plan 3.2).
type trackLink struct {
	ESIJobID int64
	By       string
}

// trackMatch is what matchJobs decided: the links of the job list (the fact
// links and the automatic ones), the job_linked records the plugin appends
// for the automatic ones, the questions, the unmatched running rows
// (ascending) and the job_activity_unknown warnings. Links is never nil.
// UnmatchedNodes is the node key text of each unmatched row (same order):
// the node of the first job of the list the row fits.
type trackMatch struct {
	Links          map[string]trackLink
	Records        []TrackRecord
	Asks           []TrackAsk
	Unmatched      []int64
	UnmatchedNodes []string
	Warnings       []PlanWarning
}

// trackProduct is the product an ESI job row of a plan job's activity shows
// (rule 2), one entry per activity. Manufacturing and reactions are pinned by
// the fixtures. The others are UNVERIFIED against a live ESI row (Q3, Q4):
// the product a copy or an ME/TE research job reports is taken to be the
// blueprint type itself, and that of an invention job the T2 blueprint type
// it makes; the runs of an invention row are the attempts, as the plan job's.
// Every plan job keeps that type as its TypeID. PI (activity 0) has no row.
var trackProducts = map[int8]func(PlanJob) int32{
	1:  func(j PlanJob) int32 { return j.TypeID }, // manufacturing: the product
	11: func(j PlanJob) int32 { return j.TypeID }, // reaction (ESI 9): the product
	3:  func(j PlanJob) int32 { return j.TypeID }, // TE research: the blueprint (UNVERIFIED, Q3)
	4:  func(j PlanJob) int32 { return j.TypeID }, // ME research: the blueprint (UNVERIFIED, Q3)
	5:  func(j PlanJob) int32 { return j.TypeID }, // copy: the blueprint (UNVERIFIED, Q3)
	8:  func(j PlanJob) int32 { return j.TypeID }, // invention: the T2 blueprint (UNVERIFIED, Q4)
}

func trackProduct(act int8) (func(PlanJob) int32, bool) {
	f, ok := trackProducts[act]
	return f, ok
}

// facilityMatch is rule 3 (C2): with a structure id in the profile, the row's
// facility must be it; else the row's facility must be in Places, in the
// profile's system and of its structure type. A facility Places lacks, or a
// profile with no system to compare, is a candidate the user must confirm
// (unknown).
func facilityMatch(p Facility, fac int64, places map[int64]TrackPlace) (ok, unknown bool) {
	if p.PlaceID != 0 {
		return fac == p.PlaceID, false
	}
	pl, known := places[fac]
	if !known {
		return true, true
	}
	if pl.StructureTypeID != p.StructureTypeID {
		return false, false
	}
	if p.SystemID == 0 {
		return true, true
	}
	return pl.SystemID == p.SystemID, false
}

// matchCand is one candidate row of a job.
type matchCand struct {
	row     int64
	exact   bool // same runs, facility known
	unknown bool // facility unknown
}

// matchJobs links the job list's open jobs to the ESI job rows (plan 3.2).
// A row is a candidate of a job when its activity (ESI 9 read as 11), its
// blueprint and product, and its facility fit the job (rules 1-3), it
// started at or after the revision (4), it is not cancelled or reverted (5),
// no fact and no other project linked it (6), it is the character's or a
// counted character installed it (7), and none of those fields is nil (8).
// An exact candidate has the job's runs and a known facility. Identical jobs
// (same node, blueprint, runs and facility) decide together: N exact rows,
// exact for no job outside the group, for at least N of them link by
// ascending row id to ascending ordinal. A row that is only an other_runs
// candidate of an outside job does not block, so a batch of 40-run jobs and
// a 27-run remainder links every row; every other job with a candidate not
// linked by this rule asks. Every
// decision reads the candidate sets only, so the order of the rows and of
// the jobs does not change the result.
func matchJobs(jobs []PlanJob, f foldedFacts, in TrackInput) trackMatch {
	out := trackMatch{Links: make(map[string]trackLink, len(f.Links))}
	for k, id := range f.Links {
		out.Links[k] = trackLink{ESIJobID: id, By: "fact"}
	}
	taken := make(map[int64]bool, len(f.Links)+len(in.LinkedElsewhere))
	for _, id := range f.Links {
		taken[id] = true
	}
	elsewhere := make(map[int64]bool, len(in.LinkedElsewhere))
	for _, id := range in.LinkedElsewhere {
		taken[id], elsewhere[id] = true, true
	}

	// The rows that count, with their plan activity.
	type row struct {
		TrackJob
		act int8
	}
	warns := warnSet{}
	rows := make([]row, 0, len(in.Jobs))
	for _, r := range in.Jobs {
		// Rule 7: ignored entirely, not even warned about.
		if r.Holder == "corporation" && !r.InstalledByCountedCharacter {
			continue
		}
		act, ok := ActivityFromESI(r.Activity)
		if !ok {
			warns.add("job_activity_unknown", 0, "", "job "+strconv.FormatInt(r.JobID, 10))
			continue
		}
		rows = append(rows, row{r, act})
	}
	slices.SortFunc(rows, func(a, b row) int { return cmp.Compare(a.JobID, b.JobID) })

	// The open jobs: not linked by a fact, not marked by one, with a row
	// product.
	open := make([]*PlanJob, 0, len(jobs))
	for i := range jobs {
		j := &jobs[i]
		if _, ok := f.Links[j.ID]; ok {
			continue
		}
		if s := f.Jobs[j.ID].State; s == "cancelled" || s == "delivered" {
			continue
		}
		if _, ok := trackProduct(j.Activity); !ok {
			continue
		}
		open = append(open, j)
	}
	slices.SortFunc(open, func(a, b *PlanJob) int {
		if jobKeyLess(a, b) {
			return -1
		}
		if jobKeyLess(b, a) {
			return 1
		}
		return 0
	})

	// fits is rules 1 and 2: the row is of the job's node.
	fits := func(j *PlanJob, r *row) bool {
		if r.BlueprintTypeID == nil || r.ProductTypeID == nil || r.act != j.Activity {
			return false
		}
		prod, _ := trackProduct(j.Activity)
		return *r.BlueprintTypeID == j.BlueprintTypeID && *r.ProductTypeID == prod(*j)
	}

	cands := make(map[string][]matchCand, len(open))
	candOf := map[int64][]string{}  // row -> the jobs it is a candidate of
	exactOf := map[int64][]string{} // row -> the jobs it is an exact candidate of
	for _, j := range open {
		p := profileOf(&in.Input, j.Facility)
		floor := jobFloor(in.Revision, j.ID)
		for i := range rows {
			r := &rows[i]
			if r.Runs == nil || r.StartAt == nil || r.FacilityID == nil || // rule 8
				*r.StartAt < floor || // rule 4
				r.Status == "cancelled" || r.Status == "reverted" || // rule 5
				taken[r.JobID] || // rule 6
				!fits(j, r) {
				continue
			}
			ok, unknown := facilityMatch(p, *r.FacilityID, in.Places)
			if !ok {
				continue
			}
			exact := !unknown && *r.Runs == j.Runs
			cands[j.ID] = append(cands[j.ID], matchCand{row: r.JobID, exact: exact, unknown: unknown})
			candOf[r.JobID] = append(candOf[r.JobID], j.ID)
			if exact {
				exactOf[r.JobID] = append(exactOf[r.JobID], j.ID)
			}
		}
	}

	// Identical jobs decide together; jobs with different floors are not
	// identical, so a row exact for both is shared and both ask.
	type ident struct {
		typ   int32
		act   int8
		bp    int32
		runs  int64
		fac   string
		floor int64
	}
	groups := map[ident][]*PlanJob{}
	var order []ident
	for _, j := range open {
		k := ident{j.TypeID, j.Activity, j.BlueprintTypeID, j.Runs, j.Facility, jobFloor(in.Revision, j.ID)}
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], j)
	}
	assigned := map[int64]bool{}
	matched := map[string]int64{}
	for _, k := range order {
		g := groups[k]
		var exact []int64
		for _, c := range cands[g[0].ID] {
			if c.exact {
				exact = append(exact, c.row)
			}
		}
		if len(exact) > len(g) {
			continue
		}
		member := map[string]bool{}
		for _, j := range g {
			member[j.ID] = true
		}
		// Only an exact candidate of an outside job blocks: a row with other
		// runs for it (a 40-run row for a 27-run remainder) does not.
		shared := false
		for _, r := range exact {
			for _, id := range exactOf[r] {
				if !member[id] {
					shared = true
				}
			}
		}
		if shared {
			continue
		}
		for i, r := range exact { // ascending row id to ascending ordinal
			assigned[r], matched[g[i].ID] = true, r
		}
	}

	// The records and the asks, in job order.
	for _, j := range open {
		if r, ok := matched[j.ID]; ok {
			out.Links[j.ID] = trackLink{ESIJobID: r, By: "match"}
			out.Records = append(out.Records, TrackRecord{Kind: "job_linked", JobKey: j.ID, ESIJobID: r, At: in.Now})
			continue
		}
		var ids []int64
		var several, unknown bool
		for _, c := range cands[j.ID] {
			if assigned[c.row] {
				continue
			}
			ids = append(ids, c.row)
			several = several || c.exact
			unknown = unknown || c.unknown
		}
		if len(ids) == 0 {
			continue
		}
		reason := "other_runs"
		switch {
		case several:
			reason = "several"
		case unknown:
			reason = "facility_unknown"
		}
		out.Asks = append(out.Asks, TrackAsk{JobKey: j.ID, Reason: reason, Candidates: ids})
	}
	// The unmatched running rows: in no candidate set, of a node of the
	// list, running.
	linkedRow := map[int64]bool{}
	for _, l := range out.Links {
		linkedRow[l.ESIJobID] = true
	}
	for i := range rows {
		r := &rows[i]
		if (r.Status != "active" && r.Status != "paused") || linkedRow[r.JobID] || elsewhere[r.JobID] || len(candOf[r.JobID]) > 0 {
			continue
		}
		for k := range jobs {
			j := &jobs[k]
			if _, ok := trackProduct(j.Activity); ok && fits(j, r) {
				out.Unmatched = append(out.Unmatched, r.JobID)
				out.UnmatchedNodes = append(out.UnmatchedNodes, nodeOfJob(j.ID))
				break
			}
		}
	}
	if len(warns) > 0 {
		out.Warnings = warns.sorted()
	}
	return out
}

// jobFloor is the job's matching floor for rule 4: its jobFloors entry when
// present, else the revision's createdAt.
func jobFloor(rev TrackRevision, key string) int64 {
	if f, ok := rev.JobFloors[key]; ok {
		return f
	}
	return rev.CreatedAt
}

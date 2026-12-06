package industry

import "strconv"

// jobStateOut is what jobStates decided: one state per job of the list, in
// list order; the delivered_seen records the caller should append (a row
// that says delivered with no fact behind it), in list order; and the
// linked_job_missing warnings. Skipped is internal (never on the wire): per
// job, whether a node-level step_skipped cancelled it (action replan), so
// trackSchedule does not restart it.
type jobStateOut struct {
	States   []TrackJobState
	Records  []TrackRecord
	Warnings []PlanWarning
	Skipped  []bool
}

// The blocked reasons (plan 3.3 row 5) and their actions: jobStates sets
// the producer ones, the netting (netJobs) the others.
const (
	reasonProducerCancelled = "producer_cancelled"
	reasonProducerSkipped   = "producer_skipped"
	reasonInputShort        = "input_short"
	reasonReservedElsewhere = "reserved_elsewhere"
	reasonNoBlueprint       = "no_blueprint"
	reasonNodeBlocked       = "node_blocked"
)

var blockedAction = map[string]string{
	reasonProducerCancelled: "restart",
	reasonProducerSkipped:   "replan",
	reasonInputShort:        "buy",
	reasonReservedElsewhere: "change_priority",
	reasonNoBlueprint:       "buy_instead",
	reasonNodeBlocked:       "replan",
}

// jobStates is plan 3.3 rows 1-4 and the link-based part of row 5, per job
// of the list (the list facts and matching worked on), first match wins:
//
//  1. cancelled: a step_skipped fact on the job or its node, or the linked
//     row is cancelled or reverted; the action is replan when a node-level
//     step_skipped cancelled it (since 2.3.0), else restart.
//  2. delivered: a delivered_seen or step_done_manual fact (the only way a
//     PI or manual job is delivered: it is never matched), or the linked row
//     is delivered; a row with no fact behind it adds a delivered_seen
//     record at now.
//  3. ready: the linked row is ready, or active with endAt <= now.
//  4. running: the linked row is active or paused (paused set). A link
//     whose row is not in jobs (a fact link to a job ESI no longer lists)
//     stays running and warns linked_job_missing; a row of a status outside
//     ESI's six reads as running too, since the job exists.
//  5. blocked, the link-based part: a job no link and no fact decided whose
//     Needs prefix holds a cancelled job, or a job blocked by this rule, is
//     blocked: producer_skipped (replan) when that job's node was skipped,
//     else producer_cancelled (restart); a skip wins, as a restart cannot
//     bring a skipped node back.
//
// Every other job is left with no state: the netting (netJobs, rows 5-7)
// makes it planned, blocked or materials_ready. links and the fact marks are keyed by the
// list's job keys; rows may come in any order.
func jobStates(jobs []PlanJob, links map[string]trackLink, f foldedFacts, rows []TrackJob, now int64) jobStateOut {
	byID := make(map[int64]*TrackJob, len(rows))
	for i := range rows {
		byID[rows[i].JobID] = &rows[i]
	}
	var out jobStateOut
	warns := warnSet{}
	out.States = make([]TrackJobState, len(jobs))
	// skipped marks the jobs cancelled by a node skip, for row 1's replan
	// action and row 5; as out.Skipped it also feeds trackSchedule (a
	// node-skipped job takes 0 s).
	skipped := make([]bool, len(jobs))
	for i, j := range jobs {
		s := TrackJobState{ID: j.ID}
		mark := f.Jobs[j.ID]
		l, isLinked := links[j.ID]
		var row *TrackJob
		if isLinked {
			s.ESIJobID, s.LinkedBy = l.ESIJobID, l.By
			row = byID[l.ESIJobID]
			if row != nil && row.EndAt != nil {
				s.EndAt = *row.EndAt
			}
		}
		status := ""
		if row != nil {
			status = row.Status
		}
		switch {
		case mark.State == "cancelled" || status == "cancelled" || status == "reverted":
			skipped[i] = mark.State == "cancelled" && mark.Node
			s.State, s.Action = "cancelled", "restart"
			if skipped[i] { // the node was skipped: a restart cannot bring it back
				s.Action = "replan"
			}
		case mark.State == "delivered":
			s.State = "delivered"
		case status == "delivered":
			s.State = "delivered"
			out.Records = append(out.Records, TrackRecord{Kind: "delivered_seen", JobKey: j.ID, ESIJobID: l.ESIJobID, At: now})
		case status == "ready" || status == "active" && row.EndAt != nil && *row.EndAt <= now:
			s.State = "ready"
		case row != nil:
			s.State, s.Paused = "running", status == "paused"
		case isLinked:
			s.State = "running"
			warns.add("linked_job_missing", j.TypeID, j.ID, "job "+strconv.FormatInt(l.ESIJobID, 10))
		}
		out.States[i] = s
	}
	blockByProducers(jobs, out.States, skipped)
	out.Skipped = skipped
	out.Warnings = warns.sorted()
	return out
}

// blockByProducers sets row 5's link-based part on the jobs with no state
// yet: a job whose Needs prefix (the producer node's jobs 0..Through, in
// list order) holds a cancelled job or a job this rule blocked. It reads the
// list's Needs only, so it walks the producers depth first with a memo; a
// need the list does not carry blocks nothing, and a cycle (never planned)
// is cut where it closes.
func blockByProducers(jobs []PlanJob, states []TrackJobState, skipped []bool) {
	prod := producerJobs(jobs)
	// rank is the reason a job hands its consumers: 0 none, 1 cancelled,
	// 2 skipped.
	const (
		unseen = iota - 1
		none
		cancelled
		skip
	)
	rank := make([]int, len(jobs))
	for i := range rank {
		rank[i] = unseen
	}
	var visit func(i int) int
	visit = func(i int) int {
		if rank[i] != unseen {
			return rank[i]
		}
		switch states[i].State {
		case "cancelled":
			rank[i] = cancelled
			if skipped[i] {
				rank[i] = skip
			}
			return rank[i]
		case "":
		default:
			rank[i] = none
			return none
		}
		rank[i] = none // cuts a cycle
		r := none
		for _, nd := range jobs[i].Needs {
			l := prod[nd.Node]
			if nd.Through < 0 || nd.Through >= len(l) {
				continue
			}
			for _, p := range l[:nd.Through+1] {
				r = max(r, visit(p))
			}
		}
		rank[i] = r
		switch r {
		case cancelled:
			states[i].State, states[i].Reason = "blocked", reasonProducerCancelled
		case skip:
			states[i].State, states[i].Reason = "blocked", reasonProducerSkipped
		}
		if r != none {
			states[i].Action = blockedAction[states[i].Reason]
		}
		return r
	}
	for i := range jobs {
		visit(i)
	}
}

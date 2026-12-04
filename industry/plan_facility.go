package industry

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// The reserved facility profile ids: the Manufacturing and Reactions fields
// of PlanInput, the defaults of every node.
const (
	profileManufacturing = "manufacturing"
	profileReactions     = "reactions"
)

// profileIDPattern is the form of a profile id in PlanInput.Facilities.
var profileIDPattern = regexp.MustCompile(`^[A-Za-z0-9_:-]{1,64}$`)

// assignActivities are the activities a selector may name: the ones that run
// at a facility (PI, activity 0, has none).
var assignActivities = map[int64]bool{1: true, 3: true, 4: true, 5: true, 8: true, 11: true}

// assignment is PlanInput.Assign parsed: the profile id per node key, per
// type group and per activity.
type assignment struct {
	node  map[NodeKey]string
	group map[int32]string
	act   map[ActivityID]string
}

// profileIDs returns the ids of in.Facilities in sorted order, or the
// bad-input error of the first id that does not match profileIDPattern or is
// reserved. The error names the id by its index, never by its text.
func profileIDs(in PlanInput) ([]string, error) {
	ids := make([]string, 0, len(in.Facilities))
	for id := range in.Facilities {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for i, id := range ids {
		if id == profileManufacturing || id == profileReactions {
			return nil, badf("facilities[%d]: the profile id is reserved (manufacturing, reactions)", i)
		}
		if !profileIDPattern.MatchString(id) {
			return nil, badf("facilities[%d]: the profile id does not match %s", i, profileIDPattern.String())
		}
	}
	return ids, nil
}

// canonInt parses a positive decimal in canonical form: no sign, no leading
// zero, so that two selectors of one level never name the same thing.
func canonInt(s string, bits int) (int64, bool) {
	v, err := strconv.ParseInt(s, 10, bits)
	if err != nil || v <= 0 || strconv.FormatInt(v, 10) != s {
		return 0, false
	}
	return v, true
}

// parseAssign checks and parses in.Assign. A malformed selector, a selector
// that names what another of its level already names, and a profile id that
// is neither reserved nor in in.Facilities are bad input; the error names the
// entry by its index in sorted order, never by its text.
func parseAssign(in PlanInput) (assignment, error) {
	a := assignment{node: map[NodeKey]string{}, group: map[int32]string{}, act: map[ActivityID]string{}}
	sels := make([]string, 0, len(in.Assign))
	for s := range in.Assign {
		sels = append(sels, s)
	}
	sort.Strings(sels)
	dup := func(i int) error {
		return badf("assign[%d]: the selector names what another selector of its level names", i)
	}
	for i, sel := range sels {
		prof := in.Assign[sel]
		if _, ok := in.Facilities[prof]; !ok && prof != profileManufacturing && prof != profileReactions {
			return a, badf("assign[%d]: the profile is neither reserved nor in facilities", i)
		}
		bad := badf("assign[%d]: the selector is none of activity:<id>, group:<groupId>, node:<typeId>:<activity>", i)
		kind, rest, _ := strings.Cut(sel, ":")
		switch kind {
		case "activity":
			v, ok := canonInt(rest, 8)
			if !ok || !assignActivities[v] {
				return a, bad
			}
			if _, seen := a.act[ActivityID(v)]; seen {
				return a, dup(i)
			}
			a.act[ActivityID(v)] = prof
		case "group":
			v, ok := canonInt(rest, 32)
			if !ok {
				return a, bad
			}
			if _, seen := a.group[int32(v)]; seen {
				return a, dup(i)
			}
			a.group[int32(v)] = prof
		case "node":
			ts, as, ok := strings.Cut(rest, ":")
			t, tok := canonInt(ts, 32)
			v, aok := canonInt(as, 8)
			if !ok || !tok || !aok || !assignActivities[v] {
				return a, bad
			}
			k := NodeKey{int32(t), ActivityID(v)}
			if _, seen := a.node[k]; seen {
				return a, dup(i)
			}
			a.node[k] = prof
		default:
			return a, bad
		}
	}
	return a, nil
}

// profile is the facility of a profile id: the reserved ids are the
// Manufacturing and Reactions fields, any other id its entry in Facilities.
// The ids are checked by validate, so an unknown id does not reach here
// except the empty id of a job with no facility (PI), which gets the zero
// Facility.
func (p *planner) profile(id string) Facility { return profileOf(&p.in, id) }

// profileOf is planner.profile on an input: Track reads a job's facility
// with it.
func profileOf(in *PlanInput, id string) Facility {
	switch id {
	case profileManufacturing:
		return in.Manufacturing
	case profileReactions:
		return in.Reactions
	}
	return in.Facilities[id]
}

// facilityFor is the one resolver of the facility a node runs at: its node
// selector, else the selector of its type's group, else the selector of its
// activity, else reactions for activity 11 and manufacturing for the rest.
// The group of an invention, copy or research node is the group of its
// blueprint type. Every reader of a facility (terms, validation, service
// rules, fees, the stock place) goes through it or through the
// PlanJob.Facility it set.
func (p *planner) facilityFor(gn GraphNode) (string, Facility) {
	id := p.facilityID(gn)
	return id, p.profile(id)
}

func (p *planner) facilityID(gn GraphNode) string {
	if id, ok := p.asg.node[gn.Key()]; ok {
		return id
	}
	if tr, ok := p.d.types[gn.TypeID]; ok {
		if id, ok := p.asg.group[tr.Group]; ok {
			return id
		}
	}
	if id, ok := p.asg.act[gn.Activity]; ok {
		return id
	}
	if gn.Activity == 11 {
		return profileReactions
	}
	return profileManufacturing
}

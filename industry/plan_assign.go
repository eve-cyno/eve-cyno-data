package industry

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

// AssistPin fixes a job, a node or a stage to a character, and optionally
// sets the earliest start of each of its jobs (spec 11).
type AssistPin struct {
	// Target is a job id "<typeId>:<activity>:<ordinal>", a node key
	// "<typeId>:<activity>" or a stage name (stageNames).
	Target      string `json:"target"`
	CharacterID int64  `json:"characterId"`
	// StartAfter is the earliest start in seconds from the plan's start
	// (0..maxReadyAt); 0 sets none.
	StartAfter int64 `json:"startAfter,omitempty"`
}

// maxAssistPins bounds the pins of one input, maxAssignmentUnits the entries
// of assignmentUnit. Past either, the whole list is ignored with a warning.
const (
	maxAssistPins      = 10_000
	maxAssignmentUnits = 10_000
)

// stageNames is the C8 stage list, in the order the plugin shows it today.
var stageNames = []string{"invention", "pi", "reactions", "components", "capital-components", "hull-assembly"}

// isStage says whether s is one of stageNames.
func isStage(s string) bool { return slices.Contains(stageNames, s) }

// stageOf is the C8 stage of a node (D3): the engine is the only source of
// stages. It matches the plugin's labels.ts stage code (desktop d826de1d):
// invention and copy nodes are invention; reactions are reactions; a
// schematic is pi only under the plan-global PI policy "planned";
// manufacturing at depth 0 is hull-assembly, in groups 873 and 913
// capital-components, in groups 334, 332 and 1136 or category 6 components.
// Anything else has no stage ("").
func stageOf(n *PlanNode, pi PIPolicy) string {
	switch n.Kind {
	case KindInvention, KindCopy:
		return "invention"
	case KindReaction:
		return "reactions"
	case KindSchematic:
		if pi == PIPlanned {
			return "pi"
		}
		return ""
	case KindManufacturing:
		switch {
		case n.Depth == 0:
			return "hull-assembly"
		case n.GroupID == 873 || n.GroupID == 913:
			return "capital-components"
		case n.GroupID == 334 || n.GroupID == 332 || n.GroupID == 1136 || n.CategoryID == 6:
			return "components"
		}
	}
	return ""
}

// decodePins decodes assistPins strictly and all or nothing (D7): a value
// that is not a JSON array of pins, an unknown field, more than
// maxAssistPins pins, a characterId <= 0, a startAfter outside 0..maxReadyAt
// or an empty target drops every pin with one assist_pins_invalid warning.
// An absent value is no pins and no warning. The detail names an index or a
// kind, never caller text.
func decodePins(raw json.RawMessage) ([]AssistPin, *assignNote) {
	if len(raw) == 0 {
		return nil, nil
	}
	bad := func(format string, args ...any) ([]AssistPin, *assignNote) {
		return nil, &assignNote{code: "assist_pins_invalid",
			detail: "assistPins " + fmt.Sprintf(format, args...) + "; every pin is ignored"}
	}
	if t := bytes.TrimLeft(raw, " \t\r\n"); len(t) == 0 || t[0] != '[' {
		return bad("is not a JSON array")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if _, err := dec.Token(); err != nil {
		return bad("is not a JSON array")
	}
	pins := []AssistPin{}
	for dec.More() {
		i := len(pins)
		if i == maxAssistPins {
			return bad("holds more than %d pins", maxAssistPins)
		}
		var pin AssistPin
		if err := dec.Decode(&pin); err != nil {
			return bad("[%d] is not a pin", i)
		}
		switch {
		case pin.Target == "":
			return bad("[%d] has no target", i)
		case pin.CharacterID <= 0:
			return bad("[%d] has a characterId <= 0", i)
		case pin.StartAfter < 0 || pin.StartAfter > maxReadyAt:
			return bad("[%d] has a startAfter outside 0..%d", i, int64(maxReadyAt))
		}
		pins = append(pins, pin)
	}
	if _, err := dec.Token(); err != nil {
		return bad("is not a JSON array")
	}
	if _, err := dec.Token(); err != io.EOF {
		return bad("has data after the array")
	}
	return pins, nil
}

// targetKind classifies a pin target or an assignmentUnit key by its colons:
// two make a job id, one a node key, none a stage name.
func targetKind(s string) string {
	switch strings.Count(s, ":") {
	case 2:
		return "job id"
	case 1:
		return "node key"
	case 0:
		return "stage"
	}
	return "other"
}

// assignNote is a warning of the input checks of initAssign, raised by
// assignWarnings on the kept pass. Its code is always a literal here.
type assignNote struct{ code, detail string }

// assignState is assignmentUnit and assistPins as Plan reads them (D1).
type assignState struct {
	// units is assignmentUnit without the ignored entries.
	units map[string]AssignmentUnit
	// pins is the decoded pin list, pinAt the index of the first pin of
	// each target.
	pins  []AssistPin
	pinAt map[string]int
	// stage is the C8 stage of each graph node (research nodes have none).
	stage map[NodeKey]string
	// notes are the warnings of the input checks, raised on the kept pass.
	notes []assignNote
	// unitIndex is the index of each assignmentUnit key in sorted key
	// order (warning details name it, never the key).
	unitIndex map[string]int
	// skillsRead is set once skillsFor finds a snapshots.skills entry for a
	// node's character; snapshots.skills is then not input_not_used.
	skillsRead bool
	// refSecs is the reference seconds of each job whose node's character
	// times it with snapshot skills: its seconds under input.skills (D6). The
	// slot schedule orders jobs by them; a job not here is its own reference.
	refSecs map[string]int64
}

// initAssign reads assignmentUnit and assistPins and the stage of every graph
// node; nodeChar and resolveChar read the result. It runs before
// decideNodes, so a node's character is known while it is decided.
func (p *planner) initAssign() {
	a := &p.as
	a.stage = make(map[NodeKey]string, len(p.g.Nodes))
	for _, gn := range p.g.Nodes {
		pn := PlanNode{TypeID: gn.TypeID, Kind: gn.Kind, Depth: gn.Depth}
		p.identify(&pn)
		a.stage[gn.Key()] = pn.Stage
	}
	keys := make([]string, 0, len(p.in.AssignmentUnit))
	for k := range p.in.AssignmentUnit {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	a.unitIndex = make(map[string]int, len(keys))
	for i, k := range keys {
		a.unitIndex[k] = i
	}
	if len(keys) > maxAssignmentUnits {
		a.notes = append(a.notes, assignNote{code: "assignment_invalid",
			detail: fmt.Sprintf("assignmentUnit holds more than %d entries; it is ignored", maxAssignmentUnits)})
	} else {
		a.units = make(map[string]AssignmentUnit, len(keys))
		for i, k := range keys {
			u := p.in.AssignmentUnit[k]
			if u.CharacterID < 0 {
				a.notes = append(a.notes, assignNote{code: "assignment_invalid",
					detail: fmt.Sprintf("assignmentUnit entry %d (sorted key order) has a negative characterId; the entry is ignored", i)})
				continue
			}
			a.units[k] = u
		}
	}
	pins, w := decodePins(p.in.AssistPins)
	if w != nil {
		a.notes = append(a.notes, *w)
	}
	a.pins = pins
	a.pinAt = make(map[string]int, len(pins))
	for i, pin := range pins {
		if j, ok := a.pinAt[pin.Target]; ok {
			a.notes = append(a.notes, assignNote{code: "pin_duplicate",
				detail: fmt.Sprintf("assistPins[%d] repeats the target of assistPins[%d]; the first is used", i, j)})
			continue
		}
		a.pinAt[pin.Target] = i
	}
}

// nodePin is the pin of a node: on its node key, else on its stage; ok is
// false when neither has one.
func (p *planner) nodePin(node NodeKey) (AssistPin, bool) {
	if i, ok := p.as.pinAt[nodeText(node)]; ok {
		return p.as.pins[i], true
	}
	if s := p.as.stage[node]; s != "" {
		if i, ok := p.as.pinAt[s]; ok {
			return p.as.pins[i], true
		}
	}
	return AssistPin{}, false
}

// nodeUnit is the assignment unit of a node: its node key entry, else its
// stage entry.
func (p *planner) nodeUnit(node NodeKey) (AssignmentUnit, bool) {
	if u, ok := p.as.units[nodeText(node)]; ok {
		return u, true
	}
	if s := p.as.stage[node]; s != "" {
		if u, ok := p.as.units[s]; ok {
			return u, true
		}
	}
	return AssignmentUnit{}, false
}

// nodeChar is the character and member of a node: D1 without the job-id pin.
// A pin gives the character; the node's assignment unit gives the member only
// when it names the same character (pinMember). With no pin the unit gives
// both. A unit with no characterId gives no character.
func (p *planner) nodeChar(node NodeKey) (cid int64, member string) {
	u, _ := p.nodeUnit(node)
	if pin, ok := p.nodePin(node); ok {
		return pin.CharacterID, pinMember(pin, u)
	}
	return u.CharacterID, u.Member
}

// pinMember is the member of a job whose character a pin gives: the
// assignment unit's member when the unit names the pin's character, else
// none, so a job never shows one member's name on another's character.
func pinMember(pin AssistPin, u AssignmentUnit) string {
	if pin.CharacterID == u.CharacterID {
		return u.Member
	}
	return ""
}

// resolveChar is the character, member and earliest start of a job (D1): a
// pin on its job id, on its node key, on its stage, then assignmentUnit by
// node key, by stage, then none. startAfter comes from the winning pin.
func (p *planner) resolveChar(job *PlanJob) (cid int64, member string, startAfter int64) {
	node := jobNode(*job)
	u, _ := p.nodeUnit(node)
	if i, ok := p.as.pinAt[job.ID]; ok {
		pin := p.as.pins[i]
		return pin.CharacterID, pinMember(pin, u), pin.StartAfter
	}
	if pin, ok := p.nodePin(node); ok {
		return pin.CharacterID, pinMember(pin, u), pin.StartAfter
	}
	return u.CharacterID, u.Member, 0
}

// maxSnapSkillLevels bounds the Levels of one snapshots.skills entry; past
// it the entry is invalid (skills_invalid).
const maxSnapSkillLevels = 1024

// validSnapSkills says whether a snapshots.skills entry can time a job: every
// named field and level in 0..5, at most maxSnapSkillLevels levels of skill
// ids > 0, at most maxImplants implants of type ids > 0.
func validSnapSkills(s Skills) bool {
	for _, v := range []int64{s.Industry, s.AdvancedIndustry, s.Reactions, s.Science, s.Research, s.Metallurgy} {
		if v < 0 || v > 5 {
			return false
		}
	}
	if len(s.Levels) > maxSnapSkillLevels || len(s.Implants) > maxImplants {
		return false
	}
	for id, v := range s.Levels {
		if id <= 0 || v < 0 || v > 5 {
			return false
		}
	}
	for _, id := range s.Implants {
		if id <= 0 {
			return false
		}
	}
	return true
}

// skillsFor is the skills that time the jobs of a node (D4): the snapshot
// skills of the node's character (nodeChar, without the job-id pin, so the
// jobs of one node share one time). A node with no character, a character
// with no snapshots.skills entry (skills_unknown) or an invalid entry
// (skills_invalid) takes input.skills. A placement-blocked node (dry mode)
// takes the same skills without a warning and without counting as a snapshot
// reader.
func (p *planner) skillsFor(node NodeKey) Skills {
	cid, _ := p.nodeChar(node)
	if cid == 0 {
		return p.in.Skills
	}
	sk, ok := p.snap.Skills[cid]
	if p.dry {
		// A placement-blocked node has no job to time: it takes the skills
		// its quantities may depend on (the thirty-day cut) without a node
		// warning and without counting as a reader of the snapshot.
		if !ok || !validSnapSkills(sk) {
			return p.in.Skills
		}
		return sk
	}
	if !ok {
		p.warns.addNode("skills_unknown", node.Type, node, "",
			"the node's character has no snapshots.skills entry; its jobs are timed with input.skills")
		return p.in.Skills
	}
	p.as.skillsRead = true
	if !validSnapSkills(sk) {
		p.warns.addNode("skills_invalid", node.Type, node, "",
			fmt.Sprintf("the snapshots.skills entry of the node's character has a level outside 0..5, more than %d levels or more than %d implants, or an id <= 0; its jobs are timed with input.skills",
				maxSnapSkillLevels, maxImplants))
		return p.in.Skills
	}
	return sk
}

// namedSkills maps the skill type ids of the named Skills fields to them:
// 3380 Industry, 3388 Advanced Industry, 3402 Science, 3403 Research, 3409
// Metallurgy, 45746 Reactions.
var namedSkills = map[int32]func(Skills) int64{
	3380:  func(s Skills) int64 { return s.Industry },
	3388:  func(s Skills) int64 { return s.AdvancedIndustry },
	3402:  func(s Skills) int64 { return s.Science },
	3403:  func(s Skills) int64 { return s.Research },
	3409:  func(s Skills) int64 { return s.Metallurgy },
	45746: func(s Skills) int64 { return s.Reactions },
}

// trainedLevel is a character's level of a skill: the named field for the six
// named skills, else Levels (a missing skill is level 0).
func trainedLevel(s Skills, skill int32) int64 {
	if f, ok := namedSkills[skill]; ok {
		return f(s)
	}
	return s.Levels[skill]
}

// nodeBlueprint is the blueprint whose activity a graph node runs: the copy
// node's own type, else its producer's blueprint (0 for a schematic or a
// leaf).
func nodeBlueprint(gn GraphNode) int32 {
	if gn.Kind == KindCopy {
		return gn.TypeID
	}
	if gn.Producer != nil {
		return gn.Producer.BlueprintID
	}
	return 0
}

// skillsMissingWarnings raises assignment_skills_missing (info, option A) for
// each node whose character has a valid snapshots.skills entry below a level
// the node's activity requires (ReqSkills). A pack with no ReqSkills skips the
// check silently (D13); a node with no jobs is not checked, nor a character with no entry (skills_unknown) or an
// invalid one (skills_invalid) is not checked.
func (p *planner) skillsMissingWarnings() {
	if !p.d.hasReqSkills() {
		return
	}
	for i, gn := range p.g.Nodes {
		node := gn.Key()
		if len(p.res.Nodes[i].JobIDs) == 0 {
			continue
		}
		cid, _ := p.nodeChar(node)
		sk, ok := p.snap.Skills[cid]
		if cid == 0 || !ok || !validSnapSkills(sk) {
			continue
		}
		var miss []string
		for _, rs := range p.d.reqSkills(nodeBlueprint(gn), gn.Activity) {
			if trainedLevel(sk, rs.Type) < int64(rs.Level) {
				miss = append(miss, strconv.Itoa(int(rs.Type)))
			}
		}
		if len(miss) > 0 {
			p.warns.addNode("assignment_skills_missing", gn.TypeID, node, "",
				"the node's character is below the required level of skills "+strings.Join(miss, ", "))
		}
	}
}

// assignWarnings raises the input warnings of assignmentUnit and assistPins
// on the kept pass, once the nodes and jobs are known: the input checks of
// initAssign, keys and targets that name nothing in the plan, and pins that
// override an assignment unit's character, the ReqSkills an assigned
// character lacks (skillsMissingWarnings) and job pins whose character is
// not the node's (pin_skills_differ: the job keeps the node's time, 3.3).
func (p *planner) assignWarnings() {
	a := &p.as
	for _, n := range a.notes {
		p.warns.add(n.code, 0, "", n.detail)
	}
	nodes := make(map[string]bool, len(p.res.Nodes))
	stages := map[string]bool{}
	for _, n := range p.res.Nodes {
		nodes[nodeText(n.Key)] = true
		if n.Stage != "" {
			stages[n.Stage] = true
		}
	}
	jobs := make(map[string]bool, len(p.res.Jobs))
	for _, j := range p.res.Jobs {
		jobs[j.ID] = true
	}
	for k := range a.units {
		if nodes[k] || isStage(k) {
			continue
		}
		kind := "other"
		if targetKind(k) == "node key" {
			kind = "node key"
		}
		p.warns.add("assignment_key_unknown", 0, "",
			fmt.Sprintf("assignmentUnit entry %d (sorted key order): a %s that names nothing in the plan; it is not used", a.unitIndex[k], kind))
	}
	for t, i := range a.pinAt {
		kind := targetKind(t)
		switch {
		case kind == "job id" && jobs[t], kind == "node key" && nodes[t], kind == "stage" && stages[t]:
			continue
		}
		p.warns.add("pin_target_unknown", 0, "",
			fmt.Sprintf("assistPins[%d]: a %s that names nothing in the plan; the pin is not used", i, kind))
	}
	p.skillsMissingWarnings()
	for i := range p.res.Jobs {
		j := &p.res.Jobs[i]
		node := jobNode(*j)
		if k, ok := a.pinAt[j.ID]; ok {
			if cid, _ := p.nodeChar(node); a.pins[k].CharacterID != cid {
				p.warns.addNode("pin_skills_differ", j.TypeID, node, j.ID,
					fmt.Sprintf("assistPins[%d] names another character than the node's; the job keeps the node's time", k))
			}
		}
	}
	for i := range p.res.Jobs {
		j := &p.res.Jobs[i]
		node := jobNode(*j)
		u, ok := p.nodeUnit(node)
		if !ok {
			continue
		}
		if k, ok := a.pinAt[j.ID]; ok {
			if a.pins[k].CharacterID != u.CharacterID {
				p.warns.addNode("pin_overrides_assignment", j.TypeID, node, j.ID,
					fmt.Sprintf("assistPins[%d] names another character than the assignment unit; the pin is used", k))
			}
			continue
		}
		if pin, ok := p.nodePin(node); ok && pin.CharacterID != u.CharacterID {
			p.warns.addNode("pin_overrides_assignment", j.TypeID, node, "",
				fmt.Sprintf("assistPins[%d] names another character than the assignment unit; the pin is used", a.pinAt[pin.Target]))
		}
	}
}

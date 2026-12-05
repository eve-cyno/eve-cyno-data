package industry

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"slices"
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
// A pin gives the character, the node's assignment unit the member; with no
// pin the unit gives both. A unit with no characterId gives no character.
func (p *planner) nodeChar(node NodeKey) (cid int64, member string) {
	u, _ := p.nodeUnit(node)
	if pin, ok := p.nodePin(node); ok {
		return pin.CharacterID, u.Member
	}
	return u.CharacterID, u.Member
}

// resolveChar is the character, member and earliest start of a job (D1): a
// pin on its job id, on its node key, on its stage, then assignmentUnit by
// node key, by stage, then none. startAfter comes from the winning pin.
func (p *planner) resolveChar(job *PlanJob) (cid int64, member string, startAfter int64) {
	node := jobNode(*job)
	u, _ := p.nodeUnit(node)
	if i, ok := p.as.pinAt[job.ID]; ok {
		pin := p.as.pins[i]
		return pin.CharacterID, u.Member, pin.StartAfter
	}
	if pin, ok := p.nodePin(node); ok {
		return pin.CharacterID, u.Member, pin.StartAfter
	}
	return u.CharacterID, u.Member, 0
}

// assignWarnings raises the input warnings of assignmentUnit and assistPins
// on the kept pass, once the nodes and jobs are known: the input checks of
// initAssign, keys and targets that name nothing in the plan, and pins that
// override an assignment unit's character.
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

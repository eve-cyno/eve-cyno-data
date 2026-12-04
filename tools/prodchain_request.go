package tools

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode/utf8"

	"eve-cyno.dev/go/data/industry"
	"eve-cyno.dev/go/data/sde"
)

// Request parsing and validation of get_production_chain on the industry engine
// (docs/superpowers/plans/2026-12-04-ind-m1b-plan.md sections 2 and 12). parseProductionRequest
// needs nothing but the arguments; resolveProductionRequest turns names into ids with the SDE and
// the industry pack. Neither is wired into the dispatch yet (task P2-6 does that).

// explicitIndexSystemID stands in for the system of a call that gives system_cost_index without a
// system. The engine reads a cost index through a non-zero facility system id and does not check
// that the system exists; real ids start at 30000001 (plan 3.2 rule 3, ruling Q5).
const explicitIndexSystemID = 1

// badRequestError is a rejected argument; the tool answers it with code bad_request.
type badRequestError struct{ Msg string }

func (e *badRequestError) Error() string { return e.Msg }

func badRequest(format string, a ...any) error {
	return &badRequestError{Msg: fmt.Sprintf(format, a...)}
}

// removedParam is an argument the tool no longer reads; the answer carries a param_removed warning
// (ruling Q1).
type removedParam struct {
	Name    string
	Message string
}

var removedParamNames = []string{"station_rig_level", "industry_skills"}

// facilityRequest is the facility object of the request.
type facilityRequest struct {
	Structure string
	Rigs      []string
	Security  string
}

// skillsRequest is the skills object; names are resolved in resolveProductionRequest.
type skillsRequest struct {
	Industry, AdvancedIndustry, Reactions, Science, Research, Metallurgy int
	Implants                                                             []string
	Levels                                                               map[string]int
}

// productionRequestV2 is the parsed, range-checked request with the defaults of plan 2.3 applied.
// MESet and TESet record whether the caller named the level, which decides the T2 default (Q4).
type productionRequestV2 struct {
	Item             string
	Runs             int
	ME, TE           int
	MESet, TESet     bool
	System           string
	CostIndex        float64
	CostIndexSet     bool
	Facility         *facilityRequest
	ReactionFacility *facilityRequest
	Reactions        string
	PI               string
	Policy           string
	Invention        bool
	Decryptor        string
	Skills           skillsRequest
	SkillsSet        bool
	Alpha            bool
	IncludeCost      bool
	TaxPct           float64
	TaxSet           bool
}

// absentArg reports whether an argument counts as not given: null, a blank string, false, an empty
// object or an empty list (the same rule as the other tools).
func absentArg(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(x) == ""
	case bool:
		return !x
	case map[string]any:
		return len(x) == 0
	case []any:
		return len(x) == 0
	case []string:
		return len(x) == 0
	}
	return false
}

// intParam reads an integer argument within [lo, hi]; ok is false when it is absent.
func intParam(args map[string]any, key, label string, lo, hi int) (v int, ok bool, err error) {
	raw, present := args[key]
	if !present || raw == nil || blankString(raw) {
		return 0, false, nil
	}
	f, isNum := numberArg(raw)
	if !isNum || f != math.Trunc(f) || math.IsInf(f, 0) {
		return 0, false, badRequest("%s: a whole number %d to %d.", label, lo, hi)
	}
	if f < float64(lo) || f > float64(hi) {
		return 0, false, badRequest("%s", rangeError(label, lo, hi, int(math.Max(math.Min(f, 1e9), -1e9))))
	}
	return int(f), true, nil
}

// floatParam reads a number argument within [lo, hi]; ok is false when it is absent.
func floatParam(args map[string]any, key string, lo, hi float64) (v float64, ok bool, err error) {
	raw, present := args[key]
	if !present || raw == nil || blankString(raw) {
		return 0, false, nil
	}
	f, isNum := numberArg(raw)
	if !isNum || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false, badRequest("%s: a number %g to %g.", key, lo, hi)
	}
	if f < lo || f > hi {
		return 0, false, badRequest("%s: %g to %g (got %g).", key, lo, hi, f)
	}
	return f, true, nil
}

// enumParam reads a string argument that is one of the allowed values; absent gives def.
func enumParam(args map[string]any, key, def string, allowed ...string) (string, error) {
	raw, present := args[key]
	if !present || absentArg(raw) {
		return def, nil
	}
	s, _ := raw.(string)
	s = strings.ToLower(strings.TrimSpace(s))
	for _, a := range allowed {
		if s == a {
			return s, nil
		}
	}
	return "", badRequest("%s: one of %s.", key, strings.Join(allowed, ", "))
}

func boolParam(args map[string]any, key string) bool {
	b, _ := args[key].(bool)
	return b
}

func stringParam(args map[string]any, key string) string {
	s, _ := args[key].(string)
	return strings.TrimSpace(s)
}

// echoArg shortens a user value for an error message: at most maxEchoLen characters.
func echoArg(s string) string {
	r := []rune(s)
	if len(r) <= maxEchoLen {
		return s
	}
	return string(r[:maxEchoLen]) + "..."
}

// textParam reads a text argument: absent gives "", a non-string or one over maxArgStringLen
// characters is a bad_request that does not repeat the value.
func textParam(args map[string]any, key, label string) (string, error) {
	v, present := args[key]
	if !present || absentArg(v) {
		return "", nil
	}
	s, ok := v.(string)
	if !ok {
		return "", badRequest("%s: text.", label)
	}
	return checkTextLen(strings.TrimSpace(s), label)
}

func checkTextLen(s, label string) (string, error) {
	if n := utf8.RuneCountInString(s); n > maxArgStringLen {
		return "", badRequest("%s: at most %d characters (got %d).", label, maxArgStringLen, n)
	}
	return s, nil
}

// stringList reads a list of strings with a cap; blank entries are rejected.
func stringList(raw any, label string, max int) ([]string, error) {
	if absentArg(raw) {
		return nil, nil
	}
	var in []any
	switch x := raw.(type) {
	case []any:
		in = x
	case []string:
		for _, s := range x {
			in = append(in, s)
		}
	default:
		return nil, badRequest("%s: a list of names.", label)
	}
	if len(in) > max {
		return nil, badRequest("%s", listCapError(label, max, len(in)))
	}
	out := make([]string, 0, len(in))
	for _, e := range in {
		s, ok := e.(string)
		if !ok || strings.TrimSpace(s) == "" {
			return nil, badRequest("%s: a list of names.", label)
		}
		t, err := checkTextLen(strings.TrimSpace(s), label)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}

// reactionFacilityHint is the Q3 message core: it names the parameter and its fields.
const reactionFacilityHint = "reaction_facility (structure: Athanor or Tatara; rigs: up to 3 rig names; security: high, low or null, only without system)"

func parseFacility(raw any, label string) (*facilityRequest, error) {
	if absentArg(raw) {
		return nil, nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, badRequest("%s: an object with structure, rigs and security.", label)
	}
	f := &facilityRequest{}
	var err error
	if f.Structure, err = textParam(m, "structure", label+".structure"); err != nil {
		return nil, err
	}
	if f.Rigs, err = stringList(m["rigs"], label+".rigs", 3); err != nil {
		return nil, err
	}
	if f.Security, err = enumParam(m, "security", "", "high", "low", "null"); err != nil {
		return nil, badRequest("%s.security: one of high, low, null.", label)
	}
	return f, nil
}

func parseSkills(raw any) (skillsRequest, bool, error) {
	var sk skillsRequest
	if absentArg(raw) {
		return sk, false, nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return sk, false, badRequest("skills: an object.")
	}
	for _, f := range []struct {
		key string
		dst *int
	}{
		{"industry", &sk.Industry}, {"advanced_industry", &sk.AdvancedIndustry}, {"reactions", &sk.Reactions},
		{"science", &sk.Science}, {"research", &sk.Research}, {"metallurgy", &sk.Metallurgy},
	} {
		v, _, err := intParam(m, f.key, "skills."+f.key, 0, 5)
		if err != nil {
			return sk, false, err
		}
		*f.dst = v
	}
	var err error
	if sk.Implants, err = stringList(m["implants"], "skills.implants", 10); err != nil {
		return sk, false, err
	}
	if lv, present := m["levels"]; present && !absentArg(lv) {
		lm, ok := lv.(map[string]any)
		if !ok {
			return sk, false, badRequest("skills.levels: an object of skill name to level.")
		}
		if len(lm) > 64 {
			return sk, false, badRequest("%s", listCapError("skills.levels", 64, len(lm)))
		}
		sk.Levels = make(map[string]int, len(lm))
		for name, v := range lm {
			key, err := checkTextLen(strings.TrimSpace(name), "skills.levels name")
			if err != nil {
				return sk, false, err
			}
			if v == nil || blankString(v) {
				return sk, false, badRequest("skills.levels: %q needs a level 0 to 5.", echoArg(key))
			}
			n, _, err := intParam(map[string]any{name: v}, name, "skills.levels["+echoArg(key)+"]", 0, 5)
			if err != nil {
				return sk, false, err
			}
			sk.Levels[key] = n
		}
	}
	return sk, true, nil
}

// parseProductionRequest reads and range-checks the arguments of get_production_chain. The removed
// parameters (ruling Q1) are ignored and listed so the answer can warn; everything else that is
// wrong is a *badRequestError.
func parseProductionRequest(args map[string]any) (productionRequestV2, []removedParam, error) {
	r := productionRequestV2{Runs: 1, ME: 10, TE: 20, Reactions: "buy", PI: "buy", Policy: "build"}
	var removed []removedParam
	for _, name := range removedParamNames {
		if v, ok := args[name]; ok && !absentArg(v) {
			removed = append(removed, removedParam{Name: name, Message: fmt.Sprintf(
				"%s is no longer read: the game has no such setting; describe the facility instead (structure, rigs and system).", name)})
		}
	}

	var err error
	if r.Item, err = textParam(args, "item_name", "item_name"); err != nil {
		return r, nil, err
	}
	if r.Item == "" {
		return r, nil, badRequest("item_name: required.")
	}
	if v, ok, err := intParam(args, "runs", "runs", 1, maxProductionRuns); err != nil {
		return r, nil, err
	} else if ok {
		r.Runs = v
	}
	if v, ok, err := intParam(args, "me_level", "me_level", 0, 10); err != nil {
		return r, nil, err
	} else if ok {
		r.ME, r.MESet = v, true
	}
	if v, ok, err := intParam(args, "te_level", "te_level", 0, 20); err != nil {
		return r, nil, err
	} else if ok {
		r.TE, r.TESet = v, true
	}
	if r.System, err = textParam(args, "system", "system"); err != nil {
		return r, nil, err
	}
	if r.CostIndex, r.CostIndexSet, err = floatParam(args, "system_cost_index", 0, 1); err != nil {
		return r, nil, err
	}
	if r.TaxPct, r.TaxSet, err = floatParam(args, "facility_tax_pct", 0, 10); err != nil {
		return r, nil, err
	}
	if r.Facility, err = parseFacility(args["facility"], "facility"); err != nil {
		return r, nil, err
	}
	if r.ReactionFacility, err = parseFacility(args["reaction_facility"], "reaction_facility"); err != nil {
		return r, nil, err
	}
	if r.Reactions, err = enumParam(args, "reactions", "buy", "buy", "build"); err != nil {
		return r, nil, err
	}
	if r.PI, err = enumParam(args, "pi", "buy", "buy", "build"); err != nil {
		return r, nil, err
	}
	if r.Policy, err = enumParam(args, "policy", "build", "build", "buy", "cheapest"); err != nil {
		return r, nil, err
	}
	r.Invention = boolParam(args, "invention")
	if r.Decryptor, err = textParam(args, "decryptor", "decryptor"); err != nil {
		return r, nil, err
	}
	if r.Skills, r.SkillsSet, err = parseSkills(args["skills"]); err != nil {
		return r, nil, err
	}
	r.Alpha = boolParam(args, "alpha")
	r.IncludeCost = boolParam(args, "include_cost")

	if r.Reactions == "build" && r.ReactionFacility == nil {
		return r, nil, badRequest("reactions: build needs %s, because reactions run in a refinery.", reactionFacilityHint)
	}
	if r.Policy == "cheapest" {
		if !r.IncludeCost {
			return r, nil, badRequest("policy: cheapest compares prices and needs include_cost, plus system or system_cost_index.")
		}
		if r.System == "" && !r.CostIndexSet {
			return r, nil, badRequest("policy: cheapest needs a cost index: give system or system_cost_index.")
		}
	}
	return r, removed, nil
}

// resolved is a request with every name turned into an id and the facilities built. Services stay
// nil on both facilities: the tool does not know the fitted service modules (plan 3.3).
type resolved struct {
	Req           productionRequestV2
	SystemID      int64 // 0 without system and system_cost_index; explicitIndexSystemID for the latter alone
	Manufacturing industry.Facility
	Reactions     industry.Facility // zero unless reactions = build
	Skills        industry.Skills
	Invention     industry.InventionInput
	// Notes are lines for the answer text about arguments that had no effect.
	Notes []string

	// Set by resolveProductionItem (prodchain_plan.go).
	TypeID   int32
	ItemName string
	// InventionSkills are the skill ids behind Invention's Science1, Science2 and Encryption, from
	// the SDE invention recipe of the target; zero when invention is off or the SDE names none.
	InventionSkills [3]int32
}

// securityBand is the security band of a system id with its raw security status: the displayed
// value (0.45 shows as 0.5, 0.04 as 0.1) at 0.5 or more is high, above 0.0 is low, else null.
// J-space ids are null (UNVERIFIED in the engine: industry/doc.go).
func securityBand(id int, raw float64) string {
	if id >= 31000000 && id <= 31999999 {
		return "null"
	}
	disp := sde.DisplaySecurity(raw)
	switch {
	case disp >= 0.5:
		return "high"
	case disp > 0:
		return "low"
	}
	return "null"
}

// groupRefinery is the structure group of the refineries (Athanor, Tatara), the only structures that
// fit a reactor (the engine's own rule, industry/plan_validate.go). Checked by group, so it works for
// a pack built without type names.
const groupRefinery int32 = 1406

// categorySkill is the SDE category of skills.
const categorySkill = 16

// isRefinery reports whether the structure type is a refinery of the pack.
func isRefinery(d *industry.Data, structureTypeID int32) bool {
	for _, st := range d.Structures() {
		if st.Type == structureTypeID {
			return st.Group == groupRefinery
		}
	}
	return false
}

// structureNames lists the accepted structure names in a stable order, the NPC station first.
func structureNames(d *industry.Data) []string {
	names := []string{"NPC station"}
	var st []string
	for _, s := range d.Structures() {
		if n := d.Name(s.Type); n != "" {
			st = append(st, n)
		}
	}
	sort.Strings(st)
	return append(names, st...)
}

// resolveStructure maps a structure name to its type id; 0 is the NPC station.
func resolveStructure(d *industry.Data, name, label string) (int32, error) {
	n := strings.ToLower(strings.TrimSpace(name))
	if n == "" || n == "npc station" || n == "npc" {
		return 0, nil
	}
	for _, s := range d.Structures() {
		if strings.ToLower(d.Name(s.Type)) == n {
			return s.Type, nil
		}
	}
	return 0, badRequest("%s.structure: unknown structure; use one of %s.", label, strings.Join(structureNames(d), ", "))
}

// resolveRig maps a rig name to its type id and checks the pack knows it as a structure rig.
func resolveRigs(s *sde.SDE, d *industry.Data, names []string, label string) ([]int32, error) {
	if len(names) == 0 {
		return nil, nil
	}
	ids := s.ResolveNames(names)
	known := map[int32]bool{}
	for _, ra := range d.RigAttrs() {
		known[ra.Type] = true
	}
	out := make([]int32, 0, len(names))
	for _, n := range names {
		id, ok := ids[n]
		if !ok || !known[int32(id)] {
			return nil, badRequest("%s.rigs: %q is not a structure rig the industry data knows; give the full rig name.", label, echoArg(n))
		}
		out = append(out, int32(id))
	}
	return out, nil
}

// resolveProductionRequest resolves the names of a parsed request. The security band comes from
// the system when given; a facility.security that disagrees with it is a bad_request.
func resolveProductionRequest(ctx context.Context, s *sde.SDE, d *industry.Data, r productionRequestV2) (resolved, error) {
	out := resolved{Req: r}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	band := ""
	if r.System != "" {
		id := s.ResolveSystemName(r.System)
		if id == nil {
			return out, badRequest("system: unknown solar system %q.", echoArg(r.System))
		}
		sec, ok := s.SystemSecurity(*id)
		if !ok && !(*id >= 31000000 && *id <= 31999999) {
			return out, badRequest("system: %q has no security status in the data.", echoArg(r.System))
		}
		out.SystemID, band = int64(*id), securityBand(*id, sec)
	} else if r.CostIndexSet {
		out.SystemID = explicitIndexSystemID
	}
	taxE4 := int64(0)
	if r.TaxSet {
		taxE4 = int64(math.Floor(r.TaxPct*100 + 0.5 + 1e-9))
	}

	build := func(f *facilityRequest, label string) (industry.Facility, error) {
		fac := industry.Facility{SystemID: out.SystemID, Security: band}
		if f != nil {
			if f.Security != "" {
				if band != "" && f.Security != band {
					return fac, badRequest("%s.security: %s contradicts system %q, which is %s; drop one of them.", label, f.Security, echoArg(r.System), band)
				}
				fac.Security = f.Security
			}
			id, err := resolveStructure(d, f.Structure, label)
			if err != nil {
				return fac, err
			}
			fac.StructureTypeID = id
			if len(f.Rigs) > 0 && id == 0 {
				return fac, badRequest("%s.rigs: rigs need a structure; set %s.structure.", label, label)
			}
			if fac.RigTypeIDs, err = resolveRigs(s, d, f.Rigs, label); err != nil {
				return fac, err
			}
		}
		if fac.StructureTypeID != 0 {
			fac.TaxE4 = taxE4
		}
		return fac, nil
	}

	var err error
	if out.Manufacturing, err = build(r.Facility, "facility"); err != nil {
		return out, err
	}
	if r.TaxSet && out.Manufacturing.StructureTypeID == 0 {
		out.Notes = append(out.Notes, "facility_tax_pct is ignored in an NPC station: it pays the game's NPC tax.")
	}
	if r.Reactions == "build" {
		if out.Reactions, err = build(r.ReactionFacility, "reaction_facility"); err != nil {
			return out, err
		}
		if !isRefinery(d, out.Reactions.StructureTypeID) {
			got := "NPC station"
			if id := out.Reactions.StructureTypeID; id != 0 {
				if got = d.Name(id); got == "" {
					got = fmt.Sprintf("structure %d", id)
				}
			}
			return out, badRequest("reactions: build needs %s; %q is not a refinery.", reactionFacilityHint, got)
		}
	}

	// Skills.
	sk := r.Skills
	out.Skills = industry.Skills{
		Industry: int64(sk.Industry), AdvancedIndustry: int64(sk.AdvancedIndustry), Reactions: int64(sk.Reactions),
		Science: int64(sk.Science), Research: int64(sk.Research), Metallurgy: int64(sk.Metallurgy),
	}
	if len(sk.Implants) > 0 {
		ids := s.ResolveNames(sk.Implants)
		known := map[int32]bool{}
		for _, im := range d.Implants() {
			known[im.Type] = true
		}
		for _, n := range sk.Implants {
			id, ok := ids[n]
			if !ok || !known[int32(id)] {
				return out, badRequest("skills.implants: %q is not a job-time implant the industry data knows.", echoArg(n))
			}
			out.Skills.Implants = append(out.Skills.Implants, int32(id))
		}
	}
	if len(sk.Levels) > 0 {
		names := make([]string, 0, len(sk.Levels))
		for n := range sk.Levels {
			names = append(names, n)
		}
		sort.Strings(names)
		ids := s.ResolveNames(names)
		out.Skills.Levels = make(map[int32]int64, len(names))
		for _, n := range names {
			id, ok := ids[n]
			if ok {
				// Only real skills: the pack's own and the invention skills (SDE category 16).
				cat := s.GetCategoryID(id)
				ok = cat != nil && *cat == categorySkill
			}
			if !ok {
				return out, badRequest("skills.levels: unknown skill %q.", echoArg(n))
			}
			out.Skills.Levels[int32(id)] = int64(sk.Levels[n])
		}
	}

	// Invention: the three skill levels default to 5 (plan 2.3); resolveProductionItem refines them
	// from skills.levels once it knows the invention recipe's skills.
	if r.Invention {
		out.Invention = industry.InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
		if r.Decryptor != "" {
			id, ok := s.ResolveNames([]string{r.Decryptor})[r.Decryptor]
			found := false
			for _, dc := range d.Decryptors() {
				found = found || (ok && dc.Type == int32(id))
			}
			if !found {
				return out, badRequest("decryptor: %q is not a decryptor the industry data knows.", echoArg(r.Decryptor))
			}
			out.Invention.DecryptorTypeID = int32(id)
		}
	} else if r.Decryptor != "" {
		out.Notes = append(out.Notes, "decryptor is ignored: set invention to true to plan T2 blueprints through invention.")
	}
	return out, nil
}

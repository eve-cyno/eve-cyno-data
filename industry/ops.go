package industry

// The read-only operations of the line protocol (spec §5.2): Info, Catalog,
// Search and Recipe. Plan is in plan.go. Each takes the loaded Data and plain
// input and returns plain data that serializes to JSON.
//
// What the pack does not carry, and so no op reports:
//   - service modules: the pack has no service-module data. Catalog lists only
//     the three types the capital rules name (Pack.Special).
//   - per-blueprint required skills: the pack carries only the manufacturing
//     ones that shorten the job (Activity.TimeSkills, SDE attribute 1982),
//     which the plan applies; it has no full requirement table. Recipe lists,
//     per activity, the pack's job-time skills (Pack.Skills) whose Activities
//     include the activity (skills), and for manufacturing also the
//     blueprint's TimeSkills (timeSkills): the skill ids a caller sets in
//     Skills.Levels.
//   - names of skills, implants and decryptors: the pack's Names section holds
//     only types and blueprints, so those names are empty strings in Catalog
//     and Recipe (the type ids are present). Follow-up: add the names to the
//     pack; additive, no format change for readers.
//
// Recipe of a blueprint id lists that blueprint's own activities. A T2
// blueprint lists its own manufacturing; the invention that makes it is read
// from the T1 blueprint id (or from the T2 product's Recipe).
//
// Two vocabularies, kept apart: Catalog activities[].name uses ActivityName
// (te_research, copying, reactions, planetary), while Recipe kind uses the
// node-kind names (research, copy, reaction, schematic). Never join them by
// name; join on the numeric activity id. The node-kind names are frozen with
// NodeKind (doc.go); the Catalog activity names are not a NodeKind.

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// InfoFee is a fee constant with the patch and source it comes from.
type InfoFee struct {
	Key    string `json:"key"`
	E4     int64  `json:"e4"`
	Patch  string `json:"patch"`
	Source string `json:"source"`
}

// InfoResult is the Info answer. PackSHA256 is the data hash.
type InfoResult struct {
	EngineVersion string    `json:"engineVersion"`
	SDEBuild      string    `json:"sdeBuild"`
	PackSHA256    string    `json:"packSha256"`
	PackFormat    int       `json:"packFormat"`
	Rules         PlanRules `json:"rules"`
	Fees          []InfoFee `json:"fees"`
	LoadWarnings  []string  `json:"loadWarnings"`
	// Ops are the wire ops, in a fixed order (new in 2.1.0; Assist since 2.2.0).
	Ops []string `json:"ops"`
}

// wireOps is InfoResult.Ops: the ops of the line protocol, in the order
// doc.go lists them.
var wireOps = []string{"Info", "Catalog", "Search", "Recipe", "Plan", "FacilityTerms", "Track", "Assist"}

// Info describes the engine and the pack it runs on.
func Info(d *Data) InfoResult {
	w := d.LoadWarnings()
	if w == nil {
		w = []string{}
	}
	fees := make([]InfoFee, 0, len(d.pack.Fees))
	for _, f := range d.Fees() {
		fees = append(fees, InfoFee(f))
	}
	return InfoResult{EngineVersion: EngineVersion, SDEBuild: d.SDEBuild(), PackSHA256: d.SHA256(),
		PackFormat: d.Format(), Rules: Rules(), Fees: fees, LoadWarnings: w, Ops: slices.Clone(wireOps)}
}

// ActivityName is the name of an activity id: 0 is the planetary schematic.
func ActivityName(id int8) string {
	switch id {
	case 0:
		return "planetary"
	case 1:
		return "manufacturing"
	case 3:
		return "te_research"
	case 4:
		return "me_research"
	case 5:
		return "copying"
	case 8:
		return "invention"
	case 11:
		return "reactions"
	}
	return ""
}

// CatalogInput is the optional Catalog input. A nil RigTypeIDs lists every
// rig; a non-nil list (even an empty one) lists those rigs and reports the ids
// that are not rigs of the pack in Unknown.
type CatalogInput struct {
	RigTypeIDs []int32 `json:"rigTypeIds"`
}

// CatalogStructure is an Upwell industry structure with its multipliers times
// 10000.
type CatalogStructure struct {
	TypeID         int32  `json:"typeId"`
	Name           string `json:"name"`
	Group          int32  `json:"group"`
	RigSize        int32  `json:"rigSize"`
	MaterialE4     int64  `json:"materialE4"`
	CostE4         int64  `json:"costE4"`
	TimeE4         int64  `json:"timeE4"`
	ReactionTimeE4 int64  `json:"reactionTimeE4"`
}

// CatalogRigSource is one bonus row of a rig. BonusE4 is the rig's own bonus
// for the row (0 when the pack has none), FilterID the target filter (0 for
// none).
type CatalogRigSource struct {
	Activity   int8   `json:"activity"`
	Kind       string `json:"kind"`
	StructAttr int32  `json:"structAttr"`
	FilterID   int32  `json:"filterId"`
	BonusE4    int64  `json:"bonusE4"`
}

// CatalogRig is a structure rig with its security multipliers and bonus rows.
type CatalogRig struct {
	TypeID  int32              `json:"typeId"`
	Name    string             `json:"name"`
	Size    int32              `json:"size"`
	HighE4  int64              `json:"highE4"`
	LowE4   int64              `json:"lowE4"`
	NullE4  int64              `json:"nullE4"`
	Sources []CatalogRigSource `json:"sources"`
}

// CatalogFilter is a rig target filter.
type CatalogFilter struct {
	ID         int32   `json:"id"`
	Name       string  `json:"name"`
	Groups     []int32 `json:"groups"`
	Categories []int32 `json:"categories"`
}

// CatalogServiceModule is one of the types the capital rules name; Role is
// "supercap_shipyard", "cap_shipyard" or "sov_upgrade".
type CatalogServiceModule struct {
	TypeID int32  `json:"typeId"`
	Name   string `json:"name"`
	Role   string `json:"role"`
}

// CatalogDecryptor is an invention decryptor. Name is empty: the pack holds no
// decryptor names (see the package note above).
type CatalogDecryptor struct {
	TypeID int32  `json:"typeId"`
	Name   string `json:"name"`
	ProbE4 int64  `json:"probE4"`
	ME     int64  `json:"me"`
	TE     int64  `json:"te"`
	Runs   int64  `json:"runs"`
}

// CatalogBonus is a job-time implant or skill: its bonus attribute, the value
// (per level for a skill) times 10000 and the activities it applies to. Name is
// empty: the pack holds no skill or implant names (see the package note above).
type CatalogBonus struct {
	TypeID     int32  `json:"typeId"`
	Name       string `json:"name"`
	Attr       int32  `json:"attr"`
	E4         int64  `json:"e4"`
	Activities []int8 `json:"activities"`
}

// CatalogActivity is one activity of the activity list.
type CatalogActivity struct {
	ID   int8   `json:"id"`
	Name string `json:"name"`
}

// CatalogResult is the Catalog answer. Unknown lists the requested rig ids
// that are not rigs of the pack, in request order (duplicates kept once).
type CatalogResult struct {
	Structures     []CatalogStructure     `json:"structures"`
	Rigs           []CatalogRig           `json:"rigs"`
	Unknown        []int32                `json:"unknown"`
	Filters        []CatalogFilter        `json:"filters"`
	ServiceModules []CatalogServiceModule `json:"serviceModules"`
	Decryptors     []CatalogDecryptor     `json:"decryptors"`
	Implants       []CatalogBonus         `json:"implants"`
	Skills         []CatalogBonus         `json:"skills"`
	Activities     []CatalogActivity      `json:"activities"`
}

// catalogActivityIDs is the activity list in id order.
var catalogActivityIDs = []int8{0, 1, 3, 4, 5, 8, 11}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// Catalog lists the facility and wizard data of the pack. With in.RigTypeIDs
// set it lists only those rigs, in request order, and reports unknown ids.
func Catalog(d *Data, in CatalogInput) CatalogResult {
	r := CatalogResult{Unknown: []int32{}}
	for _, s := range d.pack.Structures {
		r.Structures = append(r.Structures, CatalogStructure{s.Type, d.Name(s.Type), s.Group, s.RigSize,
			s.MaterialE4, s.CostE4, s.TimeE4, s.ReactionTimeE4})
	}
	rigRow := func(ra RigAttr) CatalogRig {
		row := CatalogRig{TypeID: ra.Type, Name: d.Name(ra.Type), Size: ra.Size,
			HighE4: ra.HighE4, LowE4: ra.LowE4, NullE4: ra.NullE4, Sources: []CatalogRigSource{}}
		for _, i := range d.modSourcesByType[ra.Type] {
			m := d.pack.ModSources[i]
			var bonus int64
			if m.BonusAttr != 0 {
				bonus = d.attrs[attrKey{m.Type, m.BonusAttr}]
			}
			row.Sources = append(row.Sources, CatalogRigSource{m.Activity, m.Kind, m.StructAttr, m.Filter, bonus})
		}
		return row
	}
	if in.RigTypeIDs == nil {
		for _, ra := range d.pack.RigAttrs {
			r.Rigs = append(r.Rigs, rigRow(ra))
		}
	} else {
		seen := map[int32]bool{}
		for _, id := range in.RigTypeIDs {
			if seen[id] {
				continue
			}
			seen[id] = true
			i := slices.IndexFunc(d.pack.RigAttrs, func(a RigAttr) bool { return a.Type == id })
			if i < 0 {
				r.Unknown = append(r.Unknown, id)
				continue
			}
			r.Rigs = append(r.Rigs, rigRow(d.pack.RigAttrs[i]))
		}
	}
	for _, f := range d.pack.Filters {
		r.Filters = append(r.Filters, CatalogFilter{f.ID, f.Name, nonNil(slices.Clone(f.Groups)), nonNil(slices.Clone(f.Categories))})
	}
	sp := d.pack.Special
	for _, m := range []CatalogServiceModule{
		{sp.SupercapShipyard, "", "supercap_shipyard"},
		{sp.CapShipyard, "", "cap_shipyard"},
		{sp.SovUpgrade, "", "sov_upgrade"},
	} {
		if m.TypeID != 0 {
			m.Name = d.Name(m.TypeID)
			r.ServiceModules = append(r.ServiceModules, m)
		}
	}
	for _, x := range d.pack.Decryptors {
		r.Decryptors = append(r.Decryptors, CatalogDecryptor{x.Type, d.Name(x.Type), x.ProbE4, x.ME, x.TE, x.Runs})
	}
	for _, x := range d.Implants() {
		r.Implants = append(r.Implants, CatalogBonus{x.Type, d.Name(x.Type), x.Attr, x.E4, nonNil(x.Activities)})
	}
	for _, x := range d.Skills() {
		r.Skills = append(r.Skills, CatalogBonus{x.Type, d.Name(x.Type), x.Attr, x.E4, nonNil(x.Activities)})
	}
	for _, a := range catalogActivityIDs {
		r.Activities = append(r.Activities, CatalogActivity{a, ActivityName(a)})
	}
	r.Structures = nonNil(r.Structures)
	r.Rigs = nonNil(r.Rigs)
	r.Filters = nonNil(r.Filters)
	r.ServiceModules = nonNil(r.ServiceModules)
	r.Decryptors = nonNil(r.Decryptors)
	r.Implants = nonNil(r.Implants)
	r.Skills = nonNil(r.Skills)
	return r
}

// Search kinds.
const (
	SearchBuildable = "buildable"
	SearchPlannable = "plannable"
	SearchAny       = "any"
)

const (
	searchDefaultLimit = 20
	searchMaxLimit     = 50
)

// SearchInput is the Search input. Kind "" means "any"; Limit 0 means 20 and
// more than 50 is cut to 50.
type SearchInput struct {
	Text  string `json:"text"`
	Limit int    `json:"limit"`
	Kind  string `json:"kind"`
}

// SearchHit is one matching type.
type SearchHit struct {
	TypeID   int32  `json:"typeId"`
	Name     string `json:"name"`
	Group    int32  `json:"group"`
	Category int32  `json:"category"`
}

// Search finds types by name. Kinds: "buildable" (the type has a producer),
// "plannable" (buildable, or a market-only leaf) and "any" (every type of the
// pack). Blueprint ids are not searched. Matching is a case-insensitive
// substring of the name. The order is: an exact name match, then names that
// start with the text, then other substring matches, then a type whose id is
// the text (as a number); each bucket is sorted by case-folded name, then id.
// An empty text, a negative limit or an unknown kind is ErrBadInput.
func Search(d *Data, in SearchInput) ([]SearchHit, error) {
	text := strings.ToLower(strings.TrimSpace(in.Text))
	if text == "" {
		return nil, fmt.Errorf("%w: search text is empty", ErrBadInput)
	}
	if in.Limit < 0 {
		return nil, fmt.Errorf("%w: search limit is negative", ErrBadInput)
	}
	kind := in.Kind
	switch kind {
	case "":
		kind = SearchAny
	case SearchBuildable, SearchPlannable, SearchAny:
	default:
		return nil, fmt.Errorf("%w: unknown search kind %q", ErrBadInput, in.Kind)
	}
	limit := in.Limit
	if limit == 0 {
		limit = searchDefaultLimit
	}
	limit = min(limit, searchMaxLimit)
	var wantID int64 = -1
	if n, err := strconv.ParseInt(text, 10, 32); err == nil && n >= 0 {
		wantID = n
	}
	type cand struct {
		t      TypeRow
		bucket int
		fold   string
	}
	// Every blueprint of the pack has a Blueprints row, so that set is
	// complete; a real pack lists blueprints in Types too and they are skipped.
	isBP := make(map[int32]bool, len(d.pack.Blueprints))
	for _, bp := range d.pack.Blueprints {
		isBP[bp.ID] = true
	}
	var cs []cand
	for _, t := range d.pack.Types {
		if isBP[t.ID] {
			continue
		}
		switch kind {
		case SearchBuildable:
			if len(d.producers[t.ID]) == 0 {
				continue
			}
		case SearchPlannable:
			if len(d.producers[t.ID]) == 0 && !d.IsMarketOnly(t.ID) {
				continue
			}
		}
		fold := strings.ToLower(t.Name)
		b := -1
		switch {
		case fold != "" && fold == text:
			b = 0
		case fold != "" && strings.HasPrefix(fold, text):
			b = 1
		case fold != "" && strings.Contains(fold, text):
			b = 2
		case int64(t.ID) == wantID:
			b = 3
		}
		if b >= 0 {
			cs = append(cs, cand{t, b, fold})
		}
	}
	slices.SortFunc(cs, func(a, b cand) int {
		return cmp.Or(cmp.Compare(a.bucket, b.bucket), cmp.Compare(a.fold, b.fold), cmp.Compare(a.t.ID, b.t.ID))
	})
	out := []SearchHit{}
	for _, c := range cs {
		if len(out) == limit {
			break
		}
		out = append(out, SearchHit{c.t.ID, c.t.Name, c.t.Group, c.t.Category})
	}
	return out, nil
}

// activityKind is the node-kind name of an activity id, the same name a
// producer of that activity carries: manufacturing, reaction, schematic
// (planetary), copy, research (ME and TE both; the numeric activity tells them
// apart), invention. An unlisted id is "activity_N".
func activityKind(id int8) string {
	switch id {
	case 0:
		return string(KindSchematic)
	case 1:
		return string(KindManufacturing)
	case 3, 4:
		return string(KindResearch)
	case 5:
		return string(KindCopy)
	case 8:
		return string(KindInvention)
	case 11:
		return string(KindReaction)
	}
	return "activity_" + strconv.Itoa(int(id))
}

// RecipeInput is the Recipe input: a type id or a blueprint id.
type RecipeInput struct {
	TypeID int32 `json:"typeId"`
}

// RecipeSkill is a job-time skill that applies to a recipe's activity.
type RecipeSkill struct {
	TypeID int32  `json:"typeId"`
	Name   string `json:"name"`
	Attr   int32  `json:"attr"`
	E4     int64  `json:"e4"`
}

// RecipeActivity is one recipe. For a type it is a producer (manufacturing,
// reaction or schematic); for a blueprint id it is each activity of the
// blueprint. Kind is the node-kind name (see activityKind), the same for an
// activity whichever way it is asked. BlueprintID is the schematic id for a
// schematic. Seconds is the base time (a schematic's cycle). RunsPerCopy is
// the blueprint's maximum runs per copy (0 for a schematic). ProbE4 is set for
// invention only. Skills are the job-time skills of Pack.Skills for the
// activity; TimeSkills, on manufacturing only (absent from the JSON when
// none), are the blueprint's required skills with attribute 1982
// (manufactureTimePerLevel): Attr is 1982 and E4 the change per level, and
// the plan reads their levels from Skills.Levels.
type RecipeActivity struct {
	Kind          string        `json:"kind"`
	Activity      int8          `json:"activity"`
	BlueprintID   int32         `json:"blueprintId"`
	BlueprintName string        `json:"blueprintName"`
	Seconds       int64         `json:"seconds"`
	Inputs        []PlanQty     `json:"inputs"`
	Outputs       []PlanQty     `json:"outputs"`
	RunsPerCopy   int64         `json:"runsPerCopy"`
	ProbE4        int64         `json:"probE4"`
	Skills        []RecipeSkill `json:"skills"`
	TimeSkills    []RecipeSkill `json:"timeSkills,omitempty"`
}

// RecipeResult is the Recipe answer. Blueprint is true when TypeID is a
// blueprint id.
type RecipeResult struct {
	TypeID     int32            `json:"typeId"`
	Name       string           `json:"name"`
	Blueprint  bool             `json:"blueprint"`
	MarketOnly bool             `json:"marketOnly"`
	Activities []RecipeActivity `json:"activities"`
}

func qtys(in []Qty) []PlanQty {
	out := make([]PlanQty, 0, len(in))
	for _, q := range in {
		out = append(out, PlanQty{TypeID: q.Type, Quantity: q.N})
	}
	return out
}

func (d *Data) recipeSkills(activity int8) []RecipeSkill {
	out := []RecipeSkill{}
	for _, s := range d.pack.Skills {
		if slices.Contains(s.Activities, activity) {
			out = append(out, RecipeSkill{s.Type, d.Name(s.Type), s.Attr, s.E4})
		}
	}
	return out
}

// attrManufactureTimePerLevel is the SDE attribute of a required skill that
// shortens manufacturing per level (Activity.TimeSkills).
const attrManufactureTimePerLevel = 1982

// recipeTimeSkills lists a manufacturing activity's TimeSkills; nil for any
// other activity or when there are none.
func (d *Data) recipeTimeSkills(activity int8, ts []TimeSkill) []RecipeSkill {
	if activity != 1 || len(ts) == 0 {
		return nil
	}
	out := make([]RecipeSkill, 0, len(ts))
	for _, s := range ts {
		out = append(out, RecipeSkill{s.Type, d.Name(s.Type), attrManufactureTimePerLevel, s.E4})
	}
	return out
}

// Recipe describes one node: for a type its producers (manufacturing,
// reaction, schematic, in that order), for a blueprint id its activities in
// pack order, each with inputs, outputs, runs per copy and skills. An id that
// is neither is ErrUnknownType; a type id of 0 or less (a missing field) is
// ErrBadInput. A blueprint id lists that blueprint's own activities only: the
// invention of a T2 blueprint is on the T1 blueprint id, not on the T2 one.
func Recipe(d *Data, in RecipeInput) (*RecipeResult, error) {
	id := in.TypeID
	if id <= 0 {
		return nil, fmt.Errorf("%w: typeId is required", ErrBadInput)
	}
	// Blueprints are checked first: a real pack lists them in Types too.
	for _, bp := range d.pack.Blueprints {
		if bp.ID != id {
			continue
		}
		r := &RecipeResult{TypeID: id, Name: d.Name(id), Blueprint: true, Activities: []RecipeActivity{}}
		for _, act := range bp.Acts {
			r.Activities = append(r.Activities, RecipeActivity{Kind: activityKind(act.ID), Activity: act.ID, BlueprintID: id,
				BlueprintName: d.Name(id), Seconds: act.Time, Inputs: qtys(act.Mats), Outputs: qtys(act.Prods),
				RunsPerCopy: bp.MaxRuns, ProbE4: act.ProbE4, Skills: d.recipeSkills(act.ID),
				TimeSkills: d.recipeTimeSkills(act.ID, act.TimeSkills)})
		}
		return r, nil
	}
	if _, ok := d.types[id]; ok {
		r := &RecipeResult{TypeID: id, Name: d.Name(id), MarketOnly: d.IsMarketOnly(id), Activities: []RecipeActivity{}}
		for _, p := range d.producers[id] {
			a := RecipeActivity{Kind: string(p.Kind), Activity: p.Activity, BlueprintID: p.BlueprintID,
				BlueprintName: d.Name(p.BlueprintID), Seconds: p.Time, Inputs: qtys(p.Inputs),
				Outputs: []PlanQty{{TypeID: id, Quantity: p.OutQty}}, RunsPerCopy: p.MaxRuns, ProbE4: p.ProbE4,
				Skills: d.recipeSkills(p.Activity)}
			if p.Kind == ProducerManufacturing {
				a.TimeSkills = d.recipeTimeSkills(p.Activity, d.timeSkills[p.BlueprintID])
			}
			r.Activities = append(r.Activities, a)
		}
		return r, nil
	}
	return nil, fmt.Errorf("%w: %d", ErrUnknownType, id)
}

// FacilityTermsInput is the input of the FacilityTerms op (engine 2.0.0, spec
// C11): the bonuses and placement verdicts of one facility, as the Facilities
// screen shows them. Name the product by ProductTypeID (one row) or by
// FilterID (one row per product group of the target filter), never both.
// Activity is 1 (manufacturing) or 11 (reactions); the other activities are
// bad input. ME and TE are the blueprint levels (0..10 and 0..20, reactions
// ignore them); Skills and RigOverlap are the plan's.
type FacilityTermsInput struct {
	ProductTypeID int32      `json:"productTypeId,omitempty"`
	FilterID      int32      `json:"filterId,omitempty"`
	Activity      int8       `json:"activity"`
	Facility      Facility   `json:"facility"`
	ME            int64      `json:"me"`
	TE            int64      `json:"te"`
	Skills        Skills     `json:"skills"`
	RigOverlap    RigOverlap `json:"rigOverlap,omitempty"`
}

// FacilityTermsRow is the terms and verdict for one product. For a filter,
// TypeID is the lowest type id of GroupID that has a blueprint for the
// activity. Material and Time are the blocks a plan job of the same facility
// carries. CanBuild is false when any warning blocks: the node would get no
// job in a plan. Warnings holds the facility terms warnings (rig_overlap and
// the other rig codes), the placement verdicts (service_missing,
// supercap_requires_sotiyo, capital_requires_35881, reaction_highsec,
// facility_activity_unsupported, rig_factor_nonpositive), sov_upgrade_unconfirmed,
// no_rig and rig_filter_excludes, from the code that validates a plan job,
// sorted as a plan sorts its warnings.
type FacilityTermsRow struct {
	GroupID  int32             `json:"groupId"`
	TypeID   int32             `json:"typeId"`
	Material PlanMaterialTerms `json:"material"`
	Time     PlanTimeTerms     `json:"time"`
	CanBuild bool              `json:"canBuild"`
	Warnings []PlanWarning     `json:"warnings"`
}

// FacilityTermsResult is the output of the FacilityTerms op: one row for a
// product, one per product group (in group id order) for a filter.
type FacilityTermsResult struct {
	Rows []FacilityTermsRow `json:"rows"`
}

// FacilityTermsOp answers the FacilityTerms op. Its verdicts come from the
// planner's own placement code (validate, rigGuard, noRigWarn), run on a
// scratch planner, so the screen and a plan job cannot disagree. A product
// that is no type is ErrUnknownType (and ErrBadInput); a product with no
// producer for the activity, and any input out of range, is ErrBadInput.
func FacilityTermsOp(d *Data, in FacilityTermsInput) (*FacilityTermsResult, error) {
	if (in.ProductTypeID != 0) == (in.FilterID != 0) {
		return nil, badf("exactly one of productTypeId and filterId is required")
	}
	if in.Activity != 1 && in.Activity != 11 {
		return nil, badf("activity is neither 1 (manufacturing) nor 11 (reactions)")
	}
	// The plan's own shape checks (facility, skills, levels, overlap), with a
	// placeholder target.
	if err := validate(PlanInput{Targets: []TargetInput{{TypeID: 1, Quantity: 1}},
		Manufacturing: in.Facility, Reactions: in.Facility, Skills: in.Skills,
		RigOverlap: in.RigOverlap, ME: in.ME, TE: in.TE}); err != nil {
		return nil, err
	}
	buildable := func(id int32) bool {
		for _, p := range d.producers[id] {
			if p.Activity == in.Activity {
				return true
			}
		}
		return false
	}
	var picks []int32
	if in.ProductTypeID != 0 {
		if _, ok := d.types[in.ProductTypeID]; !ok {
			return nil, fmt.Errorf("%w: %w: productTypeId", ErrBadInput, ErrUnknownType)
		}
		if !buildable(in.ProductTypeID) {
			return nil, badf("productTypeId has no blueprint for activity %d", in.Activity)
		}
		picks = []int32{in.ProductTypeID}
	} else {
		fi := slices.IndexFunc(d.pack.Filters, func(f Filter) bool { return f.ID == in.FilterID })
		if fi < 0 {
			return nil, badf("filterId is not a target filter of the pack")
		}
		f := d.pack.Filters[fi]
		low := map[int32]int32{} // group -> lowest buildable type id
		for id, tr := range d.types {
			if !filterHas(f, tr) || !buildable(id) {
				continue
			}
			if cur, ok := low[tr.Group]; !ok || id < cur {
				low[tr.Group] = id
			}
		}
		groups := make([]int32, 0, len(low))
		for g := range low {
			groups = append(groups, g)
		}
		slices.Sort(groups)
		for _, g := range groups {
			picks = append(picks, low[g])
		}
	}
	res := &FacilityTermsResult{Rows: make([]FacilityTermsRow, 0, len(picks))}
	for _, id := range picks {
		res.Rows = append(res.Rows, d.facilityTermsRow(in, id))
	}
	return res, nil
}

// facilityTermsRow runs the planner's per-job checks for one product on a
// scratch planner and reads the warnings it records.
func (d *Data) facilityTermsRow(in FacilityTermsInput, typeID int32) FacilityTermsRow {
	p := &planner{d: d, in: PlanInput{Skills: in.Skills, RigOverlap: in.RigOverlap},
		warns: warnSet{}, rules: map[string]string{}}
	act, fac := in.Activity, in.Facility
	gn := GraphNode{TypeID: typeID, Activity: ActivityID(act)}
	terms := p.facilityTerms(gn.Key(), typeID, act, fac, in.ME, in.TE)
	be := p.validate(gn, act, fac)
	if be == nil {
		be = p.rigGuard(typeID, act, terms)
	}
	// A blocked node has no job, so it carries no term warnings (as in produce).
	if be == nil {
		p.termWarnings(terms, gn.Key())
		if len(fac.RigTypeIDs) > 0 && len(terms.RigTypeIDs) == 0 {
			p.noRigWarn(typeID, act, fac)
		}
		if act == 1 {
			p.timeSkillsUnsetWarn(typeID, gn.Key())
		}
	} else {
		p.warns.addNode(be.code, typeID, gn.Key(), "", be.detail)
	}
	for n, text := range p.rules {
		p.warns.add("rule_unverified", 0, "", n+": "+text)
	}
	row := FacilityTermsRow{GroupID: d.types[typeID].Group, TypeID: typeID,
		Material: terms.MaterialBlock(), Time: terms.TimeBlock(), CanBuild: be == nil,
		Warnings: p.warns.sorted()}
	for _, w := range row.Warnings {
		if w.Severity == SeverityBlocking {
			row.CanBuild = false
		}
	}
	return row
}

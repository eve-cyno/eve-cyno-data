package industry

import (
	"math"
	"math/big"
	"slices"
	"sort"
)

// Facility is the place a job runs: an optional structure and its rigs.
// Security is "high", "low" or "null".
type Facility struct {
	// StructureTypeID 0 is the baseline: an NPC station with no structure
	// bonus. The placement is then not judged: the hull rules (supercapital and
	// capital shipyards) are skipped, while the reaction rule (no reaction in
	// high sec) still applies; the activity rule needs a named structure, so it
	// passes.
	StructureTypeID int32   `json:"structureTypeId"`
	RigTypeIDs      []int32 `json:"rigTypeIds"`
	Security        string  `json:"security"`
	// PlaceID is the station or structure the facility is, 0 when unknown.
	// The haul list moves stock from other places to it.
	PlaceID int64 `json:"placeId,omitempty"`
	// SystemID is the solar system of the facility, whose cost index the
	// fee pass reads (Snapshots.Indices); 0 is unknown.
	SystemID int64 `json:"systemId,omitempty"`
	// TaxE4 is the structure owner's facility tax (times 10000, 0..10000).
	// It counts at most the pack's structure_tax_cap; an NPC station (no
	// structure) pays the pack's npc_tax instead.
	TaxE4 int64 `json:"taxE4,omitempty"`
	// ActivityTaxE4 overrides TaxE4 for the activity it names (the activity id,
	// 1 manufacturing, 3 and 4 research, 5 copying, 8 invention, 11 reactions),
	// with the same bounds (0..10000) and the same cap. An activity it does
	// not name pays TaxE4.
	ActivityTaxE4 map[int8]int64 `json:"activityTaxE4,omitempty"`
	// Services lists the service module type ids online in the structure.
	// nil means not judged (no service rule runs); present, even empty, means
	// judged: a job whose module is missing gets the blocking service_missing
	// (manufacturing 35878, a capital ship 35877 or 35881, a supercapital
	// 35877, research and copying 35891 or 45550, invention 35886, a reaction
	// the reactor of its formula group).
	Services []int32 `json:"services,omitempty"`
	// Exordium marks a facility under the Exordium fee rules, which the
	// engine does not model: the plan only warns fee_rule_unverified.
	Exordium bool `json:"exordium,omitempty"`
	// SovUpgradeConfirmed is the user's word that the system holds the
	// sovereignty upgrade (SDE type 81623, Special.SovUpgrade) a supercapital
	// build needs. The engine cannot read it, so false or unset on a
	// supercapital in a Sotiyo only warns sov_upgrade_unconfirmed, and only
	// when the placement passes.
	SovUpgradeConfirmed bool `json:"sovUpgradeConfirmed,omitempty"`
}

// Skills holds the trained levels (0 to 5) that shorten jobs, and the
// implants plugged in. Industry and Advanced Industry shorten manufacturing,
// Advanced Industry also copying, research and invention (SDE effects 5903,
// 5906, 5907, 5909 and 5910 on skill 3388), Reactions shortens reactions,
// Science copying, Research TE research and Metallurgy ME research. Implants
// lists implant type ids of the pack's implant table.
//
// Levels vs the named fields: the named fields (Industry, AdvancedIndustry,
// Reactions, Science, Research, Metallurgy) are the only source of those six
// skills; Levels is never read for them, even when it carries their type ids
// (3380, 3388, ...). Levels holds the trained level (0 to 5) of every other
// skill by skill type id, at most 64 entries; a missing skill is level 0. Only
// a manufacturing job's required skills with attribute 1982
// (manufactureTimePerLevel, see timeSkillFactors) are read from it: the ids
// Recipe lists as timeSkills. A manufacturing node whose blueprint has such
// skills and none of them in Levels gets the info warning time_skills_unset.
type Skills struct {
	Industry         int64           `json:"industry"`
	AdvancedIndustry int64           `json:"advancedIndustry"`
	Reactions        int64           `json:"reactions"`
	Science          int64           `json:"science,omitempty"`
	Research         int64           `json:"research,omitempty"`
	Metallurgy       int64           `json:"metallurgy,omitempty"`
	Implants         []int32         `json:"implants,omitempty"`
	Levels           map[int32]int64 `json:"levels,omitempty"`
}

// RigOverlap says how several rigs of one kind (material, time, cost)
// combine. "multiply" (the default, spec C9) multiplies one factor per rig,
// as EVE stacks other bonuses; "sum" adds their bonuses (EVE Ref's reading);
// "strongest" keeps the one of largest |bonus x security|. All three are
// UNVERIFIED until an in-game case settles it. No mode may give a factor at
// or below zero (rigFactors).
type RigOverlap string

const (
	RigOverlapMultiply  RigOverlap = "multiply"
	RigOverlapSum       RigOverlap = "sum"
	RigOverlapStrongest RigOverlap = "strongest"
)

// rigFactors turns the bonus x security products (E8) of the rigs of one
// kind, in rig type id order, into the rig factors at scale 1e10 that the
// modifiers multiply: one per rig for multiply (and ""), one summed factor
// 1e10 + sum for sum, the factor of strongestRig for strongest, none for no
// rig. ok is false when any factor is at or below zero: such a factor would
// give no or negative material, time or cost, and the caller blocks. ok is
// also false (with no factors) when a sum or a factor leaves int64: the pack's
// values and the number of rigs are not bounded, so the arithmetic is checked.
func rigFactors(products []int64, mode RigOverlap) ([]int64, bool) {
	if len(products) == 0 {
		return nil, true
	}
	var terms []int64
	switch mode {
	case RigOverlapSum:
		var sum int64
		for _, v := range products {
			s, ok := addChecked(sum, v)
			if !ok {
				return nil, false
			}
			sum = s
		}
		terms = []int64{sum}
	case RigOverlapStrongest:
		terms = []int64{products[strongestRig(products)]}
	default:
		terms = products
	}
	fs := make([]int64, 0, len(terms))
	for _, v := range terms {
		f, ok := addChecked(e10, v)
		if !ok {
			return nil, false
		}
		fs = append(fs, f)
	}
	for _, f := range fs {
		if f <= 0 {
			return fs, false
		}
	}
	return fs, true
}

// strongestRig is the index of the largest |bonus x security| product; a tie
// keeps the first (the lowest rig type id).
func strongestRig(products []int64) int {
	abs := func(v int64) int64 {
		if v == math.MinInt64 {
			return math.MaxInt64 // -MinInt64 does not fit; it is still the largest
		}
		if v < 0 {
			return -v
		}
		return v
	}
	best := 0
	for i, v := range products[1:] {
		if abs(v) > abs(products[best]) {
			best = i + 1
		}
	}
	return best
}

// TermOptions are the settings of one FacilityTermsOpt call. The zero value
// is the default (Overlap multiply).
type TermOptions struct {
	Overlap RigOverlap
}

// RigMatch is one rig bonus row that applies to a product. BonusE4 is the
// rig's own bonus for Kind; HighE4, LowE4 and NullE4 are its security
// multipliers (attributes 2355, 2356, 2357). HighAllowed is false when the
// rig has no high-sec multiplier (it cannot be fitted or used in high sec).
type RigMatch struct {
	RigTypeID             int32
	FilterID              int32
	Kind                  string
	StructAttr            int32
	BonusE4               int64
	HighE4, LowE4, NullE4 int64
	HighAllowed           bool
}

// RigOverlapNote names the rigs that overlapped on one kind.
type RigOverlapNote struct {
	Kind       string
	RigTypeIDs []int32
	// Overflow marks a NonPositive note whose cause is a bonus x security
	// product past int64, not a factor at or below zero.
	Overflow bool
}

// Terms is the modifier set of one job at one facility. CostE4 is the
// structure's job cost factor for the activity (10000 when none); rig cost
// bonuses are not read here (the cost pass owns them). Overlaps lists each
// kind where more than one applicable rig was installed. NonPositive lists
// each kind whose rig factors (under the overlap setting) hold one at or
// below zero, with the rigs that gave it: the planner blocks the node
// (rig_factor_nonpositive), and Material or Time is then not usable.
type Terms struct {
	Material    MaterialModifier
	Time        TimeModifier
	CostE4      int64
	RigTypeIDs  []int32
	Overlaps    []RigOverlapNote
	NonPositive []RigOverlapNote
	Warnings    []string
	// MaterialRigs and TimeRigs are the rigs used for each kind, as the
	// job's wire blocks list them (information; nothing computes with them).
	MaterialRigs, TimeRigs RigSet
	// Overlap is the effective rig overlap mode of the call (multiply when
	// the option was empty).
	Overlap RigOverlap
}

// RigSet is the wire summary of the rigs of one kind: the rigs used (by type
// id, with their raw bonus) and SecurityE4, the security multiplier they
// share (10000 with no rig, or when the rigs' multipliers differ).
type RigSet struct {
	Rigs       []PlanRigTerm
	SecurityE4 int64
}

// noRigSet is the RigSet of a kind with no rig.
var noRigSet = RigSet{SecurityE4: 10000}

const (
	attrSecHigh = 2355
	attrSecLow  = 2356
	attrSecNull = 2357

	warnRigHighsec     = "rig_disallowed_highsec"
	warnRigOverlap     = "rig_overlap"
	warnRigUnknown     = "rig_unknown"
	warnRigSize        = "rig_size_mismatch"
	warnRigUnmodelled  = "rig_unmodelled"
	warnStructUnknown  = "structure_unknown"
	warnRigNoStructure = "rig_no_structure"
	warnImplantUnknown = "implant_unknown"
	warnImplantSlot    = "implant_slot_conflict"
	warnProduct        = "product_type_unknown"
	warnSecurity       = "security_unknown"
)

// ApplicableRigs lists the rig bonus rows that apply to a product for an
// activity, sorted by (RigTypeID, Kind, FilterID). A row applies when the
// product's group is in the filter's Groups or its category is in the
// filter's Categories (EVE Ref's reading of the SDE, UNVERIFIED in game).
// An unknown product type matches nothing. A row with Filter 0 names no
// product filter. On a rig that carries the security attributes 2355-2357
// and has a material or time kind (the standard science rigs, for example
// groups 1843, 1845, 1847 and 1849) it means "all blueprints" and matches
// every product. Other Filter 0 rows are not returned: a structure's own rows,
// cost rows (the cost pass reads them) and rows of rigs without security
// attributes (FacilityTermsOpt reports those with rig_unmodelled).
func (d *Data) ApplicableRigs(productTypeID int32, activity int8) []RigMatch {
	tr, ok := d.types[productTypeID]
	if !ok {
		return nil
	}
	filters := make(map[int32]Filter, len(d.pack.Filters))
	for _, f := range d.pack.Filters {
		filters[f.ID] = f
	}
	var out []RigMatch
	for _, ms := range d.pack.ModSources {
		if ms.Activity != activity {
			continue
		}
		if ms.Filter == 0 {
			if (ms.Kind != "material" && ms.Kind != "time") || !d.rigHasSecurityAttrs(ms.Type) {
				continue
			}
		} else if f, ok := filters[ms.Filter]; !ok || !filterHas(f, tr) {
			continue
		}
		m := RigMatch{RigTypeID: ms.Type, FilterID: ms.Filter, Kind: ms.Kind, StructAttr: ms.StructAttr}
		if ms.BonusAttr != 0 {
			m.BonusE4, _ = d.AttrE4(ms.Type, ms.BonusAttr)
		}
		var hi bool
		m.HighE4, hi = d.AttrE4(ms.Type, attrSecHigh)
		m.HighAllowed = hi && m.HighE4 != 0
		m.LowE4, _ = d.AttrE4(ms.Type, attrSecLow)
		m.NullE4, _ = d.AttrE4(ms.Type, attrSecNull)
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.RigTypeID != b.RigTypeID {
			return a.RigTypeID < b.RigTypeID
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.FilterID < b.FilterID
	})
	return out
}

func filterHas(f Filter, t TypeRow) bool {
	for _, g := range f.Groups {
		if g == t.Group {
			return true
		}
	}
	for _, c := range f.Categories {
		if c == t.Category {
			return true
		}
	}
	return false
}

// structureE4 is the structure's own bonus of a kind for an activity (a
// ModSource row with Filter 0), or 10000 when it has none.
func (d *Data) structureE4(structureTypeID int32, activity int8, kind string) int64 {
	if structureTypeID == 0 {
		return 10000
	}
	for _, i := range d.modSourcesByType[structureTypeID] {
		ms := d.pack.ModSources[i]
		if ms.Type == structureTypeID && ms.Activity == activity && ms.Kind == kind && ms.Filter == 0 {
			if v, ok := d.AttrE4(structureTypeID, ms.StructAttr); ok {
				return v
			}
		}
	}
	return 10000
}

// skillLevel maps the skill bonus attribute of a pack Skill row to the level
// the caller trained: 440 Industry, 1961 Advanced Industry, 452 Science,
// 453 Research, 468 Metallurgy, 2660 Reactions.
func skillLevel(attr int32, s Skills) (int64, bool) {
	switch attr {
	case 440:
		return s.Industry, true
	case 1961:
		return s.AdvancedIndustry, true
	case 452:
		return s.Science, true
	case 453:
		return s.Research, true
	case 468:
		return s.Metallurgy, true
	case 2660:
		return s.Reactions, true
	}
	return 0, false
}

func hasActivity(acts []int8, a int8) bool {
	for _, x := range acts {
		if x == a {
			return true
		}
	}
	return false
}

// timeSkillFactors is the term of a manufacturing job's required skills with
// attribute 1982 (manufactureTimePerLevel; Tech II and other blueprints)
// (analysis 34
// section 4.3, industry spec 2026-12-02 section 6.1): one factor 10000 + E4*level/100
// per required skill of the product's blueprint that carries
// manufactureTimePerLevel, in skill id order, at the level Skills.Levels
// gives. A skill at level 0 adds no factor, so a plan without Levels keeps
// its seconds and its terms.
func (d *Data) timeSkillFactors(productTypeID int32, s Skills) []int64 {
	var out []int64
	for _, ts := range d.mfgTimeSkills(productTypeID) {
		if lvl := s.Levels[ts.Type]; lvl != 0 {
			out = append(out, 10000+ts.E4*lvl/100)
		}
	}
	return out
}

// skillFactors returns the E4 time factor of each skill and implant that
// applies to the activity, in pack order (skills by type id, then implants by
// attribute), and the warning codes. A skill row's E4 is the per-level
// percentage times 10000 (-40000 is -4 % per level), so the factor is
// 10000 + E4*level/100. Which skills apply to which activity is the pack's
// (SDE) Activities list, not code. Two implants of one slot (one attribute)
// do not stack in the game: the stronger counts and the call warns.
func (d *Data) skillFactors(activity int8, s Skills) ([]int64, []string) {
	var out []int64
	for _, sk := range d.pack.Skills {
		if !hasActivity(sk.Activities, activity) {
			continue
		}
		lvl, ok := skillLevel(sk.Attr, s)
		if !ok {
			continue
		}
		out = append(out, 10000+sk.E4*lvl/100)
	}
	warn := map[string]bool{}
	slot := map[int32]int64{} // implant attribute -> strongest E4
	ids := slices.Clone(s.Implants)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	for _, id := range ids {
		idx := slices.IndexFunc(d.pack.Implants, func(im Implant) bool { return im.Type == id })
		if idx < 0 {
			warn[warnImplantUnknown] = true
			continue
		}
		im := d.pack.Implants[idx]
		if !hasActivity(im.Activities, activity) {
			continue
		}
		if cur, dup := slot[im.Attr]; dup {
			warn[warnImplantSlot] = true
			if im.E4 >= cur {
				continue
			}
		}
		slot[im.Attr] = im.E4
	}
	attrs := make([]int32, 0, len(slot))
	for a := range slot {
		attrs = append(attrs, a)
	}
	slices.Sort(attrs)
	for _, a := range attrs {
		out = append(out, 10000+slot[a]/100)
	}
	return out, sortedKeys(warn)
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// structureKnown reports whether the pack knows the structure type: a
// Structures row or any modifier row of the type.
func (d *Data) structureKnown(id int32) bool {
	return slices.ContainsFunc(d.pack.Structures, func(s Structure) bool { return s.Type == id }) ||
		len(d.modSourcesByType[id]) > 0
}

// rigAttr returns the size and security row of a structure rig.
func (d *Data) rigAttr(id int32) (RigAttr, bool) {
	i := slices.IndexFunc(d.pack.RigAttrs, func(r RigAttr) bool { return r.Type == id })
	if i < 0 {
		return RigAttr{}, false
	}
	return d.pack.RigAttrs[i], true
}

// rigHasSecurityAttrs reports whether the rig carries any of the security
// attributes 2355-2357.
func (d *Data) rigHasSecurityAttrs(id int32) bool {
	for _, a := range []int32{attrSecHigh, attrSecLow, attrSecNull} {
		if _, ok := d.AttrE4(id, a); ok {
			return true
		}
	}
	return false
}

// structureRigSize is the rig size a structure takes (0 when unknown).
func (d *Data) structureRigSize(id int32) int32 {
	for _, s := range d.pack.Structures {
		if s.Type == id {
			return s.RigSize
		}
	}
	return 0
}

// FacilityTerms is FacilityTermsOpt with the default options (rig overlap
// sum).
func (d *Data) FacilityTerms(productTypeID int32, activity int8, f Facility, me, te int64, s Skills) Terms {
	return d.FacilityTermsOpt(productTypeID, activity, f, me, te, s, TermOptions{})
}

// FacilityTermsOpt builds the material and time modifiers of one product job.
// Reactions ignore me and te.
//
// Facility checks come first: an unknown structure type adds
// structure_unknown and its factors are 1.0; an installed rig the pack does
// not know adds rig_unknown; a rig whose size differs from the structure's
// rig size adds rig_size_mismatch; both are ignored. A rig that does not
// apply to the product contributes nothing. A rig with no high-sec
// multiplier used in high sec contributes nothing and adds
// rig_disallowed_highsec. With no structure (StructureTypeID 0, an NPC
// station) no rig can be installed: a rig list adds rig_no_structure and
// every rig on it is ignored.
//
// A rig with none of the three security attributes 2355-2357 (SDE rows such
// as type 47883) is not an engineering or reactor rig of
// the usual kind: standard rigs carry effect 6842, which scales the bonus by
// attribute 2358, whereas these rigs have only effects 2663, 7098, 7099 and
// 7100, so their bonus is not security-scaled (the SDE defaults 2355-2357 to
// 1.0); they are the Outpost Conversion rigs (group 1984). The
// engine does not model them: it counts no bonus and adds rig_unmodelled.
// Only "all three absent" marks such a rig: a rig that has just one of the
// attributes (a null-only or low-only rig) is a normal rig. A rig with the
// security attributes whose bonus row has filter 0 is a standard rig that
// applies to all blueprints (see ApplicableRigs).
//
// When several rigs apply to one kind, TermOptions.Overlap decides (see
// rigFactors): "multiply" (default) gives one factor per rig, "sum" one
// factor 1 + sum(bonus x security multiplier), "strongest" the factor of the
// strongest rig. Either way the call adds rig_overlap and lists the rigs in
// Terms.Overlaps. A factor at or below zero is listed in Terms.NonPositive. Not modelled: effect 7099, which sets attribute 2594 to
// zero on the rigs of groups 1850 to 1862 fitted in the same structure (a
// way of cancelling other material-bonus rigs); it belongs with the model of
// such rigs.
func (d *Data) FacilityTermsOpt(productTypeID int32, activity int8, f Facility, me, te int64, s Skills, o TermOptions) Terms {
	if activity == 11 {
		me, te = 0, 0
	}
	warn := map[string]bool{}
	mm := NoBonus
	mm.ME = me
	sk, sw := d.skillFactors(activity, s)
	for _, w := range sw {
		warn[w] = true
	}
	if activity == 1 {
		sk = append(sk, d.timeSkillFactors(productTypeID, s)...)
	}
	tm := TimeModifier{TE: te, SkillsE4: sk, StructureE4: 10000}
	costE4 := int64(10000)
	structSize := int32(0)
	if f.StructureTypeID != 0 {
		if d.structureKnown(f.StructureTypeID) {
			mm.StructureE4 = d.structureE4(f.StructureTypeID, activity, "material")
			tm.StructureE4 = d.structureE4(f.StructureTypeID, activity, "time")
			costE4 = d.structureE4(f.StructureTypeID, activity, "cost")
			structSize = d.structureRigSize(f.StructureTypeID)
		} else {
			warn[warnStructUnknown] = true
		}
	}

	// Installed rigs the engine can use.
	installed := map[int32]bool{}
	rigIDs := f.RigTypeIDs
	if f.StructureTypeID == 0 && len(rigIDs) > 0 {
		warn[warnRigNoStructure] = true
		rigIDs = nil
	}
	for _, id := range rigIDs {
		ra, hasAttr := d.rigAttr(id)
		switch {
		case !hasAttr && len(d.modSourcesByType[id]) == 0:
			warn[warnRigUnknown] = true
		case hasAttr && structSize != 0 && ra.Size != 0 && ra.Size != structSize:
			warn[warnRigSize] = true
		default:
			if !d.rigHasSecurityAttrs(id) {
				warn[warnRigUnmodelled] = true
				continue
			}
			installed[id] = true
		}
	}

	type pick struct {
		rig        int32
		bonus, sec int64
	}
	chosen := map[string]map[int32]pick{} // kind -> rig -> its strongest row
	if _, ok := d.types[productTypeID]; !ok {
		// Copy and research jobs are keyed by their blueprint, which is not
		// a product type.
		if activity != 5 && activity != 3 && activity != 4 {
			warn[warnProduct] = true
		}
	} else if len(installed) > 0 {
		secKnown := f.Security == "high" || f.Security == "low" || f.Security == "null"
		if !secKnown {
			warn[warnSecurity] = true
		}
		for _, m := range d.ApplicableRigs(productTypeID, activity) {
			if !installed[m.RigTypeID] || !secKnown || (m.Kind != "material" && m.Kind != "time") {
				continue
			}
			var sec int64
			switch f.Security {
			case "high":
				if !m.HighAllowed {
					warn[warnRigHighsec] = true
					continue
				}
				sec = m.HighE4
			case "low":
				sec = m.LowE4
			default:
				sec = m.NullE4
			}
			if chosen[m.Kind] == nil {
				chosen[m.Kind] = map[int32]pick{}
			}
			// A row whose bonus x sec overflows int64 wins and stays, so the
			// factor pass below sees the overflow and blocks the node.
			cur, ok := chosen[m.Kind][m.RigTypeID]
			if !ok {
				chosen[m.Kind][m.RigTypeID] = pick{m.RigTypeID, m.BonusE4, sec}
				continue
			}
			v, vok := mulChecked(m.BonusE4, sec)
			cv, cok := mulChecked(cur.bonus, cur.sec)
			if cok && (!vok || v < cv) {
				chosen[m.Kind][m.RigTypeID] = pick{m.RigTypeID, m.BonusE4, sec}
			}
		}
	}

	used := map[int32]bool{}
	info := map[string]RigSet{"material": noRigSet, "time": noRigSet}
	var overlaps, nonPos []RigOverlapNote
	for _, kind := range []string{"material", "time"} {
		rigs := make([]pick, 0, len(chosen[kind]))
		for _, p := range chosen[kind] {
			rigs = append(rigs, p)
		}
		if len(rigs) == 0 {
			continue
		}
		sort.Slice(rigs, func(i, j int) bool { return rigs[i].rig < rigs[j].rig })
		if len(rigs) > 1 {
			warn[warnRigOverlap] = true
			note := RigOverlapNote{Kind: kind}
			for _, p := range rigs {
				note.RigTypeIDs = append(note.RigTypeIDs, p.rig)
			}
			overlaps = append(overlaps, note)
		}
		products := make([]int64, len(rigs))
		over := -1 // the first rig whose bonus x sec is past int64
		for i, p := range rigs {
			v, mok := mulChecked(p.bonus, p.sec)
			products[i] = v
			if !mok && over < 0 {
				over = i
			}
		}
		factors, ok := rigFactors(products, o.Overlap)
		over0 := over // before the strongest-only branch reuses over as an index
		if over >= 0 {
			factors, ok = nil, false // a bonus x sec past int64: blocked like a factor at or below zero
		}
		if o.Overlap == RigOverlapStrongest {
			// An overflowing product is the strongest; its 0 placeholder in
			// products must not hand the note to another rig.
			if over < 0 {
				over = strongestRig(products)
			}
			rigs = []pick{rigs[over]}
		}
		if !ok {
			note := RigOverlapNote{Kind: kind, Overflow: over0 >= 0}
			for _, p := range rigs {
				note.RigTypeIDs = append(note.RigTypeIDs, p.rig)
			}
			nonPos = append(nonPos, note)
		}
		_, sec := combineRigs(func() (b, s []int64) {
			for _, p := range rigs {
				b, s = append(b, p.bonus), append(s, p.sec)
			}
			return
		}())
		set := RigSet{SecurityE4: sec}
		for _, p := range rigs {
			used[p.rig] = true
			set.Rigs = append(set.Rigs, PlanRigTerm{TypeID: p.rig, BonusE4: p.bonus})
		}
		info[kind] = set
		if kind == "material" {
			mm.RigFactorsE10 = factors
		} else {
			tm.RigFactorsE10 = factors
		}
	}
	t := Terms{Material: mm, Time: tm, CostE4: costE4, Overlaps: overlaps, NonPositive: nonPos,
		MaterialRigs: info["material"], TimeRigs: info["time"], Overlap: o.Overlap}
	if t.Overlap == "" {
		t.Overlap = RigOverlapMultiply
	}
	for id := range used {
		t.RigTypeIDs = append(t.RigTypeIDs, id)
	}
	sort.Slice(t.RigTypeIDs, func(i, j int) bool { return t.RigTypeIDs[i] < t.RigTypeIDs[j] })
	t.Warnings = sortedKeys(warn)
	return t
}

// combineRigs folds rig bonuses into one (RigE4, SecurityE4) pair, the wire
// summary of the rigs used (RigSet.SecurityE4); the arithmetic uses rigFactors. The
// pair stands for 1 + sum(bonus_i x sec_i). When every rig has the same multiplier
// (the normal case: one security class) the sum of bonuses and that
// multiplier are exact. Otherwise the products fold into RigE4 with
// multiplier 10000, each product truncated toward zero. One RigE4 unit is
// 1e-6 of the modifier, and the truncation is exact only when bonus x sec is a
// multiple of 10000, which holds for the real values (bonuses and
// multipliers are multiples of 10000). The sum is exact and saturates at the
// int64 bounds instead of wrapping (wire only; the job numbers come from
// rigFactors).
func combineRigs(bonus, sec []int64) (rigE4, secE4 int64) {
	same := true
	for _, s := range sec[1:] {
		same = same && s == sec[0]
	}
	sum := new(big.Int)
	if same {
		for _, b := range bonus {
			sum.Add(sum, big.NewInt(b))
		}
		return saturateInt64(sum), sec[0]
	}
	v, ten := new(big.Int), big.NewInt(10000)
	for i := range bonus {
		v.Mul(big.NewInt(bonus[i]), big.NewInt(sec[i]))
		sum.Add(sum, v.Quo(v, ten)) // Quo truncates toward zero
	}
	return saturateInt64(sum), 10000
}

// saturateInt64 is v clamped to the int64 range.
func saturateInt64(v *big.Int) int64 {
	if r, ok := bigToInt64(v); ok {
		return r
	}
	if v.Sign() < 0 {
		return math.MinInt64
	}
	return math.MaxInt64
}

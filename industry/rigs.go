package industry

import (
	"sort"
)

// Facility is the place a job runs: an optional structure and its rigs.
// StructureTypeID 0 is an NPC station (no structure bonus). Security is
// "high", "low" or "null".
type Facility struct {
	StructureTypeID int32   `json:"structureTypeId"`
	RigTypeIDs      []int32 `json:"rigTypeIds"`
	Security        string  `json:"security"`
}

// Skills holds the trained levels (0 to 5) that shorten jobs.
type Skills struct {
	Industry         int64 `json:"industry"`
	AdvancedIndustry int64 `json:"advancedIndustry"`
	Reactions        int64 `json:"reactions"`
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

// Terms is the modifier set of one job at one facility.
type Terms struct {
	Material   MaterialModifier
	Time       TimeModifier
	RigTypeIDs []int32
	Warnings   []string
}

const (
	attrSecHigh = 2355
	attrSecLow  = 2356
	attrSecNull = 2357

	warnRigHighsec  = "rig_disallowed_highsec"
	warnRigStacking = "rig_stacking_unmodeled"
	warnProduct     = "product_type_unknown"
	warnSecurity    = "security_unknown"
)

// rigBonusAttr is the attribute that holds a rig's bonus for a kind:
// 2594/2593/2595 (material/time/cost) on engineering rigs, 2714/2713 on
// reactor rigs.
func rigBonusAttr(activity int8, kind string) int32 {
	if activity == 11 {
		switch kind {
		case "material":
			return 2714
		case "time":
			return 2713
		}
		return 0
	}
	switch kind {
	case "material":
		return 2594
	case "time":
		return 2593
	case "cost":
		return 2595
	}
	return 0
}

// ApplicableRigs lists the rig bonus rows that apply to a product for an
// activity, sorted by (RigTypeID, Kind, FilterID). A row applies when the
// product's group is in the filter's Groups or its category is in the
// filter's Categories (EVE Ref's reading of the SDE, UNVERIFIED in game).
// An unknown product type matches nothing.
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
		if ms.Activity != activity || ms.Filter == 0 {
			continue
		}
		f, ok := filters[ms.Filter]
		if !ok || !filterHas(f, tr) {
			continue
		}
		m := RigMatch{RigTypeID: ms.Type, FilterID: ms.Filter, Kind: ms.Kind, StructAttr: ms.StructAttr}
		if a := rigBonusAttr(activity, ms.Kind); a != 0 {
			m.BonusE4, _ = d.AttrE4(ms.Type, a)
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

// skillFactors returns the E4 time factor of each skill that applies:
// Industry -4 % and Advanced Industry -3 % per level for jobs, Reactions
// -4 % per level for reactions.
func skillFactors(activity int8, s Skills) []int64 {
	if activity == 11 {
		return []int64{10000 - 400*s.Reactions}
	}
	if activity == 1 {
		return []int64{10000 - 400*s.Industry, 10000 - 300*s.AdvancedIndustry}
	}
	return []int64{10000 - 400*s.Industry}
}

// FacilityTerms builds the material and time modifiers of one product job.
// Reactions ignore me and te. A rig that does not apply to the product
// contributes nothing; a rig with no high-sec multiplier used in high sec
// contributes nothing and adds the warning rig_disallowed_highsec. When
// several rigs apply to one kind the strongest is used (stacking is not
// modelled; warning rig_stacking_unmodeled).
func (d *Data) FacilityTerms(productTypeID int32, activity int8, f Facility, me, te int64, s Skills) Terms {
	if activity == 11 {
		me, te = 0, 0
	}
	mm := NoBonus
	mm.ME = me
	mm.StructureE4 = d.structureE4(f.StructureTypeID, activity, "material")
	tm := TimeModifier{TE: te, SkillsE4: skillFactors(activity, s),
		StructureE4: d.structureE4(f.StructureTypeID, activity, "time"), SecurityE4: 10000}
	warn := map[string]bool{}
	used := map[int32]bool{}

	if _, ok := d.types[productTypeID]; !ok {
		warn[warnProduct] = true
	} else if len(f.RigTypeIDs) > 0 {
		installed := map[int32]bool{}
		for _, id := range f.RigTypeIDs {
			installed[id] = true
		}
		type pick struct {
			rig        int32
			bonus, sec int64
		}
		best := map[string]*pick{}
		count := map[string]map[int32]bool{}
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
			if count[m.Kind] == nil {
				count[m.Kind] = map[int32]bool{}
			}
			count[m.Kind][m.RigTypeID] = true
			cur := best[m.Kind]
			if cur == nil || m.BonusE4*sec < cur.bonus*cur.sec {
				best[m.Kind] = &pick{m.RigTypeID, m.BonusE4, sec}
			}
		}
		for kind, p := range best {
			used[p.rig] = true
			if len(count[kind]) > 1 {
				warn[warnRigStacking] = true
			}
			if kind == "material" {
				mm.RigE4, mm.SecurityE4 = p.bonus, p.sec
			} else {
				tm.RigE4, tm.SecurityE4 = p.bonus, p.sec
			}
		}
	}
	t := Terms{Material: mm, Time: tm}
	for id := range used {
		t.RigTypeIDs = append(t.RigTypeIDs, id)
	}
	sort.Slice(t.RigTypeIDs, func(i, j int) bool { return t.RigTypeIDs[i] < t.RigTypeIDs[j] })
	for w := range warn {
		t.Warnings = append(t.Warnings, w)
	}
	sort.Strings(t.Warnings)
	return t
}

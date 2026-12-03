package industry

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// The placement rules of the validate pass (spec s6). The ids are SDE type,
// group and filter ids, checked against the real pack by the industrypack
// tests.
const (
	typeAzbel  int32 = 35826 // Azbel, engineering complex, rig size 3
	typeSotiyo int32 = 35827 // Sotiyo, engineering complex, rig size 4
	// groupTitan and groupSupercarrier are the supercapital ship groups. The
	// capital target filter (filterCapitalShips) holds neither, so a
	// supercapital is told apart by its group.
	groupTitan        int32 = 30
	groupSupercarrier int32 = 659
	// filterCapitalShips is the pack's "Capital Ships" target filter: the
	// dreadnought, carrier, force auxiliary, capital industrial and lancer
	// dreadnought groups.
	filterCapitalShips int32 = 11
	secHigh                  = "high"
)

// validate checks the placement of one manufacturing or reaction node before
// its jobs are built: the structure must offer the activity, a reaction is
// not run in high sec, a supercapital needs a Sotiyo outside high sec and a
// capital ship the capital shipyard (service module 35881, Special.CapShipyard)
// on a hull that fits it (Azbel or Sotiyo). It returns the blocked-node error
// of the first rule broken, so the node has no job, and adds the rules that
// only warn: the sovereignty upgrade a supercapital build needs
// (sov_upgrade_unconfirmed) and an installed rig whose filters exclude the
// product (rig_filter_excludes).
//
// The facility lists no service modules, so the shipyard rules check the
// hull and the security class the module can be onlined in (35877 and
// 35881 both fit only a hull of group 1404 and are not allowed in high sec;
// 35877 fits only the Sotiyo, 35881 the Azbel and the Sotiyo): they are
// necessary conditions, not proof that the module is installed.
func (p *planner) validate(gn GraphNode, act int8, fac Facility) *blockErr {
	d := p.d
	if fac.Security == secHigh && act == 11 {
		return block("reaction_highsec", "reactions cannot run in high security space; the node has no job")
	}
	if be := p.activitySupported(act, fac); be != nil {
		return be
	}
	// StructureTypeID 0 is the zero-value baseline (an NPC station, no
	// structure bonus), which the plan tests and goldens use for every hull:
	// the hull rules judge a named structure, so the baseline passes them.
	if act != 1 || fac.StructureTypeID == 0 {
		return nil
	}
	tr, ok := d.types[gn.TypeID]
	if !ok {
		return nil // product_type_unknown speaks for it
	}
	supercap := tr.Group == groupTitan || tr.Group == groupSupercarrier
	switch {
	case supercap:
		if fac.StructureTypeID != typeSotiyo || fac.Security == secHigh {
			return block("supercap_requires_sotiyo",
				"a supercapital needs a Sotiyo (service module %d) outside high security space, not structure %d in %q security; the node has no job",
				d.Special().SupercapShipyard, fac.StructureTypeID, fac.Security)
		}
		if !fac.SovUpgradeConfirmed {
			p.warns.add("sov_upgrade_unconfirmed", gn.TypeID, "",
				fmt.Sprintf("a supercapital build needs the sovereignty upgrade %d in the system; set the facility's sovUpgradeConfirmed once it is", d.Special().SovUpgrade))
		}
	case d.inFilter(filterCapitalShips, tr):
		if (fac.StructureTypeID != typeSotiyo && fac.StructureTypeID != typeAzbel) || fac.Security == secHigh {
			return block("capital_requires_35881",
				"a capital ship needs an Azbel or a Sotiyo (service module %d) outside high security space, not structure %d in %q security; the node has no job",
				d.Special().CapShipyard, fac.StructureTypeID, fac.Security)
		}
	}
	p.rigFilterWarns(gn.TypeID, tr, act, fac)
	return nil
}

// activitySupported blocks a known structure whose group offers no service for
// the activity: the pack's structure rows (ModSources with no filter) name the
// activities each structure group supports. An NPC station and a structure
// the pack does not know pass; structure_unknown speaks for the latter.
func (p *planner) activitySupported(act int8, fac Facility) *blockErr {
	d := p.d
	if fac.StructureTypeID == 0 {
		return nil
	}
	i := slices.IndexFunc(d.pack.Structures, func(s Structure) bool { return s.Type == fac.StructureTypeID })
	if i < 0 {
		return nil
	}
	group := d.pack.Structures[i].Group
	for _, s := range d.pack.Structures {
		if s.Group != group {
			continue
		}
		for _, mi := range d.modSourcesByType[s.Type] {
			if ms := d.pack.ModSources[mi]; ms.Activity == act && ms.Filter == 0 {
				return nil
			}
		}
	}
	return block("facility_activity_unsupported",
		"structure %d (group %d) offers no service for activity %d; the node has no job", fac.StructureTypeID, group, act)
}

// rigFilterWarns warns, once per rig, for each installed rig the pack knows
// for the activity whose target filters all exclude the product. The rig
// already adds nothing to the terms (FacilityTermsOpt skips a rig that does
// not apply), so this only says why.
func (p *planner) rigFilterWarns(typeID int32, tr TypeRow, act int8, fac Facility) {
	d := p.d
	seen := map[int32]bool{}
	for _, rig := range fac.RigTypeIDs {
		if seen[rig] {
			continue
		}
		seen[rig] = true
		var filters []int32
		applies := false
		for _, mi := range d.modSourcesByType[rig] {
			ms := d.pack.ModSources[mi]
			if ms.Type != rig || ms.Activity != act {
				continue
			}
			if ms.Filter == 0 {
				applies = true
				break
			}
			if i := slices.IndexFunc(d.pack.Filters, func(f Filter) bool { return f.ID == ms.Filter }); i >= 0 && filterHas(d.pack.Filters[i], tr) {
				applies = true
				break
			}
			if !slices.Contains(filters, ms.Filter) {
				filters = append(filters, ms.Filter)
			}
		}
		if applies || len(filters) == 0 {
			continue
		}
		slices.Sort(filters)
		names := make([]string, len(filters))
		for i, f := range filters {
			names[i] = strconv.Itoa(int(f))
		}
		p.warns.add("rig_filter_excludes", typeID, "",
			fmt.Sprintf("rig %d applies only to target filter(s) %s, which exclude this product (group %d, category %d)",
				rig, strings.Join(names, ", "), tr.Group, tr.Category))
	}
}

// inFilter reports whether the pack's filter with the id holds the type.
func (d *Data) inFilter(id int32, t TypeRow) bool {
	i := slices.IndexFunc(d.pack.Filters, func(f Filter) bool { return f.ID == id })
	return i >= 0 && filterHas(d.pack.Filters[i], t)
}

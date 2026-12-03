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
	// groupRefinery is the structure group of the refineries (Athanor, Tatara):
	// the only hulls the reactors (types 45537-45539) fit.
	groupRefinery int32 = 1406
	secHigh             = "high"
	secLow              = "low"
)

// capShipyardHulls are the structure types the capital shipyard (35881) fits,
// from the SDE fit data (canFitShipType1-10): the Azbel, the Sotiyo, the
// Fortizar (35833), the Keepstar and the other capital-class complexes
// (35834, 40340, 47512-47516), not the Raitaru.
var capShipyardHulls = []int32{35826, 35827, 35833, 35834, 40340, 47512, 47513, 47514, 47515, 47516}

// validate checks the placement of one manufacturing or reaction node before
// its jobs are built: a reaction runs in a refinery and not in high sec, a
// supercapital needs a Sotiyo outside empire space and a capital ship the
// capital shipyard (service module 35881, Special.CapShipyard) on a hull that
// fits it. It returns the blocked-node error of the first rule broken, so the
// node has no job, and adds the rule that only warns: the sovereignty upgrade
// a supercapital build needs (sov_upgrade_unconfirmed). It runs only for a
// node with runs (the game refuses only a job that exists); the rig warning
// (rig_filter_excludes) is the no_rig branch of produce, see noRigWarn.
//
// The facility lists no service modules, so the shipyard rules check the
// hull and the security class the module can be onlined in (SDE fit data:
// 35877 fits the Sotiyo only and carries disallowInEmpireSpace, so high and
// low sec are out; 35881 fits 35826, 35827, 35834, 40340 and 47512-47516 and
// carries disallowInHighSec only): they are necessary conditions, not proof
// that the module is installed. An unknown security class passes
// (security_unknown speaks for it).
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
		if fac.StructureTypeID != typeSotiyo || fac.Security == secHigh || fac.Security == secLow {
			return block("supercap_requires_sotiyo",
				"a supercapital needs a Sotiyo (service module %d) in null security space, not structure %d in %q security; the node has no job",
				d.Special().SupercapShipyard, fac.StructureTypeID, fac.Security)
		}
		if !fac.SovUpgradeConfirmed {
			p.warns.addNode("sov_upgrade_unconfirmed", gn.TypeID, gn.Key(), "",
				fmt.Sprintf("a supercapital build needs the sovereignty upgrade %d in the system; set the facility's sovUpgradeConfirmed once it is", d.Special().SovUpgrade))
		}
	// UNVERIFIED for the freighters, jump freighters and the Orca (groups 513,
	// 902, 941): filter 11 holds them, but the game rule that they need the
	// capital shipyard is not confirmed here; the rule follows the filter.
	case d.inFilter(filterCapitalShips, tr):
		if !slices.Contains(capShipyardHulls, fac.StructureTypeID) || fac.Security == secHigh {
			return block("capital_requires_35881",
				"a capital ship needs a hull that fits the capital shipyard (service module %d) outside high security space, not structure %d in %q security; the node has no job",
				d.Special().CapShipyard, fac.StructureTypeID, fac.Security)
		}
	}
	return nil
}

// activitySupported blocks the one placement the fit data proves wrong: a
// reaction in a known structure that is not a refinery (the reactors fit only
// group 1406). Manufacturing, copying, research and invention are never
// blocked: the manufacturing plant (35878) fits groups 1657, 1404 and 1406.
// An NPC station and a structure the pack does not know pass;
// structure_unknown speaks for the latter.
func (p *planner) activitySupported(act int8, fac Facility) *blockErr {
	if act != 11 || fac.StructureTypeID == 0 {
		return nil
	}
	i := slices.IndexFunc(p.d.pack.Structures, func(s Structure) bool { return s.Type == fac.StructureTypeID })
	if i < 0 || p.d.pack.Structures[i].Group == groupRefinery {
		return nil
	}
	return block("facility_activity_unsupported",
		"structure %d (group %d) is no refinery, the only structure group that fits a reactor; the node has no job",
		fac.StructureTypeID, p.d.pack.Structures[i].Group)
}

// noRigWarn is the warning of a node on which no installed rig applies: it
// says why with rig_filter_excludes when an installed rig the pack knows for
// the activity is excluded by its target filters, else no_rig. One warning for
// the node, never both: a rig that does apply makes this unneeded.
func (p *planner) noRigWarn(typeID int32, act int8, fac Facility) {
	d := p.d
	if tr, ok := d.types[typeID]; ok {
		for _, rig := range fac.RigTypeIDs {
			var filters []int32
			excluded := true
			for _, mi := range d.modSourcesByType[rig] {
				ms := d.pack.ModSources[mi]
				if ms.Type != rig || ms.Activity != act {
					continue // another activity says nothing about this job
				}
				if ms.Filter == 0 || d.inFilter(ms.Filter, tr) {
					excluded = false // the filter takes the product: the rig fails for another reason
					break
				}
				if !slices.Contains(filters, ms.Filter) {
					filters = append(filters, ms.Filter)
				}
			}
			if !excluded || len(filters) == 0 {
				continue
			}
			slices.Sort(filters)
			names := make([]string, len(filters))
			for i, f := range filters {
				names[i] = strconv.Itoa(int(f))
			}
			p.warns.addNode("rig_filter_excludes", typeID, NodeKey{typeID, ActivityID(act)}, "",
				fmt.Sprintf("no installed rig applies; rig %d applies only to target filter(s) %s, which exclude this product (group %d, category %d)",
					rig, strings.Join(names, ", "), tr.Group, tr.Category))
			return
		}
	}
	p.warns.addNode("no_rig", typeID, NodeKey{typeID, ActivityID(act)}, "", "no installed rig applies to this product")
}

// inFilter reports whether the pack's filter with the id holds the type.
func (d *Data) inFilter(id int32, t TypeRow) bool {
	i := slices.IndexFunc(d.pack.Filters, func(f Filter) bool { return f.ID == id })
	return i >= 0 && filterHas(d.pack.Filters[i], t)
}

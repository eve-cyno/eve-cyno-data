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
// node has no job; when the placement passes, it adds the rule that only
// warns: the sovereignty upgrade a supercapital build needs
// (sov_upgrade_unconfirmed). It runs only for a
// node with runs (the game refuses only a job that exists); the rig warning
// (rig_filter_excludes) is the no_rig branch of produce, see noRigWarn.
//
// Without Facility.Services the shipyard rules check the
// hull and the security class the module can be onlined in (SDE fit data:
// 35877 fits the Sotiyo only and carries disallowInEmpireSpace, so high and
// low sec are out; 35881 fits 35826, 35827, 35834, 40340 and 47512-47516 and
// carries disallowInHighSec only): they are necessary conditions, not proof
// that the module is installed. An unknown security class passes
// (security_unknown speaks for it).
func (p *planner) validate(gn GraphNode, act int8, fac Facility) *blockErr {
	if fac.Security == secHigh && act == 11 {
		return block("reaction_highsec", "reactions cannot run in high security space; the node has no job")
	}
	if be := p.activitySupported(act, fac); be != nil {
		return be
	}
	be, sovUnconfirmed := p.hullRules(gn, act, fac)
	if be != nil {
		return be
	}
	if be := p.serviceMissing(gn.TypeID, act, fac); be != nil {
		return be
	}
	// The upgrade warning speaks only for a placement that passes every
	// check: a blocked node carries its blocking code alone (spec C7).
	if sovUnconfirmed {
		p.warns.addNode("sov_upgrade_unconfirmed", gn.TypeID, gn.Key(), "",
			fmt.Sprintf("a supercapital build needs the sovereignty upgrade %d in the system; set the facility's sovUpgradeConfirmed once it is", p.d.Special().SovUpgrade))
	}
	return nil
}

// hullRules is the placement part of validate: the supercapital and capital
// shipyard rules on a named structure. The bool is true when a supercapital
// build still lacks the sovereignty upgrade confirmation; validate turns it
// into the warning only once the whole placement passes.
func (p *planner) hullRules(gn GraphNode, act int8, fac Facility) (*blockErr, bool) {
	d := p.d
	// StructureTypeID 0 is the zero-value baseline (an NPC station, no
	// structure bonus), which the plan tests and goldens use for every hull:
	// the hull rules judge a named structure, so the baseline passes them.
	if act != 1 || fac.StructureTypeID == 0 {
		return nil, false
	}
	tr, ok := d.types[gn.TypeID]
	if !ok {
		return nil, false // product_type_unknown speaks for it
	}
	supercap := tr.Group == groupTitan || tr.Group == groupSupercarrier
	switch {
	case supercap:
		if fac.StructureTypeID != typeSotiyo || fac.Security == secHigh || fac.Security == secLow {
			return block("supercap_requires_sotiyo",
				"a supercapital needs a Sotiyo (service module %d) in null security space, not structure %d in %q security; the node has no job",
				d.Special().SupercapShipyard, fac.StructureTypeID, fac.Security), false
		}
		return nil, !fac.SovUpgradeConfirmed
	// UNVERIFIED for the freighters, jump freighters and the Orca (groups 513,
	// 902, 941): filter 11 holds them, but the game rule that they need the
	// capital shipyard is not confirmed here; the rule follows the filter.
	case d.inFilter(filterCapitalShips, tr):
		if !slices.Contains(capShipyardHulls, fac.StructureTypeID) || fac.Security == secHigh {
			return block("capital_requires_35881",
				"a capital ship needs a hull that fits the capital shipyard (service module %d) outside high security space, not structure %d in %q security; the node has no job",
				d.Special().CapShipyard, fac.StructureTypeID, fac.Security), false
		}
	}
	return nil, false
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
	if fac.StructureTypeID == 0 {
		return // no rig is installed; rig_no_structure says so
	}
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

// The service modules the I5 rules name (SDE): the manufacturing plant builds
// anything but a capital ship, the capital shipyard only capital ships, the
// supercapital shipyard capital and supercapital ships; the research lab and
// its Hyasyoda variant research and copy, the invention lab invents; the
// three reactors take the formula groups of reactionReactor.
const (
	svcManufacturing int32 = 35878
	svcCapShipyard   int32 = 35881
	svcSupercap      int32 = 35877
	svcResearchLab   int32 = 35891
	svcHyasyodaLab   int32 = 45550
	svcInventionLab  int32 = 35886
	// groupMolecularForgedMaterials is the product group of the formula
	// group 4097 (Molecular-Forged): it has no known reactor, so it maps to the
	// biochemical reactor (its rig filter covers the Molecular-Forged
	// materials) and warns. The rule is warn-only: it never blocks, with or
	// without the module (coordinator ruling), and no other group is blamed.
	groupMolecularForgedMaterials int32 = 4096
)

// reactionReactor maps the group of a reaction's product to the reactor that
// runs it. The pack carries no blueprint groups, but each reaction formula
// group makes products of fixed groups only (SDE): formula group 1888
// (composite, 45537) makes the groups 428, 429 and 4932, 1889 (polymer, Tech
// III, 45538) makes 974, 1890 (biochemical, 45539) makes 712.
var reactionReactor = map[int32]int32{428: 45537, 429: 45537, 4932: 45537, 974: 45538, 712: 45539}

// serviceMissing is the I5 rule: when the facility lists its service modules
// (Services not nil), the job needs the module of its activity, else the node
// is blocked with service_missing naming the module type id. typeID is the
// product (activity 1 and 11); research, copying and invention need no
// product. Services nil is not judged and passes.
func (p *planner) serviceMissing(typeID int32, act int8, fac Facility) *blockErr {
	if fac.Services == nil {
		return nil
	}
	has := func(m ...int32) bool {
		for _, x := range m {
			if slices.Contains(fac.Services, x) {
				return true
			}
		}
		return false
	}
	need := func(name string, ok bool, mods ...int32) *blockErr {
		if ok {
			return nil
		}
		return block("service_missing",
			"the facility lacks the service module %s (type %s) for activity %d; the node has no job",
			name, joinIDs(mods), act)
	}
	switch act {
	case 1:
		tr, ok := p.d.types[typeID]
		if !ok {
			return nil // product_type_unknown speaks for it
		}
		switch {
		case tr.Group == groupTitan || tr.Group == groupSupercarrier:
			return need("Supercapital Shipyard", has(svcSupercap), svcSupercap)
		case p.d.inFilter(filterCapitalShips, tr):
			return need("Capital Shipyard or Supercapital Shipyard", has(svcCapShipyard, svcSupercap), svcCapShipyard, svcSupercap)
		}
		return need("Manufacturing Plant", has(svcManufacturing), svcManufacturing)
	case 3, 4, 5:
		return need("Research Lab or Hyasyoda Research Lab", has(svcResearchLab, svcHyasyodaLab), svcResearchLab, svcHyasyodaLab)
	case 8:
		return need("Invention Lab", has(svcInventionLab), svcInventionLab)
	case 11:
		tr, ok := p.d.types[typeID]
		if !ok {
			return nil
		}
		mod, known := reactionReactor[tr.Group]
		if !known {
			if tr.Group != groupMolecularForgedMaterials {
				return nil // no known reactor and no rule to blame: not judged
			}
			p.rules[fmt.Sprintf("reactor_group_%d", tr.Group)] = fmt.Sprintf(
				"the reactor of a product in group %d (formula group 4097, Molecular-Forged, for group %d) is UNVERIFIED: "+
					"the biochemical reactor %d is assumed, no other is known; the node plans whatever the services say",
				tr.Group, groupMolecularForgedMaterials, 45539)
			return nil
		}
		return need("Reactor", has(mod), mod)
	}
	return nil
}

func joinIDs(ids []int32) string {
	s := make([]string, len(ids))
	for i, v := range ids {
		s[i] = strconv.Itoa(int(v))
	}
	return strings.Join(s, " or ")
}

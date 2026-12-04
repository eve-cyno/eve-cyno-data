package tools

import (
	"fmt"
	"math"

	"eve-cyno.dev/go/data/industry"
	"eve-cyno.dev/go/data/sde"
)

// This file turns a resolved get_production_chain request into the engine's PlanInput and
// Snapshots (M1b plan 2.3, 2.4 and 3). The engine contract it keeps:
//   - Facility.Services is never set, at an NPC station or a structure (plan 3.3);
//   - prices never travel without adjustedPrices, and indices go with them when known (plan 3.2);
//   - reactions=buy is a buy decision on every reaction node that is not a target (plan 3.4, Q6);
//   - split is {maxProductionLimit: true, thirtyDays: false} (Q8).

// costIndexActivityIDs are the activities an explicit system_cost_index covers (plan 3.1).
var costIndexActivityIDs = []int8{1, 5, 8, 11}

// t2DefaultME and t2DefaultTE are the levels Q4 assumes for a T2 blueprint the caller gave no
// levels for: a typical invented copy.
const (
	t2DefaultME = 2
	t2DefaultTE = 4
)

// t2AssumedFields says which of the two T2 default levels are assumed for a request: only the
// level the caller did not give. industry.BlueprintInput has a single Assumed flag (the engine
// package is not ours to change), so P2-5 renders the per-field marks from this.
func t2AssumedFields(r productionRequestV2) (me, te bool) {
	return !r.MESet, !r.TESet
}

// Science skills are SDE group 270; Outpost Construction and Capital Ship Construction (group
// 268) are extra required skills of some invention blueprints and never a science slot. The
// encryption skills are fixed ids (also group 270).
const skillGroupScience = 270

var encryptionSkillIDs = map[int]bool{
	3408: true, 21790: true, 21791: true, 23087: true, 23121: true, 52308: true, 55025: true,
}

// inventionSkillLevel is the level of an invention skill skills.levels does not name (plan 2.3).
const inventionSkillLevel = 5

// targetProducer is the recipe the plan builds a target by: the first manufacturing or reaction
// recipe, else its planetary schematic. The tool plans a PI target (pi: planned), so unlike
// Expand's default pick a schematic counts; a market-only type has none.
func targetProducer(d *industry.Data, id int32) (industry.Producer, bool) {
	ps := d.Producers(id)
	for _, p := range ps {
		if p.Kind != industry.ProducerSchematic {
			return p, true
		}
	}
	if len(ps) > 0 && !d.IsMarketOnly(id) {
		return ps[0], true
	}
	return industry.Producer{}, false
}

// piPolicyFor is pi: planned for pi=build and for a planetary target, which would otherwise be
// a leaf (plan 2.3); bought otherwise.
func piPolicyFor(r productionRequestV2, target industry.Producer) industry.PIPolicy {
	if r.PI == "build" || target.Kind == industry.ProducerSchematic {
		return industry.PIPlanned
	}
	return industry.PIBought
}

// resolveProductionItem resolves item_name to the target type and, with invention on, refines
// the three invention skill levels from skills.levels (plan 2.3). It refuses an unknown item, a
// type nothing produces, and a reaction target without a refinery to run it in (plan 4.1).
func resolveProductionItem(s *sde.SDE, d *industry.Data, res *resolved) error {
	m := s.ResolveNameLoose(res.Req.Item, 5)
	if m == nil {
		return badRequest("Unknown item: %s. Try search_item_by_name first.", echoArg(res.Req.Item))
	}
	name, _ := m[0].(string)
	id, _ := m[1].(int)
	if canon := s.GetTypeName(id); canon != nil {
		name = *canon // the loose match keeps the caller's spelling
	}
	res.TypeID, res.ItemName = int32(id), name
	p, ok := targetProducer(d, res.TypeID)
	if !ok {
		return badRequest("%s has no blueprint, reaction formula or planetary schematic: it is bought or gathered, not built.", name)
	}
	if p.Kind == industry.ProducerReaction && res.Reactions.StructureTypeID == 0 {
		return badRequest("%s is a reaction product: set reactions to build and give %s.", name, reactionFacilityHint)
	}
	if res.Invention.Enabled {
		if err := resolveInventionSkills(s, d, res, p); err != nil {
			return err
		}
	}
	return nil
}

// resolveInventionSkills finds the invention recipe of the target's blueprint (else the first
// one in the chain), reads its three skills from the SDE (the pack does not carry them), and
// takes each level from skills.levels when named there, else 5 (0 for a slot the recipe leaves empty). The skill whose name ends in
// "Encryption Methods" (by id set) is the encryption skill; science 1 and 2 are the first two other
// skills of group 270 in SDE order. The engine takes one InventionInput per plan, so in a chain
// with several invention steps the levels come from the target's recipe and apply to all.
func resolveInventionSkills(s *sde.SDE, d *industry.Data, res *resolved, target industry.Producer) error {
	g, err := industry.Expand(d, []industry.Target{{TypeID: res.TypeID, Quantity: 1}}, industry.ExpandOptions{
		PI: piPolicyFor(res.Req, target), Invention: true, Decryptor: res.Invention.DecryptorTypeID, CutCycles: true})
	if err != nil {
		return fmt.Errorf("production chain of %s: %w", res.ItemName, err)
	}
	var inv *industry.GraphNode
	for i := range g.Nodes {
		n := &g.Nodes[i]
		if n.Kind != industry.KindInvention || n.Producer == nil {
			continue
		}
		if inv == nil || n.TypeID == target.BlueprintID {
			inv = n
		}
		if n.TypeID == target.BlueprintID {
			break
		}
	}
	if inv == nil {
		return nil
	}
	var ids [3]int32
	science := 0
	for _, sk := range s.GetBlueprintSkills(int(inv.Producer.BlueprintID), int(industry.ActInvention)) {
		gid := s.GetGroupID(sk[0])
		switch {
		case encryptionSkillIDs[sk[0]] && ids[2] == 0:
			ids[2] = int32(sk[0])
		case gid != nil && *gid == skillGroupScience && !encryptionSkillIDs[sk[0]] && science < 2:
			ids[science] = int32(sk[0])
			science++
		}
	}
	level := func(id int32) int64 {
		if id == 0 {
			return 0 // the recipe has no skill in this slot
		}
		if v, ok := res.Skills.Levels[id]; ok {
			return v
		}
		return inventionSkillLevel
	}
	res.InventionSkills = ids
	res.Invention.Science1, res.Invention.Science2, res.Invention.Encryption = level(ids[0]), level(ids[1]), level(ids[2])
	return nil
}

// planFacility copies the fields the tool sends (plan 2.3): never services, activity taxes,
// exordium or a place id.
func planFacility(f industry.Facility) industry.Facility {
	return industry.Facility{StructureTypeID: f.StructureTypeID, RigTypeIDs: f.RigTypeIDs, Security: f.Security,
		SystemID: f.SystemID, TaxE4: f.TaxE4}
}

// buildPlanInput is the engine input of a resolved request (resolveProductionItem has run). A
// request whose estimated job count is over maxProductionJobs, or whose estimated cost is over
// maxProductionCost, is a bad_request, before industry.Plan.
func buildPlanInput(d *industry.Data, res resolved) (industry.PlanInput, error) {
	in, g, err := buildPlanInputGraph(d, res)
	if err != nil {
		return in, err
	}
	if est := estimateProductionJobs(d, in, g); est.Jobs > maxProductionJobs || est.Cost > maxProductionCost {
		return in, badRequest("too many jobs for this request; lower runs (estimated cost %d, limit %d).", est.Cost, maxProductionCost)
	}
	return in, nil
}

// buildPlanInputGraph is buildPlanInput without the job budget; it also returns the Expand graph.
func buildPlanInputGraph(d *industry.Data, res resolved) (industry.PlanInput, *industry.Graph, error) {
	r := res.Req
	p, ok := targetProducer(d, res.TypeID)
	if !ok {
		return industry.PlanInput{}, nil, fmt.Errorf("production chain: type %d has no producer", res.TypeID)
	}
	// Units per run from the frozen Recipe op: the output of the producing activity (plan 2.3).
	rec, err := industry.Recipe(d, industry.RecipeInput{TypeID: res.TypeID})
	if err != nil {
		return industry.PlanInput{}, nil, fmt.Errorf("production chain of %s: %w", res.ItemName, err)
	}
	units := int64(0)
	for _, a := range rec.Activities {
		if a.Activity != p.Activity || a.BlueprintID != p.BlueprintID {
			continue
		}
		for _, o := range a.Outputs {
			if o.TypeID == res.TypeID {
				units = o.Quantity
			}
		}
	}
	if units <= 0 {
		return industry.PlanInput{}, nil, fmt.Errorf("production chain of %s: no output per run", res.ItemName)
	}

	in := industry.PlanInput{
		Targets:       []industry.TargetInput{{TypeID: res.TypeID, Quantity: int64(r.Runs) * units}},
		DefaultPolicy: industry.Policy(r.Policy),
		PI:            piPolicyFor(r, p),
		ME:            int64(r.ME),
		TE:            int64(r.TE),
		Split:         industry.SplitPolicy{MaxProductionLimit: true, ThirtyDays: false},
		Manufacturing: planFacility(res.Manufacturing),
		Reactions:     planFacility(res.Reactions),
		Skills:        res.Skills,
		Invention:     res.Invention,
		Alpha:         r.Alpha,
	}

	// The full graph, with no leaf: the reaction nodes to buy and the T2 blueprints to default.
	g, err := industry.Expand(d, []industry.Target{{TypeID: res.TypeID, Quantity: in.Targets[0].Quantity}},
		industry.ExpandOptions{PI: in.PI, Invention: in.Invention.Enabled, Decryptor: in.Invention.DecryptorTypeID, CutCycles: true})
	if err != nil {
		return industry.PlanInput{}, nil, fmt.Errorf("production chain of %s: %w", res.ItemName, err)
	}
	// Seeded T2 blueprints (an NPC corporation sells them; the SDE has one, Medium Industrial
	// Core II) are not invented, so they get no assumed levels.
	t2Default := !in.Invention.Enabled && (!r.MESet || !r.TESet)
	for _, n := range g.Nodes {
		if r.Reactions == "buy" && n.Activity == industry.ActReaction && n.TypeID != res.TypeID {
			if in.Decisions == nil {
				in.Decisions = map[industry.NodeKey]industry.NodeDecision{}
			}
			in.Decisions[n.Key()] = industry.NodeDecision{Choice: industry.ChoiceBuy, DecidedBy: "default"}
		}
		if t2Default && n.Kind == industry.KindManufacturing && n.Producer != nil {
			if _, t2 := d.Inventor(n.Producer.BlueprintID); t2 && !d.Seeded(n.Producer.BlueprintID) {
				if in.Blueprints == nil {
					in.Blueprints = map[int32]industry.BlueprintInput{}
				}
				bi := industry.BlueprintInput{ME: t2DefaultME, TE: t2DefaultTE, Assumed: true}
				if r.MESet {
					bi.ME = int64(r.ME)
				}
				if r.TESet {
					bi.TE = int64(r.TE)
				}
				in.Blueprints[n.Producer.BlueprintID] = bi
			}
		}
	}
	return in, g, nil
}

// productionIndices is the cost indices of the plan's system, activity id to E4: the explicit
// system_cost_index for activities 1, 5, 8 and 11 when given (it wins over the live one, Q5),
// else the live indices.
func productionIndices(r productionRequestV2, live map[int8]int64) map[int8]int64 {
	if !r.CostIndexSet {
		return live
	}
	e4 := indexToE4(r.CostIndex)
	out := make(map[int8]int64, len(costIndexActivityIDs))
	for _, a := range costIndexActivityIDs {
		out[a] = e4
	}
	return out
}

// toHundredths converts ISK to hundredths of ISK, rounded half up.
func toHundredths(v float64) int64 {
	return int64(math.Floor(v*100 + 0.5 + 1e-9))
}

// buildSnapshots is the engine snapshot of a request (plan 3.1, 3.2). Without include_cost
// (withPrices false) or a price copy it is empty: no prices, no fees. Otherwise adjustedPrices
// always travel; prices only with them (a price-only snapshot gives a plan without fees), as
// averages with no ladder and source "own"; indices keyed by systemID when an index and a
// system id (real or the placeholder) are known.
func buildSnapshots(priceSnap *priceSnapshot, indices map[int8]int64, systemID int64, withPrices bool) industry.Snapshots {
	var out industry.Snapshots
	if !withPrices || priceSnap == nil {
		return out
	}
	for id, v := range priceSnap.Adjusted {
		if out.AdjustedPrices == nil {
			out.AdjustedPrices = map[int32]int64{}
		}
		out.AdjustedPrices[int32(id)] = toHundredths(v)
	}
	if len(out.AdjustedPrices) > 0 {
		for id, v := range priceSnap.Average {
			if out.Prices == nil {
				out.Prices = map[int32]industry.PriceEntry{}
			}
			out.Prices[int32(id)] = industry.PriceEntry{Unit: toHundredths(v), Source: "own"}
		}
	}
	if systemID != 0 && len(indices) > 0 {
		cp := make(map[int8]int64, len(indices))
		for a, v := range indices {
			cp[a] = v
		}
		out.Indices = map[int64]map[int8]int64{systemID: cp}
	}
	return out
}

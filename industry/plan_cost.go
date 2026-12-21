package industry

import (
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"strings"
)

// The cost pass prices a plan: the installation fee of every job and the
// cost of the buy list, then the totals (spec section 6). All ISK amounts are
// in hundredths of ISK and all rates are times 10000 (E4). The arithmetic is
// exact: every product and sum is checked, and a value rounds (half up) only
// where a comment says so.
//
// The pass runs in two parts, each only when its input is there, so a plan
// without prices is unchanged: the fee part when the snapshot carries
// adjusted prices or cost indices (alpha alone does not start it), the buy
// part when it carries market prices. PlanTotals.Cost is set when either part
// ran; its PerUnit only when the plan is complete.

// Fee constant keys of the pack.
const (
	feeNPCTax        = "npc_tax"
	feeAlphaTax      = "alpha_tax"
	feeSCC           = "scc_surcharge"
	feeStructTaxCap  = "structure_tax_cap"
	feeCopyBase      = "copy_base"      // UNVERIFIED
	feeInventionBase = "invention_base" // UNVERIFIED
	feeResearchBase  = "research_base"  // UNVERIFIED
	feeResearchSCC   = "research_scc"   // UNVERIFIED
)

// unverifiedFees are the fee constants no in-game case has settled (analysis
// 34): the share of the manufacturing EIV that a copy, invention or research
// job pays on, and the SCC surcharge of research. A plan that uses one gets
// fee_rule_unverified naming it.
var unverifiedFees = map[string]bool{
	feeCopyBase: true, feeInventionBase: true, feeResearchBase: true, feeResearchSCC: true,
}

// e18 is the scale of the fee product: index and structure cost (E4 each)
// times the rig cost multiplier (scale 1e10).
var e18 = new(big.Int).Exp(big.NewInt(10), big.NewInt(18), nil)

// cost runs the cost pass (see above).
func (p *planner) cost() {
	feesOn := len(p.snap.AdjustedPrices) > 0 || len(p.snap.Indices) > 0
	buyOn := len(p.snap.Prices) > 0
	if !feesOn && !buyOn {
		return
	}
	c := &PlanCost{}
	if feesOn {
		c.Fees = p.jobFees()
	}
	if buyOn {
		c.Buy = p.buyCosts()
	}
	p.nodeCosts()
	total, ok := addChecked(c.Buy, c.Fees)
	if !ok {
		p.warns.add("int64_overflow", 0, "", "the plan's total cost does not fit int64; no total")
		p.res.Totals.Incomplete = true
	}
	if ok {
		c.Total = total
	}
	if ok && !p.res.Totals.Incomplete {
		// A cost per unit of an incomplete plan would read as the real one.
		c.PerUnit = p.perUnit(total)
	}
	p.res.Totals.Cost = c
}

// perUnit is the total over the quantity of the only target, rounded half up;
// nil for a plan of several targets.
func (p *planner) perUnit(total int64) []PlanUnitCost {
	if len(p.res.Targets) != 1 {
		return nil
	}
	t := p.res.Targets[0]
	// HalfUp(total / qty) = floor((2 total + qty) / (2 qty)); qty >= 1.
	n := new(big.Int).Mul(bi(total), bi(2))
	n.Add(n, bi(t.Quantity))
	n.Div(n, new(big.Int).Mul(bi(t.Quantity), bi(2)))
	v, _ := bigToInt64(n) // |v| <= |total|, so it fits
	return []PlanUnitCost{{TypeID: t.TypeID, Quantity: t.Quantity, Cost: v}}
}

// halfUpDiv returns HalfUp(n / d) for d > 0 (floor((2n + d) / 2d)) and
// whether it fits int64.
func halfUpDiv(n, d *big.Int) (int64, bool) {
	num := new(big.Int).Mul(n, big.NewInt(2))
	num.Add(num, d)
	return bigToInt64(num.Div(num, new(big.Int).Mul(d, big.NewInt(2))))
}

// buyCosts prices every buy-list line (pricedCost) and returns their sum. A
// line without a price gets the blocking price_missing and no Cost.
func (p *planner) buyCosts() int64 {
	var sum int64
	for i := range p.res.BuyList {
		it := &p.res.BuyList[i]
		e, has := p.snap.Prices[it.TypeID]
		if !has || !hasPrice(e) {
			p.warns.add("price_missing", it.TypeID, "", "no market price; the item is left out of the cost")
			p.res.Totals.Incomplete = true
			continue
		}
		v, short, rest, ok := pricedCostRest(e, it.Quantity)
		if !ok {
			p.warns.add("int64_overflow", it.TypeID, "", "the cost of the item does not fit int64; it is left out of the cost")
			p.res.Totals.Incomplete = true
			continue
		}
		p.priceWarns(it.TypeID, e, short)
		if rest > 0 {
			if e.Rest != nil && len(e.Rest.Ladder) == 0 {
				p.warns.add("price_top_of_book", it.TypeID, "", "no order depth for the rest price; its units are priced at the best price")
			}
			p.warns.add("price_rest_used", it.TypeID, "", fmt.Sprintf("the order depth holds %d of %d; the other %d are priced by the rest price",
				it.Quantity-rest, it.Quantity, rest))
		}
		s, ok := addChecked(sum, v)
		if !ok {
			p.warns.add("int64_overflow", it.TypeID, "", "the buy total does not fit int64; the item is left out of the cost")
			p.res.Totals.Incomplete = true
			continue
		}
		sum = s
		it.Cost = &v
	}
	return sum
}

// hasPrice reports whether a price entry prices anything: a ladder, or a unit
// price above zero.
func hasPrice(e PriceEntry) bool { return len(e.Ladder) > 0 || e.Unit > 0 }

// priceWarns adds the warnings of one priced type (pricedCost):
// price_top_of_book without a ladder, price_depth_short past its end. Only
// the buy list warns, so a type warns once and only when it is bought.
func (p *planner) priceWarns(typeID int32, e PriceEntry, short bool) {
	if len(e.Ladder) == 0 {
		p.warns.add("price_top_of_book", typeID, "", "no order depth; every unit is priced at the best price")
	}
	if short {
		p.warns.add("price_depth_short", typeID, "", "the order depth is short of the quantity; the rest is priced at the last order's price")
	}
}

// pricedCost is the cost of qty units at a price entry. With a ladder it walks
// the orders cheapest first (by price, then order id, whatever order they
// came in); when the ladder holds fewer than qty units the rest costs the
// last (dearest) order's price and short is true. Without a ladder every
// unit costs Unit. ok is false on int64 overflow.
func pricedCost(e PriceEntry, qty int64) (cost int64, short, ok bool) {
	cost, short, _, ok = pricedCostRest(e, qty)
	return cost, short, ok
}

// pricedCostRest is pricedCost that also reports rest, the units the ladder
// lacked that e.Rest priced. With a Rest, a short ladder prices its shortfall
// by the rest (itself walked like a ladder, short when it too runs out)
// instead of at the dearest order. Without a Rest, or with a ladder that
// covers qty, it is exactly pricedCost.
func pricedCostRest(e PriceEntry, qty int64) (cost int64, short bool, rest int64, ok bool) {
	if e.Rest != nil && len(e.Ladder) > 0 {
		var have int64
		for _, s := range e.Ladder {
			if have += s.Qty; have >= qty {
				break
			}
		}
		if have < qty {
			own := e
			own.Rest = nil
			c1, _, ok1 := pricedCost(own, have)
			c2, short2, ok2 := pricedCost(*e.Rest, qty-have)
			if !ok1 || !ok2 {
				return 0, false, 0, false
			}
			c, ok := addChecked(c1, c2)
			return c, short2, qty - have, ok
		}
	}
	cost, short, ok = pricedCostOne(e, qty)
	return cost, short, 0, ok
}

func pricedCostOne(e PriceEntry, qty int64) (cost int64, short, ok bool) {
	if len(e.Ladder) == 0 {
		v, ok := mulChecked(e.Unit, qty)
		return v, false, ok
	}
	steps := append([]PriceStep(nil), e.Ladder...)
	sort.Slice(steps, func(i, j int) bool {
		if steps[i].Price != steps[j].Price {
			return steps[i].Price < steps[j].Price
		}
		return steps[i].OrderID < steps[j].OrderID
	})
	left := qty
	for _, s := range steps {
		if left == 0 {
			break
		}
		n := min(left, s.Qty)
		v, ok := mulChecked(n, s.Price)
		if !ok {
			return 0, false, false
		}
		if cost, ok = addChecked(cost, v); !ok {
			return 0, false, false
		}
		left -= n
	}
	if left > 0 {
		v, ok := mulChecked(left, steps[len(steps)-1].Price)
		if !ok {
			return 0, false, false
		}
		if cost, ok = addChecked(cost, v); !ok {
			return 0, false, false
		}
		short = true
	}
	return cost, short, true
}

// jobFees sets the Fee of every job that has one and returns their sum. A
// planetary (schematic) job has no fee.
func (p *planner) jobFees() int64 {
	var sum int64
	for i := range p.res.Jobs {
		j := &p.res.Jobs[i]
		if j.Activity == 0 {
			continue
		}
		f, ok := p.jobFee(*j)
		if !ok {
			continue
		}
		s, ok := addChecked(sum, f.Total)
		if !ok {
			p.warns.addNode("int64_overflow", j.TypeID, jobNode(*j), j.ID, "the fee total does not fit int64; the fee is left out of the cost")
			p.res.Totals.Incomplete = true
			continue
		}
		sum = s
		j.Fee = &f
	}
	return sum
}

// feeConst returns a fee constant, warning fee_rule_unverified for an
// unverified one; false (with the blocking fee_incomplete) when the pack has
// none.
func (p *planner) feeConst(key string, j PlanJob) (int64, bool) {
	f, ok := p.d.Fee(key)
	if !ok {
		p.warns.addNode("fee_incomplete", j.TypeID, jobNode(j), j.ID, "the pack has no fee constant "+key+"; the job has no fee")
		p.res.Totals.Incomplete = true
		return 0, false
	}
	if unverifiedFees[key] {
		p.warns.add("fee_rule_unverified", 0, "", key+" is UNVERIFIED (analysis 34): no in-game case has settled it")
	}
	return f.E4, true
}

// jobFee is the fee of one job:
//
//	Total = HalfUp(EIV x (Index x StructureCost x RigCost + Tax + SCC + Alpha))
//
// with the rates E4. EIV is the job's estimated item value (jobEIV). Index
// is the cost index of the facility's system for the activity; StructureCost
// the structure's cost factor and RigCost the installed cost rigs (costRigs).
// Tax is the NPC tax in a station, else the structure's tax up to the pack's
// cap (tax_capped past it). SCC is the surcharge (research_scc for research,
// UNVERIFIED); Alpha the alpha tax of an alpha input. Copy and research run
// at the manufacturing facility, reactions at the reaction facility. Every
// missing part warns (blocking) and the job gets no fee.
func (p *planner) jobFee(j PlanJob) (PlanJobFee, bool) {
	fac := p.profile(j.Facility)
	ok := true
	if fac.Exordium {
		p.warns.add("fee_rule_unverified", 0, "", "exordium: the Exordium fee rules are not modelled; the fee uses the standard rules")
	}
	eiv, eok := p.jobEIV(j)
	ok = ok && eok

	idx, has := p.snap.Indices[fac.SystemID][j.Activity]
	if !has || fac.SystemID == 0 {
		p.warns.add("index_missing", 0, "", fmt.Sprintf("no cost index for system %d, activity %d; its jobs have no fee", fac.SystemID, j.Activity))
		p.res.Totals.Incomplete = true
		ok = false
	}
	structure := p.d.structureE4(fac.StructureTypeID, j.Activity, "cost")
	rigFs, rig, fed, rok := p.costRigs(fac, j.Activity)
	if !rok {
		p.warns.addNode("rig_factor_nonpositive", j.TypeID, jobNode(j), j.ID, fmt.Sprintf(
			"the cost rigs of the facility (%s) give a cost factor at or below zero under rigOverlap=%s; the job has no fee",
			costRigText(fed), p.overlapSetting()))
		p.res.Totals.Incomplete = true
		ok = false
	}

	var tax int64
	if fac.StructureTypeID == 0 {
		v, cok := p.feeConst(feeNPCTax, j)
		tax, ok = v, ok && cok
	} else {
		capE4, cok := p.feeConst(feeStructTaxCap, j)
		ok = ok && cok
		tax = fac.TaxE4
		if v, has := fac.ActivityTaxE4[j.Activity]; has {
			tax = v
		}
		if cok && tax > capE4 {
			p.warns.add("tax_capped", 0, "", fmt.Sprintf("facility tax %d is over the cap %d; the cap counts", tax, capE4))
			tax = capE4
		}
	}
	sccKey := feeSCC
	if j.Activity == 3 || j.Activity == 4 {
		sccKey = feeResearchSCC
	}
	scc, cok := p.feeConst(sccKey, j)
	ok = ok && cok
	var alpha int64
	if p.in.Alpha {
		alpha, cok = p.feeConst(feeAlphaTax, j)
		ok = ok && cok
	}
	if !ok {
		return PlanJobFee{}, false
	}

	// Exact: with the rig product R/D (R the product of the factors, D 1e10
	// per factor), rate = I x S x 1e10 x R + (T + C + A) x 1e14 x D, scale
	// 1e18 x D; the fee is HalfUp(EIV x rate / (1e18 x D)), the one rounding
	// of the fee.
	rigN, rigD := big.NewInt(1), big.NewInt(1)
	applyRigs(rigN, rigD, rigFs)
	rate := new(big.Int).Mul(bi(idx), bi(structure))
	rate.Mul(rate, bi(e10))
	rate.Mul(rate, rigN)
	flat := new(big.Int).Add(bi(tax), bi(scc))
	flat.Add(flat, bi(alpha))
	flat.Mul(flat, new(big.Int).Exp(big.NewInt(10), big.NewInt(14), nil))
	rate.Add(rate, flat.Mul(flat, rigD))
	total, tok := halfUpDiv(rate.Mul(rate, bi(eiv)), new(big.Int).Mul(e18, rigD))
	if !tok {
		p.warns.addNode("int64_overflow", j.TypeID, jobNode(j), j.ID, "the job fee does not fit int64; the job has no fee")
		p.res.Totals.Incomplete = true
		return PlanJobFee{}, false
	}
	return PlanJobFee{EIV: eiv, Index: idx, StructureCost: structure, RigCost: rig, Tax: tax,
		SCC: scc, Alpha: alpha, Total: total}, true
}

// jobEIV is the estimated item value of a job: the base input quantities
// (no ME) times the adjusted prices, summed. A manufacturing or reaction job
// counts its recipe for its runs. A copy, invention or research job counts a
// share of a manufacturing EIV for its runs, the pack's copy_base,
// invention_base or research_base (all UNVERIFIED, warning
// fee_rule_unverified), rounded half up: invention the EIV of the blueprint
// it invents (the job's TypeID, the Tech II blueprint, not the Tech I one it
// runs on), copy and research that of the blueprint they run on. A research
// job also carries the level term (T(to) - T(from)) / T(1) of its request. A missing
// adjusted price warns the blocking adjusted_price_missing (price_missing is
// the market price); a missing recipe or
// constant fee_incomplete.
func (p *planner) jobEIV(j PlanJob) (int64, bool) {
	switch j.Activity {
	case 1, 11:
		for _, pr := range p.d.Producers(j.TypeID) {
			if pr.BlueprintID == j.BlueprintTypeID && pr.Activity == j.Activity {
				return p.matsEIV(j, pr.Inputs, j.Runs)
			}
		}
	case 5, 8, 3, 4:
		key, bp := feeResearchBase, j.BlueprintTypeID
		switch j.Activity {
		case 5:
			key = feeCopyBase
		case 8:
			key, bp = feeInventionBase, j.TypeID
		}
		mats, has := p.manufacturingMats(bp)
		if !has {
			break
		}
		base, ok := p.feeConst(key, j)
		if !ok {
			return 0, false
		}
		full, ok := p.matsEIV(j, mats, j.Runs)
		if !ok {
			return 0, false
		}
		// The second rounding point: HalfUp(full x base / 10000). A research
		// job (activities 3 and 4) carries the level term (T(to) - T(from)) /
		// T(1) of the research table inside that one rounding:
		// HalfUp(full x base x (T(to) - T(from)) / (10000 x T(1))).
		num, den := new(big.Int).Mul(bi(full), bi(base)), big.NewInt(10000)
		if j.Activity == 3 || j.Activity == 4 {
			delta, t1, lok := p.researchLevelTerm(j)
			if !lok {
				p.warns.addNode("fee_incomplete", j.TypeID, jobNode(j), j.ID, "no research request or table to price the job's levels; the job has no fee")
				p.res.Totals.Incomplete = true
				return 0, false
			}
			num.Mul(num, bi(delta))
			den.Mul(den, bi(t1))
		}
		v, ok := halfUpDiv(num, den)
		if !ok {
			p.warns.addNode("int64_overflow", j.TypeID, jobNode(j), j.ID, "the job's item value does not fit int64; the job has no fee")
			p.res.Totals.Incomplete = true
			return 0, false
		}
		return v, true
	}
	p.warns.addNode("fee_incomplete", j.TypeID, jobNode(j), j.ID, "no recipe to value the job; the job has no fee")
	p.res.Totals.Incomplete = true
	return 0, false
}

// researchLevelTerm returns T(to) - T(from) and T(1) of the research table for
// the research request planResearch accepted for the job, found by
// (blueprint, activity), which is unique. T(0) is 0. ok is false without an
// accepted request or a table, or when the term is not positive.
func (p *planner) researchLevelTerm(j PlanJob) (delta, t1 int64, ok bool) {
	lv := p.d.ResearchTable().Levels
	if len(lv) == 0 {
		return 0, 0, false
	}
	rq, found := p.researchAccepted[researchKey{j.BlueprintTypeID, j.Activity}]
	if !found || rq.FromLevel < 0 || rq.ToLevel < 0 || rq.ToLevel > int64(len(lv)) || rq.FromLevel > int64(len(lv)) {
		return 0, 0, false
	}
	delta = researchMult(lv, rq.ToLevel) - researchMult(lv, rq.FromLevel)
	if delta <= 0 || lv[0] <= 0 {
		return 0, 0, false
	}
	return delta, lv[0], true
}

// manufacturingMats are the manufacturing (activity 1) materials of one run
// of a blueprint.
func (p *planner) manufacturingMats(bp int32) ([]Qty, bool) {
	for _, b := range p.d.pack.Blueprints {
		if b.ID != bp {
			continue
		}
		for _, a := range b.Acts {
			if a.ID == 1 {
				return a.Mats, true
			}
		}
	}
	return nil, false
}

// matsEIV is sum(N x runs x adjusted price) over the materials, checked.
func (p *planner) matsEIV(j PlanJob, mats []Qty, runs int64) (int64, bool) {
	var sum int64
	ok := true
	for _, m := range mats {
		price, has := p.snap.AdjustedPrices[m.Type]
		if !has {
			p.warns.add("adjusted_price_missing", m.Type, "", "no adjusted price; the jobs that use it have no fee")
			p.res.Totals.Incomplete = true
			ok = false
			continue
		}
		v, vok := mulChecked(m.N, runs)
		if vok {
			v, vok = mulChecked(v, price)
		}
		if vok {
			sum, vok = addChecked(sum, v)
		}
		if !vok {
			p.warns.addNode("int64_overflow", j.TypeID, jobNode(j), j.ID, "the job's item value does not fit int64; the job has no fee")
			p.res.Totals.Incomplete = true
			return 0, false
		}
	}
	return sum, ok
}

// costRigs is the cost multiplier of the facility's installed cost rigs for
// an activity: the rig factors at scale 1e10 (rigFactors, with the plan's
// rigOverlap: multiply by default), and their product as E4 (10000 + (prod -
// 1) x 1e4, truncated toward zero) for the job's fee block, and the rigs that
// fed the factors (one under strongest). ok is false when a factor is at or
// below zero (the job then has no fee). A rig counts when
// it is installed, has the security attributes, fits the structure's rig
// size and has a multiplier for the facility's security (none in high sec
// without one). A bonus x sec past int64 blocks the fee like a factor at or
// below zero (as in the material and time pass); under strongest that rig is
// the one fed. The rig warnings are the material and time pass's.
func (p *planner) costRigs(fac Facility, activity int8) (factors []int64, rigE4 int64, fed []int32, ok bool) {
	if fac.StructureTypeID == 0 || len(fac.RigTypeIDs) == 0 {
		return nil, 10000, nil, true
	}
	size := p.d.structureRigSize(fac.StructureTypeID)
	installed := map[int32]bool{}
	for _, id := range fac.RigTypeIDs {
		ra, hasAttr := p.d.rigAttr(id)
		if !p.d.rigHasSecurityAttrs(id) || (hasAttr && size != 0 && ra.Size != 0 && ra.Size != size) {
			continue
		}
		installed[id] = true
	}
	attr := map[string]int32{"high": attrSecHigh, "low": attrSecLow, "null": attrSecNull}[fac.Security]
	if attr == 0 {
		return nil, 10000, nil, true
	}
	best := map[int32]int64{} // rig -> its strongest (most negative) bonus x sec
	over := map[int32]bool{}  // rig -> one of its rows has a bonus x sec past int64
	for _, ms := range p.d.pack.ModSources {
		if ms.Kind != "cost" || ms.Filter != 0 || ms.Activity != activity || !installed[ms.Type] || ms.BonusAttr == 0 {
			continue
		}
		sec, has := p.d.AttrE4(ms.Type, attr)
		if !has || (fac.Security == "high" && sec == 0) {
			continue
		}
		bonus, _ := p.d.AttrE4(ms.Type, ms.BonusAttr)
		v, vok := mulChecked(bonus, sec)
		if !vok {
			over[ms.Type], best[ms.Type] = true, 0
			continue
		}
		if over[ms.Type] {
			continue
		}
		if cur, ok := best[ms.Type]; !ok || v < cur {
			best[ms.Type] = v
		}
	}
	if len(best) == 0 {
		return nil, 10000, nil, true
	}
	rigs := sortedMapKeys(best)
	products := make([]int64, len(rigs))
	for i, r := range rigs {
		products[i] = best[r]
	}
	fed = rigs
	if len(over) > 0 {
		if p.in.RigOverlap == RigOverlapStrongest {
			for _, r := range rigs {
				if over[r] {
					fed = []int32{r}
					break
				}
			}
		}
		return nil, 10000, fed, false
	}
	factors, ok = rigFactors(products, p.in.RigOverlap)
	if p.in.RigOverlap == RigOverlapStrongest {
		fed = []int32{rigs[strongestRig(products)]}
	}
	num, den := big.NewInt(1), big.NewInt(1)
	applyRigs(num, den, factors)
	// (num - den) x 1e4 / den, truncated toward zero: one factor gives
	// bonus x sec / 1e6, the E4 of the fee block.
	e4 := new(big.Int).Sub(num, den)
	e4.Quo(e4.Mul(e4, bi(10000)), den)
	return factors, 10000 + e4.Int64(), fed, ok
}

// costRigText names the cost rigs that fed the fee (costRigs) for
// rig_factor_nonpositive.
func costRigText(fed []int32) string {
	ids := make([]string, len(fed))
	for i, id := range fed {
		ids[i] = strconv.Itoa(int(id))
	}
	return strings.Join(ids, ",")
}

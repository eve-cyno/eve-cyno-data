package tools

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"eve-cyno.dev/go/data/industry"
	"eve-cyno.dev/go/data/sde"
)

// chainBuyListLines is how many lines of one buy-list section the text shows; the typed answer
// always carries every line.
const chainBuyListLines = 30

// chainRenderInput is everything renderProductionChain needs: the resolved request, the engine's
// plan and the context the plan does not carry (names, the removed parameters, the indices and
// prices the request was priced with).
type chainRenderInput struct {
	SDE  *sde.SDE
	Data *industry.Data
	Req  resolved
	Plan *industry.PlanResult
	// Removed are the arguments the tool no longer reads; each becomes a param_removed warning.
	Removed []removedParam
	// Indices are the cost indices the plan was priced with, activity id to E4.
	Indices map[int8]int64
	// PricesAsOf and IndexAsOf are the dates of the ESI price list and cost index list; the zero
	// time is none (IndexAsOf is ignored for an explicit system_cost_index).
	PricesAsOf, IndexAsOf time.Time
	// SystemName is the solar system name, empty when none was given.
	SystemName string
	// WithCost is true when the plan was priced (include_cost); it turns the cost block and the
	// value column on.
	WithCost bool
	// ProductAvg is ESI's average price of one unit of the product, nil when it has none.
	ProductAvg *float64
}

// iskHundredths formats an amount in hundredths of ISK as "1,234.56", exactly (no float).
func iskHundredths(h int64) string {
	neg := h < 0
	if neg {
		h = -h
	}
	s := fmt.Sprintf("%s.%02d", commaSep(int(h/100), 0), h%100)
	if neg {
		return "-" + s
	}
	return s
}

func isk(h int64) float64 { return float64(h) / 100 }

func activityName(a int8) string {
	switch a {
	case 1:
		return "manufacturing"
	case 3, 4:
		return "research"
	case 5:
		return "copying"
	case 8:
		return "invention"
	case 11:
		return "reaction"
	}
	return "planetary"
}

func chainTypeName(names map[int]string, id int) string {
	if n := names[id]; n != "" {
		return n
	}
	return fmt.Sprintf("typeID=%d", id)
}

// boughtActivity says what makes a bought type: "reaction", "planetary" or "" (nothing, or a
// manufacturing blueprint).
func boughtActivity(d *industry.Data, id int32) string {
	if d == nil {
		return ""
	}
	schematic := false
	for _, p := range d.Producers(id) {
		switch p.Kind {
		case industry.ProducerReaction:
			return "reaction"
		case industry.ProducerSchematic:
			schematic = true
		default:
			return ""
		}
	}
	if schematic {
		return "planetary"
	}
	return ""
}

func chainFacility(d *industry.Data, f industry.Facility, system string) *ChainFacility {
	out := &ChainFacility{Structure: "NPC station", StructureTypeID: int(f.StructureTypeID), Rigs: []ChainRig{}, Security: f.Security}
	if f.StructureTypeID != 0 && d != nil {
		if n := d.Name(f.StructureTypeID); n != "" {
			out.Structure = n
		}
	}
	for _, r := range f.RigTypeIDs {
		name := fmt.Sprintf("typeID=%d", r)
		if d != nil {
			if n := d.Name(r); n != "" {
				name = n
			}
		}
		out.Rigs = append(out.Rigs, ChainRig{TypeID: int(r), Name: name})
	}
	if system != "" {
		out.System = &system
	}
	return out
}

func facilityText(f *ChainFacility) string {
	s := f.Structure
	if f.System != nil {
		s += " in " + *f.System
		if f.Security != "" {
			s += " (" + f.Security + " sec)"
		}
	}
	if len(f.Rigs) > 0 {
		names := make([]string, len(f.Rigs))
		for i, r := range f.Rigs {
			names[i] = r.Name
		}
		s += ", rigs: " + strings.Join(names, ", ")
	} else if f.StructureTypeID != 0 {
		s += ", no rigs"
	}
	return s
}

func dateOnly(t time.Time) string { return t.UTC().Format("2006-01-02") }

// renderProductionChain turns an engine plan into the answer text and the typed result. Numbers
// come from the plan; nothing is computed here but sums, sorts and unit conversions.
func renderProductionChain(in chainRenderInput) (string, *ProductionChain) {
	plan, res, req := in.Plan, in.Req, in.Req.Req
	// Names of every type the answer shows, in one lookup.
	var ids []int
	seen := map[int]bool{}
	add := func(id int) {
		if id != 0 && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	add(int(res.TypeID))
	for _, b := range plan.BuyList {
		add(int(b.TypeID))
	}
	for _, j := range plan.Jobs {
		add(int(j.TypeID))
	}
	for _, q := range plan.Surplus {
		add(int(q.TypeID))
	}
	for _, w := range plan.Warnings {
		add(int(w.TypeID))
	}
	for _, n := range plan.Nodes {
		if n.Kind == industry.KindSchematic {
			add(int(n.TypeID))
		}
	}
	names := map[int]string{}
	if in.SDE != nil {
		names = in.SDE.GetTypeNames(ids)
	}

	// The root node decides the kind.
	kind := "blueprint"
	for _, n := range plan.Nodes {
		if n.TypeID != res.TypeID {
			continue
		}
		switch n.Kind {
		case industry.KindManufacturing:
			kind = "blueprint"
		case industry.KindReaction:
			kind = "reaction"
		case industry.KindSchematic:
			kind = "planetary"
		default:
			continue
		}
		break
	}

	quantity := 0
	if len(plan.Targets) > 0 {
		quantity = int(plan.Targets[0].Quantity)
	}
	itemName := res.ItemName
	if itemName == "" {
		itemName = chainTypeName(names, int(res.TypeID))
	}

	chain := &ProductionChain{
		Item: itemName, TypeID: int(res.TypeID), Kind: kind, Runs: req.Runs, Quantity: quantity,
		Materials: []ChainMaterial{}, Steps: []PlanetaryStep{}, Jobs: []ChainJob{}, Surplus: []ChainSurplus{},
		Assumptions: []string{}, Notes: append([]string{}, res.Notes...), Warnings: []ChainWarning{},
		Engine: ChainEngine{Version: plan.EngineVersion, SDEBuild: plan.SDEBuild, PackSHA256: plan.PackSHA256},
	}
	if kind == "blueprint" {
		me, te := req.ME, req.TE
		chain.MELevel, chain.TELevel = &me, &te
	}
	chain.Facility = chainFacility(in.Data, res.Manufacturing, in.SystemName)
	if req.Reactions == "build" {
		chain.ReactionFacility = chainFacility(in.Data, res.Reactions, in.SystemName)
	}
	piPolicy := "buy"
	if req.PI == "build" || kind == "planetary" {
		piPolicy = "build"
	}
	reactions := "buy"
	if req.Reactions == "build" {
		reactions = "build"
	}
	chain.Policies = ChainPolicies{Reactions: reactions, PI: piPolicy, Policy: req.Policy, Invention: req.Invention}

	// Warnings: removed parameters first, then the engine's.
	for _, rp := range in.Removed {
		chain.Warnings = append(chain.Warnings, ChainWarning{Code: "param_removed", Severity: industry.SeverityWarn, Detail: rp.Message})
	}
	blocking := ""
	for _, w := range plan.Warnings {
		cw := ChainWarning{Code: w.Code, Severity: w.Severity, Detail: w.Detail}
		if w.TypeID != 0 {
			id := int(w.TypeID)
			cw.TypeID = &id
		}
		chain.Warnings = append(chain.Warnings, cw)
		if w.Severity == industry.SeverityBlocking && blocking == "" {
			blocking = w.Code + ": " + w.Detail
		}
	}

	// Buy list, most units first.
	type buyLine struct {
		b    industry.BuyItem
		name string
		act  string
	}
	lines := make([]buyLine, 0, len(plan.BuyList))
	for _, b := range plan.BuyList {
		lines = append(lines, buyLine{b, chainTypeName(names, int(b.TypeID)), boughtActivity(in.Data, b.TypeID)})
	}
	sort.SliceStable(lines, func(i, j int) bool {
		if lines[i].b.Quantity != lines[j].b.Quantity {
			return lines[i].b.Quantity > lines[j].b.Quantity
		}
		return lines[i].name < lines[j].name
	})
	var unpriced []string
	hasValue := false
	for _, l := range lines {
		m := ChainMaterial{TypeID: int(l.b.TypeID), Name: l.name, Quantity: int(l.b.Quantity), MarketOnly: l.b.MarketOnly}
		if l.act != "" {
			a := l.act
			m.Activity = &a
		}
		if in.WithCost {
			if l.b.Cost != nil && l.b.Quantity > 0 {
				v := isk(*l.b.Cost)
				avg := v / float64(l.b.Quantity)
				m.Value, m.AveragePrice = &v, &avg
				hasValue = true
			} else {
				unpriced = append(unpriced, l.name)
			}
		}
		chain.Materials = append(chain.Materials, m)
	}

	// Jobs, counts and the planetary steps.
	counts := map[string]int{}
	for _, j := range plan.Jobs {
		cj := ChainJob{TypeID: int(j.TypeID), Name: chainTypeName(names, int(j.TypeID)), Activity: activityName(j.Activity),
			BlueprintTypeID: int(j.BlueprintTypeID), Runs: int(j.Runs), ME: int(j.ME), TE: int(j.TE), Seconds: int(j.Seconds)}
		if in.WithCost && j.Fee != nil {
			f := isk(j.Fee.Total)
			cj.Fee = &f
		}
		counts[cj.Activity]++
		chain.Jobs = append(chain.Jobs, cj)
	}
	chain.JobCounts = ChainJobCounts{Jobs: plan.Totals.Jobs, ManufacturingRuns: int(plan.Totals.ManufacturingRuns),
		ReactionRuns: int(plan.Totals.ReactionRuns), SchematicCycles: int(plan.Totals.SchematicCycles),
		InventionAttempts: int(plan.Totals.InventionAttempts)}
	extra := 0
	for _, n := range plan.Nodes {
		if (n.Kind == industry.KindManufacturing || n.Kind == industry.KindReaction) && len(n.JobIDs) > 1 {
			extra += len(n.JobIDs) - 1
		}
	}
	for _, q := range plan.Surplus {
		chain.Surplus = append(chain.Surplus, ChainSurplus{TypeID: int(q.TypeID), Name: chainTypeName(names, int(q.TypeID)), Quantity: int(q.Quantity)})
	}
	if in.SDE != nil {
		chain.Steps = planetarySteps(in.SDE, plan, names)
	}

	// Assumptions (Q4): only the absent level, only when a T2 job runs on an assumed copy.
	if !req.Invention && in.Data != nil {
		t2 := false
		for _, j := range plan.Jobs {
			if j.Activity != 1 {
				continue
			}
			if _, ok := in.Data.Inventor(j.BlueprintTypeID); ok && !in.Data.Seeded(j.BlueprintTypeID) {
				t2 = true
				break
			}
		}
		if t2 {
			me, te := t2AssumedFields(req)
			switch {
			case me && te:
				chain.Assumptions = append(chain.Assumptions, fmt.Sprintf("T2 blueprints are planned at ME %d and TE %d because me_level and te_level were not given (a typical invented copy).", t2DefaultME, t2DefaultTE))
			case me:
				chain.Assumptions = append(chain.Assumptions, fmt.Sprintf("T2 blueprints are planned at ME %d because me_level was not given (a typical invented copy).", t2DefaultME))
			case te:
				chain.Assumptions = append(chain.Assumptions, fmt.Sprintf("T2 blueprints are planned at TE %d because te_level was not given (a typical invented copy).", t2DefaultTE))
			}
		}
	}

	// Cost block.
	var feeParts *ChainFeeParts
	if in.WithCost {
		cost := &ChainCost{Unpriced: unpriced, UnpricedInputs: []string{}, Jobs: len(plan.Jobs)}
		if cost.Unpriced == nil {
			cost.Unpriced = []string{}
		}
		if !in.PricesAsOf.IsZero() {
			cost.PricesAsOf = dateOnly(in.PricesAsOf)
		}
		if in.SystemName != "" {
			s := in.SystemName
			cost.System = &s
		}
		if v, ok := in.Indices[1]; ok {
			ci := float64(v) / 10000
			cost.CostIndex = &ci
			if !req.CostIndexSet && !in.IndexAsOf.IsZero() {
				d := dateOnly(in.IndexAsOf)
				cost.CostIndexAsOf = &d
			}
		}
		if v, ok := in.Indices[11]; ok && counts["reaction"] > 0 {
			ci := float64(v) / 10000
			cost.ReactionCostIndex = &ci
		}
		var fp ChainFeeParts
		anyFee := false
		var taxNum, eivSum int64
		for _, j := range plan.Jobs {
			f := j.Fee
			if f == nil {
				continue
			}
			anyFee = true
			eiv := isk(f.EIV)
			idx := eiv * float64(f.Index) / 1e4
			withStruct := idx * float64(f.StructureCost) / 1e4
			withRig := withStruct * float64(f.RigCost) / 1e4
			fp.EIV += eiv
			fp.Index += idx
			fp.StructureCost += withStruct - idx
			fp.RigCost += withRig - withStruct
			fp.Tax += eiv * float64(f.Tax) / 1e4
			fp.SCC += eiv * float64(f.SCC) / 1e4
			fp.Alpha += eiv * float64(f.Alpha) / 1e4
			taxNum += f.EIV * f.Tax
			eivSum += f.EIV
		}
		if anyFee {
			feeParts = &fp
			cost.FeeParts = feeParts
			e := fp.EIV
			cost.EstimatedItemValue = &e
			if eivSum > 0 {
				cost.FacilityTaxPct = float64(taxNum) / float64(eivSum) / 100
			}
		}
		if pc := plan.Totals.Cost; pc != nil {
			if hasValue {
				v := isk(pc.Buy)
				cost.MaterialsValue = &v
			}
			if anyFee {
				v := isk(pc.Fees)
				cost.JobFee = &v
			}
			if blocking == "" {
				t := isk(pc.Total)
				cost.Total = &t
				if len(pc.PerUnit) > 0 {
					u := isk(pc.PerUnit[0].Cost)
					cost.PerUnit = &u
				}
			}
		}
		cost.ProductAveragePrice = in.ProductAvg
		chain.Cost = cost
	}

	return chainAnswerText(in, chain, names, counts, extra, blocking), chain
}

// planetarySteps builds the PI steps from the plan's schematic nodes, highest tier first.
func planetarySteps(s *sde.SDE, plan *industry.PlanResult, names map[int]string) []PlanetaryStep {
	steps := []PlanetaryStep{}
	cycles := map[int32]int64{}
	for _, j := range plan.Jobs {
		if j.Activity == 0 {
			cycles[j.TypeID] += j.Runs
		}
	}
	var ids []int
	for id := range cycles {
		ids = append(ids, int(id))
	}
	inputIDs := []int{}
	for _, id := range ids {
		if sc, ok := s.SchematicFor(id); ok {
			for _, in := range sc.Inputs {
				inputIDs = append(inputIDs, in[0])
			}
		}
	}
	inNames := s.GetTypeNames(inputIDs)
	for _, id := range ids {
		sc, ok := s.SchematicFor(id)
		if !ok {
			continue
		}
		st := PlanetaryStep{Tier: fmt.Sprintf("P%d", s.PlanetaryTier(id)), TypeID: id, Name: chainTypeName(names, id),
			SchematicID: sc.ID, OutputPerCycle: sc.OutputPerCycle, CycleSeconds: sc.CycleSeconds,
			Cycles: int(cycles[int32(id)]), Inputs: []ChainMaterial{}}
		for _, in := range sc.Inputs {
			st.Inputs = append(st.Inputs, ChainMaterial{TypeID: in[0], Name: chainTypeName(inNames, in[0]), Quantity: in[1]})
		}
		steps = append(steps, st)
	}
	sort.Slice(steps, func(i, j int) bool {
		if steps[i].Tier != steps[j].Tier {
			return steps[i].Tier > steps[j].Tier
		}
		return steps[i].Name < steps[j].Name
	})
	return steps
}

// chainAnswerText is the answer text of a rendered chain.
func chainAnswerText(in chainRenderInput, chain *ProductionChain, names map[int]string, counts map[string]int, extraJobs int, blocking string) string {
	var out []string
	for _, rp := range in.Removed {
		out = append(out, rp.Message)
	}
	if len(in.Removed) > 0 {
		out = append(out, "")
	}

	head := fmt.Sprintf("Production chain for **%s** (%d run%s, %s unit%s", chain.Item, chain.Runs, pluralS(chain.Runs),
		commaSep(chain.Quantity, 0), pluralS(chain.Quantity))
	switch chain.Kind {
	case "planetary":
		head += "; planetary chain"
	case "reaction":
		head += "; reaction chain"
	}
	if chain.MELevel != nil {
		head += fmt.Sprintf("; ME %d, TE %d", *chain.MELevel, *chain.TELevel)
	}
	out = append(out, head+"):")

	fac := "Manufacturing: " + facilityText(chain.Facility)
	if chain.Kind == "planetary" {
		fac = "Planetary: made from the schematics below"
	} else if chain.Kind == "reaction" && chain.ReactionFacility != nil {
		fac = "Reactions: " + facilityText(chain.ReactionFacility)
	} else if chain.ReactionFacility != nil {
		fac += "; reactions built at " + facilityText(chain.ReactionFacility)
	} else {
		fac += "; reactions bought"
	}
	if chain.Kind != "planetary" {
		if chain.Policies.PI == "build" {
			fac += "; planetary built"
		} else {
			fac += "; planetary bought"
		}
	}
	out = append(out, fac+".")

	if len(chain.Steps) > 0 {
		out = append(out, "")
		nameW := 26
		for _, st := range chain.Steps {
			nameW = max(nameW, len(st.Name)+2)
		}
		for _, st := range chain.Steps {
			parts := make([]string, len(st.Inputs))
			for i, m := range st.Inputs {
				parts[i] = fmt.Sprintf("%s %s", commaSep(m.Quantity, 0), m.Name)
			}
			out = append(out, fmt.Sprintf("%-4s%-*s%-13s %-9s from %s", st.Tier, nameW, st.Name,
				fmt.Sprintf("%d per %s", st.OutputPerCycle, cycleLabel(st.CycleSeconds)),
				fmt.Sprintf("%s cycle%s", commaSep(st.Cycles, 0), pluralS(st.Cycles)), strings.Join(parts, ", ")))
		}
	}

	// Buy list sections.
	var plain, rx, pi []ChainMaterial
	for _, m := range chain.Materials {
		switch {
		case m.Activity != nil && *m.Activity == "reaction":
			rx = append(rx, m)
		case m.Activity != nil && *m.Activity == "planetary":
			pi = append(pi, m)
		default:
			plain = append(plain, m)
		}
	}
	valueCol := in.WithCost
	section := func(title string, ms []ChainMaterial, showNone bool) {
		if len(ms) == 0 {
			if showNone {
				out = append(out, "", title+" none.")
			}
			return
		}
		out = append(out, "", title)
		hdr := fmt.Sprintf("%-40s %15s", "Material", "Quantity")
		if valueCol {
			hdr += fmt.Sprintf(" %22s", "Value (ISK)")
		}
		out = append(out, hdr, strings.Repeat("-", len(hdr)))
		for _, m := range ms[:min(chainBuyListLines, len(ms))] {
			l := fmt.Sprintf("%-40s %s", m.Name, commaSep(m.Quantity, 15))
			if valueCol {
				v := ""
				if m.Value != nil {
					v = iskHundredths(int64(*m.Value*100 + 0.5))
				}
				l += fmt.Sprintf(" %22s", v)
			}
			out = append(out, l)
		}
		if len(ms) > chainBuyListLines {
			out = append(out, fmt.Sprintf("and %d more", len(ms)-chainBuyListLines))
		}
	}
	title := "Buy list:"
	if chain.Kind == "planetary" {
		title = "Raw resources to buy:"
	}
	section(title, plain, true)
	if chain.Kind != "planetary" {
		section("Reaction products bought:", rx, true)
		section("Planetary commodities bought:", pi, true)
	}

	// Jobs.
	out = append(out, "")
	var kinds []string
	for _, k := range []string{"manufacturing", "reaction", "invention", "copying", "research", "planetary"} {
		if counts[k] > 0 {
			label := k
			if k == "reaction" {
				label = "reactions"
			}
			kinds = append(kinds, fmt.Sprintf("%s %d", label, counts[k]))
		}
	}
	jobs := fmt.Sprintf("Jobs: %d", chain.JobCounts.Jobs)
	if len(kinds) > 0 {
		jobs += " (" + strings.Join(kinds, ", ") + ")"
	}
	if extraJobs > 0 {
		jobs += fmt.Sprintf("; %d extra job%s from the maximum runs per job", extraJobs, pluralS(extraJobs))
	}
	out = append(out, jobs+".")

	if c := chain.Cost; c != nil {
		if c.FeeParts != nil && c.JobFee != nil {
			var bits []string
			if c.CostIndex != nil {
				bits = append(bits, fmt.Sprintf("manufacturing index %.2f%%", *c.CostIndex*100))
			}
			if c.ReactionCostIndex != nil {
				bits = append(bits, fmt.Sprintf("reaction index %.2f%%", *c.ReactionCostIndex*100))
			}
			bits = append(bits, fmt.Sprintf("tax %.2f%%", c.FacilityTaxPct), "SCC 4%")
			out = append(out, fmt.Sprintf("Job fees: %s ISK (%s).", iskHundredths(int64(*c.JobFee*100+0.5)), strings.Join(bits, ", ")))
		}
		if blocking != "" {
			out = append(out, "Total: not given ("+blocking+").")
		} else if c.Total != nil {
			t := fmt.Sprintf("Total: %s ISK", iskHundredths(int64(*c.Total*100+0.5)))
			var bits []string
			if c.PerUnit != nil {
				bits = append(bits, "per unit "+iskHundredths(int64(*c.PerUnit*100+0.5))+" ISK")
			}
			if c.ProductAveragePrice != nil {
				bits = append(bits, fmt.Sprintf("ESI average price of %s %s ISK", chain.Item, fmtISK(*c.ProductAveragePrice)))
			}
			if len(bits) > 0 {
				t += " (" + strings.Join(bits, "; ") + ")"
			}
			out = append(out, t+".")
		}
	}

	for _, a := range chain.Assumptions {
		out = append(out, "", a)
	}

	// Notes: the caller-visible warnings, one line per code.
	type group struct {
		code, detail string
		n            int
		types        []string
	}
	var order []string
	groups := map[string]*group{}
	for _, w := range chain.Warnings {
		if w.Code == "param_removed" || w.Code == "price_top_of_book" {
			continue
		}
		if w.Code == "time_skills_unset" && !in.Req.Req.SkillsSet {
			continue
		}
		// rule_unverified (tie and rounding rules) is an engine-side note the caller cannot act on;
		// it stays in the JSON.
		if w.Code == "rule_unverified" {
			continue
		}
		g := groups[w.Code]
		if g == nil {
			g = &group{code: w.Code, detail: w.Detail}
			groups[w.Code] = g
			order = append(order, w.Code)
		}
		g.n++
		if w.TypeID != nil {
			g.types = append(g.types, chainTypeName(names, *w.TypeID))
		}
	}
	notes := append([]string{}, chain.Notes...)
	for _, code := range order {
		g := groups[code]
		l := g.code
		if g.n > 1 {
			l += fmt.Sprintf(" (%d)", g.n)
		}
		l += ": " + g.detail
		if len(g.types) > 0 {
			shown := g.types[:min(5, len(g.types))]
			l += " [" + strings.Join(shown, ", ")
			if len(g.types) > 5 {
				l += fmt.Sprintf(", and %d more", len(g.types)-5)
			}
			l += "]"
		}
		notes = append(notes, l)
	}
	if len(notes) > 0 {
		out = append(out, "", "Notes:")
		for _, n := range notes {
			out = append(out, "- "+n)
		}
	}

	out = append(out, "", fmt.Sprintf("Engine %s, SDE build %s.", chain.Engine.Version, chain.Engine.SDEBuild))
	return strings.Join(out, "\n") + "\n"
}

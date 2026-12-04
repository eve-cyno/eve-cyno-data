package tools

import (
	"fmt"
	"math/big"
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
	// Stale is the industry_data_stale warning text, empty when the pack matches the SDE build.
	Stale string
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

// halfUpRatio is HalfUp(prod(xs) / den) for den > 0, exact (the products pass int64).
func halfUpRatio(den int64, xs ...int64) int64 {
	n := big.NewInt(1)
	for _, x := range xs {
		n.Mul(n, big.NewInt(x))
	}
	d := big.NewInt(den)
	n.Mul(n, big.NewInt(2))
	n.Add(n, d)
	n.Div(n, d.Mul(d, big.NewInt(2))) // Euclidean division: floor for a positive divisor
	return n.Int64()
}

// chainFee is what the fee line and the cost block show of the plan's job fees. The parts are in
// hundredths of ISK and add up exactly to the engine's fee.
type chainFee struct {
	eiv, index, structure, rig, tax, scc, alpha int64
	// Percentages weighted by estimated item value.
	taxPct, sccPct, alphaPct float64
}

// planFee sums the fee parts of the plan's jobs; nil when no job has a fee. Per job, in hundredths:
// index = HalfUp(EIV x I), with the structure factor the index part is HalfUp(EIV x I x S), tax, SCC
// and alpha are each HalfUp(EIV x rate), and the rig part is what is left of the engine's fee for
// the job, so it carries the exact rig product and the rounding of the job. Per job and in sum the
// parts add up to Fee.Total exactly.
func planFee(plan *industry.PlanResult) *chainFee {
	var fp chainFee
	var taxN, sccN, alphaN, eivSum float64
	found := false
	for _, j := range plan.Jobs {
		f := j.Fee
		if f == nil {
			continue
		}
		found = true
		idx := halfUpRatio(1e4, f.EIV, f.Index)
		withStruct := halfUpRatio(1e8, f.EIV, f.Index, f.StructureCost)
		tax := halfUpRatio(1e4, f.EIV, f.Tax)
		scc := halfUpRatio(1e4, f.EIV, f.SCC)
		alpha := halfUpRatio(1e4, f.EIV, f.Alpha)
		fp.eiv += f.EIV
		fp.index += idx
		fp.structure += withStruct - idx
		fp.rig += f.Total - withStruct - tax - scc - alpha
		fp.tax += tax
		fp.scc += scc
		fp.alpha += alpha
		eivSum += float64(f.EIV)
		taxN += float64(f.EIV) * float64(f.Tax)
		sccN += float64(f.EIV) * float64(f.SCC)
		alphaN += float64(f.EIV) * float64(f.Alpha)
	}
	if !found {
		return nil
	}
	if eivSum > 0 {
		fp.taxPct = taxN / eivSum / 100
		fp.sccPct = sccN / eivSum / 100
		fp.alphaPct = alphaN / eivSum / 100
	}
	return &fp
}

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
kindLoop:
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
		break kindLoop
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
		// The levels of the target's own job: a T2 target without levels runs on an assumed copy, an
		// invented one on the invention's result.
		me, te := req.ME, req.TE
		for _, j := range plan.Jobs {
			if j.TypeID == res.TypeID && j.Activity == 1 {
				me, te = int(j.ME), int(j.TE)
				break
			}
		}
		chain.MELevel, chain.TELevel = &me, &te
	}
	if kind != "planetary" {
		chain.Facility = chainFacility(in.Data, res.Manufacturing, in.SystemName)
	}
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
	if in.Stale != "" {
		chain.Warnings = append(chain.Warnings, ChainWarning{Code: "industry_data_stale", Severity: industry.SeverityWarn, Detail: in.Stale})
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

	// Fees: the fee line shows with a system or with the cost block; the cost block only with include_cost.
	var fee *chainFee
	if in.WithCost || in.SystemName != "" {
		fee = planFee(plan)
	}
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
		if v, ok := in.Indices[1]; ok && counts["manufacturing"] > 0 {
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
		if fee != nil {
			cost.FeeParts = &ChainFeeParts{EIV: isk(fee.eiv), Index: isk(fee.index), StructureCost: isk(fee.structure),
				RigCost: isk(fee.rig), Tax: isk(fee.tax), SCC: isk(fee.scc), Alpha: isk(fee.alpha)}
			e := isk(fee.eiv)
			cost.EstimatedItemValue = &e
			cost.FacilityTaxPct = fee.taxPct
		}
		if pc := plan.Totals.Cost; pc != nil {
			if hasValue {
				v := isk(pc.Buy)
				cost.MaterialsValue = &v
			}
			if fee != nil {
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

	return chainAnswerText(in, chain, names, counts, extra, blocking, fee), chain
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
func chainAnswerText(in chainRenderInput, chain *ProductionChain, names map[int]string, counts map[string]int, extraJobs int, blocking string, fee *chainFee) string {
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

	var fac string
	switch {
	case chain.Kind == "planetary":
		fac = "Planetary: made from the schematics below, no facility"
	case chain.Kind == "reaction" && chain.ReactionFacility != nil:
		fac = "Reactions: " + facilityText(chain.ReactionFacility)
	default:
		fac = "Manufacturing: " + facilityText(chain.Facility)
		if chain.ReactionFacility != nil {
			fac += "; reactions built at " + facilityText(chain.ReactionFacility)
		} else {
			fac += "; reactions bought"
		}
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
	buyCost := map[int]int64{} // hundredths from the plan, no float round trip
	for _, b := range in.Plan.BuyList {
		if b.Cost != nil {
			buyCost[int(b.TypeID)] = *b.Cost
		}
	}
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
				if h, ok := buyCost[m.TypeID]; ok && m.Value != nil {
					v = iskHundredths(h)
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

	pc := in.Plan.Totals.Cost
	if in.WithCost {
		p := "Prices are ESI average prices"
		if !in.PricesAsOf.IsZero() {
			p += " as of " + dateOnly(in.PricesAsOf)
		}
		out = append(out, p+".")
	}
	if fee != nil && pc != nil {
		var bits []string
		for _, ix := range []struct {
			activity int8
			kind     string
			label    string
		}{{1, "manufacturing", "manufacturing"}, {11, "reaction", "reaction"}, {8, "invention", "invention"},
			{5, "copying", "copy"}, {4, "research", "research"}} {
			if ix.activity == 4 {
				if b := researchIndexBit(in.Plan.Jobs, in.Indices); b != "" {
					bits = append(bits, b)
				}
				continue
			}
			if v, ok := in.Indices[ix.activity]; ok && counts[ix.kind] > 0 {
				bits = append(bits, fmt.Sprintf("%s index %.2f%%", ix.label, float64(v)/100))
			}
		}
		bits = append(bits, fmt.Sprintf("tax %.2f%%", fee.taxPct), fmt.Sprintf("SCC %.2f%%", fee.sccPct))
		if fee.alphaPct > 0 {
			bits = append(bits, fmt.Sprintf("alpha %.2f%%", fee.alphaPct))
		}
		label := "Job fees"
		if in.SystemName != "" {
			label += " in " + in.SystemName
		}
		out = append(out, fmt.Sprintf("%s: %s ISK (%s).", label, iskHundredths(pc.Fees), strings.Join(bits, ", ")))
	}
	if c := chain.Cost; c != nil {
		if blocking != "" {
			out = append(out, "Total: not given ("+blocking+").")
		} else if c.Total != nil && pc != nil {
			t := fmt.Sprintf("Total: %s ISK", iskHundredths(pc.Total))
			var bits []string
			if len(pc.PerUnit) > 0 {
				bits = append(bits, "per unit "+iskHundredths(pc.PerUnit[0].Cost)+" ISK")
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

	// Notes: blocking and warn warnings, one line per code and detail. The unverified-rule codes
	// are engine-side notes the caller cannot act on: one footer line, the detail stays in the
	// JSON. An info code shows only when the caller gave its input.
	type group struct {
		code, detail string
		n            int
		types        []string
	}
	var order []string
	groups := map[string]*group{}
	unverified := false
	structureGiven := in.Req.Manufacturing.StructureTypeID != 0 || in.Req.Reactions.StructureTypeID != 0
	for _, w := range chain.Warnings {
		switch w.Code {
		case "param_removed", "price_top_of_book":
			continue
		case "rule_unverified", "fee_rule_unverified":
			unverified = true
			continue
		case "time_skills_unset":
			if !in.Req.Req.SkillsSet {
				continue
			}
		case "structure_unknown", "slots_short":
			if !structureGiven {
				continue
			}
		}
		key := w.Code + "\x00" + w.Detail
		g := groups[key]
		if g == nil {
			g = &group{code: w.Code, detail: w.Detail}
			groups[key] = g
			order = append(order, key)
		}
		g.n++
		if w.TypeID != nil {
			g.types = append(g.types, chainTypeName(names, *w.TypeID))
		}
	}
	notes := append([]string{}, chain.Notes...)
	for _, key := range order {
		g := groups[key]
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
	if unverified {
		notes = append(notes, "Some game rules are modelled but unverified; see the JSON warnings.")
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

// researchIndexBit is the fee line's research part: research jobs are material (4) or time (3), each
// with its own index. Both are shown, labelled, when both kinds have jobs and the indices differ.
func researchIndexBit(jobs []industry.PlanJob, idx map[int8]int64) string {
	var mat, tm bool
	for _, j := range jobs {
		mat = mat || j.Activity == 4
		tm = tm || j.Activity == 3
	}
	mv, mok := idx[4]
	tv, tok := idx[3]
	mok, tok = mok && mat, tok && tm
	pct := func(v int64) string { return fmt.Sprintf("%.2f%%", float64(v)/100) }
	switch {
	case mok && tok && mv != tv:
		return fmt.Sprintf("research index %s (material), %s (time)", pct(mv), pct(tv))
	case mok:
		return "research index " + pct(mv)
	case tok:
		return "research index " + pct(tv)
	}
	return ""
}

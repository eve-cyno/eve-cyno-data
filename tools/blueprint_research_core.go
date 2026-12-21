package tools

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"eve-cyno.dev/go/data/industry"
	"eve-cyno.dev/go/data/sde"
)

// The core of get_blueprint_research: one engine Plan call per level step plus one for the whole
// range (at most 11 for the 10 levels), all research jobs of every requested blueprint in the same
// call. Money is kept in hundredths of ISK until it leaves for the result.

const (
	researchSavingBasis = "adjusted prices, base quantities, 1 % per ME level, no structure or rig bonus; the batch figure uses the game's per-job rounding at batch_runs runs"
	tech2ResearchNote   = "Tech II BPOs are not sold by NPCs and can no longer be obtained; Tech II blueprints come as copies from invention on the %s, and copies cannot be researched. The numbers below apply only to an existing Tech II BPO."
	bpoSeededNote       = "NPC corporations sell it at this price"
	bpoUnseededNote     = "no NPC sells this blueprint; the SDE base price is not a market price"
	// perIndexPctE4 is one percent of cost index in E4.
	perIndexPctE4 = 100
)

// researchEntry is one requested blueprint after name resolution.
type researchEntry struct {
	Query       string
	Blueprint   int32
	Product     int32
	BlueprintNm string
	ProductNm   string
}

// researchSpec is what every blueprint of a call shares. MEFrom/METo are ME levels, TEFrom/TETo
// research levels (TE percent / 2). IndexGiven false computes the fee at index 0 and reports the
// ISK one percent of index adds.
type researchSpec struct {
	MEFrom, METo int64
	TEFrom, TETo int64
	Batch        int64
	Facility     industry.Facility
	Skills       industry.Skills
	Alpha        bool
	Adjusted     map[int32]int64 // adjusted prices in hundredths of ISK
	// IndexE4 is the cost index of ME research and, unless TEIndexSet, of TE research too (E4).
	IndexE4    int64
	TEIndexE4  int64
	TEIndexSet bool
	IndexGiven bool
}

// indices are the research cost indices of one pass: the TE index (activity 3) and the ME index
// (activity 4).
func (sp researchSpec) indices(extraE4 int64) (te, me int64) {
	if !sp.IndexGiven {
		return extraE4, extraE4
	}
	if sp.TEIndexSet {
		return sp.TEIndexE4, sp.IndexE4
	}
	return sp.IndexE4, sp.IndexE4
}

// newResearchEntry resolves a product name or a blueprint name to the blueprint and its product.
func newResearchEntry(s *sde.SDE, d *industry.Data, name string) (researchEntry, error) {
	m := s.ResolveNameLoose(name, 5)
	if m == nil {
		return researchEntry{}, fmt.Errorf("unknown item %q; try search_item_by_name first", echoArg(name))
	}
	id32 := int32(m[1].(int))
	canon := name
	if c := s.GetTypeName(int(id32)); c != nil {
		canon = *c
	}
	if rr, ok := d.ResearchRecipe(id32, 4); ok && rr.Product != 0 {
		return researchEntry{Query: name, Blueprint: id32, Product: rr.Product, BlueprintNm: canon, ProductNm: typeNameOf(s, d, rr.Product)}, nil
	}
	for _, p := range d.Producers(id32) {
		if p.Kind != industry.ProducerManufacturing {
			continue
		}
		if _, ok := d.ResearchRecipe(p.BlueprintID, 4); !ok {
			continue
		}
		return researchEntry{Query: name, Blueprint: p.BlueprintID, Product: id32,
			BlueprintNm: typeNameOf(s, d, p.BlueprintID), ProductNm: canon}, nil
	}
	return researchEntry{}, fmt.Errorf("%s has no research recipe: it is not a blueprint or a product with a manufacturing blueprint (a reaction formula cannot be researched)", canon)
}

func typeNameOf(s *sde.SDE, d *industry.Data, id int32) string {
	if n := s.GetTypeName(int(id)); n != nil {
		return *n
	}
	return d.Name(id)
}

type researchKey struct {
	bp  int32
	act int8
}

type researchRun struct {
	jobs  map[researchKey]industry.PlanJob
	warns []industry.PlanWarning
}

// runResearch plans the research of every entry for the ME range me and the TE range te (levels,
// from < to; an empty range plans none) at the cost index idx.
func runResearch(d *industry.Data, entries []researchEntry, sp researchSpec, me, te [2]int64, idxTE, idxME int64) (researchRun, error) {
	var in industry.PlanInput
	seen := map[int32]bool{}
	for _, e := range entries {
		if !seen[e.Product] {
			seen[e.Product] = true
			in.Targets = append(in.Targets, industry.TargetInput{TypeID: e.Product, Quantity: 1})
		}
		if me[0] < me[1] {
			in.Research = append(in.Research, industry.ResearchRequest{Blueprint: e.Blueprint, Activity: 4, FromLevel: me[0], ToLevel: me[1]})
		}
		if te[0] < te[1] {
			in.Research = append(in.Research, industry.ResearchRequest{Blueprint: e.Blueprint, Activity: 3, FromLevel: te[0], ToLevel: te[1]})
		}
	}
	if len(in.Research) == 0 {
		return researchRun{jobs: map[researchKey]industry.PlanJob{}}, nil
	}
	in.PI = industry.PIBought
	in.Manufacturing, in.Reactions = planFacility(sp.Facility), planFacility(sp.Facility)
	in.Skills, in.Alpha = sp.Skills, sp.Alpha
	in.Decisions = map[industry.NodeKey]industry.NodeDecision{}
	for t := range seen {
		in.Decisions[industry.NodeKey{Type: t, Activity: 1}] = industry.NodeDecision{Choice: industry.ChoiceBuy}
	}
	snap := industry.Snapshots{AdjustedPrices: sp.Adjusted,
		Indices: map[int64]map[int8]int64{sp.Facility.SystemID: {3: idxTE, 4: idxME}}}
	res, err := industry.Plan(d, in, snap)
	if err != nil {
		return researchRun{}, fmt.Errorf("blueprint research: %w", err)
	}
	out := researchRun{jobs: map[researchKey]industry.PlanJob{}, warns: res.Warnings}
	for _, j := range res.Jobs {
		if j.Activity == 3 || j.Activity == 4 {
			out.jobs[researchKey{j.BlueprintTypeID, j.Activity}] = j
		}
	}
	return out, nil
}

func iskOf(h int64) float64 { return float64(h) / 100 }

func jobFeeH(j industry.PlanJob) (int64, bool) {
	if j.Fee == nil {
		return 0, false
	}
	return j.Fee.Total, true
}

// activityResult is the one job and the level steps of one blueprint and activity, in hundredths.
type activityResult struct {
	ok       bool
	job      industry.PlanJob
	feeH     int64
	stepSec  []int64
	stepFeeH []int64
	stepJobs []industry.PlanJob
}

// planBlueprintResearch computes the research of the resolved blueprints under one spec.
func planBlueprintResearch(d *industry.Data, s *sde.SDE, entries []researchEntry, sp researchSpec) ([]BlueprintResearchEntry, error) {
	meSteps := max(sp.METo-sp.MEFrom, 0)
	teSteps := max(sp.TETo-sp.TEFrom, 0)
	passes := []int64{0}
	if !sp.IndexGiven {
		passes = []int64{0, perIndexPctE4}
	}

	type pass struct {
		direct researchRun
		steps  []researchRun
	}
	run := make([]pass, len(passes))
	for pi, extra := range passes {
		idxTE, idxME := sp.indices(extra)
		var err error
		if run[pi].direct, err = runResearch(d, entries, sp, [2]int64{sp.MEFrom, sp.METo}, [2]int64{sp.TEFrom, sp.TETo}, idxTE, idxME); err != nil {
			return nil, err
		}
		for k := int64(0); k < max(meSteps, teSteps); k++ {
			var me, te [2]int64
			if k < meSteps {
				me = [2]int64{sp.MEFrom + k, sp.MEFrom + k + 1}
			}
			if k < teSteps {
				te = [2]int64{sp.TEFrom + k, sp.TEFrom + k + 1}
			}
			r, err := runResearch(d, entries, sp, me, te, idxTE, idxME)
			if err != nil {
				return nil, err
			}
			run[pi].steps = append(run[pi].steps, r)
		}
	}

	out := make([]BlueprintResearchEntry, 0, len(entries))
	for _, e := range entries {
		out = append(out, buildResearchEntry(d, s, e, sp, run[0].direct, run[0].steps, func() (researchRun, []researchRun, bool) {
			if sp.IndexGiven {
				return researchRun{}, nil, false
			}
			return run[1].direct, run[1].steps, true
		}))
	}
	return out, nil
}

func buildResearchEntry(d *industry.Data, s *sde.SDE, e researchEntry, sp researchSpec, direct researchRun, steps []researchRun,
	hi func() (researchRun, []researchRun, bool)) BlueprintResearchEntry {
	out := BlueprintResearchEntry{Query: e.Query, Blueprint: &ResearchItem{ID: int(e.Blueprint), Name: e.BlueprintNm},
		Product: &ResearchItem{ID: int(e.Product), Name: e.ProductNm}, Warnings: []ResearchWarning{}}
	if f, ok := s.TypeFacts(int(e.Product)); ok && f.TechLevel != nil {
		out.TechLevel = *f.TechLevel
	}
	bpo := &ResearchBPO{NPCSeeded: d.Seeded(e.Blueprint)}
	if f, ok := s.TypeFacts(int(e.Blueprint)); ok && f.BasePrice != nil {
		v := *f.BasePrice
		bpo.NPCPriceISK = &v
	}
	bpo.Note = bpoUnseededNote
	if bpo.NPCSeeded {
		bpo.Note = bpoSeededNote
	}
	out.BPO = bpo
	if out.TechLevel == 2 {
		t2 := &ResearchTech2{}
		if inv, ok := d.Inventor(e.Blueprint); ok {
			t2.InventedFrom = &ResearchItem{ID: int(inv.BlueprintID), Name: typeNameOf(s, d, inv.BlueprintID)}
		}
		from := "Tech I blueprint"
		if t2.InventedFrom != nil {
			from = t2.InventedFrom.Name
		}
		t2.Note = fmt.Sprintf(tech2ResearchNote, from)
		out.Tech2 = t2
	}

	var perRunH int64
	var inputs []industry.Qty
	var baseTime int64
	if p, ok := targetProducer(d, e.Product); ok {
		inputs, baseTime = p.Inputs, p.Time
		var sumH int64
		for _, q := range p.Inputs {
			sumH += q.N * sp.Adjusted[q.Type]
		}
		perRunH = (sumH + 50) / 100 // 1 % of the one-run item value, half up
	}

	hiDirect, hiSteps, perIndex := hi()
	collect := func(act int8, from, to int64, nsteps int64) (*activityResult, *activityResult) {
		if from >= to {
			return nil, nil
		}
		get := func(r researchRun, steps []researchRun) *activityResult {
			ar := &activityResult{}
			j, ok := r.job(e.Blueprint, act)
			if !ok {
				return ar
			}
			fee, fok := jobFeeH(j)
			ar.job, ar.feeH, ar.ok = j, fee, fok
			for k := int64(0); k < nsteps; k++ {
				sj, sok := steps[k].job(e.Blueprint, act)
				sfee, fok := jobFeeH(sj)
				if !sok || !fok {
					ar.ok = false
					break
				}
				ar.stepSec = append(ar.stepSec, sj.Seconds)
				ar.stepFeeH = append(ar.stepFeeH, sfee)
				ar.stepJobs = append(ar.stepJobs, sj)
			}
			return ar
		}
		main := get(direct, steps)
		var hiAR *activityResult
		if perIndex {
			hiAR = get(hiDirect, hiSteps)
		}
		return main, hiAR
	}

	addH := func(a, b int64) *float64 { v := iskOf(b - a); return &v }
	var totalFeeH, totalAddH int64

	if ar, hiAR := collect(4, sp.MEFrom, sp.METo, sp.METo-sp.MEFrom); ar != nil && ar.ok {
		me := &ResearchME{From: int(sp.MEFrom), To: int(sp.METo), TimeS: ar.job.Seconds, ISK: iskOf(ar.feeH),
			Materials: researchMaterials(s, d, ar.job, sp.Adjusted), Levels: []ResearchMELevel{}}
		var cumT, cumH int64
		for i := range ar.stepSec {
			lvl := int(sp.MEFrom) + i + 1
			cumT += ar.stepSec[i]
			cumH += ar.stepFeeH[i]
			row := ResearchMELevel{Level: lvl, TimeS: ar.stepSec[i], ISK: iskOf(ar.stepFeeH[i]), CumTimeS: cumT, CumISK: iskOf(cumH),
				MaterialSavedISKPerRun: iskOf(perRunH), SavingBasis: researchSavingBasis}
			var batchH int64
			for _, q := range inputs {
				a := industry.RequiredMaterial(sp.Batch, q.N, industry.MaterialModifier{ME: int64(lvl - 1), StructureE4: 10000})
				b := industry.RequiredMaterial(sp.Batch, q.N, industry.MaterialModifier{ME: int64(lvl), StructureE4: 10000})
				batchH += (a - b) * sp.Adjusted[q.Type]
			}
			row.MaterialSavedISKAtBatch = iskOf(batchH)
			if perRunH > 0 {
				n := (ar.stepFeeH[i] + perRunH - 1) / perRunH
				row.PaybackRuns = &n
			}
			if hiAR != nil && hiAR.ok {
				row.IskPerIndexPct = addH(ar.stepFeeH[i], hiAR.stepFeeH[i])
			}
			me.Levels = append(me.Levels, row)
		}
		if hiAR != nil && hiAR.ok {
			me.IskPerIndexPct = addH(ar.feeH, hiAR.feeH)
			totalAddH += hiAR.feeH - ar.feeH
		}
		out.ME = me
		out.TotalTimeS += me.TimeS
		totalFeeH += ar.feeH
	}
	if ar, hiAR := collect(3, sp.TEFrom, sp.TETo, sp.TETo-sp.TEFrom); ar != nil && ar.ok {
		te := &ResearchTE{From: int(sp.TEFrom * 2), To: int(sp.TETo * 2), TimeS: ar.job.Seconds, ISK: iskOf(ar.feeH),
			Materials: researchMaterials(s, d, ar.job, sp.Adjusted), Levels: []ResearchTELevel{}}
		var cumT, cumH int64
		for i := range ar.stepSec {
			cumT += ar.stepSec[i]
			cumH += ar.stepFeeH[i]
			row := ResearchTELevel{Level: (int(sp.TEFrom) + i + 1) * 2, TimeS: ar.stepSec[i], ISK: iskOf(ar.stepFeeH[i]), CumTimeS: cumT, CumISK: iskOf(cumH),
				MfgTimeSavedSPerRun: math.Round(float64(baseTime)*0.02*100) / 100}
			if hiAR != nil && hiAR.ok {
				row.IskPerIndexPct = addH(ar.stepFeeH[i], hiAR.stepFeeH[i])
			}
			te.Levels = append(te.Levels, row)
		}
		if hiAR != nil && hiAR.ok {
			te.IskPerIndexPct = addH(ar.feeH, hiAR.feeH)
			totalAddH += hiAR.feeH - ar.feeH
		}
		out.TE = te
		out.TotalTimeS += te.TimeS
		totalFeeH += ar.feeH
	}
	out.TotalISK = iskOf(totalFeeH)
	if !sp.IndexGiven {
		v := iskOf(totalAddH)
		out.IskPerIndexPct = &v
	}
	out.Warnings = researchWarnings(d, e, direct.warns)
	return out
}

func (r researchRun) job(bp int32, act int8) (industry.PlanJob, bool) {
	j, ok := r.jobs[researchKey{bp, act}]
	return j, ok
}

func researchMaterials(s *sde.SDE, d *industry.Data, j industry.PlanJob, adj map[int32]int64) []ResearchMaterial {
	out := make([]ResearchMaterial, 0, len(j.Inputs))
	for _, q := range j.Inputs {
		m := ResearchMaterial{TypeID: int(q.TypeID), Name: typeNameOf(s, d, q.TypeID), Quantity: q.Quantity}
		if p, ok := adj[q.TypeID]; ok {
			v := iskOf(p * q.Quantity)
			m.ValueISK = &v
		}
		out = append(out, m)
	}
	return out
}

// researchWarnings keeps the warnings that are about this blueprint's research jobs (activities 3
// and 4): by job id or node, by the blueprint's own type, or by the type of an input those jobs
// price (research materials and the product's manufacturing inputs, the research fee's item value).
// The bought target's and the chain's warnings are dropped, and so are the fee rule notes the
// result's unverified list already carries.
func researchWarnings(d *industry.Data, e researchEntry, all []industry.PlanWarning) []ResearchWarning {
	inputs := map[int32]bool{}
	if p, ok := targetProducer(d, e.Product); ok {
		for _, q := range p.Inputs {
			inputs[q.Type] = true
		}
	}
	for _, act := range []int8{3, 4} {
		if rr, ok := d.ResearchRecipe(e.Blueprint, act); ok {
			for _, q := range rr.Mats {
				inputs[q.Type] = true
			}
		}
	}
	prefix := func(sv string) bool {
		for _, a := range []string{"3", "4"} {
			if strings.HasPrefix(sv, strconv.Itoa(int(e.Blueprint))+":"+a) {
				return true
			}
		}
		return false
	}
	var out []ResearchWarning
	seen := map[string]bool{}
	for _, w := range all {
		keep := prefix(w.JobID) || prefix(w.Node) ||
			(w.TypeID == e.Blueprint && w.Node == "" && w.JobID == "") ||
			(w.Code == "adjusted_price_missing" && inputs[w.TypeID])
		if !keep || w.Code == "fee_rule_unverified" {
			continue
		}
		key := w.Code + "|" + w.Detail
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, ResearchWarning{Code: w.Code, Severity: string(w.Severity), Detail: w.Detail})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	if out == nil {
		out = []ResearchWarning{}
	}
	return out
}

// researchTotals sums the computed entries: ISK adds up, the blueprints research in parallel (the
// longest one) or one after the other in one slot (the sum).
func researchTotals(es []BlueprintResearchEntry) *BlueprintResearchTotals {
	t := &BlueprintResearchTotals{}
	var add float64
	var hasAdd bool
	var totalH int64
	for _, e := range es {
		if e.Error != "" {
			continue
		}
		totalH += int64(math.Round(e.TotalISK * 100))
		t.TimeOneSlotS += e.TotalTimeS
		t.TimeParallelS = max(t.TimeParallelS, e.TotalTimeS)
		if e.IskPerIndexPct != nil {
			add += *e.IskPerIndexPct
			hasAdd = true
		}
	}
	t.ISK = float64(totalH) / 100
	if hasAdd {
		add = math.Round(add*100) / 100
		t.IskPerIndexPct = &add
	}
	return t
}

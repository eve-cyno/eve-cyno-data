package industry

import (
	"errors"
	"fmt"
	"math"
	"sort"
)

// ErrBadInput marks a rejected PlanInput; Task 6 maps it to bad_request.
var ErrBadInput = errors.New("bad input")

// EngineVersion is the M0 engine version in every PlanResult.
const EngineVersion = "0.0.0-m0"

// SplitPolicy says how a node's runs are cut into jobs.
type SplitPolicy struct {
	MaxProductionLimit bool `json:"maxProductionLimit"`
	ThirtyDays         bool `json:"thirtyDays"`
}

// InventionInput switches invention on and gives the skill levels. M0
// supports decryptor 0 only.
type InventionInput struct {
	Enabled         bool  `json:"enabled"`
	Science1        int64 `json:"science1"`
	Science2        int64 `json:"science2"`
	Encryption      int64 `json:"encryption"`
	DecryptorTypeID int32 `json:"decryptorTypeId"`
}

// PlanInput is the whole request of one plan.
type PlanInput struct {
	Targets       []Target       `json:"targets"`
	PI            PIPolicy       `json:"pi"`
	ME            int64          `json:"me"`
	TE            int64          `json:"te"`
	Split         SplitPolicy    `json:"split"`
	Manufacturing Facility       `json:"manufacturing"`
	Reactions     Facility       `json:"reactions"`
	Skills        Skills         `json:"skills"`
	Invention     InventionInput `json:"invention"`
	Pad           bool           `json:"pad"`
}

// PlanQty is a type id with a quantity.
type PlanQty struct {
	TypeID   int32 `json:"typeId"`
	Quantity int64 `json:"quantity"`
}

// BuyItem is one buy-list line.
type BuyItem struct {
	TypeID     int32 `json:"typeId"`
	Quantity   int64 `json:"quantity"`
	MarketOnly bool  `json:"marketOnly,omitempty"`
}

// PlanInventionInfo is the invention block of an invention node.
type PlanInventionInfo struct {
	ProbNum  int64 `json:"probNum"`
	ProbDen  int64 `json:"probDen"`
	Copies   int64 `json:"copies"`
	Attempts int64 `json:"attempts"`
}

// PlanNode is one type of the recipe graph with its demand.
type PlanNode struct {
	TypeID      int32              `json:"typeId"`
	Kind        NodeKind           `json:"kind"`
	Depth       int                `json:"depth"`
	Demand      int64              `json:"demand"`
	Runs        int64              `json:"runs"`
	UnitsPerRun int64              `json:"unitsPerRun"`
	Produced    int64              `json:"produced"`
	Surplus     int64              `json:"surplus"`
	JobIDs      []string           `json:"jobIds"`
	MarketOnly  bool               `json:"marketOnly,omitempty"`
	ME          *int64             `json:"me,omitempty"`
	TE          *int64             `json:"te,omitempty"`
	Invention   *PlanInventionInfo `json:"invention,omitempty"`
}

// PlanModifier is the modifier set a job ran with.
type PlanModifier struct {
	ME          int64   `json:"me"`
	StructureE4 int64   `json:"structureE4"`
	RigE4       int64   `json:"rigE4"`
	SecurityE4  int64   `json:"securityE4"`
	RigTypeIDs  []int32 `json:"rigTypeIds"`
}

// PlanFee is the filler fee block of a padded job (M0 has no fees).
type PlanFee struct {
	EIV     int64 `json:"eiv"`
	Index   int64 `json:"index"`
	Bonuses int64 `json:"bonuses"`
	Tax     int64 `json:"tax"`
	SCC     int64 `json:"scc"`
	Alpha   int64 `json:"alpha"`
	Total   int64 `json:"total"`
}

// PlanPad is the filler schedule and fee block that gives a padded plan the
// size of the full shape.
type PlanPad struct {
	Fee           PlanFee `json:"fee"`
	CharacterID   int64   `json:"characterId"`
	EarliestStart int64   `json:"earliestStart"`
	PlannedStart  int64   `json:"plannedStart"`
	PlannedEnd    int64   `json:"plannedEnd"`
	Slack         int64   `json:"slack"`
}

// PlanJob is one industry job.
type PlanJob struct {
	ID              string       `json:"id"`
	TypeID          int32        `json:"typeId"`
	Activity        int8         `json:"activity"`
	BlueprintTypeID int32        `json:"blueprintTypeId"`
	Runs            int64        `json:"runs"`
	ME              int64        `json:"me"`
	TE              int64        `json:"te"`
	Inputs          []PlanQty    `json:"inputs"`
	Outputs         []PlanQty    `json:"outputs"`
	Modifier        PlanModifier `json:"modifier"`
	Seconds         int64        `json:"seconds"`
	DependsOn       []string     `json:"dependsOn"`
	Pad             *PlanPad     `json:"pad,omitempty"`
}

// PlanTotals are the job counts of the plan.
type PlanTotals struct {
	Jobs              int   `json:"jobs"`
	ManufacturingRuns int64 `json:"manufacturingRuns"`
	ReactionRuns      int64 `json:"reactionRuns"`
	SchematicCycles   int64 `json:"schematicCycles"`
	InventionAttempts int64 `json:"inventionAttempts"`
}

// PlanWarning is one warning; typeId and jobId are left out when unset.
type PlanWarning struct {
	Code   string `json:"code"`
	TypeID int32  `json:"typeId,omitempty"`
	JobID  string `json:"jobId,omitempty"`
	Detail string `json:"detail"`
}

// PlanRules names the rounding rules in use.
type PlanRules struct {
	Tie          string `json:"tie"`
	TimeRounding string `json:"timeRounding"`
	ThirtyDay    string `json:"thirtyDay"`
}

// PlanResult is the Plan JSON (engine section 6.3, cut to M0).
type PlanResult struct {
	EngineVersion string        `json:"engineVersion"`
	SDEBuild      string        `json:"sdeBuild"`
	PackSHA256    string        `json:"packSha256"`
	Rules         PlanRules     `json:"rules"`
	Targets       []Target      `json:"targets"`
	Nodes         []PlanNode    `json:"nodes"`
	Jobs          []PlanJob     `json:"jobs"`
	BuyList       []BuyItem     `json:"buyList"`
	Surplus       []PlanQty     `json:"surplus"`
	Totals        PlanTotals    `json:"totals"`
	Warnings      []PlanWarning `json:"warnings"`
}

const maxQuantity = 1_000_000_000_000

// maxJobsPerNode bounds the PlanJobs one node may produce. The goldens and
// real plans stay in the low thousands (a thirty-day cap on a short job is the
// widest case seen); 100000 leaves two orders of magnitude of headroom while
// keeping the plan in memory on a WASM or desktop host. Past it Plan refuses
// instead of building 10^10 jobs.
const maxJobsPerNode = 100_000

func badf(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrBadInput, fmt.Sprintf(format, a...))
}

func validate(in PlanInput) error {
	if len(in.Targets) == 0 {
		return badf("no targets")
	}
	for _, t := range in.Targets {
		if t.Quantity <= 0 || t.Quantity > maxQuantity {
			return badf("target %d quantity %d out of range", t.TypeID, t.Quantity)
		}
	}
	if in.PI != PIPlanned && in.PI != PIBought {
		return badf("pi policy %q is neither planned nor bought", in.PI)
	}
	if in.ME < 0 || in.ME > 10 {
		return badf("me %d out of range 0..10", in.ME)
	}
	if in.TE < 0 || in.TE > 20 {
		return badf("te %d out of range 0..20", in.TE)
	}
	lvl := func(name string, v int64) error {
		if v < 0 || v > 5 {
			return badf("%s %d out of range 0..5", name, v)
		}
		return nil
	}
	for _, c := range []struct {
		n string
		v int64
	}{{"industry", in.Skills.Industry}, {"advancedIndustry", in.Skills.AdvancedIndustry},
		{"reactions", in.Skills.Reactions}, {"science1", in.Invention.Science1},
		{"science2", in.Invention.Science2}, {"encryption", in.Invention.Encryption}} {
		if err := lvl(c.n, c.v); err != nil {
			return err
		}
	}
	return nil
}

type nkey struct {
	t int32
	k NodeKind
}

type warnKey struct {
	code   string
	typeID int32
	jobID  string
	detail string
}

type warnSet map[warnKey]PlanWarning

func (w warnSet) add(code string, typeID int32, jobID, detail string) {
	k := warnKey{code, typeID, jobID, detail}
	w[k] = PlanWarning{Code: code, TypeID: typeID, JobID: jobID, Detail: detail}
}

func (w warnSet) sorted() []PlanWarning {
	out := make([]PlanWarning, 0, len(w))
	for _, v := range w {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Code != b.Code {
			return a.Code < b.Code
		}
		if a.TypeID != b.TypeID {
			return a.TypeID < b.TypeID
		}
		if a.JobID != b.JobID {
			return a.JobID < b.JobID
		}
		return a.Detail < b.Detail
	})
	return out
}

func ceilDiv64(n, d int64) int64 {
	if d <= 0 {
		return 0
	}
	q := n / d
	if n%d != 0 {
		q++
	}
	return q
}

func mergeQty(in []PlanQty) []PlanQty {
	m := map[int32]int64{}
	for _, q := range in {
		m[q.TypeID] += q.Quantity
	}
	out := make([]PlanQty, 0, len(m))
	for t, n := range m {
		out = append(out, PlanQty{t, n})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TypeID < out[j].TypeID })
	return out
}

// Plan runs the demand pass over the recipe graph of the targets.
func Plan(d *Data, in PlanInput) (*PlanResult, error) {
	if err := validate(in); err != nil {
		return nil, err
	}
	// Merge duplicate targets, sorted by type id.
	tm := map[int32]int64{}
	for _, t := range in.Targets {
		tm[t.TypeID] += t.Quantity
	}
	targets := make([]Target, 0, len(tm))
	for id, q := range tm {
		if q > maxQuantity {
			return nil, badf("target %d quantity %d out of range", id, q)
		}
		targets = append(targets, Target{id, q})
	}
	sort.Slice(targets, func(i, j int) bool { return targets[i].TypeID < targets[j].TypeID })

	g, err := Expand(d, targets, ExpandOptions{PI: in.PI, Invention: in.Invention.Enabled})
	if err != nil {
		return nil, err
	}

	res := &PlanResult{
		EngineVersion: EngineVersion, SDEBuild: d.SDEBuild(), PackSHA256: d.SHA256(),
		Rules:   PlanRules{Tie: string(MaterialTie), TimeRounding: TimeRounding, ThirtyDay: ThirtyDayRule},
		Targets: targets,
		Nodes:   make([]PlanNode, 0, len(g.Nodes)),
		Jobs:    []PlanJob{}, BuyList: []BuyItem{}, Surplus: []PlanQty{},
	}
	warns := warnSet{}

	idx := map[nkey]int{}
	byType := map[int32]int{} // non-invention node by type id
	invByBP := map[int32]int{}
	for i, n := range g.Nodes {
		idx[nkey{n.TypeID, n.Kind}] = i
		if n.Kind == KindInvention {
			invByBP[n.TypeID] = i
		} else {
			byType[n.TypeID] = i
		}
	}
	demand := make([]int64, len(g.Nodes))
	for _, t := range targets {
		if i, ok := byType[t.TypeID]; ok {
			demand[i] += t.Quantity
		}
	}
	nodeJobs := make([][]string, len(g.Nodes))
	type depRec struct {
		job    int
		inputs []int32 // type ids of producing input nodes
		inv    int32   // invention node blueprint id, 0 when none
	}
	var deps []depRec

	rules := map[string]string{"material_tie": "round(x, 2) in the material rule uses " + string(MaterialTie)}
	if in.Invention.DecryptorTypeID != 0 {
		warns.add("decryptor_ignored", in.Invention.DecryptorTypeID, "", "M0 supports decryptor 0 only")
	}

	for i, gn := range g.Nodes {
		dem := demand[i]
		pn := PlanNode{TypeID: gn.TypeID, Kind: gn.Kind, Depth: gn.Depth, Demand: dem,
			JobIDs: []string{}, MarketOnly: gn.MarketOnly}
		switch gn.Kind {
		case KindLeaf:
			if dem > 0 {
				res.BuyList = append(res.BuyList, BuyItem{gn.TypeID, dem, gn.MarketOnly})
				if gn.MarketOnly {
					warns.add("market_only", gn.TypeID, "", "no SDE source; buy on the market")
				}
			}
		case KindManufacturing, KindReaction:
			p := gn.Producer
			runsTotal := ceilDiv64(dem, p.OutQty)
			act, fac := int8(1), in.Manufacturing
			me, te := in.ME, in.TE
			if gn.Kind == KindReaction {
				act, fac, me, te = 11, in.Reactions, 0, 0
			}
			invIdx, invented := -1, false
			if gn.Kind == KindManufacturing {
				if k, ok := invByBP[p.BlueprintID]; ok {
					invIdx, invented = k, true
					me, te = 2, 4
				}
			}
			terms := d.FacilityTerms(gn.TypeID, act, fac, me, te, in.Skills)
			for _, w := range terms.Warnings {
				warns.add(w, gn.TypeID, "", "from the facility terms")
			}
			if len(fac.RigTypeIDs) > 0 && len(terms.RigTypeIDs) == 0 {
				warns.add("no_rig", gn.TypeID, "", "no installed rig applies to this product")
			}
			cap := runsTotal
			if cap < 1 {
				cap = 1
			}
			if in.Split.MaxProductionLimit && p.MaxRuns > 0 && p.MaxRuns < cap {
				cap = p.MaxRuns
			}
			if in.Split.ThirtyDays {
				rules["thirty_day"] = "thirty-day run cap reads " + ThirtyDayRule
				if p.Time > 0 && JobSeconds(1, p.Time, terms.Time) > 0 {
					if tc := ThirtyDayCap(p.Time, terms.Time); tc < cap {
						cap = tc
					}
				} else {
					warns.add("thirty_day_unbounded", gn.TypeID, "", "zero time per run; no thirty-day cap applied")
				}
			}
			rules["time_rounding"] = "job seconds round " + TimeRounding
			if cap < 1 {
				cap = 1
			}
			if n := ceilDiv64(runsTotal, cap); n > maxJobsPerNode {
				return nil, badf("type %d would need %d jobs, limit %d", gn.TypeID, n, maxJobsPerNode)
			}
			mm := terms.Material
			pn.Runs, pn.UnitsPerRun = runsTotal, p.OutQty
			pn.Produced = runsTotal * p.OutQty
			pn.Surplus = pn.Produced - dem
			me64, te64 := me, te
			pn.ME, pn.TE = &me64, &te64
			left := runsTotal
			for ord := int64(1); left > 0; ord++ {
				jr := cap
				if left < jr {
					jr = left
				}
				left -= jr
				job := PlanJob{
					ID: fmt.Sprintf("%d:%d:%d", gn.TypeID, act, ord), TypeID: gn.TypeID, Activity: act,
					BlueprintTypeID: p.BlueprintID, Runs: jr, ME: me, TE: te,
					Outputs: []PlanQty{{gn.TypeID, jr * p.OutQty}},
					Modifier: PlanModifier{ME: mm.ME, StructureE4: mm.StructureE4, RigE4: mm.RigE4,
						SecurityE4: mm.SecurityE4, RigTypeIDs: append([]int32{}, terms.RigTypeIDs...)},
					Seconds: JobSeconds(jr, p.Time, terms.Time), DependsOn: []string{},
				}
				var ins []PlanQty
				for _, q := range p.Inputs {
					rq, ok := RequiredMaterialChecked(jr, q.N, mm)
					if !ok {
						return nil, badf("type %d input %d quantity leaves int64", gn.TypeID, q.Type)
					}
					ins = append(ins, PlanQty{q.Type, rq})
				}
				job.Inputs = mergeQty(ins)
				rec := depRec{job: len(res.Jobs)}
				for _, q := range job.Inputs {
					if err := demandAdd(demand, byType, q); err != nil {
						return nil, err
					}
					rec.inputs = append(rec.inputs, q.TypeID)
				}
				if invented {
					rec.inv = p.BlueprintID
				}
				deps = append(deps, rec)
				res.Jobs = append(res.Jobs, job)
				pn.JobIDs = append(pn.JobIDs, job.ID)
				if gn.Kind == KindReaction {
					res.Totals.ReactionRuns += jr
				} else {
					res.Totals.ManufacturingRuns += jr
				}
			}
			if invented {
				demand[invIdx] += runsTotal
			}
		case KindSchematic:
			p := gn.Producer
			cycles := ceilDiv64(dem, p.OutQty)
			pn.Runs, pn.UnitsPerRun = cycles, p.OutQty
			pn.Produced = cycles * p.OutQty
			pn.Surplus = pn.Produced - dem
			job := PlanJob{
				ID: fmt.Sprintf("%d:0:1", gn.TypeID), TypeID: gn.TypeID, Activity: 0,
				BlueprintTypeID: p.BlueprintID, Runs: cycles,
				Outputs:  []PlanQty{{gn.TypeID, pn.Produced}},
				Modifier: PlanModifier{StructureE4: 10000, SecurityE4: 10000, RigTypeIDs: []int32{}},
				Seconds:  cycles * p.Time, DependsOn: []string{},
			}
			var ins []PlanQty
			for _, q := range p.Inputs {
				ins = append(ins, PlanQty{q.Type, cycles * q.N})
			}
			job.Inputs = mergeQty(ins)
			rec := depRec{job: len(res.Jobs)}
			for _, q := range job.Inputs {
				if err := demandAdd(demand, byType, q); err != nil {
					return nil, err
				}
				rec.inputs = append(rec.inputs, q.TypeID)
			}
			deps = append(deps, rec)
			res.Jobs = append(res.Jobs, job)
			pn.JobIDs = append(pn.JobIDs, job.ID)
			res.Totals.SchematicCycles += cycles
		case KindInvention:
			p := gn.Producer
			copies := ceilDiv64(dem, p.OutQty)
			num, den := InventionProbability(p.ProbE4, in.Invention.Science1, in.Invention.Science2,
				in.Invention.Encryption, 10000)
			var attempts int64
			if num > 0 {
				attempts = Attempts(copies, num, den)
			} else {
				warns.add("invention_probability_zero", gn.TypeID, "", "success probability is zero; attempts left at 0")
			}
			warns.add("invention_stub", 0, "", "invention is a stub in M0: no decryptors, fixed ME 2 and TE 4")
			rules["invention_attempts"] = "invention attempts are ceil(copies/P) rounded once"
			pn.Runs, pn.UnitsPerRun = attempts, p.OutQty
			pn.Produced = copies * p.OutQty
			pn.Surplus = pn.Produced - dem
			pn.Invention = &PlanInventionInfo{ProbNum: num, ProbDen: den, Copies: copies, Attempts: attempts}
			job := PlanJob{
				ID: fmt.Sprintf("%d:8:1", gn.TypeID), TypeID: gn.TypeID, Activity: 8,
				BlueprintTypeID: p.BlueprintID, Runs: attempts,
				Outputs:  []PlanQty{{gn.TypeID, pn.Produced}},
				Modifier: PlanModifier{StructureE4: 10000, SecurityE4: 10000, RigTypeIDs: []int32{}},
				Seconds:  attempts * p.Time, DependsOn: []string{},
			}
			ins := []PlanQty{{p.BlueprintID, attempts}}
			for _, q := range p.Inputs {
				ins = append(ins, PlanQty{q.Type, attempts * q.N})
			}
			job.Inputs = mergeQty(ins)
			rec := depRec{job: len(res.Jobs)}
			for _, q := range job.Inputs {
				if err := demandAdd(demand, byType, q); err != nil {
					return nil, err
				}
				rec.inputs = append(rec.inputs, q.TypeID)
			}
			deps = append(deps, rec)
			res.Jobs = append(res.Jobs, job)
			pn.JobIDs = append(pn.JobIDs, job.ID)
			res.Totals.InventionAttempts += attempts
		}
		nodeJobs[i] = pn.JobIDs
		res.Nodes = append(res.Nodes, pn)
	}

	for _, r := range deps {
		set := map[string]bool{}
		for _, t := range r.inputs {
			if k, ok := byType[t]; ok {
				for _, id := range nodeJobs[k] {
					set[id] = true
				}
			}
		}
		if r.inv != 0 {
			for _, id := range nodeJobs[invByBP[r.inv]] {
				set[id] = true
			}
		}
		deps := make([]string, 0, len(set))
		for id := range set {
			deps = append(deps, id)
		}
		sort.Strings(deps)
		res.Jobs[r.job].DependsOn = deps
	}

	for _, n := range res.Nodes {
		if n.Surplus > 0 {
			res.Surplus = append(res.Surplus, PlanQty{n.TypeID, n.Surplus})
		}
	}
	sort.Slice(res.Surplus, func(i, j int) bool { return res.Surplus[i].TypeID < res.Surplus[j].TypeID })
	sort.Slice(res.BuyList, func(i, j int) bool { return res.BuyList[i].TypeID < res.BuyList[j].TypeID })
	res.Totals.Jobs = len(res.Jobs)

	if in.Pad {
		for i := range res.Jobs {
			res.Jobs[i].Pad = &PlanPad{
				Fee:         PlanFee{1234567890123, 1234567890123, 1234567890123, 1234567890123, 1234567890123, 1234567890123, 1234567890123},
				CharacterID: 1234567890, EarliestStart: 1234567890123, PlannedStart: 1234567890123,
				PlannedEnd: 1234567890123, Slack: 1234567890123,
			}
		}
	}

	rules["rig_applicability"] = "rig applicability follows EVE Ref's reading of the SDE target filters"
	names := make([]string, 0, len(rules))
	for n := range rules {
		names = append(names, n)
	}
	for _, n := range names {
		warns.add("rule_unverified", 0, "", n+": "+rules[n])
	}
	res.Warnings = warns.sorted()
	return res, nil
}

// demandAdd adds a job input to the demand of its non-invention node. Types
// outside the graph cannot occur: Expand gives every input a node.
// It refuses a sum that leaves int64.
func demandAdd(demand []int64, byType map[int32]int, q PlanQty) error {
	if k, ok := byType[q.TypeID]; ok {
		if demand[k] > math.MaxInt64-q.Quantity {
			return badf("demand for type %d leaves int64", q.TypeID)
		}
		demand[k] += q.Quantity
	}
	return nil
}

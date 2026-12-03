package industry

import "sort"

// EngineVersion is the M0 engine version in every PlanResult.
const EngineVersion = "0.0.0-m0"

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

// PlanBlueprint is the blueprint requirement of a copy node: the Tech I
// original that is copied. It is never bought. Source is "owned" when a
// blueprint snapshot lists it and "assumed" when none does; an assumed
// original costs nothing in the totals.
type PlanBlueprint struct {
	TypeID int32  `json:"typeId"`
	Source string `json:"source"`
	ME     int64  `json:"me"`
	TE     int64  `json:"te"`
}

// PlanNode is one type of the recipe graph with its demand.
type PlanNode struct {
	TypeID      int32    `json:"typeId"`
	Kind        NodeKind `json:"kind"`
	Depth       int      `json:"depth"`
	Demand      int64    `json:"demand"`
	Runs        int64    `json:"runs"`
	UnitsPerRun int64    `json:"unitsPerRun"`
	Produced    int64    `json:"produced"`
	Surplus     int64    `json:"surplus"`
	JobIDs      []string `json:"jobIds"`
	MarketOnly  bool     `json:"marketOnly,omitempty"`
	// Key is the node key a decision uses to build a leaf the plan bought:
	// "<typeId>:1" for a manufactured type, "<typeId>:0" for a planetary
	// product. Set only on such leaves.
	Key       *NodeKey           `json:"key,omitempty"`
	ME        *int64             `json:"me,omitempty"`
	TE        *int64             `json:"te,omitempty"`
	Invention *PlanInventionInfo `json:"invention,omitempty"`
	Blueprint *PlanBlueprint     `json:"blueprint,omitempty"`
	Research  *PlanResearchInfo  `json:"research,omitempty"`
}

// PlanResearchInfo is the research block of a research node: the activity (3
// TE, 4 ME) and the levels the job takes the blueprint from and to.
type PlanResearchInfo struct {
	Activity  int8  `json:"activity"`
	FromLevel int64 `json:"fromLevel"`
	ToLevel   int64 `json:"toLevel"`
}

// PlanSuggestion is research the plan does not apply. Kind "me_research": ME
// research of a blueprint that is manufactured in the plan, from the plan's ME
// to the top of the research table. Seconds is the research time with the
// plan's facility and skills; MaterialSaved is the material the plan's jobs
// would save at the top level. Source is "assumed" while no blueprint
// snapshot lists the original.
type PlanSuggestion struct {
	Kind            string    `json:"kind"`
	BlueprintTypeID int32     `json:"blueprintTypeId"`
	Activity        int8      `json:"activity"`
	Source          string    `json:"source"`
	FromLevel       int64     `json:"fromLevel"`
	ToLevel         int64     `json:"toLevel"`
	Seconds         int64     `json:"seconds"`
	MaterialSaved   []PlanQty `json:"materialSaved"`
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

// PlanJob is one industry job. The Outputs of an invention job are its
// maximum yield, runs x runs per copy, as if every attempt succeeded;
// PlanNode.Produced is the expectation.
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
	// AttemptsRule and ConfidenceE4 are set on invention jobs: "expected" or
	// "confidence", and the confidence (times 10000) for the latter.
	AttemptsRule string   `json:"attemptsRule,omitempty"`
	ConfidenceE4 int32    `json:"confidenceE4,omitempty"`
	Pad          *PlanPad `json:"pad,omitempty"`
}

// PlanTotals are the job counts of the plan. Incomplete is true when a
// blocking warning left part of the plan out (ruling 1): the totals count only
// what the plan carries out.
type PlanTotals struct {
	Jobs              int   `json:"jobs"`
	ManufacturingRuns int64 `json:"manufacturingRuns"`
	ReactionRuns      int64 `json:"reactionRuns"`
	SchematicCycles   int64 `json:"schematicCycles"`
	InventionAttempts int64 `json:"inventionAttempts"`
	Incomplete        bool  `json:"incomplete"`
}

// PlanWarning is one warning; typeId and jobId are left out when unset.
type PlanWarning struct {
	Code   string `json:"code"`
	TypeID int32  `json:"typeId,omitempty"`
	JobID  string `json:"jobId,omitempty"`
	Detail string `json:"detail"`
	// Severity is one of SeverityInfo, SeverityWarn and SeverityBlocking;
	// empty is a plain warning. A blocking warning stops the thing it names:
	// a node then has no jobs and pushes no demand, and the totals are
	// incomplete.
	Severity string `json:"severity,omitempty"`
}

// The severities of a PlanWarning.
const (
	SeverityInfo     = "info"
	SeverityWarn     = "warn"
	SeverityBlocking = "blocking"
)

// PlanRules names the rounding rules and the plausibility bounds in use.
// MaxJobsPerNode and MaxDemand are builder choices: past them a node gets a
// blocking job_limit or demand_implausible warning.
type PlanRules struct {
	Tie            string `json:"tie"`
	TimeRounding   string `json:"timeRounding"`
	ThirtyDay      string `json:"thirtyDay"`
	MaxJobsPerNode int64  `json:"maxJobsPerNode"`
	MaxDemand      int64  `json:"maxDemand"`
}

// Rules is the PlanRules every plan of this engine runs with.
func Rules() PlanRules {
	return PlanRules{Tie: string(RuleTie), TimeRounding: RuleTimeRounding, ThirtyDay: RuleThirtyDay,
		MaxJobsPerNode: maxJobsPerNode, MaxDemand: maxDemand}
}

// PlanResult is the Plan JSON (engine section 6.3, cut to M0).
type PlanResult struct {
	EngineVersion string           `json:"engineVersion"`
	SDEBuild      string           `json:"sdeBuild"`
	PackSHA256    string           `json:"packSha256"`
	Rules         PlanRules        `json:"rules"`
	Targets       []Target         `json:"targets"`
	Nodes         []PlanNode       `json:"nodes"`
	Jobs          []PlanJob        `json:"jobs"`
	BuyList       []BuyItem        `json:"buyList"`
	Surplus       []PlanQty        `json:"surplus"`
	Totals        PlanTotals       `json:"totals"`
	Warnings      []PlanWarning    `json:"warnings"`
	Suggestions   []PlanSuggestion `json:"suggestions,omitempty"`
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

// addBlocking adds a warning that stops the request it names.
func (w warnSet) addBlocking(code string, typeID int32, jobID, detail string) {
	k := warnKey{code, typeID, jobID, detail}
	w[k] = PlanWarning{Code: code, TypeID: typeID, JobID: jobID, Detail: detail, Severity: SeverityBlocking}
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

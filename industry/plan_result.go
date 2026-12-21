package industry

import (
	"sort"
)

// EngineVersion is the engine version in every PlanResult and in Info. The
// API it names is frozen (doc.go): removing or renaming a frozen name bumps
// the major; a new field, op or warning code bumps the minor.
const EngineVersion = "2.6.1"

// PlanQty is a type id with a quantity.
type PlanQty struct {
	TypeID   int32 `json:"typeId"`
	Quantity int64 `json:"quantity"`
}

// BuyItem is one buy-list line. Cost is what buying Quantity costs at the
// snapshot's prices (hundredths of ISK, see pricedCost); it is left out when
// the plan has no prices or the type has none (price_missing).
type BuyItem struct {
	TypeID     int32  `json:"typeId"`
	Quantity   int64  `json:"quantity"`
	MarketOnly bool   `json:"marketOnly,omitempty"`
	Cost       *int64 `json:"cost,omitempty"`
}

// PlanInventionInfo is the invention block of an invention node.
type PlanInventionInfo struct {
	ProbNum  int64 `json:"probNum"`
	ProbDen  int64 `json:"probDen"`
	Copies   int64 `json:"copies"`
	Attempts int64 `json:"attempts"`
}

// PlanBlueprint is the blueprint a node uses. On a copy node it is the Tech I
// original that is copied, "owned" when a blueprint snapshot lists it at a
// stock place and "assumed" when none does; an assumed original costs nothing
// in the totals. On a manufacturing node it is set only when an owned
// blueprint makes runs ("owned", with the ME and TE of the first job): a node
// that stock or WIP meets in full makes no runs and has none, even when the
// user owns its blueprint. It is never bought.
type PlanBlueprint struct {
	TypeID int32  `json:"typeId"`
	Source string `json:"source"`
	ME     int64  `json:"me"`
	TE     int64  `json:"te"`
}

// PlanNode is one type of the recipe graph with its demand. Stock and WIP are
// the parts of the demand the user's stock and the project's work in progress
// meet (spec 10.3); the node builds or buys the rest.
type PlanNode struct {
	// Key is the node's identity, "<typeId>:<activity>", always set and unique
	// in the plan. A research node uses its blueprint type and 3 or 4; a bought
	// leaf uses activity 0. Activity repeats the activity of the key.
	Key      NodeKey `json:"key"`
	Activity int8    `json:"activity"`
	TypeID   int32   `json:"typeId"`
	// Name, GroupID and CategoryID come from the pack's type row of TypeID
	// (what Search returns); empty and 0 for a type the pack does not list.
	Name       string   `json:"name"`
	GroupID    int32    `json:"groupId"`
	CategoryID int32    `json:"categoryId"`
	Kind       NodeKind `json:"kind"`
	// Stage is the node's C8 stage (stageNames); "" when it has none
	// (new in 2.2.0). The engine is the only source of stages (stageOf).
	Stage  string `json:"stage,omitempty"`
	Depth  int    `json:"depth"`
	Demand int64  `json:"demand"`
	Stock  int64  `json:"stock,omitempty"`
	WIP    int64  `json:"wip,omitempty"`
	Runs   int64  `json:"runs"`
	// Bought is the units of a built node the plan buys under a split
	// (NodeDecision.BuyQuantity, new in 2.4.0); 0 and omitted otherwise.
	Bought      int64    `json:"bought,omitempty"`
	UnitsPerRun int64    `json:"unitsPerRun"`
	Produced    int64    `json:"produced"`
	Surplus     int64    `json:"surplus"`
	JobIDs      []string `json:"jobIds"`
	MarketOnly  bool     `json:"marketOnly,omitempty"`
	// RebuildKey is the node key a decision uses to build a leaf the plan
	// bought: "<typeId>:1" for a manufactured type, "<typeId>:0" for a
	// planetary product. Set only on such leaves.
	RebuildKey *NodeKey `json:"rebuildKey,omitempty"`
	// ME and TE are the levels of the first job's blueprint. When stock covers
	// all demand (no runs, Blueprint nil) they still show the owned original's levels.
	ME        *int64             `json:"me,omitempty"`
	TE        *int64             `json:"te,omitempty"`
	Invention *PlanInventionInfo `json:"invention,omitempty"`
	Blueprint *PlanBlueprint     `json:"blueprint,omitempty"`
	Research  *PlanResearchInfo  `json:"research,omitempty"`
	// BuildCost is what building the node costs, in hundredths of ISK: the
	// fees of its jobs plus each input at the cost its producer node chose
	// (its BuildCost when built, its BuyCost when bought), times the share of
	// that node's demand this node takes, rounded half up. Nil for a node that
	// is bought or blocked, or when a fee or price it needs is missing.
	BuildCost *int64 `json:"buildCost,omitempty"`
	// BuyCost is what buying the node's net need (demand less stock and WIP)
	// costs on the market ladder, in hundredths of ISK. Nil without a price, and
	// for invention, copy, research and blocked nodes.
	BuyCost *int64 `json:"buyCost,omitempty"`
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
// would save at the top level. Source is "owned", from the original's ME,
// when a blueprint snapshot lists the original at a stock place, else
// "assumed" from the plan's ME. A blueprint owned only as copies gets no
// suggestion: a copy cannot be researched.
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

// PlanRigTerm is one rig a job's block lists: its type id and its own bonus
// for the block's kind (percent times 1e4, so -20000 is -2 %, before the
// security multiplier).
type PlanRigTerm struct {
	TypeID  int32 `json:"typeId"`
	BonusE4 int64 `json:"bonusE4"`
}

// PlanMaterialTerms is the material side of the terms a job ran with. Every
// job carries one (me 0 for a job with no material bonus). SecurityE4 is the
// security multiplier the rigs share (10000 with no rig, or when they
// differ). RigFactorsE10 are the factors the engine applied, after the
// overlap mode (RigOverlap), each 1e10 + bonus x security.
type PlanMaterialTerms struct {
	ME            int64         `json:"me"`
	StructureE4   int64         `json:"structureE4"`
	SecurityE4    int64         `json:"securityE4"`
	Rigs          []PlanRigTerm `json:"rigs"`
	RigOverlap    string        `json:"rigOverlap"`
	RigFactorsE10 []int64       `json:"rigFactorsE10"`
}

// PlanTimeTerms is the time side of the terms a job ran with. Every job
// carries one. SkillsE4 are the skill factors of the job's time.
type PlanTimeTerms struct {
	TE            int64         `json:"te"`
	SkillsE4      []int64       `json:"skillsE4"`
	StructureE4   int64         `json:"structureE4"`
	SecurityE4    int64         `json:"securityE4"`
	Rigs          []PlanRigTerm `json:"rigs"`
	RigOverlap    string        `json:"rigOverlap"`
	RigFactorsE10 []int64       `json:"rigFactorsE10"`
}

// planRigs is rs.Rigs as a non-nil slice (the wire shows [] for no rig).
func planRigs(rs RigSet) []PlanRigTerm {
	return append([]PlanRigTerm{}, rs.Rigs...)
}

// nonNil64 is v as a non-nil copy.
func nonNil64(v []int64) []int64 { return append([]int64{}, v...) }

// MaterialBlock is the job's wire material block for these terms.
func (t Terms) MaterialBlock() PlanMaterialTerms {
	return PlanMaterialTerms{ME: t.Material.ME, StructureE4: t.Material.StructureE4,
		SecurityE4: t.MaterialRigs.SecurityE4, Rigs: planRigs(t.MaterialRigs),
		RigOverlap: string(t.Overlap), RigFactorsE10: nonNil64(t.Material.RigFactorsE10)}
}

// TimeBlock is the job's wire time block for these terms.
func (t Terms) TimeBlock() PlanTimeTerms {
	return PlanTimeTerms{TE: t.Time.TE, SkillsE4: nonNil64(t.Time.SkillsE4), StructureE4: t.Time.StructureE4,
		SecurityE4: t.TimeRigs.SecurityE4, Rigs: planRigs(t.TimeRigs),
		RigOverlap: string(t.Overlap), RigFactorsE10: nonNil64(t.Time.RigFactorsE10)}
}

// Need is one prefix dependency of a job: it waits for the first Through+1
// jobs of the producer node Node, not for all of them. Node is the node key
// text "<typeId>:<activity>" (the job id without its ordinal). Through is the
// index, in the node's job list (PlanNode.JobIDs, job order), of the last
// producer job the job needs.
//
// The output of a producer node is allocated to its consumers in job order,
// after stock: job k of a consumer takes the next slice of the cumulative
// output, so Through is the smallest producer job index whose cumulative
// output covers the consumer's cumulative need up to and including this job
// (less the stock). A job whose need stock covers has no entry for that node.
// A producer whose whole output falls short gives its last job. A consumer of
// an invention node is the exception: invention succeeds only by chance and
// the node is sized to all its attempts, so the consumer always gets the last
// invention job of the node, never an allocation by maximum yield.
//
// Stock and invention: the stock is the netted stock and WIP of the type (the
// part that meets the plan's own consumers). A Tech II job that runs on an
// owned copy has no invention entry; only jobs on invented runs wait for the
// last invention job. When stock meets the whole Tech II demand there is no
// job, so no invention and no entry; when it meets part of it, the remaining
// jobs keep their entries. A consumer whose need the stock covers has no entry
// for the producer, whatever the producer's kind. The earliest start of a job
// is the latest finish over producer jobs 0..Through of all its Needs (a game
// job starts only when all its inputs are in the hangar), and no earlier than
// the ReadyAt of the WIP units it takes (delivered units have none). Entries
// are ordered numerically by type id, then activity (not by string order).
type Need struct {
	Node    string `json:"node"`
	Through int    `json:"through"`
}

// PlanJob is one industry job. The Outputs of an invention job are its
// maximum yield, runs x runs per copy, as if every attempt succeeded;
// PlanNode.Produced is the expectation.
type PlanJob struct {
	ID              string            `json:"id"`
	TypeID          int32             `json:"typeId"`
	Activity        int8              `json:"activity"`
	BlueprintTypeID int32             `json:"blueprintTypeId"`
	Runs            int64             `json:"runs"`
	ME              int64             `json:"me"`
	TE              int64             `json:"te"`
	Inputs          []PlanQty         `json:"inputs"`
	Outputs         []PlanQty         `json:"outputs"`
	Material        PlanMaterialTerms `json:"material"`
	Time            PlanTimeTerms     `json:"time"`
	Seconds         int64             `json:"seconds"`
	// Facility is the id of the facility profile the job runs at (see
	// PlanInput.Assign): "manufacturing", "reactions" or a key of
	// PlanInput.Facilities. It is set on every job but the planetary (PI,
	// activity 0) ones, which run at no facility and carry "".
	Facility string `json:"facility"`
	// CharacterID and Member are the job's character and member (D1): a pin
	// on its id, node or stage, else its assignment unit; both are left out
	// with neither.
	CharacterID int64  `json:"characterId,omitempty"`
	Member      string `json:"member,omitempty"`
	// Needs are the prefix dependencies of the job: one entry per producer
	// node it takes input from (and one for its own copy, for an invention
	// job). Always present, empty when the job waits for nothing.
	Needs []Need `json:"needs"`
	// Start and End are the schedule (plan_schedule.go, plan_slots.go), in
	// seconds from the plan's start: Start is the latest end of the producer
	// jobs in Needs, of the ReadyAt of the WIP units the job takes, of its
	// pin's startAfter and, for a job with a character, of the earliest free
	// slot of its pool (0 with none); End is Start plus Seconds. With no
	// character and no pin the slots are unlimited.
	Start int64 `json:"start"`
	End   int64 `json:"end"`
	// AttemptsRule and ConfidenceE4 are set on invention jobs: "expected" or
	// "confidence", and the confidence (times 10000) for the latter.
	AttemptsRule string `json:"attemptsRule,omitempty"`
	ConfidenceE4 int32  `json:"confidenceE4,omitempty"`
	// Fee is the job installation fee (plan_cost.go); set only when the
	// snapshot carries adjusted prices or indices (or the input is alpha)
	// and every part of the fee is known.
	Fee *PlanJobFee `json:"fee,omitempty"`
}

// PlanJobFee is the installation fee of one job and its parts:
// Total = HalfUp(EIV x (Index x StructureCost x RigCost + Tax + SCC + Alpha)),
// with the rates times 10000 and the ISK amounts in hundredths. EIV is the
// estimated item value of the job's runs (base input quantities at adjusted
// prices, no ME; for a research job that value times the level term
// (T(to) - T(from)) / T(1) of its request); StructureCost and RigCost are the structure and rig cost
// multipliers (10000 is none).
type PlanJobFee struct {
	EIV           int64 `json:"eiv"`
	Index         int64 `json:"index"`
	StructureCost int64 `json:"structureCost"`
	RigCost       int64 `json:"rigCost"`
	Tax           int64 `json:"tax"`
	SCC           int64 `json:"scc"`
	Alpha         int64 `json:"alpha"`
	Total         int64 `json:"total"`
}

// PlanCost is the money of a plan (hundredths of ISK): Buy is the priced
// buy list, Fees the job fees, Total their sum. PerUnit is Total over the
// quantity of the only target, rounded half up; it is left out for a plan of
// several targets, whose shared parts have no fair split.
type PlanCost struct {
	Buy     int64          `json:"buy"`
	Fees    int64          `json:"fees"`
	Total   int64          `json:"total"`
	PerUnit []PlanUnitCost `json:"perUnit,omitempty"`
}

// PlanUnitCost is the cost of one unit of a target.
type PlanUnitCost struct {
	TypeID   int32 `json:"typeId"`
	Quantity int64 `json:"quantity"`
	Cost     int64 `json:"cost"`
}

// PlanTotals are the job counts of the plan. Incomplete is true exactly when a
// blocking warning left part of the plan out (ruling 1): every blocking code
// sets it and no other code does, so the totals count only what the plan
// carries out. A test enforces the rule in both directions.
type PlanTotals struct {
	Jobs              int   `json:"jobs"`
	ManufacturingRuns int64 `json:"manufacturingRuns"`
	ReactionRuns      int64 `json:"reactionRuns"`
	SchematicCycles   int64 `json:"schematicCycles"`
	InventionAttempts int64 `json:"inventionAttempts"`
	Incomplete        bool  `json:"incomplete"`
	// Cost is set when the plan priced anything (see PlanCost); it counts
	// only the parts whose price or fee is known.
	Cost *PlanCost `json:"cost,omitempty"`
}

// PlanWarning is one warning; typeId and jobId are left out when unset.
type PlanWarning struct {
	Code   string `json:"code"`
	TypeID int32  `json:"typeId,omitempty"`
	JobID  string `json:"jobId,omitempty"`
	// Node is the node ("<typeId>:<activity>") a warning is about, set
	// whenever it is about a node of the plan.
	Node   string `json:"node,omitempty"`
	Detail string `json:"detail"`
	// Severity is one of SeverityInfo, SeverityWarn and SeverityBlocking, set
	// by the code (warningSeverity) and always on the wire. Every blocking
	// warning sets Totals.Incomplete. Most also stop the thing they name (a node
	// then has no jobs and pushes no demand, a research request no job; a
	// placement block, that is reaction_highsec, supercap_requires_sotiyo,
	// capital_requires_35881, facility_activity_unsupported and
	// service_missing on a manufacturing or reaction node, has no job but
	// keeps the demand of its inputs, counted with the terms of the place that
	// cannot build it); five
	// keep the jobs in place and only mark what is missing: price_missing,
	// adjusted_price_missing, fee_incomplete and index_missing (a cost or fee
	// left out of the totals) and invention_probability_zero (the node plans
	// and buys, but the plan cannot succeed).
	Severity string `json:"severity"`
	// Action is what the caller should do about the warning, set only by
	// Track ("replan" on replan_suggested); Plan never sets it.
	Action string `json:"action,omitempty"`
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

// PlanResult is the Plan JSON (engine section 6.3; frozen names in doc.go).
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
	HaulList      []HaulItem       `json:"haulList"`
	Totals        PlanTotals       `json:"totals"`
	Warnings      []PlanWarning    `json:"warnings"`
	Suggestions   []PlanSuggestion `json:"suggestions,omitempty"`
	// Makespan is the end of the last job, or the latest ReadyAt of the WIP
	// units the plan takes when that is later (units that meet a target
	// directly, with no job waiting for them, still count; delivered units
	// have no ReadyAt). CriticalPath is the job ids of the chain that ends at
	// the last job, first job first (plan_schedule.go for the tie rule); it is
	// empty with no job, even when WIP sets the makespan. SlotLoad is the
	// step function of running jobs per slot family ("manufacturing",
	// "science", "reactions") and SlotPeak its maximum; a family with no
	// running job is absent. All four are always on the wire.
	Makespan     int64                  `json:"makespan"`
	CriticalPath []string               `json:"criticalPath"`
	SlotLoad     map[string][]SlotPoint `json:"slotLoad"`
	SlotPeak     map[string]int64       `json:"slotPeak"`
	// CoveredJobs are the jobs of the WIP snapshot the plan takes at least
	// one unit from (C10), sorted by type, activity and ordinal. An entry
	// that gives none (nothing made yet, or surplus to the plan) is not
	// listed, nor is invention, copy or research WIP; all of them still move
	// the ordinals of the new jobs. Absent with none.
	CoveredJobs []PlanCoveredJob `json:"coveredJobs,omitempty"`
	// StockTaken is the stock the plan takes, per listed place and type
	// (keep and inner demand; delivered WIP units are WIP, not claims),
	// sorted by place and type id. Planning again with Stock set to it and
	// WIP set to Carried (each key as {done: units}, nothing delivered) gives
	// the same jobs: the two are the basis of a Track revision. Planning
	// again with the original WIP is not that property, and a WIP built from
	// CoveredJobs loses the ordinals of the keys it omits. Absent with none.
	StockTaken []StockClaim `json:"stockTaken,omitempty"`
	// Carried maps every key of snapshots.wip to the units the plan takes
	// from it, 0 for a key that gives none (nothing made, surplus, or
	// invention, copy or research WIP), so a basis built from it keeps the
	// ordinals of the new jobs. Absent with no WIP.
	Carried map[string]int64 `json:"carried,omitempty"`
	// Frozen is the decisions the plan took (attempts, run caps, the owned
	// blueprints and copy runs its nodes use), present only when
	// PlanInput.Frozen is set; with the claims and Carried it is the basis of
	// a Track revision (PlanFrozen).
	Frozen *PlanFrozen `json:"frozen,omitempty"`
}

// PlanCoveredJob is one job of the WIP snapshot that the plan counts on: the
// job keeps its id across re-plans, and the new jobs of its type and activity
// take the ordinals after the highest one in the snapshot. Units are the
// units the plan takes from it, at most its Done (keep, inner demand and build
// take the delivered units of all entries first, then the rest, each in key
// text order), ReadyAt the seconds from the plan's start when its undelivered
// units are there and Place where they are. BoughtLeaf marks a job whose type
// the plan now buys: its units still lower the buy.
// A covered job has no fee, inputs or runs and is not counted in Totals.
type PlanCoveredJob struct {
	ID         string `json:"id"`
	TypeID     int32  `json:"typeId"`
	Activity   int8   `json:"activity"`
	Units      int64  `json:"units"`
	ReadyAt    int64  `json:"readyAt,omitempty"`
	Place      int64  `json:"place,omitempty"`
	BoughtLeaf bool   `json:"boughtLeaf,omitempty"`
}

type warnKey struct {
	code   string
	typeID int32
	jobID  string
	node   string
	detail string
}

type warnSet map[warnKey]PlanWarning

// add records a warning. Its severity is the registered severity of its code
// (warningSeverity), never a choice of the call site; an unregistered code is a
// programming error and panics (a test scans the source for every code).
func (w warnSet) add(code string, typeID int32, jobID, detail string) {
	sev, ok := warningSeverity[code]
	if !ok {
		panic("industry: warning code " + code + " has no severity in warningSeverity")
	}
	k := warnKey{code, typeID, jobID, "", detail}
	w[k] = PlanWarning{Code: code, TypeID: typeID, JobID: jobID, Detail: detail, Severity: sev}
}

// addNode records a warning about a node: add, with the node on the warning
// and in the key, so two nodes of one type (a copy and an invention node of
// one blueprint) do not merge.
func (w warnSet) addNode(code string, typeID int32, node NodeKey, jobID, detail string) {
	sev, ok := warningSeverity[code]
	if !ok {
		panic("industry: warning code " + code + " has no severity in warningSeverity")
	}
	n := nodeText(node)
	k := warnKey{code, typeID, jobID, n, detail}
	w[k] = PlanWarning{Code: code, TypeID: typeID, JobID: jobID, Node: n, Detail: detail, Severity: sev}
}

// nodeText is the text form of a node key.
func nodeText(k NodeKey) string {
	b, _ := k.MarshalText()
	return string(b)
}

// warningSeverity is the severity of every warning code: a property of the
// code, part of the wire contract (frozen from 1.0.0, kept at 2.0.0; a new code is additive). A
// blocking code always leaves the totals incomplete. It stops the thing it
// names (a node has no jobs, a research request no job; a placement block
// keeps the demand of its node's inputs), except five that
// keep the jobs in place: price_missing, adjusted_price_missing,
// fee_incomplete, index_missing and invention_probability_zero
// (rig_factor_nonpositive on cost rigs, too, stops only the fee). Codes the engine does not emit yet are
// registered ahead.
var warningSeverity = map[string]string{
	// blocking
	"job_limit":              SeverityBlocking,
	"int64_overflow":         SeverityBlocking,
	"demand_implausible":     SeverityBlocking,
	"recipe_cycle":           SeverityBlocking,
	"research_invalid":       SeverityBlocking,
	"research_overflow":      SeverityBlocking,
	"confidence_unreachable": SeverityBlocking,
	// zero success probability: the T2 node still plans and buys, so the plan
	// is not buildable.
	"invention_probability_zero": SeverityBlocking,
	// a price the plan needs is missing: the item or fee is left out of the
	// cost totals, which are then incomplete.
	"price_missing": SeverityBlocking,
	// the adjusted price of a job input is missing: no EIV, so no fee for the
	// jobs that use it (the market price is price_missing).
	"adjusted_price_missing": SeverityBlocking,
	// the cost index of a job's system and activity is missing: no fee.
	"index_missing": SeverityBlocking,
	// a fee constant or the recipe a fee is based on is missing: no fee.
	"fee_incomplete": SeverityBlocking,
	// the validate pass (plan_validate.go): the placement the plan was asked
	// for cannot build the product, so the node has no job.
	"facility_activity_unsupported": SeverityBlocking,
	"supercap_requires_sotiyo":      SeverityBlocking,
	"capital_requires_35881":        SeverityBlocking,
	"reaction_highsec":              SeverityBlocking,
	// the facility lists its service modules (Facility.Services) and lacks
	// the one the job needs: the game refuses the job, so the node has none.
	"service_missing": SeverityBlocking,
	// the rigs of one kind give a material or time factor at or below zero
	// under rigOverlap (spec C9): the node, or the research request, has no
	// job. On the cost rigs of a job it stops that job's fee only, like
	// fee_incomplete.
	"rig_factor_nonpositive": SeverityBlocking,
	// info
	"structure_unknown": SeverityInfo,
	"slots_short":       SeverityInfo,
	// a manufacturing node whose blueprint has required skills with attribute
	// 1982 and Skills.Levels holds none of them: its time skips that term.
	"time_skills_unset": SeverityInfo,
	// a pin names another character than the assignment unit of the same
	// job; the pin wins (D1).
	"pin_overrides_assignment": SeverityInfo,
	// warn
	"input_not_used":         SeverityWarn,
	"rule_unverified":        SeverityWarn,
	"no_rig":                 SeverityWarn,
	"product_pick_default":   SeverityWarn,
	"copy_recipe_missing":    SeverityWarn,
	"blueprint_assumed":      SeverityWarn,
	"blueprint_runs_short":   SeverityWarn,
	"thirty_day_unbounded":   SeverityWarn,
	"market_only":            SeverityWarn,
	"rig_disallowed_highsec": SeverityWarn,
	"rig_overlap":            SeverityWarn,
	"rig_unknown":            SeverityWarn,
	"rig_size_mismatch":      SeverityWarn,
	"rig_unmodelled":         SeverityWarn,
	// rigs on a facility with no structure (an NPC station): none installed.
	"rig_no_structure":      SeverityWarn,
	"implant_unknown":       SeverityWarn,
	"implant_slot_conflict": SeverityWarn,
	"product_type_unknown":  SeverityWarn,
	"security_unknown":      SeverityWarn,
	// two jobs of a feed run at different facility profiles and one profile
	// has no place (Facility.PlaceID 0): the haul between them is not listed.
	"facility_place_unknown": SeverityWarn,
	// a supercapital in a Sotiyo whose sovereignty upgrade the user has not
	// confirmed (Facility.SovUpgradeConfirmed): the engine cannot know it.
	"sov_upgrade_unconfirmed": SeverityWarn,
	// an installed rig has activity rows but its filters exclude the product.
	"rig_filter_excludes": SeverityWarn,
	"price_top_of_book":   SeverityWarn,
	"price_depth_short":   SeverityWarn,
	"price_rest_used":     SeverityInfo,
	"fee_rule_unverified": SeverityWarn,
	"tax_capped":          SeverityWarn,
	"cheapest_unstable":   SeverityWarn,
	// a Track call with snapshots.wip set: Track reads the basis's carried
	// units and the live job rows, never the snapshot's WIP.
	"track_wip_ignored": SeverityWarn,
	// a Track revision with no basis (written before engine 2.1.0): the
	// basis plan falls back to the live stock and the linked jobs.
	"basis_missing": SeverityWarn,
	// a basis claim at a place outside the input's stockPlaces: the basis
	// plan does not read it.
	"claims_not_ticked": SeverityWarn,
	// a basis claim above what the basis plan takes at its place and type
	// (a type the plan does not need takes nothing).
	"claim_beyond_demand": SeverityWarn,
	// a Track fact the fold could not apply (plan 3.1): a correction whose
	// ref names no earlier fact, a job key outside the basis list, a step
	// outside the buy and haul lists, or a fact naming nothing it can mark.
	// The detail is the fact's index in the (at, id) order, never its id.
	"fact_ignored": SeverityWarn,
	// A correction names a fact the basis already took in; it changes nothing
	// here (since 2.5.0).
	"fact_correction_taken": SeverityWarn,
	// an ESI job row whose activity id ActivityFromESI does not know: the row
	// is never matched. The detail is "job <jobId>".
	"job_activity_unknown": SeverityInfo,
	// a job linked by a fact whose ESI row the sync no longer lists (ESI
	// drops a finished job after a while): the job stays running until a
	// delivered_seen or a skip fact decides it. The detail is "job <jobId>".
	"linked_job_missing": SeverityWarn,
	// a linked job whose ESI row runs other than the plan's job (plan 3.4):
	// the netting scales its inputs (per run, rounded up) and outputs (per
	// run, rounded down) to the row's runs. The detail is
	// "row <runs> runs, plan <runs>".
	"job_runs_differ": SeverityInfo,
	// a Track call whose drift plan (live stock, own WIP, no default
	// decisions) differs from the basis in the open runs of a node (plan 3.5):
	// the action is a replan. Track only reports it; one warning per call.
	"replan_suggested": SeverityWarn,
	// a node whose drift Track does not report because the drift plan cannot
	// see all of it: an open ask, an unmatched running row, or a linked
	// research, copy or invention job. The detail is the reason.
	"drift_deferred": SeverityInfo,
	// an unmatched running row (insideJobs, plan 3.4) whose blueprint, or
	// whose recipe for the row's activity, is not in the pack: it is listed
	// with empty inputs. The detail is "job <ESI job id>". A row with no runs
	// is warned too ("job <id> has no runs"): its inputs are those of 0 runs.
	"estimate_inputs": SeverityInfo,
	// assignmentUnit holds more than maxAssignmentUnits entries (the map is
	// ignored) or an entry with a negative characterId (the entry is
	// ignored). The detail names the entry's index in sorted key order.
	"assignment_invalid": SeverityWarn,
	// an assignmentUnit key that is neither a node key of the plan nor a
	// stage name; the detail names its index and kind, never the key.
	"assignment_key_unknown": SeverityWarn,
	// assistPins does not decode as a pin list, or breaks a cap: every pin
	// is dropped (D7).
	"assist_pins_invalid": SeverityWarn,
	// a pin target that names no job, node or stage of the plan; the pin is
	// skipped. The detail names its index and kind.
	"pin_target_unknown": SeverityWarn,
	// a later pin with the target of an earlier one; the first wins.
	"pin_duplicate": SeverityWarn,
	// a node's character has no snapshots.skills entry: its jobs are timed
	// with input.skills (D4).
	"skills_unknown": SeverityInfo,
	// a node's character has a snapshots.skills entry with a level or named
	// field outside 0..5, more than maxSnapSkillLevels levels, more than
	// maxImplants implants or an id <= 0: its jobs are timed with
	// input.skills.
	"skills_invalid": SeverityWarn,
	// a job pin names another character than the job's node: the job keeps
	// the node's time (one time per node, Q7).
	"pin_skills_differ": SeverityInfo,
	// a node's character is below a level its activity requires
	// (ReqSkills, option A). The detail lists the skill ids. Not raised when
	// the pack has no ReqSkills (D13).
	"assignment_skills_missing": SeverityInfo,
	// a character with jobs has no snapshots.slots entry: its jobs of the
	// family share 1 slot (D5). Raised once per pool, on its first job.
	"slots_unknown": SeverityInfo,
	// snapshots.busyUntil lists more busy slots of a family than the
	// character has; the latest ones are used.
	"slots_busy_invalid": SeverityWarn,
	// a character with jobs has 0 slots of their family: its jobs run outside
	// any slot pool.
	"assignment_no_slots": SeverityWarn,
	// a pinned job's inputs are ready after its startAfter: the job starts
	// with its inputs (a pin never overrides a dependency, D8).
	"pin_dependency_conflict": SeverityWarn,
	// a pinned job starts later than its inputs and its startAfter because
	// its character's pool of the family was full.
	"pin_slot_conflict": SeverityWarn,
	// Assist (assist.go): the per-unit trials ran past assistBudget job
	// placements; the remaining units went to their lowest-id capable character.
	"assist_budget_exhausted": SeverityInfo,
	// Assist: the pack has no ReqSkills, so the skill check is skipped.
	"assist_req_skills_unavailable": SeverityWarn,
	// Assist: the proposals make a job with a startAfter pin of the input
	// start later than its inputs and its startAfter, where Plan(input) did
	// not; accepting them raises pin_slot_conflict on it. The detail gives
	// the delay in seconds.
	"assist_pin_delayed": SeverityWarn,
	// Assist: the pin proposals along the critical path would pass the pin
	// cap of the accepted input (maxAssistPins); the rest are dropped. The
	// detail gives the cap and the count dropped.
	"assist_pins_capped": SeverityInfo,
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
		if a.Node != b.Node {
			return a.Node < b.Node
		}
		return a.Detail < b.Detail
	})
	return out
}

// jobNode is the node a job belongs to: its type and activity.
func jobNode(j PlanJob) NodeKey { return NodeKey{j.TypeID, ActivityID(j.Activity)} }

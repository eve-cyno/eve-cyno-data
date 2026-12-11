package industry

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
)

// ErrBadInput marks a rejected PlanInput; Task 6 maps it to bad_request.
var ErrBadInput = errors.New("bad input")

// SplitPolicy says how a node's runs are cut into jobs. MaxRuns is a run cap
// per job. Jobs N sets a run cap of ceil(node runs/N) on the runs of the whole
// node; it does not promise N jobs: copy boundaries (owned copies, or invented
// copies cut into one chunk per copy so no job spans two copies) can add jobs
// beyond N. 0 sets neither. The caps apply in this order, and each only tightens
// the ones before it: the runs of an invented copy, then MaxRuns and Jobs, then
// the thirty-day cap, then the blueprint's maxProductionLimit. A policy in
// PlanInput.Splits replaces the plan-wide one for its node; a key that names no
// manufacturing or reaction node of the plan gets input_not_used.
type SplitPolicy struct {
	MaxProductionLimit bool  `json:"maxProductionLimit"`
	ThirtyDays         bool  `json:"thirtyDays"`
	MaxRuns            int64 `json:"maxRuns,omitempty"`
	Jobs               int64 `json:"jobs,omitempty"`
}

// validSplit rejects a negative run cap or job count.
func validSplit(name string, s SplitPolicy) error {
	if s.MaxRuns < 0 || s.Jobs < 0 {
		return badf("%s: maxRuns and jobs must not be negative", name)
	}
	return nil
}

// InventionInput switches invention on and gives the skill levels, the
// decryptor and the product picks. DecryptorTypeID 0 is no decryptor; any other
// value must be a decryptor of the pack. Products maps a T1 blueprint to the
// T2 product picked for it; it matters only where a T2 blueprint has several
// inventors and the plan names none (Data.PickInventor). ConfidenceE4 0 plans
// the expected attempts, ceil(copies/P); 1..9999 plans the attempts that give
// copies successes with that probability (times 10000).
type InventionInput struct {
	Enabled         bool            `json:"enabled"`
	Science1        int64           `json:"science1"`
	Science2        int64           `json:"science2"`
	Encryption      int64           `json:"encryption"`
	DecryptorTypeID int32           `json:"decryptorTypeId"`
	Products        map[int32]int32 `json:"products,omitempty"`
	ConfidenceE4    int32           `json:"confidenceE4,omitempty"`
}

// ResearchRequest asks for one research job: Activity 3 (TE research) or 4
// (ME research) of a blueprint from FromLevel to ToLevel, levels 0 to 10. It
// is an explicit opt-in; without it the plan only suggests research. A bad
// request gives a blocking warning, not a refusal.
type ResearchRequest struct {
	Blueprint int32 `json:"blueprint"`
	Activity  int8  `json:"activity"`
	FromLevel int64 `json:"fromLevel"`
	ToLevel   int64 `json:"toLevel"`
}

// TargetGoal says what a target asks for: "build" (or empty) produces the
// quantity, "keep" keeps it in stock. Keep is a one-shot target (C1): the plan
// makes the shortfall at revision time, the quantity less the free stock and
// the WIP of the jobs of the node's type and activity. A build target is
// never taken from stock.
type TargetGoal string

const (
	GoalBuild TargetGoal = "build"
	GoalKeep  TargetGoal = "keep"
)

// TargetInput is one requested product of a PlanInput. PlanResult.Targets
// stays the merged {typeId, quantity} list.
type TargetInput struct {
	TypeID   int32      `json:"typeId"`
	Quantity int64      `json:"quantity"`
	Goal     TargetGoal `json:"goal,omitempty"`
}

// Policy is the default for every node no decision names: "build" (or empty)
// builds, "buy" buys, "cheapest" compares each node's buyCost with its
// buildCost on the demand of a first pass that builds everything (see
// decider): it buys only when buying is strictly cheaper (a tie builds), and
// warns price_missing when one of the two values is missing. A policy never
// touches a target (a target is built unless a decision says otherwise) and
// never a planetary product, which the pi policy rules.
type Policy string

const (
	PolicyBuild    Policy = "build"
	PolicyBuy      Policy = "buy"
	PolicyCheapest Policy = "cheapest"
)

// Choice is the decision for one node. "stock" makes the node a leaf like
// "buy": its demand is netted against the stock and the rest is bought.
type Choice string

const (
	ChoiceBuild Choice = "build"
	ChoiceBuy   Choice = "buy"
	ChoiceStock Choice = "stock"
)

// NodeDecision is the per-node override of a plan, keyed by node key.
//
// Choice builds, buys or stocks the node; it holds for a manufacturing or
// reaction node (activity 1 or 11) and, as build or buy, for a planetary
// product (activity 0): build plans it, buy and stock buy it, and no decision
// keeps the global pi policy. Pinned marks a user pin for the plugin; with an
// empty Choice a pin names nothing and the node falls through (see
// resolveChoice). DecidedBy ("user", "default" or "assist") is carried for the
// plugin and does not change the plan.
type NodeDecision struct {
	Choice    Choice `json:"choice,omitempty"`
	DecidedBy string `json:"decidedBy,omitempty"`
	Pinned    bool   `json:"pinned,omitempty"`
	// BuyQuantity splits a node that is built: that many units of what the
	// stock and WIP leave are bought, and only the rest is produced
	// (ceil((left-BuyQuantity)/unitsPerRun) runs). 0 is no split; a value at
	// or above what is left buys the whole node. Allowed with choice build or
	// none, on a manufacturing (1) or reaction (11) key of a producible type
	// (new in 2.4.0).
	BuyQuantity int64 `json:"buyQuantity,omitempty"`
}

// BlueprintInput is the ME and TE the plan uses for a blueprint: the assumed
// levels of one the user does not own, an override of the snapshot's levels
// for one the user owns. Runs is carried (input_not_used); Assumed marks the
// levels as an assumption.
type BlueprintInput struct {
	ME      int64 `json:"me"`
	TE      int64 `json:"te"`
	Runs    int64 `json:"runs"`
	Assumed bool  `json:"assumed,omitempty"`
}

// ReserveInput holds the reserve switches of spec 7.2: CountBuilt counts
// parts already built, Reserve takes stock only above the other projects'
// reservations, Priority is the reservation priority (lower first).
type ReserveInput struct {
	CountBuilt bool  `json:"countBuilt,omitempty"`
	Reserve    bool  `json:"reserve,omitempty"`
	Priority   int64 `json:"priority,omitempty"`
}

// AssignmentUnit is the worker of a node or stage: a member and, optionally,
// a character (exactly one member in solo).
type AssignmentUnit struct {
	Member      string `json:"member"`
	CharacterID int64  `json:"characterId,omitempty"`
}

// PlanInput is the whole request of one plan (spec 7.2). PI is the global
// policy for planetary products, "planned" or "bought"; the empty value is
// valid and means bought, so PI is a leaf by default. Decisions overrides
// the policies per node: Choice for a node, PI for a planetary product, and
// a pin outranks an unpinned decision, which outranks DefaultPolicy.
//
// The fields listed by carriedFields (Reserve, PriceBasis) are accepted and
// carried but not read yet; a plan that sets one gets the warning
// input_not_used for it until the task that reads it removes the field from
// that list. AssignmentUnit and AssistPins are read since 2.2.0
// (plan_assign.go). Facilities and Assign (facility profiles, see
// facilityFor), Blueprints (ME and TE), Splits and StockPlaces are read:
// StockPlaces lists the places whose stock and blueprints count, in netting
// order (see Snapshots).
type PlanInput struct {
	Targets       []TargetInput            `json:"targets"`
	DefaultPolicy Policy                   `json:"defaultPolicy,omitempty"`
	PI            PIPolicy                 `json:"pi"`
	Decisions     map[NodeKey]NodeDecision `json:"decisions,omitempty"`
	ME            int64                    `json:"me"`
	TE            int64                    `json:"te"`
	Split         SplitPolicy              `json:"split"`
	Manufacturing Facility                 `json:"manufacturing"`
	Reactions     Facility                 `json:"reactions"`
	Skills        Skills                   `json:"skills"`
	// Invention is plan-global in 2.0.0: one decryptor and one skill triple
	// (science1, science2, encryption) serve every invention node (planner
	// decryptor() and invent() read the plan input, never a node decision).
	// Per-node settings would be a later additive minor.
	Invention InventionInput `json:"invention"`
	// Research lists the research jobs to plan; empty plans none.
	Research []ResearchRequest `json:"research,omitempty"`
	// Alpha marks an alpha-clone character, whose jobs pay the pack's
	// alpha_tax on top of the job fee.
	Alpha bool `json:"alpha,omitempty"`

	// Facilities names facility profiles beside the two reserved ones,
	// "manufacturing" (the Manufacturing field) and "reactions" (Reactions).
	// A profile id matches profileIDPattern and is not reserved.
	Facilities map[string]Facility `json:"facilities,omitempty"`
	// Assign maps a selector to the profile id the nodes it selects run at:
	// "activity:<id>" (1, 3, 4, 5, 8 or 11), "group:<groupId>" (the group of
	// the node's type: a product, or the blueprint of an invention, copy or
	// research node) or "node:<typeId>:<activity>" (a node key). A node runs
	// at its node selector, else its group selector, else its activity
	// selector, else at reactions for activity 11 and manufacturing for the
	// rest (facilityFor). Numbers are in canonical form, no sign and no
	// leading zero.
	Assign map[string]string `json:"assign,omitempty"`
	// Blueprints maps a blueprint type id to its assumed levels; Splits maps
	// a node key to its split policy.
	Blueprints  map[int32]BlueprintInput `json:"blueprints,omitempty"`
	Splits      map[NodeKey]SplitPolicy  `json:"splits,omitempty"`
	StockPlaces []int64                  `json:"stockPlaces,omitempty"`
	Reserve     *ReserveInput            `json:"reserve,omitempty"`
	// AssignmentUnit maps a node key or stage name (stageNames) to its
	// worker (resolveChar).
	AssignmentUnit map[string]AssignmentUnit `json:"assignmentUnit,omitempty"`
	// AssistPins is a JSON list of AssistPin, decoded strictly by the
	// engine (decodePins); a bad list warns and is dropped whole.
	AssistPins json.RawMessage `json:"assistPins,omitempty"`
	PriceBasis string          `json:"priceBasis,omitempty"`
	// RigOverlap is read by the planner (facilityTerms); it is not a carried
	// field.
	RigOverlap RigOverlap `json:"rigOverlap,omitempty"`
	// Frozen holds the decisions of an earlier plan to take again in place
	// of the ones the live skills and blueprints give (PlanFrozen); nil
	// derives every decision and returns none.
	Frozen *PlanFrozen `json:"frozen,omitempty"`
}

// carriedFields names the carried input fields the plan sets, in a fixed
// order.
func carriedFields(in PlanInput) []string {
	var out []string
	add := func(set bool, name string) {
		if set {
			out = append(out, name)
		}
	}
	add(in.Reserve != nil, "reserve")
	add(in.PriceBasis != "", "priceBasis")
	return out
}

const maxQuantity = 1_000_000_000_000

// maxJobsPerNode bounds the PlanJobs one node may produce. The goldens and
// real plans stay in the low thousands (a thirty-day cap on a short job is the
// widest case seen); 100000 leaves two orders of magnitude of headroom while
// keeping the plan in memory on a WASM or desktop host. Past it the node gets
// a blocking job_limit warning instead of 10^10 jobs (ruling 1).
const maxJobsPerNode = 100_000

// maxDemand bounds the demand of one node. A target quantity is at most 1e12;
// a demand past 1e15 (a thousand units of a material for each of 1e12
// targets) is no plan anyone runs, so the node gets a blocking
// demand_implausible warning, is not built and is not bought.
const maxDemand = 1_000_000_000_000_000

func badf(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrBadInput, fmt.Sprintf(format, a...))
}

// validate checks the shape of the input. An error names the field path and
// the rule, never the value of a string field (M1 #25): a string the caller
// sent is not echoed back.
func validate(in PlanInput) error {
	if len(in.Targets) == 0 {
		return badf("targets: none given")
	}
	for i, t := range in.Targets {
		if t.Quantity <= 0 || t.Quantity > maxQuantity {
			return badf("targets[%d].quantity out of range 1..%d", i, int64(maxQuantity))
		}
		if t.Goal != "" && t.Goal != GoalBuild && t.Goal != GoalKeep {
			return badf("targets[%d].goal is neither build nor keep", i)
		}
	}
	switch in.DefaultPolicy {
	case "", PolicyBuild, PolicyBuy, PolicyCheapest:
	default:
		return badf("defaultPolicy is none of build, buy, cheapest")
	}
	if in.PI != "" && in.PI != PIPlanned && in.PI != PIBought {
		return badf("pi is neither planned nor bought")
	}
	switch in.RigOverlap {
	case "", RigOverlapMultiply, RigOverlapSum, RigOverlapStrongest:
	default:
		return badf("rigOverlap is none of multiply, sum and strongest")
	}
	for _, k := range sortedNodeKeys(in.Decisions) {
		dc := in.Decisions[k]
		switch dc.Choice {
		case "", ChoiceBuild, ChoiceBuy, ChoiceStock:
		default:
			return badf("decisions[%d:%d].choice is none of build, buy, stock", k.Type, k.Activity)
		}
		switch dc.DecidedBy {
		case "", "user", "default", "assist":
		default:
			return badf("decisions[%d:%d].decidedBy is none of user, default, assist", k.Type, k.Activity)
		}
		if dc.BuyQuantity < 0 || dc.BuyQuantity > maxQuantity {
			return badf("decisions[%d:%d].buyQuantity out of range 0..%d", k.Type, k.Activity, int64(maxQuantity))
		}
		if dc.BuyQuantity > 0 {
			if dc.Choice == ChoiceBuy || dc.Choice == ChoiceStock {
				return badf("decisions[%d:%d].buyQuantity needs choice build or none", k.Type, k.Activity)
			}
			if k.Activity != 1 && k.Activity != 11 {
				return badf("decisions[%d:%d].buyQuantity needs a manufacturing (1) or reaction (11) key", k.Type, k.Activity)
			}
		}
	}
	if err := validateFrozen(in.Frozen); err != nil {
		return err
	}
	if err := validSplit("split", in.Split); err != nil {
		return err
	}
	for _, k := range sortedNodeKeys(in.Splits) {
		if err := validSplit(fmt.Sprintf("splits[%d:%d]", k.Type, k.Activity), in.Splits[k]); err != nil {
			return err
		}
	}
	if in.ME < 0 || in.ME > 10 {
		return badf("me %d out of range 0..10", in.ME)
	}
	if in.TE < 0 || in.TE > 20 {
		return badf("te %d out of range 0..20", in.TE)
	}
	facs := []struct {
		n string
		f Facility
	}{{"manufacturing", in.Manufacturing}, {"reactions", in.Reactions}}
	profIDs, err := profileIDs(in)
	if err != nil {
		return err
	}
	for i, id := range profIDs {
		facs = append(facs, struct {
			n string
			f Facility
		}{fmt.Sprintf("facilities[%d]", i), in.Facilities[id]})
	}
	for _, f := range facs {
		if f.f.TaxE4 < 0 || f.f.TaxE4 > 10000 {
			return badf("%s.taxE4 %d out of range 0..10000", f.n, f.f.TaxE4)
		}
		acts := make([]int8, 0, len(f.f.ActivityTaxE4))
		for act := range f.f.ActivityTaxE4 {
			acts = append(acts, act)
		}
		slices.Sort(acts) // the error names the lowest bad activity, run to run
		for _, act := range acts {
			switch act {
			case 1, 3, 4, 5, 8, 11:
			default:
				return badf("%s.activityTaxE4 key %d is not an activity (1,3,4,5,8,11)", f.n, act)
			}
			v := f.f.ActivityTaxE4[act]
			if v < 0 || v > 10000 {
				return badf("%s.activityTaxE4[%d] %d out of range 0..10000", f.n, act, v)
			}
		}
		if f.f.SystemID < 0 {
			return badf("%s.systemId %d is not valid", f.n, f.f.SystemID)
		}
	}
	if _, err := parseAssign(in); err != nil {
		return err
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
		{"reactions", in.Skills.Reactions}, {"science", in.Skills.Science},
		{"research", in.Skills.Research}, {"metallurgy", in.Skills.Metallurgy},
		{"science1", in.Invention.Science1},
		{"science2", in.Invention.Science2}, {"encryption", in.Invention.Encryption}} {
		if err := lvl(c.n, c.v); err != nil {
			return err
		}
	}
	if c := in.Invention.ConfidenceE4; c < 0 || c > 9999 {
		return badf("invention confidence %d out of range 0..9999", c)
	}
	if len(in.Skills.Implants) > maxImplants {
		return badf("%d implants, at most %d", len(in.Skills.Implants), maxImplants)
	}
	for _, id := range in.Skills.Implants {
		if id <= 0 {
			return badf("implant type id %d is not valid", id)
		}
	}
	if len(in.Skills.Levels) > maxSkillLevels {
		return badf("%d skill levels, at most %d", len(in.Skills.Levels), maxSkillLevels)
	}
	ids := make([]int32, 0, len(in.Skills.Levels))
	for id := range in.Skills.Levels {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		if id <= 0 {
			return badf("skill levels: skill type id %d is not valid", id)
		}
		if err := lvl(fmt.Sprintf("skill levels: skill %d", id), in.Skills.Levels[id]); err != nil {
			return err
		}
	}
	return nil
}

// maxImplants bounds Skills.Implants; a character has ten implant slots.
const maxImplants = 10

// maxSkillLevels bounds Skills.Levels: the SDE has a few dozen skills with
// manufactureTimePerLevel, so 64 leaves room without letting a request grow
// without bound.
const maxSkillLevels = 64

// validateData checks the parts of the input that need the pack. The
// decryptor is checked only when invention is enabled: with invention off the
// decryptor is never read, so a stale id left in the request is not an error.
func validateData(d *Data, in PlanInput) error {
	for i, t := range in.Targets {
		if _, ok := d.Type(t.TypeID); !ok {
			// Both sentinels: a bad request that the bridge reports as unknown_type.
			return fmt.Errorf("%w: %w: targets[%d].typeId", ErrBadInput, ErrUnknownType, i)
		}
	}
	for _, k := range sortedNodeKeys(in.Decisions) {
		if in.Decisions[k].BuyQuantity > 0 && !producibleAs(d, k) {
			return badf("decisions[%d:%d].buyQuantity: the type has no such producer", k.Type, k.Activity)
		}
	}
	id := in.Invention.DecryptorTypeID
	if id == 0 || !in.Invention.Enabled {
		return nil
	}
	for _, dc := range d.Decryptors() {
		if dc.Type == id {
			return nil
		}
	}
	return badf("invention.decryptorTypeId is not an invention decryptor")
}

// producibleAs reports whether the pack has a manufacturing (activity 1) or
// reaction (activity 11) producer for the type of key k.
func producibleAs(d *Data, k NodeKey) bool {
	want := ProducerManufacturing
	if k.Activity == 11 {
		want = ProducerReaction
	}
	for _, pr := range d.Producers(k.Type) {
		if pr.Kind == want {
			return true
		}
	}
	return false
}

// mergeTargets merges duplicate targets and sorts them by type id.
func mergeTargets(in []TargetInput) ([]Target, error) {
	tm := map[int32]int64{}
	for _, t := range in {
		s, ok := addChecked(tm[t.TypeID], t.Quantity)
		if !ok {
			return nil, badf("targets: merged quantity of one type out of range 1..%d", int64(maxQuantity))
		}
		tm[t.TypeID] = s
	}
	targets := make([]Target, 0, len(tm))
	for id, q := range tm {
		targets = append(targets, Target{id, q})
	}
	sort.Slice(targets, func(i, j int) bool { return targets[i].TypeID < targets[j].TypeID })
	for _, t := range targets {
		if t.Quantity > maxQuantity {
			return nil, badf("targets: merged quantity of one type out of range 1..%d", int64(maxQuantity))
		}
	}
	return targets, nil
}

// sortedNodeKeys lists the node keys of a map in key order.
func sortedNodeKeys[V any](m map[NodeKey]V) []NodeKey {
	keys := make([]NodeKey, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].less(keys[j]) })
	return keys
}

// TargetInputs lifts plain targets to build targets of a PlanInput.
func TargetInputs(ts ...Target) []TargetInput {
	out := make([]TargetInput, len(ts))
	for i, t := range ts {
		out[i] = TargetInput{TypeID: t.TypeID, Quantity: t.Quantity}
	}
	return out
}

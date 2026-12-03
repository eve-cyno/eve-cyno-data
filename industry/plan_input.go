package industry

import (
	"errors"
	"fmt"
	"sort"
)

// ErrBadInput marks a rejected PlanInput; Task 6 maps it to bad_request.
var ErrBadInput = errors.New("bad input")

// SplitPolicy says how a node's runs are cut into jobs.
type SplitPolicy struct {
	MaxProductionLimit bool `json:"maxProductionLimit"`
	ThirtyDays         bool `json:"thirtyDays"`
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

// NodeDecision is the per-node override of a plan. PI replaces the global PI
// policy for a planetary product; empty keeps the global policy.
type NodeDecision struct {
	PI PIPolicy `json:"pi,omitempty"`
}

// PlanInput is the whole request of one plan. PI is the global policy for
// planetary products, "planned" or "bought"; empty means bought, so PI is a
// leaf by default. Decisions overrides it per node, keyed by the node key
// (product type id, activity 0).
type PlanInput struct {
	Targets       []Target                 `json:"targets"`
	PI            PIPolicy                 `json:"pi"`
	Decisions     map[NodeKey]NodeDecision `json:"decisions,omitempty"`
	ME            int64                    `json:"me"`
	TE            int64                    `json:"te"`
	Split         SplitPolicy              `json:"split"`
	Manufacturing Facility                 `json:"manufacturing"`
	Reactions     Facility                 `json:"reactions"`
	Skills        Skills                   `json:"skills"`
	Invention     InventionInput           `json:"invention"`
	Pad           bool                     `json:"pad"`
	// Research lists the research jobs to plan; empty plans none.
	Research []ResearchRequest `json:"research,omitempty"`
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
	if in.PI != "" && in.PI != PIPlanned && in.PI != PIBought {
		return badf("pi policy %q is neither planned nor bought", in.PI)
	}
	for k, dc := range in.Decisions {
		if dc.PI != "" && dc.PI != PIPlanned && dc.PI != PIBought {
			return badf("decision %d:%d has a pi policy that is neither planned nor bought", k.Type, k.Activity)
		}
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
	return nil
}

// maxImplants bounds Skills.Implants; a character has ten implant slots.
const maxImplants = 10

// validateData checks the parts of the input that need the pack. The
// decryptor is checked only when invention is enabled: with invention off the
// decryptor is never read, so a stale id left in the request is not an error.
func validateData(d *Data, in PlanInput) error {
	id := in.Invention.DecryptorTypeID
	if id == 0 || !in.Invention.Enabled {
		return nil
	}
	for _, dc := range d.Decryptors() {
		if dc.Type == id {
			return nil
		}
	}
	return badf("decryptor %d is not an invention decryptor", id)
}

// mergeTargets merges duplicate targets and sorts them by type id.
func mergeTargets(in []Target) ([]Target, error) {
	tm := map[int32]int64{}
	for _, t := range in {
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
	return targets, nil
}

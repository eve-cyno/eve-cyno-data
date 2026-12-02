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

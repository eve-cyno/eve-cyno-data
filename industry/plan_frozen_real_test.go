//go:build industrypack

package industry_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
	"eve-cyno.dev/go/data/industry/embedded"
	"eve-cyno.dev/go/data/industry/golden"
)

type realFrozenJob struct {
	ID      string
	Runs    int64
	ME, TE  int64
	Inputs  []industry.PlanQty
	Outputs []industry.PlanQty
}

type realFrozenNode struct {
	Key       industry.NodeKey
	Runs      int64
	Blueprint *industry.PlanBlueprint
}

func realFrozenView(r *industry.PlanResult) string {
	js := make([]realFrozenJob, 0, len(r.Jobs))
	for _, j := range r.Jobs {
		js = append(js, realFrozenJob{j.ID, j.Runs, j.ME, j.TE, j.Inputs, j.Outputs})
	}
	ns := make([]realFrozenNode, 0, len(r.Nodes))
	for _, n := range r.Nodes {
		ns = append(ns, realFrozenNode{n.Key, n.Runs, n.Blueprint})
	}
	raw, err := json.Marshal([]any{js, ns})
	if err != nil {
		panic(err)
	}
	return string(raw)
}

// realBasis is the snapshots a replay of r reads: the claims as the only
// stock and the carried WIP as done units.
func realBasis(r *industry.PlanResult) industry.Snapshots {
	var b industry.Snapshots
	for _, c := range r.StockTaken {
		if b.Stock == nil {
			b.Stock = map[int64]map[int32]int64{}
		}
		if b.Stock[c.Place] == nil {
			b.Stock[c.Place] = map[int32]int64{}
		}
		b.Stock[c.Place][c.TypeID] += c.Quantity
	}
	for k, v := range r.Carried {
		if b.WIP == nil {
			b.WIP = map[string]industry.WIPEntry{}
		}
		b.WIP[k] = industry.WIPEntry{Done: v}
	}
	return b
}

// realOwnedCopy owns one one-run copy of the manufacturing blueprint of
// target, or returns nil when a reaction makes it.
func realOwnedCopy(d *industry.Data, target int32) []industry.BlueprintSnap {
	for _, p := range d.Producers(target) {
		if p.Activity == 1 {
			return []industry.BlueprintSnap{{Type: p.BlueprintID, ME: 2, TE: 4, Runs: 1, IsCopy: true, Place: realPlaceA}}
		}
	}
	return nil
}

// The frozen-decisions property on the five layer-7 requests (ruling C13):
// a plan made with frozen input, replayed from its decisions (after a JSON
// round trip), its claims as stock and its carried WIP, keeps its jobs and
// nodes when the live skills drop or the owned copy is gone. Without the
// frozen decisions the same change moves at least one plan of each kind.
func TestFrozenReal(t *testing.T) {
	d, err := industry.LoadPack(embedded.Pack)
	require.NoError(t, err)
	golden.SkipIfBuildMoved(t, d.SDEBuild())

	lowSkills := func(in *industry.PlanInput, _ *industry.Snapshots) {
		in.Skills.Industry, in.Skills.AdvancedIndustry, in.Skills.Reactions = 1, 1, 1
		in.Invention.Science1, in.Invention.Science2, in.Invention.Encryption = 1, 1, 1
	}
	noCopies := func(_ *industry.PlanInput, s *industry.Snapshots) { s.Blueprints = nil }
	moved := map[string]int{}
	for _, c := range layer7Cases() {
		base := realPlan(t, d, c.in)
		in := c.in
		in.Split = industry.SplitPolicy{ThirtyDays: true}
		in.StockPlaces = []int64{realPlaceA, realPlaceB}
		snap := industry.Snapshots{Stock: realSyntheticStock(base)}
		owned := realOwnedCopy(d, c.in.Targets[0].TypeID)
		for _, m := range []struct {
			name   string
			copies []industry.BlueprintSnap
			mut    func(*industry.PlanInput, *industry.Snapshots)
		}{
			{"skills", nil, lowSkills},
			{"copy_removed", owned, noCopies},
		} {
			if m.name == "copy_removed" && owned == nil {
				continue
			}
			t.Run(c.name+"/"+m.name, func(t *testing.T) {
				fin := in
				fin.Frozen = &industry.PlanFrozen{}
				s := snap
				s.Blueprints = m.copies
				r, err := industry.Plan(d, fin, s)
				require.NoError(t, err)
				require.NotNil(t, r.Frozen)

				raw, err := json.Marshal(r.Frozen)
				require.NoError(t, err)
				var fz industry.PlanFrozen
				require.NoError(t, json.Unmarshal(raw, &fz))
				rin := fin
				rin.Frozen = &fz
				rs := realBasis(r)
				rs.Blueprints = m.copies
				m.mut(&rin, &rs)
				r2, err := industry.Plan(d, rin, rs)
				require.NoError(t, err)
				require.Equal(t, realFrozenView(r), realFrozenView(r2), "the frozen decisions reproduce the plan")
				require.Equal(t, r.StockTaken, r2.StockTaken)
				require.Equal(t, r.Carried, r2.Carried)
				require.Equal(t, r.Frozen, r2.Frozen)

				live := in
				ls := snap
				ls.Blueprints = m.copies
				r0, err := industry.Plan(d, live, ls)
				require.NoError(t, err)
				require.Nil(t, r0.Frozen)
				require.Equal(t, realFrozenView(r), realFrozenView(r0), "Frozen {} does not change the plan")
				lin, lsn := live, realBasis(r0)
				lsn.Blueprints = m.copies
				m.mut(&lin, &lsn)
				ru, err := industry.Plan(d, lin, lsn)
				require.NoError(t, err)
				if realFrozenView(ru) != realFrozenView(r) {
					moved[m.name]++
				}
			})
		}
	}
	require.Positive(t, moved["skills"], "lower skills move at least one live plan (not vacuous)")
	require.Positive(t, moved["copy_removed"], "a removed copy moves at least one live plan (not vacuous)")
}

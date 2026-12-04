package industry

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// frozenJob and frozenNode are what a replay of a plan must keep: the job
// ids, runs, levels, inputs and outputs, and each node's runs and blueprint.
type frozenJob struct {
	ID      string
	Runs    int64
	ME, TE  int64
	Inputs  []PlanQty
	Outputs []PlanQty
}

type frozenNode struct {
	Key       NodeKey
	Runs      int64
	Blueprint *PlanBlueprint
}

func frozenView(r *PlanResult) ([]frozenJob, []frozenNode) {
	js := make([]frozenJob, 0, len(r.Jobs))
	for _, j := range r.Jobs {
		js = append(js, frozenJob{j.ID, j.Runs, j.ME, j.TE, j.Inputs, j.Outputs})
	}
	ns := make([]frozenNode, 0, len(r.Nodes))
	for _, n := range r.Nodes {
		ns = append(ns, frozenNode{n.Key, n.Runs, n.Blueprint})
	}
	return js, ns
}

// basisOf is the snapshots a replay of r reads: the claims as the only
// stock and the carried WIP as done units, with the rest of snap kept.
func basisOf(r *PlanResult, snap Snapshots) Snapshots {
	b := snap
	b.Stock = claimsStock(r.StockTaken)
	b.WIP = nil
	for _, k := range sortedMapKeys(r.Carried) {
		if b.WIP == nil {
			b.WIP = map[string]WIPEntry{}
		}
		b.WIP[k] = WIPEntry{Done: r.Carried[k]}
	}
	return b
}

// requireFrozenReproduces plans in (with Frozen set) on snap, then replays
// it from its own output: the frozen decisions after a JSON round trip, the
// claims as stock and the carried WIP. mut then changes the live skills or
// blueprints of the replay; the jobs and nodes must not move. When mut is
// set, the same change without the frozen decisions must move them (the
// test is not vacuous), and Frozen {} must not change the plan.
func requireFrozenReproduces(t *testing.T, d *Data, in PlanInput, snap Snapshots, mut func(*PlanInput, *Snapshots)) (*PlanResult, *PlanResult) {
	t.Helper()
	if in.Frozen == nil {
		in.Frozen = &PlanFrozen{}
	}
	r, err := Plan(d, in, snap)
	require.NoError(t, err)
	require.NotNil(t, r.Frozen, "a plan with frozen input returns its decisions")

	raw, err := json.Marshal(r.Frozen)
	require.NoError(t, err)
	var fz PlanFrozen
	require.NoError(t, json.Unmarshal(raw, &fz))
	in2 := in
	in2.Frozen = &fz
	snap2 := basisOf(r, snap)
	if mut != nil {
		mut(&in2, &snap2)
	}
	r2, err := Plan(d, in2, snap2)
	require.NoError(t, err)
	j1, n1 := frozenView(r)
	j2, n2 := frozenView(r2)
	require.Equal(t, j1, j2, "the jobs are reproduced from the frozen decisions")
	require.Equal(t, n1, n2, "the nodes are reproduced from the frozen decisions")
	require.Equal(t, r.StockTaken, r2.StockTaken, "the claims are a fixed point")
	require.Equal(t, r.Frozen, r2.Frozen, "the decisions are a fixed point")

	if mut != nil {
		live := in
		live.Frozen = nil
		r0, err := Plan(d, live, snap)
		require.NoError(t, err)
		require.Nil(t, r0.Frozen, "no frozen input, no frozen output")
		j0, n0 := frozenView(r0)
		require.Equal(t, j1, j0, "Frozen {} does not change the plan")
		require.Equal(t, n1, n0, "Frozen {} does not change the plan")
		lin, lsnap := live, basisOf(r0, snap)
		mut(&lin, &lsnap)
		ru, err := Plan(d, lin, lsnap)
		require.NoError(t, err)
		ju, nu := frozenView(ru)
		require.False(t, equalViews(j1, n1, ju, nu), "the change moves the plan when nothing is frozen")
	}
	return r, r2
}

func equalViews(j1 []frozenJob, n1 []frozenNode, j2 []frozenJob, n2 []frozenNode) bool {
	a, _ := json.Marshal([]any{j1, n1})
	b, _ := json.Marshal([]any{j2, n2})
	return string(a) == string(b)
}

// E1: the invention skills set the attempts; frozen attempts stay.
func TestFrozenInventionAttempts(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := miniInput(Target{1003, 200})
	in.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
	r, _ := requireFrozenReproduces(t, d, in, Snapshots{}, func(in *PlanInput, _ *Snapshots) {
		in.Invention.Science1, in.Invention.Science2, in.Invention.Encryption = 1, 1, 1
	})
	k := NodeKey{Type: 2003, Activity: 8}
	require.Contains(t, r.Frozen.Attempts, k)
	require.Equal(t, inventionNode(t, r).Invention.Attempts, r.Frozen.Attempts[k])
}

// E2: the industry skill moves the thirty-day cut; frozen run caps stay.
func TestFrozenRunCaps(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := miniInput(Target{1001, 5000})
	in.Split = SplitPolicy{ThirtyDays: true}
	r, _ := requireFrozenReproduces(t, d, in, Snapshots{}, func(in *PlanInput, _ *Snapshots) {
		in.Skills.Industry, in.Skills.AdvancedIndustry = 5, 5
	})
	require.Len(t, jobsOf(r, 1001), 2)
	require.Equal(t, []int64{4321}, r.Frozen.RunCaps[NodeKey{Type: 1001, Activity: 1}])
}

func ownedCopy(bp int32, runs, me, te int64) BlueprintSnap {
	return BlueprintSnap{Type: bp, ME: me, TE: te, Runs: runs, IsCopy: true, Place: placeA}
}

// E3: a used copy is gone from the snapshots; the frozen copy still makes
// its runs at its levels.
func TestFrozenOwnedCopyRemoved(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := miniInput(Target{1001, 30})
	in.StockPlaces = []int64{placeA}
	snap := Snapshots{Blueprints: []BlueprintSnap{ownedCopy(2001, 10, 10, 20)}}
	r, _ := requireFrozenReproduces(t, d, in, snap, func(_ *PlanInput, s *Snapshots) {
		s.Blueprints = nil
	})
	require.Equal(t, map[int32]FrozenOwned{2001: {Copies: []FrozenCopy{{Runs: 10, ME: 10, TE: 20}}}}, r.Frozen.Blueprints)
}

// C12/C13: frozen.blueprints holds only what the plan used, bounded by its
// demand. Of a copy with 300 runs left the plan takes 10, and the entry
// says 10; the second copy of the same blueprint, the copy of a blueprint
// no node uses and the unused originals get no entry. The basis plan from
// that entry alone gives the same job ids.
func TestFrozenBlueprintsOnlyUsed(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := miniInput(Target{1001, 10})
	in.StockPlaces = []int64{placeA}
	snap := Snapshots{Blueprints: []BlueprintSnap{
		ownedCopy(2001, 300, 10, 20),
		ownedCopy(2001, 50, 5, 6),
		ownedCopy(2002, 100, 3, 4),
		{Type: 2002, ME: 8, TE: 16, Place: placeA},
		{Type: 2003, ME: 1, TE: 2, Place: placeA},
	}}
	r, r2 := requireFrozenReproduces(t, d, in, snap, func(_ *PlanInput, s *Snapshots) {
		s.Blueprints = nil
	})
	want := map[int32]FrozenOwned{2001: {Copies: []FrozenCopy{{Runs: 10, ME: 10, TE: 20}}}}
	require.Equal(t, want, r.Frozen.Blueprints)
	require.Equal(t, want, r2.Frozen.Blueprints)
	require.NotEmpty(t, jobsOf(r2, 1001))

	// An owned original makes every run, so the copies of its blueprint are
	// not used and only the original's levels are kept.
	snap.Blueprints = append(snap.Blueprints, BlueprintSnap{Type: 2001, ME: 7, TE: 14, Place: placeA})
	r, _ = requireFrozenReproduces(t, d, in, snap, func(_ *PlanInput, s *Snapshots) {
		s.Blueprints = nil
	})
	require.Equal(t, map[int32]FrozenOwned{2001: {Original: &FrozenLevels{ME: 7, TE: 14}}}, r.Frozen.Blueprints)
}

// E3: an owned Tech II copy meets the demand, so nothing is invented; with
// the copy gone the live plan invents, the frozen one does not.
func TestFrozenOwnedT2CopyRemoved(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := miniInput(Target{1003, 30})
	in.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
	in.StockPlaces = []int64{placeA}
	snap := Snapshots{Blueprints: []BlueprintSnap{ownedCopy(2003, 30, 2, 4)}}
	r, _ := requireFrozenReproduces(t, d, in, snap, func(_ *PlanInput, s *Snapshots) {
		s.Blueprints = nil
	})
	require.Empty(t, jobsOf(r, 2003), "the owned copy meets the demand")
}

// E4: an original bought after the revision changes nothing; one sold
// after it still counts.
func TestFrozenOwnedOriginal(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := miniInput(Target{1001, 30})
	in.StockPlaces = []int64{placeA}
	bpo := BlueprintSnap{Type: 2001, ME: 10, TE: 20, Place: placeA}
	r, _ := requireFrozenReproduces(t, d, in, Snapshots{}, func(_ *PlanInput, s *Snapshots) {
		s.Blueprints = append([]BlueprintSnap{}, bpo)
	})
	require.NotNil(t, r.Frozen.Blueprints, "an empty ownership is still frozen")
	require.Empty(t, r.Frozen.Blueprints)

	r, _ = requireFrozenReproduces(t, d, in, Snapshots{Blueprints: []BlueprintSnap{bpo}}, func(_ *PlanInput, s *Snapshots) {
		s.Blueprints = nil
	})
	require.Equal(t, map[int32]FrozenOwned{2001: {Original: &FrozenLevels{ME: 10, TE: 20}}}, r.Frozen.Blueprints)
}

// The WIP keys of research, copy and invention jobs meet planned jobs of
// the same kind: the new jobs take the next ordinal, and a replay from the
// carried keys gives the same ids.
func TestFrozenWIPOrdinals(t *testing.T) {
	d := researchPack(t, nil)
	in := miniInput(Target{1003, 20})
	in.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
	in.Research = []ResearchRequest{{Blueprint: 2001, Activity: 4, FromLevel: 0, ToLevel: 1}}
	snap := Snapshots{WIP: map[string]WIPEntry{"2001:4:1": {}, "2001:5:1": {}, "2003:8:1": {}}}
	r, r2 := requireFrozenReproduces(t, d, in, snap, nil)
	ids := map[string]bool{}
	for _, j := range r2.Jobs {
		ids[j.ID] = true
	}
	for _, id := range []string{"2001:4:2", "2001:5:2", "2003:8:2"} {
		require.True(t, ids[id], "job %s is planned and replayed", id)
	}
	require.Len(t, r.Carried, 3)
}

// The frozen output survives JSON with every map present, so an empty
// decision set is not read back as "derive everything".
func TestFrozenJSONShape(t *testing.T) {
	raw, err := json.Marshal(PlanFrozen{Attempts: map[NodeKey]int64{}, RunCaps: map[NodeKey][]int64{}, Blueprints: map[int32]FrozenOwned{}})
	require.NoError(t, err)
	require.JSONEq(t, `{"attempts":{},"runCaps":{},"blueprints":{}}`, string(raw))
}

// A missing key derives the decision; a frozen run cap list whose length
// does not match the node's blueprint segments is not used.
func TestFrozenPartialDerives(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := miniInput(Target{1001, 5000})
	in.Split = SplitPolicy{ThirtyDays: true}
	in.Frozen = &PlanFrozen{RunCaps: map[NodeKey][]int64{{Type: 1001, Activity: 1}: {1000, 1000}}}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.Len(t, jobsOf(r, 1001), 2, "the derived cap of 4321 applies")
	require.Equal(t, []int64{4321}, r.Frozen.RunCaps[NodeKey{Type: 1001, Activity: 1}])

	in.Frozen = &PlanFrozen{RunCaps: map[NodeKey][]int64{{Type: 1001, Activity: 1}: {1000}}}
	r, err = Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.Len(t, jobsOf(r, 1001), 5, "the frozen cap of 1000 applies")
}

func TestFrozenValidation(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	k1 := NodeKey{Type: 1001, Activity: 1}
	k8 := NodeKey{Type: 2003, Activity: 8}
	for name, fz := range map[string]PlanFrozen{
		"attempts negative":       {Attempts: map[NodeKey]int64{k8: -1}},
		"attempts too high":       {Attempts: map[NodeKey]int64{k8: maxDemand + 1}},
		"attempts not invention":  {Attempts: map[NodeKey]int64{k1: 3}},
		"run cap zero":            {RunCaps: map[NodeKey][]int64{k1: {0}}},
		"run cap empty":           {RunCaps: map[NodeKey][]int64{k1: {}}},
		"run cap not built":       {RunCaps: map[NodeKey][]int64{k8: {3}}},
		"copy runs zero":          {Blueprints: map[int32]FrozenOwned{2001: {Copies: []FrozenCopy{{Runs: 0}}}}},
		"copy me":                 {Blueprints: map[int32]FrozenOwned{2001: {Copies: []FrozenCopy{{Runs: 1, ME: 11}}}}},
		"copy te":                 {Blueprints: map[int32]FrozenOwned{2001: {Copies: []FrozenCopy{{Runs: 1, TE: -1}}}}},
		"original me":             {Blueprints: map[int32]FrozenOwned{2001: {Original: &FrozenLevels{ME: -1}}}},
		"original te":             {Blueprints: map[int32]FrozenOwned{2001: {Original: &FrozenLevels{TE: 21}}}},
		"blueprint id":            {Blueprints: map[int32]FrozenOwned{0: {}}},
		"blueprint names nothing": {Blueprints: map[int32]FrozenOwned{2001: {}}},
		"original and copies": {Blueprints: map[int32]FrozenOwned{2001: {
			Original: &FrozenLevels{}, Copies: []FrozenCopy{{Runs: 1}}}}},
	} {
		t.Run(name, func(t *testing.T) {
			in := miniInput(Target{1001, 10})
			in.Frozen = &fz
			_, err := Plan(d, in, Snapshots{})
			require.ErrorIs(t, err, ErrBadInput)
		})
	}
}

// TestFrozenValidationNames pins the error names and checks that valid
// frozen blueprints allocate nothing per copy: the name is built only on
// the error path.
func TestFrozenValidationNames(t *testing.T) {
	for want, fz := range map[string]PlanFrozen{
		"frozen.blueprints[2001].copies[1].me 11 out of range 0..10": {Blueprints: map[int32]FrozenOwned{
			2001: {Copies: []FrozenCopy{{Runs: 1}, {Runs: 1, ME: 11}}}}},
		"frozen.blueprints[2001].copies[0].te -1 out of range 0..20": {Blueprints: map[int32]FrozenOwned{
			2001: {Copies: []FrozenCopy{{Runs: 1, TE: -1}}}}},
		"frozen.blueprints[2001].copies[0].runs 0 out of range 1..": {Blueprints: map[int32]FrozenOwned{
			2001: {Copies: []FrozenCopy{{Runs: 0}}}}},
		"frozen.blueprints[2001].original.me -1 out of range 0..10": {Blueprints: map[int32]FrozenOwned{
			2001: {Original: &FrozenLevels{ME: -1}}}},
		"frozen.blueprints[2001].original.te 21 out of range 0..20": {Blueprints: map[int32]FrozenOwned{
			2001: {Original: &FrozenLevels{TE: 21}}}},
	} {
		err := validateFrozen(&fz)
		require.ErrorIs(t, err, ErrBadInput)
		require.Contains(t, err.Error(), want)
	}
	allocs := func(n int) float64 {
		cs := make([]FrozenCopy, n)
		for i := range cs {
			cs[i] = FrozenCopy{Runs: 1, ME: 10, TE: 20}
		}
		fz := &PlanFrozen{Blueprints: map[int32]FrozenOwned{2001: {Copies: cs}}}
		return testing.AllocsPerRun(20, func() { require.NoError(t, validateFrozen(fz)) })
	}
	require.Equal(t, allocs(1), allocs(200), "valid copies must not allocate per copy")
}

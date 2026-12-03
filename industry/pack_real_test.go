//go:build industrypack

package industry_test

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
	"eve-cyno.dev/go/data/industry/embedded"
	"eve-cyno.dev/go/data/industry/golden"
)

func TestRealPackFacts(t *testing.T) {
	d, err := industry.LoadPack(embedded.Pack)
	require.NoError(t, err)
	golden.SkipIfBuildMoved(t, d.SDEBuild())
	require.Equal(t, "3682781_20261110", d.SDEBuild())

	zr, err := gzip.NewReader(bytes.NewReader(embedded.Pack))
	require.NoError(t, err)
	raw, err := io.ReadAll(zr)
	require.NoError(t, err)
	var pk industry.Pack
	require.NoError(t, json.Unmarshal(raw, &pk))
	formulas := 0
	for _, b := range pk.Blueprints {
		for _, a := range b.Acts {
			if a.ID == 11 {
				formulas++
				break
			}
		}
	}
	require.Equal(t, 119, formulas)

	p, ok := d.Producer(11567)
	require.True(t, ok)
	require.Equal(t, industry.ProducerManufacturing, p.Kind)
	require.Equal(t, int32(11568), p.BlueprintID)
	require.Len(t, p.Inputs, 21)
	require.Equal(t, int64(1), p.MaxRuns)

	r, ok := d.Producer(17317)
	require.True(t, ok)
	require.Equal(t, industry.ProducerReaction, r.Kind)
	require.Equal(t, int32(46214), r.BlueprintID)
	require.Equal(t, int64(200), r.OutQty)

	require.True(t, d.Seeded(11568))
	require.False(t, d.Seeded(12006))

	inv, ok := d.Inventor(12006)
	require.True(t, ok)
	require.Equal(t, int32(971), inv.BlueprintID)
	require.Equal(t, int64(2600), inv.ProbE4)

	invs := d.Inventors(45705)
	require.Len(t, invs, 3)
	for i, w := range []struct{ bp, prob int64 }{{30187, 2600}, {30558, 2100}, {30562, 1400}} {
		require.Equal(t, int32(w.bp), invs[i].BlueprintID)
		require.Equal(t, w.prob, invs[i].ProbE4)
	}
	first, ok := d.Inventor(45705)
	require.True(t, ok)
	require.Equal(t, invs[0], first)

	// Rig and structure facts the engine's main risk depends on.
	has := func(typ int32, kind string, attr, filter int32) bool {
		for _, ms := range pk.ModSources {
			if ms.Type == typ && ms.Kind == kind && ms.StructAttr == attr && ms.Filter == filter {
				return true
			}
		}
		return false
	}
	require.True(t, has(37180, "material", 2592, 3), "rig 37180 material 2592 on filter 3")
	require.True(t, has(37180, "time", 2591, 3), "rig 37180 time 2591 on filter 3")
	rows := map[int32]map[string]int{}
	for _, ms := range pk.ModSources {
		if rows[ms.Type] == nil {
			rows[ms.Type] = map[string]int{}
		}
		rows[ms.Type][ms.Kind]++
	}
	require.Equal(t, 4, rows[43704]["material"])
	require.Equal(t, 4, rows[43704]["time"])
	var f3 *industry.Filter
	for i := range pk.Filters {
		if pk.Filters[i].ID == 3 {
			f3 = &pk.Filters[i]
		}
	}
	require.NotNil(t, f3)
	require.ElementsMatch(t, []int32{6, 32}, f3.Categories)

	v, ok := d.AttrE4(35827, 2600)
	require.True(t, ok)
	require.Equal(t, int64(9900), v)
	v, ok = d.AttrE4(46496, 2357)
	require.True(t, ok)
	require.Equal(t, int64(11000), v)
	_, ok = d.AttrE4(46496, 2355)
	require.False(t, ok)
}

// TestRealPackHashPinned: a pack that changes for the same SDE build fails here.
func TestRealPackHashPinned(t *testing.T) {
	d, err := industry.LoadPack(embedded.Pack)
	require.NoError(t, err)
	golden.SkipIfBuildMoved(t, d.SDEBuild())
	require.Equal(t, golden.PinnedPackSHA, d.SHA256(),
		"the pack JSON changed for SDE build %s; if intended, update PinnedPackSHA", golden.PinnedSDEBuild)
}

func TestRealGraphCounts(t *testing.T) {
	d, err := industry.LoadPack(embedded.Pack)
	require.NoError(t, err)
	pinned := golden.Pinned(d.SDEBuild())

	type want struct {
		name                       string
		target                     int32
		pi                         industry.PIPolicy
		man, rea, sch, leaves, typ int // -1 = not asserted
		depth                      int
	}
	cases := []want{
		{"Avatar planned", 11567, industry.PIPlanned, 33, 33, 68, 72, 206, 9},
		{"Avatar bought", 11567, industry.PIBought, 33, 33, 0, 81, 147, 6},
		{"Nyx planned", 23913, industry.PIPlanned, 30, 33, 62, 72, 197, 9},
		{"Nyx bought", 23913, industry.PIBought, -1, -1, 0, -1, 142, 6},
		{"Ishtar planned", 12005, industry.PIPlanned, 14, 26, 13, 39, 92, 8},
		{"Ishtar bought", 12005, industry.PIBought, -1, -1, 0, -1, 78, 5},
		{"Fermionic planned", 17317, industry.PIPlanned, -1, -1, -1, -1, 38, 6},
		{"Fermionic bought", 17317, industry.PIBought, -1, -1, -1, -1, 24, 3},
	}
	for _, w := range cases {
		g, err := industry.Expand(d, []industry.Target{{TypeID: w.target, Quantity: 1}}, industry.ExpandOptions{PI: w.pi})
		require.NoError(t, err, w.name)
		c := g.Counts()
		t.Logf("%s: %+v", w.name, c)
		// Invariants, any build: a target expands to a non-empty graph with at least one leaf.
		require.Positive(t, c.Types, w.name)
		require.Positive(t, c.Leaves, w.name)
		require.Positive(t, c.Depth, w.name)
		eq := func(field string, want, got int) {
			if pinned && want >= 0 {
				require.Equal(t, want, got, "%s %s", w.name, field)
			}
		}
		eq("manufacturing", w.man, c.Manufacturing)
		eq("reactions", w.rea, c.Reactions)
		eq("schematics", w.sch, c.Schematics)
		eq("leaves", w.leaves, c.Leaves)
		eq("types", w.typ, c.Types)
		eq("depth", w.depth, c.Depth)
	}

	g, err := industry.Expand(d, []industry.Target{{TypeID: 11567, Quantity: 1}}, industry.ExpandOptions{PI: industry.PIPlanned})
	require.NoError(t, err)
	var market []int32
	for _, n := range g.Nodes {
		if n.MarketOnly {
			market = append(market, n.TypeID)
		}
	}
	if pinned {
		require.ElementsMatch(t, []int32{57442, 57443, 57444, 57445, 57446, 57447, 57448, 57449, 57451, 57452}, market)
	}

	g, err = industry.Expand(d, []industry.Target{{11567, 1}, {23913, 1}, {12005, 10}},
		industry.ExpandOptions{PI: industry.PIPlanned, Invention: true})
	require.NoError(t, err)
	c := g.Counts()
	t.Logf("three-target set with invention: %+v", c)
	require.Positive(t, c.Types)
	if pinned {
		require.GreaterOrEqual(t, c.Types, 206)
		require.LessOrEqual(t, c.Types, 206+197+92)
	}
	golden.SkipIfBuildMoved(t, d.SDEBuild()) // visible line when the pinned counts above were not checked
}

// TestRealThukkerRigBonuses pins the engine's reading of the Thukker rigs, whose
// bonus is attribute 2653 (-3.7) on 2559 and 2658, and 2594 (-2.0) on 2557.
// Hand-derived from the SDE: effect 6887 on 45544, 6824 and 6890 on 45640.
func TestRealThukkerRigBonuses(t *testing.T) {
	d, err := industry.LoadPack(embedded.Pack)
	require.NoError(t, err)
	golden.SkipIfBuildMoved(t, d.SDEBuild())
	bonus := func(product, rig int32) []int64 {
		var out []int64
		for _, m := range d.ApplicableRigs(product, 1) {
			if m.RigTypeID == rig && m.Kind == "material" {
				out = append(out, m.BonusE4)
			}
		}
		return out
	}
	require.Equal(t, []int64{-37000}, bonus(21017, 45544), "capital component, filter 13, 2559 by 2653")
	require.Equal(t, []int64{-20000}, bonus(11457, 45640), "component, filter 14, 2557 by 2594")
	require.Equal(t, []int64{-37000}, bonus(29039, 45640), "advanced capital component, filter 15, 2658 by 2653")
	require.Empty(t, bonus(21017, 45640))
}

func TestRealRigApplicability(t *testing.T) {
	d, err := industry.LoadPack(embedded.Pack)
	require.NoError(t, err)
	pinned := golden.Pinned(d.SDEBuild())
	rigIDs := func(ms []industry.RigMatch, kind string) []int32 {
		var out []int32
		for _, m := range ms {
			if m.Kind == kind {
				out = append(out, m.RigTypeID)
			}
		}
		return out
	}
	// Pinned: which rig ids apply to which products is a fact of one SDE build.
	for _, id := range []int32{11567, 23913} {
		if !pinned {
			break
		}
		mats := rigIDs(d.ApplicableRigs(id, 1), "material")
		require.Contains(t, mats, int32(37180), "type %d", id)
		require.Contains(t, mats, int32(37181), "type %d", id)
		require.NotContains(t, mats, int32(37173), "type %d", id)
	}
	if pinned {
		require.Contains(t, rigIDs(d.ApplicableRigs(21017, 1), "material"), int32(43704))
	}
	for _, m := range d.ApplicableRigs(21017, 1) {
		if pinned && m.RigTypeID == 43704 {
			require.Equal(t, int32(13), m.FilterID)
		}
	}

	noRig, reactions := 0, 0
	for _, tc := range []struct {
		name   string
		target int32
	}{{"Avatar", 11567}, {"Nyx", 23913}} {
		g, err := industry.Expand(d, []industry.Target{{TypeID: tc.target, Quantity: 1}}, industry.ExpandOptions{PI: industry.PIPlanned})
		require.NoError(t, err)
		type key struct {
			t int32
			k industry.NodeKind
		}
		seen := map[key]bool{}
		for _, n := range g.Nodes {
			if n.Kind != industry.KindManufacturing && n.Kind != industry.KindReaction {
				continue
			}
			if seen[key{n.TypeID, n.Kind}] {
				continue
			}
			seen[key{n.TypeID, n.Kind}] = true
			act := int8(1)
			if n.Kind == industry.KindReaction {
				act = 11
			}
			tr, ok := d.Type(n.TypeID)
			require.True(t, ok, "type row %d", n.TypeID)
			var rigs []int32
			has := map[int32]bool{}
			for _, m := range d.ApplicableRigs(n.TypeID, act) {
				if m.Kind == "material" && !has[m.RigTypeID] {
					has[m.RigTypeID] = true
					rigs = append(rigs, m.RigTypeID)
				}
			}
			t.Logf("RIGS %s %d %s %d %v", tc.name, n.TypeID, tr.Name, tr.Group, rigs)
			// Invariant, any build: every reaction node has the reaction material rig.
			if n.Kind == industry.KindReaction {
				reactions++
				require.True(t, has[46496], "reaction node %d %s lacks rig 46496", n.TypeID, tr.Name)
			}
			if !has[37180] && !has[37181] && !has[43704] && !has[43705] && !has[46496] {
				noRig++
			}
		}
	}
	require.Positive(t, reactions, "the reaction invariant must not be vacuous")
	t.Logf("reaction nodes checked: %d", reactions)
	t.Logf("NORIG nodes with none of 37180 37181 43704 43705 46496: %d", noRig)
	golden.SkipIfBuildMoved(t, d.SDEBuild()) // visible line when the pinned rig ids were not checked
}

func realPlan(t *testing.T, d *industry.Data, in industry.PlanInput) *industry.PlanResult {
	t.Helper()
	r, err := industry.Plan(d, in, industry.Snapshots{})
	require.NoError(t, err)
	return r
}

func buyQty(r *industry.PlanResult, typ int32) int64 {
	for _, b := range r.BuyList {
		if b.TypeID == typ {
			return b.Quantity
		}
	}
	return -1
}

func inQty(j industry.PlanJob, typ int32) int64 {
	for _, q := range j.Inputs {
		if q.TypeID == typ {
			return q.Quantity
		}
	}
	return -1
}

func TestRealPlanGoldens(t *testing.T) {
	d, err := industry.LoadPack(embedded.Pack)
	require.NoError(t, err)
	golden.SkipIfBuildMoved(t, d.SDEBuild())

	npc := industry.Facility{Security: "high"}
	t1Man := industry.Facility{StructureTypeID: 35827, RigTypeIDs: []int32{37180, 43704}, Security: "null"}
	t1Rea := industry.Facility{StructureTypeID: 35836, RigTypeIDs: []int32{46496}, Security: "null"}
	skills := industry.Skills{Industry: 5, AdvancedIndustry: 5, Reactions: 5}
	base := func(pi industry.PIPolicy, ts ...industry.Target) industry.PlanInput {
		return industry.PlanInput{Targets: industry.TargetInputs(ts...), PI: pi, Manufacturing: npc, Reactions: industry.Facility{Security: "null"}}
	}
	t1 := func(in industry.PlanInput) industry.PlanInput {
		in.Manufacturing, in.Reactions, in.Skills = t1Man, t1Rea, skills
		return in
	}
	cross := func(name string, want, got int64) {
		t.Logf("CROSSCHECK %s want=%d got=%d", name, want, got)
	}

	// Avatar, PI bought, ME 0, no bonus, no split.
	avatar := realPlan(t, d, base(industry.PIBought, industry.Target{TypeID: 11567, Quantity: 1}))
	require.Equal(t, int64(1114652000), buyQty(avatar, 35))
	require.Equal(t, 66, avatar.Totals.Jobs)
	require.Equal(t, int64(11723), avatar.Totals.ManufacturingRuns)
	require.Equal(t, int64(27978), avatar.Totals.ReactionRuns)

	for _, pad := range []bool{false, true} {
		in := base(industry.PIPlanned, industry.Target{TypeID: 11567, Quantity: 1})
		in.Pad = pad
		raw, err := json.Marshal(realPlan(t, d, in))
		require.NoError(t, err)
		t.Logf("SIZE avatar planned pad=%v bytes=%d", pad, len(raw))
	}

	// Avatar, PI planned.
	avatarPI := realPlan(t, d, base(industry.PIPlanned, industry.Target{TypeID: 11567, Quantity: 1}))
	require.Equal(t, int64(1817861), avatarPI.Totals.SchematicCycles)
	require.Equal(t, int64(1114652000), buyQty(avatarPI, 35))

	// Capital Armor Plates.
	var oma int32
	for _, tr := range func() []industry.TypeRow {
		zr, _ := gzip.NewReader(bytes.NewReader(embedded.Pack))
		raw, _ := io.ReadAll(zr)
		var pk industry.Pack
		require.NoError(t, json.Unmarshal(raw, &pk))
		return pk.Types
	}() {
		if tr.Name == "Organic Mortar Applicators" {
			oma = tr.ID
		}
	}
	require.NotZero(t, oma)
	cap := t1(base(industry.PIBought, industry.Target{TypeID: 21017, Quantity: 40}))
	cap.ME, cap.TE = 10, 20
	cp := realPlan(t, d, cap)
	var capJobs []industry.PlanJob
	for _, jb := range cp.Jobs {
		if jb.TypeID == 21017 {
			capJobs = append(capJobs, jb)
		}
	}
	require.Len(t, capJobs, 1)
	j := capJobs[0]
	require.Equal(t, int64(40), j.Runs)
	require.Equal(t, int64(5377542), inQty(j, 35))
	require.Equal(t, int64(10517), inQty(j, 40))
	require.Equal(t, int64(171), inQty(j, oma))
	require.Equal(t, int64(141353), j.Seconds)

	// Fermionic Condensates.
	fc := realPlan(t, d, t1(base(industry.PIBought, industry.Target{TypeID: 17317, Quantity: 20000})))
	var top industry.PlanJob
	for _, jb := range fc.Jobs {
		if jb.TypeID == 17317 {
			top = jb
		}
	}
	require.Equal(t, int64(100), top.Runs)
	fuel := 0
	nine := 0
	for _, q := range top.Inputs {
		switch q.Quantity {
		case 9780:
			nine++
		case 489:
			fuel++
		}
	}
	require.Equal(t, 4, nine, "four intermediates of 9,780: %+v", top.Inputs)
	require.Equal(t, 1, fuel, "one fuel-block input of 489: %+v", top.Inputs)

	// 10 Ishtar with invention.
	ish := t1(base(industry.PIPlanned, industry.Target{TypeID: 12005, Quantity: 10}))
	ish.ME, ish.TE = 10, 20
	ish.Invention = industry.InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
	ir := realPlan(t, d, ish)
	var inv *industry.PlanNode
	for i := range ir.Nodes {
		if ir.Nodes[i].TypeID == 12006 && ir.Nodes[i].Kind == industry.KindInvention {
			inv = &ir.Nodes[i]
		}
	}
	require.NotNil(t, inv)
	require.Equal(t, industry.PlanInventionInfo{ProbNum: 91, ProbDen: 240, Copies: 10, Attempts: 27}, *inv.Invention)
	invJobs := 0
	for _, jb := range ir.Jobs {
		if jb.Activity == 8 {
			invJobs++
			for _, q := range jb.Inputs {
				if q.TypeID != 971 {
					require.Equal(t, int64(72), q.Quantity, "datacore %d", q.TypeID)
				}
			}
		}
		if jb.TypeID == 12005 {
			require.Equal(t, int64(2), jb.ME)
		}
	}
	// 27 attempts, copy limit 10: 3 copies of 9, one invention job each, 72 of
	// each datacore a job (8 x 9) and 216 in all.
	require.Equal(t, 3, invJobs)

	// CROSSCHECK lines: logged, never failing.
	me10 := func(in industry.PlanInput) industry.PlanInput { in.ME = 10; return in }
	a10 := realPlan(t, d, me10(base(industry.PIBought, industry.Target{TypeID: 11567, Quantity: 1})))
	cross("avatar-me10-nobonus-pyerite", 902868200, buyQty(a10, 35))
	a10t := realPlan(t, d, me10(t1(base(industry.PIBought, industry.Target{TypeID: 11567, Quantity: 1}))))
	cross("avatar-me10-t1null-pyerite", 813172533, buyQty(a10t, 35))
	sp := me10(t1(base(industry.PIBought, industry.Target{TypeID: 11567, Quantity: 1})))
	sp.Split = industry.SplitPolicy{MaxProductionLimit: true}
	a10s := realPlan(t, d, sp)
	cross("avatar-me10-t1null-maxprod-jobs", 212, int64(a10s.Totals.Jobs))
	nyx := realPlan(t, d, base(industry.PIPlanned, industry.Target{TypeID: 23913, Quantity: 1}))
	cross("nyx-me0-schematic-cycles", 388616, nyx.Totals.SchematicCycles)
	ish0 := realPlan(t, d, base(industry.PIPlanned, industry.Target{TypeID: 12005, Quantity: 1}))
	cross("ishtar-me0-schematic-cycles", 681, ish0.Totals.SchematicCycles)
}

// TestRealIshtarCopyNode: the Ishtar T2 blueprint 12006 is invented from the T1
// blueprint 971, so the graph holds the invention node (12006, 8) and the copy
// node (971, 5), and 971 is never a leaf.
func TestRealIshtarCopyNode(t *testing.T) {
	d, err := industry.LoadPack(embedded.Pack)
	require.NoError(t, err)
	golden.SkipIfBuildMoved(t, d.SDEBuild())
	g, err := industry.Expand(d, []industry.Target{{TypeID: 12005, Quantity: 1}},
		industry.ExpandOptions{PI: industry.PIPlanned, Invention: true})
	require.NoError(t, err)
	has := map[industry.NodeKey]industry.NodeKind{}
	for _, n := range g.Nodes {
		has[n.Key()] = n.Kind
	}
	depth := map[industry.NodeKey]int{}
	for _, n := range g.Nodes {
		depth[n.Key()] = n.Depth
	}
	require.Equal(t, industry.KindInvention, has[industry.NodeKey{Type: 12006, Activity: industry.ActInvention}])
	require.Equal(t, depth[industry.NodeKey{Type: 12006, Activity: industry.ActInvention}]+1,
		depth[industry.NodeKey{Type: 971, Activity: industry.ActCopy}], "the copy node sits one below the invention node")
	require.Equal(t, industry.KindCopy, has[industry.NodeKey{Type: 971, Activity: industry.ActCopy}])
	_, leaf := has[industry.NodeKey{Type: 971}]
	require.False(t, leaf, "the T1 original is a blueprint requirement, not a buy line")
}

// Avatar x 100,001 with the production limit: the Avatar blueprint allows one
// run per job, so the node would need 100,001 jobs, one over the limit. The
// plan keeps going (ruling 1): one blocking job_limit warning on the Avatar,
// no Avatar job, nothing below it demanded, and incomplete totals.
func TestRealAvatarJobLimit(t *testing.T) {
	d, err := industry.LoadPack(embedded.Pack)
	require.NoError(t, err)
	golden.SkipIfBuildMoved(t, d.SDEBuild())
	pr, ok := d.Producer(11567)
	require.True(t, ok)
	require.Equal(t, int64(1), pr.MaxRuns)
	in := industry.PlanInput{Targets: industry.TargetInputs(industry.Target{TypeID: 11567, Quantity: 100_001}),
		PI: industry.PIBought, Manufacturing: industry.Facility{Security: "high"},
		Reactions: industry.Facility{Security: "null"}, Split: industry.SplitPolicy{MaxProductionLimit: true}}
	r := realPlan(t, d, in)
	var blocking []industry.PlanWarning
	for _, w := range r.Warnings {
		if w.Severity == industry.SeverityBlocking {
			blocking = append(blocking, w)
		}
	}
	require.Len(t, blocking, 1, "%+v", blocking)
	require.Equal(t, "job_limit", blocking[0].Code)
	require.Equal(t, int32(11567), blocking[0].TypeID)
	require.Contains(t, blocking[0].Detail, "100001 jobs")
	require.True(t, r.Totals.Incomplete)
	require.Empty(t, r.Jobs)
	require.Empty(t, r.BuyList)
	require.Zero(t, r.Totals.ManufacturingRuns)
	// The edge itself (exactly maxJobsPerNode jobs, not blocked) is left to
	// the mini pack: a real plan of 100,000 Avatar jobs is too slow here.
}

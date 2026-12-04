//go:build industrypack

package industry_test

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
	"eve-cyno.dev/go/data/industry/embedded"
	"eve-cyno.dev/go/data/industry/golden"
)

// updateLayer7 is the package's -update flag (shapes_test.go): one test
// binary registers it once.
var updateLayer7 = update

// The facility types of the golden setups (SDE type ids).
const (
	l7Raitaru int32 = 35825
	l7Azbel   int32 = 35826
	l7Sotiyo  int32 = 35827
	l7Tatara  int32 = 35836
)

// layer7Cases are the five golden plans. The inputs are the shared settings
// of stop-and-ask S12: every skill at 5, PI bought, the default (build)
// policy, no rigs, all facilities in null security space; a Sotiyo (with the
// supercapital shipyard) for the supercapitals, an Azbel (with 35881) for the
// capital, a Raitaru for the rest, a Tatara for the reactions.
//
// A plan has one Manufacturing facility, so the components of each target are
// built in that target's facility: the Avatar and Nyx components in the Sotiyo
// (time factor 0.70), the Revelation ones in the Azbel. The material factor of
// the three Upwell sizes is the same 0.99, so the facility choice moves only
// job times, not quantities.
func layer7Cases() []struct {
	name string
	in   industry.PlanInput
} {
	skills := industry.Skills{Industry: 5, AdvancedIndustry: 5, Reactions: 5, Science: 5, Research: 5, Metallurgy: 5, Levels: l7TimeSkillLevels()}
	mk := func(typ int32, qty int64, mfg int32) industry.PlanInput {
		in := industry.PlanInput{
			Targets:       []industry.TargetInput{{TypeID: typ, Quantity: qty}},
			PI:            industry.PIBought,
			Manufacturing: industry.Facility{StructureTypeID: mfg, Security: "null"},
			Reactions:     industry.Facility{StructureTypeID: l7Tatara, Security: "null"},
			Skills:        skills,
		}
		if mfg == l7Sotiyo {
			in.Manufacturing.SovUpgradeConfirmed = true
		}
		return in
	}
	ish := mk(12005, 10, l7Raitaru)
	ish.Invention = industry.InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
	return []struct {
		name string
		in   industry.PlanInput
	}{
		{"avatar", mk(11567, 1, l7Sotiyo)},
		{"nyx", mk(23913, 1, l7Sotiyo)},
		{"revelation", mk(19720, 1, l7Azbel)},
		{"ishtar", ish},
		{"fermionic", mk(17317, 20000, l7Raitaru)},
	}
}

// l7TimeSkillLevels puts every skill that carries a manufacturing time bonus
// (the Tech II construction and science skills, SDE attribute 1982) at 5: the
// "every skill at 5" of the golden settings.
func l7TimeSkillLevels() map[int32]int64 {
	zr, err := gzip.NewReader(bytes.NewReader(embedded.Pack))
	if err != nil {
		panic(err)
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		panic(err)
	}
	var pk industry.Pack
	if err := json.Unmarshal(raw, &pk); err != nil {
		panic(err)
	}
	out := map[int32]int64{}
	for _, bp := range pk.Blueprints {
		for _, a := range bp.Acts {
			for _, ts := range a.TimeSkills {
				out[ts.Type] = 5
			}
		}
	}
	return out
}

// l7FirstDiff is "" when want and got are equal, else the first line where
// they differ (1-based), both sides.
func l7FirstDiff(want, got []byte) string {
	if bytes.Equal(want, got) {
		return ""
	}
	wl := bytes.Split(want, []byte("\n"))
	gl := bytes.Split(got, []byte("\n"))
	for i := 0; ; i++ {
		var w, g []byte
		if i < len(wl) {
			w = wl[i]
		}
		if i < len(gl) {
			g = gl[i]
		}
		if i >= len(wl) || i >= len(gl) || !bytes.Equal(w, g) {
			return fmt.Sprintf("first difference at line %d: want %q, got %q (want %d lines, got %d)", i+1, w, g, len(wl), len(gl))
		}
	}
}

func l7JSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.MarshalIndent(v, "", "  ")
	require.NoError(t, err)
	return append(raw, '\n')
}

// Oracle layer 7 (spec 13): the five golden plans of the pinned SDE build,
// byte for byte. testdata/goldens/<build>/<name>.input.json is the request
// and <name>.plan.json the engine output pinned for it; -update rewrites the
// plan files (the inputs are written by the test, from layer7Cases, too).
func TestLayer7(t *testing.T) {
	d, err := industry.LoadPack(embedded.Pack)
	require.NoError(t, err)
	golden.SkipIfBuildMoved(t, d.SDEBuild())
	dir := filepath.Join("testdata", "goldens", golden.PinnedSDEBuild)
	if *updateLayer7 {
		require.NoError(t, os.MkdirAll(dir, 0o755))
	}
	for _, c := range layer7Cases() {
		t.Run(c.name, func(t *testing.T) {
			inPath := filepath.Join(dir, c.name+".input.json")
			planPath := filepath.Join(dir, c.name+".plan.json")
			inRaw := l7JSON(t, c.in)
			r := realPlan(t, d, c.in)
			planRaw := l7JSON(t, r)
			if *updateLayer7 {
				require.NoError(t, os.WriteFile(inPath, inRaw, 0o644))
				require.NoError(t, os.WriteFile(planPath, planRaw, 0o644))
			}
			wantIn, err := os.ReadFile(inPath)
			require.NoError(t, err, "missing golden input; run go test -tags industrypack ./industry -run Layer7 -update")
			if diff := l7FirstDiff(wantIn, inRaw); diff != "" {
				t.Fatalf("%s differs from the case in layer7Cases: %s", inPath, diff)
			}
			// The pinned input, decoded, plans to the pinned plan.
			var in industry.PlanInput
			require.NoError(t, json.Unmarshal(wantIn, &in))
			wantPlan, err := os.ReadFile(planPath)
			require.NoError(t, err, "missing golden plan; run with -update")
			if diff := l7FirstDiff(wantPlan, l7JSON(t, realPlan(t, d, in))); diff != "" {
				t.Fatalf("%s differs: %s; if the change is intended, run with -update and review the diff", planPath, diff)
			}

			for _, w := range r.Warnings {
				require.NotEqual(t, industry.SeverityBlocking, w.Severity, "blocking warning in a golden: %+v", w)
			}
			require.False(t, r.Totals.Incomplete)
			layer7Extras(t, c.name, r)
		})
	}
}

func layer7Extras(t *testing.T, name string, r *industry.PlanResult) {
	t.Helper()
	// The supercapital and capital totals, read from the goldens and matched
	// by the T29 reviewer's independent recompute of all five plans (zero
	// mismatches); pinned here so a regenerated golden cannot move them
	// silently. Pyerite is the buy-list quantity of type 35.
	totals := func(pyerite int64, jobs int, mfgRuns, reaRuns int64) {
		t.Helper()
		require.Equal(t, pyerite, buyQty(r, 35), "pyerite to buy")
		require.Equal(t, jobs, r.Totals.Jobs, "jobs")
		require.Equal(t, mfgRuns, r.Totals.ManufacturingRuns, "manufacturing runs")
		require.Equal(t, reaRuns, r.Totals.ReactionRuns, "reaction runs")
	}
	switch name {
	case "avatar":
		totals(1092664844, 66, 11591, 27461)
	case "nyx":
		totals(145598518, 63, 4152, 10293)
	case "revelation":
		totals(7805276, 64, 471, 802)
	case "ishtar":
		var ishJobs int
		for _, j := range r.Jobs {
			if j.TypeID == 12005 && j.Activity == 1 {
				ishJobs++
				require.Equal(t, int64(2), j.ME, "the invented blueprint without a decryptor is ME 2")
			}
		}
		require.Equal(t, 10, ishJobs)
		var inv *industry.PlanNode
		var cp *industry.PlanNode
		for i := range r.Nodes {
			switch {
			case r.Nodes[i].TypeID == 12006 && r.Nodes[i].Kind == industry.KindInvention:
				inv = &r.Nodes[i]
			case r.Nodes[i].TypeID == 971 && r.Nodes[i].Kind == industry.KindCopy:
				cp = &r.Nodes[i]
			}
		}
		require.NotNil(t, inv)
		require.NotNil(t, cp)
		require.Equal(t, int64(27), inv.Invention.Attempts)
		require.Equal(t, int64(10), inv.Invention.Copies)
		var copyRuns []int64
		for _, j := range copyJobs(r) {
			copyRuns = append(copyRuns, j.Runs)
		}
		require.Equal(t, []int64{9, 9, 9}, copyRuns, "3 copies of 9 runs")
		cores := 0
		for _, j := range inventionJobs(r) {
			for _, q := range j.Inputs {
				if q.TypeID != 971 {
					cores++
					require.Equal(t, int64(72), q.Quantity, "datacore %d a job", q.TypeID)
				}
			}
		}
		require.Equal(t, 6, cores, "two datacores a job, three jobs")
		require.Equal(t, int64(216), buyQty(r, 20410), "datacores 216 each")
		require.Equal(t, int64(216), buyQty(r, 20424), "datacores 216 each")
	case "fermionic":
		var top industry.PlanJob
		for _, jb := range r.Jobs {
			if jb.TypeID == 17317 {
				top = jb
			}
		}
		require.Equal(t, int64(100), top.Runs)
		// No rigs, so no material bonus: formula 46214 takes 100 of each of
		// the four intermediates a run (10,000 in 100 runs) and 5 fuel blocks
		// a run (500), and the fuel block is asserted by its type id. (The
		// 9,780 and 489 of TestRealPlanGoldens are the 0.978 rig bonus.)
		want := map[int32]int64{16663: 10000, 16668: 10000, 17769: 10000, 17960: 10000, 4247: 500}
		got := map[int32]int64{}
		for _, q := range top.Inputs {
			got[q.TypeID] = q.Quantity
		}
		require.Equal(t, want, got)
	}
}

// The bought-policy regression of the Avatar and the other hand-derived
// real-pack plans (moved here from pack_real_test.go; the settings differ from
// the golden inputs on purpose: NPC station, ME 0, no skills).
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

	{
		in := base(industry.PIPlanned, industry.Target{TypeID: 11567, Quantity: 1})
		raw, err := json.Marshal(realPlan(t, d, in))
		require.NoError(t, err)
		t.Logf("SIZE avatar planned bytes=%d", len(raw))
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

// TestLayer7BuyCost prices every node type of the five golden plans at 1.00
// ISK (top of book) and checks that every node a market can sell, the leaves
// and the built types, has a buyCost: its net need at that price. Invention,
// copy and research nodes make blueprints and research, not market goods, and
// have none.
func TestLayer7BuyCost(t *testing.T) {
	d, err := industry.LoadPack(embedded.Pack)
	require.NoError(t, err)
	golden.SkipIfBuildMoved(t, d.SDEBuild())
	for _, c := range layer7Cases() {
		t.Run(c.name, func(t *testing.T) {
			bare := realPlan(t, d, c.in)
			prices := map[int32]industry.PriceEntry{}
			for _, n := range bare.Nodes {
				prices[n.TypeID] = industry.PriceEntry{Unit: 100}
			}
			r, err := industry.Plan(d, c.in, industry.Snapshots{Prices: prices})
			require.NoError(t, err)
			require.Equal(t, len(bare.Nodes), len(r.Nodes), "prices do not change the graph")
			priced := 0
			for _, n := range r.Nodes {
				switch n.Kind {
				case industry.KindInvention, industry.KindCopy, industry.KindResearch:
					require.Nil(t, n.BuyCost, "%s", n.Key)
					continue
				}
				require.NotNil(t, n.BuyCost, "%s", n.Key)
				net := n.Demand - n.Stock - n.WIP
				require.Equal(t, net*100, *n.BuyCost, "%s", n.Key)
				priced++
			}
			require.Positive(t, priced)
		})
	}
}

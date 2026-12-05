package industry

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"math/rand"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Oracle layer 5 (spec 13): properties of the plan on the mini fixture and a
// generated PlanInput, plus FuzzPlan. The fixture is testdata/mini.json, so the
// file builds and runs without the industrypack tag.

// l5Src is the source of the generator's choices: a seeded PRNG for the
// properties, the bytes of a fuzz input for FuzzPlan.
type l5Src interface{ intn(n int) int }

type l5Rand struct{ r *rand.Rand }

func (s l5Rand) intn(n int) int { return s.r.Intn(n) }

// l5Bytes reads choices from the fuzz bytes and yields 0 once they run out, so
// every byte string is a valid input.
type l5Bytes struct {
	b []byte
	i int
}

func (s *l5Bytes) intn(n int) int {
	if s.i >= len(s.b) {
		return 0
	}
	v := int(s.b[s.i])
	s.i++
	return v % n
}

func l5Pick[T any](s l5Src, xs ...T) T { return xs[s.intn(len(xs))] }

// Mini fixture ids: products 1001..1003, reaction 1101, PI 1201, raw
// materials 3001..3006 and 57442 (market only).
var (
	l5Products = []int32{1001, 1002, 1003, 1101, 1201}
	l5Types    = []int32{1001, 1002, 1003, 1101, 1201, 3001, 3002, 3003, 3004, 3005, 3006, 57442}
	l5Keys     = []NodeKey{{1001, 1}, {1002, 1}, {1003, 1}, {1101, 11}, {1201, 0}, {3001, 0}, {2003, 1}}
)

// l5Gen builds one input and snapshot. wild lets it reach for the bad inputs
// that Plan must refuse with an error, never a panic; a tame input is always
// valid and small enough to plan in full. tame also leaves out prices and the
// cheapest policy, whose build or buy flips are not monotone in the quantity.
func l5Gen(s l5Src, wild bool) (PlanInput, Snapshots) {
	var in PlanInput
	nt := 1 + s.intn(3)
	for i := 0; i < nt; i++ {
		q := int64(l5Pick(s, 1, 2, 3, 7, 40, 100, 427, 1000))
		if wild && s.intn(6) == 0 {
			q = l5Pick(s, q, 0, -5, 1_000_000_000, 1_000_000_000_000_000, 1<<62)
		}
		typ := l5Pick(s, l5Products...)
		if wild && s.intn(8) == 0 {
			typ = l5Pick(s, int32(0), 999999, 3001, 2001)
		}
		goal := l5Pick(s, GoalBuild, GoalBuild, GoalKeep, TargetGoal(""))
		in.Targets = append(in.Targets, TargetInput{TypeID: typ, Quantity: q, Goal: goal})
	}
	in.PI = l5Pick(s, PIPlanned, PIBought, PIPolicy(""))
	if wild {
		in.DefaultPolicy = l5Pick(s, PolicyBuild, PolicyBuy, PolicyCheapest, Policy(""), Policy("nonsense"))
	} else {
		in.DefaultPolicy = l5Pick(s, PolicyBuild, PolicyBuild, PolicyBuy, Policy(""))
	}
	if n := s.intn(4); n > 0 {
		in.Decisions = map[NodeKey]NodeDecision{}
		for i := 0; i < n; i++ {
			in.Decisions[l5Pick(s, l5Keys...)] = NodeDecision{
				Choice: l5Pick(s, ChoiceBuild, ChoiceBuy, ChoiceStock, Choice("")),
				Pinned: s.intn(2) == 0, DecidedBy: l5Pick(s, "user", "default", "assist")}
		}
	}
	in.ME = int64(s.intn(11))
	in.TE = int64(s.intn(21))
	if wild && s.intn(6) == 0 {
		in.ME = l5Pick(s, int64(-1), 11, 1000)
	}
	in.Split = SplitPolicy{MaxProductionLimit: s.intn(2) == 0, ThirtyDays: s.intn(4) == 0,
		MaxRuns: int64(l5Pick(s, 0, 0, 5, 40)), Jobs: int64(l5Pick(s, 0, 0, 2, 3))}
	if wild && s.intn(6) == 0 {
		in.Split.Jobs = -1
	}
	in.Alpha = s.intn(5) == 0
	in.Manufacturing = Facility{Security: l5Pick(s, "high", "low", "null"), PlaceID: 60003760}
	in.Reactions = Facility{Security: l5Pick(s, "null", "null", "high")}
	if s.intn(2) == 0 {
		in.Manufacturing.StructureTypeID = 6001
		if s.intn(2) == 0 {
			in.Manufacturing.RigTypeIDs = []int32{5001}
		}
	}
	in.Skills = Skills{Industry: int64(s.intn(6)), AdvancedIndustry: int64(s.intn(6)), Reactions: int64(s.intn(6)),
		Science: int64(s.intn(6)), Research: int64(s.intn(6))}
	if s.intn(3) == 0 {
		in.Invention = InventionInput{Enabled: true, Science1: int64(s.intn(6)), Science2: int64(s.intn(6)),
			Encryption: int64(s.intn(6)), DecryptorTypeID: l5Pick(s, int32(0), 7001)}
		if s.intn(3) == 0 {
			in.Invention.ConfidenceE4 = int32(l5Pick(s, 5000, 9000, 9900))
		}
	}
	if s.intn(5) == 0 {
		in.Research = []ResearchRequest{
			{Blueprint: 2001, Activity: int8(l5Pick(s, 3, 4)), FromLevel: 0, ToLevel: int64(1 + s.intn(5))},
			{Blueprint: 2002, Activity: int8(l5Pick(s, 3, 4)), FromLevel: int64(s.intn(3)), ToLevel: int64(1 + s.intn(6))}}
	}
	if s.intn(4) == 0 {
		in.Blueprints = map[int32]BlueprintInput{2001: {ME: int64(s.intn(11)), TE: int64(s.intn(21)), Assumed: true}}
	}
	if s.intn(5) == 0 {
		in.Splits = map[NodeKey]SplitPolicy{l5Pick(s, l5Keys...): {MaxRuns: int64(l5Pick(s, 3, 10))}}
	}
	if s.intn(5) == 0 {
		in.Reserve = &ReserveInput{CountBuilt: s.intn(2) == 0, Reserve: s.intn(2) == 0}
	}
	in.StockPlaces = []int64{60003760}

	var snap Snapshots
	if s.intn(2) == 0 {
		snap.Stock = map[int64]map[int32]int64{60003760: {}}
		for i, n := 0, 1+s.intn(3); i < n; i++ {
			snap.Stock[60003760][l5Pick(s, l5Types...)] = int64(l5Pick(s, 1, 10, 500, 100000))
		}
	}
	if s.intn(3) == 0 {
		snap.Blueprints = []BlueprintSnap{
			{Type: 2001, ME: int64(s.intn(11)), TE: int64(s.intn(21)), Runs: int64(l5Pick(s, 10, 100)), IsCopy: s.intn(2) == 0, Place: 60003760},
			{Type: 2002, ME: int64(s.intn(11)), TE: 0, Runs: 0, Place: 60003760},
		}
	}
	if wild && s.intn(2) == 0 {
		snap.Prices = map[int32]PriceEntry{}
		for i, n := 0, 1+s.intn(4); i < n; i++ {
			e := PriceEntry{Unit: int64(l5Pick(s, 1, 100, 10000)), Source: l5Pick(s, "top", "depth", "own", "")}
			if s.intn(2) == 0 {
				e.Ladder = []PriceStep{{Price: e.Unit + 5, Qty: int64(l5Pick(s, 10, 1000)), OrderID: 2}, {Price: e.Unit, Qty: 10, OrderID: 1}}
			}
			snap.Prices[l5Pick(s, l5Types...)] = e
		}
		if s.intn(2) == 0 {
			snap.AdjustedPrices = map[int32]int64{1001: 500, 3001: 100, 3002: 100, 3003: 100, 3004: 100, 3005: 100, 3006: 100}
			snap.Indices = map[int64]map[int8]int64{0: {1: 200}}
		}
	}
	return in, snap
}

func l5Plan(t testing.TB, d *Data, in PlanInput, snap Snapshots) (*PlanResult, []byte, error) {
	t.Helper()
	r, err := Plan(d, in, snap)
	if err != nil {
		return nil, nil, err
	}
	b, merr := json.Marshal(r)
	require.NoError(t, merr)
	return r, b, nil
}

func l5Blocked(r *PlanResult) bool {
	for _, w := range r.Warnings {
		if w.Severity == SeverityBlocking {
			return true
		}
	}
	return false
}

// l5Invariants holds for the result of every plan that did not error.
func l5Invariants(t testing.TB, r *PlanResult) {
	t.Helper()
	// 4: no job with runs <= 0 or seconds < 0.
	for _, j := range r.Jobs {
		require.Positive(t, j.Runs, "job %s", j.ID)
		require.GreaterOrEqual(t, j.Seconds, int64(0), "job %s", j.ID)
	}
	// 5: a warning that stops a node leaves it with no job.
	stops := map[string]bool{"job_limit": true, "int64_overflow": true, "demand_implausible": true,
		"recipe_cycle": true, "facility_activity_unsupported": true, "supercap_requires_sotiyo": true,
		"capital_requires_35881": true, "reaction_highsec": true, "confidence_unreachable": true, "service_missing": true}
	for _, w := range r.Warnings {
		if w.Severity != SeverityBlocking || !stops[w.Code] || w.TypeID == 0 {
			continue
		}
		// int64_overflow is also raised for fees, the schedule, the buy list
		// and research, none of which removes a job. Only the node blocks say
		// "the node has no job" (plan_jobs.go, plan_demand.go); the others
		// carry a job id or another detail.
		if w.Code == "int64_overflow" && (w.JobID != "" || !strings.Contains(w.Detail, "the node has no job")) {
			continue
		}
		for _, n := range r.Nodes {
			if n.TypeID == w.TypeID && n.Kind != KindResearch {
				require.Empty(t, n.JobIDs, "%s on %d", w.Code, w.TypeID)
			}
		}
		for _, j := range r.Jobs {
			if j.TypeID == w.TypeID && j.Activity != 3 && j.Activity != 4 {
				require.Failf(t, "blocked node has a job", "%s on %d: job %s", w.Code, w.TypeID, j.ID)
			}
		}
	}
	// An invalid research request plans no research job for its blueprint.
	for _, w := range r.Warnings {
		if w.Code == "research_invalid" {
			for _, j := range r.Jobs {
				if (j.Activity == 3 || j.Activity == 4) && j.BlueprintTypeID == w.TypeID {
					require.Failf(t, "invalid research has a job", "blueprint %d: job %s", w.TypeID, j.ID)
				}
			}
		}
	}
	// Stock and WIP of a node are non-negative and never exceed its demand.
	for _, n := range r.Nodes {
		require.GreaterOrEqual(t, n.Stock, int64(0), "node %d", n.TypeID)
		require.GreaterOrEqual(t, n.WIP, int64(0), "node %d", n.TypeID)
		require.LessOrEqual(t, n.Stock+n.WIP, n.Demand, "node %d", n.TypeID)
	}
	// A buy list names each type once; a type is market only at most once.
	seen := map[int32]bool{}
	for _, b := range r.BuyList {
		require.False(t, seen[b.TypeID], "buy list repeats %d", b.TypeID)
		seen[b.TypeID] = true
		require.Positive(t, b.Quantity, "buy line %d", b.TypeID)
	}
	mo := map[int32]int{}
	for _, w := range r.Warnings {
		if w.Code == "market_only" {
			mo[w.TypeID]++
			require.Equal(t, 1, mo[w.TypeID], "market_only twice for %d", w.TypeID)
		}
	}
	// Incomplete holds exactly when a blocking warning stands.
	require.Equal(t, l5Blocked(r), r.Totals.Incomplete, "%+v", r.Warnings)
}

const l5Cases = 400

func l5Each(t *testing.T, wild bool, f func(t *testing.T, d *Data, in PlanInput, snap Snapshots)) {
	d := loadTestPack(t, "mini.json")
	for seed := int64(1); seed <= l5Cases; seed++ {
		in, snap := l5Gen(l5Rand{rand.New(rand.NewSource(seed))}, wild)
		f(t, d, in, snap)
		if t.Failed() {
			t.Logf("seed %d: input %s", seed, l5JSON(in, snap))
			return
		}
	}
}

func l5JSON(in PlanInput, snap Snapshots) string {
	a, _ := json.Marshal(in)
	b, _ := json.Marshal(snap)
	return string(a) + " snap " + string(b)
}

// 4, 5 and the buy-list rules over the generated inputs, wild ones included.
func TestLayer5Invariants(t *testing.T) {
	planned, blocked := 0, 0
	l5Each(t, true, func(t *testing.T, d *Data, in PlanInput, snap Snapshots) {
		r, _, err := l5Plan(t, d, in, snap)
		if err != nil {
			return
		}
		planned++
		if r.Totals.Incomplete {
			blocked++
		}
		l5Invariants(t, r)
	})
	require.Greater(t, planned, l5Cases/4, "the generator must reach real plans")
	require.Positive(t, blocked, "the generator must reach blocked plans")
}

// 1: the plan is a function of the input, not of its order. Targets are
// shuffled and a target is split in two with the quantities summed; the
// blueprint snapshot, the price ladders and the research list are reversed;
// the maps are Go maps, so repeated plans cover their iteration order.
func TestLayer5Permutation(t *testing.T) {
	l5Each(t, true, func(t *testing.T, d *Data, in PlanInput, snap Snapshots) {
		_, a, errA := l5Plan(t, d, in, snap)

		p := in
		p.Targets = nil
		rng := rand.New(rand.NewSource(int64(len(in.Targets)) + in.ME))
		for _, tg := range in.Targets {
			if tg.Quantity >= 2 && tg.Quantity%2 == 0 && rng.Intn(2) == 0 {
				h := tg
				h.Quantity /= 2
				p.Targets = append(p.Targets, h, h)
			} else {
				p.Targets = append(p.Targets, tg)
			}
		}
		rng.Shuffle(len(p.Targets), func(i, j int) { p.Targets[i], p.Targets[j] = p.Targets[j], p.Targets[i] })
		for i, j := 0, len(p.Research)-1; i < j; i, j = i+1, j-1 {
			p.Research = append([]ResearchRequest(nil), p.Research...)
			p.Research[i], p.Research[j] = p.Research[j], p.Research[i]
		}
		ps := snap
		ps.Blueprints = append([]BlueprintSnap(nil), snap.Blueprints...)
		for i, j := 0, len(ps.Blueprints)-1; i < j; i, j = i+1, j-1 {
			ps.Blueprints[i], ps.Blueprints[j] = ps.Blueprints[j], ps.Blueprints[i]
		}
		if snap.Prices != nil {
			ps.Prices = map[int32]PriceEntry{}
			for k, e := range snap.Prices {
				e.Ladder = append([]PriceStep(nil), e.Ladder...)
				for i, j := 0, len(e.Ladder)-1; i < j; i, j = i+1, j-1 {
					e.Ladder[i], e.Ladder[j] = e.Ladder[j], e.Ladder[i]
				}
				ps.Prices[k] = e
			}
		}
		for i := 0; i < 3; i++ {
			_, b, errB := l5Plan(t, d, p, ps)
			require.Equal(t, errA == nil, errB == nil, "%v / %v", errA, errB)
			if errA == nil {
				require.Equal(t, string(a), string(b))
			}
		}
	})
}

// A fee overflow raises a blocking int64_overflow on a type that still has
// its jobs; it is not a node block, and the invariants must accept it.
func TestLayer5FeeOverflowKeepsJobs(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := miniInput(Target{1001, 1_000_000_000})
	snap := Snapshots{AdjustedPrices: map[int32]int64{3001: 1_000_000_000_000_000}}
	r, _, err := l5Plan(t, d, in, snap)
	require.NoError(t, err)
	var w *PlanWarning
	for i := range r.Warnings {
		if r.Warnings[i].Code == "int64_overflow" && r.Warnings[i].TypeID == 1001 {
			w = &r.Warnings[i]
		}
	}
	require.NotNil(t, w, "%+v", r.Warnings)
	require.NotEmpty(t, jobsOf(r, 1001))
	l5Invariants(t, r)
}

func l5Buys(r *PlanResult) map[int32]int64 {
	m := map[int32]int64{}
	for _, b := range r.BuyList {
		m[b.TypeID] = b.Quantity
	}
	return m
}

// 2: doubling every target's quantity never lowers a buy line. Plans where
// either side has a blocking warning are left out, since a blocked node pushes
// no demand.
func TestLayer5DoubleQuantity(t *testing.T) {
	compared := 0
	l5Each(t, false, func(t *testing.T, d *Data, in PlanInput, snap Snapshots) {
		snap.Stock = nil
		snap.Blueprints = nil
		for i := range in.Targets {
			in.Targets[i].Goal = GoalBuild
		}
		a, _, err := l5Plan(t, d, in, snap)
		require.NoError(t, err)
		dbl := in
		dbl.Targets = append([]TargetInput(nil), in.Targets...)
		for i := range dbl.Targets {
			dbl.Targets[i].Quantity *= 2
		}
		b, _, err := l5Plan(t, d, dbl, snap)
		require.NoError(t, err)
		l5Invariants(t, a)
		l5Invariants(t, b)
		if l5Blocked(a) || l5Blocked(b) {
			return
		}
		compared++
		ba, bb := l5Buys(a), l5Buys(b)
		for typ, q := range ba {
			require.GreaterOrEqual(t, bb[typ], q, "type %d", typ)
		}
	})
	require.Greater(t, compared, l5Cases/4)
}

// 3: netting X units of stock of a type lowers that type's buy line by at most
// X, and no buy line grows.
func TestLayer5StockNetting(t *testing.T) {
	compared := 0
	l5Each(t, false, func(t *testing.T, d *Data, in PlanInput, snap Snapshots) {
		snap.Stock = nil
		for i := range in.Targets {
			in.Targets[i].Goal = GoalBuild
		}
		a, _, err := l5Plan(t, d, in, snap)
		require.NoError(t, err)
		l5Invariants(t, a)
		if l5Blocked(a) {
			return
		}
		ba := l5Buys(a)
		for _, typ := range l5Types {
			for _, x := range []int64{1, 50, 100000} {
				s2 := snap
				s2.Stock = stockAt(60003760, typ, x)
				b, _, err := l5Plan(t, d, in, s2)
				require.NoError(t, err)
				l5Invariants(t, b)
				if l5Blocked(b) {
					continue
				}
				compared++
				bb := l5Buys(b)
				for k, q := range bb {
					require.LessOrEqual(t, q, ba[k], "stock of %d x%d raised the buy of %d", typ, x, k)
				}
				require.LessOrEqual(t, ba[typ]-bb[typ], x, "stock of %d x%d", typ, x)
			}
		}
	})
	require.Greater(t, compared, l5Cases)
}

var l5Seeds = [][]byte{
	{}, {0}, {1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20},
	{255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255, 255},
	{2, 4, 1, 3, 5, 2, 7, 1, 0, 3, 3, 1, 2, 4, 6, 8, 1, 9, 2, 5, 7, 7, 7, 7, 7, 7, 7, 7},
	{9, 9, 9, 3, 0, 0, 0, 5, 5, 5, 5, 1, 1, 1, 1, 1, 1, 1, 2, 2, 2, 2, 2, 2, 2, 2},
	{3, 1, 4, 1, 5, 9, 2, 6, 5, 3, 5, 8, 9, 7, 9, 3, 2, 3, 8, 4, 6, 2, 6, 4, 3, 3, 8, 3},
	{0, 4, 0, 0, 3, 1, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 1, 1, 1, 1, 1},
}

// 6: Plan never panics, on any input the generator reaches; when it plans, the
// invariants hold.
func FuzzPlan(f *testing.F) {
	raw, err := os.ReadFile("testdata/mini.json")
	require.NoError(f, err)
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, err = zw.Write(raw)
	require.NoError(f, err)
	require.NoError(f, zw.Close())
	d, err := LoadPack(buf.Bytes())
	require.NoError(f, err)
	for _, s := range l5Seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		src := &l5Bytes{b: b}
		in, snap := l5Gen(src, true)
		// Characters, slots and pins come after the base choices, so the
		// seeds keep reaching the inputs they reached before; a few pin
		// lists are malformed (assist_pins_invalid, never an error).
		if src.intn(2) == 0 {
			l5Assign(src, &in, &snap)
			if src.intn(8) == 0 {
				in.AssistPins = json.RawMessage(l5Pick(src, `{}`, `null`, `[{"target":""}]`,
					`[{"target":"1003:1","characterId":90,"startAfter":-1}]`, `[1]`))
			}
		}
		r, _, err := l5Plan(t, d, in, snap)
		if err != nil {
			return
		}
		l5Invariants(t, r)
	})
}

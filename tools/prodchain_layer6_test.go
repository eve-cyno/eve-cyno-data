//go:build industrypack

package tools

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"eve-cyno.dev/go/data/sde"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

// layer6Run runs the new get_production_chain over the legacy fixture (synthetic prices and cost
// indices of 1DQ1-A) and returns its typed answer and text.
func layer6Run(t *testing.T, args map[string]any) (*ProductionChain, string) {
	t.Helper()
	prices, err := os.ReadFile(filepath.Join(legacyFixtureDirL6, "prices.json"))
	require.NoError(t, err)
	systems, err := os.ReadFile(filepath.Join(legacyFixtureDirL6, "systems.json"))
	require.NoError(t, err)
	handler := func(w http.ResponseWriter, r *http.Request, rec esiRec) {
		hdr := map[string]string{"Last-Modified": "Fri, 04 Dec 2026 10:00:00 GMT"}
		switch rec.Path {
		case "/markets/prices":
			writeJSON(w, http.StatusOK, string(prices), hdr)
		case "/industry/systems":
			writeJSON(w, http.StatusOK, string(systems), hdr)
		default:
			writeJSON(w, http.StatusNotFound, `{"error":"not found"}`, nil)
		}
	}
	c, _ := newFakeESIClient(t, handler)
	res, err := ExecuteToolResult(context.Background(), &Deps{SDE: testSDE(t), Client: c}, "get_production_chain", args)
	require.NoError(t, err)
	chain, _ := res.Data.(*ProductionChain)
	return chain, res.Text
}

const legacyFixtureDirL6 = "testdata/prodchain-fixture"

const (
	legacyDirL6 = "testdata/prodchain-legacy"
	tableL6     = "testdata/prodchain-diff/table.md"
)

// l6Legacy is one recorded answer of the old tool (commit 5a730ea).
type l6Legacy struct {
	Call   map[string]any   `json:"call"`
	Case   string           `json:"case"`
	Result *ProductionChain `json:"result"`
	Text   string           `json:"text"`
}

func loadLegacyL6(t *testing.T, file string) l6Legacy {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(legacyDirL6, file))
	require.NoError(t, err)
	var l l6Legacy
	require.NoError(t, json.Unmarshal(raw, &l))
	return l
}

// l6Row is one line of the diff table: one changed number and the reason it changed.
type l6Row struct{ Case, Field, Old, New, Code, Why string }

// The reasons of plan section 6.3 that this test can tell apart from the numbers.
const (
	whyR1  = "the old call's station_rig_level / production_efficiency saved material that does not exist (KI-10); the new tool ignores both"
	whyR2  = "jobs split at the maximum runs per job and every job rounds its inputs up on its own (the old tool rounded once over all runs); the rounded-up components are built by sub-component jobs that round again"
	whyR7  = "T2 blueprint planned at ME 2 on an assumed copy (Q4), the old tool used ME 10 for every blueprint"
	whyR8  = "the old tool had no manufacturing blueprint for the target and answered 'No blueprint found'; the new tool plans the reaction chain"
	whyR9  = "per-job rounding of the fee to hundredths"
	whyEIV = "EIV is summed over the jobs, and the sub-component jobs grew (R2)"
)

// l6DB opens the SDE read-only for the independent oracles of this test.
func l6DB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+realSDEPathOrSkip(t)+"?mode=ro")
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	return db
}

// l6Recipe is the base materials and the output of one blueprint activity, read straight
// from the SDE tables (not through the industry package).
type l6Recipe struct {
	mats    map[int]int
	product int
	perRun  int
}

func l6LoadRecipe(t *testing.T, db *sql.DB, bp, activity int) l6Recipe {
	t.Helper()
	r := l6Recipe{mats: map[int]int{}}
	rows, err := db.Query("SELECT material_typeID, quantity FROM industryActivityMaterials WHERE blueprint_typeID = ? AND activityID = ?", bp, activity)
	require.NoError(t, err)
	for rows.Next() {
		var m, q int
		require.NoError(t, rows.Scan(&m, &q))
		r.mats[m] += q
	}
	require.NoError(t, rows.Close())
	require.NoError(t, db.QueryRow("SELECT product_typeID, quantity FROM industryActivityProducts WHERE blueprint_typeID = ? AND activityID = ? LIMIT 1", bp, activity).Scan(&r.product, &r.perRun))
	return r
}

// l6Oracle is the independent arithmetic of the new engine: the leaves of a job list, from the SDE
// recipes and the rule ceil(max(runs, base x runs x (100 - ME) / 100)) per job and input, in integers.
// meOverride >= 0 forces that ME on every manufacturing job. A made type is bought only for what the
// jobs make short. It returns the buy list and the estimated item value (ME 0 inputs at the adjusted
// price) summed over the jobs.
func l6Oracle(t *testing.T, db *sql.DB, adjusted map[int]int, jobs []ChainJob, meOverride int) (map[int]int, int64) {
	t.Helper()
	demand, made, perRunOf := map[int]int{}, map[int]int{}, map[int]int{}
	var eiv int64
	for _, j := range jobs {
		act := map[string]int{"manufacturing": 1, "reaction": 11}[j.Activity]
		if act == 0 {
			continue
		}
		rc := l6LoadRecipe(t, db, j.BlueprintTypeID, act)
		me := j.ME
		if meOverride >= 0 {
			me = meOverride
		}
		for m, base := range rc.mats {
			q := base * j.Runs
			if act == 1 {
				q = max(j.Runs, (base*j.Runs*(100-me)+99)/100)
			}
			demand[m] += q
			eiv += int64(base) * int64(j.Runs) * int64(adjusted[m])
		}
		made[rc.product] += j.Runs * rc.perRun
		perRunOf[rc.product] = rc.perRun
		if act == 1 || act == 11 {
			var limit int
			require.NoError(t, db.QueryRow("SELECT CAST(maxProductionLimit AS INTEGER) FROM industryBlueprints WHERE typeID = ?", j.BlueprintTypeID).Scan(&limit))
			assert.LessOrEqual(t, j.Runs, limit, "job of blueprint %d runs over the maximum production limit", j.BlueprintTypeID)
		}
	}
	// R2 is a split and rounding of the same demand, never over-production: a built type is made in
	// full (nothing is left to buy) and by less than one run too much (the runs are the requested ones).
	// The target itself is the one made type nobody consumes.
	unconsumed := 0
	for typ, m := range made {
		d := demand[typ]
		if d == 0 {
			unconsumed++
			continue
		}
		assert.GreaterOrEqual(t, m, d, "type %d is built short of its demand", typ)
		assert.Less(t, m-d, perRunOf[typ], "type %d is over-produced: made %d for a demand of %d (one run is %d)", typ, m, d, perRunOf[typ])
	}
	assert.LessOrEqual(t, unconsumed, 1, "more than one made type that nothing consumes")
	buy := map[int]int{}
	for m, d := range demand {
		if d-made[m] > 0 {
			buy[m] = d - made[m]
		}
	}
	return buy, eiv
}

// l6LegacyLeaves is the old planner (planProduction at 5a730ea), with the fictional rig and skill
// multiplier: the leaves and the jobs of one blueprint at one ME. rig and pe are the old call's levels.
func l6LegacyLeaves(s *sde.SDE, bp, runs, me, rig, pe int) (leaves map[int]int, jobs [][2]int) {
	leafGroups := map[int]bool{18: true, 423: true, 428: true, 429: true, 1136: true, 711: true}
	sub := func(m int) (int, bool) {
		g := s.GetGroupID(m)
		if g == nil || leafGroups[*g] {
			return 0, false
		}
		b := s.GetBlueprintForProduct(m)
		if b == nil {
			return 0, false
		}
		return *b, true
	}
	seen := map[int]bool{}
	var post []int
	var walk func(b int)
	walk = func(b int) {
		seen[b] = true
		for _, mat := range s.GetBlueprintMaterials(b, 1, me) {
			if sb, ok := sub(mat[0]); ok && !seen[sb] {
				walk(sb)
			}
		}
		post = append(post, b)
	}
	walk(bp)
	sized, needed := map[int]bool{}, map[int]int{}
	leaves = map[int]int{}
	for i := len(post) - 1; i >= 0; i-- {
		b := post[i]
		jr := runs
		if b != bp {
			per := s.BlueprintOutputPerRun(b)
			jr = (needed[b] + per - 1) / per
		}
		jobs = append(jobs, [2]int{b, jr})
		sized[b] = true
		for _, mat := range s.GetBlueprintMaterials(b, jr, me) {
			if sb, ok := sub(mat[0]); ok && !sized[sb] {
				needed[sb] += mat[1]
			} else {
				leaves[mat[0]] += mat[1]
			}
		}
	}
	mult := (1 - float64(rig)*0.02) * (1 - float64(pe)*0.005)
	if mult < 1 {
		for m, q := range leaves {
			a := float64(q) * mult
			r := int(a)
			if a-math.Floor(a) > 0 {
				r++
			}
			leaves[m] = max(r, 1)
		}
	}
	return leaves, jobs
}

func l6Oracle1(t *testing.T, db *sql.DB, adjusted map[int]int, jobs []ChainJob) map[int]int {
	t.Helper()
	buy, _ := l6Oracle(t, db, adjusted, jobs, -1)
	return buy
}

func l6Qty(ms []ChainMaterial) map[int]int {
	out := map[int]int{}
	for _, m := range ms {
		out[m.TypeID] += m.Quantity
	}
	return out
}

func l6Names(ms []ChainMaterial) map[int]string {
	out := map[int]string{}
	for _, m := range ms {
		out[m.TypeID] = m.Name
	}
	return out
}

func l6EqualMaps(a, b map[int]int) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func l6Money(v *float64) string {
	if v == nil {
		return "null"
	}
	return fmt.Sprintf("%.2f", *v)
}

// l6MoneyPair prints an old and a new amount; when the hundredths read the same it prints four
// decimals, so a difference the table lists is a difference the reader can see.
func l6MoneyPair(o, n *float64) (string, string) {
	if o != nil && n != nil && l6Money(o) == l6Money(n) {
		return fmt.Sprintf("%.4f", *o), fmt.Sprintf("%.4f", *n)
	}
	return l6Money(o), l6Money(n)
}

func l6SameStrings(a, b []string) bool {
	x, y := append([]string{}, a...), append([]string{}, b...)
	sort.Strings(x)
	sort.Strings(y)
	return strings.Join(x, "\x00") == strings.Join(y, "\x00")
}

// l6Case is one comparison: the recorded legacy answer, and the call the new tool gets.
type l6Case struct {
	id      string
	file    string
	newArgs map[string]any // nil: the old call
	fictRig int
	fictPE  int
}

func TestProductionChainLayer6(t *testing.T) {
	useIndustryPack(t)
	s := testSDE(t)
	db := l6DB(t)

	// adjusted price per type, from the shared fixture
	var fx []struct {
		TypeID   int `json:"type_id"`
		Adjusted int `json:"adjusted_price"`
	}
	rawPrices, err := os.ReadFile(filepath.Join(legacyFixtureDirL6, "prices.json"))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(rawPrices, &fx))
	adjusted := map[int]int{}
	for _, p := range fx {
		adjusted[p.TypeID] = p.Adjusted
	}

	cases := []l6Case{
		{id: "L1", file: "L1-avatar.json"},
		{id: "L2", file: "L2-nyx.json"},
		{id: "L3", file: "L3-revelation-1dq1a.json"},
		{id: "L3-rig4-pe5", file: "L3-revelation-1dq1a-rig4-pe5.json", fictRig: 4, fictPE: 5},
		{id: "L4", file: "L4-ishtar.json"},
		{id: "L4-me10", file: "L4-ishtar.json", newArgs: map[string]any{"item_name": "Ishtar", "runs": 10, "me_level": 10}},
		{id: "L5", file: "L5-fermionic-condensates.json", newArgs: map[string]any{"item_name": "Fermionic Condensates", "reactions": "build", "reaction_facility": map[string]any{"structure": "Tatara"}, "system": "1DQ1-A"}},
		{id: "L6", file: "L6-damage-control-i.json"},
		{id: "L7", file: "L7-robotics.json"},
	}

	var rows []l6Row
	var unclassified []string
	fail := func(c, format string, a ...any) {
		unclassified = append(unclassified, c+": "+fmt.Sprintf(format, a...))
	}
	summary := map[string]string{}
	newByCase := map[string]map[int]int{}

	for _, c := range cases {
		leg := loadLegacyL6(t, c.file)
		args := c.newArgs
		if args == nil {
			args = leg.Call
			// JSON numbers come back as float64; the tool accepts them
		}
		nw, _ := layer6Run(t, args)
		require.NotNil(t, nw, c.id)
		old := leg.Result
		add := func(field, o, n, code, why string) { rows = append(rows, l6Row{c.id, field, o, n, code, why}) }

		// I6: no blocking warning in any answer, except index_missing where no index was asked for
		for _, w := range nw.Warnings {
			if w.Severity == "blocking" {
				fail(c.id, "I6: blocking warning %s", w.Code)
			}
		}

		if old == nil { // L5: the old tool had no answer
			buy, _ := l6Oracle(t, db, adjusted, nw.Jobs, -1)
			if !l6EqualMaps(buy, l6Qty(nw.Materials)) {
				fail(c.id, "the SDE oracle does not reproduce the new buy list")
			}
			add("answer", "No blueprint found that produces 'Fermionic Condensates'", fmt.Sprintf("reaction chain, %d jobs, %d buy-list types", len(nw.Jobs), len(nw.Materials)), "R8", whyR8)
			for _, m := range nw.Materials {
				add("material "+m.Name, "-", fmt.Sprint(m.Quantity), "R8", whyR8)
			}
			summary[c.id] = fmt.Sprintf("new answer, %d buy-list types, oracle matches", len(nw.Materials))
			continue
		}

		oldQ, newQ := l6Qty(old.Materials), l6Qty(nw.Materials)
		names := l6Names(nw.Materials)
		for k, v := range l6Names(old.Materials) {
			names[k] = v
		}

		// top-level fields, in every answer (the planetary case included)
		if nw.Kind != old.Kind || nw.Runs != old.Runs || nw.TypeID != old.TypeID || nw.Item != old.Item {
			fail(c.id, "kind, runs, type or item changed")
		}
		if (nw.MELevel == nil) != (old.MELevel == nil) {
			fail(c.id, "me_level is set on one side only")
		} else if old.Kind == "planetary" && old.MELevel != nil && *old.MELevel != *nw.MELevel {
			fail(c.id, "me_level changed in a planetary chain")
		}
		// per row: the price, and value = quantity x price, on both sides
		oldPrice := map[int]*float64{}
		for _, m := range old.Materials {
			oldPrice[m.TypeID] = m.AveragePrice
			if (m.Value == nil) != (m.AveragePrice == nil) || (m.Value != nil && math.Abs(*m.Value-float64(m.Quantity)**m.AveragePrice) > 0.005) {
				fail(c.id, "old row %s: value is not quantity x average_price", m.Name)
			}
		}
		for _, m := range nw.Materials {
			if (m.Value == nil) != (m.AveragePrice == nil) || (m.Value != nil && math.Abs(*m.Value-float64(m.Quantity)**m.AveragePrice) > 0.005) {
				fail(c.id, "new row %s: value is not quantity x average_price", m.Name)
			}
			if op, ok := oldPrice[m.TypeID]; ok && l6Money(op) != l6Money(m.AveragePrice) {
				fail(c.id, "row %s: average_price %s -> %s", m.Name, l6Money(op), l6Money(m.AveragePrice))
			}
		}
		// a cost block only where the old answer had one; the unpriced lists are the same
		if old.Cost == nil && nw.Cost != nil {
			fail(c.id, "the new answer has a cost block the old one had not")
		}
		if old.Cost != nil && nw.Cost != nil {
			if !l6SameStrings(old.Cost.Unpriced, nw.Cost.Unpriced) {
				fail(c.id, "cost.unpriced changed: %v -> %v", old.Cost.Unpriced, nw.Cost.Unpriced)
			}
			if !l6SameStrings(old.Cost.UnpricedInputs, nw.Cost.UnpricedInputs) {
				fail(c.id, "cost.unpriced_inputs changed: %v -> %v", old.Cost.UnpricedInputs, nw.Cost.UnpricedInputs)
			}
		}

		if old.Kind == "planetary" { // I4
			if nw.Kind != "planetary" || !l6EqualMaps(oldQ, newQ) {
				fail(c.id, "I4: the P0 quantities differ")
			}
			oj, _ := json.Marshal(l6StepsKey(old.Steps))
			nj, _ := json.Marshal(l6StepsKey(nw.Steps))
			if string(oj) != string(nj) {
				fail(c.id, "I4: the schematic steps differ")
			}
			summary[c.id] = fmt.Sprintf("same %d P0 types and %d schematic steps", len(oldQ), len(old.Steps))
			continue
		}

		// the target blueprint, as the old tool found it
		item, _ := args["item_name"].(string)
		matched := s.ResolveNameLoose(item, 5)
		require.NotNil(t, matched, c.id)
		bp := s.GetBlueprintForProduct((*matched)[1].(int))
		require.NotNil(t, bp, c.id)
		runs := 1
		if r, ok := args["runs"].(float64); ok {
			runs = int(r)
		} else if r, ok := args["runs"].(int); ok {
			runs = r
		}
		oldME := *old.MELevel

		// The three models: a = the old planner (reproduces the recorded numbers), b = the same without
		// the fictional rig and skill, c = the per-job oracle on the new jobs at the old ME, d = the
		// per-job oracle on the new jobs at their own ME (reproduces the new numbers).
		a, legJobs := l6LegacyLeaves(s, *bp, runs, oldME, c.fictRig, c.fictPE)
		b, _ := l6LegacyLeaves(s, *bp, runs, oldME, 0, 0)
		// c: the new plan at the old ME. With the T2 default (R7) that is the same call at me_level =
		// the old ME, so the ME 2 effect on the demand of the sub-components stays in R7.
		cjobs := nw.Jobs
		if nw.MELevel != nil && *nw.MELevel != oldME {
			alt := map[string]any{}
			for k, v := range args {
				alt[k] = v
			}
			alt["me_level"] = oldME
			altChain, _ := layer6Run(t, alt)
			require.NotNil(t, altChain, c.id)
			cjobs = altChain.Jobs
			if !l6EqualMaps(l6Qty(altChain.Materials), l6Oracle1(t, db, adjusted, cjobs)) {
				fail(c.id, "the per-job oracle does not reproduce the new answer at me_level %d", oldME)
			}
		}
		cc, _ := l6Oracle(t, db, adjusted, cjobs, -1)
		d, eivD := l6Oracle(t, db, adjusted, nw.Jobs, -1)
		if !l6EqualMaps(a, oldQ) {
			fail(c.id, "the legacy model does not reproduce the recorded answer")
		}
		if !l6EqualMaps(d, newQ) {
			fail(c.id, "the per-job oracle does not reproduce the new answer")
		}
		// R2 means a split and rounding of the same chain: the same blueprints, more jobs
		legBP, newBP := map[int]bool{}, map[int]bool{}
		for _, j := range legJobs {
			legBP[j[0]] = true
		}
		extraJobs := 0
		newJobsOf := map[int]int{}
		for _, j := range nw.Jobs {
			if j.Activity == "manufacturing" {
				newBP[j.BlueprintTypeID] = true
				newJobsOf[j.BlueprintTypeID]++
			}
		}
		if len(legBP) != len(newBP) {
			fail(c.id, "the new plan has %d blueprints, the old %d: a set change, not a split", len(newBP), len(legBP))
		}
		for b2 := range newBP {
			if !legBP[b2] {
				fail(c.id, "blueprint %d is built in the new plan only", b2)
			}
		}
		extraJobs = len(nw.Jobs) - len(legJobs)

		ids := map[int]bool{}
		for k := range oldQ {
			ids[k] = true
		}
		for k := range newQ {
			ids[k] = true
		}
		var order []int
		for k := range ids {
			order = append(order, k)
		}
		sort.Slice(order, func(i, j int) bool {
			return newQ[order[i]]+oldQ[order[i]] > newQ[order[j]]+oldQ[order[j]] || (newQ[order[i]]+oldQ[order[i]] == newQ[order[j]]+oldQ[order[j]] && order[i] < order[j])
		})
		same, changed := 0, 0
		caseCodes := map[string]bool{}
		for _, id := range order {
			o, n := oldQ[id], newQ[id]
			if o == n {
				same++
				continue
			}
			changed++
			if o == 0 || n == 0 {
				fail(c.id, "type %d (%s) is in one answer only", id, names[id])
				continue
			}
			var codes []string
			if a[id] != b[id] {
				codes = append(codes, "R1")
			}
			if b[id] != cc[id] {
				codes = append(codes, "R2")
			}
			if cc[id] != d[id] {
				codes = append(codes, "R7")
			}
			if len(codes) == 0 {
				fail(c.id, "type %d (%s) %d -> %d has no stage that explains it", id, names[id], o, n)
				continue
			}
			if n < o && c.fictRig == 0 {
				fail(c.id, "type %d (%s) went down: %d -> %d", id, names[id], o, n)
			}
			var why []string
			for _, code := range codes {
				caseCodes[code] = true
				why = append(why, map[string]string{"R1": whyR1, "R2": whyR2, "R7": whyR7}[code])
			}
			w := strings.Join(why, "; ")
			// I2: with no over-production (the oracle proves it) a row grows only by the rounding of its
			// parents, which raises the children's demand and rounds again: a cascade of at most ~10/9
			// per row at ME 10, plus the unit each extra job can add on its own.
			if contains(codes, "R2") && !contains(codes, "R7") {
				if limit := (b[id]*10+8)/9 + extraJobs; n > limit {
					fail(c.id, "I2: %s %d -> %d grew past the rounding cascade bound %d", names[id], b[id], n, limit)
				}
			}
			add("material "+names[id], fmt.Sprint(o), fmt.Sprint(n), strings.Join(codes, "+"), w)
		}
		codesList := l6Join(caseCodes)

		// I1: the cases that must not change
		if (c.id == "L1" || c.id == "L2" || c.id == "L6") && changed != 0 {
			fail(c.id, "I1: %d buy-list quantities changed", changed)
		}
		// I3: ME 10 keeps the old rows except rounding; the default (ME 2) is at or above it
		if c.id == "L4-me10" && caseCodes["R7"] {
			fail(c.id, "I3: an ME row changed at me_level 10")
		}
		if c.id == "L4" {
			for id, o := range oldQ {
				if newQ[id] < o {
					fail(c.id, "I3: %s below the old row", names[id])
				}
			}
		}
		newByCase[c.id] = newQ
		if c.id == "L4-me10" {
			l4 := newByCase["L4"]
			require.NotNil(t, l4, "L4 runs before L4-me10")
			for id, q := range newQ {
				if l4[id] < q {
					fail(c.id, "I3: %s is %d at the default ME 2, below %d at ME 10", names[id], l4[id], q)
				}
			}
			for id, q := range l4 {
				if _, ok := newQ[id]; !ok && q > 0 {
					fail(c.id, "I3: %s is bought at the default ME 2 only", names[id])
				}
			}
		}

		if nw.MELevel == nil || *nw.MELevel != oldME {
			if nw.MELevel != nil && *nw.MELevel == 2 && len(nw.Assumptions) > 0 {
				add("me_level", fmt.Sprint(oldME), "2", "R7", whyR7)
			} else {
				fail(c.id, "me_level %d -> %v is not the T2 default", oldME, nw.MELevel)
			}
		}

		// cost block
		if old.Cost != nil {
			oc, nc := old.Cost, nw.Cost
			if nc == nil {
				fail(c.id, "the new answer has no cost block")
			} else {
				// materials_value = sum of quantity x average price, both sides
				price := map[int]float64{}
				for _, m := range append(append([]ChainMaterial{}, old.Materials...), nw.Materials...) {
					if m.AveragePrice != nil {
						price[m.TypeID] = *m.AveragePrice
					}
				}
				var sv, nv float64
				for id, q := range oldQ {
					sv += float64(q) * price[id]
				}
				for id, q := range newQ {
					nv += float64(q) * price[id]
				}
				if math.Abs(sv-*oc.MaterialsValue) > 0.5 || math.Abs(nv-*nc.MaterialsValue) > 0.5 {
					fail(c.id, "materials_value is not quantity x average price (old %.2f vs %.2f, new %.2f vs %.2f)", sv, *oc.MaterialsValue, nv, *nc.MaterialsValue)
				}
				if *oc.MaterialsValue != *nc.MaterialsValue {
					add("cost.materials_value", l6Money(oc.MaterialsValue), l6Money(nc.MaterialsValue), codesList, "the sum of the changed quantities at the same prices")
				}
				// EIV: the jobs' ME 0 inputs at adjusted prices
				var eivOld int64
				for _, j := range legJobs {
					for _, m := range s.GetBlueprintMaterials(j[0], j[1], 0) {
						eivOld += int64(m[1]) * int64(adjusted[m[0]])
					}
				}
				if float64(eivOld) != *oc.EstimatedItemValue {
					fail(c.id, "the old EIV is not reproduced by the legacy jobs: %d vs %.2f", eivOld, *oc.EstimatedItemValue)
				}
				if float64(eivD) != *nc.EstimatedItemValue {
					fail(c.id, "the new EIV is not reproduced by the oracle: %d vs %.2f", eivD, *nc.EstimatedItemValue)
				}
				if *oc.EstimatedItemValue != *nc.EstimatedItemValue {
					add("cost.estimated_item_value", l6Money(oc.EstimatedItemValue), l6Money(nc.EstimatedItemValue), "R2", whyEIV)
				}
				if oc.Jobs != nc.Jobs {
					add("cost.jobs", fmt.Sprint(oc.Jobs), fmt.Sprint(nc.Jobs), "R2", "one job per blueprint before, one job per split of the runs now; the old count is the blueprints of the chain")
				}
				if oc.Jobs != len(legJobs) || nc.Jobs != len(nw.Jobs) {
					fail(c.id, "the job counts are not the job lists' lengths")
				}
				// fee: rate x EIV on both sides; the rest is the rounding of R9
				rate := *oc.CostIndex + oc.FacilityTaxPct/100 + 0.04
				if nc.CostIndex == nil || *nc.CostIndex != *oc.CostIndex || nc.FacilityTaxPct != oc.FacilityTaxPct {
					fail(c.id, "the index or the facility tax changed")
				}
				resOld := *oc.JobFee - rate*(*oc.EstimatedItemValue)
				resNew := *nc.JobFee - rate*(*nc.EstimatedItemValue)
				if math.Abs(resOld) > 0.01 || math.Abs(resNew) > 0.01*float64(nc.Jobs) {
					fail(c.id, "I5: the fee is not rate x EIV within the rounding (old %.4f, new %.4f)", resOld, resNew)
				}
				if *oc.JobFee != *nc.JobFee {
					code, why := "R2+R9", whyEIV+fmt.Sprintf("; fee = (index + tax + SCC) x EIV, rounding left over: old %.4f ISK, new %.4f ISK over %d jobs (%s)", resOld, resNew, nc.Jobs, whyR9)
					if *oc.EstimatedItemValue == *nc.EstimatedItemValue {
						code, why = "R9", fmt.Sprintf("%s (old %.4f ISK, new %.4f ISK over %d jobs)", whyR9, resOld, resNew, nc.Jobs)
					}
					fo, fn := l6MoneyPair(oc.JobFee, nc.JobFee)
					add("cost.job_fee", fo, fn, code, why)
				}
				if oc.Total != nil && *oc.Total != *nc.Total {
					code := l6Union(feeCode(rows, c.id, "cost.materials_value"), feeCode(rows, c.id, "cost.job_fee"))
					to, tn := l6MoneyPair(oc.Total, nc.Total)
					add("cost.total", to, tn, code, "materials_value plus job_fee")
				}
				if (oc.ProductAveragePrice == nil) != (nc.ProductAveragePrice == nil) || (oc.ProductAveragePrice != nil && *oc.ProductAveragePrice != *nc.ProductAveragePrice) {
					fail(c.id, "product_average_price changed")
				}
			}
		}
		summary[c.id] = fmt.Sprintf("%d of %d buy-list types changed (%d unchanged), jobs %d -> %d", changed, len(order), same, len(legJobs), len(nw.Jobs))
	}

	// the table
	var sb strings.Builder
	sb.WriteString("# get_production_chain: old (5a730ea) against new (engine 2.0.0)\n\n")
	sb.WriteString("Generated by `TestProductionChainLayer6` (`go test -tags industrypack ./tools/ -run TestProductionChainLayer6 -update`). Every changed number of the nine cases, with its reason code (plan section 6.3). Both sides read the same synthetic fixture (`testdata/prodchain-fixture`), so no price or index source difference shows up.\n\n")
	sb.WriteString("## Cases\n\n")
	var ids []string
	for k := range summary {
		ids = append(ids, k)
	}
	sort.Strings(ids)
	for _, k := range ids {
		sb.WriteString("- " + k + ": " + summary[k] + "\n")
	}
	count := map[string]int{}
	for _, r := range rows {
		count[r.Code]++
	}
	var cs []string
	for k := range count {
		cs = append(cs, k)
	}
	sort.Strings(cs)
	sb.WriteString("\n## Rows per reason code\n\n")
	for _, k := range cs {
		sb.WriteString(fmt.Sprintf("- %s: %d\n", k, count[k]))
	}
	sb.WriteString("\n## Differences\n\n| case | field | old | new | reason | why |\n|---|---|---|---|---|---|\n")
	for _, r := range rows {
		sb.WriteString(fmt.Sprintf("| %s | %s | %s | %s | %s | %s |\n", r.Case, r.Field, r.Old, r.New, r.Code, r.Why))
	}
	require.Empty(t, unclassified, "unclassified differences")

	if *updateRender {
		require.NoError(t, os.MkdirAll(filepath.Dir(tableL6), 0o755))
		require.NoError(t, os.WriteFile(tableL6, []byte(sb.String()), 0o644))
		return
	}
	want, err := os.ReadFile(tableL6)
	require.NoError(t, err, "no table: run with -update and review it")
	require.Equal(t, string(want), sb.String(), "the diff table changed: review it, then run with -update")
}

// feeCode is the reason codes of the row of a field in a case, as a set.
func feeCode(rows []l6Row, id, field string) map[string]bool {
	out := map[string]bool{}
	for _, r := range rows {
		if r.Case == id && r.Field == field {
			for _, c := range strings.Split(r.Code, "+") {
				out[c] = true
			}
		}
	}
	return out
}

func l6Union(a, b map[string]bool) string {
	m := map[string]bool{}
	for k := range a {
		m[k] = true
	}
	for k := range b {
		m[k] = true
	}
	return l6Join(m)
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

func l6Join(m map[string]bool) string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return strings.Join(ks, "+")
}

// l6StepsKey is the part of a planetary step that both tools give.
func l6StepsKey(steps []PlanetaryStep) []any {
	var out []any
	for _, st := range steps {
		in := map[int]int{}
		for _, m := range st.Inputs {
			in[m.TypeID] += m.Quantity
		}
		out = append(out, []any{st.Tier, st.TypeID, st.SchematicID, st.OutputPerCycle, st.CycleSeconds, st.Cycles, in})
	}
	return out
}

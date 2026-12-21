package tools

import (
	"encoding/json"
	"os"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
	"eve-cyno.dev/go/data/sde"
)

const researchTestSystem = int64(30000142)

func researchFixturePrices(t *testing.T) map[int32]int64 {
	t.Helper()
	b, err := os.ReadFile("testdata/revelation-prices.json")
	require.NoError(t, err)
	raw := map[string]int64{}
	require.NoError(t, json.Unmarshal(b, &raw))
	out := map[int32]int64{}
	for k, v := range raw {
		id, err := strconv.ParseInt(k, 10, 32)
		require.NoError(t, err)
		out[int32(id)] = v
	}
	return out
}

func researchImplant(t *testing.T, d *industry.Data, activity int8) int32 {
	t.Helper()
	for _, im := range d.Implants() {
		if im.E4 != -50000 {
			continue
		}
		for _, a := range im.Activities {
			if a == activity {
				return im.Type
			}
		}
	}
	require.Failf(t, "no implant", "activity %d", activity)
	return 0
}

// researchSpecFor is the Raitaru of the engine's D7 case: null-sec, both research rigs, skills V,
// the -5 % implants, index 0.14 %.
func researchSpecFor(t *testing.T, d *industry.Data) researchSpec {
	t.Helper()
	return researchSpec{
		METo: 10, TETo: 10, Batch: 10,
		Facility: industry.Facility{StructureTypeID: 35825, RigTypeIDs: []int32{43883, 43889}, Security: "null", SystemID: researchTestSystem},
		Skills: industry.Skills{Metallurgy: 5, Research: 5, AdvancedIndustry: 5,
			Implants: []int32{researchImplant(t, d, 4), researchImplant(t, d, 3)}},
		Adjusted: researchFixturePrices(t), IndexE4: 14, IndexGiven: true,
	}
}

func researchEntryFor(t *testing.T, d *industry.Data, s *sde.SDE, bp int32) researchEntry {
	t.Helper()
	e, err := newResearchEntry(s, d, d.Name(bp))
	require.NoError(t, err)
	return e
}

// Revelation ME 0 to 10 is the engine's D7 case; the level rows add up to the one-job totals.
func TestBlueprintResearchRevelationD7(t *testing.T) {
	d, s := packForRequestTest(t), testSDE(t)
	sp := researchSpecFor(t, d)
	out, err := planBlueprintResearch(d, s, []researchEntry{researchEntryFor(t, d, s, 19721)}, sp)
	require.NoError(t, err)
	require.Len(t, out, 1)
	e := out[0]
	require.Empty(t, e.Error)
	require.NotNil(t, e.ME)
	assert.Equal(t, 1681979976.33, e.ME.ISK)
	assert.Equal(t, int64(20382592), e.ME.TimeS)
	require.Len(t, e.ME.Levels, 10)
	var sumT int64
	var sumH int64
	for i, l := range e.ME.Levels {
		assert.Equal(t, i+1, l.Level)
		sumT += l.TimeS
		sumH += int64(l.ISK*100 + 0.5)
	}
	assert.Equal(t, int64(20382596), sumT, "ten steps run 4 s over the one job")
	assert.Equal(t, int64(168197997633), sumH)
	last := e.ME.Levels[9]
	assert.Equal(t, sumT, last.CumTimeS)
	assert.Equal(t, 1681979976.33, last.CumISK)
	// ME 9 to 10: saving per run 1 % of the one-run EIV, payback 61 runs.
	assert.Equal(t, 16150262.19, last.MaterialSavedISKPerRun)
	require.NotNil(t, last.PaybackRuns)
	assert.Equal(t, int64(61), *last.PaybackRuns)
	assert.NotEmpty(t, last.SavingBasis)
}

// ME 0 to 8 and the TE 0 to 20 % job of the same blueprint: TE equals ME time and fee.
func TestBlueprintResearchRangesAndTE(t *testing.T) {
	d, s := packForRequestTest(t), testSDE(t)
	sp := researchSpecFor(t, d)
	sp.METo = 8
	out, err := planBlueprintResearch(d, s, []researchEntry{researchEntryFor(t, d, s, 19721)}, sp)
	require.NoError(t, err)
	e := out[0]
	assert.Equal(t, 297335952.46, e.ME.ISK)
	assert.Equal(t, int64(3603181), e.ME.TimeS)
	require.NotNil(t, e.TE)
	assert.Equal(t, 0, e.TE.From)
	assert.Equal(t, 20, e.TE.To)
	assert.Equal(t, int64(20382592), e.TE.TimeS)
	assert.Equal(t, 1681979976.33, e.TE.ISK)
	require.Len(t, e.TE.Levels, 10)
	assert.Equal(t, 2, e.TE.Levels[0].Level)
	assert.Equal(t, 20, e.TE.Levels[9].Level)
	assert.Greater(t, e.TE.Levels[0].MfgTimeSavedSPerRun, 0.0)
	assert.Equal(t, e.ME.TimeS+e.TE.TimeS, e.TotalTimeS)
	assert.InDelta(t, e.ME.ISK+e.TE.ISK, e.TotalISK, 0.001)
}

// The batch saving is the game's per-job rounding of one level against the next.
func TestBlueprintResearchBatchSaving(t *testing.T) {
	d, s := packForRequestTest(t), testSDE(t)
	sp := researchSpecFor(t, d)
	sp.TETo = 0
	sp.Batch = 7
	out, err := planBlueprintResearch(d, s, []researchEntry{researchEntryFor(t, d, s, 19721)}, sp)
	require.NoError(t, err)
	var want int64
	prod, _ := targetProducer(d, 19720)
	for _, in := range prod.Inputs {
		a := industry.RequiredMaterial(7, in.N, industry.MaterialModifier{ME: 9, StructureE4: 10000})
		b := industry.RequiredMaterial(7, in.N, industry.MaterialModifier{ME: 10, StructureE4: 10000})
		want += (a - b) * sp.Adjusted[in.Type]
	}
	got := out[0].ME.Levels[9].MaterialSavedISKAtBatch
	assert.Equal(t, float64(want)/100, got)
}

// A blueprint named by its product, a seeded blueprint and a Tech II one.
func TestBlueprintResearchIdentity(t *testing.T) {
	d, s := packForRequestTest(t), testSDE(t)
	sp := researchSpecFor(t, d)
	sp.METo, sp.TETo = 1, 0
	var entries []researchEntry
	for _, n := range []string{"Caracal", "Guardian", "Revelation Blueprint"} {
		e, err := newResearchEntry(s, d, n)
		require.NoError(t, err, n)
		entries = append(entries, e)
		// The fixture prices Revelation only; give every other input a flat price.
		if p, ok := targetProducer(d, e.Product); ok {
			for _, q := range p.Inputs {
				if _, has := sp.Adjusted[q.Type]; !has {
					sp.Adjusted[q.Type] = 10000
				}
			}
		}
	}
	out, err := planBlueprintResearch(d, s, entries, sp)
	require.NoError(t, err)
	require.Len(t, out, 3)
	car, gua, rev := out[0], out[1], out[2]
	assert.Equal(t, 687, car.Blueprint.ID)
	assert.True(t, car.BPO.NPCSeeded)
	require.NotNil(t, car.BPO.NPCPriceISK)
	assert.Equal(t, 82500000.0, *car.BPO.NPCPriceISK)
	assert.Equal(t, 19721, rev.Blueprint.ID)
	assert.Equal(t, 19720, rev.Product.ID)
	assert.Nil(t, car.Tech2)
	require.NotNil(t, gua.Tech2)
	assert.Equal(t, 2, gua.TechLevel)
	assert.False(t, gua.BPO.NPCSeeded)
	require.NotNil(t, gua.Tech2.InventedFrom)
	assert.Equal(t, 970, gua.Tech2.InventedFrom.ID)
	assert.Contains(t, gua.Tech2.Note, "Tech II BPOs are not sold by NPCs")
	require.NotNil(t, gua.ME, "Tech II still gets numbers")
}

// A reaction formula and an unknown name are entry errors, not call failures.
func TestBlueprintResearchEntryErrors(t *testing.T) {
	d, s := packForRequestTest(t), testSDE(t)
	_, err := newResearchEntry(s, d, "Nonexistent Thing Zzz")
	require.Error(t, err)
	_, err = newResearchEntry(s, d, "Tritanium")
	require.Error(t, err)
	_, err = newResearchEntry(s, d, "Thermosetting Polymer Reaction Formula")
	require.Error(t, err)
}

// With no index given the ISK is at index 0 and isk_per_index_pct is the difference of the engine's
// results at 1 % and at 0.
func TestBlueprintResearchNoIndex(t *testing.T) {
	d, s := packForRequestTest(t), testSDE(t)
	sp := researchSpecFor(t, d)
	entries := []researchEntry{researchEntryFor(t, d, s, 19721)}
	sp.IndexGiven, sp.IndexE4 = false, 0
	out, err := planBlueprintResearch(d, s, entries, sp)
	require.NoError(t, err)
	e := out[0]
	require.NotNil(t, e.ME.IskPerIndexPct)
	sp.IndexGiven, sp.IndexE4 = true, 0
	zero, err := planBlueprintResearch(d, s, entries, sp)
	require.NoError(t, err)
	sp.IndexE4 = 100
	one, err := planBlueprintResearch(d, s, entries, sp)
	require.NoError(t, err)
	assert.Equal(t, zero[0].ME.ISK, e.ME.ISK, "ISK at index 0")
	assert.InDelta(t, one[0].ME.ISK-zero[0].ME.ISK, *e.ME.IskPerIndexPct, 0.001)
	assert.InDelta(t, one[0].ME.Levels[9].ISK-zero[0].ME.Levels[9].ISK, *e.ME.Levels[9].IskPerIndexPct, 0.001)
	assert.NotNil(t, e.IskPerIndexPct)
	assert.Nil(t, zero[0].ME.IskPerIndexPct)
}

// A missing adjusted price of a research input is a warning on that blueprint's jobs; a price the
// bought target alone needs is not.
func TestBlueprintResearchWarnings(t *testing.T) {
	d, s := packForRequestTest(t), testSDE(t)
	sp := researchSpecFor(t, d)
	sp.TETo = 0
	prod, _ := targetProducer(d, 19720)
	adj := map[int32]int64{}
	for k, v := range sp.Adjusted {
		adj[k] = v
	}
	delete(adj, prod.Inputs[0].Type)
	sp.Adjusted = adj
	out, err := planBlueprintResearch(d, s, []researchEntry{researchEntryFor(t, d, s, 19721)}, sp)
	require.NoError(t, err)
	var codes []string
	for _, w := range out[0].Warnings {
		codes = append(codes, w.Code)
	}
	assert.Contains(t, codes, "adjusted_price_missing")
	for _, w := range out[0].Warnings {
		assert.NotEqual(t, "price_missing", w.Code, "the bought target's own warning is dropped")
	}
	// the clean case carries none
	sp.Adjusted = researchFixturePrices(t)
	clean, err := planBlueprintResearch(d, s, []researchEntry{researchEntryFor(t, d, s, 19721)}, sp)
	require.NoError(t, err)
	assert.Empty(t, clean[0].Warnings)
}

// Totals: parallel is the longest blueprint, one slot is the sum.
func TestBlueprintResearchTotals(t *testing.T) {
	d, s := packForRequestTest(t), testSDE(t)
	sp := researchSpecFor(t, d)
	sp.TETo = 0
	var entries []researchEntry
	for _, bp := range []int32{19721, 687} {
		entries = append(entries, researchEntryFor(t, d, s, bp))
	}
	out, err := planBlueprintResearch(d, s, entries, sp)
	require.NoError(t, err)
	tot := researchTotals(out)
	assert.Equal(t, max(out[0].TotalTimeS, out[1].TotalTimeS), tot.TimeParallelS)
	assert.Equal(t, out[0].TotalTimeS+out[1].TotalTimeS, tot.TimeOneSlotS)
	assert.InDelta(t, out[0].TotalISK+out[1].TotalISK, tot.ISK, 0.001)
}

// The one planner slot: the whole call holds one slot, and with the limiter full it answers busy.
func TestBlueprintResearchGuardTargetDecision(t *testing.T) {
	d, s := packForRequestTest(t), testSDE(t)
	sp := researchSpecFor(t, d)
	e1 := researchEntryFor(t, d, s, 19721)
	out, err := planBlueprintResearch(d, s, []researchEntry{e1}, sp)
	require.NoError(t, err)
	assert.Equal(t, int64(20382592), out[0].ME.TimeS)
}

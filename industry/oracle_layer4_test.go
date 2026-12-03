package industry

import (
	"encoding/json"
	"math/big"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

// Oracle layer 4 (spec 13): hand-derived cases. The wanted values and the
// arithmetic that gives them live in testdata/goldens/layer4.json (the `why`
// of each row); the test only feeds the engine's own functions and compares.
// Rows marked real need the real pack and run in oracle_layer4_real_test.go
// (build tag industrypack).

type layer4Row struct {
	ID   string          `json:"id"`
	Kind string          `json:"kind"`
	Real bool            `json:"real"`
	Args json.RawMessage `json:"args"`
	Want []int64         `json:"want"`
	Why  string          `json:"why"`
}

// layer4Wire is the JSON spelling of the arguments.
type layer4Wire struct {
	Runs     int64    `json:"runs"`
	Base     int64    `json:"base"`
	ME       int64    `json:"me"`
	TE       int64    `json:"te"`
	StructE4 int64    `json:"structE4"`
	RigF     []int64  `json:"rigFactorsE10"`
	Overlap  string   `json:"overlap"`
	SkillsE4 []int64  `json:"skillsE4"`
	Num      int64    `json:"num"`
	Den      int64    `json:"den"`
	Copies   int64    `json:"copies"`
	ConfE4   int64    `json:"confE4"`
	Max      int64    `json:"max"`
	BaseE4   int64    `json:"baseE4"`
	S1       int64    `json:"s1"`
	S2       int64    `json:"s2"`
	Enc      int64    `json:"enc"`
	DecE4    int64    `json:"decE4"`
	Need     int      `json:"need"`
	Activity int8     `json:"activity"`
	Skills   Skills   `json:"skills"`
	Alpha    bool     `json:"alpha"`
	Rows     []string `json:"rows"`
	Bonus    []int64  `json:"bonusE4"`
	SecList  []int64  `json:"secListE4"`
}

func loadLayer4(t *testing.T) []layer4Row {
	t.Helper()
	raw, err := os.ReadFile("testdata/goldens/layer4.json")
	require.NoError(t, err)
	var f struct {
		Rows []layer4Row `json:"rows"`
	}
	require.NoError(t, json.Unmarshal(raw, &f))
	require.NotEmpty(t, f.Rows)
	return f.Rows
}

func (r layer4Row) wire(t *testing.T) layer4Wire {
	t.Helper()
	var w layer4Wire
	require.NoError(t, json.Unmarshal(r.Args, &w))
	return w
}

// layer4Got computes the engine's value for one row. done holds the values of
// earlier rows for the sum kind.
func layer4Got(t *testing.T, r layer4Row, done map[string][]int64) []int64 {
	t.Helper()
	w := r.wire(t)
	switch r.Kind {
	case "material":
		m := MaterialModifier{ME: w.ME, StructureE4: w.StructE4, RigFactorsE10: w.RigF}
		return []int64{RequiredMaterial(w.Runs, w.Base, m)}
	case "naive_ceil":
		// ceil(runs x base x (100-ME)/100 x structE4/10000) with no
		// intermediate rounding: the value the round(.., 2) step changes.
		n := mul(bi(w.Runs), bi(w.Base), bi(100-w.ME), bi(w.StructE4))
		c := ceilDiv(n, big.NewInt(100*10000))
		return []int64{c.Int64()}
	case "probability":
		n, d := InventionProbability(w.BaseE4, w.S1, w.S2, w.Enc, w.DecE4)
		return []int64{n, d}
	case "attempts":
		a, ok := Attempts(w.Copies, w.Num, w.Den)
		require.True(t, ok)
		return []int64{a}
	case "attempts_conf":
		a, ok := AttemptsForConfidence(w.Copies, w.Num, w.Den, w.ConfE4)
		require.True(t, ok)
		return []int64{a}
	case "split":
		return splitBalanced(w.Runs, w.Max)
	case "rig_factor":
		require.Len(t, w.SecList, len(w.Bonus))
		products := make([]int64, len(w.Bonus))
		for i, b := range w.Bonus {
			products[i] = b * w.SecList[i]
		}
		f, ok := rigFactors(products, RigOverlap(w.Overlap))
		require.True(t, ok)
		return []int64{JobSeconds(1, 10_000, TimeModifier{StructureE4: 10000, RigFactorsE10: f})}
	case "rig_material_plan":
		r := rigPlan(t, RigOverlapSum, 5001, 5002)
		return []int64{qtyOf(jobsOf(r, 1001)[0].Inputs, 3001)}
	case "skill_factor":
		f, warns := facPack(t).skillFactors(w.Activity, w.Skills)
		require.Empty(t, warns)
		return []int64{skillProduct(f)}
	case "seconds":
		return []int64{JobSeconds(w.Runs, w.Base, TimeModifier{TE: w.TE, SkillsE4: w.SkillsE4, StructureE4: 10000})}
	case "sum_rows":
		var s int64
		for _, id := range w.Rows {
			require.Len(t, done[id], 1, id)
			s += done[id][0]
		}
		return []int64{s}
	case "fee":
		return []int64{onlyFee(t, feePlan(t, raitaru(0), w.Alpha), 1001).Total}
	case "ladder":
		e := PriceEntry{Unit: 10000, Source: "depth",
			Ladder: []PriceStep{{Price: 10100, Qty: 100, OrderID: 2}, {Price: 10000, Qty: 100, OrderID: 1}}}
		return []int64{*buyItem(t, ladderPlan(t, w.Need, e), 3001).Cost}
	}
	require.Failf(t, "unknown layer 4 kind", "%s: %s", r.ID, r.Kind)
	return nil
}

func TestLayer4HandCases(t *testing.T) {
	rows := loadLayer4(t)
	done := map[string][]int64{}
	ran := 0
	for _, r := range rows {
		if r.Real {
			continue
		}
		ran++
		t.Run(r.ID, func(t *testing.T) {
			require.NotEmpty(t, r.Why, "a layer 4 row names its derivation")
			got := layer4Got(t, r, done)
			require.Equal(t, r.Want, got, r.Why)
			done[r.ID] = got
		})
	}
	require.GreaterOrEqual(t, ran, 30)
}

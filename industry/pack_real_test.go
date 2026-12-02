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
)

func TestRealPackFacts(t *testing.T) {
	d, err := industry.LoadPack(embedded.Pack)
	require.NoError(t, err)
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

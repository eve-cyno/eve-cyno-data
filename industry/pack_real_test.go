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

	v, ok := d.AttrE4(35827, 2600)
	require.True(t, ok)
	require.Equal(t, int64(9900), v)
	v, ok = d.AttrE4(46496, 2357)
	require.True(t, ok)
	require.Equal(t, int64(11000), v)
	_, ok = d.AttrE4(46496, 2355)
	require.False(t, ok)
}

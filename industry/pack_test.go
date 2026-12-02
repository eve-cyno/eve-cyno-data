package industry

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func gz(t *testing.T, b []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	_, err := w.Write(b)
	require.NoError(t, err)
	require.NoError(t, w.Close())
	return buf.Bytes()
}

func TestLoadPackMini(t *testing.T) {
	raw, err := os.ReadFile("testdata/mini.json")
	require.NoError(t, err)
	d, err := LoadPack(gz(t, raw))
	require.NoError(t, err)

	p, ok := d.Producer(1001)
	require.True(t, ok)
	require.Equal(t, Producer{Kind: ProducerManufacturing, BlueprintID: 2001, Activity: 1, OutQty: 1,
		Inputs: []Qty{{3001, 173}}, Time: 600, MaxRuns: 40}, p)

	r, ok := d.Producer(1101)
	require.True(t, ok)
	require.Equal(t, ProducerReaction, r.Kind)
	require.Equal(t, int64(200), r.OutQty)
	s, ok := d.Producer(1201)
	require.True(t, ok)
	require.Equal(t, Producer{Kind: ProducerSchematic, BlueprintID: 4001, OutQty: 5, Inputs: []Qty{{3004, 40}}, Time: 3600}, s)
	_, ok = d.Producer(3001)
	require.False(t, ok)

	inv, ok := d.Inventor(2003)
	require.True(t, ok)
	require.Equal(t, ProducerInvention, inv.Kind)
	require.Equal(t, int32(2001), inv.BlueprintID)
	require.Equal(t, int64(2600), inv.ProbE4)
	_, ok = d.Inventor(2001)
	require.False(t, ok)
	invs := d.Inventors(2003)
	require.Len(t, invs, 2)
	require.Equal(t, int32(2001), invs[0].BlueprintID)
	require.Equal(t, int64(2600), invs[0].ProbE4)
	require.Equal(t, int32(2002), invs[1].BlueprintID)
	require.Equal(t, int64(2100), invs[1].ProbE4)
	require.Nil(t, d.Inventors(2001))

	require.True(t, d.Seeded(2001))
	require.False(t, d.Seeded(2003))

	v, ok := d.AttrE4(5001, 2594)
	require.True(t, ok)
	require.Equal(t, int64(-20000), v)
	_, ok = d.AttrE4(5001, 2355)
	require.False(t, ok)

	tr, ok := d.Type(57442)
	require.True(t, ok)
	require.Equal(t, "Mini Unsourced", tr.Name)
	_, ok = d.Type(999999)
	require.False(t, ok)

	sum := sha256.Sum256(raw)
	require.Equal(t, hex.EncodeToString(sum[:]), d.SHA256())
	require.Equal(t, "mini", d.SDEBuild())
	require.Equal(t, 1, d.Format())
	require.NotNil(t, d.LoadWarnings())
	require.Equal(t, []string{"1 invented blueprints have several inventors; lowest blueprint id used by Inventor"},
		d.LoadWarnings())

	_, err = LoadPack([]byte("x"))
	require.Error(t, err)
}

func TestLoadPackDuplicateProducerWarns(t *testing.T) {
	raw := []byte(`{"Format":1,"SDEBuild":"x","Blueprints":[` +
		`{"ID":20,"MaxRuns":1,"Acts":[{"ID":1,"Time":1,"Mats":[],"Prods":[{"Type":5,"N":1}]}]},` +
		`{"ID":10,"MaxRuns":1,"Acts":[{"ID":1,"Time":1,"Mats":[],"Prods":[{"Type":5,"N":1}]}]}]}`)
	d, err := LoadPack(gz(t, raw))
	require.NoError(t, err)
	p, _ := d.Producer(5)
	require.Equal(t, int32(10), p.BlueprintID)
	require.Len(t, d.LoadWarnings(), 1)
}

func TestLoadPackRejectsUnknownFields(t *testing.T) {
	_, err := LoadPack(gz(t, []byte(`{"Format":1,"Bogus":1}`)))
	require.Error(t, err)
}

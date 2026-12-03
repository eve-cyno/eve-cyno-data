package industry

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"strings"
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
	require.Equal(t, 3, d.Format())
	require.NotNil(t, d.LoadWarnings())
	require.Equal(t, []string{"1 invented blueprints have several inventors; lowest blueprint id used by Inventor"},
		d.LoadWarnings())

	_, err = LoadPack([]byte("x"))
	require.Error(t, err)
}

func TestLoadPackDuplicateProducerWarns(t *testing.T) {
	raw := []byte(`{"Format":3,"SDEBuild":"x","Types":[{"ID":5,"Group":1,"Category":1,"Name":"P"}],"Blueprints":[` +
		`{"ID":20,"MaxRuns":1,"Acts":[{"ID":1,"Time":1,"Mats":[],"Prods":[{"Type":5,"N":1}]}]},` +
		`{"ID":10,"MaxRuns":1,"Acts":[{"ID":1,"Time":1,"Mats":[],"Prods":[{"Type":5,"N":1}]}]}]}`)
	d, err := LoadPack(gz(t, raw))
	require.NoError(t, err)
	p, _ := d.Producer(5)
	require.Equal(t, int32(10), p.BlueprintID)
	require.Len(t, d.LoadWarnings(), 1)
}

func TestLoadPackRejectsUnknownFields(t *testing.T) {
	_, err := LoadPack(gz(t, []byte(`{"Format":3,"Bogus":1}`)))
	require.Error(t, err)
}

func loadJSON(t *testing.T, raw string) (*Data, error) {
	t.Helper()
	return LoadPack(gz(t, []byte(raw)))
}

// packWith builds a small pack JSON with the given blueprints and schematics
// over types 1..9.
func packWith(bps, schematics string) string {
	var ts []string
	for i := 1; i <= 9; i++ {
		ts = append(ts, fmt.Sprintf(`{"ID":%d,"Group":1,"Category":1,"Name":"t%d"}`, i, i))
	}
	return `{"Format":3,"SDEBuild":"x","Types":[` + strings.Join(ts, ",") + `],"Blueprints":[` + bps +
		`],"Schematics":[` + schematics + `]}`
}

func TestLoadPackRejectsFormat(t *testing.T) {
	_, err := loadJSON(t, `{"Format":99,"SDEBuild":"x"}`)
	require.Error(t, err)
	require.True(t, errors.Is(err, ErrPackFormat))
	_, err = loadJSON(t, `{"SDEBuild":"x"}`)
	require.True(t, errors.Is(err, ErrPackFormat))
}

// A format-2 pack has no type volume; it is refused, not read with zero volumes.
func TestLoadPackRejectsFormat2(t *testing.T) {
	_, err := loadJSON(t, `{"Format":2,"SDEBuild":"x"}`)
	require.Error(t, err)
	require.True(t, errors.Is(err, ErrPackFormat), "got %v", err)
	require.Equal(t, 3, PackFormat)
}

func TestLoadPackKeepsTypeVolume(t *testing.T) {
	raw := `{"Format":3,"SDEBuild":"x","Types":[` +
		`{"ID":5,"Group":1,"Category":1,"Name":"P","VolumeE4":500000000},` +
		`{"ID":6,"Group":1,"Category":1,"Name":"Q"}],"Blueprints":[]}`
	d, err := loadJSON(t, raw)
	require.NoError(t, err)
	require.Equal(t, 3, d.Format())
	tr, ok := d.Type(5)
	require.True(t, ok)
	require.Equal(t, int64(500000000), tr.VolumeE4)
	tr, _ = d.Type(6)
	require.Zero(t, tr.VolumeE4)
	b, err := json.Marshal(TypeRow{ID: 5, VolumeE4: 70})
	require.NoError(t, err)
	require.Contains(t, string(b), `"VolumeE4":70`)
}

func TestLoadPackNewerFormatWithUnknownFieldIsFormatError(t *testing.T) {
	_, err := loadJSON(t, `{"Format":4,"Decryptors":[],"Zzz":1}`)
	require.Error(t, err)
	require.True(t, errors.Is(err, ErrPackFormat), "got %v", err)
	_, err = loadJSON(t, `{"Format":3,"Zzz":1}`)
	require.Error(t, err)
	require.False(t, errors.Is(err, ErrPackFormat))
}

func TestLoadPackRejectsTrailingBytes(t *testing.T) {
	_, err := loadJSON(t, `{"Format":3,"SDEBuild":"x"}{}`)
	require.Error(t, err)
	_, err = loadJSON(t, `{"Format":3,"SDEBuild":"x"} garbage`)
	require.Error(t, err)
	_, err = loadJSON(t, `{"Format":3,"SDEBuild":"x"}`+"\n")
	require.NoError(t, err)

	// bytes after the gzip member are an error too
	good := gz(t, []byte(`{"Format":3,"SDEBuild":"x"}`))
	_, err = LoadPack(append(append([]byte{}, good...), 0, 1, 2, 3))
	require.Error(t, err)
}

func TestLoadPackDropsZeroOutput(t *testing.T) {
	d, err := loadJSON(t, packWith(
		`{"ID":10,"MaxRuns":1,"Acts":[{"ID":1,"Time":1,"Mats":[{"Type":2,"N":1}],"Prods":[{"Type":1,"N":0}]}]}`, ``))
	require.NoError(t, err)
	_, ok := d.Producer(1)
	require.False(t, ok)
	require.Equal(t, []LoadWarning{{Code: "row_dropped", TypeID: 1, Activity: 1, Detail: "zero_output"}}, d.DroppedRows())
	require.Len(t, d.LoadWarnings(), 1)
	require.Contains(t, d.LoadWarnings()[0], "row_dropped")
}

func TestLoadPackDropsZeroProbability(t *testing.T) {
	d, err := loadJSON(t, packWith(
		`{"ID":10,"MaxRuns":1,"Acts":[{"ID":8,"Time":1,"Mats":[],"Prods":[{"Type":1,"N":1}],"ProbE4":0}]},`+
			`{"ID":11,"MaxRuns":1,"Acts":[{"ID":8,"Time":1,"Mats":[],"Prods":[{"Type":2,"N":1}]}]},`+
			`{"ID":12,"MaxRuns":1,"Acts":[{"ID":8,"Time":1,"Mats":[],"Prods":[{"Type":3,"N":1}],"ProbE4":-5}]},`+
			`{"ID":13,"MaxRuns":1,"Acts":[{"ID":8,"Time":1,"Mats":[],"Prods":[{"Type":4,"N":1}],"ProbE4":2600}]}`, ``))
	require.NoError(t, err)
	require.Nil(t, d.Inventors(1))
	require.Nil(t, d.Inventors(2))
	require.Nil(t, d.Inventors(3))
	require.Len(t, d.Inventors(4), 1)
	require.Len(t, d.DroppedRows(), 3)
	for _, w := range d.DroppedRows() {
		require.Equal(t, "row_dropped", w.Code)
		require.Equal(t, int8(8), w.Activity)
		require.Equal(t, "zero_probability", w.Detail)
	}
}

func TestLoadPackDropsUnknownInput(t *testing.T) {
	d, err := loadJSON(t, packWith(
		`{"ID":10,"MaxRuns":1,"Acts":[{"ID":1,"Time":1,"Mats":[{"Type":777,"N":1}],"Prods":[{"Type":1,"N":1}]}]},`+
			`{"ID":11,"MaxRuns":1,"Acts":[{"ID":1,"Time":1,"Mats":[{"Type":2,"N":1}],"Prods":[{"Type":888,"N":1}]}]}`,
		`{"ID":20,"CycleSeconds":1,"In":[{"Type":999,"N":1}],"Out":{"Type":3,"N":1}}`))
	require.NoError(t, err)
	for _, id := range []int32{1, 3, 888} {
		_, ok := d.Producer(id)
		require.False(t, ok, id)
	}
	require.Len(t, d.DroppedRows(), 3)
	require.Equal(t, LoadWarning{Code: "row_dropped", TypeID: 1, Activity: 1, Detail: "unknown_input"}, d.DroppedRows()[0])
	for _, w := range d.DroppedRows() {
		require.Equal(t, "unknown_input", w.Detail)
	}
}

func TestProducerKindsDoNotCollide(t *testing.T) {
	// a blueprint and a schematic share id 10 and make type 1; a reaction
	// with a lower id 5 makes it too
	d, err := loadJSON(t, packWith(
		`{"ID":5,"MaxRuns":1,"Acts":[{"ID":11,"Time":1,"Mats":[],"Prods":[{"Type":1,"N":2}]}]},`+
			`{"ID":10,"MaxRuns":1,"Acts":[{"ID":1,"Time":1,"Mats":[],"Prods":[{"Type":1,"N":1}]}]}`,
		`{"ID":3,"CycleSeconds":1,"In":[],"Out":{"Type":1,"N":3}}`))
	require.NoError(t, err)
	all := d.Producers(1)
	require.Len(t, all, 3)
	require.Equal(t, ProducerManufacturing, all[0].Kind)
	require.Equal(t, ProducerReaction, all[1].Kind)
	require.Equal(t, ProducerSchematic, all[2].Kind)
	p, ok := d.Producer(1)
	require.True(t, ok)
	require.Equal(t, ProducerManufacturing, p.Kind)
	require.Equal(t, []string{"type 1 has producers of several kinds; manufacturing preferred"}, d.LoadWarnings())
}

func TestDuplicateRowWarns(t *testing.T) {
	row := `{"ID":10,"MaxRuns":1,"Acts":[{"ID":1,"Time":1,"Mats":[],"Prods":[{"Type":1,"N":1}]}]}`
	d, err := loadJSON(t, packWith(row+","+row, ``))
	require.NoError(t, err)
	require.Equal(t, []LoadWarning{{Code: "duplicate_row", TypeID: 1, Activity: 1, Detail: "blueprint 10 repeated"}},
		d.DroppedRows())
	require.Equal(t, []string{"duplicate_row: type 1 activity 1: blueprint 10 repeated"}, d.LoadWarnings())
}

func TestInventorsStable(t *testing.T) {
	var rows []string
	for _, bp := range []int{30, 10, 20, 40} {
		for _, prod := range []int{3, 1, 2} {
			rows = append(rows, fmt.Sprintf(
				`{"ID":%d,"MaxRuns":1,"Acts":[{"ID":8,"Time":1,"Mats":[],"Prods":[{"Type":%d,"N":1}],"ProbE4":100}]}`, bp, prod))
		}
	}
	rng := rand.New(rand.NewSource(1))
	var want []int32
	for i := 0; i < 50; i++ {
		rng.Shuffle(len(rows), func(a, b int) { rows[a], rows[b] = rows[b], rows[a] })
		d, err := loadJSON(t, packWith(strings.Join(rows, ","), ``))
		require.NoError(t, err)
		var got []int32
		for prod := int32(1); prod <= 3; prod++ {
			for _, p := range d.Inventors(prod) {
				got = append(got, p.BlueprintID)
			}
		}
		if want == nil {
			want = got
		}
		require.Equal(t, want, got)
		require.Equal(t, []int32{10, 20, 30, 40}, want[:4])
	}
	// the same blueprint id twice for one product is a duplicate row: the first is kept, as in addProducer
	d2, err := loadJSON(t, packWith(
		`{"ID":10,"MaxRuns":1,"Acts":[{"ID":8,"Time":1,"Mats":[],"Prods":[{"Type":1,"N":1}],"ProbE4":300}]},`+
			`{"ID":10,"MaxRuns":1,"Acts":[{"ID":8,"Time":1,"Mats":[],"Prods":[{"Type":1,"N":1}],"ProbE4":200}]},`+
			`{"ID":5,"MaxRuns":1,"Acts":[{"ID":8,"Time":1,"Mats":[],"Prods":[{"Type":1,"N":1}],"ProbE4":100}]}`, ``))
	require.NoError(t, err)
	var ids, probs []int64
	for _, p := range d2.Inventors(1) {
		ids = append(ids, int64(p.BlueprintID))
		probs = append(probs, p.ProbE4)
	}
	require.Equal(t, []int64{5, 10}, ids)
	require.Equal(t, []int64{100, 300}, probs)
	require.Equal(t, []LoadWarning{{Code: "duplicate_row", TypeID: 1, Activity: 8, Detail: "blueprint 10 repeated"}},
		d2.DroppedRows())
	require.Contains(t, d2.LoadWarnings(), "duplicate_row: type 1 activity 8: blueprint 10 repeated")
	// 60 distinct blueprints in shuffled order (past the insertion-sort size) come out sorted by id
	var many []string
	for i := 0; i < 60; i++ {
		many = append(many, fmt.Sprintf(
			`{"ID":%d,"MaxRuns":1,"Acts":[{"ID":8,"Time":1,"Mats":[],"Prods":[{"Type":1,"N":1}],"ProbE4":%d}]}`, 1000-17*i%61*3-i, 1000+i))
	}
	d3, err := loadJSON(t, packWith(strings.Join(many, ","), ``))
	require.NoError(t, err)
	require.Len(t, d3.Inventors(1), 60)
	require.Empty(t, d3.DroppedRows())
	last := int32(-1)
	for _, p := range d3.Inventors(1) {
		require.Greater(t, p.BlueprintID, last)
		last = p.BlueprintID
	}
	// the same blueprint in two products keeps product order
	d, err := loadJSON(t, packWith(
		`{"ID":10,"MaxRuns":1,"Acts":[{"ID":8,"Time":1,"Mats":[],"Prods":[{"Type":2,"N":1},{"Type":1,"N":1}],"ProbE4":100}]}`, ``))
	require.NoError(t, err)
	require.Len(t, d.Inventors(1), 1)
	require.Len(t, d.Inventors(2), 1)
}

func TestAccessorsReturnCopies(t *testing.T) {
	raw, err := os.ReadFile("testdata/mini.json")
	require.NoError(t, err)
	d, err := LoadPack(gz(t, raw))
	require.NoError(t, err)

	p, _ := d.Producer(1001)
	p.Inputs[0].N = 999999
	p.Inputs = append(p.Inputs, Qty{1, 1})
	p2, _ := d.Producer(1001)
	require.Equal(t, []Qty{{3001, 173}}, p2.Inputs)

	for _, q := range d.Producers(1001) {
		q.Inputs[0].N = 5
	}
	p3, _ := d.Producer(1001)
	require.Equal(t, []Qty{{3001, 173}}, p3.Inputs)

	inv := d.Inventors(2003)
	inv[0].Inputs[0].N = 12345
	inv[0], inv[1] = inv[1], inv[0]
	again := d.Inventors(2003)
	require.Equal(t, int32(2001), again[0].BlueprintID)
	require.Equal(t, int64(8), again[0].Inputs[0].N)
	one, _ := d.Inventor(2003)
	one.Inputs[0].N = 1
	one2, _ := d.Inventor(2003)
	require.Equal(t, int64(8), one2.Inputs[0].N)

	w := d.LoadWarnings()
	w[0] = "changed"
	require.NotEqual(t, "changed", d.LoadWarnings()[0])
}

func TestModSourceIndex(t *testing.T) {
	raw, err := os.ReadFile("testdata/mini.json")
	require.NoError(t, err)
	d, err := LoadPack(gz(t, raw))
	require.NoError(t, err)
	scan := func(structure int32, activity int8, kind string) int64 {
		if structure == 0 {
			return 10000
		}
		for _, ms := range d.pack.ModSources {
			if ms.Type == structure && ms.Activity == activity && ms.Kind == kind && ms.Filter == 0 {
				if v, ok := d.AttrE4(structure, ms.StructAttr); ok {
					return v
				}
			}
		}
		return 10000
	}
	for _, s := range []int32{0, 6001, 5001, 12345} {
		for _, a := range []int8{1, 8, 11} {
			for _, k := range []string{"material", "time", "cost", "nope"} {
				require.Equal(t, scan(s, a, k), d.structureE4(s, a, k), "%d %d %s", s, a, k)
			}
		}
	}
	require.Equal(t, int64(9900), d.structureE4(6001, 1, "material"))
	require.Equal(t, []int{0}, d.modSourcesByType[6001])
	require.Equal(t, []int{1}, d.modSourcesByType[5001])
}

func TestFormat2RoundTrip(t *testing.T) {
	raw, err := os.ReadFile("testdata/mini.json")
	require.NoError(t, err)
	d, err := LoadPack(gz(t, raw))
	require.NoError(t, err)

	require.Equal(t, []Decryptor{{Type: 7001, ProbE4: 12000, ME: 2, TE: 10, Runs: 1}}, d.Decryptors())
	require.Equal(t, []Implant{{Type: 7101, Attr: 440, E4: -10000, Activities: []int8{1}}}, d.Implants())
	require.Equal(t, []int8{1, 5, 8, 3, 4}, d.Skills()[0].Activities)
	require.Equal(t, int64(-30000), d.Skills()[0].E4)
	require.Equal(t, int64(9700), d.Structures()[0].CostE4)
	require.Equal(t, int64(21000), d.RigAttrs()[0].NullE4)
	f, ok := d.Fee("research_scc")
	require.True(t, ok)
	require.Equal(t, Fee{Key: "research_scc", E4: 200, Patch: "2025-07-17", Source: "UNVERIFIED analysis 34"}, f)
	_, ok = d.Fee("nope")
	require.False(t, ok)
	require.Equal(t, []int32{3004, 57442}, d.MarketOnly())
	require.True(t, d.IsMarketOnly(3004))
	require.False(t, d.IsMarketOnly(3001))
	require.Equal(t, []int64{105, 250, 595}, d.ResearchTable().Levels)
	require.Equal(t, "UNVERIFIED test", d.ResearchTable().Source)
	require.Equal(t, "Mini Blueprint", d.Name(2001))
	require.Equal(t, "Mini Product", d.Name(1001))
	require.Equal(t, "", d.Name(424242))
	require.Equal(t, Special{SupercapShipyard: 35877, CapShipyard: 35881, SovUpgrade: 81623}, d.Special())

	// accessors return copies
	d.Skills()[0].Activities[0] = 99
	require.Equal(t, int8(1), d.Skills()[0].Activities[0])
	d.MarketOnly()[0] = 1
	require.True(t, d.IsMarketOnly(3004))
}

func TestLoadPackRejectsUnsortedLookups(t *testing.T) {
	_, err := loadJSON(t, strings.Replace(packWith(``, ``), `"Format":3,`, `"Format":3,"MarketOnly":[5,3],`, 1))
	require.ErrorContains(t, err, "MarketOnly is not sorted")
	_, err = loadJSON(t, strings.Replace(packWith(``, ``), `"Format":3,`, `"Format":3,"Names":[{"ID":9,"Name":"B"},{"ID":2,"Name":"A"}],`, 1))
	require.ErrorContains(t, err, "Names is not sorted")
}

func TestImplantsIsolated(t *testing.T) {
	raw, err := os.ReadFile("testdata/mini.json")
	require.NoError(t, err)
	d, err := LoadPack(gz(t, raw))
	require.NoError(t, err)
	imps := d.Implants()
	require.NotEmpty(t, imps)
	wantAct, wantType := imps[0].Activities[0], imps[0].Type
	imps[0].Activities[0] = 99
	imps[0].Type = -1
	again := d.Implants()
	require.Equal(t, wantAct, again[0].Activities[0])
	require.Equal(t, wantType, again[0].Type)
}

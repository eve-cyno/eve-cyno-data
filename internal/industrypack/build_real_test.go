//go:build industrypack

package industrypack

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
	"eve-cyno.dev/go/data/industry/golden"
)

// realPack builds the pack from the real SDE; it skips when EVE_CORE_SDE_PATH is unset.
func realPack(t *testing.T) *industry.Pack {
	t.Helper()
	path := os.Getenv("EVE_CORE_SDE_PATH")
	if path == "" {
		t.Skip("EVE_CORE_SDE_PATH unset: real-SDE builder test skipped")
	}
	b, err := os.ReadFile(path + ".build")
	require.NoError(t, err)
	version := strings.TrimSpace(string(b))
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	p, err := build(db, version, true)
	require.NoError(t, err)
	return p
}

func TestBuilderMarketOnlyIsTheElevenUnsourcedIDs(t *testing.T) {
	p := realPack(t)
	golden.SkipIfBuildMoved(t, p.SDEBuild)
	// The plan names ten ids (57442-57449, 57451, 57452). The SDE rule gives
	// eleven: 57450 Electro-Neural Signaller is unsourced too.
	want := []int32{57442, 57443, 57444, 57445, 57446, 57447, 57448, 57449, 57450, 57451, 57452}
	require.Equal(t, want, p.MarketOnly)
}

func TestBuilderDecryptorsReal(t *testing.T) {
	p := realPack(t)
	golden.SkipIfBuildMoved(t, p.SDEBuild)
	want := []industry.Decryptor{
		{Type: 34201, ProbE4: 12000, ME: 2, TE: 10, Runs: 1},
		{Type: 34202, ProbE4: 18000, ME: -1, TE: 4, Runs: 4},
		{Type: 34203, ProbE4: 6000, ME: -2, TE: 2, Runs: 9},
		{Type: 34204, ProbE4: 15000, ME: 1, TE: -2, Runs: 3},
		{Type: 34205, ProbE4: 11000, ME: 3, TE: 6, Runs: 0},
		{Type: 34206, ProbE4: 10000, ME: 1, TE: 8, Runs: 2},
		{Type: 34207, ProbE4: 19000, ME: 1, TE: -2, Runs: 2},
		{Type: 34208, ProbE4: 9000, ME: 2, TE: 0, Runs: 7},
	}
	require.Equal(t, want, p.Decryptors)
}

func TestBuilderSkillsReal(t *testing.T) {
	p := realPack(t)
	golden.SkipIfBuildMoved(t, p.SDEBuild)
	skills := map[int32]industry.Skill{}
	for _, s := range p.Skills {
		skills[s.Type] = s
	}
	require.Equal(t, industry.Skill{Type: 3380, Attr: 440, E4: -40000, Activities: []int8{1}}, skills[3380])
	// Advanced Industry applies to manufacturing, TE, ME, copying and invention; not reactions.
	require.Equal(t, industry.Skill{Type: 3388, Attr: 1961, E4: -30000, Activities: []int8{1, 3, 4, 5, 8}}, skills[3388])
	require.Equal(t, industry.Skill{Type: 3402, Attr: 452, E4: -50000, Activities: []int8{5}}, skills[3402])
	require.Equal(t, industry.Skill{Type: 3403, Attr: 453, E4: -50000, Activities: []int8{3}}, skills[3403])
	require.Equal(t, industry.Skill{Type: 3409, Attr: 468, E4: -50000, Activities: []int8{4}}, skills[3409])
	require.Equal(t, industry.Skill{Type: 45746, Attr: 2660, E4: -40000, Activities: []int8{11}}, skills[45746])

	imps := map[int32]industry.Implant{}
	for _, i := range p.Implants {
		imps[i.Type] = i
	}
	require.Equal(t, industry.Implant{Type: 27170, Attr: 440, E4: -10000, Activities: []int8{1}}, imps[27170])
	require.Equal(t, industry.Implant{Type: 27184, Attr: 452, E4: -50000, Activities: []int8{5}}, imps[27184])
	require.Equal(t, industry.Implant{Type: 27180, Attr: 453, E4: -10000, Activities: []int8{3}}, imps[27180])
	require.Equal(t, industry.Implant{Type: 27181, Attr: 468, E4: -50000, Activities: []int8{4}}, imps[27181])
	require.NotContains(t, imps, int32(59797), "Serenity implants are left out")
}

// rigBonus returns the bonus attribute and value the pack records for a rig's
// modifier row on a structure attribute.
func rigBonus(t *testing.T, p *industry.Pack, rig, structAttr int32) (int32, int64) {
	t.Helper()
	var attr int32
	n := 0
	for _, ms := range p.ModSources {
		if ms.Type == rig && ms.StructAttr == structAttr {
			attr = ms.BonusAttr
			n++
		}
	}
	require.Positive(t, n, "rig %d has no modifier row on %d", rig, structAttr)
	for _, a := range p.Attrs {
		if a.Type == rig && a.Attr == attr {
			return attr, a.E4
		}
	}
	t.Fatalf("rig %d has no attribute %d", rig, attr)
	return 0, 0
}

// TestBuilderRigBonusAttrsReal pins the Thukker rigs, which bonus structure
// attributes through 2653 (-3.7) and not the 2593-2595 columns. Values are
// from the SDE: effect 6887 on 45544 (2559 by 2653), effects 6824 and 6890 on
// 45640 (2557 by 2594 = -2.0, 2658 by 2653 = -3.7), 6825 on 45640's sibling
// 45641 (2558 by 2593 = -20.0).
func TestBuilderRigBonusAttrsReal(t *testing.T) {
	p := realPack(t)
	golden.SkipIfBuildMoved(t, p.SDEBuild)
	for _, w := range []struct {
		rig, structAttr, attr int32
		e4                    int64
	}{
		{45544, 2559, 2653, -37000},
		{45546, 2559, 2653, -37000},
		{45546, 2560, 2593, -200000},
		{45640, 2557, 2594, -20000},
		{45640, 2658, 2653, -37000},
		{45641, 2558, 2593, -200000},
		{45641, 2658, 2653, -37000},
		{45548, 2559, 2653, -37000},
		{45548, 2557, 2594, -20000},
	} {
		attr, e4 := rigBonus(t, p, w.rig, w.structAttr)
		require.Equal(t, w.attr, attr, "rig %d on %d", w.rig, w.structAttr)
		require.Equal(t, w.e4, e4, "rig %d on %d", w.rig, w.structAttr)
	}
}

// TestBuilderRigBonusInvariantReal holds for any SDE build: every rig row
// names a bonus attribute and the pack holds its value.
func TestBuilderRigBonusInvariantReal(t *testing.T) {
	p := realPack(t)
	rigs := map[int32]bool{}
	for _, r := range p.RigAttrs {
		rigs[r.Type] = true
	}
	have := map[[2]int32]bool{}
	for _, a := range p.Attrs {
		have[[2]int32{a.Type, a.Attr}] = true
	}
	n := 0
	for _, ms := range p.ModSources {
		if !rigs[ms.Type] {
			continue
		}
		n++
		require.NotZero(t, ms.BonusAttr, "rig %d row on %d has no bonus attribute", ms.Type, ms.StructAttr)
		require.True(t, have[[2]int32{ms.Type, ms.BonusAttr}], "rig %d lacks attribute %d", ms.Type, ms.BonusAttr)
	}
	require.Positive(t, n)
}

// TestBuilderTypeVolumeReal: every type in the pack carries the SDE's
// packaged volume where it is set and above zero, else its volume, as exact E4.
func TestBuilderTypeVolumeReal(t *testing.T) {
	p := realPack(t)
	db, err := sql.Open("sqlite", "file:"+os.Getenv("EVE_CORE_SDE_PATH")+"?mode=ro")
	require.NoError(t, err)
	defer db.Close()
	nonzero := 0
	for _, tr := range p.Types {
		var volume float64
		var packaged sql.NullString
		require.NoError(t, db.QueryRow(`SELECT volume, packagedVolume FROM invTypes WHERE typeID = ?`, tr.ID).Scan(&volume, &packaged))
		want := volume
		if packaged.Valid {
			pv, err := strconv.ParseFloat(packaged.String, 64)
			require.NoError(t, err)
			if pv > 0 {
				want = pv
			}
		}
		require.Equal(t, int64(math.Round(want*10000)), tr.VolumeE4, "type %d", tr.ID)
		if tr.VolumeE4 > 0 {
			nonzero++
		}
	}
	require.Positive(t, nonzero)
	for _, tr := range p.Types {
		if tr.ID == 89607 {
			require.Equal(t, int64(500000000), tr.VolumeE4)
			return
		}
	}
}

// pinnedRealSHA is the sha256 of the pack JSON built from the real SDE build 3682781_20261110.
const pinnedRealSHA = "fdeccb1b8142ff3128db51312728694663b2cc4184084569c42269131caec3ed"

func TestBuilderRealJSONShaPinned(t *testing.T) {
	p := realPack(t)
	if p.SDEBuild != "3682781_20261110" {
		t.Skipf("pinned for SDE build 3682781_20261110, have %s", p.SDEBuild)
	}
	raw, err := json.Marshal(p)
	require.NoError(t, err)
	require.Equal(t, pinnedRealSHA, fmt.Sprintf("%x", sha256.Sum256(raw)))
}

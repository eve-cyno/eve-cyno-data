//go:build industrypack

package main

import (
	"database/sql"
	"os"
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
	golden.SkipIfBuildMoved(t, version)
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	p, err := build(db, version, true)
	require.NoError(t, err)
	return p
}

func TestBuilderMarketOnlyMatchesKnownTen(t *testing.T) {
	p := realPack(t)
	// The plan names ten ids (57442-57449, 57451, 57452). The SDE rule gives
	// eleven: 57450 Electro-Neural Signaller is unsourced too.
	want := []int32{57442, 57443, 57444, 57445, 57446, 57447, 57448, 57449, 57450, 57451, 57452}
	require.Equal(t, want, p.MarketOnly)
}

func TestBuilderDecryptorsReal(t *testing.T) {
	p := realPack(t)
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

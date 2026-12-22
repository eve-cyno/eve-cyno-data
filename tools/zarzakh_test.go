package tools

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"eve-cyno.dev/go/data/sde"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

// zarzakhDeps is a star map of the given gates between named systems.
func zarzakhDeps(t *testing.T, gates [][2]string) *Deps {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sde.sqlite")
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	exec := func(q string, args ...any) {
		_, err := db.Exec(q, args...)
		require.NoError(t, err)
	}
	exec(`CREATE TABLE mapSolarSystems (solarSystemID INTEGER, solarSystemName TEXT, security REAL,
		securityClass TEXT, regionID INTEGER, constellationID INTEGER, factionID INTEGER)`)
	exec(`CREATE TABLE mapRegions (regionID INTEGER, regionName TEXT)`)
	exec(`CREATE TABLE mapConstellations (constellationID INTEGER, constellationName TEXT)`)
	exec(`CREATE TABLE mapSolarSystemJumps (fromSolarSystemID INTEGER, toSolarSystemID INTEGER)`)
	exec(`CREATE TABLE invTypes (typeID INTEGER)`)
	ids := map[string]int{}
	id := func(name string) int {
		if n, ok := ids[name]; ok {
			return n
		}
		n, sec := len(ids)+1, 0.9
		if name == "Zarzakh" {
			n, sec = 30100000, -1.0
		}
		ids[name] = n
		exec(`INSERT INTO mapSolarSystems VALUES (?, ?, ?, 'x', 1, 1, NULL)`, n, name, sec)
		return n
	}
	for _, g := range gates {
		a, b := id(g[0]), id(g[1])
		exec(`INSERT INTO mapSolarSystemJumps VALUES (?, ?), (?, ?)`, a, b, b, a)
	}
	require.NoError(t, db.Close())
	s, err := sde.Open(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	return &Deps{SDE: s, Client: NewClient()}
}

// A-B-C-D-E is the long way round; Zarzakh links A, E and F.
var zarzakhGates = [][2]string{
	{"A", "B"}, {"B", "C"}, {"C", "D"}, {"D", "E"},
	{"A", "Zarzakh"}, {"Zarzakh", "E"}, {"Zarzakh", "F"},
}

func zarzakhCall(t *testing.T, deps *Deps, tool string, args map[string]any) Result {
	t.Helper()
	res, err := ExecuteToolResult(context.Background(), deps, tool, args)
	require.NoError(t, err)
	return res
}

func routeNames(t *testing.T, deps *Deps, args map[string]any) []string {
	t.Helper()
	res := zarzakhCall(t, deps, "get_jumps_between", args)
	require.NotNil(t, res.Data, res.Text)
	var names []string
	for _, s := range requireDataIs[Route](t, res).Systems {
		names = append(names, s.Name)
	}
	return names
}

func TestJumpsBetween_Zarzakh(t *testing.T) {
	deps := zarzakhDeps(t, zarzakhGates)
	require.Equal(t, []string{"A", "B", "C", "D", "E"},
		routeNames(t, deps, map[string]any{"from_system": "A", "to_system": "E"}))
	require.Equal(t, []string{"A", "Zarzakh", "E"},
		routeNames(t, deps, map[string]any{"from_system": "A", "to_system": "E", "allow_zarzakh": true}))
}

func TestJumpsBetween_ViaZarzakhLeavesByEntryGate(t *testing.T) {
	deps := zarzakhDeps(t, zarzakhGates)
	args := map[string]any{"from_system": "A", "to_system": "B", "via": []any{"Zarzakh"}}
	require.Equal(t, []string{"A", "Zarzakh", "A", "B"}, routeNames(t, deps, args))

	// F is behind Zarzakh only: entering from A, the pilot cannot leave to F.
	res := zarzakhCall(t, deps, "get_jumps_between",
		map[string]any{"from_system": "A", "to_system": "F", "via": []any{"Zarzakh"}})
	require.Nil(t, res.Data)
	require.Equal(t, "No route found from Zarzakh to F (leg 2 of 2).", res.Text)

	// A repeated via stop does not release the entry gate.
	args["via"] = []any{"Zarzakh", "Zarzakh"}
	require.Equal(t, []string{"A", "Zarzakh", "A", "B"}, routeNames(t, deps, args))

	// Starting in Zarzakh, any gate is open.
	require.Equal(t, []string{"Zarzakh", "F"}, routeNames(t, deps,
		map[string]any{"from_system": "Zarzakh", "to_system": "F", "via": []any{"Zarzakh"}}))

	args = map[string]any{"from_system": "A", "to_system": "F", "via": []any{"Zarzakh"}, "allow_zarzakh": true}
	require.Equal(t, []string{"A", "Zarzakh", "F"}, routeNames(t, deps, args))
}

func TestJumpsBetween_ViaZarzakhPicksTheShortestEntryGate(t *testing.T) {
	// P is the nearest way into Zarzakh but leads nowhere else; R is one jump further and next to B.
	deps := zarzakhDeps(t, [][2]string{
		{"A", "P"}, {"P", "Zarzakh"}, {"A", "Q"}, {"Q", "R"}, {"R", "Zarzakh"}, {"R", "B"},
	})
	args := map[string]any{"from_system": "A", "to_system": "B", "via": []any{"Zarzakh"}}
	require.Equal(t, []string{"A", "Q", "R", "Zarzakh", "R", "B"}, routeNames(t, deps, args))

	// An avoided system is not used as the gate.
	args["avoid"] = []any{"R"}
	res := zarzakhCall(t, deps, "get_jumps_between", args)
	require.Nil(t, res.Data, res.Text)
}

func TestJumpDistances_Zarzakh(t *testing.T) {
	deps := zarzakhDeps(t, zarzakhGates)
	args := map[string]any{"origin": "A", "systems": []any{"Zarzakh", "E", "F"}}
	d := requireDataIs[JumpDistances](t, zarzakhCall(t, deps, "get_jump_distances", args))
	require.Equal(t, []string{"F"}, d.Unreachable)
	require.Equal(t, "Zarzakh", d.Distances[0].System)
	require.Equal(t, 4, d.Distances[1].Jumps)

	args["allow_zarzakh"] = true
	d = requireDataIs[JumpDistances](t, zarzakhCall(t, deps, "get_jump_distances", args))
	require.Empty(t, d.Unreachable)
	require.Equal(t, 2, d.Distances[1].Jumps)
}

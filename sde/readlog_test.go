package sde

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// A star map that cannot be read answers "no gates" and stays cached, so the log must say it.
func TestMapCaches_FailedReadsAreLogged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sde.sqlite")
	writeSDE(t, path, []string{"mapSolarSystemJumps", "mapSolarSystems"}, nil) // the tables lack the columns
	s, err := OpenWithReload(path, 0)
	require.NoError(t, err)
	defer s.Close()
	buf := captureLog(t)

	mc := s.ensureMapCaches()
	require.Empty(t, mc.adj)
	require.Empty(t, mc.sec)
	require.Contains(t, buf.String(), `query="system jumps"`)
	require.Contains(t, buf.String(), `query="system security"`)
}

func TestMapCaches_GoodReadLogsNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sde.sqlite")
	writeSDE(t, path, nil, [][2]int{{1, 2}})
	s, err := OpenWithReload(path, 0)
	require.NoError(t, err)
	defer s.Close()
	buf := captureLog(t)

	mc := s.ensureMapCaches()
	require.Equal(t, []int{2}, mc.adj[1])
	require.InDelta(t, 0.9, mc.sec[2], 1e-9)
	require.NotContains(t, buf.String(), "sde index")
}

func TestFindStations_FailedReadIsLogged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sde.sqlite")
	writeSDE(t, path, []string{"staStations"}, [][2]int{{1, 2}}) // staStations lacks the columns
	s, err := OpenWithReload(path, 0)
	require.NoError(t, err)
	defer s.Close()
	buf := captureLog(t)

	require.Empty(t, s.FindStations(StationFilter{}))
	require.Contains(t, buf.String(), "query=stations")
}

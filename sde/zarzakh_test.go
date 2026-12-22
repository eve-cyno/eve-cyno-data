package sde

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// zarzakhMap: 1-2-3-4-5 is the long way round; Zarzakh links 1, 5 and 6, and 6 has no other gate.
func zarzakhMap(t *testing.T) *SDE {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sde.sqlite")
	writeSDE(t, path, nil, [][2]int{
		{1, 2}, {2, 3}, {3, 4}, {4, 5},
		{1, zarzakhSystemID}, {zarzakhSystemID, 5}, {zarzakhSystemID, 6},
	})
	s, _ := openWithClock(t, path, time.Minute)
	return s
}

func TestGetJumpsPathOpts_NoZarzakhTransitByDefault(t *testing.T) {
	s := zarzakhMap(t)
	path, _ := s.GetJumpsPathOpts(1, 5, RouteOptions{})
	require.Equal(t, []int{1, 2, 3, 4, 5}, path)
	path, _ = s.GetJumpsPath(1, 5, false)
	require.Equal(t, []int{1, 2, 3, 4, 5}, path)
	path, _ = s.GetJumpsPathOpts(1, 6, RouteOptions{})
	require.Nil(t, path, "6 is only behind Zarzakh")
}

func TestGetJumpsPathOpts_AllowZarzakh(t *testing.T) {
	s := zarzakhMap(t)
	path, _ := s.GetJumpsPathOpts(1, 5, RouteOptions{AllowZarzakh: true})
	require.Equal(t, []int{1, zarzakhSystemID, 5}, path)
}

func TestGetJumpsPathOpts_ZarzakhAsEndpoint(t *testing.T) {
	s := zarzakhMap(t)
	path, _ := s.GetJumpsPathOpts(1, zarzakhSystemID, RouteOptions{})
	require.Equal(t, []int{1, zarzakhSystemID}, path)
	path, _ = s.GetJumpsPathOpts(zarzakhSystemID, 6, RouteOptions{})
	require.Equal(t, []int{zarzakhSystemID, 6}, path)
}

func TestJumpDistances_NoZarzakhTransitByDefault(t *testing.T) {
	s := zarzakhMap(t)
	d := s.JumpDistances(1, false, nil)
	require.Equal(t, 1, d[zarzakhSystemID])
	require.Equal(t, 4, d[5])
	require.NotContains(t, d, 6)

	d = s.JumpDistancesZarzakh(1, false, nil, nil, true)
	require.Equal(t, 2, d[5])
	require.Equal(t, 2, d[6])

	d = s.JumpDistances(zarzakhSystemID, false, nil)
	require.Equal(t, 1, d[5])
	require.Equal(t, 1, d[6])
}

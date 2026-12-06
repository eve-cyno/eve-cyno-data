package industry

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// ESI reports reactions as 9 (11 too, UNVERIFIED); the engine uses 11. Other known ids map to themselves.
func TestActivityFromESI(t *testing.T) {
	got, ok := ActivityFromESI(9)
	require.True(t, ok)
	require.Equal(t, int8(11), got)
	got, ok = ActivityFromESI(11)
	require.True(t, ok)
	require.Equal(t, int8(11), got)
	for _, id := range []int32{1, 3, 4, 5, 7, 8} {
		got, ok := ActivityFromESI(id)
		require.True(t, ok, id)
		require.Equal(t, int8(id), got, id)
	}
	for _, id := range []int32{0, 2, 6, 10, -1, 300} {
		_, ok := ActivityFromESI(id)
		require.False(t, ok, id)
	}
}

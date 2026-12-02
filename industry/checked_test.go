package industry

import (
	"math"
	"math/big"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMulChecked(t *testing.T) {
	for _, c := range []struct {
		a, b, want int64
		ok         bool
	}{
		{0, math.MaxInt64, 0, true},
		{math.MinInt64, 0, 0, true},
		{3, 4, 12, true},
		{-3, 4, -12, true},
		{-3, -4, 12, true},
		{1 << 31, 1 << 31, 1 << 62, true},
		{1 << 62, 2, 0, false},
		{1 << 62, -2, math.MinInt64, true}, // exactly -2^63 fits
		{-1 << 63, -1, 0, false},
		{-1 << 63, 1, math.MinInt64, true},
		{math.MaxInt64, 2, 0, false},
		{math.MaxInt64, -1, -math.MaxInt64, true},
		{3_037_000_500, 3_037_000_500, 0, false}, // 9.22337203700025e18 > MaxInt64
		{3_037_000_499, 3_037_000_499, 9_223_372_030_926_249_001, true},
	} {
		got, ok := mulChecked(c.a, c.b)
		require.Equal(t, c.ok, ok, "%d*%d", c.a, c.b)
		if ok {
			require.Equal(t, c.want, got, "%d*%d", c.a, c.b)
		}
	}
}

func TestAddChecked(t *testing.T) {
	for _, c := range []struct {
		a, b, want int64
		ok         bool
	}{
		{1, 2, 3, true},
		{math.MaxInt64, 1, 0, false},
		{math.MaxInt64, 0, math.MaxInt64, true},
		{math.MinInt64, -1, 0, false},
		{math.MinInt64, math.MaxInt64, -1, true},
		{math.MaxInt64, math.MinInt64, -1, true},
		{-5, 3, -2, true},
	} {
		got, ok := addChecked(c.a, c.b)
		require.Equal(t, c.ok, ok, "%d+%d", c.a, c.b)
		if ok {
			require.Equal(t, c.want, got, "%d+%d", c.a, c.b)
		}
	}
}

func TestBigToInt64(t *testing.T) {
	v, ok := bigToInt64(big.NewInt(math.MaxInt64))
	require.True(t, ok)
	require.Equal(t, int64(math.MaxInt64), v)
	_, ok = bigToInt64(new(big.Int).Add(big.NewInt(math.MaxInt64), big.NewInt(1)))
	require.False(t, ok)
	_, ok = bigToInt64(new(big.Int).Sub(big.NewInt(math.MinInt64), big.NewInt(1)))
	require.False(t, ok)
}

func FuzzMulChecked(f *testing.F) {
	for _, s := range [][2]int64{{1 << 62, 2}, {-1 << 63, -1}, {3, 4}, {math.MaxInt64, math.MaxInt64}, {0, -7}} {
		f.Add(s[0], s[1])
	}
	f.Fuzz(func(t *testing.T, a, b int64) {
		want := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
		got, ok := mulChecked(a, b)
		require.Equal(t, want.IsInt64(), ok)
		if ok {
			require.Equal(t, want.Int64(), got)
		}
		sum := new(big.Int).Add(big.NewInt(a), big.NewInt(b))
		gs, oks := addChecked(a, b)
		require.Equal(t, sum.IsInt64(), oks)
		if oks {
			require.Equal(t, sum.Int64(), gs)
		}
	})
}

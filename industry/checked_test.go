package industry

import (
	"math"
	"math/big"
	"testing"
	"time"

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

// naiveAttempts is the original, slow AttemptsForConfidence: every n sums
// its binomials from scratch. It is the reference the incremental code must
// match.
func naiveAttempts(copies, pNum, pDen, confE4 int64) (int64, bool) {
	if copies <= 0 || pNum <= 0 || pDen <= 0 || pNum > pDen || confE4 <= 0 || confE4 > 10_000 {
		return 0, false
	}
	p, q := bi(pNum), bi(pDen-pNum)
	slack := bi(10_000 - confE4)
	for n := copies; n <= 400; n++ {
		fail := new(big.Int)
		for k := int64(0); k < copies && k <= n; k++ {
			t := new(big.Int).Binomial(n, k)
			t.Mul(t, new(big.Int).Exp(p, bi(k), nil))
			t.Mul(t, new(big.Int).Exp(q, bi(n-k), nil))
			fail.Add(fail, t)
		}
		total := new(big.Int).Exp(bi(pDen), bi(n), nil)
		if new(big.Int).Mul(fail, bi(10_000)).Cmp(new(big.Int).Mul(slack, total)) <= 0 {
			return n, true
		}
	}
	return 0, false
}

func TestAttemptsForConfidenceMatchesNaive(t *testing.T) {
	for _, copies := range []int64{1, 2, 3, 5, 8} {
		for _, p := range [][2]int64{{1, 2}, {91, 240}, {1, 10}, {3, 4}, {5, 5}, {2, 4}, {1, 40}} {
			for _, conf := range []int64{1, 5000, 9000, 9500, 9999, 10000} {
				want, wok := naiveAttempts(copies, p[0], p[1], conf)
				if conf == 10_000 && p[0] < p[1] {
					wok = false // the naive loop would only run into its own bound
				}
				if wok && want > 400 {
					continue
				}
				got, ok := AttemptsForConfidence(copies, p[0], p[1], conf)
				if !wok && ok && got > 400 {
					continue // beyond the naive reference's bound
				}
				require.Equal(t, wok, ok, "%d %v %d", copies, p, conf)
				require.Equal(t, want, got, "%d %v %d", copies, p, conf)
			}
		}
	}
}

func TestAttemptsForConfidenceCertainSuccess(t *testing.T) {
	// P = 1 and confidence 100 %: exactly one attempt per copy.
	n, ok := AttemptsForConfidence(3, 5, 5, 10_000)
	require.True(t, ok)
	require.Equal(t, int64(3), n)
	n, ok = AttemptsForConfidence(1, 1, 1, 10_000)
	require.True(t, ok)
	require.Equal(t, int64(1), n)
	// P < 1 never reaches 100 %.
	n, ok = AttemptsForConfidence(3, 239, 240, 10_000)
	require.False(t, ok)
	require.Zero(t, n)
	// Above 100 % is invalid for any probability.
	_, ok = AttemptsForConfidence(3, 5, 5, 10_001)
	require.False(t, ok)
}

// Bounded work: many copies at a low probability once ran for minutes. The
// answer may be a number or (0, false); it must come back fast.
func TestAttemptsForConfidenceBoundedWork(t *testing.T) {
	for _, c := range []struct{ copies, num, den int64 }{
		{50, 1, 100}, {100, 1, 100}, {5000, 1, 100}, {20_000, 1, 2}, {1_000_000, 1, 2},
	} {
		start := time.Now()
		AttemptsForConfidence(c.copies, c.num, c.den, 9000)
		require.Less(t, time.Since(start), 3*time.Second, "%v", c)
	}
}

// The reason of a refusal names the bound that was hit.
func TestAttemptsForConfidenceReasons(t *testing.T) {
	n, why := attemptsForConfidence(3, 1, 2, 9000)
	require.Equal(t, int64(9), n) // 3 successes of fair coin flips at 0.9
	require.Equal(t, "", why)
	_, why = attemptsForConfidence(maxConfidenceAttempts+1, 1, 2, 9000)
	require.Equal(t, confCopiesBound, why)
	// Many copies at a low probability run out of work long before the
	// attempt bound.
	_, why = attemptsForConfidence(5000, 1, 100, 9000)
	require.Equal(t, confWorkBound, why)
	// One copy at one in 100000: 20000 attempts are not enough and the work
	// stays under its bound.
	_, why = attemptsForConfidence(1, 1, 100_000, 9000)
	require.Equal(t, confNoAnswer, why)
	_, why = attemptsForConfidence(3, 1, 2, 10_000)
	require.Equal(t, confInvalid, why)
}

func TestAttemptsOverflowAndNegative(t *testing.T) {
	// ceil(MaxInt64 x 2 / 1) does not fit int64.
	n, ok := Attempts(math.MaxInt64, 1, 2)
	require.False(t, ok)
	require.Zero(t, n)
	n, ok = Attempts(math.MaxInt64, 1, 1)
	require.True(t, ok)
	require.Equal(t, int64(math.MaxInt64), n)
	// A negative copy count is rejected, not turned into a negative result.
	n, ok = Attempts(-1, 1, 2)
	require.False(t, ok)
	require.Zero(t, n)
	n, ok = Attempts(0, 1, 2)
	require.True(t, ok)
	require.Zero(t, n)
}

func TestThirtyDayCapOverflow(t *testing.T) {
	// Exact seconds per run 1e12/1e16 s: the cap is about 2.6e20 runs.
	tiny := TimeModifier{StructureE4: 1, RigE4: -9_999_999_999, SecurityE4: 1}
	c, ok := ThirtyDayCap(1, tiny)
	require.False(t, ok)
	require.Zero(t, c)
	// A base time of 1e9 with the same factors fits: 2592000 x 1e16 / 1e11 + 1.
	c, ok = ThirtyDayCap(1_000_000_000, TimeModifier{StructureE4: 1, RigE4: -9_999_999_999, SecurityE4: 1})
	require.True(t, ok)
	require.Equal(t, int64(259_200_000_001), c)
}

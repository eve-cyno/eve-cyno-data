package industry

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

func eq(t *testing.T, got, want int64) {
	t.Helper()
	if got != want {
		t.Errorf("got %d, want %d", got, want)
	}
}

func TestRequiredMaterialGoldens(t *testing.T) {
	ec := MaterialModifier{ME: 10, StructureE4: 9900}
	eq(t, RequiredMaterial(7, 173, ec), 1079) // not 1080: round(…,2) before ceil (engine §8 layer 4)
	tie := MaterialModifier{ME: 2, StructureE4: 9900}
	eq(t, RequiredMaterial(25, 51, tie), 1238) // exactly 1237.005; HalfUp gives 1238, doubles give 1237
	rx := MaterialModifier{StructureE4: 10000, RigFactorsE10: []int64{9_780_000_000}}
	eq(t, RequiredMaterial(100, 100, rx), 9780)
	eq(t, RequiredMaterial(100, 5, rx), 489)
	eq(t, RequiredMaterial(10, 1, MaterialModifier{ME: 10, StructureE4: 9900, RigFactorsE10: []int64{9_580_000_000}}), 10) // max(runs, …)
}

func TestJobSecondsGoldens(t *testing.T) {
	sot := TimeModifier{TE: 20, SkillsE4: []int64{8000, 8500}, StructureE4: 7000, RigFactorsE10: []int64{5_800_000_000}}
	eq(t, JobSeconds(1, 9_000_000, sot), 1_987_776)
	eq(t, JobSeconds(40, 16_000, sot), 141_353)
}

func TestInventionGoldens(t *testing.T) {
	n, d := InventionProbability(2600, 5, 5, 5, 10000)
	eq(t, n, 91)
	eq(t, d, 240)
	a, ok := Attempts(10, 91, 240)
	require.True(t, ok)
	eq(t, a, 27) // ceil(10 x 240 / 91) = ceil(26.37)
	a, ok = Attempts(1, 91, 240)
	require.True(t, ok)
	eq(t, a, 3)
}

func TestInventionProbabilityCapsAtOne(t *testing.T) {
	// 100% base x 1.5 (level-5 skills) x 1.9 (decryptor) would be 2.85.
	n, d := InventionProbability(10000, 5, 5, 5, 19000)
	eq(t, n, 1)
	eq(t, d, 1)
	// A probability below 1 is untouched.
	n, d = InventionProbability(2600, 5, 5, 5, 10000)
	eq(t, n, 91)
	eq(t, d, 240)
}

func TestAttemptsGoldens(t *testing.T) {
	a, ok := Attempts(2, 273, 400) // ceil(800/273) = ceil(2.93)
	require.True(t, ok)
	eq(t, a, 3)
	a, ok = Attempts(273, 273, 400) // exact: 400
	require.True(t, ok)
	eq(t, a, 400)
}

func TestAttemptsZeroProbability(t *testing.T) {
	for _, num := range []int64{0, -1} {
		a, ok := Attempts(10, num, 240)
		require.False(t, ok)
		eq(t, a, 0)
	}
	a, ok := Attempts(10, 91, 0)
	require.False(t, ok)
	eq(t, a, 0)
}

func TestAttemptsForConfidence(t *testing.T) {
	for _, c := range []struct {
		name                           string
		copies, num, den, confE4, want int64
	}{
		// (149/240)^4 = 0.1486 > 0.1 and (149/240)^5 = 0.0922 <= 0.1
		{"0.9, 1 copy, P 91/240", 1, 91, 240, 9000, 5},
		// 1 - (1/2)^3 = 0.875 < 0.9 <= 0.9375 = 1 - (1/2)^4
		{"0.9, 1 copy, P 1/2", 1, 1, 2, 9000, 4},
		// P(X >= 2 in 2 tosses) = 0.25 < 0.5; in 3 it is 4/8 = 0.5, exactly
		// the target, so 3 counts
		{"0.5, 2 copies, P 1/2 (boundary)", 2, 1, 2, 5000, 3},
		// every attempt succeeds: one attempt per copy
		{"certain success", 3, 5, 5, 9999, 3},
	} {
		n, ok := AttemptsForConfidence(c.copies, c.num, c.den, c.confE4)
		require.True(t, ok, c.name)
		require.Equal(t, c.want, n, c.name)
	}
}

func TestAttemptsForConfidenceRejects(t *testing.T) {
	for _, c := range []struct{ copies, num, den, conf int64 }{
		{1, 0, 240, 9000},   // zero probability
		{1, 91, 0, 9000},    // zero denominator
		{1, 241, 240, 9000}, // P above 1
		{0, 91, 240, 9000},  // no copies
		{1, 91, 240, 0},     // confidence 0
		{1, 91, 240, 10001}, // confidence above 1
		{1, 91, 240, 10000}, // confidence 1 needs infinite attempts when P < 1
	} {
		n, ok := AttemptsForConfidence(c.copies, c.num, c.den, c.conf)
		require.False(t, ok, "%v", c)
		require.Zero(t, n)
	}
}

func TestRequiredMaterialNoOverflow(t *testing.T) {
	eq(t, RequiredMaterial(1_000_000, 10_000_000, NoBonus), 10_000_000_000_000)
}

func TestThirtyDayCap(t *testing.T) {
	c, ok := ThirtyDayCap(10_800, TimeModifier{SkillsE4: []int64{10000}, StructureE4: 10000})
	require.True(t, ok)
	eq(t, c, 241) // floor(2,592,000 / 10,800) = 240, plus one
}

func TestThirtyDayCapZero(t *testing.T) {
	neutral := TimeModifier{SkillsE4: []int64{10000}, StructureE4: 10000}
	c, ok := ThirtyDayCap(0, neutral)
	require.False(t, ok)
	eq(t, c, 0)
	c, ok = ThirtyDayCap(-5, neutral)
	require.False(t, ok)
	eq(t, c, 0)
	// A zero structure factor makes the exact seconds zero too.
	c, ok = ThirtyDayCap(10_800, TimeModifier{SkillsE4: []int64{10000}})
	require.False(t, ok)
	eq(t, c, 0)
}

func TestRuleLabels(t *testing.T) {
	require.Equal(t, "HalfUp", RuleTie)
	require.Equal(t, "ceil", RuleTimeRounding)
	require.Equal(t, "oneRunMoreThanFits", RuleThirtyDay)
}

// Two rigs at -2.0 % and -2.4 % in null sec (x2.1) multiply (C9): the rig
// factor is (1 - 0.042) x (1 - 0.0504) = 0.958 x 0.9496 = 0.9097168.
//
//	material: 10 runs x 100 x 0.9 x 0.99 x 0.9097168 = 810.5576688,
//	          round 810.56, ceil 811 (sum, 1 - 0.0924 = 0.9076: 808.6716 -> 809)
//	time:     10,000 s x 0.9097168 = 9097.168 -> 9098
func TestRigFactorsMultiplyHand(t *testing.T) {
	two := []int64{9_580_000_000, 9_496_000_000}
	eq(t, RequiredMaterial(10, 100, MaterialModifier{ME: 10, StructureE4: 9900, RigFactorsE10: two}), 811)
	eq(t, RequiredMaterial(10, 100, MaterialModifier{ME: 10, StructureE4: 9900, RigFactorsE10: []int64{9_076_000_000}}), 809)
	eq(t, JobSeconds(1, 10_000, TimeModifier{StructureE4: 10000, RigFactorsE10: two}), 9098)
	f, ok := rigFactors([]int64{-20000 * 21000, -24000 * 21000}, RigOverlapMultiply)
	require.True(t, ok)
	require.Equal(t, two, f)
}

// rigFactors: one factor per rig (multiply, also the default ""), one summed
// factor (sum), the factor of the largest |bonus x sec| (strongest, the first
// in rig order on a tie); none for no rig. Any factor at or below zero is
// not ok.
func TestRigFactorsModes(t *testing.T) {
	p := []int64{-420_000_000, -504_000_000}
	for _, c := range []struct {
		mode RigOverlap
		want []int64
	}{
		{"", []int64{9_580_000_000, 9_496_000_000}},
		{RigOverlapMultiply, []int64{9_580_000_000, 9_496_000_000}},
		{RigOverlapSum, []int64{9_076_000_000}},
		{RigOverlapStrongest, []int64{9_496_000_000}},
	} {
		f, ok := rigFactors(p, c.mode)
		require.True(t, ok, "%q", c.mode)
		require.Equal(t, c.want, f, "%q", c.mode)
	}
	f, ok := rigFactors([]int64{300_000_000, -420_000_000}, RigOverlapStrongest)
	require.True(t, ok)
	require.Equal(t, []int64{9_580_000_000}, f, "|bonus x sec|, not the signed minimum")
	f, ok = rigFactors([]int64{-420_000_000, 420_000_000}, RigOverlapStrongest)
	require.True(t, ok)
	require.Equal(t, []int64{9_580_000_000}, f, "a tie keeps the first rig")
	// The signed minimum would pick -300M here; |bonus x sec| picks +420M.
	f, ok = rigFactors([]int64{-300_000_000, 420_000_000}, RigOverlapStrongest)
	require.True(t, ok)
	require.Equal(t, []int64{10_420_000_000}, f, "|bonus x sec| picks the positive product")
	// The signed minimum would pick -420M; the tie keeps the first, +420M.
	f, ok = rigFactors([]int64{420_000_000, -420_000_000}, RigOverlapStrongest)
	require.True(t, ok)
	require.Equal(t, []int64{10_420_000_000}, f, "a tie keeps the first rig, whatever its sign")
	for _, mode := range []RigOverlap{"", RigOverlapMultiply, RigOverlapSum, RigOverlapStrongest} {
		f, ok := rigFactors(nil, mode)
		require.True(t, ok)
		require.Empty(t, f)
	}
	// Two -50 % x 1.9 time rigs: sum is 1 - 1.9 < 0, multiply 0.05 x 0.05 > 0.
	big := []int64{-500_000 * 19000, -500_000 * 19000}
	_, ok = rigFactors(big, RigOverlapSum)
	require.False(t, ok)
	f, ok = rigFactors(big, RigOverlapMultiply)
	require.True(t, ok)
	require.Equal(t, []int64{500_000_000, 500_000_000}, f)
	_, ok = rigFactors([]int64{-10_000_000_000}, RigOverlapMultiply)
	require.False(t, ok, "a factor of exactly zero is not ok")
}

// Pack values and the number of rigs are not bounded, so a sum or a factor
// past int64 is not ok (the caller blocks) instead of wrapping around.
func TestRigFactorsOverflow(t *testing.T) {
	m := int64(math.MaxInt64)
	for _, c := range []struct {
		p    []int64
		mode RigOverlap
	}{
		{[]int64{m, m}, RigOverlapSum},            // the sum wraps to -2, factor 1e10 - 2
		{[]int64{m / 2, m / 2, 3}, RigOverlapSum}, // wraps past MaxInt64
		{[]int64{m}, RigOverlapSum},               // 1e10 + MaxInt64
		{[]int64{m}, RigOverlapMultiply},
		{[]int64{m}, RigOverlapStrongest},
		{[]int64{math.MinInt64, 1}, RigOverlapStrongest},
	} {
		_, ok := rigFactors(c.p, c.mode)
		require.False(t, ok, "%v %q", c.p, c.mode)
	}
}

// One rig gives the same factor in all three modes.
func TestRigFactorsOneRigAllModes(t *testing.T) {
	for _, p := range []int64{-420_000_000, -504_000_000, 300_000_000} {
		want, ok := rigFactors([]int64{p}, RigOverlapMultiply)
		require.True(t, ok)
		for _, mode := range []RigOverlap{"", RigOverlapSum, RigOverlapStrongest} {
			got, ok := rigFactors([]int64{p}, mode)
			require.True(t, ok)
			require.Equal(t, want, got, "%d %q", p, mode)
		}
	}
}

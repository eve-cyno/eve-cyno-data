package industry

import (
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
	ec := MaterialModifier{ME: 10, StructureE4: 9900, SecurityE4: 10000}
	eq(t, RequiredMaterial(7, 173, ec), 1079) // not 1080: round(…,2) before ceil (engine §8 layer 4)
	tie := MaterialModifier{ME: 2, StructureE4: 9900, SecurityE4: 10000}
	eq(t, RequiredMaterial(25, 51, tie), 1238) // exactly 1237.005; HalfUp gives 1238, doubles give 1237
	rx := MaterialModifier{StructureE4: 10000, RigE4: -20000, SecurityE4: 11000}
	eq(t, RequiredMaterial(100, 100, rx), 9780)
	eq(t, RequiredMaterial(100, 5, rx), 489)
	eq(t, RequiredMaterial(10, 1, MaterialModifier{ME: 10, StructureE4: 9900, RigE4: -20000, SecurityE4: 21000}), 10) // max(runs, …)
}

func TestJobSecondsGoldens(t *testing.T) {
	sot := TimeModifier{TE: 20, SkillsE4: []int64{8000, 8500}, StructureE4: 7000, RigE4: -200000, SecurityE4: 21000}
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
	c, ok := ThirtyDayCap(10_800, TimeModifier{SkillsE4: []int64{10000}, StructureE4: 10000, SecurityE4: 10000})
	require.True(t, ok)
	eq(t, c, 241) // floor(2,592,000 / 10,800) = 240, plus one
}

func TestThirtyDayCapZero(t *testing.T) {
	neutral := TimeModifier{SkillsE4: []int64{10000}, StructureE4: 10000, SecurityE4: 10000}
	c, ok := ThirtyDayCap(0, neutral)
	require.False(t, ok)
	eq(t, c, 0)
	c, ok = ThirtyDayCap(-5, neutral)
	require.False(t, ok)
	eq(t, c, 0)
	// A zero structure factor makes the exact seconds zero too.
	c, ok = ThirtyDayCap(10_800, TimeModifier{SkillsE4: []int64{10000}, SecurityE4: 10000})
	require.False(t, ok)
	eq(t, c, 0)
}

func TestRuleLabels(t *testing.T) {
	require.Equal(t, "HalfUp", RuleTie)
	require.Equal(t, "ceil", RuleTimeRounding)
	require.Equal(t, "oneRunMoreThanFits", RuleThirtyDay)
}

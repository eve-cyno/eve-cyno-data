package industry

import (
	"math/big"
	"math/bits"
)

// Rule labels name the unverified readings the planner reports as warnings.
// They are strings so callers can put them in output without conversion.
const (
	// RuleTie is the tie rule for round(x, 2): HalfUp rounds an exact half
	// up. UNVERIFIED until the in-game case.
	RuleTie = "HalfUp"
	// RuleTimeRounding is the single rounding of job time (UNVERIFIED).
	RuleTimeRounding = "ceil"
	// RuleThirtyDay is the run-cap reading (UNVERIFIED): one run more than
	// fits into 30 days.
	RuleThirtyDay = "oneRunMoreThanFits"
)

// mulChecked returns a*b and false when the exact product does not fit int64.
func mulChecked(a, b int64) (int64, bool) {
	neg := (a < 0) != (b < 0)
	ua, ub := absU64(a), absU64(b)
	hi, lo := bits.Mul64(ua, ub)
	if hi != 0 {
		return 0, false
	}
	if neg {
		if lo > 1<<63 {
			return 0, false
		}
		return int64(-lo), true // -2^63 wraps to itself, which is correct
	}
	if lo > 1<<63-1 {
		return 0, false
	}
	return int64(lo), true
}

func absU64(v int64) uint64 {
	if v < 0 {
		return -uint64(v)
	}
	return uint64(v)
}

// addChecked returns a+b and false on int64 overflow.
func addChecked(a, b int64) (int64, bool) {
	s := a + b
	if (a >= 0) == (b >= 0) && (s >= 0) != (a >= 0) {
		return 0, false
	}
	return s, true
}

// bigToInt64 returns v and whether it fits int64.
func bigToInt64(v *big.Int) (int64, bool) {
	if !v.IsInt64() {
		return 0, false
	}
	return v.Int64(), true
}

// maxConfidenceAttempts bounds the AttemptsForConfidence search.
const maxConfidenceAttempts = 20_000

// AttemptsForConfidence is the smallest n such that at least copies of n
// independent attempts (each succeeding with probability pNum/pDen) succeed
// with probability >= confE4/10000. Exact (big.Int). ok is false for a zero
// or invalid probability, no copies, a confidence outside (0, 1), or when the
// search bound is exceeded.
func AttemptsForConfidence(copies, pNum, pDen, confE4 int64) (int64, bool) {
	if copies <= 0 || pNum <= 0 || pDen <= 0 || pNum > pDen || confE4 <= 0 || confE4 >= 10_000 {
		return 0, false
	}
	p, q := bi(pNum), bi(pDen-pNum)
	slack := bi(10_000 - confE4)
	for n := copies; n <= maxConfidenceAttempts; n++ {
		// fail = sum_{k<copies} C(n,k) p^k q^(n-k); need fail/den^n <= slack/10000.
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

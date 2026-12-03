package industry

import (
	"math/big"
	"math/bits"
)

// Rule labels name the unverified readings the planner reports as warnings.
// They are strings so callers can put them in output without conversion.
const (
	// RuleTie is the tie rule for round(x, 2) in the material formula: HalfUp
	// rounds an exact half toward +infinity (floor(x + 1/2)), which is up for
	// the positive values the formula produces; it is not "away from zero".
	// UNVERIFIED: no in-game case has been observed that separates half up
	// from half even or from the game's own floating-point rounding (a tie
	// such as 25 runs x 51 base at ME 2 on a 0.99 structure is exactly
	// 1237.005, where HalfUp gives 1238 and doubles give 1237).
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

// maxConfidenceAttempts bounds the AttemptsForConfidence search by attempts.
const maxConfidenceAttempts = 20_000

// maxConfidenceWork bounds the AttemptsForConfidence search by work, counted
// in machine words touched by the big-integer updates. About one second of
// CPU on a laptop; the attempts bound alone does not cap the time, because
// the numbers grow with n and the vector with the copy count.
const maxConfidenceWork = 400_000_000

// AttemptsForConfidence is the smallest n such that at least copies of n
// independent attempts (each succeeding with probability pNum/pDen) succeed
// with probability >= confE4/10000. Exact (big.Int). ok is false for a zero
// or invalid probability, no copies, a confidence outside (0, 1], when
// confidence 1 is asked at a probability below 1 (no finite n reaches it),
// or when the attempts or work bound is exceeded. Probability 1 at
// confidence 1 needs exactly copies attempts.
//
// The failure weight fail(n) = sum over k < copies of C(n,k) p^k q^(n-k)
// (p = pNum, q = pDen-pNum, over pDen^n) is carried from n-1 to n with
// Pascal's rule, T(n,k) = q T(n-1,k) + p T(n-1,k-1), so each step costs
// O(copies) small multiplications instead of a fresh binomial sum.
func AttemptsForConfidence(copies, pNum, pDen, confE4 int64) (int64, bool) {
	n, why := attemptsForConfidence(copies, pNum, pDen, confE4)
	return n, why == ""
}

// Why AttemptsForConfidence found no answer; the empty string is success.
const (
	confInvalid     = "the probability, copies or confidence are not valid"
	confCopiesBound = "the copies count exceeds the attempt bound of 20000"
	confWorkBound   = "the work bound of the confidence search was exceeded"
	confNoAnswer    = "no attempt count up to the attempt bound of 20000 reaches the confidence"
)

// attemptsForConfidence is AttemptsForConfidence with the reason it has no
// answer (one of the conf* constants), or "" when it has one.
func attemptsForConfidence(copies, pNum, pDen, confE4 int64) (int64, string) {
	if copies <= 0 || pNum <= 0 || pDen <= 0 || pNum > pDen || confE4 <= 0 || confE4 > 10_000 {
		return 0, confInvalid
	}
	if confE4 == 10_000 && pNum < pDen {
		return 0, confInvalid
	}
	if copies > maxConfidenceAttempts {
		return 0, confCopiesBound
	}
	if g := new(big.Int).GCD(nil, nil, bi(pNum), bi(pDen)); g.IsInt64() && g.Int64() > 1 {
		pNum, pDen = pNum/g.Int64(), pDen/g.Int64()
	}
	p, q, den := bi(pNum), bi(pDen-pNum), bi(pDen)
	slack := bi(10_000 - confE4)
	denBits := int64(den.BitLen())
	// t[k] = C(n,k) p^k q^(n-k); fail = sum of t[0..copies-1].
	t := make([]*big.Int, copies)
	for k := range t {
		t[k] = new(big.Int)
	}
	t[0].SetInt64(1)
	total := bi(1) // pDen^n
	tmp, lhs, rhs, fail := new(big.Int), new(big.Int), new(big.Int), new(big.Int)
	var work int64
	for n := int64(1); n <= maxConfidenceAttempts; n++ {
		top := min(n, copies-1)
		words := n*denBits/64 + 1
		work += 3 * (top + 1) * words
		if work > maxConfidenceWork {
			return 0, confWorkBound
		}
		for k := top; k >= 0; k-- {
			t[k].Mul(t[k], q)
			if k > 0 {
				t[k].Add(t[k], tmp.Mul(t[k-1], p))
			}
		}
		total.Mul(total, den)
		if n < copies {
			continue
		}
		fail.SetInt64(0)
		for k := int64(0); k < copies; k++ {
			fail.Add(fail, t[k])
		}
		// need fail/den^n <= slack/10000.
		if lhs.Mul(fail, bi(10_000)).Cmp(rhs.Mul(slack, total)) <= 0 {
			return n, ""
		}
	}
	return 0, confNoAnswer
}

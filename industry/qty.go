package industry

import "math/big"

// MaterialModifier holds the inputs of the material rule. StructureE4 is E4
// (ten-thousandths). RigFactorsE10 are the rig factors at scale 1e10, each
// 1e10 + bonus x security multiplier (both E4), for example 9,580,000,000 for
// a -2.0 % rig at x2.1; the rig term is their product (rigFactors builds the
// list; none means no rig).
type MaterialModifier struct {
	ME, StructureE4 int64
	RigFactorsE10   []int64
}

// NoBonus is the neutral material modifier. Reactions pass ME 0 and
// StructureE4 10000.
var NoBonus = MaterialModifier{StructureE4: 10000}

const e10 = int64(10_000_000_000)

// applyRigs multiplies num by every rig factor and den by 1e10 for each.
func applyRigs(num, den *big.Int, factors []int64) {
	for _, f := range factors {
		num.Mul(num, bi(f))
		den.Mul(den, bi(e10))
	}
}

func bi(v int64) *big.Int { return big.NewInt(v) }

func mul(xs ...*big.Int) *big.Int {
	r := big.NewInt(1)
	for _, x := range xs {
		r.Mul(r, x)
	}
	return r
}

// ceilDiv returns ceil(n/d) for n >= 0, d > 0.
func ceilDiv(n, d *big.Int) *big.Int {
	q, m := new(big.Int).DivMod(n, d, new(big.Int))
	if m.Sign() > 0 {
		q.Add(q, big.NewInt(1))
	}
	return q
}

// RequiredMaterial is the per-job quantity (spec 6.1):
// max(runs, ceil(round(runs*base*(1-ME/100)*S*prod(rig factors), 2))).
func RequiredMaterial(runs, base int64, m MaterialModifier) int64 {
	v, _ := RequiredMaterialChecked(runs, base, m)
	return v
}

// RequiredMaterialChecked is RequiredMaterial that reports false when the
// exact result does not fit int64 (the returned value is then meaningless).
func RequiredMaterialChecked(runs, base int64, m MaterialModifier) (int64, bool) {
	n := mul(bi(runs), bi(base), bi(100-m.ME), bi(m.StructureE4))
	d := mul(bi(100), bi(10_000))
	applyRigs(n, d, m.RigFactorsE10)
	// r = floor((200N + D) / 2D) = round(N/D, 2) * 100, half up.
	r := new(big.Int).Mul(n, bi(200))
	r.Add(r, d)
	r.Div(r, new(big.Int).Mul(d, bi(2)))
	c := ceilDiv(r, bi(100))
	if c.Cmp(bi(runs)) < 0 {
		c = bi(runs)
	}
	return c.Int64(), c.IsInt64()
}

// TimeModifier holds the inputs of the job time rule. SkillsE4 has one
// factor per skill (8000 for Industry V, 8500 for Advanced Industry V).
// RigFactorsE10 are as in MaterialModifier.
type TimeModifier struct {
	TE            int64
	SkillsE4      []int64
	StructureE4   int64
	RigFactorsE10 []int64
}

// timeFrac returns the exact seconds of runs runs as num/den.
func timeFrac(runs, baseTime int64, t TimeModifier) (num, den *big.Int) {
	num = mul(bi(runs), bi(baseTime), bi(100-t.TE), bi(t.StructureE4))
	den = mul(bi(100), bi(10_000))
	applyRigs(num, den, t.RigFactorsE10)
	for _, s := range t.SkillsE4 {
		num.Mul(num, bi(s))
		den.Mul(den, bi(10_000))
	}
	return num, den
}

// JobSeconds is the exact job time, rounded up once. The value is meaningless
// when it leaves int64; the planner uses JobSecondsChecked.
func JobSeconds(runs, baseTime int64, t TimeModifier) int64 {
	v, _ := JobSecondsChecked(runs, baseTime, t)
	return v
}

// JobSecondsChecked is JobSeconds that reports false when the exact result
// does not fit int64 (the returned value is then meaningless).
func JobSecondsChecked(runs, baseTime int64, t TimeModifier) (int64, bool) {
	n, d := timeFrac(runs, baseTime, t)
	c := ceilDiv(n, d)
	return c.Int64(), c.IsInt64()
}

// ResearchSeconds is the exact time of a research job, rounded up once:
// baseTime x delta / level1 with the job modifiers. delta is the difference of
// the research table between the two levels and level1 the table's first entry,
// the multiplier at which the SDE base time is stated. ok is false when level1
// or delta is not positive or the seconds leave int64.
func ResearchSeconds(delta, level1, baseTime int64, t TimeModifier) (int64, bool) {
	if delta <= 0 || level1 <= 0 {
		return 0, false
	}
	n, d := timeFrac(delta, baseTime, t)
	d.Mul(d, bi(level1))
	c := ceilDiv(n, d)
	return c.Int64(), c.IsInt64()
}

// ThirtyDaySeconds is the longest job the game accepts.
const ThirtyDaySeconds = 2_592_000

// ThirtyDayCap is floor(2,592,000 / exact seconds per run) + 1. ok is false
// when the time per run is zero or negative (no finite cap) or the cap does
// not fit int64.
func ThirtyDayCap(baseTime int64, t TimeModifier) (int64, bool) {
	n, d := timeFrac(1, baseTime, t)
	if baseTime <= 0 || n.Sign() <= 0 {
		return 0, false
	}
	q := new(big.Int).Mul(bi(ThirtyDaySeconds), d)
	q.Div(q, n)
	return bigToInt64(q.Add(q, bi(1)))
}

// InventionProbability returns P = base*(1+(s1+s2)/30+enc/40)*decryptor as
// a reduced fraction capped at 1/1. baseE4 and decryptorE4 are E4 (10000 means none).
func InventionProbability(baseE4, science1, science2, encryption, decryptorE4 int64) (num, den int64) {
	// 1 + (s1+s2)/30 + enc/40 = (120 + 4(s1+s2) + 3 enc) / 120
	n := mul(bi(baseE4), bi(decryptorE4), bi(120+4*(science1+science2)+3*encryption))
	d := mul(bi(10_000), bi(10_000), bi(120))
	g := new(big.Int).GCD(nil, nil, n, d)
	if g.Sign() == 0 {
		return 0, 1
	}
	if n.Cmp(d) > 0 { // a probability never exceeds 1
		n.Set(d)
	}
	g.GCD(nil, nil, n, d)
	n.Div(n, g)
	d.Div(d, g)
	return n.Int64(), d.Int64()
}

// Attempts is ceil(copies*den/num): expected attempts for the copies
// needed, rounded once (M0 reading of "1/P rounded up"). ok is false when
// the probability is zero or negative, the denominator is not positive, or
// the result does not fit int64.
func Attempts(copies, num, den int64) (int64, bool) {
	if num <= 0 || den <= 0 || copies < 0 {
		return 0, false
	}
	return bigToInt64(ceilDiv(mul(bi(copies), bi(den)), bi(num)))
}

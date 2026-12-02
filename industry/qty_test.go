package industry

import "testing"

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
	eq(t, Attempts(10, 91, 240), 27)
	eq(t, Attempts(1, 91, 240), 3)
}

func TestRequiredMaterialNoOverflow(t *testing.T) {
	eq(t, RequiredMaterial(1_000_000, 10_000_000, NoBonus), 10_000_000_000_000)
}

func TestThirtyDayCap(t *testing.T) {
	eq(t, ThirtyDayCap(10_800, TimeModifier{SkillsE4: []int64{10000}, StructureE4: 10000, SecurityE4: 10000}), 241)
}

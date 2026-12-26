package solve

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/fit/gofa"
)

// Two-pass Convert (fit round after the "any meta group" ruling): pass A searches the classic
// universe (Tech I, Tech II, the original's own meta group), pass B the wide one, over one
// memo; the better result by Better wins, a tie goes to pass A. Fix and Downgrade are untouched.

type corpusPair struct {
	name string
	req  Request
}

func convertCorpus(t *testing.T, c *Catalog) []corpusPair {
	profs := e3aProfiles(t)
	var out []corpusPair
	for ref := 1; ref <= 6; ref++ {
		f := refFit(t, c, ref)
		for _, h := range []int{hullVexor, hullThoraxID, hullMyrmidon, hullBrutix} {
			for _, p := range []string{"allIII", "fitIII", "droner", "tanker"} {
				out = append(out, corpusPair{"ref" + string(rune('0'+ref)) + "->" + c.typeName(h) + "/" + p,
					Request{Kind: KindConvert, Fit: f, TargetHull: h, Skills: profs[p]}})
			}
		}
	}
	// The two regressions of the fix round that are outside the 96-pair bench corpus.
	for _, x := range []struct {
		ref, hull int
		prof      string
	}{{2, hullThoraxID, "alpha"}, {5, hullMyrmidon, "allI"}} {
		out = append(out, corpusPair{"ref" + string(rune('0'+x.ref)) + "->" + c.typeName(x.hull) + "/" + x.prof,
			Request{Kind: KindConvert, Fit: refFit(t, c, x.ref), TargetHull: x.hull, Skills: profs[x.prof]}})
	}
	return out
}

// skipHeavyCorpus skips a corpus test under -short and under the race detector: they take
// minutes there and run in their own non-race CI step (see .github/workflows/ci.yml).
func skipHeavyCorpus(t *testing.T) {
	t.Helper()
	if testing.Short() || raceEnabled {
		t.Skip("corpus run: skipped under -short and -race; CI runs it in a non-race step")
	}
}

func TestConvert_TwoPassNeverWorseThanClassic(t *testing.T) {
	skipHeavyCorpus(t)
	c := realCatalog(t)
	ev := NewEngineEvaluator(gofa.New(c.Store()), 4)
	ctx := context.Background()
	corpus := convertCorpus(t, c)
	require.Len(t, corpus, 98)
	bWins := 0
	for _, p := range corpus {
		classic, err := solve(ctx, c, ev, p.req, &hooks{classicOnly: true})
		require.NoError(t, err, p.name)
		got, err := Solve(ctx, c, ev, p.req)
		require.NoError(t, err, p.name)
		if classic.Status == StatusNoCandidate {
			continue
		}
		require.NotEqual(t, StatusNoCandidate, got.Status, p.name)
		require.False(t, Better(KindConvert, classic.rank, got.rank), "%s: worse than the classic rule: %+v vs %+v", p.name, got.rank, classic.rank)
		if got.bWon {
			bWins++
			require.True(t, Better(KindConvert, got.rank, classic.rank), p.name)
		} else {
			// Pass A won: the result is the classic one.
			a, _ := json.Marshal(classic.Fit)
			b, _ := json.Marshal(got.Fit)
			require.Equal(t, string(a), string(b), p.name)
		}
		require.LessOrEqual(t, got.Evaluations, CapInteractive, p.name)
	}
	t.Logf("pass B wins %d of %d pairs", bWins, len(corpus))
}

// Pass A over half of the cap skips pass B and says so: the result is pass A's, Capped is set.
func TestConvert_PassAOverHalfTheCapSkipsPassB(t *testing.T) {
	c := realCatalog(t)
	ev := NewEngineEvaluator(gofa.New(c.Store()), 4)
	ctx := context.Background()
	r := Request{Kind: KindConvert, Fit: refFit(t, c, 2), TargetHull: hullThoraxID, Skills: e3aProfiles(t)["alpha"], MaxEvaluations: 60}
	classic, err := solve(ctx, c, ev, r, &hooks{classicOnly: true})
	require.NoError(t, err)
	require.Greater(t, classic.Evaluations, 30, "the premise: pass A alone uses more than half of 60")
	got, err := Solve(ctx, c, ev, r)
	require.NoError(t, err)
	require.True(t, got.Capped)
	require.False(t, got.bWon)
	require.Equal(t, classic.Evaluations, got.Evaluations)
}

// Fix and Downgrade results of the 48 + 48 corpus pairs are byte-equal to the results before
// the two-pass change (sha256 of the JSON plus a readable summary, testdata/fixdown-golden.json,
// written at 1d01273 for the SDE build named in the file; another build skips the test with a "skipped goldens" line, a diff on the same build fails it).
// EVE_UPDATE_GOLDEN=1 rewrites the file and fails the run: regenerate it from the code at
// 1d01273, never from the current code (after 2026-11-14 the file may be rewritten from the current code only after the reviewed diff of the Exception below). Exception, 2026-11-10 (fit parity): the engine numbers moved
// (Cerberus kinetic bonus, Reactive Armor Hardener, discrete capacitor, weapon-only volley), so the file was
// regenerated from the engine at that commit (a second time after the Opus review narrowed the Not-modelled flags: two sha values moved, statuses and changes did not); the two-pass logic was untouched, see the as-built note.
// Exception, 2026-11-10 (subsystem slots): refit/ref5/alpha, refit/ref6/droner and refit/ref6/tanker moved their sha256 only (statuses, changes and To identical) not because of a subsystem rule: ref5 (Megathron) and ref6 (Myrmidon) have no subsystems. The JSON of every fit.Violation now carries "SubsystemSlot":"" (the field has no omitempty), which changes the hash of any result that lists a violation.
// Exception, 2026-11-14 (Fable fix round, F2): the golden was regenerated for the SDE of Fuzzwork build 3698585_20261113, whose sdeInfo.buildNumber is 3693310 (the file before it, 3670638, no longer matched, so the test had skipped everywhere; the interim 3682781 golden was replaced the same day). The 96 pairs were first solved by the code at 1d01273 (the solver before the two-pass change, on a copy of the 1d01273 tree with the same corpus and the same SDE): status, change count and To list are identical for all 96 against the current code; 51 sha256 values differ, from the engine moves since (Fit parity, the idle-module and offline rules of 2026-11-14, charge volume), as before. A build mismatch skips with a loud "skipped goldens" line (coordinator ruling 2026-11-14); the golden follows prod's build.
// Exception, 2026-11-10 (capacitor wording): downgrade/ref2/droner and refit/ref2/droner moved their sha256 only, because the capacitor warning floors the seconds ("empty in 60 s", not 61) like the card.
// Exception, 2026-12-26 (SDE build 3857798_20261217): regenerated for the new pin. The code at 1d01273 and the current code give the same status, change count and To list for all 96 pairs on this SDE. Against the old SDE (3682781_20261110) 10 sha256 values move (ref3 and ref4 with allI and allIII, ref5 with fitIII, each downgrade and refit): only the evaluation count differs, because the solver tries the modules this build newly publishes; with those types unpublished in a copy of the SDE the results are byte-equal to the old ones.
func TestFixDowngrade_UnchangedByTwoPass(t *testing.T) {
	skipHeavyCorpus(t)
	build := sdeBuildID(t)
	if os.Getenv("EVE_UPDATE_GOLDEN") != "1" {
		raw, err := os.ReadFile(filepath.FromSlash(goldenPath))
		require.NoError(t, err)
		var want goldenFile
		require.NoError(t, json.Unmarshal(raw, &want))
		if want.SDEBuild != build {
			// A golden from another build skips, loudly and countably (the CI step prints the line); a diff
			// on the same build fails. After an SDE refresh: regenerate it (EVE_UPDATE_GOLDEN=1) after a
			// reviewed diff of statuses, change counts and To lists against the code at 1d01273 on the same
			// SDE (CONTRIBUTING.md, "After an SDE refresh").
			t.Skipf("skipped goldens: 1 (golden build %s, SDE build %s): fixdown-golden.json is not checked on this SDE", want.SDEBuild, build)
		}
		require.Equal(t, want.Entries, computeFixDown(t))
		return
	}
	writeGolden(t, goldenFile{SDEBuild: build, Entries: computeFixDown(t)})
	t.Fatalf("golden rewritten; rerun without EVE_UPDATE_GOLDEN")
}

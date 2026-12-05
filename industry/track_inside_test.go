package industry

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// irow is an unmatched row: activity, blueprint, product, runs and ME (nil
// when the pointer argument is negative).
func irow(id int64, act int32, bp, prod int32, runs, me int64) TrackJob {
	r := TrackJob{JobID: id, Activity: act, BlueprintTypeID: &bp, ProductTypeID: &prod, Status: "active", Holder: "character"}
	if runs >= 0 {
		r.Runs = &runs
	}
	if me >= 0 {
		r.ME = &me
	}
	return r
}

// ME 0 and ME 10 on the mini blueprints, with the Plan formula and no
// facility bonus: 2001 makes 1001 from 173 x 3001 per run; 2002 makes 1002
// from 50 x 3001 and 3 x 57442.
func TestTrackInsideME(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	rows := []TrackJob{
		irow(802, 1, 2002, 1002, 10, 10),
		irow(801, 1, 2001, 1001, 10, 0),
		irow(803, 1, 2001, 1001, 10, 10),
		irow(804, 1, 2001, 1001, 10, -1), // no me: 0
		irow(805, 1, 2001, 1001, 99, 0),  // not unmatched: not listed
	}
	got, warns := insideJobs(d, rows, []int64{801, 802, 803, 804})
	require.Empty(t, warns)
	require.Equal(t, []TrackInside{
		{ESIJobID: 801, Inputs: []PlanQty{{3001, 1730}}, Estimate: true},
		{ESIJobID: 802, Inputs: []PlanQty{{3001, 450}, {57442, 27}}, Estimate: true},
		{ESIJobID: 803, Inputs: []PlanQty{{3001, 1557}}, Estimate: true},
		{ESIJobID: 804, Inputs: []PlanQty{{3001, 1730}}, Estimate: true},
	}, got)
}

// A reaction, an invention and a copy use the recipe of the row's activity;
// a row with no runs counts 0 runs and is warned estimate_inputs.
func TestTrackInsideActivities(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	rows := []TrackJob{
		irow(811, 9, 2101, 1101, 2, -1),  // reaction (ESI 9)
		irow(812, 8, 2001, 2003, 3, -1),  // invention: 8 x 3005 per attempt
		irow(813, 5, 2001, 2001, 4, -1),  // copy: no materials in the mini pack
		irow(814, 1, 2001, 1001, -1, 10), // no runs
		irow(815, 1, 2001, 1001, 1, 100), // ME past 100: never below runs
	}
	got, warns := insideJobs(d, rows, []int64{811, 812, 813, 814, 815})
	require.Equal(t, []PlanWarning{{Code: "estimate_inputs", Severity: SeverityInfo, Detail: "job 814 has no runs"}}, warns)
	require.Equal(t, []TrackInside{
		{ESIJobID: 811, Inputs: []PlanQty{{3002, 200}, {3003, 10}}, Estimate: true},
		{ESIJobID: 812, Inputs: []PlanQty{{3005, 24}}, Estimate: true},
		{ESIJobID: 813, Inputs: []PlanQty{}, Estimate: true},
		{ESIJobID: 814, Inputs: []PlanQty{}, Estimate: true},
		{ESIJobID: 815, Inputs: []PlanQty{{3001, 1}}, Estimate: true},
	}, got)
}

// A blueprint not in the pack (or with no recipe for the row's activity) is
// listed with empty inputs and info estimate_inputs; the list stays an
// estimate (empty is not "consumes nothing").
func TestTrackInsideNotInPack(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	rows := []TrackJob{
		irow(821, 1, 9999, 9998, 5, 0), // blueprint not in the pack
		irow(822, 4, 2001, 2001, 1, 0), // no ME-research recipe in the mini pack
		irow(823, 1, 2002, 1001, 5, 0), // 2002 does not make 1001
		irow(824, 1, 2001, 1001, 5, 0),
		irow(825, 9, 2001, 1001, 5, 0), // 2001 makes 1001 by manufacturing, not by reaction
	}
	got, warns := insideJobs(d, rows, []int64{821, 822, 823, 824, 825})
	require.Equal(t, []TrackInside{
		{ESIJobID: 821, Inputs: []PlanQty{}, Estimate: true},
		{ESIJobID: 822, Inputs: []PlanQty{}, Estimate: true},
		{ESIJobID: 823, Inputs: []PlanQty{}, Estimate: true},
		{ESIJobID: 824, Inputs: []PlanQty{{3001, 865}}, Estimate: true},
		{ESIJobID: 825, Inputs: []PlanQty{}, Estimate: true},
	}, got)
	require.Equal(t, []PlanWarning{
		{Code: "estimate_inputs", Severity: SeverityInfo, Detail: "job 821"},
		{Code: "estimate_inputs", Severity: SeverityInfo, Detail: "job 822"},
		{Code: "estimate_inputs", Severity: SeverityInfo, Detail: "job 823"},
		{Code: "estimate_inputs", Severity: SeverityInfo, Detail: "job 825"},
	}, warns)
}

// An invention recipe that lists the Tech I blueprint: the copy is in the
// job, so the blueprint is not counted again (as Plan does).
func TestTrackInsideInventionSkipsBlueprint(t *testing.T) {
	d := patchedPack(t, func(tree map[string]any) {
		tree["Types"] = append(tree["Types"].([]any),
			map[string]any{"ID": 2001.0, "Group": 104.0, "Category": 9.0, "Name": "Mini T1 Blueprint"})
		act := activityOf(blueprintOf(tree, 2001), 8)
		act["Mats"] = append(act["Mats"].([]any), map[string]any{"Type": 2001.0, "N": 1.0})
	})
	got, warns := insideJobs(d, []TrackJob{irow(831, 8, 2001, 2003, 3, -1)}, []int64{831})
	require.Empty(t, warns)
	require.Equal(t, []TrackInside{{ESIJobID: 831, Inputs: []PlanQty{{3005, 24}}, Estimate: true}}, got)
}

// TE and ME research and copy charge their materials once per job, whatever
// its runs, as Plan does.
func TestTrackInsideResearchCopy(t *testing.T) {
	d := researchPack(t, func(s string) string {
		for _, act := range []string{"3", "4", "5"} {
			old := `{"ID":` + act + `,"Time":` + map[string]string{"3": "4200", "4": "4200", "5": "480"}[act] + `,"Mats":[]`
			require.Equal(t, 1, strings.Count(s, old))
			s = strings.Replace(s, old, strings.TrimSuffix(old, `[]`)+`[{"Type":3002,"N":`+act+`}]`, 1)
		}
		return s
	})
	rows := []TrackJob{
		irow(841, 3, 2001, 2001, 2, -1),
		irow(842, 4, 2001, 2001, 5, -1),
		irow(843, 5, 2001, 2001, 7, -1),
	}
	got, warns := insideJobs(d, rows, []int64{841, 842, 843})
	require.Empty(t, warns)
	require.Equal(t, []TrackInside{
		{ESIJobID: 841, Inputs: []PlanQty{{3002, 3}}, Estimate: true},
		{ESIJobID: 842, Inputs: []PlanQty{{3002, 4}}, Estimate: true},
		{ESIJobID: 843, Inputs: []PlanQty{{3002, 5}}, Estimate: true},
	}, got)
}

// A reaction has no ME: Plan builds reactions with no material bonus, so a
// reaction row's ME is ignored.
func TestTrackInsideReactionIgnoresME(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	rows := []TrackJob{irow(851, 9, 2101, 1101, 2, 10)}
	got, warns := insideJobs(d, rows, []int64{851})
	require.Empty(t, warns)
	require.Equal(t, []TrackInside{{ESIJobID: 851, Inputs: []PlanQty{{3002, 200}, {3003, 10}}, Estimate: true}}, got)
}

// An inventor with no copy recipe (a relic) is consumed by each attempt, as
// Plan charges it: 3 attempts take 3 of it.
func TestTrackInsideRelicPerAttempt(t *testing.T) {
	d := patchedPack(t, func(tree map[string]any) {
		activityOf(blueprintOf(tree, 2001), 5)["Time"] = float64(0)
		tree["Types"] = append(tree["Types"].([]any), map[string]any{"ID": 2001, "Group": 104, "Category": 9, "Name": "Mini T1 Blueprint"})
	})
	got, warns := insideJobs(d, []TrackJob{irow(861, 8, 2001, 2003, 3, -1)}, []int64{861})
	require.Empty(t, warns)
	require.Equal(t, []TrackInside{{ESIJobID: 861, Inputs: []PlanQty{{2001, 3}, {3005, 24}}, Estimate: true}}, got)
}

// Research and copy charge their materials once per job, so a row of them
// with no runs has its full estimate and no warning; the runs only matter
// to manufacturing, reaction and invention.
func TestTrackInsideNoRunsResearchCopy(t *testing.T) {
	d := researchPack(t, func(s string) string {
		old := `{"ID":5,"Time":480,"Mats":[]`
		require.Equal(t, 1, strings.Count(s, old))
		return strings.Replace(s, old, `{"ID":5,"Time":480,"Mats":[{"Type":3002,"N":5}]`, 1)
	})
	rows := []TrackJob{
		irow(871, 5, 2001, 2001, -1, -1),
		irow(872, 8, 2001, 2003, -1, -1),
		irow(873, 4, 2001, 2001, -1, -1),
	}
	got, warns := insideJobs(d, rows, []int64{871, 872, 873})
	require.Equal(t, []PlanWarning{{Code: "estimate_inputs", Severity: SeverityInfo, Detail: "job 872 has no runs"}}, warns)
	require.Equal(t, []TrackInside{
		{ESIJobID: 871, Inputs: []PlanQty{{3002, 5}}, Estimate: true},
		{ESIJobID: 872, Inputs: []PlanQty{}, Estimate: true},
		{ESIJobID: 873, Inputs: []PlanQty{}, Estimate: true},
	}, got)
}

// No unmatched row gives an empty, non-nil list.
func TestTrackInsideEmpty(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	got, warns := insideJobs(d, nil, nil)
	require.NotNil(t, got)
	require.Empty(t, got)
	require.Empty(t, warns)
}

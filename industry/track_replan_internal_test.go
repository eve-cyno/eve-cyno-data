package industry

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// E1 review 4: stepDest takes only a step fact with no job, and only a step
// key that is exactly buyStepKey or haulStepKey of its own fields.
func TestStepDest(t *testing.T) {
	cases := []struct {
		name   string
		fact   TrackFact
		dest   int64
		wantOK bool
	}{
		{"buy done", TrackFact{Kind: "step_done_manual", Step: buyStepKey(3001)}, 0, true},
		{"buy skipped", TrackFact{Kind: "step_skipped", Step: buyStepKey(3001)}, 0, true},
		{"haul done", TrackFact{Kind: "step_done_manual", Step: haulStepKey(3001, 60003760, 60008494)}, 60008494, true},
		{"haul skipped", TrackFact{Kind: "step_skipped", Step: haulStepKey(3001, 60008494, 60003760)}, 60003760, true},
		{"buy with a job key", TrackFact{Kind: "step_done_manual", Step: buyStepKey(3001), JobKey: "1002:1:1"}, 0, false},
		{"haul with a job key", TrackFact{Kind: "step_skipped", Step: haulStepKey(3001, 1, 2), JobKey: "1002:1:1"}, 0, false},
		{"buy plus sign", TrackFact{Kind: "step_done_manual", Step: "buy:+5"}, 0, false},
		{"buy leading zero", TrackFact{Kind: "step_done_manual", Step: "buy:05"}, 0, false},
		{"buy not a number", TrackFact{Kind: "step_done_manual", Step: "buy:x"}, 0, false},
		{"buy extra field", TrackFact{Kind: "step_done_manual", Step: "buy:5:6"}, 0, false},
		{"haul plus sign", TrackFact{Kind: "step_done_manual", Step: "haul:3001:+1:2"}, 0, false},
		{"haul leading zero", TrackFact{Kind: "step_done_manual", Step: "haul:3001:1:02"}, 0, false},
		{"haul missing field", TrackFact{Kind: "step_done_manual", Step: "haul:3001:1"}, 0, false},
		{"haul extra field", TrackFact{Kind: "step_done_manual", Step: "haul:3001:1:2:3"}, 0, false},
		{"other step kind", TrackFact{Kind: "step_done_manual", Step: "job:3001"}, 0, false},
		{"empty step", TrackFact{Kind: "step_done_manual"}, 0, false},
		{"non-step fact", TrackFact{Kind: "job_linked", Step: buyStepKey(3001)}, 0, false},
		{"correction", TrackFact{Kind: "correction", Step: haulStepKey(3001, 1, 2)}, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dest, ok := stepDest(&tc.fact)
			require.Equal(t, tc.wantOK, ok)
			require.Equal(t, tc.dest, dest)
		})
	}
}

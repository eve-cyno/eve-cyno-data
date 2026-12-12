package industry

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// A job-level and a node-level step_skipped on the same job: the later fact
// wins, in either order. The node skip replans: the job takes no time and its
// consumer is blocked producer_skipped. The job skip restarts: the job is
// scheduled again in full and its consumer is blocked producer_cancelled. A
// cancelled job is never a next step.
func TestTrackSkipJobAndNodeLatestWins(t *testing.T) {
	d := loadTestPack(t, "mini-track.json")
	basis, tin := revisionOf(t, d, c1Input(5), Snapshots{Stock: stockAt(placeA, 3001, 200)})
	tin.Revision.CreatedAt, tin.Now, tin.StockAsOf = 1000, 10_000, 600
	// One job per node, so the consumer has one producer.
	require.Len(t, basis.Jobs, 2)
	producer, consumer := replanJob(t, basis.Jobs, "1002:1:1"), replanJob(t, basis.Jobs, "1001:1:1")

	job := func(at int64) TrackFact {
		return TrackFact{ID: "job", At: at, Kind: "step_skipped", JobKey: producer.ID}
	}
	node := func(at int64) TrackFact {
		return TrackFact{ID: "node", At: at, Kind: "step_skipped", NodeKey: "1002:1"}
	}
	for _, c := range []struct {
		name, action, reason string
		facts                []TrackFact
		makespan             int64
	}{
		{"node after job", "replan", "producer_skipped", []TrackFact{job(2000), node(3000)}, consumer.Seconds},
		{"job after node", "restart", "producer_cancelled", []TrackFact{node(2000), job(3000)}, producer.Seconds + consumer.Seconds},
	} {
		t.Run(c.name, func(t *testing.T) {
			tin.Facts = c.facts
			r, err := Track(d, tin)
			require.NoError(t, err)
			state := map[string]TrackJobState{}
			for _, j := range r.Jobs {
				state[j.ID] = j
			}
			require.Equal(t, "cancelled", state[producer.ID].State)
			require.Equal(t, c.action, state[producer.ID].Action)
			require.Equal(t, "blocked", state[consumer.ID].State)
			require.Equal(t, c.reason, state[consumer.ID].Reason)
			require.Equal(t, c.makespan, r.Schedule.Makespan)
			for _, n := range r.Next {
				require.NotContains(t, n.JobIDs, producer.ID, "%s next step", n.Kind)
			}
		})
	}
}

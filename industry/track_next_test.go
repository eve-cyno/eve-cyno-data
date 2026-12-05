package industry_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
)

// TestTrackNextGolden pins next-order.json (mini-track.json): the basis
// claimed 3001 x150 at the facility 60003760 and x25 at 60008494, so it buys
// 25 and hauls 25 to the facility. Live, 1002:1:1 is linked to a ready row
// (deliver), 1002:1:2 has its 3001 x50 at the facility (start, worker m1 by
// its node), and the facility lost the rest, so the parent 1001:1:1 is short
// 3001 x100 with only 50 pending (blocked, input_short, buy); the open haul
// and buy feed the parent. Rewrite with -update -run TestTrackNextGolden.
func TestTrackNextGolden(t *testing.T) {
	r := runNet(t, readNetInput(t, "next-order"))
	kinds := make([]string, len(r.Next))
	for i, n := range r.Next {
		kinds[i] = n.Kind
	}
	require.Equal(t, []string{"deliver", "start", "haul", "buy", "blocked"}, kinds)
	require.Equal(t, []int64{301}, r.Next[0].ESIJobIDs)
	require.Equal(t, "m1", r.Next[1].Member)
	require.Equal(t, int64(90), r.Next[1].CharacterID)
	require.Equal(t, []industry.StockClaim{{TypeID: 3001, Place: netPlace, Quantity: 50}}, r.Next[1].MaterialsAt)
	require.Equal(t, int64(60008494), r.Next[2].From)
	require.Equal(t, "input_short", r.Next[4].Reason)
	require.Equal(t, "buy", r.Next[4].Action)

	got, err := json.MarshalIndent(r, "", "  ")
	require.NoError(t, err)
	got = append(got, '\n')
	path := filepath.Join("testdata", "track", "next-order.golden.json")
	if *update {
		require.NoError(t, os.WriteFile(path, got, 0o644))
		return
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err, "missing %s: run with -update -run TestTrackNextGolden", path)
	require.Equal(t, string(want), string(got))
}

// TestTrackNextBlockedHasAction is a property over every Track fixture:
// every blocked job and every blocked next step has a reason and an action,
// every other next step's action is its kind, and the start steps cover the
// materials_ready jobs once each.
func TestTrackNextBlockedHasAction(t *testing.T) {
	packs := map[string]string{"facts": "mini.json", "match-rules": "mini.json", "ambiguous": "mini.json",
		"batch": "mini.json", "states": "mini.json", "next-order": "mini-track.json"}
	for _, n := range netFixtures {
		packs[n] = "mini-track.json"
	}
	blocked := 0
	for name, pack := range packs {
		t.Run(name, func(t *testing.T) {
			r, err := industry.Track(miniPack(t, pack), readNetInput(t, name))
			require.NoError(t, err)
			ready := map[string]bool{}
			for _, s := range r.Jobs {
				if s.State == "blocked" {
					blocked++
					require.NotEmpty(t, s.Reason, s.ID)
					require.NotEmpty(t, s.Action, s.ID)
				}
				if s.State == "materials_ready" {
					ready[s.ID] = true
				}
			}
			for _, n := range r.Next {
				switch n.Kind {
				case "blocked":
					require.NotEmpty(t, n.Reason, n.JobIDs)
					require.NotEmpty(t, n.Action, n.JobIDs)
				case "start":
					for _, id := range n.JobIDs {
						require.True(t, ready[id], id)
						delete(ready, id)
					}
					require.Equal(t, n.Kind, n.Action)
				default:
					require.Equal(t, n.Kind, n.Action)
				}
			}
			require.Empty(t, ready, "materials_ready jobs with no start step")
		})
	}
	require.Positive(t, blocked, "no fixture has a blocked job")
}

// TestTrackNextReadyLaterOrdinal is next-order.json with the ready row linked
// to 1002:1:2: the parent needs both component jobs (a Need is a prefix), so
// it waits for the open 1002:1:1, which is critical with no slack, and the
// makespan is 12000 (6000 + 6000), not the 6000 of the parent alone.
func TestTrackNextReadyLaterOrdinal(t *testing.T) {
	r := runNet(t, readNetInput(t, "next-ready-later"))
	require.Equal(t, int64(12000), r.Schedule.Makespan)
	require.Equal(t, []string{"1002:1:1", "1001:1:1"}, r.Schedule.CriticalPath)
	first := netState(t, r, "1002:1:1")
	require.Equal(t, int64(0), first.Slack)
	require.True(t, first.Critical)
	require.Equal(t, int64(6000), netState(t, r, "1002:1:2").Slack)
}

// TestTrackNextPartialStep is next-order.json with the buy of 3001 done for
// 10 of its 25 and the haul done in full, both before the stock read. Both
// steps read done (a partial done included), but the 15 units not bought are
// still pending for the parent, so the next steps keep a buy of the
// remainder; the haul, done in full, gives none.
func TestTrackNextPartialStep(t *testing.T) {
	r := runNet(t, readNetInput(t, "next-partial"))
	require.Len(t, r.Steps, 2)
	for _, s := range r.Steps {
		require.Equal(t, "done", s.State, s.Step)
	}
	var buys, hauls []industry.TrackNext
	for _, n := range r.Next {
		switch n.Kind {
		case "buy":
			buys = append(buys, n)
		case "haul":
			hauls = append(hauls, n)
		}
	}
	require.Empty(t, hauls)
	require.Len(t, buys, 1)
	require.Equal(t, int32(3001), buys[0].TypeID)
	require.Equal(t, int64(15), buys[0].Quantity)
	require.Equal(t, "buy", buys[0].Action)
	parent := netState(t, r, "1001:1:1")
	require.Equal(t, parent.Critical, buys[0].Critical)
	require.Equal(t, parent.Slack, buys[0].Slack)
}

// TestTrackNextBuyNoConsumer is a plan with targets 1001 x10, bought by the
// user's decision, and 1002 x10, built from bought 3001, on an empty stock.
// The buy of 1001 feeds no job still to start, so it comes last with the
// live makespan as its slack and not critical; the buy of 3001 feeds the
// planned 1002 job and comes first.
func TestTrackNextBuyNoConsumer(t *testing.T) {
	r := runNet(t, readNetInput(t, "next-buy-unused"))
	require.Positive(t, r.Schedule.Makespan)
	var buys []industry.TrackNext
	for _, n := range r.Next {
		if n.Kind == "buy" {
			buys = append(buys, n)
		}
	}
	require.Len(t, buys, 2)
	require.Equal(t, int32(3001), buys[0].TypeID)
	require.Equal(t, int32(1001), buys[1].TypeID)
	require.Equal(t, int64(10), buys[1].Quantity)
	require.Equal(t, r.Schedule.Makespan, buys[1].Slack)
	require.False(t, buys[1].Critical)
}

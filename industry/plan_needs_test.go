package industry

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// takes feeds each consumer job in turn and returns the Through of each.
func takes(f *feed, needs ...int64) []int {
	out := make([]int, 0, len(needs))
	for _, n := range needs {
		out = append(out, f.take(n))
	}
	return out
}

// repeat is n copies of v.
func repeat(v int64, n int) []int64 {
	out := make([]int64, n)
	for i := range out {
		out[i] = v
	}
	return out
}

// A consumer needs 7 units per job, the producer yields 3 per job (7 jobs,
// cumulative 3 6 9 12 15 18 21), three consumer jobs, stock 4.
// Cumulative need: 7, 14, 21. Less stock: 3, 10, 17.
// Smallest producer job index whose cumulative output covers it:
// 3 -> job 0 (3), 10 -> job 3 (12), 17 -> job 5 (18).
func TestFeedPrefixWithStock(t *testing.T) {
	f := newFeed(repeat(3, 7), 4)
	require.Equal(t, []int{0, 3, 5}, takes(f, 7, 7, 7))
}

// The same without stock: 7 -> job 2 (9), 14 -> job 4 (15), 21 -> job 6 (21).
func TestFeedPrefixNoStock(t *testing.T) {
	f := newFeed(repeat(3, 7), 0)
	require.Equal(t, []int{2, 4, 6}, takes(f, 7, 7, 7))
}

// Exact cover is enough: a need of 6 against jobs of 3 ends at job 1, not 2.
func TestFeedExactCover(t *testing.T) {
	f := newFeed(repeat(3, 4), 0)
	require.Equal(t, []int{1, 3}, takes(f, 6, 6))
}

// A job that stock covers has no entry: stock 10 covers the first job (7) and
// the second job (cumulative 14) needs 4 more, which is producer job 1.
func TestFeedStockCoversWholeJob(t *testing.T) {
	f := newFeed(repeat(3, 7), 10)
	require.Equal(t, []int{-1, 1, 3}, takes(f, 7, 7, 7))
	// Stock exactly equal to the cumulative need still covers it.
	g := newFeed(repeat(3, 7), 7)
	require.Equal(t, []int{-1, 2}, takes(g, 7, 7))
}

// No producer job, or a zero need, gives no entry; output that falls short
// gives the last job; a cumulative need past int64 does not wrap.
func TestFeedEdges(t *testing.T) {
	require.Equal(t, []int{-1}, takes(newFeed(nil, 0), 5))
	require.Equal(t, []int{-1}, takes(newFeed(repeat(3, 2), 0), 0))
	require.Equal(t, []int{1, 1}, takes(newFeed(repeat(3, 2), 0), 5, 50))
	const big = int64(1) << 62
	f := newFeed([]int64{1, 1}, 0)
	require.Equal(t, []int{1, 1, 1}, takes(f, big, big, big))
}

// A feed shared by consumers of different nodes keeps one running total.
func TestFeedSharedByConsumers(t *testing.T) {
	f := newFeed(repeat(2, 5), 0)
	// consumer A needs 3 then B needs 4: cumulative 3 and 7.
	require.Equal(t, []int{1, 3}, takes(f, 3, 4))
}

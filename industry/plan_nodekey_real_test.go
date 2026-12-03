//go:build industrypack

package industry_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
	"eve-cyno.dev/go/data/industry/embedded"
)

// I8: every node of every layer-7 plan has a non-empty key, unique in the
// plan, whose type and activity are the node's; a node warning names a node
// of the plan.
func TestLayer7NodeKeys(t *testing.T) {
	d, err := industry.LoadPack(embedded.Pack)
	require.NoError(t, err)
	for _, c := range layer7Cases() {
		t.Run(c.name, func(t *testing.T) {
			r := realPlan(t, d, c.in)
			seen := map[industry.NodeKey]bool{}
			for _, n := range r.Nodes {
				require.NotZero(t, n.Key.Type, "node %d has an empty key", n.TypeID)
				require.False(t, seen[n.Key], "duplicate key %v", n.Key)
				seen[n.Key] = true
				require.Equal(t, n.TypeID, n.Key.Type)
				require.Equal(t, int8(n.Key.Activity), n.Activity)
			}
			for _, w := range r.Warnings {
				if w.Node != "" {
					var k industry.NodeKey
					require.NoError(t, k.UnmarshalText([]byte(w.Node)), w.Node)
					require.True(t, seen[k], "warning %s names node %s that is not in the plan", w.Code, w.Node)
				}
			}
		})
	}
}

// The Ishtar plan has a copy node and an invention node of one blueprint chain.
func TestIshtarCopyAndInventionNodes(t *testing.T) {
	d, err := industry.LoadPack(embedded.Pack)
	require.NoError(t, err)
	for _, c := range layer7Cases() {
		if c.name != "ishtar" {
			continue
		}
		r := realPlan(t, d, c.in)
		have := map[industry.NodeKey]industry.NodeKind{}
		for _, n := range r.Nodes {
			have[n.Key] = n.Kind
		}
		require.Equal(t, industry.KindInvention, have[industry.NodeKey{Type: 12006, Activity: 8}])
		require.Equal(t, industry.KindCopy, have[industry.NodeKey{Type: 971, Activity: 5}])
	}
}

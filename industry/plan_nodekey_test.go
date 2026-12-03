package industry

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// I8: every node has a key "<typeId>:<activity>" and an activity; a research
// node uses the blueprint type and 3 or 4.
func TestResearchNodeKeys(t *testing.T) {
	d := researchPack(t, nil)
	in := miniInput(Target{1001, 1})
	in.Research = []ResearchRequest{
		{Blueprint: 2001, Activity: 3, FromLevel: 0, ToLevel: 1},
		{Blueprint: 2001, Activity: 4, FromLevel: 1, ToLevel: 3},
	}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	keys := map[NodeKey]bool{}
	for _, n := range r.Nodes {
		require.NotZero(t, n.Key.Type, "node %d has no key", n.TypeID)
		require.False(t, keys[n.Key], "duplicate key %v", n.Key)
		keys[n.Key] = true
		require.Equal(t, n.Key.Type, n.TypeID)
		require.Equal(t, int8(n.Key.Activity), n.Activity)
	}
	require.True(t, keys[NodeKey{2001, 4}], "research node 2001:4")
	require.True(t, keys[NodeKey{2001, 3}], "research node 2001:3")
	require.True(t, keys[NodeKey{1001, 1}])
}

// A node warning carries its node; two warnings that differ only in the node
// (a copy node and an invention node of one blueprint chain) stay two.
func TestWarnSetKeepsNodes(t *testing.T) {
	w := warnSet{}
	w.addNode("rig_overlap", 971, NodeKey{971, 5}, "", "x")
	w.addNode("rig_overlap", 971, NodeKey{971, 8}, "", "x")
	w.addNode("rig_overlap", 971, NodeKey{971, 8}, "", "x")
	require.Len(t, w, 2)
	nodes := map[string]bool{}
	for _, x := range w {
		nodes[x.Node] = true
	}
	require.Equal(t, map[string]bool{"971:5": true, "971:8": true}, nodes)
	w.add("market_only", 5, "", "y")
	for _, x := range w {
		if x.Code == "market_only" {
			require.Empty(t, x.Node)
		}
	}
}

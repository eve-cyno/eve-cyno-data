package industry

import (
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func loadTestPack(t *testing.T, name string) *Data {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name)
	require.NoError(t, err)
	d, err := LoadPack(gz(t, raw))
	require.NoError(t, err)
	return d
}

func ids(g *Graph) []int32 {
	out := make([]int32, len(g.Nodes))
	for i, n := range g.Nodes {
		out[i] = n.TypeID
	}
	return out
}

func TestExpandMiniOrderAndDedup(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	g, err := Expand(d, []Target{{1001, 1}, {1002, 1}}, ExpandOptions{PI: PIPlanned})
	require.NoError(t, err)
	require.Equal(t, []int32{1001, 1002, 3001, 57442}, ids(g))
	require.Equal(t, KindManufacturing, g.Nodes[0].Kind)
	require.Equal(t, KindManufacturing, g.Nodes[1].Kind)
	require.Equal(t, KindLeaf, g.Nodes[2].Kind)
	require.Equal(t, KindLeaf, g.Nodes[3].Kind)
	require.False(t, g.Nodes[2].MarketOnly)
	require.True(t, g.Nodes[3].MarketOnly)
	require.Equal(t, 1, g.Nodes[2].Depth)

	// Same graph whatever the target order.
	g2, err := Expand(d, []Target{{1002, 1}, {1001, 1}}, ExpandOptions{PI: PIPlanned})
	require.NoError(t, err)
	require.Equal(t, ids(g), ids(g2))
	require.Equal(t, Counts{Manufacturing: 2, Leaves: 2, Types: 4, Depth: 1}, g.Counts())
}

func TestExpandDetectsCycle(t *testing.T) {
	d := loadTestPack(t, "mini-cycle.json")
	_, err := Expand(d, []Target{{1, 1}}, ExpandOptions{})
	require.True(t, errors.Is(err, ErrCycle), "got %v", err)
}

func TestExpandUnknownTarget(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	_, err := Expand(d, []Target{{999999, 1}}, ExpandOptions{})
	require.True(t, errors.Is(err, ErrUnknownType), "got %v", err)

	g, err := Expand(d, []Target{{3001, 1}}, ExpandOptions{})
	require.NoError(t, err)
	require.Len(t, g.Nodes, 1)
	require.Equal(t, int32(3001), g.Nodes[0].TypeID)
	require.Equal(t, KindLeaf, g.Nodes[0].Kind)
}

func TestExpandPIPolicy(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	g, err := Expand(d, []Target{{1201, 1}}, ExpandOptions{PI: PIPlanned})
	require.NoError(t, err)
	require.Equal(t, []int32{1201, 3004}, ids(g))
	require.Equal(t, KindSchematic, g.Nodes[0].Kind)
	require.Equal(t, KindLeaf, g.Nodes[1].Kind)

	g, err = Expand(d, []Target{{1201, 1}}, ExpandOptions{PI: PIBought})
	require.NoError(t, err)
	require.Equal(t, []int32{1201}, ids(g))
	require.Equal(t, KindLeaf, g.Nodes[0].Kind)
}

func TestExpandInventionStub(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	// 1003 is made by blueprint 2003, which is not seeded and has inventors.
	g, err := Expand(d, []Target{{1003, 1}}, ExpandOptions{Invention: true})
	require.NoError(t, err)
	var inv *GraphNode
	for i := range g.Nodes {
		if g.Nodes[i].Kind == KindInvention {
			inv = &g.Nodes[i]
		}
	}
	require.NotNil(t, inv)
	require.Equal(t, int32(2003), inv.TypeID)
	require.Equal(t, int32(2001), inv.Producer.BlueprintID)
	require.Contains(t, ids(g), int32(3005))
	require.Contains(t, ids(g), int32(2001))
	c := g.Counts()
	require.Equal(t, Counts{Manufacturing: 1, Invention: 1, Copies: 1, Leaves: 1, Types: 2, Depth: 1}, c)

	g, err = Expand(d, []Target{{1003, 1}}, ExpandOptions{})
	require.NoError(t, err)
	require.Equal(t, []int32{1003, 3006}, ids(g))

	// A seeded blueprint gets no invention node.
	g, err = Expand(d, []Target{{1001, 1}}, ExpandOptions{Invention: true})
	require.NoError(t, err)
	require.Equal(t, []int32{1001, 3001}, ids(g))
}

// patchedPack loads testdata/mini.json after mutate has changed its JSON tree.
func patchedPack(t *testing.T, mutate func(pack map[string]any)) *Data {
	t.Helper()
	raw, err := os.ReadFile("testdata/mini.json")
	require.NoError(t, err)
	var tree map[string]any
	require.NoError(t, json.Unmarshal(raw, &tree))
	mutate(tree)
	out, err := json.Marshal(tree)
	require.NoError(t, err)
	d, err := LoadPack(gz(t, out))
	require.NoError(t, err)
	return d
}

func blueprintOf(tree map[string]any, id float64) map[string]any {
	for _, b := range tree["Blueprints"].([]any) {
		if bp := b.(map[string]any); bp["ID"] == id {
			return bp
		}
	}
	panic("no blueprint")
}

func activityOf(bp map[string]any, id float64) map[string]any {
	for _, a := range bp["Acts"].([]any) {
		if act := a.(map[string]any); act["ID"] == id {
			return act
		}
	}
	panic("no activity")
}

func nodeByKey(g *Graph, k NodeKey) *GraphNode {
	for i := range g.Nodes {
		if g.Nodes[i].Key() == k {
			return &g.Nodes[i]
		}
	}
	return nil
}

func TestCopyNodeForInvention(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	g, err := Expand(d, []Target{{1003, 1}}, ExpandOptions{Invention: true})
	require.NoError(t, err)
	// 1003 (d0) needs the invention of T2 blueprint 2003 (d1), which needs one
	// copy run of the T1 blueprint 2001 (d2) and datacore 3005.
	require.Equal(t, []NodeKey{{1003, 1}, {2003, 8}, {2001, 5}, {3005, 0}, {3006, 0}}, keys(g))
	cp := nodeByKey(g, NodeKey{2001, 5})
	require.NotNil(t, cp)
	require.Equal(t, KindCopy, cp.Kind)
	require.Nil(t, cp.Producer)
	require.Equal(t, 2, cp.Depth)
	require.Equal(t, 1, nodeByKey(g, NodeKey{2003, 8}).Depth)
	// The T1 original is never a leaf (a buy line).
	require.Nil(t, nodeByKey(g, NodeKey{2001, 0}))

	// No invention, no copy node.
	g, err = Expand(d, []Target{{1003, 1}}, ExpandOptions{})
	require.NoError(t, err)
	require.Equal(t, []NodeKey{{1003, 1}, {3006, 0}}, keys(g))
}

func keys(g *Graph) []NodeKey {
	out := make([]NodeKey, len(g.Nodes))
	for i, n := range g.Nodes {
		out[i] = n.Key()
	}
	return out
}

func TestInventionNodeKeyIndependentOfConsumer(t *testing.T) {
	// Blueprint 2003 makes 1003 and, in this pack, 1004; a second consumer
	// reaches the same invention node.
	d := patchedPack(t, func(tree map[string]any) {
		act := activityOf(blueprintOf(tree, 2003), 1)
		act["Prods"] = []any{map[string]any{"Type": 1003, "N": 1}, map[string]any{"Type": 1004, "N": 1}}
		tree["Types"] = append(tree["Types"].([]any), map[string]any{"ID": 1004, "Group": 100, "Category": 10, "Name": "Mini T2 Product B"})
	})
	for _, order := range [][]Target{{{1003, 1}, {1004, 1}}, {{1004, 1}, {1003, 1}}} {
		g, err := Expand(d, order, ExpandOptions{Invention: true})
		require.NoError(t, err)
		n := 0
		for _, gn := range g.Nodes {
			if gn.Kind == KindInvention {
				n++
				require.Equal(t, NodeKey{2003, 8}, gn.Key())
			}
		}
		require.Equal(t, 1, n, "one invention node for two consumers")
		require.Equal(t, 1, g.Counts().Invention)
		require.Equal(t, 1, g.Counts().Copies)
	}

	// The type 2003 is also a plain leaf when something lists it as an input:
	// the leaf (2003, 0) and the invention node (2003, 8) are two nodes.
	d = patchedPack(t, func(tree map[string]any) {
		act := activityOf(blueprintOf(tree, 2001), 1)
		act["Mats"] = append(act["Mats"].([]any), map[string]any{"Type": 2003, "N": 1})
	})
	g, err := Expand(d, []Target{{1001, 1}, {1003, 1}}, ExpandOptions{Invention: true})
	require.NoError(t, err)
	leaf, inv := nodeByKey(g, NodeKey{2003, 0}), nodeByKey(g, NodeKey{2003, 8})
	require.NotNil(t, leaf)
	require.NotNil(t, inv)
	require.Equal(t, KindLeaf, leaf.Kind)
	require.Equal(t, KindInvention, inv.Kind)
	// Same type: the activity breaks the tie, plain leaf (0) before invention (8).
	require.True(t, NodeKey{2003, 0}.less(NodeKey{2003, 8}))
	require.False(t, NodeKey{2003, 8}.less(NodeKey{2003, 0}))
	require.False(t, NodeKey{2003, 8}.less(NodeKey{2003, 8}))
	pos := map[NodeKey]int{}
	for i, n := range g.Nodes {
		pos[n.Key()] = i
	}
	if leaf.Depth == inv.Depth {
		require.Less(t, pos[NodeKey{2003, 0}], pos[NodeKey{2003, 8}])
	}
}

func TestInventionListingT1BlueprintAsMaterial(t *testing.T) {
	// An invention recipe that lists its own T1 blueprint as a material still
	// reaches the original through the copy node, never as a leaf.
	d := patchedPack(t, func(tree map[string]any) {
		for _, bp := range []float64{2001, 2002} { // whichever inventor is picked
			act := activityOf(blueprintOf(tree, bp), 8)
			act["Mats"] = append(act["Mats"].([]any), map[string]any{"Type": bp, "N": 1})
			// The loader keeps a recipe only when every material is a known type.
			tree["Types"] = append(tree["Types"].([]any), map[string]any{"ID": bp, "Group": 104, "Category": 9, "Name": "Mini T1 Blueprint"})
		}
	})
	g, err := Expand(d, []Target{{1003, 1}}, ExpandOptions{Invention: true})
	require.NoError(t, err)
	require.Equal(t, 1, g.Counts().Copies)
	for _, n := range g.Nodes {
		require.False(t, n.Kind == KindLeaf && (n.TypeID == 2001 || n.TypeID == 2002), "T1 original is not a leaf")
	}
	// The plan consumes no such material either: not as an invention job
	// input, not on the buy list.
	in := miniInput(Target{1003, 3})
	in.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	ij := jobsOf(r, 2003)
	require.NotEmpty(t, ij)
	for _, j := range ij {
		require.Equal(t, int64(-1), qtyOf(j.Inputs, 2001), "T1 original is no invention job input")
		require.Equal(t, int64(-1), qtyOf(j.Inputs, 2002))
	}
	require.Equal(t, int64(-1), buyOf(r.BuyList, 2001))
	require.Equal(t, int64(-1), buyOf(r.BuyList, 2002))
}

func TestDepthIgnoresInventionEdges(t *testing.T) {
	// Datacore 3006 is a direct input of 1003 (depth 1) and, in this pack, also
	// an input of the invention (1003 d0, invention d1, 3006 d2 by that path).
	d := patchedPack(t, func(tree map[string]any) {
		act := activityOf(blueprintOf(tree, 2001), 8)
		act["Mats"] = append(act["Mats"].([]any), map[string]any{"Type": 3006, "N": 2})
	})
	g, err := Expand(d, []Target{{1003, 1}}, ExpandOptions{Invention: true})
	require.NoError(t, err)
	require.Equal(t, 1, nodeByKey(g, NodeKey{3006, 0}).Depth)
	require.Equal(t, 1, g.Counts().Depth)
	require.Equal(t, Counts{Manufacturing: 1, Invention: 1, Copies: 1, Leaves: 1, Types: 2, Depth: 1}, g.Counts())
	// The invention subtree keeps its own placement below the invention node.
	require.Equal(t, 1, nodeByKey(g, NodeKey{2003, 8}).Depth)
	require.Equal(t, 2, nodeByKey(g, NodeKey{3005, 0}).Depth)
}

func TestMarketOnlyFromPack(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	g, err := Expand(d, []Target{{1002, 1}}, ExpandOptions{})
	require.NoError(t, err)
	require.True(t, nodeByKey(g, NodeKey{57442, 0}).MarketOnly)
	require.False(t, nodeByKey(g, NodeKey{3001, 0}).MarketOnly)

	// The list is the pack's, not a built-in one: with 57442 off and 3001 on it flips.
	d = patchedPack(t, func(tree map[string]any) { tree["MarketOnly"] = []any{3001} })
	g, err = Expand(d, []Target{{1002, 1}}, ExpandOptions{})
	require.NoError(t, err)
	require.False(t, nodeByKey(g, NodeKey{57442, 0}).MarketOnly)
	require.True(t, nodeByKey(g, NodeKey{3001, 0}).MarketOnly)
}

// A hand-made pack may list a type with a producer as market-only, which the
// pack builder never does. Bought, that leaf gets no rebuild key: a
// market-only type is not offered to be built.
func TestMarketOnlyLeafHasNoRebuildKey(t *testing.T) {
	buy := func(k NodeKey) bool { return k.Type == 1002 }
	d := loadTestPack(t, "mini.json")
	g, err := Expand(d, []Target{{1002, 1}}, ExpandOptions{Leaf: buy})
	require.NoError(t, err)
	require.Equal(t, &NodeKey{1002, 1}, nodeByKey(g, NodeKey{1002, 0}).Rebuild)

	d = patchedPack(t, func(tree map[string]any) { tree["MarketOnly"] = []any{1002, 57442} })
	g, err = Expand(d, []Target{{1002, 1}}, ExpandOptions{Leaf: buy})
	require.NoError(t, err)
	n := nodeByKey(g, NodeKey{1002, 0})
	require.True(t, n.MarketOnly)
	require.Nil(t, n.Rebuild)
}

func TestNodeKeyOfBuiltInputIsItsActivity(t *testing.T) {
	// 1001 takes the built product 1002 as an input and 1002 is also a target:
	// one node (1002, 1), not a target node plus an input node.
	d := patchedPack(t, func(tree map[string]any) {
		act := activityOf(blueprintOf(tree, 2001), 1)
		act["Mats"] = append(act["Mats"].([]any), map[string]any{"Type": 1002, "N": 2})
	})
	g, err := Expand(d, []Target{{1001, 1}, {1002, 1}}, ExpandOptions{})
	require.NoError(t, err)
	require.Equal(t, []NodeKey{{1001, 1}, {1002, 1}, {3001, 0}, {57442, 0}}, keys(g))
	require.Equal(t, 1, nodeByKey(g, NodeKey{1002, 1}).Depth)
}

package industry

import (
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
	require.Equal(t, Counts{Manufacturing: 1, Invention: 1, Leaves: 1, Types: 2, Depth: 1}, c)

	g, err = Expand(d, []Target{{1003, 1}}, ExpandOptions{})
	require.NoError(t, err)
	require.Equal(t, []int32{1003, 3006}, ids(g))

	// A seeded blueprint gets no invention node.
	g, err = Expand(d, []Target{{1001, 1}}, ExpandOptions{Invention: true})
	require.NoError(t, err)
	require.Equal(t, []int32{1001, 3001}, ids(g))
}

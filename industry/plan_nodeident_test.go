package industry

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// T2b: every PlanNode carries the name, group and category of its type, from
// the pack's type row (the source SearchHit uses).
func TestPlanNodeIdentityMini(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	r, err := Plan(d, miniInput(Target{1001, 427}), Snapshots{})
	require.NoError(t, err)
	require.NotEmpty(t, r.Nodes)
	for _, n := range r.Nodes {
		tr, ok := d.Type(n.TypeID)
		require.True(t, ok, "type %d", n.TypeID)
		require.Equal(t, tr.Name, n.Name, "node %s", n.Key)
		require.Equal(t, tr.Group, n.GroupID, "node %s", n.Key)
		require.Equal(t, tr.Category, n.CategoryID, "node %s", n.Key)
	}
	var top PlanNode
	for _, n := range r.Nodes {
		if n.TypeID == 1001 && n.Activity == 1 {
			top = n
		}
	}
	require.Equal(t, "Mini Product", top.Name)
	require.Equal(t, int32(100), top.GroupID)
	require.Equal(t, int32(10), top.CategoryID)
}

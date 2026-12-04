//go:build industrypack

package industry_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
	"eve-cyno.dev/go/data/industry/embedded"
)

// T2b on the real pack: each node's name, group and category equal what
// Search returns for its type.
func TestPlanNodeIdentityReal(t *testing.T) {
	d, err := industry.LoadPack(embedded.Pack)
	require.NoError(t, err)
	c := layer7Cases()[3]
	r, err := industry.Plan(d, c.in, industry.Snapshots{})
	require.NoError(t, err)
	require.NotEmpty(t, r.Nodes)
	for _, n := range r.Nodes {
		tr, ok := d.Type(n.TypeID)
		if !ok { // a blueprint of a research node is not always a Types row
			require.Empty(t, n.Name, "node %s", n.Key)
			continue
		}
		require.Equal(t, tr.Name, n.Name, "node %s", n.Key)
		require.Equal(t, tr.Group, n.GroupID)
		require.Equal(t, tr.Category, n.CategoryID)
		if n.Activity == 0 || n.Activity == 1 {
			require.NotEmpty(t, n.Name, "node %s", n.Key)
		}
	}
}

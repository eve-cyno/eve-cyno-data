//go:build integration

package tools

import (
	"context"
	"testing"
	"time"

	"eve-cyno.dev/go/data/esi"
	"github.com/stretchr/testify/require"
)

// Live check of the cost index source. Run with
//
//	GOWORK=off go test -tags integration -count=1 -run Integration ./tools/
func TestIntegration_IndustrySystems(t *testing.T) {
	c := NewClient()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	const jita = 30000142
	idx, asOf, ok, err := industryCostIndices(ctx, c, jita)
	require.NoError(t, err)
	require.True(t, ok, "Jita is in the list")
	require.Greater(t, idx[1], int64(0), "Jita has a manufacturing cost index")
	require.Less(t, idx[1], int64(10000))
	require.False(t, asOf.IsZero())

	resp, err := c.esiClient().Do(ctx, esi.Request{Path: esiIndustrySystemsPath})
	require.NoError(t, err)
	require.True(t, resp.Expires.After(time.Now()), "the list says when it changes: %v", resp.Expires)
}

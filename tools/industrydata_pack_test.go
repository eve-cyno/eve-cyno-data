//go:build industrypack

package tools

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIndustryDataEmbeddedLoadsOnce(t *testing.T) {
	resetIndustryDataForTest(t)
	a, err := industryData()
	require.NoError(t, err)
	require.Equal(t, "3682781_20261110", a.SDEBuild())
	b, err := industryData()
	require.NoError(t, err)
	require.Same(t, a, b)
}

// The embedded pack wins over a startup-built one.
func TestIndustryDataEmbeddedTakesPrecedence(t *testing.T) {
	resetIndustryDataForTest(t)
	a, err := industryData()
	require.NoError(t, err)
	BeginIndustryDataBuild()
	b, err := industryData()
	require.NoError(t, err)
	require.Same(t, a, b)
}

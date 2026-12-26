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
	// Whatever SDE build the pack was made from: the build id is a fact of the data, not of the code.
	require.Regexp(t, `^\d+_\d{8}$`, a.SDEBuild())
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

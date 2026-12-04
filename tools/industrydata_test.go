package tools

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
)

func TestIndustryDataLifecycle(t *testing.T) {
	resetIndustryDataForTest(t)
	if len(embeddedPackForTest()) > 0 {
		t.Skip("embedded pack present: the startup state is not consulted")
	}
	d, err := industryData()
	require.Nil(t, d)
	require.ErrorIs(t, err, errIndustryDataMissing)
	require.Equal(t, "industry data is not in this build", industryDataMessage(err))

	BeginIndustryDataBuild()
	d, err = industryData()
	require.Nil(t, d)
	require.ErrorIs(t, err, errIndustryDataLoading)
	require.Equal(t, "industry data is loading", industryDataMessage(err))

	boom := errors.New("boom")
	FailIndustryData(boom)
	_, err = industryData()
	require.ErrorIs(t, err, boom)
	require.NotErrorIs(t, err, errIndustryDataLoading)
	require.Equal(t, "industry data failed to build", industryDataMessage(err))
	require.Equal(t, "industry data failed to build", industryDataMessage(errors.New("open /srv/sde/sde.sqlite: denied")))

	want := &industry.Data{}
	SetIndustryData(want)
	got, err := industryData()
	require.NoError(t, err)
	require.Same(t, want, got)
	got2, _ := industryData()
	require.Same(t, got, got2)
}

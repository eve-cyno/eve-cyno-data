package industrypack

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoadFixture(t *testing.T) {
	sde := fixtureSDE(t)
	require.NoError(t, os.WriteFile(sde+".build", []byte("test-build\n"), 0o644))
	d, err := Load(sde)
	require.NoError(t, err)
	require.Equal(t, "test-build", d.SDEBuild())
}

func TestLoadWithoutBuildLabelFails(t *testing.T) {
	_, err := Load(fixtureSDE(t))
	require.ErrorContains(t, err, ".build")
}

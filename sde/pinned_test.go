package sde

import (
	"regexp"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPinnedBuild_IsABuildID(t *testing.T) {
	require.Regexp(t, regexp.MustCompile(`^\d+_\d{8}$`), PinnedBuild())
}

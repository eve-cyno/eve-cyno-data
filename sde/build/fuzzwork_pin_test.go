package build

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// routeRT serves canned bodies by URL and records what was asked.
type routeRT struct {
	pages map[string]string
	seen  []string
}

func (r *routeRT) RoundTrip(req *http.Request) (*http.Response, error) {
	u := req.URL.String()
	r.seen = append(r.seen, u)
	body, ok := r.pages[u]
	code := 200
	if !ok {
		code = 404
	}
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
}

const dumpIndex = `<a href="3857798_20261217_124503/">x</a><a href="3754864_20261127_123006/">y</a>`

func pinned(t *testing.T, build string) (*Fuzzwork, *routeRT) {
	t.Helper()
	rt := &routeRT{pages: map[string]string{
		"https://www.fuzzwork.co.uk/dump/":                                         dumpIndex,
		"https://www.fuzzwork.co.uk/dump/3754864_20261127_123006/csv/":             `<a href="invTypes.csv">`,
		"https://www.fuzzwork.co.uk/dump/3754864_20261127_123006/csv/invTypes.csv": "typeID\n1\n",
	}}
	f := NewFuzzworkBuild("ua", build)
	f.http = &http.Client{Transport: rt}
	return f, rt
}

// A pinned client reads the dated folder of that build, never latest/.
func TestFuzzworkPinnedReadsTheDatedFolder(t *testing.T) {
	f, rt := pinned(t, "3754864_20261127")
	got, err := f.LatestBuild(context.Background())
	require.NoError(t, err)
	require.Equal(t, "3754864_20261127", got)
	tables, err := f.ListTables(context.Background())
	require.NoError(t, err)
	require.Equal(t, []string{"invTypes"}, tables)
	rc, err := f.DownloadTable(context.Background(), "invTypes")
	require.NoError(t, err)
	b, _ := io.ReadAll(rc)
	_ = rc.Close()
	require.Equal(t, "typeID\n1\n", string(b))
	for _, u := range rt.seen {
		require.NotContains(t, u, "/latest")
	}
}

// A build Fuzzwork no longer keeps is an error naming the build, not a silent fall back to latest.
func TestFuzzworkPinnedMissingBuildFails(t *testing.T) {
	f, _ := pinned(t, "3682781_20261110")
	_, err := f.LatestBuild(context.Background())
	require.ErrorContains(t, err, "3682781_20261110")
	require.ErrorContains(t, err, "sde/pinned_build.txt", "the error names the file to change")
	require.ErrorContains(t, err, "move the pin", "the error says what to do")
	_, err = f.ListTables(context.Background())
	require.Error(t, err)
}

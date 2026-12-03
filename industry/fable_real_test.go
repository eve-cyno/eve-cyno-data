//go:build industrypack

package industry_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
)

// fableEnvelope is one request line of the bridge: {id, op, params}.
type fableEnvelope struct {
	ID     string          `json:"id"`
	Op     string          `json:"op"`
	Params json.RawMessage `json:"params"`
}

// fableParams mirrors the Plan params of cmd/industry-wasm/bridge.go.
type fableParams struct {
	industry.PlanInput
	Snapshots industry.Snapshots `json:"snapshots"`
}

// fableEnvelopes reads every non-empty line of testdata/fable/<file>.
func fableEnvelopes(t *testing.T, file string) []fableEnvelope {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "fable", file))
	require.NoError(t, err)
	defer f.Close()
	var out []fableEnvelope
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for sc.Scan() {
		if len(bytes.TrimSpace(sc.Bytes())) == 0 {
			continue
		}
		var e fableEnvelope
		require.NoError(t, json.Unmarshal(sc.Bytes(), &e))
		out = append(out, e)
	}
	require.NoError(t, sc.Err())
	return out
}

// fableLine returns the plan input and snapshots of the request with the
// given id in testdata/fable/<file>.
func fableLine(t *testing.T, file, id string) (industry.PlanInput, industry.Snapshots) {
	t.Helper()
	for _, e := range fableEnvelopes(t, file) {
		if e.ID != id {
			continue
		}
		require.Equal(t, "Plan", e.Op)
		var p fableParams
		dec := json.NewDecoder(bytes.NewReader(e.Params))
		dec.DisallowUnknownFields()
		require.NoError(t, dec.Decode(&p))
		return p.PlanInput, p.Snapshots
	}
	t.Fatalf("no request %q in %s", id, file)
	return industry.PlanInput{}, industry.Snapshots{}
}

func TestFableLinesDecode(t *testing.T) {
	for file, n := range map[string]int{"req.jsonl": 5, "req2.jsonl": 4} {
		envs := fableEnvelopes(t, file)
		require.Len(t, envs, n, file)
		for _, e := range envs {
			require.Equal(t, "Plan", e.Op, "%s id %s", file, e.ID)
			in, _ := fableLine(t, file, e.ID)
			require.NotEmpty(t, in.Targets, "%s id %s", file, e.ID)
		}
	}
}

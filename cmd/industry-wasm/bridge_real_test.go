//go:build industrypack

package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"eve-cyno.dev/go/data/industry"
	"eve-cyno.dev/go/data/industry/golden"
	"github.com/stretchr/testify/require"
)

// skipIfBuildMoved skips a test whose assertions are pinned to the SDE build the embedded pack
// was made for. Behaviour tests (error codes, panic recovery) never call it.
func skipIfBuildMoved(t *testing.T) {
	t.Helper()
	d, err := defaultLoad()
	require.NoError(t, err)
	golden.SkipIfBuildMoved(t, d.SDEBuild())
}

func realHandler() *handler { return newHandler(defaultLoad, industry.Plan) }

func readLines(t *testing.T) map[string][]byte {
	f, err := os.Open("testdata/requests.ndjson")
	require.NoError(t, err)
	defer f.Close()
	out := map[string][]byte{}
	var order []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		line := append([]byte(nil), sc.Bytes()...)
		var h struct{ ID string }
		if json.Unmarshal(line, &h) != nil {
			h.ID = "bad-json"
		}
		out[h.ID] = line
		order = append(order, h.ID)
	}
	require.Len(t, order, 13)
	return out
}

func TestRealHandleErrorsAndRecovers(t *testing.T) {
	ls := readLines(t)
	h := realHandler()
	for _, c := range []struct{ id, code string }{
		{"bad-json", "bad_request"}, {"unknown-op", "unknown_op"},
		{"unknown-type", "unknown_type"}, {"zero-qty", "bad_request"},
	} {
		r := call(t, h, ls[c.id])
		require.False(t, r.OK, c.id)
		require.NotNil(t, r.Error, c.id)
		require.Equal(t, c.code, r.Error.Code, c.id)
		require.NotContains(t, r.Error.Message, "0x", c.id)
	}
	r := call(t, h, ls["info-again"])
	require.True(t, r.OK)
	require.Equal(t, "info-again", r.ID)
}

func TestRealHandleSuccessLines(t *testing.T) {
	skipIfBuildMoved(t)
	ls := readLines(t)
	h := realHandler()
	r := call(t, h, ls["info"])
	require.True(t, r.OK)
	var info struct {
		EngineVersion, SdeBuild, PackSha256 string
		PackFormat                          int
		Rules                               struct{ Tie, TimeRounding, ThirtyDay string }
		LoadWarnings                        []string
	}
	require.NoError(t, json.Unmarshal(r.Result, &info))
	require.Equal(t, industry.EngineVersion, info.EngineVersion)
	require.NotEmpty(t, info.PackSha256)
	require.NotNil(t, info.LoadWarnings)

	r = call(t, h, ls["rigs-capitals"])
	require.True(t, r.OK)
	var rigs []struct {
		TypeID   int32
		Activity int
		Rigs     []json.RawMessage
	}
	require.NoError(t, json.Unmarshal(r.Result, &rigs))
	require.Len(t, rigs, 4)
	require.Equal(t, int32(11567), rigs[0].TypeID)

	r = call(t, h, ls["avatar-pi-bought"])
	require.True(t, r.OK)
	require.Equal(t, string(h.handle(ls["avatar-pi-bought"])), string(h.handle(ls["avatar-pi-bought"])))
}

func TestRealHandleRecoversPanic(t *testing.T) {
	ls := readLines(t)
	boom := true
	h := newHandler(defaultLoad, func(d *industry.Data, in industry.PlanInput) (*industry.PlanResult, error) {
		if boom {
			panic("boom")
		}
		return industry.Plan(d, in)
	})
	r := call(t, h, ls["avatar-pi-bought"])
	require.False(t, r.OK)
	require.Equal(t, "internal", r.Error.Code)
	require.NotContains(t, r.Error.Message, "boom")
	boom = false
	require.True(t, call(t, h, ls["info-again"]).OK)
	require.True(t, call(t, h, ls["avatar-pi-bought"]).OK)
}

func TestRealHandleMapsErrors(t *testing.T) {
	ls := readLines(t)
	h := newHandler(defaultLoad, func(*industry.Data, industry.PlanInput) (*industry.PlanResult, error) {
		return nil, errors.Join(industry.ErrCycle)
	})
	require.Equal(t, "cycle", call(t, h, ls["avatar-pi-bought"]).Error.Code)
}

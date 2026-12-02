package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"eve-cyno.dev/go/data/industry"
	"github.com/stretchr/testify/require"
)

type respLine struct {
	ID     string                          `json:"id"`
	OK     bool                            `json:"ok"`
	Error  *struct{ Code, Message string } `json:"error"`
	Result json.RawMessage                 `json:"result"`
}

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

func call(t *testing.T, line []byte) respLine {
	raw := handle(line)
	require.NotContains(t, string(raw), "\n")
	var r respLine
	require.NoError(t, json.Unmarshal(raw, &r), string(raw))
	return r
}

func TestHandleErrorsAndRecovers(t *testing.T) {
	ls := readLines(t)
	for _, c := range []struct{ id, code string }{
		{"bad-json", "bad_request"}, {"unknown-op", "unknown_op"},
		{"unknown-type", "unknown_type"}, {"zero-qty", "bad_request"},
	} {
		r := call(t, ls[c.id])
		require.False(t, r.OK, c.id)
		require.NotNil(t, r.Error, c.id)
		require.Equal(t, c.code, r.Error.Code, c.id)
		require.NotContains(t, r.Error.Message, "0x", c.id)
	}
	r := call(t, ls["info-again"])
	require.True(t, r.OK)
	require.Equal(t, "info-again", r.ID)
}

func TestHandleSuccessLines(t *testing.T) {
	ls := readLines(t)
	r := call(t, ls["info"])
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

	r = call(t, ls["rigs-capitals"])
	require.True(t, r.OK)
	var rigs []struct {
		TypeID   int32
		Activity int
		Rigs     []json.RawMessage
	}
	require.NoError(t, json.Unmarshal(r.Result, &rigs))
	require.Len(t, rigs, 4)
	require.Equal(t, int32(11567), rigs[0].TypeID)

	r = call(t, ls["avatar-pi-bought"])
	require.True(t, r.OK)
	require.Equal(t, string(handle(ls["avatar-pi-bought"])), string(handle(ls["avatar-pi-bought"])))
}

func TestHandleRecoversPanic(t *testing.T) {
	ls := readLines(t)
	old := planFn
	planFn = func(*industry.Data, industry.PlanInput) (*industry.PlanResult, error) { panic("boom") }
	r := call(t, ls["avatar-pi-bought"])
	planFn = old
	require.False(t, r.OK)
	require.Equal(t, "internal", r.Error.Code)
	require.NotContains(t, r.Error.Message, "boom")
	require.True(t, call(t, ls["info-again"]).OK)
	require.True(t, call(t, ls["avatar-pi-bought"]).OK)
}

func TestHandleMapsErrors(t *testing.T) {
	ls := readLines(t)
	old := planFn
	defer func() { planFn = old }()
	planFn = func(*industry.Data, industry.PlanInput) (*industry.PlanResult, error) {
		return nil, errors.Join(industry.ErrCycle)
	}
	require.Equal(t, "cycle", call(t, ls["avatar-pi-bought"]).Error.Code)
	planFn = func(*industry.Data, industry.PlanInput) (*industry.PlanResult, error) {
		return nil, errors.New("weird 0xc000123")
	}
	r := call(t, ls["avatar-pi-bought"])
	require.Equal(t, "internal", r.Error.Code)
	require.NotContains(t, r.Error.Message, "0xc0")
}

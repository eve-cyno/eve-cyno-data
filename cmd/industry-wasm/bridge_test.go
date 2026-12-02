package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"eve-cyno.dev/go/data/industry"
	"eve-cyno.dev/go/data/industry/embedded"
	"github.com/stretchr/testify/require"
)

type respLine struct {
	ID     string                          `json:"id"`
	OK     bool                            `json:"ok"`
	Error  *struct{ Code, Message string } `json:"error"`
	Result json.RawMessage                 `json:"result"`
}

func call(t *testing.T, h *handler, line []byte) respLine {
	t.Helper()
	raw := h.handle(line)
	require.NotContains(t, string(raw), "\n")
	var r respLine
	require.NoError(t, json.Unmarshal(raw, &r), string(raw))
	return r
}

// miniLoad loads industry/testdata/mini.json; it counts its calls.
func miniLoad(t *testing.T, calls *int) func() (*industry.Data, error) {
	t.Helper()
	raw, err := os.ReadFile("../../industry/testdata/mini.json")
	require.NoError(t, err)
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, err = zw.Write(raw)
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return func() (*industry.Data, error) {
		*calls++
		return industry.LoadPack(buf.Bytes())
	}
}

const (
	infoLine = `{"id":"i1","op":"Info"}`
	planLine = `{"id":"p1","op":"Plan","params":{"targets":[{"typeId":1001,"quantity":1}]}}`
)

func okPlan(*industry.Data, industry.PlanInput) (*industry.PlanResult, error) {
	return &industry.PlanResult{}, nil
}

func TestHandlerFramingAndErrors(t *testing.T) {
	calls := 0
	h := newHandler(miniLoad(t, &calls), okPlan)
	r := call(t, h, []byte(infoLine))
	require.True(t, r.OK)
	require.Equal(t, "i1", r.ID)
	require.NotEmpty(t, r.Result)

	for _, c := range []struct{ name, line, code string }{
		{"bad-json", `{not json`, "bad_request"},
		{"unknown-op", `{"id":"u","op":"Nope"}`, "unknown_op"},
		{"bad-params", `{"id":"b","op":"Plan","params":{"bogus":1}}`, "bad_request"},
	} {
		r := call(t, h, []byte(c.line))
		require.False(t, r.OK, c.name)
		require.NotNil(t, r.Error, c.name)
		require.Equal(t, c.code, r.Error.Code, c.name)
	}
	require.True(t, call(t, h, []byte(infoLine)).OK)
}

func TestHandlerMapsPlanErrors(t *testing.T) {
	calls := 0
	for _, c := range []struct {
		err  error
		code string
	}{
		{errors.Join(industry.ErrBadInput), "bad_request"},
		{errors.Join(industry.ErrUnknownType), "unknown_type"},
		{errors.Join(industry.ErrCycle), "cycle"},
		{errors.New("weird 0xc000123"), "internal"},
	} {
		err := c.err
		h := newHandler(miniLoad(t, &calls), func(*industry.Data, industry.PlanInput) (*industry.PlanResult, error) {
			return nil, err
		})
		r := call(t, h, []byte(planLine))
		require.False(t, r.OK)
		require.Equal(t, c.code, r.Error.Code)
		require.NotContains(t, r.Error.Message, "0xc0")
	}
}

func TestHandlerRecoversPlanPanic(t *testing.T) {
	calls := 0
	boom := true
	h := newHandler(miniLoad(t, &calls), func(*industry.Data, industry.PlanInput) (*industry.PlanResult, error) {
		if boom {
			panic("boom")
		}
		return &industry.PlanResult{}, nil
	})
	r := call(t, h, []byte(planLine))
	require.False(t, r.OK)
	require.Equal(t, "internal", r.Error.Code)
	require.NotContains(t, r.Error.Message, "boom")
	boom = false
	require.True(t, call(t, h, []byte(infoLine)).OK)
	require.True(t, call(t, h, []byte(planLine)).OK)
}

func TestHandlerRetriesAfterLoadError(t *testing.T) {
	calls := 0
	inner := miniLoad(t, new(int))
	h := newHandler(func() (*industry.Data, error) {
		calls++
		if calls == 1 {
			return nil, errors.New("disk on fire")
		}
		return inner()
	}, okPlan)
	r := call(t, h, []byte(infoLine))
	require.False(t, r.OK)
	require.Equal(t, "internal", r.Error.Code)
	require.NotContains(t, r.Error.Message, "disk")
	require.Equal(t, 1, calls)

	require.True(t, call(t, h, []byte(infoLine)).OK)
	require.Equal(t, 2, calls)

	require.True(t, call(t, h, []byte(infoLine)).OK)
	require.Equal(t, 2, calls, "a loaded pack is not loaded again")
}

func TestHandlerRecoversLoadPanic(t *testing.T) {
	calls := 0
	inner := miniLoad(t, new(int))
	h := newHandler(func() (*industry.Data, error) {
		calls++
		if calls == 1 {
			panic("load boom")
		}
		return inner()
	}, okPlan)
	r := call(t, h, []byte(infoLine))
	require.False(t, r.OK)
	require.Equal(t, "internal", r.Error.Code)
	require.NotContains(t, r.Error.Message, "boom")

	// The mutex must have been released: the next call loads and succeeds.
	require.True(t, call(t, h, []byte(infoLine)).OK)
	require.Equal(t, 2, calls)
}

func TestHandlerNoPackIsInternal(t *testing.T) {
	if len(embedded.Pack) != 0 {
		t.Skip("real pack embedded; the stub case needs a build without -tags industrypack")
	}
	h := newHandler(defaultLoad, industry.Plan)
	raw := h.handle([]byte(infoLine))
	require.Contains(t, string(raw), `"ok":false`)
	require.Contains(t, string(raw), `"code":"internal"`)
}

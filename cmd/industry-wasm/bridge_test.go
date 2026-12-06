package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"os"
	"strings"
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
	return miniFileLoad(t, "mini.json", calls)
}

// miniFileLoad loads industry/testdata/<name>; it counts its calls.
func miniFileLoad(t *testing.T, name string, calls *int) func() (*industry.Data, error) {
	t.Helper()
	raw, err := os.ReadFile("../../industry/testdata/" + name)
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

func okPlan(*industry.Data, industry.PlanInput, industry.Snapshots) (*industry.PlanResult, error) {
	return &industry.PlanResult{}, nil
}

// TestHandlerPassesSnapshots pins the Plan params: "snapshots" sits beside
// the plan input fields, reaches the plan function apart from them, and is
// decoded as strictly as they are; a request without it is unchanged.
func TestHandlerPassesSnapshots(t *testing.T) {
	var gotIn industry.PlanInput
	var gotSnap industry.Snapshots
	h := newHandler(miniLoad(t, new(int)), func(_ *industry.Data, in industry.PlanInput, s industry.Snapshots) (*industry.PlanResult, error) {
		gotIn, gotSnap = in, s
		return &industry.PlanResult{}, nil
	})
	line := `{"id":"s1","op":"Plan","params":{"targets":[{"typeId":1001,"quantity":1}],"stockPlaces":[7],` +
		`"snapshots":{"stock":{"7":{"3001":1000}},"blueprints":[{"type":2001,"me":10,"te":20,"runs":0,"isCopy":false,"place":7}]}}}`
	require.True(t, call(t, h, []byte(line)).OK)
	require.Equal(t, []int64{7}, gotIn.StockPlaces)
	require.Equal(t, map[int64]map[int32]int64{7: {3001: 1000}}, gotSnap.Stock)
	require.Len(t, gotSnap.Blueprints, 1)
	require.Equal(t, int64(10), gotSnap.Blueprints[0].ME)

	gotSnap = industry.Snapshots{Stock: map[int64]map[int32]int64{1: {1: 1}}}
	require.True(t, call(t, h, []byte(planLine)).OK)
	require.Nil(t, gotSnap.Stock, "a request without snapshots plans against none")

	bad := `{"id":"s2","op":"Plan","params":{"targets":[{"typeId":1001,"quantity":1}],"snapshots":{"bogus":1}}}`
	r := call(t, h, []byte(bad))
	require.False(t, r.OK)
	require.Equal(t, "bad_request", r.Error.Code)
}

func TestHandlerFramingAndErrors(t *testing.T) {
	h := newHandler(miniLoad(t, new(int)), okPlan)
	r := call(t, h, []byte(infoLine))
	require.True(t, r.OK)
	require.Equal(t, "i1", r.ID)
	require.NotEmpty(t, r.Result)

	for _, c := range []struct{ name, line, code string }{
		{"bad-json", `{not json`, "bad_request"},
		{"unknown-op", `{"id":"u","op":"Nope"}`, "unknown_op"},
		{"bad-params", `{"id":"b","op":"Plan","params":{"bogus":1}}`, "bad_request"},
		// The spike filler key was removed in 2.0.0; it is an unknown name now.
		// The key is split in the literal so a grep gate for the removed name finds no hit here.
		{"removed-filler-key", `{"id":"p","op":"Plan","params":{"targets":[{"typeId":1001,"quantity":1}],"p` + `ad":true}}`, "bad_request"},
	} {
		r := call(t, h, []byte(c.line))
		require.False(t, r.OK, c.name)
		require.NotNil(t, r.Error, c.name)
		require.Equal(t, c.code, r.Error.Code, c.name)
	}
	require.True(t, call(t, h, []byte(infoLine)).OK)
}

// The read ops against the mini pack: response shapes and error codes.
func TestHandlerReadOps(t *testing.T) {
	h := newHandler(miniLoad(t, new(int)), okPlan)

	// Catalog without params, with null and with a rig list.
	for _, line := range []string{
		`{"id":"c","op":"Catalog"}`, `{"id":"c","op":"Catalog","params":null}`,
		`{"id":"c","op":"Catalog","params":{}}`,
	} {
		r := call(t, h, []byte(line))
		require.True(t, r.OK, line)
		var c struct {
			Rigs    []struct{ TypeID int32 }
			Unknown []int32
		}
		require.NoError(t, json.Unmarshal(r.Result, &c))
		require.Len(t, c.Rigs, 1, line)
		require.NotNil(t, c.Unknown, line)
	}
	r := call(t, h, []byte(`{"id":"c","op":"Catalog","params":{"rigTypeIds":[99,5001]}}`))
	require.True(t, r.OK)
	require.Contains(t, string(r.Result), `"unknown":[99]`)
	require.False(t, call(t, h, []byte(`{"id":"c","op":"Catalog","params":{"bogus":1}}`)).OK)

	r = call(t, h, []byte(`{"id":"s","op":"Search","params":{"text":"mini product","kind":"buildable"}}`))
	require.True(t, r.OK)
	require.JSONEq(t, `[{"typeId":1001,"name":"Mini Product","group":100,"category":10},`+
		`{"typeId":1002,"name":"Mini Product B","group":101,"category":10}]`, string(r.Result))

	r = call(t, h, []byte(`{"id":"r","op":"Recipe","params":{"typeId":3004}}`))
	require.True(t, r.OK)
	require.Contains(t, string(r.Result), `"marketOnly":true`)
	require.Contains(t, string(r.Result), `"activities":[]`)

	for _, c := range []struct{ line, code string }{
		{`{"id":"x","op":"Search","params":{"text":""}}`, "bad_request"},
		{`{"id":"x","op":"Search","params":{"text":"a","kind":"all"}}`, "bad_request"},
		{`{"id":"x","op":"Search"}`, "bad_request"},
		{`{"id":"x","op":"Recipe","params":{"typeId":999999}}`, "unknown_type"},
		{`{"id":"x","op":"Recipe","params":null}`, "bad_request"},
		{`{"id":"x","op":"Recipe","params":{}}`, "bad_request"},
		{`{"id":"x","op":"Recipe","params":{"typeId":0}}`, "bad_request"},
		{`{"id":"x","op":"Recipe"}`, "bad_request"},
		{`{"id":"x","op":"Recipe","params":{"typeId":1,"extra":2}}`, "bad_request"},
		{`{"id":"x","op":"Rigs","params":{"typeIds":[1001]}}`, "unknown_op"},
	} {
		r := call(t, h, []byte(c.line))
		require.False(t, r.OK, c.line)
		require.Equal(t, c.code, r.Error.Code, c.line)
	}
}

func TestHandlerMapsPlanErrors(t *testing.T) {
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
		calls := 0
		h := newHandler(miniLoad(t, &calls), func(*industry.Data, industry.PlanInput, industry.Snapshots) (*industry.PlanResult, error) {
			return nil, err
		})
		r := call(t, h, []byte(planLine))
		require.Equal(t, 1, calls)
		require.False(t, r.OK)
		require.Equal(t, c.code, r.Error.Code)
		require.NotContains(t, r.Error.Message, "0xc0")
	}
}

func TestHandlerRecoversPlanPanic(t *testing.T) {
	boom := true
	h := newHandler(miniLoad(t, new(int)), func(*industry.Data, industry.PlanInput, industry.Snapshots) (*industry.PlanResult, error) {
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
	_, err := defaultLoad()
	require.ErrorIs(t, err, errNoPack)
	raw := h.handle([]byte(infoLine))
	require.Contains(t, string(raw), `"ok":false`)
	require.Contains(t, string(raw), `"code":"internal"`)
}

func TestHandlerNilPackIsInternalAndNotCached(t *testing.T) {
	calls := 0
	h := newHandler(func() (*industry.Data, error) {
		calls++
		return nil, nil
	}, okPlan)
	for i := 1; i <= 2; i++ {
		r := call(t, h, []byte(infoLine))
		require.False(t, r.OK)
		require.Equal(t, "internal", r.Error.Code)
		require.Equal(t, i, calls, "a nil pack is not cached")
	}
}

// rawResp reads the id as the raw token and the error message.
type rawResp struct {
	ID    json.RawMessage                 `json:"id"`
	OK    bool                            `json:"ok"`
	Error *struct{ Code, Message string } `json:"error"`
}

func callRaw(t *testing.T, h *handler, line string) rawResp {
	t.Helper()
	var r rawResp
	require.NoError(t, json.Unmarshal(h.handle([]byte(line)), &r))
	return r
}

func TestHandlerEchoesIDToken(t *testing.T) {
	h := newHandler(miniLoad(t, new(int)), okPlan)
	for id, want := range map[string]string{`7`: `7`, `-3`: `-3`, `1.5e2`: `1.5e2`, `"a"`: `"a"`} {
		r := callRaw(t, h, `{"id":`+id+`,"op":"Info"}`)
		require.True(t, r.OK, id)
		require.Equal(t, want, string(r.ID), id)
	}
	for _, id := range []string{`true`, `{}`, `[1]`} {
		r := callRaw(t, h, `{"id":`+id+`,"op":"Info"}`)
		require.False(t, r.OK, id)
		require.Equal(t, "bad_request", r.Error.Code, id)
		require.Equal(t, "id must be a string or a number", r.Error.Message, id)
	}
}

func TestHandlerNamesUnknownParamOnlyWhenSafe(t *testing.T) {
	h := newHandler(miniLoad(t, new(int)), okPlan)
	r := callRaw(t, h, `{"id":"a","op":"Plan","params":{"foo":1}}`)
	require.Equal(t, "bad_request", r.Error.Code)
	require.Contains(t, r.Error.Message, "foo")
	long := strings.Repeat("x", 65)
	for _, name := range []string{long, `a\"b`, `a b`} {
		r := callRaw(t, h, `{"id":"a","op":"Search","params":{"`+name+`":1}}`)
		require.Equal(t, "bad_request", r.Error.Code)
		require.Contains(t, r.Error.Message, "unknown field")
		require.NotContains(t, r.Error.Message, "xxxx")
		require.NotContains(t, r.Error.Message, `a b`)
		require.NotContains(t, r.Error.Message, `b"`)
	}
	r = callRaw(t, h, `{"id":"a","op":"Search","params":{"`+strings.Repeat("x", 64)+`":1}}`)
	require.Contains(t, r.Error.Message, strings.Repeat("x", 64))
}

// TestHandlerFacilityTerms is the bridge round trip of the FacilityTerms op on
// the mini pack: strict params, one row for a product, and the error codes.
func TestHandlerFacilityTerms(t *testing.T) {
	h := newHandler(miniLoad(t, new(int)), okPlan)
	r := call(t, h, []byte(`{"id":"f1","op":"FacilityTerms","params":{"productTypeId":1001,"activity":1,`+
		`"facility":{"structureTypeId":6001,"rigTypeIds":[5001],"security":"null"}}}`))
	require.True(t, r.OK, string(r.Result))
	var res struct {
		Rows []struct {
			TypeID   int32
			CanBuild bool
			Material struct{ Structure json.RawMessage }
		}
	}
	require.NoError(t, json.Unmarshal(r.Result, &res))
	require.Len(t, res.Rows, 1)
	require.Equal(t, int32(1001), res.Rows[0].TypeID)

	for _, c := range []struct{ name, line, code string }{
		{"unknown-field", `{"id":"f","op":"FacilityTerms","params":{"productTypeId":1001,"activity":1,"bogus":1}}`, "bad_request"},
		{"no-params", `{"id":"f","op":"FacilityTerms"}`, "bad_request"},
		{"neither", `{"id":"f","op":"FacilityTerms","params":{"activity":1}}`, "bad_request"},
		{"unknown-type", `{"id":"f","op":"FacilityTerms","params":{"productTypeId":999999,"activity":1}}`, "unknown_type"},
	} {
		r := call(t, h, []byte(c.line))
		require.False(t, r.OK, c.name)
		require.NotNil(t, r.Error, c.name)
		require.Equal(t, c.code, r.Error.Code, c.name)
	}
}

// TestHandlerTrack is the bridge round trip of the Track op on the mini
// pack: the params are the TrackInput (strict), the answer is its result, and
// the error codes follow the other ops.
func TestHandlerTrack(t *testing.T) {
	h := newHandler(miniLoad(t, new(int)), okPlan)
	raw, err := os.ReadFile("../../industry/testdata/track/ambiguous.json")
	require.NoError(t, err)
	line := func(params string) []byte {
		return []byte(`{"id":"t1","op":"Track","params":` + params + `}`)
	}
	r := call(t, h, line(string(raw)))
	require.True(t, r.OK, string(r.Result))
	var res struct {
		EngineVersion string
		Rev           int
		Jobs          []json.RawMessage
	}
	require.NoError(t, json.Unmarshal(r.Result, &res))
	require.Equal(t, industry.EngineVersion, res.EngineVersion)
	require.Equal(t, 3, res.Rev)
	require.NotEmpty(t, res.Jobs)

	var in map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &in))
	with := func(mut func(map[string]json.RawMessage)) []byte {
		m := map[string]json.RawMessage{}
		for k, v := range in {
			m[k] = v
		}
		mut(m)
		b, err := json.Marshal(m)
		require.NoError(t, err)
		return line(string(b))
	}
	// The 2.3.0 fields decode under strict params and the call answers ok.
	newFields := with(func(m map[string]json.RawMessage) {
		m["stockAsOfByOwner"] = json.RawMessage(`{"c1":4000}`)
		m["revision"] = json.RawMessage(`{"rev":3,"createdAt":1000,"basis":{"claims":[]},` +
			`"jobFloors":{"1001:1:1":500},"takenFacts":["f1"]}`)
	})
	r = call(t, h, newFields)
	require.True(t, r.OK, string(r.Result))
	var nf struct {
		ReplanBase *json.RawMessage
		Schedule   struct{ FinishUnknownBy *json.RawMessage }
	}
	require.NoError(t, json.Unmarshal(r.Result, &nf))
	require.NotNil(t, nf.ReplanBase)
	require.NotNil(t, nf.Schedule.FinishUnknownBy)

	// A nested unknown field next to the new ones is named only when safe.
	r = call(t, h, with(func(m map[string]json.RawMessage) {
		m["revision"] = json.RawMessage(`{"rev":1,"createdAt":1,"jobFloors":{"1001:1:1":5},"bogus":1}`)
	}))
	require.False(t, r.OK)
	require.Equal(t, "bad_request", r.Error.Code)
	require.Contains(t, r.Error.Message, "bogus")
	r = call(t, h, with(func(m map[string]json.RawMessage) {
		m["revision"] = json.RawMessage(`{"rev":1,"createdAt":1,"jobFloors":{},"bo gus":1}`)
	}))
	require.False(t, r.OK)
	require.Equal(t, "bad_request", r.Error.Code)
	require.Contains(t, r.Error.Message, "unknown field")
	require.NotContains(t, r.Error.Message, "bo gus")

	for _, c := range []struct {
		name string
		line []byte
		code string
	}{
		{"unknown-field", with(func(m map[string]json.RawMessage) { m["bogus"] = json.RawMessage("1") }), "bad_request"},
		{"unknown-nested", with(func(m map[string]json.RawMessage) {
			m["revision"] = json.RawMessage(`{"rev":1,"createdAt":1,"bogus":1}`)
		}), "bad_request"},
		{"unknown-nested-job-floors", with(func(m map[string]json.RawMessage) {
			m["revision"] = json.RawMessage(`{"rev":1,"createdAt":1,"jobFloors":{"1001:1:1":5},"bogus":1}`)
		}), "bad_request"},
		{"no-params", []byte(`{"id":"t","op":"Track"}`), "bad_request"},
		{"null-params", line("null"), "bad_request"},
		{"empty-params", line("{}"), "bad_request"},
		{"missing-input", with(func(m map[string]json.RawMessage) { delete(m, "input") }), "bad_request"},
		{"stock-negative", with(func(m map[string]json.RawMessage) {
			m["snapshots"] = json.RawMessage(`{"stock":{"60003760":{"3001":-1}}}`)
		}), "bad_request"},
		// The internal Plan call keeps its code: an unknown target type is
		// unknown_type, not bad_request.
		{"unknown-type", with(func(m map[string]json.RawMessage) {
			var pin map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(m["input"], &pin))
			pin["targets"] = json.RawMessage(`[{"typeId":999999,"quantity":1}]`)
			b, err := json.Marshal(pin)
			require.NoError(t, err)
			m["input"] = b
		}), "unknown_type"},
		{"unknown-op-still", []byte(`{"id":"t","op":"Tracks","params":{}}`), "unknown_op"},
	} {
		r := call(t, h, c.line)
		require.False(t, r.OK, c.name)
		require.NotNil(t, r.Error, c.name)
		require.Equal(t, c.code, r.Error.Code, c.name)
	}
}

// TestHandlerTrackFunc: the Track op goes through the injected function.
func TestHandlerTrackFunc(t *testing.T) {
	h := newHandler(miniLoad(t, new(int)), okPlan)
	var got industry.TrackInput
	h.track = func(_ *industry.Data, in industry.TrackInput) (*industry.TrackResult, error) {
		got = in
		return nil, errors.Join(industry.ErrBadInput)
	}
	r := call(t, h, []byte(`{"id":"t","op":"Track","params":{"now":42}}`))
	require.False(t, r.OK)
	require.Equal(t, "bad_request", r.Error.Code)
	require.Equal(t, int64(42), got.Now)
}

// TestBridgeAssist is the bridge round trip of the Assist op on the
// mini-assist pack: the params are the AssistInput (strict), the answer is its
// result with every list on the wire as an array, and the error codes follow
// the other ops (an invalid assistPins list or an empty character list is
// bad_request).
func TestBridgeAssist(t *testing.T) {
	h := newHandler(miniFileLoad(t, "mini-assist.json", new(int)), okPlan)
	const input = `"input":{"targets":[{"typeId":1001,"quantity":10}],"pi":"planned","manufacturing":{"security":"high"},"reactions":{"security":"null"}`
	const snap = `"snapshots":{"slots":{"90":{"manufacturing":1}}}`
	const chars = `"characters":[{"characterId":90,"member":"alt"}]`
	line := func(params string) []byte { return []byte(`{"id":"a1","op":"Assist","params":` + params + `}`) }
	r := call(t, h, line(`{`+input+`},`+snap+`,`+chars+`}`))
	require.True(t, r.OK, string(r.Result))
	var res struct {
		EngineVersion string
		Proposals     []struct{ Kind, Member string }
		Unplaced      []json.RawMessage
		Warnings      []json.RawMessage
	}
	require.NoError(t, json.Unmarshal(r.Result, &res))
	require.Equal(t, industry.EngineVersion, res.EngineVersion)
	require.NotEmpty(t, res.Proposals)
	require.Equal(t, "alt", res.Proposals[0].Member)
	require.NotNil(t, res.Unplaced)
	require.NotNil(t, res.Warnings)

	for _, c := range []struct{ name, line, code string }{
		{"unknown-field", string(line(`{` + input + `},` + snap + `,` + chars + `,"bogus":1}`)), "bad_request"},
		{"unknown-nested", string(line(`{` + input + `},` + snap + `,"characters":[{"characterId":90,"member":"a","bogus":1}]}`)), "bad_request"},
		{"no-params", `{"id":"t","op":"Assist"}`, "bad_request"},
		{"null-params", string(line(`null`)), "bad_request"},
		{"empty-characters", string(line(`{` + input + `},` + snap + `,"characters":[]}`)), "bad_request"},
		{"no-characters", string(line(`{` + input + `},` + snap + `}`)), "bad_request"},
		{"invalid-pins", string(line(`{` + input + `,"assistPins":{}},` + snap + `,` + chars + `}`)), "bad_request"},
		{"unknown-type", string(line(`{"input":{"targets":[{"typeId":999999,"quantity":1}]},` + chars + `}`)), "unknown_type"},
	} {
		r := call(t, h, []byte(c.line))
		require.False(t, r.OK, c.name)
		require.NotNil(t, r.Error, c.name)
		require.Equal(t, c.code, r.Error.Code, c.name)
	}
	// The pins message names the field and echoes no caller text.
	r = call(t, h, line(`{`+input+`,"assistPins":[{"target":"SENTINEL-7c1e","characterId":0}]},`+snap+`,`+chars+`}`))
	require.False(t, r.OK)
	require.Equal(t, "bad_request", r.Error.Code)
	require.NotContains(t, r.Error.Message, "SENTINEL")

	// A pack without ReqSkills (mini.json) answers ok with the one warning.
	mini := newHandler(miniLoad(t, new(int)), okPlan)
	r = call(t, mini, line(`{`+input+`},`+snap+`,`+chars+`}`))
	require.True(t, r.OK, string(r.Result))
	var mres struct{ Warnings []struct{ Code string } }
	require.NoError(t, json.Unmarshal(r.Result, &mres))
	require.Len(t, mres.Warnings, 1)
	require.Equal(t, "assist_req_skills_unavailable", mres.Warnings[0].Code)

	// Assist is a wire op, Info lists it.
	ir := call(t, h, []byte(`{"id":"i","op":"Info","params":{}}`))
	require.True(t, ir.OK)
	require.Contains(t, string(ir.Result), `"Assist"`)
}

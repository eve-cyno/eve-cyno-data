// Command industry-wasm is the M0 spike bridge for the industry engine: one
// JSON request line in, one JSON response line out. The same handle runs
// natively (main_other.go) and as js/wasm (main_js.go).
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"sync"

	"eve-cyno.dev/go/data/industry"
	"eve-cyno.dev/go/data/industry/embedded"
)

// errNoPack is returned by the default loader when the pack is not embedded.
var errNoPack = errors.New("industry: pack not embedded; build with -tags industrypack")

// defaultLoad loads the embedded pack.
func defaultLoad() (*industry.Data, error) {
	if len(embedded.Pack) == 0 {
		return nil, errNoPack
	}
	return industry.LoadPack(embedded.Pack)
}

// handler answers request lines. The pack loader and the plan function are
// injected; a failed or panicking load is not cached, so the next call retries.
type handler struct {
	load func() (*industry.Data, error)
	plan planFunc

	mu   sync.Mutex
	data *industry.Data
}

// planFunc is the shape of industry.Plan.
type planFunc func(*industry.Data, industry.PlanInput, industry.Snapshots) (*industry.PlanResult, error)

// planParams is the params of a Plan request: the plan input, plus the
// optional snapshots of the user's assets beside its fields. A request
// without "snapshots" is the format of before and plans against no assets.
type planParams struct {
	industry.PlanInput
	Snapshots industry.Snapshots `json:"snapshots"`
}

func newHandler(load func() (*industry.Data, error), plan planFunc) *handler {
	return &handler{load: load, plan: plan}
}

// pack returns the loaded pack, loading it under the mutex on first use. The
// deferred unlock also runs when load panics.
func (h *handler) pack() (*industry.Data, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.data != nil {
		return h.data, nil
	}
	d, err := h.load()
	if err != nil {
		return nil, err
	}
	if d == nil {
		return nil, errors.New("industry: loader returned no pack")
	}
	h.data = d
	return d, nil
}

type request struct {
	ID     string          `json:"id"`
	Op     string          `json:"op"`
	Params json.RawMessage `json:"params"`
}

type errBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type response struct {
	ID     string   `json:"id"`
	OK     bool     `json:"ok"`
	Result any      `json:"result,omitempty"`
	Error  *errBody `json:"error,omitempty"`
}

func fail(id, code, msg string) []byte {
	b, err := json.Marshal(response{ID: id, Error: &errBody{Code: code, Message: msg}})
	if err != nil {
		return []byte(`{"id":"","ok":false,"error":{"code":"internal","message":"encode failed"}}`)
	}
	return b
}

func succeed(id string, result any) []byte {
	// Result must be present even when empty, so it is marshalled apart.
	raw, err := json.Marshal(result)
	if err != nil {
		return fail(id, "internal", "result encoding failed")
	}
	idj, _ := json.Marshal(id)
	var out bytes.Buffer
	out.WriteString(`{"id":`)
	out.Write(idj)
	out.WriteString(`,"ok":true,"result":`)
	out.Write(raw)
	out.WriteByte('}')
	return out.Bytes()
}

// handle answers one request line with one response line (no newline). It
// never panics.
func (h *handler) handle(line []byte) (out []byte) {
	id := ""
	defer func() {
		if recover() != nil {
			out = fail(id, "internal", "internal error")
		}
	}()
	var req request
	if err := json.Unmarshal(line, &req); err != nil {
		return fail("", "bad_request", "request is not valid JSON")
	}
	id = req.ID
	d, err := h.pack()
	if err != nil {
		return fail(id, "internal", "pack load failed")
	}
	switch req.Op {
	case "Info":
		return succeed(id, info(d))
	case "Rigs":
		var p struct {
			TypeIDs []int32 `json:"typeIds"`
		}
		if err := strict(req.Params, &p); err != nil {
			return fail(id, "bad_request", "rigs params are invalid")
		}
		return succeed(id, rigs(d, p.TypeIDs))
	case "Plan":
		var in planParams
		if err := strict(req.Params, &in); err != nil {
			return fail(id, "bad_request", "plan params are invalid")
		}
		res, err := h.plan(d, in.PlanInput, in.Snapshots)
		if err != nil {
			return mapErr(id, err)
		}
		return succeed(id, res)
	default:
		return fail(id, "unknown_op", "unknown op")
	}
}

func strict(raw json.RawMessage, v any) error {
	if len(raw) == 0 {
		return errors.New("missing params")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func mapErr(id string, err error) []byte {
	switch {
	// An unknown target type is both a bad input and an unknown type; the
	// code the plugin sees is unknown_type, so that case comes first.
	case errors.Is(err, industry.ErrUnknownType):
		return fail(id, "unknown_type", err.Error())
	case errors.Is(err, industry.ErrBadInput):
		return fail(id, "bad_request", err.Error())
	case errors.Is(err, industry.ErrCycle):
		return fail(id, "cycle", err.Error())
	}
	return fail(id, "internal", "plan failed")
}

func info(d *industry.Data) any {
	w := d.LoadWarnings()
	if w == nil {
		w = []string{}
	}
	return struct {
		EngineVersion string             `json:"engineVersion"`
		SDEBuild      string             `json:"sdeBuild"`
		PackSHA256    string             `json:"packSha256"`
		PackFormat    int                `json:"packFormat"`
		Rules         industry.PlanRules `json:"rules"`
		LoadWarnings  []string           `json:"loadWarnings"`
	}{industry.EngineVersion, d.SDEBuild(), d.SHA256(), d.Format(),
		industry.Rules(), w}
}

type rigRow struct {
	TypeID   int32               `json:"typeId"`
	Activity int8                `json:"activity"`
	Rigs     []industry.RigMatch `json:"rigs"`
}

func rigs(d *industry.Data, ids []int32) []rigRow {
	out := make([]rigRow, 0, len(ids))
	for _, id := range ids {
		row := rigRow{TypeID: id, Rigs: []industry.RigMatch{}}
		if p, ok := d.Producer(id); ok {
			row.Activity = p.Activity
			if m := d.ApplicableRigs(id, p.Activity); m != nil {
				row.Rigs = m
			}
		}
		out = append(out, row)
	}
	return out
}

// reqID reads the id of a request line for log output; "?" when unreadable.
func reqID(line []byte) string {
	var h struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(line, &h) != nil || h.ID == "" {
		return "?"
	}
	return h.ID
}

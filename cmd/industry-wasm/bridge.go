// Command industry-wasm is the bridge between the industry engine and its
// callers: one JSON request line in, one JSON response line out. The same
// handle runs natively (main_other.go) and as js/wasm (main_js.go).
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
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
	// track is industry.Track unless a test injects another.
	track trackFunc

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

// trackFunc is the shape of industry.Track.
type trackFunc func(*industry.Data, industry.TrackInput) (*industry.TrackResult, error)

func newHandler(load func() (*industry.Data, error), plan planFunc) *handler {
	return &handler{load: load, plan: plan, track: industry.Track}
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
	ID     json.RawMessage `json:"id"`
	Op     string          `json:"op"`
	Params json.RawMessage `json:"params"`
}

type errBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type response struct {
	ID     json.RawMessage `json:"id"`
	OK     bool            `json:"ok"`
	Result any             `json:"result,omitempty"`
	Error  *errBody        `json:"error,omitempty"`
}

// emptyID is the id token of a request that carried none.
const emptyID = `""`

func fail(id, code, msg string) []byte {
	b, err := json.Marshal(response{ID: json.RawMessage(id), Error: &errBody{Code: code, Message: msg}})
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
	var out bytes.Buffer
	out.WriteString(`{"id":`)
	out.WriteString(id)
	out.WriteString(`,"ok":true,"result":`)
	out.Write(raw)
	out.WriteByte('}')
	return out.Bytes()
}

// handle answers one request line with one response line (no newline). It
// never panics.
func (h *handler) handle(line []byte) (out []byte) {
	id := emptyID
	defer func() {
		if recover() != nil {
			out = fail(id, "internal", "internal error")
		}
	}()
	var req request
	if err := json.Unmarshal(line, &req); err != nil {
		return fail(id, "bad_request", "request is not valid JSON")
	}
	var idErr bool
	if id, idErr = idToken(req.ID); idErr {
		return fail(emptyID, "bad_request", "id must be a string or a number")
	}
	d, err := h.pack()
	if err != nil {
		return fail(id, "internal", "pack load failed")
	}
	switch req.Op {
	case "Info":
		return succeed(id, industry.Info(d))
	case "Catalog":
		// Params are optional: no params, or null, is the whole catalog.
		var in industry.CatalogInput
		if len(req.Params) > 0 && string(bytes.TrimSpace(req.Params)) != "null" {
			if err := strict(req.Params, &in); err != nil {
				return fail(id, "bad_request", paramsMsg("catalog", err))
			}
		}
		return succeed(id, industry.Catalog(d, in))
	case "Search":
		var in industry.SearchInput
		if err := strict(req.Params, &in); err != nil {
			return fail(id, "bad_request", paramsMsg("search", err))
		}
		hits, err := industry.Search(d, in)
		if err != nil {
			return mapErr(id, err)
		}
		return succeed(id, hits)
	case "Recipe":
		var in industry.RecipeInput
		if err := strict(req.Params, &in); err != nil {
			return fail(id, "bad_request", paramsMsg("recipe", err))
		}
		res, err := industry.Recipe(d, in)
		if err != nil {
			return mapErr(id, err)
		}
		return succeed(id, res)
	case "Plan":
		var in planParams
		if err := strict(req.Params, &in); err != nil {
			return fail(id, "bad_request", paramsMsg("plan", err))
		}
		res, err := h.plan(d, in.PlanInput, in.Snapshots)
		if err != nil {
			return mapErr(id, err)
		}
		return succeed(id, res)
	case "FacilityTerms":
		var in industry.FacilityTermsInput
		if err := strict(req.Params, &in); err != nil {
			return fail(id, "bad_request", paramsMsg("facilityTerms", err))
		}
		res, err := industry.FacilityTermsOp(d, in)
		if err != nil {
			return mapErr(id, err)
		}
		return succeed(id, res)
	case "Track":
		// The params are the TrackInput itself, decoded as strictly as Plan.
		var in industry.TrackInput
		if err := strict(req.Params, &in); err != nil {
			return fail(id, "bad_request", paramsMsg("track", err))
		}
		res, err := h.track(d, in)
		if err != nil {
			return mapErr(id, err)
		}
		return succeed(id, res)
	case "Assist":
		// The params are the AssistInput itself, decoded as strictly as Plan.
		var in industry.AssistInput
		if err := strict(req.Params, &in); err != nil {
			return fail(id, "bad_request", paramsMsg("assist", err))
		}
		res, err := industry.Assist(d, in)
		if err != nil {
			return mapErr(id, err)
		}
		return succeed(id, res)
	default:
		return fail(id, "unknown_op", "unknown op")
	}
}

// idToken returns the id as the JSON token to echo: a string is re-encoded, a
// number is kept as the caller wrote it, a missing or null id is "". Any other
// type is a bad id.
func idToken(raw json.RawMessage) (token string, bad bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return emptyID, false
	}
	switch c := raw[0]; {
	case c == '"':
		var v string
		if json.Unmarshal(raw, &v) != nil {
			return emptyID, true
		}
		b, _ := json.Marshal(v)
		return string(b), false
	case c == '-' || (c >= '0' && c <= '9'):
		return string(raw), false
	}
	return emptyID, true
}

var safeFieldName = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)

// paramsMsg is the message for invalid params. An unknown field is named only
// when its name is short and plain; no other caller text is echoed.
func paramsMsg(op string, err error) string {
	base := op + " params are invalid"
	const pre = "json: unknown field "
	msg := err.Error()
	if !strings.HasPrefix(msg, pre) {
		return base
	}
	name := strings.Trim(strings.TrimPrefix(msg, pre), `"`)
	if strings.TrimPrefix(msg, pre) != `"`+name+`"` || !safeFieldName.MatchString(name) {
		return base + ": unknown field"
	}
	return base + ": unknown field " + name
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

// reqID reads the id of a request line for log output; "?" when unreadable.
func reqID(line []byte) string {
	var h struct {
		ID json.RawMessage `json:"id"`
	}
	if json.Unmarshal(line, &h) != nil {
		return "?"
	}
	id, bad := idToken(h.ID)
	if bad || id == emptyID {
		return "?"
	}
	return strings.Trim(id, `"`)
}

package main

import (
	"encoding/json"
	"errors"
	"flag"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
)

var update = flag.Bool("update", false, "rewrite the envelope shape golden")

// envelopePath is beside the engine's shape goldens (industry/doc.go).
const envelopePath = "../../industry/testdata/goldens/shapes/envelope.json"

// TestShapesFrozenEnvelope pins the line-protocol envelope (unchanged since 1.0.0): the keys
// of a success and of an error response, and the error code of every error
// path (bad_request, unknown_op, unknown_type, cycle, internal). The message
// text and the result are not frozen, so they are replaced by placeholders.
// A changed file needs -update and, for a removed or renamed key or code, a
// major version bump.
func TestShapesFrozenEnvelope(t *testing.T) {
	h := newHandler(miniLoad(t, new(int)), okPlan)
	cycle := newHandler(miniLoad(t, new(int)), func(*industry.Data, industry.PlanInput, industry.Snapshots) (*industry.PlanResult, error) {
		return nil, errors.Join(industry.ErrCycle)
	})
	broken := newHandler(func() (*industry.Data, error) { return nil, errors.New("no pack") }, okPlan)
	cases := []struct {
		name string
		h    *handler
		line string
	}{
		{"ok", h, `{"id":"s","op":"Search","params":{"text":"mini product"}}`},
		{"bad_request_json", h, `{not json`},
		{"bad_request_params", h, `{"id":"b","op":"Plan","params":{"bogus":1}}`},
		{"unknown_op", h, `{"id":"u","op":"Rigs","params":{"typeIds":[1001]}}`},
		{"unknown_type", h, `{"id":"r","op":"Recipe","params":{"typeId":999999}}`},
		{"cycle", cycle, planLine},
		{"internal", broken, infoLine},
	}
	got := map[string]map[string]any{}
	for _, c := range cases {
		var m map[string]any
		require.NoError(t, json.Unmarshal(c.h.handle([]byte(c.line)), &m), c.name)
		if _, ok := m["result"]; ok {
			m["result"] = "RESULT"
		}
		if e, ok := m["error"].(map[string]any); ok {
			e["message"] = "TEXT"
		}
		got[c.name] = m
	}
	raw, err := json.MarshalIndent(got, "", "  ")
	require.NoError(t, err)
	raw = append(raw, '\n')
	if *update {
		require.NoError(t, os.WriteFile(envelopePath, raw, 0o644))
		return
	}
	want, err := os.ReadFile(envelopePath)
	require.NoError(t, err, "missing %s: run with -update", envelopePath)
	require.Equal(t, string(want), string(raw), "the envelope changed: a removed or renamed key or code is a major version bump")
}

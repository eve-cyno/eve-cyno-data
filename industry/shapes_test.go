package industry_test

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
)

// update rewrites golden files: the API shapes here and, with -tags
// industrypack, the layer 7 plans (oracle_layer7_test.go).
var update = flag.Bool("update", false, "rewrite the golden files (API shapes; layer 7 plans with -tags industrypack)")

// shapesDir holds the frozen JSON shapes of the 1.0 API (doc.go).
const shapesDir = "testdata/goldens/shapes"

// fill sets every exported field reachable from v to a non-zero value: numbers
// to 1, strings to "s", booleans to true, a slice to one element, a map to one
// entry, a pointer to a filled value. Its JSON is the "full" shape: every
// field name, omitempty ones included. depth stops a recursive type.
func fill(t *testing.T, v reflect.Value, depth int) {
	t.Helper()
	if depth > 10 {
		return
	}
	if v.Type() == reflect.TypeFor[json.RawMessage]() {
		// A carried field: opaque JSON the engine passes through.
		v.SetBytes([]byte(`{"carried":true}`))
		return
	}
	if v.Type() == reflect.TypeFor[industry.NodeKey]() {
		v.Set(reflect.ValueOf(industry.NodeKey{Type: 1, Activity: 1}))
		return
	}
	switch v.Kind() {
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(1)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(1)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(1)
	case reflect.String:
		v.SetString("s")
	case reflect.Pointer:
		p := reflect.New(v.Type().Elem())
		fill(t, p.Elem(), depth+1)
		v.Set(p)
	case reflect.Slice:
		s := reflect.MakeSlice(v.Type(), 1, 1)
		fill(t, s.Index(0), depth+1)
		v.Set(s)
	case reflect.Array:
		for i := range v.Len() {
			fill(t, v.Index(i), depth+1)
		}
	case reflect.Map:
		m := reflect.MakeMap(v.Type())
		k := reflect.New(v.Type().Key()).Elem()
		fill(t, k, depth+1)
		e := reflect.New(v.Type().Elem()).Elem()
		fill(t, e, depth+1)
		m.SetMapIndex(k, e)
		v.Set(m)
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				fill(t, v.Field(i), depth+1)
			}
		}
	default:
		t.Fatalf("fill: %s has kind %s, which a wire type must not use", v.Type(), v.Kind())
	}
}

// shape is the zero and the full JSON of a wire type.
func shape[T any](t *testing.T) map[string]json.RawMessage {
	t.Helper()
	var zero, full T
	fill(t, reflect.ValueOf(&full).Elem(), 0)
	z, err := json.Marshal(zero)
	require.NoError(t, err)
	f, err := json.Marshal(full)
	require.NoError(t, err)
	return map[string]json.RawMessage{"zero": z, "full": f}
}

// inputShape is shape for an input type, and checks that the full JSON
// decodes strictly back to the same value: every frozen name is accepted.
func inputShape[T any](t *testing.T) map[string]json.RawMessage {
	t.Helper()
	s := shape[T](t)
	var back T
	dec := json.NewDecoder(bytes.NewReader(s["full"]))
	dec.DisallowUnknownFields()
	require.NoError(t, dec.Decode(&back), "%T", back)
	again, err := json.Marshal(back)
	require.NoError(t, err)
	require.JSONEq(t, string(s["full"]), string(again), "%T does not round-trip", back)
	return s
}

func miniPack(t *testing.T, name string) *industry.Data {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, err = zw.Write(raw)
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	d, err := industry.LoadPack(buf.Bytes())
	require.NoError(t, err)
	return d
}

// sentinels says which exported error sentinels err matches.
func sentinels(err error) map[string]bool {
	return map[string]bool{
		"ErrBadInput":    errors.Is(err, industry.ErrBadInput),
		"ErrUnknownType": errors.Is(err, industry.ErrUnknownType),
		"ErrCycle":       errors.Is(err, industry.ErrCycle),
		"ErrPackFormat":  errors.Is(err, industry.ErrPackFormat),
	}
}

// TestShapesFrozen pins the JSON names of every op's input and output (spec
// §5.2, doc.go): the zero value and a value with every field set, for Plan
// (input, snapshots, result), Info, Catalog, Search and Recipe, plus which
// error sentinel each error path returns (the bridge maps them to the
// envelope codes; cmd/industry-wasm TestShapesFrozenEnvelope pins those). A
// changed file needs -update and, for a removed or renamed name, a major
// version bump.
func TestShapesFrozen(t *testing.T) {
	require.Equal(t, "1.0.0", industry.EngineVersion)
	d := miniPack(t, "mini.json")

	_, planErr := industry.Plan(d, industry.PlanInput{}, industry.Snapshots{})
	_, unknownErr := industry.Plan(d, industry.PlanInput{Targets: industry.TargetInputs(industry.Target{TypeID: 999999, Quantity: 1})}, industry.Snapshots{})
	// A recipe cycle is ErrCycle from Expand; Plan reports it as the blocking
	// recipe_cycle warning instead and returns no error.
	cyc := miniPack(t, "mini-cycle.json")
	cycTarget := []industry.Target{{TypeID: 1, Quantity: 1}}
	_, cycleErr := industry.Expand(cyc, cycTarget, industry.ExpandOptions{})
	cycPlan, err := industry.Plan(cyc, industry.PlanInput{Targets: industry.TargetInputs(cycTarget...),
		Manufacturing: industry.Facility{Security: "null"}, Reactions: industry.Facility{Security: "null"}}, industry.Snapshots{})
	require.NoError(t, err)
	var cycCodes []string
	for _, w := range cycPlan.Warnings {
		cycCodes = append(cycCodes, w.Code+":"+w.Severity)
	}
	_, recipeErr := industry.Recipe(d, industry.RecipeInput{TypeID: 999999})
	_, searchErr := industry.Search(d, industry.SearchInput{Text: "mini", Kind: "nope"})
	var fmtPack bytes.Buffer
	zw := gzip.NewWriter(&fmtPack)
	_, err = zw.Write([]byte(`{"Format":99,"SDEBuild":"x"}`))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	_, packErr := industry.LoadPack(fmtPack.Bytes())
	for _, e := range []error{planErr, unknownErr, cycleErr, recipeErr, searchErr, packErr} {
		require.Error(t, e)
	}

	files := map[string]any{
		"plan.json": map[string]any{
			"input":     inputShape[industry.PlanInput](t),
			"snapshots": inputShape[industry.Snapshots](t),
			"result":    shape[industry.PlanResult](t),
		},
		"info.json": map[string]any{
			"result": shape[industry.InfoResult](t),
			"mini":   industry.Info(d),
		},
		"catalog.json": map[string]any{
			"input":  inputShape[industry.CatalogInput](t),
			"result": shape[industry.CatalogResult](t),
		},
		// Search answers an array of hits.
		"search.json": map[string]any{
			"input": inputShape[industry.SearchInput](t),
			"hit":   shape[industry.SearchHit](t),
		},
		"recipe.json": map[string]any{
			"input":  inputShape[industry.RecipeInput](t),
			"result": shape[industry.RecipeResult](t),
		},
		// The warning-code registry with its severities: a code may be added,
		// never removed or given another severity within 1.x.
		"warnings.json": industry.WarningSeverities(),
		"errors.json": map[string]any{
			"plan_no_targets":   sentinels(planErr),
			"plan_unknown_type": sentinels(unknownErr),
			"expand_cycle":      sentinels(cycleErr),
			"plan_cycle":        map[string]any{"error": false, "warnings": cycCodes},
			"recipe_unknown_id": sentinels(recipeErr),
			"search_bad_kind":   sentinels(searchErr),
			"loadpack_format":   sentinels(packErr),
		},
	}
	for name, v := range files {
		got, err := json.MarshalIndent(v, "", "  ")
		require.NoError(t, err)
		got = append(got, '\n')
		path := filepath.Join(shapesDir, name)
		if *update {
			require.NoError(t, os.MkdirAll(shapesDir, 0o755))
			require.NoError(t, os.WriteFile(path, got, 0o644))
			continue
		}
		want, err := os.ReadFile(path)
		require.NoError(t, err, "missing %s: run with -update", path)
		require.Equal(t, string(want), string(got), "%s changed: a renamed or removed name is a major version bump (doc.go)", name)
	}
}

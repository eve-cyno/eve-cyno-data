//go:build industrypack

package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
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
	require.Len(t, order, 45)
	return out
}

func TestRealHandleErrorsAndRecovers(t *testing.T) {
	ls := readLines(t)
	h := realHandler()
	for _, c := range []struct{ id, code string }{
		{"bad-json", "bad_request"}, {"unknown-op", "unknown_op"},
		{"unknown-type", "unknown_type"}, {"zero-qty", "bad_request"},
		{"rigs-removed", "unknown_op"},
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
		Rules                               industry.PlanRules
		LoadWarnings                        []string
	}
	require.NoError(t, json.Unmarshal(r.Result, &info))
	require.Equal(t, industry.EngineVersion, info.EngineVersion)
	require.Equal(t, industry.Rules(), info.Rules)
	require.Equal(t, int64(100_000), info.Rules.MaxJobsPerNode)
	require.Equal(t, int64(1_000_000_000_000_000), info.Rules.MaxDemand)
	require.NotEmpty(t, info.PackSha256)
	require.NotNil(t, info.LoadWarnings)

	// The Rigs op is gone; Catalog answers for rig ids, unknown ones apart.
	r = call(t, h, ls["catalog-rigs"])
	require.True(t, r.OK)
	var cat struct {
		Rigs    []struct{ TypeID int32 }
		Unknown []int32
	}
	require.NoError(t, json.Unmarshal(r.Result, &cat))
	require.Len(t, cat.Rigs, 1)
	require.Equal(t, int32(37146), cat.Rigs[0].TypeID)
	require.Equal(t, []int32{999999999}, cat.Unknown)

	r = call(t, h, ls["avatar-pi-bought"])
	require.True(t, r.OK)
	require.Equal(t, string(h.handle(ls["avatar-pi-bought"])), string(h.handle(ls["avatar-pi-bought"])))
}

// Well-formed input the plan cannot carry out answers ok with blocking
// warnings and incomplete totals, never an error (ruling 1).
func TestRealHandleBlockingLines(t *testing.T) {
	skipIfBuildMoved(t)
	ls := readLines(t)
	h := realHandler()
	for _, c := range []struct {
		id    string
		codes []string
		typ   int32 // a type that must carry a blocking warning
	}{
		{"avatar-job-limit", []string{"job_limit"}, 11567},
		{"avatar-huge", []string{"demand_implausible", "int64_overflow"}, 34},
		{"recipe-cycle", []string{"recipe_cycle"}, 12238},
	} {
		r := call(t, h, ls[c.id])
		require.True(t, r.OK, c.id)
		var res industry.PlanResult
		require.NoError(t, json.Unmarshal(r.Result, &res), c.id)
		require.True(t, res.Totals.Incomplete, c.id)
		codes := map[string]bool{}
		onTyp := false
		for _, w := range res.Warnings {
			if w.Severity == industry.SeverityBlocking {
				codes[w.Code] = true
				onTyp = onTyp || w.TypeID == c.typ
			}
		}
		require.Len(t, codes, len(c.codes), "%s: %v", c.id, codes)
		for _, code := range c.codes {
			require.True(t, codes[code], "%s: %s", c.id, code)
		}
		require.True(t, onTyp, c.id)
	}
}

func TestRealHandleRecoversPanic(t *testing.T) {
	ls := readLines(t)
	boom := true
	h := newHandler(defaultLoad, func(d *industry.Data, in industry.PlanInput, s industry.Snapshots) (*industry.PlanResult, error) {
		if boom {
			panic("boom")
		}
		return industry.Plan(d, in, s)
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
	h := newHandler(defaultLoad, func(*industry.Data, industry.PlanInput, industry.Snapshots) (*industry.PlanResult, error) {
		return nil, errors.Join(industry.ErrCycle)
	})
	require.Equal(t, "cycle", call(t, h, ls["avatar-pi-bought"]).Error.Code)
}

// Response shapes of Search and Recipe on the real pack.
func TestBridgeOps(t *testing.T) {
	skipIfBuildMoved(t)
	ls := readLines(t)
	h := realHandler()

	r := call(t, h, ls["search-ishtar"])
	require.True(t, r.OK)
	var hits []struct {
		TypeID int32
		Name   string
	}
	require.NoError(t, json.Unmarshal(r.Result, &hits))
	require.NotEmpty(t, hits)
	require.LessOrEqual(t, len(hits), 5)
	require.Equal(t, int32(12005), hits[0].TypeID, "the exact name comes first")
	require.Equal(t, "Ishtar", hits[0].Name)

	r = call(t, h, ls["recipe-ishtar-bp"])
	require.True(t, r.OK)
	var rec struct {
		TypeID     int32
		Blueprint  bool
		Activities []struct {
			Kind        string
			BlueprintID int32
			Seconds     int64
		}
	}
	require.NoError(t, json.Unmarshal(r.Result, &rec))
	require.Equal(t, int32(12006), rec.TypeID)
	require.True(t, rec.Blueprint)
	require.Equal(t, "manufacturing", rec.Activities[0].Kind)
	require.Equal(t, int64(240000), rec.Activities[0].Seconds)
}

// Oracle layer 8, native half: each line of testdata/goldens.ndjson is the
// bridge request for one layer 7 golden input, and its response carries the
// pinned golden plan. oracle/run.sh holds the WASM half (byte equality).
func TestGoldenRequestsCarryGoldenPlans(t *testing.T) {
	skipIfBuildMoved(t)
	d, err := defaultLoad()
	require.NoError(t, err)
	dir := filepath.Join("..", "..", "industry", "testdata", "goldens", d.SDEBuild())
	f, err := os.Open("testdata/goldens.ndjson")
	require.NoError(t, err)
	defer f.Close()
	h := realHandler()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	var names []string
	for sc.Scan() {
		line := append([]byte(nil), sc.Bytes()...)
		var req struct {
			ID     string
			Params json.RawMessage
		}
		require.NoError(t, json.Unmarshal(line, &req))
		name := strings.TrimPrefix(req.ID, "golden-")
		names = append(names, name)
		wantIn, err := os.ReadFile(filepath.Join(dir, name+".input.json"))
		require.NoError(t, err)
		var a, b any
		require.NoError(t, json.Unmarshal(wantIn, &a))
		require.NoError(t, json.Unmarshal(req.Params, &b))
		require.Equal(t, a, b, "%s: request params are the golden input", name)

		r := call(t, h, line)
		require.True(t, r.OK, name)
		var res industry.PlanResult
		require.NoError(t, json.Unmarshal(r.Result, &res), name)
		got, err := json.MarshalIndent(&res, "", "  ")
		require.NoError(t, err)
		want, err := os.ReadFile(filepath.Join(dir, name+".plan.json"))
		require.NoError(t, err)
		require.Equal(t, string(want), string(got)+"\n", "%s: golden plan", name)
	}
	require.NoError(t, sc.Err())
	require.Equal(t, []string{"avatar", "nyx", "revelation", "ishtar", "fermionic"}, names)
}

// TestBridgeFacilityTerms: the FacilityTerms line answers one buildable row
// with a positive manufacturing time on the real pack.
func TestBridgeFacilityTerms(t *testing.T) {
	skipIfBuildMoved(t)
	r := call(t, realHandler(), readLines(t)["facility-terms-ishtar"])
	require.True(t, r.OK, string(r.Result))
	var res struct {
		Rows []struct {
			TypeID   int32
			CanBuild bool
		}
	}
	require.NoError(t, json.Unmarshal(r.Result, &res))
	require.Len(t, res.Rows, 1)
	require.Equal(t, int32(12005), res.Rows[0].TypeID)
	require.True(t, res.Rows[0].CanBuild)
}

// TestBridgeAssistReal: the Assist request lines of the oracle on the real
// pack, each with the outcome it was written for, and the two Plan lines that
// read assignmentUnit, assistPins and busyUntil.
func TestBridgeAssistReal(t *testing.T) {
	skipIfBuildMoved(t)
	ls := readLines(t)
	h := realHandler()
	type assistRes struct {
		Proposals []struct{ Kind, Member string }
		Unplaced  []struct {
			Target  string
			Reasons []struct{ Code string }
		}
		Warnings                []struct{ Code string }
		Finish                  int64
		FinishAll, FinishSingle int64
	}
	runLine := func(id string, line []byte) assistRes {
		r := call(t, h, line)
		require.True(t, r.OK, id)
		var res assistRes
		require.NoError(t, json.Unmarshal(r.Result, &res), id)
		return res
	}
	run := func(id string) assistRes { return runLine(id, ls[id]) }
	unplacedCodes := func(r assistRes) map[string]bool {
		out := map[string]bool{}
		for _, u := range r.Unplaced {
			for _, c := range u.Reasons {
				out[c.Code] = true
			}
		}
		return out
	}
	r := run("assist-ishtar-two")
	require.NotEmpty(t, r.Proposals)
	require.LessOrEqual(t, r.FinishAll, r.FinishSingle)
	// Two equal characters with two slots each: the work is split, so both
	// members get proposals.
	members := map[string]bool{}
	for _, p := range r.Proposals {
		members[p.Member] = true
	}
	require.True(t, members["alpha"] && members["beta"], "members %v", members)
	require.True(t, unplacedCodes(r)["no_skill"])
	require.True(t, unplacedCodes(run("assist-no-skill"))["no_skill"])
	r = run("assist-no-pool")
	require.Empty(t, r.Proposals)
	require.True(t, unplacedCodes(r)["no_pool"])
	// A pool saturated by busyUntil still places work, later: every slot of
	// the one character frees at 259200, so against the same input without
	// busyUntil the assigned schedules shift by exactly 259200 and the
	// unlimited-slot Finish does not move.
	r = run("assist-busy")
	require.NotEmpty(t, r.Proposals)
	var busyLine map[string]any
	require.NoError(t, json.Unmarshal(ls["assist-busy"], &busyLine))
	snaps := busyLine["params"].(map[string]any)["snapshots"].(map[string]any)
	require.Contains(t, snaps, "busyUntil")
	delete(snaps, "busyUntil")
	freeLine, err := json.Marshal(busyLine)
	require.NoError(t, err)
	free := runLine("assist-busy-free", freeLine)
	require.NotEmpty(t, free.Proposals)
	require.Equal(t, free.Finish, r.Finish)
	require.Equal(t, free.FinishAll+259200, r.FinishAll)
	require.Equal(t, free.FinishSingle+259200, r.FinishSingle)
	r = run("assist-pin-delayed")
	require.Len(t, r.Warnings, 1)
	require.Equal(t, "assist_pin_delayed", r.Warnings[0].Code)
	for id, msg := range map[string]string{"assist-bad-pins": "assistPins", "assist-empty-characters": "characters"} {
		resp := call(t, h, ls[id])
		require.False(t, resp.OK, id)
		require.Equal(t, "bad_request", resp.Error.Code, id)
		require.Contains(t, resp.Error.Message, msg, id)
	}
	for _, id := range []string{"plan-assignment-unit", "plan-assist-pins"} {
		resp := call(t, h, ls[id])
		require.True(t, resp.OK, id)
		var res industry.PlanResult
		require.NoError(t, json.Unmarshal(resp.Result, &res), id)
		assigned := 0
		for _, j := range res.Jobs {
			if j.CharacterID != 0 {
				assigned++
			}
		}
		require.NotZero(t, assigned, id)
		for _, w := range res.Warnings {
			require.NotEqual(t, "input_not_used", w.Code, id)
			require.NotEqual(t, "assignment_key_unknown", w.Code, id)
		}
	}
}

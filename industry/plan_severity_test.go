package industry

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// emittedCodes scans the non-test files of the package for every warning code
// the engine can emit: the first string argument of warns.add and block, the
// code field of a blockErr literal, and every warn* constant (the facility
// term codes, which reach warns.add as a variable).
func emittedCodes(t *testing.T) map[string]string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	out := map[string]string{}
	lit := func(e ast.Expr) (string, bool) {
		bl, ok := e.(*ast.BasicLit)
		if !ok || bl.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(bl.Value)
		return s, err == nil
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		af, err := parser.ParseFile(token.NewFileSet(), f, nil, 0)
		require.NoError(t, err)
		ast.Inspect(af, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.CallExpr:
				name := ""
				switch fn := x.Fun.(type) {
				case *ast.SelectorExpr:
					name = fn.Sel.Name
				case *ast.Ident:
					name = fn.Name
				}
				if (name == "add" || name == "block") && len(x.Args) > 0 {
					first := x.Args[0]
					if name == "add" && len(x.Args) != 4 {
						return true
					}
					if s, ok := lit(first); ok {
						out[s] = f
					}
				}
			case *ast.KeyValueExpr:
				if id, ok := x.Key.(*ast.Ident); ok && id.Name == "code" {
					if s, ok := lit(x.Value); ok {
						out[s] = f
					}
				}
			case *ast.ValueSpec:
				for i, id := range x.Names {
					if strings.HasPrefix(id.Name, "warn") && i < len(x.Values) {
						if s, ok := lit(x.Values[i]); ok {
							out[s] = f
						}
					}
				}
			}
			return true
		})
	}
	return out
}

// Every code the engine emits has a severity, and every severity is one of the
// three on the wire.
func TestWarningRegistryCoversEmittedCodes(t *testing.T) {
	codes := emittedCodes(t)
	for _, c := range []string{"job_limit", "int64_overflow", "rig_overlap", "structure_unknown",
		"price_missing", "research_invalid", "confidence_unreachable", "rig_unknown"} {
		require.Contains(t, codes, c, "the source scan misses a known code")
	}
	for c, f := range codes {
		_, ok := warningSeverity[c]
		require.True(t, ok, "code %q (%s) has no severity in warningSeverity", c, f)
	}
	for c, s := range warningSeverity {
		require.Contains(t, []string{SeverityInfo, SeverityWarn, SeverityBlocking}, s, c)
	}
}

// The severities the coordinator ruled; a warning gets its severity from its
// code, not from the call site.
func TestWarningSeverityByCode(t *testing.T) {
	want := map[string]string{
		"structure_unknown": SeverityInfo, "slots_short": SeverityInfo,
		"job_limit": SeverityBlocking, "int64_overflow": SeverityBlocking,
		"demand_implausible": SeverityBlocking, "recipe_cycle": SeverityBlocking,
		"research_invalid": SeverityBlocking, "research_overflow": SeverityBlocking,
		"confidence_unreachable":  SeverityBlocking,
		"sov_upgrade_unconfirmed": SeverityWarn, "rig_overlap": SeverityWarn,
		"price_missing": SeverityWarn, "rule_unverified": SeverityWarn,
	}
	for c, s := range want {
		require.Equal(t, s, warningSeverity[c], c)
	}
	w := warnSet{}
	w.add("structure_unknown", 5, "", "x")
	w.add("job_limit", 6, "", "y")
	w.add("rig_overlap", 7, "", "z")
	got := w.sorted()
	require.Len(t, got, 3)
	sev := map[string]string{}
	for _, x := range got {
		sev[x.Code] = x.Severity
	}
	require.Equal(t, map[string]string{"structure_unknown": "info", "job_limit": "blocking", "rig_overlap": "warn"}, sev)
}

func TestWarnSetUnknownCodePanics(t *testing.T) {
	require.Panics(t, func() { warnSet{}.add("no_such_code", 0, "", "") })
}

// The severity field is on the wire for every warning, also a plain one.
func TestSeverityAlwaysOnTheWire(t *testing.T) {
	b, err := json.Marshal(PlanWarning{Code: "rig_overlap", Severity: SeverityWarn})
	require.NoError(t, err)
	require.Contains(t, string(b), `"severity":"warn"`)
	b, err = json.Marshal(PlanWarning{Code: "x"})
	require.NoError(t, err)
	require.Contains(t, string(b), `"severity":""`)
}

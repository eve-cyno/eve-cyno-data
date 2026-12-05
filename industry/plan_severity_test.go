package industry

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// forwardedCodes are the only places a code reaches warns.add, block or the
// facility-term warning set as something other than a string literal or a
// warn* identifier: "file: enclosing function: expression". Each forwards codes that are scanned
// where they are made (be.code from block, w from the Terms.Warnings, whose
// keys must be warn* identifiers, checked below).
var forwardedCodes = map[string]bool{
	"plan_decide.go: decideNodes: be.code":   true,
	"plan_jobs.go: termWarnings: w":          true,
	"ops.go: facilityTermsRow: be.code":      true,
	"rigs.go: FacilityTermsOpt: w":           true,
	"plan_assign.go: assignWarnings: n.code": true,
}

// emittedCodes scans the non-test files of the package for every warning code
// the engine can emit: the first argument of warns.add and block, the code
// field of a blockErr literal, and every warn* constant (the facility term
// codes). It fails the test when a code reaches add or block, or the warn set
// of the facility terms, in a form it cannot read: a first argument that is
// not a string literal and not in forwardedCodes, or a warn[...] = true whose
// key is not a warn* identifier (or a forwarded one). Every code that reaches
// warns.add through Terms.Warnings is made by such an assignment, so a const
// not named warn* cannot slip in.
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
		for _, decl := range af.Decls {
			fn := ""
			if fd, ok := decl.(*ast.FuncDecl); ok {
				fn = fd.Name.Name
			}
			ast.Inspect(decl, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.AssignStmt:
					for i, l := range x.Lhs {
						ix, ok := l.(*ast.IndexExpr)
						if !ok || i >= len(x.Rhs) {
							continue
						}
						if m, ok := ix.X.(*ast.Ident); !ok || m.Name != "warn" {
							continue
						}
						key := types.ExprString(ix.Index)
						id, isIdent := ix.Index.(*ast.Ident)
						if !(isIdent && strings.HasPrefix(id.Name, "warn")) && !forwardedCodes[f+": "+fn+": "+key] {
							t.Errorf("%s: warn[%s] is not a warn* identifier; name the code as a warn* constant", f, key)
						}
					}
				case *ast.CallExpr:
					name := ""
					switch callee := x.Fun.(type) {
					case *ast.SelectorExpr:
						name = callee.Sel.Name
					case *ast.Ident:
						name = callee.Name
					}
					if (name == "add" || name == "addNode" || name == "block") && len(x.Args) > 0 {
						first := x.Args[0]
						if (name == "add" && len(x.Args) != 4) || (name == "addNode" && len(x.Args) != 5) {
							return true
						}
						if s, ok := lit(first); ok {
							out[s] = f
						} else if !forwardedCodes[f+": "+fn+": "+types.ExprString(first)] {
							t.Errorf("%s: %s(%s, ...) has a code that is not a string literal; use a literal", f, name, types.ExprString(first))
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
	}
	return out
}

// The planner asks for facility terms in one place only: planner.facilityTerms,
// which passes the plan's rig overlap setting and records the rig rules. A
// call to Data.FacilityTerms or FacilityTermsOpt anywhere else in the
// non-test plan_*.go files would skip both.
func TestFacilityTermsOnlyThroughHelper(t *testing.T) {
	files, err := filepath.Glob("plan_*.go")
	require.NoError(t, err)
	require.NotEmpty(t, files)
	helperCalls := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		af, err := parser.ParseFile(token.NewFileSet(), f, nil, 0)
		require.NoError(t, err)
		for _, decl := range af.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			ast.Inspect(fd, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				switch sel.Sel.Name {
				case "FacilityTerms", "FacilityTermsOpt":
					if fd.Name.Name != "facilityTerms" {
						t.Errorf("%s: %s calls %s; go through planner.facilityTerms", f, fd.Name.Name, sel.Sel.Name)
					}
				case "facilityTerms":
					helperCalls++
				}
				return true
			})
		}
	}
	require.GreaterOrEqual(t, helperCalls, 4, "the scan no longer sees the helper's call sites")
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
		"confidence_unreachable": SeverityBlocking, "invention_probability_zero": SeverityBlocking,
		"sov_upgrade_unconfirmed": SeverityWarn, "rig_overlap": SeverityWarn,
		"price_missing": SeverityBlocking, "rule_unverified": SeverityWarn,
		"index_missing": SeverityBlocking, "fee_incomplete": SeverityBlocking,
		"adjusted_price_missing": SeverityBlocking,
		"price_top_of_book":      SeverityWarn, "price_depth_short": SeverityWarn,
		"fee_rule_unverified": SeverityWarn, "tax_capped": SeverityWarn,
		"cheapest_unstable": SeverityWarn,
		// the validate pass (T23): the placement rules block, a rig that
		// the product's filter excludes only warns.
		"facility_activity_unsupported": SeverityBlocking, "supercap_requires_sotiyo": SeverityBlocking,
		"capital_requires_35881": SeverityBlocking, "reaction_highsec": SeverityBlocking,
		"rig_filter_excludes": SeverityWarn,
		// T2: a rig factor at or below zero blocks the node (or the fee).
		"rig_factor_nonpositive": SeverityBlocking,
		// T10: a service module the facility lacks blocks the node.
		"service_missing": SeverityBlocking,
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

// Ruling: every warning code that sets Totals.Incomplete is blocking, and every
// blocking code sets it. The scan reads the non-test plan_*.go files, statement
// list by statement list: next to an Incomplete = true, warns.add may take only
// blocking literal codes; a blocking literal code in a list that does not set
// it fails; a block(...) code must be blocking; and the list that forwards
// be.code (decideNodes, the one place a blockErr becomes a warning) must set
// it. Each blocking code must also be one the scan sees emitted, so the table
// cannot carry a dead blocking entry.
func TestIncompleteIffBlocking(t *testing.T) {
	files, err := filepath.Glob("plan_*.go")
	require.NoError(t, err)
	seen := map[string]bool{}
	forwarders := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		af, err := parser.ParseFile(token.NewFileSet(), f, nil, 0)
		require.NoError(t, err)
		for _, decl := range af.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			// call returns the callee name and the call of an expression.
			call := func(e ast.Expr) (string, *ast.CallExpr) {
				c, ok := e.(*ast.CallExpr)
				if !ok {
					return "", nil
				}
				switch callee := c.Fun.(type) {
				case *ast.SelectorExpr:
					return callee.Sel.Name, c
				case *ast.Ident:
					return callee.Name, c
				}
				return "", nil
			}
			// list checks one statement list: its direct statements.
			list := func(stmts []ast.Stmt) {
				sets := false
				for _, s := range stmts {
					as, ok := s.(*ast.AssignStmt)
					if !ok {
						continue
					}
					for i, l := range as.Lhs {
						sel, ok := l.(*ast.SelectorExpr)
						if !ok || sel.Sel.Name != "Incomplete" || i >= len(as.Rhs) {
							continue
						}
						if id, ok := as.Rhs[i].(*ast.Ident); ok && id.Name == "true" {
							sets = true
						}
					}
				}
				for _, s := range stmts {
					es, ok := s.(*ast.ExprStmt)
					if !ok {
						continue
					}
					name, c := call(es.X)
					if !(name == "add" && len(c.Args) == 4) && !(name == "addNode" && len(c.Args) == 5) {
						continue
					}
					bl, isLit := c.Args[0].(*ast.BasicLit)
					if !isLit {
						if types.ExprString(c.Args[0]) == "be.code" {
							forwarders++
							require.True(t, sets, "%s: %s forwards blocking codes without setting Incomplete", f, fd.Name.Name)
						}
						continue
					}
					code, err := strconv.Unquote(bl.Value)
					require.NoError(t, err)
					seen[code] = true
					if sets {
						require.Equal(t, SeverityBlocking, warningSeverity[code], "%s: %s sets Incomplete next to non-blocking code %q", f, fd.Name.Name, code)
					} else {
						require.NotEqual(t, SeverityBlocking, warningSeverity[code], "%s: %s adds blocking code %q without setting Incomplete", f, fd.Name.Name, code)
					}
				}
			}
			ast.Inspect(fd, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.BlockStmt:
					list(x.List)
				case *ast.CaseClause:
					list(x.Body)
				case *ast.CallExpr:
					if name, c := call(x); name == "block" && len(c.Args) > 0 {
						if bl, ok := c.Args[0].(*ast.BasicLit); ok {
							code, err := strconv.Unquote(bl.Value)
							require.NoError(t, err)
							seen[code] = true
							require.Equal(t, SeverityBlocking, warningSeverity[code], "%s: block(%q) is not a blocking code", f, code)
						}
					}
				}
				return true
			})
		}
	}
	require.Equal(t, 1, forwarders, "the scan no longer sees decideNodes")
	for c, s := range warningSeverity {
		if s == SeverityBlocking {
			require.True(t, seen[c], "blocking code %q is not emitted by a literal add or block call", c)
		}
	}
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
	require.Contains(t, string(b), `"severity":`)
}

// Warnings that differ only in node tie on code, type, job and detail; they
// still come out in one fixed order (by node), never in map order.
func TestWarnSetSortedOrdersByNode(t *testing.T) {
	for i := 0; i < 200; i++ {
		w := warnSet{}
		for _, act := range []ActivityID{5, 3, 4} {
			w.addNode("price_missing", 100, NodeKey{100, act}, "", "same detail")
		}
		got := w.sorted()
		require.Len(t, got, 3)
		require.Equal(t, []string{"100:3", "100:4", "100:5"},
			[]string{got[0].Node, got[1].Node, got[2].Node}, "iteration %d", i)
	}
}

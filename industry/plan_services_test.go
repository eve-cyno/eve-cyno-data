package industry

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func serviceBlocked(t *testing.T, r *PlanResult, typ int32, module int32) {
	t.Helper()
	requireBlocked(t, r, "service_missing", typ)
	require.Contains(t, blockingCodes(r, "service_missing")[0].Detail, strconv.Itoa(int(module)))
}

func withServices(f Facility, s ...int32) Facility {
	if s == nil {
		s = []int32{}
	}
	f.Services = s
	return f
}

func TestServicesSupercapNeeds35877(t *testing.T) {
	sot := at(35827, "null", true)
	r := validatePlan(t, vTitan, func(in *PlanInput) {
		in.Manufacturing = withServices(sot, svcManufacturing, svcCapShipyard)
	})
	serviceBlocked(t, r, vTitan, svcSupercap)
	r = validatePlan(t, vTitan, func(in *PlanInput) { in.Manufacturing = withServices(sot, svcSupercap) })
	requireNotBlocked(t, r, "service_missing", vTitan)
	// Absent services: not judged, no warning.
	r = validatePlan(t, vTitan, func(in *PlanInput) { in.Manufacturing = sot })
	requireNotBlocked(t, r, "service_missing", vTitan)
}

func TestServicesCapitalAccepts35877Or35881(t *testing.T) {
	sot := at(35827, "null", true)
	for _, s := range [][]int32{{svcSupercap}, {svcCapShipyard}} {
		r := validatePlan(t, vDread, func(in *PlanInput) { in.Manufacturing = withServices(sot, s...) })
		requireNotBlocked(t, r, "service_missing", vDread)
	}
	// 35878 builds no capital.
	r := validatePlan(t, vDread, func(in *PlanInput) { in.Manufacturing = withServices(sot, svcManufacturing) })
	serviceBlocked(t, r, vDread, svcCapShipyard)
}

func TestServicesOrdinaryProductNeeds35878(t *testing.T) {
	st := at(35825, "null", true)
	r := validatePlan(t, 1001, func(in *PlanInput) { in.Manufacturing = withServices(st, svcCapShipyard) })
	serviceBlocked(t, r, 1001, svcManufacturing)
	r = validatePlan(t, 1001, func(in *PlanInput) { in.Manufacturing = withServices(st) })
	serviceBlocked(t, r, 1001, svcManufacturing) // present and empty is judged
	r = validatePlan(t, 1001, func(in *PlanInput) { in.Manufacturing = withServices(st, svcManufacturing) })
	requireNotBlocked(t, r, "service_missing", 1001)
	r = validatePlan(t, 1001, func(in *PlanInput) { in.Manufacturing = st })
	requireNotBlocked(t, r, "service_missing", 1001)
}

func reactionGroupPack(t *testing.T, group float64) *Data {
	t.Helper()
	return patchedPack(t, func(tree map[string]any) {
		for _, x := range tree["Types"].([]any) {
			if m := x.(map[string]any); m["ID"] == float64(1101) {
				m["Group"] = group
			}
		}
		tree["Structures"] = append(tree["Structures"].([]any),
			map[string]any{"Type": float64(vRefinry), "Group": float64(1406), "RigSize": float64(2)})
	})
}

func reactionPlan(t *testing.T, group float64, services []int32) *PlanResult {
	t.Helper()
	in := miniInput(Target{1101, 1})
	in.Reactions = Facility{StructureTypeID: vRefinry, Security: "null", Services: services}
	r, err := Plan(reactionGroupPack(t, group), in, Snapshots{})
	require.NoError(t, err)
	return r
}

func TestServicesReactorByProductGroup(t *testing.T) {
	for g, mod := range map[float64]int32{429: 45537, 974: 45538, 712: 45539} {
		other := []int32{45537, 45538, 45539}
		for i, m := range other {
			if m == mod {
				other = append(other[:i:i], other[i+1:]...)
				break
			}
		}
		serviceBlocked(t, reactionPlan(t, g, other), 1101, mod)
		requireNotBlocked(t, reactionPlan(t, g, []int32{mod}), "service_missing", 1101)
		requireNotBlocked(t, reactionPlan(t, g, nil), "service_missing", 1101)
	}
}

// Formula group 4097 (Molecular-Forged, product group 4096) maps to 45539 but is unverified: it warns
// (warn-only, never blocks: coordinator ruling, plan T10) and still plans, with or without the module.
func TestServicesReactorGroup4097Unverified(t *testing.T) {
	for _, s := range [][]int32{{}, {45539}} {
		r := reactionPlan(t, 4096, s)
		requireNotBlocked(t, r, "service_missing", 1101)
		found := false
		for _, w := range warnCodes(r, "rule_unverified") {
			if w.Severity == SeverityWarn && strings.Contains(w.Detail, "4097") {
				found = true
			}
		}
		require.True(t, found, "%+v", r.Warnings)
	}
	r := reactionPlan(t, 4096, nil)
	for _, w := range warnCodes(r, "rule_unverified") {
		require.NotContains(t, w.Detail, "4097", "not judged, no warning")
	}
}

// Invention needs 35886 when services are judged; copying needs 35891 or 45550.
func TestServicesInventionAndCopy(t *testing.T) {
	run := func(s []int32) *PlanResult {
		in := miniInput(Target{1003, 3})
		in.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
		in.Manufacturing = Facility{Security: "high", SystemID: costSystem, Services: s}
		r, err := Plan(costPack(t, 0), in, Snapshots{})
		require.NoError(t, err)
		return r
	}
	r := run([]int32{svcManufacturing, 35891})
	ws := blockingCodes(r, "service_missing")
	require.Len(t, ws, 1, "%+v", r.Warnings)
	require.Contains(t, ws[0].Detail, "35886")
	require.True(t, r.Totals.Incomplete)
	r = run([]int32{svcManufacturing, svcInventionLab})
	ws = blockingCodes(r, "service_missing")
	require.Len(t, ws, 1, "%+v", r.Warnings)
	require.Contains(t, ws[0].Detail, "35891")
	r = run([]int32{svcManufacturing, svcInventionLab, 45550})
	require.Empty(t, warnCodes(r, "service_missing"), "%+v", r.Warnings)
	r = run(nil)
	require.Empty(t, warnCodes(r, "service_missing"))
}

// activityTaxE4 overrides taxE4 for its activity only: {"1": 500} changes the
// manufacturing fee, not the invention fee.
func TestActivityTaxE4(t *testing.T) {
	run := func(fac Facility) *PlanResult {
		in := miniInput(Target{1003, 3})
		in.Invention = InventionInput{Enabled: true, Science1: 5, Science2: 5, Encryption: 5}
		in.Manufacturing = fac
		snap := Snapshots{AdjustedPrices: map[int32]int64{3001: 1001, 3006: 12_345},
			Indices: map[int64]map[int8]int64{costSystem: {1: 500, 5: 500, 8: 1000}}}
		r, err := Plan(costPack(t, 0), in, snap)
		require.NoError(t, err)
		return r
	}
	base := run(raitaru(300))
	over := raitaru(300)
	over.ActivityTaxE4 = map[int8]int64{1: 500}
	got := run(over)
	require.Equal(t, int64(300), jobsOf(base, 1003)[0].Fee.Tax)
	require.Equal(t, int64(500), jobsOf(got, 1003)[0].Fee.Tax)
	require.Greater(t, jobsOf(got, 1003)[0].Fee.Total, jobsOf(base, 1003)[0].Fee.Total)
	require.Equal(t, *jobsOf(base, 2003)[0].Fee, *jobsOf(got, 2003)[0].Fee, "invention unchanged")
	require.Equal(t, int64(300), jobsOf(got, 2003)[0].Fee.Tax)

	// The same cap: an override over 10 % counts as 10 % and warns.
	over.ActivityTaxE4 = map[int8]int64{1: 1500}
	got = run(over)
	require.Equal(t, int64(1000), jobsOf(got, 1003)[0].Fee.Tax)
	require.Len(t, warnCodes(got, "tax_capped"), 1)
}

func TestActivityTaxE4Bounds(t *testing.T) {
	for _, v := range []int64{-1, 10001} {
		in := miniInput(Target{1001, 1})
		in.Manufacturing = Facility{ActivityTaxE4: map[int8]int64{1: v}}
		_, err := Plan(costPack(t, 100), in, Snapshots{})
		require.Error(t, err, "%d", v)
	}
	var f Facility
	require.NoError(t, json.Unmarshal([]byte(`{"activityTaxE4":{"1":500},"services":[]}`), &f))
	require.Equal(t, int64(500), f.ActivityTaxE4[1])
	require.NotNil(t, f.Services)
}

// Any other product group outside reactionReactor is not 4096: no rule entry and no block.
func TestServicesReactorOtherUnknownGroupSilent(t *testing.T) {
	r := reactionPlan(t, 9999, []int32{})
	requireNotBlocked(t, r, "service_missing", 1101)
	require.Empty(t, ruleWarnings(r, "reactor_group_9999"), "%+v", r.Warnings)
	require.Empty(t, ruleWarnings(r, "reactor_group_4097"), "%+v", r.Warnings)
}

// The facility-terms op reports the same rule_unverified warnings as the Plan job.
func TestFacilityTermsOpReactorRuleMatchesPlan(t *testing.T) {
	fac := Facility{StructureTypeID: vRefinry, Security: "null", Services: []int32{}}
	d := reactionGroupPack(t, 4096)
	in := miniInput(Target{1101, 1})
	in.Reactions = fac
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	want := ruleWarnings(r, "reactor_group_4096")
	require.Len(t, want, 1)
	res, err := FacilityTermsOp(d, FacilityTermsInput{ProductTypeID: 1101, Activity: 11, Facility: fac})
	require.NoError(t, err)
	var got []PlanWarning
	for _, w := range res.Rows[0].Warnings {
		if w.Code == "rule_unverified" && strings.HasPrefix(w.Detail, "reactor_group_4096: ") {
			got = append(got, w)
		}
	}
	require.Equal(t, want, got)
	require.True(t, res.Rows[0].CanBuild)
}

// Two bad activities: the error always names the lowest one.
func TestActivityTaxE4ErrorNamesLowestActivity(t *testing.T) {
	for i := 0; i < 30; i++ {
		in := miniInput(Target{1001, 1})
		in.Manufacturing = Facility{ActivityTaxE4: map[int8]int64{11: 10001, 3: -1, 8: 20000, 1: 500}}
		_, err := Plan(costPack(t, 100), in, Snapshots{})
		require.Error(t, err)
		require.Contains(t, err.Error(), "activityTaxE4[3]")
	}
}

// Only the activities 1,3,4,5,8,11 are keys of activityTaxE4.
func TestActivityTaxE4KeyMustBeActivity(t *testing.T) {
	in := miniInput(Target{1001, 1})
	in.Manufacturing = Facility{ActivityTaxE4: map[int8]int64{9: 500}}
	_, err := Plan(costPack(t, 100), in, Snapshots{})
	require.Error(t, err)
	require.Contains(t, err.Error(), "activityTaxE4 key 9 is not an activity (1,3,4,5,8,11)")

	in.Manufacturing = Facility{ActivityTaxE4: map[int8]int64{1: 500, 11: 100}}
	_, err = Plan(costPack(t, 100), in, Snapshots{})
	require.NoError(t, err)
}

// A supercapital at a Sotiyo in null without the shipyard service is blocked
// by service_missing alone: the sov_upgrade_unconfirmed warning speaks only
// for a placement that passes (spec C7, one placement warning per node).
func TestServicesBlockedSupercapNoSovWarning(t *testing.T) {
	sot := at(35827, "null", false)
	r := validatePlan(t, vTitan, func(in *PlanInput) {
		in.Manufacturing = withServices(sot, svcManufacturing, svcCapShipyard)
	})
	serviceBlocked(t, r, vTitan, svcSupercap)
	var onNode []string
	for _, w := range r.Warnings {
		if w.TypeID == vTitan {
			onNode = append(onNode, w.Code)
		}
	}
	require.Equal(t, []string{"service_missing"}, onNode)
	require.Empty(t, warnCodes(r, "sov_upgrade_unconfirmed"))
	// Control: with the service present the placement passes and warns once.
	r = validatePlan(t, vTitan, func(in *PlanInput) { in.Manufacturing = withServices(sot, svcSupercap) })
	requireNotBlocked(t, r, "service_missing", vTitan)
	require.Len(t, warnCodes(r, "sov_upgrade_unconfirmed"), 1)
}

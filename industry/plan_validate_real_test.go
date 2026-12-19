//go:build industrypack

package industry_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
)

// Real-pack facts behind the validate pass (spec s6): the ids the plan names
// were checked against the pack, and the rules hold for the real hulls.
const (
	realAvatar     int32 = 11567 // Titan, group 30
	realNyx        int32 = 23913 // Supercarrier, group 659
	realRevenant   int32 = 3514  // Supercarrier, group 659
	realRevelation int32 = 19720 // Carrier-class dreadnought, group 485
	realRaitaru    int32 = 35825
	realAzbel      int32 = 35826
	realSotiyo     int32 = 35827
	realTatara     int32 = 35836
)

// validateWarns plans one target with the manufacturing facility and returns
// the warnings that name the target type.
func validateWarns(t *testing.T, d *industry.Data, typ int32, man, rea industry.Facility) (*industry.PlanResult, map[string]industry.PlanWarning) {
	t.Helper()
	r := realPlan(t, d, industry.PlanInput{
		Targets: []industry.TargetInput{{TypeID: typ, Quantity: 1}}, PI: industry.PIBought,
		Manufacturing: man, Reactions: rea,
	})
	on := map[string]industry.PlanWarning{}
	for _, w := range r.Warnings {
		if w.TypeID == typ {
			on[w.Code] = w
		}
	}
	return r, on
}

func TestRealPlacementIDs(t *testing.T) {
	d := realPack(t)
	sp := d.Special()
	require.Equal(t, int32(35877), sp.SupercapShipyard)
	require.Equal(t, int32(35881), sp.CapShipyard)
	require.Equal(t, int32(81623), sp.SovUpgrade)
	for id, group := range map[int32]int32{realAvatar: 30, realNyx: 659, realRevenant: 659, realRevelation: 485} {
		tr, ok := d.Type(id)
		require.True(t, ok, id)
		require.Equal(t, group, tr.Group, "type %d", id)
	}
	for _, s := range d.Structures() {
		switch s.Type {
		case realRaitaru, realAzbel, realSotiyo:
			require.Equal(t, int32(1404), s.Group, s.Type)
		case realTatara:
			require.Equal(t, int32(1406), s.Group, s.Type)
		}
	}
}

func TestSupercapRealAvatarNeedsSotiyo(t *testing.T) {
	d := realPack(t)
	null := func(st int32) industry.Facility { return industry.Facility{StructureTypeID: st, Security: "null"} }
	rea := industry.Facility{Security: "null"}

	for _, typ := range []int32{realAvatar, realNyx, realRevenant} {
		// Module 35877 is barred from all of empire space: high and low sec.
		for _, f := range []industry.Facility{null(realRaitaru), null(realAzbel),
			{StructureTypeID: realSotiyo, Security: "high"}, {StructureTypeID: realSotiyo, Security: "low"}} {
			r, on := validateWarns(t, d, typ, f, rea)
			w, ok := on["supercap_requires_sotiyo"]
			require.True(t, ok, "type %d in %+v", typ, f)
			require.Equal(t, industry.SeverityBlocking, w.Severity)
			require.True(t, r.Totals.Incomplete)
			require.NotEmpty(t, r.Jobs, "the blocked hull keeps its inputs' jobs")
			for _, j := range r.Jobs {
				require.NotEqual(t, typ, j.TypeID, "a blocked supercap has no job of its own")
			}
		}
	}

	// A Sotiyo outside high sec passes; the sov upgrade is unconfirmed.
	r, on := validateWarns(t, d, realAvatar, null(realSotiyo), rea)
	require.NotContains(t, on, "supercap_requires_sotiyo")
	w, ok := on["sov_upgrade_unconfirmed"]
	require.True(t, ok)
	require.Equal(t, industry.SeverityWarn, w.Severity)
	for _, bw := range r.Warnings {
		require.NotEqual(t, industry.SeverityBlocking, bw.Severity, "%+v", bw)
	}
	require.NotEmpty(t, r.Jobs)

	conf := null(realSotiyo)
	conf.SovUpgradeConfirmed = true
	_, on = validateWarns(t, d, realAvatar, conf, rea)
	require.NotContains(t, on, "sov_upgrade_unconfirmed")
	require.NotContains(t, on, "supercap_requires_sotiyo")
}

func TestCapitalRealRevelationNeedsShipyard(t *testing.T) {
	d := realPack(t)
	rea := industry.Facility{Security: "null"}
	for _, f := range []industry.Facility{
		{StructureTypeID: realRaitaru, Security: "null"},
		{StructureTypeID: realAzbel, Security: "high"},
		{StructureTypeID: realSotiyo, Security: "high"},
	} {
		r, on := validateWarns(t, d, realRevelation, f, rea)
		w, ok := on["capital_requires_35881"]
		require.True(t, ok, "%+v", f)
		require.Equal(t, industry.SeverityBlocking, w.Severity)
		require.True(t, r.Totals.Incomplete)
		require.NotEmpty(t, r.Jobs, "the blocked hull keeps its components' jobs")
		for _, j := range r.Jobs {
			require.NotEqual(t, realRevelation, j.TypeID, "a blocked capital has no job of its own")
		}
	}
	for _, st := range []int32{realAzbel, realSotiyo} {
		_, on := validateWarns(t, d, realRevelation, industry.Facility{StructureTypeID: st, Security: "null"}, rea)
		require.NotContains(t, on, "capital_requires_35881", st)
		require.NotContains(t, on, "supercap_requires_sotiyo", st)
	}
	// A dreadnought is a capital ship, not a supercapital: no sov warning.
	_, on := validateWarns(t, d, realRevelation, industry.Facility{StructureTypeID: realAzbel, Security: "low"}, rea)
	require.NotContains(t, on, "sov_upgrade_unconfirmed")
}

// The capital rule follows the Capital Ships filter, not one group: a carrier
// (Archon 547), a force auxiliary (Minokawa 1538) and a capital industrial
// (Rorqual 883) are blocked in a Raitaru and pass in an Azbel, a Fortizar and a Keepstar.
func TestCapitalRealOtherHullGroups(t *testing.T) {
	d := realPack(t)
	rea := industry.Facility{Security: "null"}
	for _, typ := range []int32{23757, 37605, 28352} {
		r, on := validateWarns(t, d, typ, industry.Facility{StructureTypeID: realRaitaru, Security: "null"}, rea)
		w, ok := on["capital_requires_35881"]
		require.True(t, ok, "type %d", typ)
		require.Equal(t, industry.SeverityBlocking, w.Severity)
		require.True(t, r.Totals.Incomplete)
		for _, st := range []int32{realAzbel, realSotiyo, 35833, 35834} {
			_, on = validateWarns(t, d, typ, industry.Facility{StructureTypeID: st, Security: "null"}, rea)
			require.NotContains(t, on, "capital_requires_35881", "type %d in %d", typ, st)
		}
	}
}

// Athanor (35835) and Tatara (35836) are refineries (group 1406): the fit data
// bars only reactions outside them, never manufacturing in them. An engineering
// complex has no reaction service; the refineries do.
func TestFacilityActivityRealRefineries(t *testing.T) {
	d := realPack(t)
	prod := firstProduct(d, 11)
	require.NotZero(t, prod)
	for _, s := range d.Structures() {
		if s.Type == 35835 {
			require.Equal(t, int32(1406), s.Group, "Athanor")
		}
	}
	for _, st := range []int32{35835, realTatara} {
		_, on := validateWarns(t, d, realAvatar, industry.Facility{StructureTypeID: st, Security: "null"}, industry.Facility{Security: "null"})
		require.NotContains(t, on, "facility_activity_unsupported", "manufacturing in %d", st)
		_, on = validateWarns(t, d, prod, industry.Facility{Security: "null"}, industry.Facility{StructureTypeID: st, Security: "null"})
		require.NotContains(t, on, "facility_activity_unsupported", "reactions in %d", st)
	}
	for _, st := range []int32{realRaitaru, realAzbel, realSotiyo} {
		r, on := validateWarns(t, d, prod, industry.Facility{Security: "null"}, industry.Facility{StructureTypeID: st, Security: "null"})
		w, ok := on["facility_activity_unsupported"]
		require.True(t, ok, "reactions in %d", st)
		require.Equal(t, industry.SeverityBlocking, w.Severity)
		require.True(t, r.Totals.Incomplete)
	}
}

// Capital rig 37173 targets filter 11 (Capital Ships), which holds no titan;
// 37180 targets all ships.
func TestRealRigFilterExcludesTitan(t *testing.T) {
	d := realPack(t)
	rea := industry.Facility{Security: "null"}
	fac := func(rig int32) industry.Facility {
		return industry.Facility{StructureTypeID: realSotiyo, RigTypeIDs: []int32{rig}, Security: "null"}
	}
	r, on := validateWarns(t, d, realAvatar, fac(37173), rea)
	w, ok := on["rig_filter_excludes"]
	require.True(t, ok)
	require.Equal(t, industry.SeverityWarn, w.Severity)
	require.Contains(t, w.Detail, "37173")
	require.NotEmpty(t, r.Jobs, "a rig that does not apply does not block")

	_, on = validateWarns(t, d, realAvatar, fac(37180), rea)
	require.NotContains(t, on, "rig_filter_excludes")
}

func TestRealReactionHighSec(t *testing.T) {
	d := realPack(t)
	prod := firstProduct(d, 11)
	require.NotZero(t, prod)
	man := industry.Facility{Security: "high"}

	r, on := validateWarns(t, d, prod, man, industry.Facility{StructureTypeID: realTatara, Security: "high"})
	w, ok := on["reaction_highsec"]
	require.True(t, ok)
	require.Equal(t, industry.SeverityBlocking, w.Severity)
	require.True(t, r.Totals.Incomplete)

	r, on = validateWarns(t, d, prod, man, industry.Facility{StructureTypeID: realTatara, Security: "null"})
	require.NotContains(t, on, "reaction_highsec")
	require.NotContains(t, on, "facility_activity_unsupported")
	require.NotEmpty(t, r.Jobs)
}

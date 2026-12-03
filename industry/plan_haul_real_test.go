//go:build industrypack

package industry_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
)

const (
	haulAzbelPlace  int64 = 1030000000011
	haulSotiyoPlace int64 = 1030000000012
	haulReactPlace  int64 = 1030000000013
)

func haulNyx(t *testing.T, azbel, sotiyo, react int64, assignHull bool) (*industry.Data, industry.PlanInput, *industry.PlanResult) {
	d := realPack(t)
	var in industry.PlanInput
	for _, c := range layer7Cases() {
		if c.name == "nyx" {
			in = c.in
		}
	}
	require.NotEmpty(t, in.Targets)
	in.Facilities = map[string]industry.Facility{
		"azbel":  {StructureTypeID: l7Azbel, Security: "null", PlaceID: azbel, RigTypeIDs: []int32{rigLCapComponentME}},
		"sotiyo": {StructureTypeID: l7Sotiyo, Security: "null", PlaceID: sotiyo, SovUpgradeConfirmed: true, RigTypeIDs: []int32{rigXLShipME}},
	}
	in.Reactions.PlaceID = react
	in.Assign = map[string]string{"activity:1": "azbel"}
	if assignHull {
		in.Assign["node:23913:1"] = "sotiyo"
	}
	return d, in, realPlan(t, d, in)
}

// Every azbel-made component the hull job takes moves from the Azbel place to
// the Sotiyo place, with quantity x packaged volume.
func TestHaulNyxTwoFacilities(t *testing.T) {
	d, _, r := haulNyx(t, haulAzbelPlace, haulSotiyoPlace, haulReactPlace, true)
	madeAt := map[int32]string{}
	for _, j := range r.Jobs {
		madeAt[j.TypeID] = j.Facility
	}
	want := map[int32]int64{}
	for _, j := range r.Jobs {
		if j.TypeID == 23913 && j.Activity == 1 {
			for _, q := range j.Inputs {
				if madeAt[q.TypeID] == "azbel" {
					want[q.TypeID] += q.Quantity
				}
			}
		}
	}
	require.NotEmpty(t, want)
	got := map[int32]industry.HaulItem{}
	for _, h := range r.HaulList {
		if h.To == haulSotiyoPlace {
			require.Equal(t, haulAzbelPlace, h.From)
			got[h.TypeID] = h
		}
	}
	require.Len(t, got, len(want))
	for typ, q := range want {
		tr, ok := d.Type(typ)
		require.True(t, ok)
		require.Positive(t, tr.VolumeE4, "type %d", typ)
		require.Equal(t, q, got[typ].Quantity, "type %d", typ)
		require.Equal(t, q*tr.VolumeE4, got[typ].VolumeE4, "type %d", typ)
	}
	require.Empty(t, warnsOf(r, "facility_place_unknown"))
}

// One facility: no job-output line anywhere.
func TestHaulNyxOneFacility(t *testing.T) {
	_, _, r := haulNyx(t, haulAzbelPlace, haulAzbelPlace, haulAzbelPlace, false)
	for _, h := range r.HaulList {
		t.Errorf("unexpected haul line %+v", h)
	}
}

// A place of 0 gives the warning once per profile and no line to or from it.
func TestHaulNyxPlaceUnknown(t *testing.T) {
	_, _, r := haulNyx(t, haulAzbelPlace, 0, haulReactPlace, true)
	ws := warnsOf(r, "facility_place_unknown")
	require.Len(t, ws, 1)
	require.Equal(t, "sotiyo", ws[0].Detail)
	for _, h := range r.HaulList {
		require.NotZero(t, h.From)
		require.NotZero(t, h.To)
		require.NotEqual(t, int32(23913), h.TypeID)
	}
}

func warnsOf(r *industry.PlanResult, code string) []industry.PlanWarning {
	var out []industry.PlanWarning
	for _, w := range r.Warnings {
		if w.Code == code {
			out = append(out, w)
		}
	}
	return out
}

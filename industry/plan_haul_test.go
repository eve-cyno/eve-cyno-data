package industry

import (
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	haulPlaceMfg int64 = 1030000000001
	haulPlaceRx  int64 = 1030000000002
)

// haulPack: the mini product 1001 takes 173 of the reaction product 1101 per
// run (instead of 3001), 1101 is packaged at 0.5 m3 (5000 in E4).
func haulPack(t *testing.T, volumeE4 float64) *Data {
	return patchedPack(t, func(tree map[string]any) {
		act := activityOf(blueprintOf(tree, 2001), 1)
		act["Mats"] = []any{map[string]any{"Type": 1101.0, "N": 173.0}}
		for _, ty := range tree["Types"].([]any) {
			if m := ty.(map[string]any); m["ID"] == 1101.0 {
				m["VolumeE4"] = volumeE4
			}
		}
	})
}

func haulInput(mfgPlace, rxPlace int64) PlanInput {
	in := miniInput(Target{1001, 1})
	in.Facilities = map[string]Facility{
		"mfg": {Security: "high", PlaceID: mfgPlace},
		"rx":  {Security: "null", PlaceID: rxPlace},
	}
	in.Assign = map[string]string{"activity:1": "mfg", "activity:11": "rx"}
	return in
}

// A reaction job at one place feeds a manufacturing job at another: the
// reaction product moves, with its volume.
func TestHaulLineBetweenFacilities(t *testing.T) {
	r, err := Plan(haulPack(t, 5000), haulInput(haulPlaceMfg, haulPlaceRx), Snapshots{})
	require.NoError(t, err)
	var qty int64
	for _, j := range jobsOf(r, 1001) {
		for _, q := range j.Inputs {
			if q.TypeID == 1101 {
				qty += q.Quantity
			}
		}
	}
	require.Positive(t, qty)
	require.Equal(t, []HaulItem{{TypeID: 1101, From: haulPlaceRx, To: haulPlaceMfg, Quantity: qty, VolumeE4: qty * 5000}}, r.HaulList)
	require.Empty(t, warnCodes(r, "facility_place_unknown"))
}

func TestHaulNoLineOneFacility(t *testing.T) {
	in := haulInput(haulPlaceMfg, haulPlaceMfg)
	r, err := Plan(haulPack(t, 5000), in, Snapshots{})
	require.NoError(t, err)
	require.Empty(t, r.HaulList)
	in = miniInput(Target{1001, 1})
	in.Manufacturing.PlaceID = haulPlaceMfg
	in.Reactions.PlaceID = haulPlaceMfg
	r, err = Plan(haulPack(t, 5000), in, Snapshots{})
	require.NoError(t, err)
	require.Empty(t, r.HaulList)
	require.Empty(t, warnCodes(r, "facility_place_unknown"))
}

// A place of 0 on either side: no line, one warn per profile, not blocking.
func TestHaulPlaceUnknownWarnsOncePerProfile(t *testing.T) {
	for _, c := range []struct {
		mfg, rx int64
		want    []string
	}{
		{haulPlaceMfg, 0, []string{"rx"}},
		{0, haulPlaceRx, []string{"mfg"}},
		{0, 0, []string{"mfg", "rx"}},
	} {
		in := haulInput(c.mfg, c.rx)
		in.Split = SplitPolicy{MaxProductionLimit: true}
		in.Targets = TargetInputs(Target{1001, 100})
		r, err := Plan(haulPack(t, 5000), in, Snapshots{})
		require.NoError(t, err)
		require.Empty(t, r.HaulList)
		var got []string
		for _, w := range warnCodes(r, "facility_place_unknown") {
			got = append(got, w.Detail)
			require.Equal(t, SeverityWarn, w.Severity)
		}
		require.ElementsMatch(t, c.want, got)
		require.False(t, r.Totals.Incomplete)
	}
}

// quantity x volume leaving int64 gives int64_overflow and no line.
func TestHaulVolumeOverflow(t *testing.T) {
	r, err := Plan(haulPack(t, 1e18), haulInput(haulPlaceMfg, haulPlaceRx), Snapshots{})
	require.NoError(t, err)
	require.Empty(t, r.HaulList)
	require.NotEmpty(t, warnCodes(r, "int64_overflow"))
}

// Only the reserved default profiles, both without a place: the caller asked
// for no hauls, so no line and no warning (1.0 behaviour). One default with a
// place set: the other, at 0, still warns. A custom profile at 0 warns (see
// TestHaulPlaceUnknownWarnsOncePerProfile).
func TestHaulPlaceUnknownDefaultsOnly(t *testing.T) {
	for _, c := range []struct {
		mfg, rx int64
		want    []string
	}{
		{0, 0, nil},
		{haulPlaceMfg, 0, []string{"reactions"}},
		{0, haulPlaceRx, []string{"manufacturing"}},
	} {
		in := miniInput(Target{1001, 100})
		in.Split = SplitPolicy{MaxProductionLimit: true}
		in.Manufacturing.PlaceID = c.mfg
		in.Reactions.PlaceID = c.rx
		r, err := Plan(haulPack(t, 5000), in, Snapshots{})
		require.NoError(t, err)
		require.Empty(t, r.HaulList)
		var got []string
		for _, w := range warnCodes(r, "facility_place_unknown") {
			got = append(got, w.Detail)
		}
		require.ElementsMatch(t, c.want, got)
	}
}

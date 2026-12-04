package industry

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

// One product: the row equals the terms the planner would give the job.
func TestFacilityTermsOpProductMini(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	f := Facility{StructureTypeID: 6001, RigTypeIDs: []int32{5001}, Security: "null"}
	res, err := FacilityTermsOp(d, FacilityTermsInput{ProductTypeID: 1001, Activity: 1, Facility: f, ME: 10,
		Skills: Skills{Industry: 5}})
	require.NoError(t, err)
	require.Len(t, res.Rows, 1)
	want := d.FacilityTermsOpt(1001, 1, f, 10, 0, Skills{Industry: 5}, TermOptions{})
	row := res.Rows[0]
	require.Equal(t, int32(1001), row.TypeID)
	require.Equal(t, want.MaterialBlock(), row.Material)
	require.Equal(t, want.TimeBlock(), row.Time)
	require.True(t, row.CanBuild)
	require.NotNil(t, row.Warnings)
}

// A filter gives one row per product group, with the group's lowest type id
// that has a blueprint for the activity.
func TestFacilityTermsOpFilterMini(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	res, err := FacilityTermsOp(d, FacilityTermsInput{FilterID: 7, Activity: 1,
		Facility: Facility{Security: "null"}})
	require.NoError(t, err)
	require.NotEmpty(t, res.Rows)
	seen := map[int32]bool{}
	for _, r := range res.Rows {
		require.False(t, seen[r.GroupID], "one row per group")
		seen[r.GroupID] = true
		tr, ok := d.types[r.TypeID]
		require.True(t, ok)
		require.Equal(t, r.GroupID, tr.Group)
		require.True(t, d.inFilter(7, tr))
		for id, other := range d.types {
			if other.Group != r.GroupID || id >= r.TypeID {
				continue
			}
			for _, p := range d.Producers(id) {
				require.NotEqual(t, int8(1), p.Activity, "type %d is lower and buildable", id)
			}
		}
	}
}

func TestFacilityTermsOpBadInput(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	for name, in := range map[string]FacilityTermsInput{
		"neither":        {Activity: 1},
		"both":           {ProductTypeID: 1001, FilterID: 7, Activity: 1},
		"activity":       {ProductTypeID: 1001, Activity: 3},
		"activity zero":  {ProductTypeID: 1001},
		"unknown filter": {FilterID: 999999, Activity: 1},
		"me range":       {ProductTypeID: 1001, Activity: 1, ME: 11},
		"te range":       {ProductTypeID: 1001, Activity: 1, TE: 21},
		"overlap":        {ProductTypeID: 1001, Activity: 1, RigOverlap: "bogus"},
		"not buildable":  {ProductTypeID: 5001, Activity: 1},
		"skill level":    {ProductTypeID: 1001, Activity: 1, Skills: Skills{Industry: 6}},
	} {
		_, err := FacilityTermsOp(d, in)
		require.ErrorIs(t, err, ErrBadInput, name)
	}
	_, err := FacilityTermsOp(d, FacilityTermsInput{ProductTypeID: 999999, Activity: 1})
	require.True(t, errors.Is(err, ErrUnknownType))
}

// A reaction in high security space cannot be built.
func TestFacilityTermsOpReactionHighsec(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	for id, tr := range d.types {
		for _, p := range d.Producers(id) {
			if p.Activity != 11 {
				continue
			}
			_ = tr
			res, err := FacilityTermsOp(d, FacilityTermsInput{ProductTypeID: id, Activity: 11, Facility: Facility{Security: "high"}})
			require.NoError(t, err)
			require.False(t, res.Rows[0].CanBuild)
			require.Equal(t, "reaction_highsec", res.Rows[0].Warnings[0].Code)
			require.Equal(t, SeverityBlocking, res.Rows[0].Warnings[0].Severity)
			return
		}
	}
	t.Skip("the mini pack has no reaction")
}

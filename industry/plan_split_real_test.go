//go:build industrypack

package industry_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
)

func ishtarRuns(r *industry.PlanResult) []int64 {
	var out []int64
	for _, j := range r.Jobs {
		if j.TypeID == 12005 && j.Activity == 1 {
			out = append(out, j.Runs)
		}
	}
	return out
}

// An invented copy carries its SDE runs (1 for the Ishtar blueprint) plus the
// decryptor's, and a manufacturing job uses one copy, so its runs stop there.
// Ishtar x10, hand derived:
//
//	Attainment (+4 runs): copies of 5, 10 runs make 2 jobs of 5.
//	no decryptor:         copies of 1, 10 jobs of 1.
//	Parity (+3 runs):     copies of 4, ceil(10/4) = 3 jobs: 4, 4 and 2.
func TestRunCapPerInventedCopy(t *testing.T) {
	for _, c := range []struct {
		name   string
		dec    int32
		want   []int64
		copies int64
	}{
		{"attainment", 34202, []int64{5, 5}, 2},
		{"none", 0, []int64{1, 1, 1, 1, 1, 1, 1, 1, 1, 1}, 10},
		{"parity", 34204, []int64{4, 4, 2}, 3},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, _ := ishtarInvention(t, func(in *industry.PlanInput) { in.Invention.DecryptorTypeID = c.dec })
			require.Equal(t, c.want, ishtarRuns(r))
			var sum, copies int64
			for _, n := range r.Nodes {
				if n.TypeID == 12005 && n.Kind == industry.KindManufacturing {
					sum = n.Runs
				}
				if n.Invention != nil {
					copies = n.Invention.Copies
				}
			}
			require.Equal(t, int64(10), sum, "the node still makes all 10 runs")
			require.Equal(t, c.copies, copies)
		})
	}
}

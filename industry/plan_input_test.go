package industry

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func validInput() PlanInput {
	return PlanInput{Targets: []TargetInput{{TypeID: 1, Quantity: 1}}, PI: PIPlanned}
}

func TestValidateSkillRanges(t *testing.T) {
	require.NoError(t, validate(validInput()))
	full := validInput()
	full.Skills = Skills{Industry: 5, AdvancedIndustry: 5, Reactions: 5, Science: 5, Research: 5, Metallurgy: 5}
	require.NoError(t, validate(full))
	for _, c := range []struct {
		name string
		set  func(*PlanInput, int64)
	}{
		{"industry", func(in *PlanInput, v int64) { in.Skills.Industry = v }},
		{"advancedIndustry", func(in *PlanInput, v int64) { in.Skills.AdvancedIndustry = v }},
		{"reactions", func(in *PlanInput, v int64) { in.Skills.Reactions = v }},
		{"science", func(in *PlanInput, v int64) { in.Skills.Science = v }},
		{"research", func(in *PlanInput, v int64) { in.Skills.Research = v }},
		{"metallurgy", func(in *PlanInput, v int64) { in.Skills.Metallurgy = v }},
	} {
		for _, v := range []int64{-1, 6} {
			in := validInput()
			c.set(&in, v)
			err := validate(in)
			require.True(t, errors.Is(err, ErrBadInput), "%s %d: %v", c.name, v, err)
			require.Contains(t, err.Error(), c.name)
		}
	}
}

func TestValidateSplitNegative(t *testing.T) {
	require.NoError(t, validate(func() PlanInput {
		in := validInput()
		in.Split = SplitPolicy{MaxRuns: 3, Jobs: 2}
		in.Splits = map[NodeKey]SplitPolicy{{1, 1}: {MaxRuns: 1}}
		return in
	}()))
	for _, c := range []struct {
		name string
		set  func(*PlanInput)
	}{
		{"split maxRuns", func(in *PlanInput) { in.Split.MaxRuns = -1 }},
		{"split jobs", func(in *PlanInput) { in.Split.Jobs = -1 }},
		{"splits maxRuns", func(in *PlanInput) { in.Splits = map[NodeKey]SplitPolicy{{1, 1}: {MaxRuns: -1}} }},
		{"splits jobs", func(in *PlanInput) { in.Splits = map[NodeKey]SplitPolicy{{1, 1}: {Jobs: -1}} }},
	} {
		in := validInput()
		c.set(&in)
		require.True(t, errors.Is(validate(in), ErrBadInput), c.name)
	}
}

func TestValidateImplants(t *testing.T) {
	in := validInput()
	in.Skills.Implants = []int32{27167, 27171}
	require.NoError(t, validate(in))
	// An id the pack does not know is a warning later, not a refusal.
	in.Skills.Implants = []int32{999_999}
	require.NoError(t, validate(in))
	for _, ids := range [][]int32{{0}, {-5}, {27167, 0}, {1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}} {
		in.Skills.Implants = ids
		require.True(t, errors.Is(validate(in), ErrBadInput), "%v", ids)
	}
	in.Skills.Implants = []int32{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	require.NoError(t, validate(in))
}

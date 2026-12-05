package industry

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

// chainPack makes Mini Product B (1002) consume 2 of Mini Product (1001) per
// run, so 1001 is a manufactured intermediate. By hand, one run of 1002 under
// build: 1001 x2 runs x 173 = 346 of 3001, plus 50 of 3001 for 1002 itself, 396
// in all, and 3 of 57442. Under buy: 1001 x2, 3001 x50.
func chainPack(t *testing.T) *Data {
	t.Helper()
	return patchedPack(t, func(tree map[string]any) {
		act := activityOf(blueprintOf(tree, 2002), 1)
		act["Mats"] = append(act["Mats"].([]any), map[string]any{"Type": 1001, "N": 2})
	})
}

var key1001 = NodeKey{1001, 1}

func chainPlan(t *testing.T, mod func(*PlanInput)) *PlanResult {
	t.Helper()
	in := miniInput(Target{1002, 1})
	mod(&in)
	r, err := Plan(chainPack(t), in, Snapshots{})
	require.NoError(t, err)
	return r
}

func TestChainBaseline(t *testing.T) {
	r := chainPlan(t, func(*PlanInput) {})
	require.Equal(t, int64(396), buyOf(r.BuyList, 3001))
	require.Equal(t, int64(-1), buyOf(r.BuyList, 1001))
	require.Len(t, jobsOf(r, 1001), 1)
	require.Empty(t, warnCodes(r, "price_missing"))
	require.Empty(t, warnCodes(r, "input_not_used"))
}

// The order is the user's pin, then the node's decision, then the default
// policy; a target is built whatever the policy says.
func TestDecideOrder(t *testing.T) {
	cases := []struct {
		name   string
		dec    NodeDecision
		has    bool
		policy Policy
		target bool
		want   resolution
	}{
		{"no input builds", NodeDecision{}, false, "", false, resolution{ChoiceBuild, false}},
		{"policy buy", NodeDecision{}, false, PolicyBuy, false, resolution{ChoiceBuy, false}},
		{"policy build", NodeDecision{}, false, PolicyBuild, false, resolution{ChoiceBuild, false}},
		{"policy cheapest falls back", NodeDecision{}, false, PolicyCheapest, false, resolution{ChoiceBuild, true}},
		{"decision beats policy", NodeDecision{Choice: ChoiceBuild}, true, PolicyBuy, false, resolution{ChoiceBuild, false}},
		{"decision buy beats build policy", NodeDecision{Choice: ChoiceBuy}, true, PolicyBuild, false, resolution{ChoiceBuy, false}},
		{"decision beats cheapest", NodeDecision{Choice: ChoiceStock}, true, PolicyCheapest, false, resolution{ChoiceStock, false}},
		{"a pinned buy decision holds its choice", NodeDecision{Choice: ChoiceBuy, Pinned: true}, true, PolicyBuild, false, resolution{ChoiceBuy, false}},
		{"a pinned build decision holds its choice", NodeDecision{Choice: ChoiceBuild, Pinned: true}, true, PolicyBuy, false, resolution{ChoiceBuild, false}},
		{"pin without choice falls through", NodeDecision{Pinned: true}, true, PolicyBuy, false, resolution{ChoiceBuy, false}},
		{"empty decision falls through", NodeDecision{}, true, PolicyBuy, false, resolution{ChoiceBuy, false}},
		{"target ignores policy buy", NodeDecision{}, false, PolicyBuy, true, resolution{ChoiceBuild, false}},
		{"target ignores cheapest", NodeDecision{}, false, PolicyCheapest, true, resolution{ChoiceBuild, false}},
		{"target obeys its decision", NodeDecision{Choice: ChoiceBuy}, true, PolicyBuild, true, resolution{ChoiceBuy, false}},
		{"target obeys its pin", NodeDecision{Choice: ChoiceBuy, Pinned: true}, true, "", true, resolution{ChoiceBuy, false}},
		{"unpinned flag without a decision entry", NodeDecision{Choice: ChoiceBuy, Pinned: true}, false, "", false, resolution{ChoiceBuild, false}},
	}
	for _, c := range cases {
		require.Equal(t, c.want, resolveChoice(c.dec, c.has, c.policy, c.target), c.name)
	}
}

func TestDecideOrderInPlan(t *testing.T) {
	// The policy buy turns the intermediate into a purchase.
	r := chainPlan(t, func(in *PlanInput) { in.DefaultPolicy = PolicyBuy })
	require.Equal(t, int64(2), buyOf(r.BuyList, 1001))
	require.Equal(t, int64(50), buyOf(r.BuyList, 3001))
	require.Empty(t, jobsOf(r, 1001))
	require.Len(t, jobsOf(r, 1002), 1, "the target is built under the policy")

	// A decision to build beats the buy policy.
	r = chainPlan(t, func(in *PlanInput) {
		in.DefaultPolicy = PolicyBuy
		in.Decisions = map[NodeKey]NodeDecision{key1001: {Choice: ChoiceBuild}}
	})
	require.Equal(t, int64(396), buyOf(r.BuyList, 3001))
	require.Len(t, jobsOf(r, 1001), 1)

	// A pin to buy beats a decision-free build policy.
	r = chainPlan(t, func(in *PlanInput) {
		in.DefaultPolicy = PolicyBuild
		in.Decisions = map[NodeKey]NodeDecision{key1001: {Choice: ChoiceBuy, Pinned: true, DecidedBy: "user"}}
	})
	require.Equal(t, int64(2), buyOf(r.BuyList, 1001))
	require.Empty(t, jobsOf(r, 1001))

	// A decision on the target itself to buy: no job, the target is bought.
	r = chainPlan(t, func(in *PlanInput) {
		in.Decisions = map[NodeKey]NodeDecision{{1002, 1}: {Choice: ChoiceBuy}}
	})
	require.Empty(t, jobsOf(r, 1002))
	require.Equal(t, int64(1), buyOf(r.BuyList, 1002))
}

func nodeOf(t *testing.T, r *PlanResult, typ int32) PlanNode {
	t.Helper()
	for _, n := range r.Nodes {
		if n.TypeID == typ {
			return n
		}
	}
	t.Fatalf("no node for type %d", typ)
	return PlanNode{}
}

// A node the decider bought keeps the key a decision to build would use, so the
// plugin can flip it from the key the result shows.
func TestDecidedLeafKeepsItsKey(t *testing.T) {
	// Policy buy: 1001 is a leaf, yet it names 1001:1.
	r := chainPlan(t, func(in *PlanInput) { in.DefaultPolicy = PolicyBuy })
	n := nodeOf(t, r, 1001)
	require.Equal(t, KindLeaf, n.Kind)
	require.NotNil(t, n.RebuildKey)
	require.Equal(t, key1001, *n.RebuildKey)
	b, err := json.Marshal(n)
	require.NoError(t, err)
	require.Contains(t, string(b), `"rebuildKey":"1001:1"`)

	// A raw material and a built node carry no key.
	require.Nil(t, nodeOf(t, r, 3001).RebuildKey)
	require.Nil(t, nodeOf(t, r, 1002).RebuildKey)

	// A decision to buy gives the same key.
	r = chainPlan(t, func(in *PlanInput) {
		in.Decisions = map[NodeKey]NodeDecision{key1001: {Choice: ChoiceBuy}}
	})
	require.Equal(t, key1001, *nodeOf(t, r, 1001).RebuildKey)

	// Flipping with the key from the result builds the node.
	flipped := chainPlan(t, func(in *PlanInput) {
		in.DefaultPolicy = PolicyBuy
		in.Decisions = map[NodeKey]NodeDecision{*n.RebuildKey: {Choice: ChoiceBuild}}
	})
	require.Len(t, jobsOf(flipped, 1001), 1)
	require.Equal(t, KindManufacturing, nodeOf(t, flipped, 1001).Kind)
	require.Nil(t, nodeOf(t, flipped, 1001).RebuildKey)

	// A bought planetary product names its activity-0 key, and a build on it
	// plans it.
	d := piPack(t, 4, 3)
	in := piInput(PIBought, 7)
	r2, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.Equal(t, NodeKey{1201, 0}, *nodeOf(t, r2, 1201).RebuildKey)
	in.Decisions = map[NodeKey]NodeDecision{*nodeOf(t, r2, 1201).RebuildKey: {Choice: ChoiceBuild}}
	r2, err = Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.Len(t, jobsOf(r2, 1201), 1)
}

// piChain makes the planetary product 1201 an input of Mini Product (1001).
func piChain(t *testing.T) *Data {
	t.Helper()
	return patchedPack(t, func(tree map[string]any) {
		act := activityOf(blueprintOf(tree, 2001), 1)
		act["Mats"] = append(act["Mats"].([]any), map[string]any{"Type": 1201, "N": 1})
	})
}

// The default policy never touches a planetary product: it follows the pi
// policy, so a buy policy with pi planned still plans it.
func TestPolicyBuyKeepsPlannedPI(t *testing.T) {
	in := miniInput(Target{1001, 1})
	in.DefaultPolicy = PolicyBuy
	in.PI = PIPlanned
	r, err := Plan(piChain(t), in, Snapshots{})
	require.NoError(t, err)
	require.Len(t, jobsOf(r, 1201), 1)

	in.PI = PIBought
	r, err = Plan(piChain(t), in, Snapshots{})
	require.NoError(t, err)
	require.Empty(t, jobsOf(r, 1201))
}

// A choice on an activity-0 key sets the planetary policy of that product at
// plan level: build plans it over a bought global policy, buy buys it over a
// planned one.
func TestChoiceOnPIKeyBeatsGlobalPI(t *testing.T) {
	key := NodeKey{1201, 0}
	in := miniInput(Target{1001, 1})
	in.PI = PIBought
	in.Decisions = map[NodeKey]NodeDecision{key: {Choice: ChoiceBuild}}
	r, err := Plan(piChain(t), in, Snapshots{})
	require.NoError(t, err)
	require.Len(t, jobsOf(r, 1201), 1)

	in.PI = PIPlanned
	in.Decisions = map[NodeKey]NodeDecision{key: {Choice: ChoiceBuy}}
	r, err = Plan(piChain(t), in, Snapshots{})
	require.NoError(t, err)
	require.Empty(t, jobsOf(r, 1201))

	in.Decisions = map[NodeKey]NodeDecision{key: {Choice: ChoiceStock}}
	r, err = Plan(piChain(t), in, Snapshots{})
	require.NoError(t, err)
	require.Empty(t, jobsOf(r, 1201))
}

// Goal keep is read since T20: without stock it plans the whole quantity, as
// build does, and warns nothing (TestKeepGoalShortfall covers stock).
func TestGoalKeepWithoutStockBuilds(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := miniInput(Target{1001, 1})
	in.Targets[0].Goal = GoalKeep
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	require.Empty(t, warnCodes(r, "input_not_used"))
	require.Len(t, jobsOf(r, 1001), 1, "keep with no stock plans as build")
	require.Equal(t, int64(173), buyOf(r.BuyList, 3001))
}

func TestCheapestWithoutPriceWarns(t *testing.T) {
	r := chainPlan(t, func(in *PlanInput) { in.DefaultPolicy = PolicyCheapest })
	// Nothing to compare against: the intermediate is built, as under build.
	require.Equal(t, int64(396), buyOf(r.BuyList, 3001))
	require.Len(t, jobsOf(r, 1001), 1)
	ws := warnCodes(r, "price_missing")
	require.Len(t, ws, 1, "the target is exempt, the intermediate warns once")
	require.Equal(t, int32(1001), ws[0].TypeID)
	// Ruling (T21): price_missing is blocking, so the plan is incomplete.
	require.Equal(t, SeverityBlocking, ws[0].Severity)
	require.True(t, r.Totals.Incomplete)

	// A decision settles the node: no warning.
	r = chainPlan(t, func(in *PlanInput) {
		in.DefaultPolicy = PolicyCheapest
		in.Decisions = map[NodeKey]NodeDecision{key1001: {Choice: ChoiceBuild}}
	})
	require.Empty(t, warnCodes(r, "price_missing"))
}

// Stock is netted since T20: a stock decision with no stock listed buys the
// whole demand (TestStockDecisionNets covers listed stock).
func TestStockDecisionWithoutStockBuys(t *testing.T) {
	r := chainPlan(t, func(in *PlanInput) {
		in.Decisions = map[NodeKey]NodeDecision{key1001: {Choice: ChoiceStock}}
	})
	require.Equal(t, int64(2), buyOf(r.BuyList, 1001))
	require.Empty(t, r.HaulList)
}

func TestCarriedFieldsWarnNotUsed(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	r, err := Plan(d, miniInput(Target{1001, 1}), Snapshots{})
	require.NoError(t, err)
	require.Empty(t, warnCodes(r, "input_not_used"))

	in := miniInput(Target{1001, 1})
	in.Facilities = map[string]Facility{"a": {}}
	in.PriceBasis = "sell"
	in.StockPlaces = []int64{60003760} // read since T20: no warning
	r, err = Plan(d, in, Snapshots{})
	require.NoError(t, err)
	// facilities is read since I6: only priceBasis is carried.
	ws := warnCodes(r, "input_not_used")
	require.Len(t, ws, 1)
	require.Contains(t, ws[0].Detail, "priceBasis")
}

func TestPlanInputCarriedFieldList(t *testing.T) {
	require.Empty(t, carriedFields(PlanInput{}))
	in := PlanInput{
		Facilities:     map[string]Facility{"a": {}},
		Blueprints:     map[int32]BlueprintInput{1: {}},
		Splits:         map[NodeKey]SplitPolicy{{1, 1}: {}},
		StockPlaces:    []int64{1},
		Reserve:        &ReserveInput{},
		AssignmentUnit: map[string]AssignmentUnit{"a": {}},
		AssistPins:     json.RawMessage(`{}`),
		PriceBasis:     "x",
	}
	// blueprints and stockPlaces are read since T20, splits since T24,
	// facilities since I6.
	// assignmentUnit and assistPins are read since 2.2.0 (plan_assign.go).
	require.Equal(t, []string{"reserve", "priceBasis"}, carriedFields(in))
	// rigOverlap is read by the planner, so setting it alone carries nothing.
	require.Empty(t, carriedFields(PlanInput{RigOverlap: RigOverlapStrongest}))
}

// An error names the field and the rule; it never carries a string the caller
// sent.
func TestValidateDoesNotEchoStrings(t *testing.T) {
	const evil = "<script>"
	bad := []PlanInput{}
	add := func(mod func(*PlanInput)) {
		in := validInput()
		mod(&in)
		bad = append(bad, in)
	}
	add(func(in *PlanInput) { in.PI = evil })
	add(func(in *PlanInput) { in.DefaultPolicy = evil })
	add(func(in *PlanInput) { in.RigOverlap = evil })
	add(func(in *PlanInput) { in.Targets[0].Goal = evil })
	add(func(in *PlanInput) { in.Decisions = map[NodeKey]NodeDecision{{1, 1}: {Choice: evil}} })
	add(func(in *PlanInput) { in.Decisions = map[NodeKey]NodeDecision{{1, 1}: {DecidedBy: evil}} })
	for i, in := range bad {
		err := validate(in)
		require.Error(t, err, i)
		require.True(t, errors.Is(err, ErrBadInput), i)
		require.NotContains(t, err.Error(), evil, i)
		require.NotContains(t, err.Error(), "script", i)
	}
	// The field path is there.
	in := validInput()
	in.PI = evil
	require.Contains(t, validate(in).Error(), "pi")
	in = validInput()
	in.Decisions = map[NodeKey]NodeDecision{{7, 3}: {Choice: evil}}
	require.Contains(t, validate(in).Error(), "decisions[7:3].choice")
	in = validInput()
	in.Targets[0].Goal = evil
	require.Contains(t, validate(in).Error(), "targets[0].goal")
}

func TestValidateAcceptsTheNewFields(t *testing.T) {
	in := validInput()
	in.DefaultPolicy = PolicyCheapest
	in.RigOverlap = RigOverlapStrongest
	in.Targets[0].Goal = GoalKeep
	in.Decisions = map[NodeKey]NodeDecision{{1, 1}: {Choice: ChoiceStock, DecidedBy: "assist", Pinned: true}}
	require.NoError(t, validate(in))
	for _, p := range []Policy{PolicyBuild, PolicyBuy, ""} {
		in.DefaultPolicy = p
		require.NoError(t, validate(in))
	}
	for _, g := range []TargetGoal{"", GoalBuild} {
		in.Targets[0].Goal = g
		require.NoError(t, validate(in))
	}
	for _, s := range []string{"user", "default", "assist", ""} {
		in.Decisions = map[NodeKey]NodeDecision{{1, 1}: {DecidedBy: s}}
		require.NoError(t, validate(in), s)
	}
	for _, c := range []Choice{ChoiceBuild, ChoiceBuy, ChoiceStock, ""} {
		in.Decisions = map[NodeKey]NodeDecision{{1, 1}: {Choice: c}}
		require.NoError(t, validate(in), c)
	}
	for _, p := range []PIPolicy{PIPlanned, PIBought, ""} {
		in.PI = p
		require.NoError(t, validate(in), p)
	}
	for _, q := range []int64{1, maxQuantity} {
		in.Targets[0].Quantity = q
		require.NoError(t, validate(in), q)
	}
	for _, q := range []int64{0, -1, maxQuantity + 1} {
		in.Targets[0].Quantity = q
		require.Error(t, validate(in), q)
	}
}

// An empty pi means bought and stays valid.
func TestEmptyPIIsValidAndBought(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	in := miniInput(Target{1001, 1})
	in.PI = ""
	require.NoError(t, validate(in))
	_, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
}

func TestPIPolicyOfDecision(t *testing.T) {
	require.Equal(t, PIPolicy(""), piPolicy(NodeDecision{}))
	require.Equal(t, PIPlanned, piPolicy(NodeDecision{Choice: ChoiceBuild}))
	require.Equal(t, PIBought, piPolicy(NodeDecision{Choice: ChoiceBuy}))
	require.Equal(t, PIBought, piPolicy(NodeDecision{Choice: ChoiceStock}))
}

func TestUnknownTargetTypeIsBadInputAndUnknownType(t *testing.T) {
	d := loadTestPack(t, "mini.json")
	_, err := Plan(d, miniInput(Target{999999, 1}), Snapshots{})
	require.Error(t, err)
	require.True(t, errors.Is(err, ErrBadInput))
	require.True(t, errors.Is(err, ErrUnknownType))
	require.Contains(t, err.Error(), "targets[0].typeId")
	_, err = Plan(d, miniInput(Target{1001, 1}, Target{999999, 1}), Snapshots{})
	require.Contains(t, err.Error(), "targets[1].typeId")
}

func TestMergeTargetsRange(t *testing.T) {
	ts, err := mergeTargets([]TargetInput{{TypeID: 2, Quantity: 3}, {TypeID: 1, Quantity: 4}, {TypeID: 2, Quantity: 5}})
	require.NoError(t, err)
	require.Equal(t, []Target{{1, 4}, {2, 8}}, ts)
	_, err = mergeTargets([]TargetInput{{TypeID: 1, Quantity: maxQuantity}, {TypeID: 1, Quantity: 1}})
	require.True(t, errors.Is(err, ErrBadInput))
}

func TestNodeKeyJSON(t *testing.T) {
	b, err := json.Marshal(map[NodeKey]NodeDecision{{11567, 1}: {Choice: ChoiceBuy, Pinned: true}})
	require.NoError(t, err)
	require.JSONEq(t, `{"11567:1":{"choice":"buy","pinned":true}}`, string(b))
	var back map[NodeKey]NodeDecision
	require.NoError(t, json.Unmarshal(b, &back))
	require.Equal(t, map[NodeKey]NodeDecision{{11567, 1}: {Choice: ChoiceBuy, Pinned: true}}, back)
	// A value of the key type marshals as a string, too.
	b, err = json.Marshal(NodeKey{971, 5})
	require.NoError(t, err)
	require.Equal(t, `"971:5"`, string(b))
	// A malformed key is an error, not a zero key.
	for _, bad := range []string{`{"11567":{}}`, `{"a:1":{}}`, `{"1:2:3":{}}`, `{"01:1":{}}`} {
		require.Error(t, json.Unmarshal([]byte(bad), &back), bad)
	}
	// A whole input round-trips through JSON.
	in := validInput()
	in.DefaultPolicy = PolicyBuy
	in.Decisions = map[NodeKey]NodeDecision{{1, 1}: {Choice: ChoiceBuild, DecidedBy: "user", Pinned: true}}
	in.Splits = map[NodeKey]SplitPolicy{{1, 1}: {ThirtyDays: true}}
	raw, err := json.Marshal(in)
	require.NoError(t, err)
	var got PlanInput
	require.NoError(t, json.Unmarshal(raw, &got))
	require.Equal(t, in, got)
}

// A reaction intermediate warns like a manufactured one when cheapest has no
// price: 1002 consumes one Mini Reaction Product (1101).
func TestCheapestWithoutPriceWarnsForReaction(t *testing.T) {
	d := patchedPack(t, func(tree map[string]any) {
		act := activityOf(blueprintOf(tree, 2002), 1)
		act["Mats"] = append(act["Mats"].([]any), map[string]any{"Type": 1101, "N": 1})
	})
	in := miniInput(Target{1002, 1})
	in.DefaultPolicy = PolicyCheapest
	r, err := Plan(d, in, Snapshots{})
	require.NoError(t, err)
	ws := warnCodes(r, "price_missing")
	require.Len(t, ws, 1)
	require.Equal(t, int32(1101), ws[0].TypeID)
	require.Len(t, jobsOf(r, 1101), 1)
}

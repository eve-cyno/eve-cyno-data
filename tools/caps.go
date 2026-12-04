package tools

import "fmt"

// Per-call limits of the public tools. Each one is mirrored as maxItems / maximum in
// tool_schemas.json; TestSchemaCapsMatchTheCode keeps the two equal. A request over a cap
// is answered with one text line and no typed data; a list is never truncated silently.
const (
	maxDistanceTargets   = 200 // get_jump_distances: systems
	maxAvoid             = 20  // avoid lists
	maxVia               = 5   // get_jumps_between: via
	maxSystemsBatch      = 50  // systems per batch call
	maxPriceItems        = 200 // items per price call
	maxHistoryDays       = 90  // market history window
	maxFindLimit         = 100 // find_systems: limit
	defaultFindLimit     = 20
	maxNearJumps         = 30 // near.max_jumps
	maxTheraLimit        = 50 // Thera connections: limit
	defaultTheraLimit    = 20
	maxKillHours         = 6 // get_recent_kills: hours
	defaultKillHours     = 1
	maxRecentKills       = 10            // get_recent_kills: kills in one answer
	maxFilterValues      = 12            // values in one filter list
	maxWaypoints         = 5             // plan_jump_route: waypoints
	maxAvoidRegions      = 10            // plan_jump_route: avoid_regions
	maxSkillLevel        = 5             // skill levels, 0 to maxSkillLevel
	maxRouteJumps        = 100           // plan_jump_route: jumps listed in one answer
	maxReprocessQuantity = 1_000_000_000 // get_reprocessing_yield: quantity
	maxProductionRuns    = 10_000        // get_production_chain: runs
	// maxProductionJobs and maxProductionCost are the budget of get_production_chain. Planning allocates in
	// proportion to the input lines of each job, not to the job count (an Avatar bought down to its
	// parts plans 5000 jobs in 6.2 GB), so the estimate is a weighted cost: the jobs, each weighing
	// jobCostBase plus its input lines (estimateProductionJobs). A request over either is a bad_request
	// before the plan is built. The cost limit is derived from measurement against one request's share
	// of the dataapi container (mem_limit 1g in eve-cyno-infra deploy/docker-compose.yml): at most 25%,
	// 256 MB, and the largest accepted request keeps 25% headroom under that share (192 MB) for both
	// its peak heap and the memory the runtime takes from the OS. At cost 1.2M the worst accepted
	// requests (policy buy at ME 0: Avatar x358, Keepstar x154, Bane x3175, Rhea x3472, Simurgh x4012)
	// peak at 109-177 MB heap and a 125-182 MB rise of held memory, allocate 0.46-0.51 GB and finish
	// under 0.5 s; at 1.5M a Rhea at ME 0 peaked at 216 MB heap and an Avatar at 192 MB held, over the
	// headroom. See TestProductionChainBudgetEdge.
	// The process itself still needs a soft ceiling (GOMEMLIMIT) in the deployment: the budget bounds one
	// request, not many at once.
	maxProductionJobs = 5_000
	maxProductionCost = 1_200_000
	// maxArgStringLen caps every free-text argument of get_production_chain (names, systems, rigs, skills);
	// maxEchoLen is how much of an offending value a bad_request repeats.
	maxArgStringLen   = 200
	maxEchoLen        = 80
	maxCostIndex      = 1  // get_production_chain: system_cost_index (a fraction; real indices stay well below it)
	maxFacilityTaxPct = 10 // get_production_chain: facility_tax_pct (EVE University: industry taxes are capped at 10%)
	// maxItemFacts is conditional (names with details), so the schema has no maxItems for it:
	// the tool text and a test pin it instead.
	maxItemFacts  = 50 // search_item_by_name: names with details
	maxSkillItems = 20 // get_required_skills: items
	// The training attributes of a character (EVE University, "Skills and learning": the remap
	// floor is 17); the upper bound is a sanity limit, not a game value.
	minAttribute = 17 // get_required_skills: attributes
	maxAttribute = 50 // get_required_skills: attributes
	// get_npc_stations: agent.level and limit.
	maxAgentLevel       = 5
	maxStationLimit     = 50
	defaultStationLimit = 20
	// find_canonical_module: limit.
	maxModuleLimit     = 30
	defaultModuleLimit = 10
	// get_lp_offers: limit.
	maxLPLimit     = 50
	defaultLPLimit = 20
)

// listCapError is the answer for a list longer than its cap.
func listCapError(param string, max, got int) string {
	return fmt.Sprintf("%s: at most %d per call (got %d); split the list.", param, max, got)
}

// rangeError is the answer for a number outside its range.
func rangeError(param string, lo, hi, got int) string {
	return fmt.Sprintf("%s: %d to %d (got %d).", param, lo, hi, got)
}

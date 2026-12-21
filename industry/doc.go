// Package industry is the EVE Online industry engine of EVE-Cyno: it expands a
// production chain from an embedded data pack built from the Static Data Export
// of Fenris Creations (FC), and plans it into jobs, a buy list and costs. It
// builds for the host and for js/wasm (cmd/industry-wasm); it must stay free of
// the sde and sqlite packages, which do not build for js/wasm. Only
// cmd/industrypack reads the SDE.
//
// Data is read-only after LoadPack. Every slice a Data method returns is a
// copy, so callers may change it without touching the pack. Every operation is
// deterministic: the same pack and the same input give the same bytes.
//
// # Version and freeze (engine 2.6.1)
//
// EngineVersion is "2.6.1". It is in every PlanResult and InfoResult. The
// names below are frozen: removing or renaming one, changing a JSON name or
// tag or its meaning, or changing a warning's severity bumps the major
// version. A new field, op, enum value or warning code bumps the minor
// version. 2.0.0 is a corrective major release of 1.0.0 (spec 18 C11): 1.0.0
// had no consumer, so the shape changed once and 1.0.0 callers are not
// supported. The shape goldens in testdata/goldens/shapes pin the names
// (TestShapesFrozen, and TestShapesFrozenEnvelope in cmd/industry-wasm); a
// changed golden needs -update and a version bump.
//
// Changes in 2.6.1 (patch; IND-RESEARCH, the research fee level term): a fix
// that adds no name, so only values change. The installation fee of an ME or
// TE research job priced the job as one run of the blueprint whatever the
// levels, so a multi-level request (ME 0 to 10) came out about 2438 times too
// low. EIV of a research job is now the one-run share times the level term
// (T(to) - T(from)) / T(1), with T(0) = 0 and T(L) the L-th entry of the
// research level table, inside the one HalfUp. Level 0 to 1 is unchanged (the
// term is 1), and copy, invention and every manufacturing or reaction fee
// are unchanged. Research time was already per level and does not change.
// The term is cited from the EVE Online forum thread 420677 post 3 (a
// 0 to 10 job) and the Crius blog on research costs; the shape goldens pin
// the names and only the version string and multi-level research fees move.
//
// Changes in 2.6.0 (minor; F1-E, the placement-block rule): a node that
// validate() blocks (reaction_highsec, supercap_requires_sotiyo,
// capital_requires_35881, facility_activity_unsupported, service_missing) still
// gets no job, deps row or totals and carries its one blocking warning, but its
// inputs keep the demand, counted with the terms of the place that cannot build
// it, so the buy list and the input nodes hold what the step would need. This
// changes ruling 1 for placement blocks only; every other block rolls back as
// before. A later block in the same node (job_limit, int64_overflow, a rig
// factor at or below zero) still rolls the node back in full and its warning
// carries that code.
//
// Changes in 2.5.1 (patch; the UX fix batch, task E1): a fix that adds no
// name, so the rules above (major for a changed name, minor for a new one)
// do not apply and only values change.
//
//   - Track's schedule nets an open producer job's runs against the consumers
//     that already started (running, ready or delivered): they hold inputs
//     they took from the stock, a purchase or the project's own output, so
//     the open producer jobs keep only the runs the consumers still to start
//     need, consumers first through a chain (netRuns). A started consumer
//     took only what was in the stock when it started (stock, WIP, bought,
//     and producer output delivered by then); producer output still running
//     or delivered later goes to the consumers still to start, so starting
//     the runs the netting kept brings no cut run back. With no known start
//     or delivery time the producer output counts for the started consumer
//     (the conservative order). schedule.makespan, the critical path and
//     jobs[].slack and critical follow. Before, the schedule kept every
//     basis run, and a project whose consumers started on bought inputs
//     finished months too late. A started producer job is never cut. A
//     started consumer that ran fewer runs than its job keeps demand on its
//     inputs only for the missing runs its own node's open jobs did not take
//     on (drift); what they took on is in their inputs, counted once.
//   - A job cut to 0 runs has nothing left to do: it is never on the
//     critical path or critical, and its jobs[].slack (and a next "start"
//     entry's slack) is the makespan, the most any job can have, so it sorts
//     last among the starts and reads as no urgency. It keeps its name and
//     fields; the "start" entry itself is unchanged.
//   - Not changed: plan (the basis jobs), jobs[].state, steps, drift,
//     replanBase and next (a "start" entry still shows the job's basis runs
//     and seconds), and Plan bytes except engineVersion.
//
// Changes in 2.5.0 (minor; the industry fix lane, plan 2026-12-12):
//
//   - A job-level and a node-level step_skipped on the same job: the later
//     fact wins (the action is "restart" or "replan" as it says). A cancelled
//     job is never a next step; jobs[].action says what to do with it.
//   - replanBase.wip readyAt rounds up: a running row that ends 1500 ms from
//     now is ready in 2 s (it was 1).
//   - A facility with no structure (an NPC station) installs no rig, material,
//     time or cost: a rig list there adds the warning rig_no_structure.
//   - Track slack counts slot limits: for a character with a snapshots.slots
//     entry (and its busyUntil) schedule.makespan, the critical path,
//     jobs[].slack and critical, and the order of next follow them. A character
//     with no entry has unlimited slots.
//   - A correction of a fact in revision.takenFacts still changes nothing, but
//     now says so: the warning fact_correction_taken (it was silent).
//
// Changes in 2.4.0 (additive, minor; the Industry UX lane, plan 2026-12-11 E1
// to E3):
//   - NodeDecision.buyQuantity splits a built node: of the units the stock and
//     WIP leave, that many are bought and the rest is produced
//     (ceil((left-buyQuantity)/unitsPerRun) runs, the children demanded for
//     those runs). 0 is no split; a value at or above what is left buys the
//     whole node (jobs none, runs 0). It is allowed with choice build or none,
//     on a manufacturing (1) or reaction (11) key of a type with such a
//     producer; it is refused (bad_request) with choice buy or stock, below 0
//     or above maxQuantity, and on any other key. A buy decision lands only
//     when the node's production succeeds: a blocked node (job_limit) keeps
//     no buy and bought 0.
//   - Costs of a split node: its BuildCost is the market price of the bought
//     units plus the build of the rest (fees and inputs), so it compares with
//     its BuyCost, the price of everything left. The cheapest policy
//     compares those two. A node the policy or a pin buys is bought whole and
//     the split is ignored for every reported cost: nothing of it reaches
//     BuildCost, BuyCost, a parent's cost or cheapest_unstable. Under
//     cheapest, a bought leaf reports the BuildCost of the split alternative
//     cheapest compared.
//   - PlanNode.bought is the units a split bought (omitted at 0).
//   - PriceEntry.rest prices the shortfall of a short ladder (a second
//     market) instead of the dearest order; it needs a non-empty ladder and
//     does not nest (bad_request otherwise). The info warning price_rest_used
//     names the quantity the rest priced; a rest that is itself short warns
//     price_depth_short, a rest without a ladder price_top_of_book. A rest
//     must price something (a ladder or a unit above 0). An entry without rest, or a ladder that covers the
//     quantity, prices exactly as before.
//   - engineVersion is the only change to the bytes of a plan or track that
//     sets neither buyQuantity nor rest.
//
// Changes in 2.3.0 (additive, minor; the engine23 lane, spec 18 C19). The
// Track field docs are on the types in track.go; only the list is here.
//   - Track keeps snapshots.busyUntil in the live snapshots it plans on (E8).
//   - ActivityFromESI accepts 11 as well as 9 for reactions (E6; see "ESI
//     activity ids"). Plan bytes do not change: slotFamily already calls with
//     the engine id 11.
//   - revision.jobFloors (E5): a floor per job key that replaces createdAt in
//     match rule 4 for that job (a row matches only if startAt >= floor). The
//     keys are checked like job keys, at most maxTrackJobs entries, values
//     >= 0.
//   - A delivered producer's output at a place nobody read reaches its
//     consumer (E2). stockAsOf 0 (or no stock place) means no read: every
//     event counts, and a done buy is a placeless unit at place 0, which acts
//     as a wildcard. This changes input_short and planned in the cases it
//     fixes (ruling 10), among them the narrow-pool haul take: with no read a
//     done buy goes to place 0, so a consumer whose short units the done haul
//     drew from place 0 has nothing pending and is blocked, where 2.2.0 said
//     planned.
//     A placed consumer draws units at place 0 in every case, with a read
//     too (netPool.avail, netPool.take). So a 2.2.0 caller can see
//     input_short or planned become materials_ready even with a stock read,
//     in two cases: an output with no place delivered after the read (a PI
//     job, for example), which sits at place 0, and stock read at a listed
//     place 0.
//   - The drift plan reads more places (E1 review). It takes the stock at
//     every place the pool holds units, the unread places and place 0
//     included; it uses the wide pool, so a buy done after the read sits at
//     place 0; it keeps only the blueprints at the input's own stock places;
//     and it judges every delivered unit against the drift's pool, so none
//     is coming any more. For a 2.2.0 caller this can change drift[] and
//     replan_suggested (ruling 10).
//   - stockAsOfByOwner (E3): the read time per TrackJob.ownerKey, at most
//     maxTrackOwners = 1_000 keys, values >= 0; 0 means that owner has no
//     read.
//   - claimsOpen keeps a started job's inputs while its start is after its
//     owner's read (E4).
//   - TrackResult.replanBase {stock, stockPlaces, wip, rows, facts} (E1): the
//     stock and wip the drift plan used, plus guard entries; stockPlaces is
//     always present and place 0 means arrived. facts lists the step facts
//     this Track counted, plus each inherited takenFacts id that passes rule
//     A: a buy or haul step fact is kept iff its destination (buy: place 0,
//     haul: to) is not a read place, or stockAsOf != 0 and at <= stockAsOf.
//     The plugin stores them as revision.takenFacts, and the Track fold skips
//     those facts; takenFacts is bounded like facts (maxTrackFacts entries,
//     each 1..maxFactString bytes). The plugin re-plans only on a replanBase.
//   - A cancelled job is scheduled as a restart (full Seconds, after its
//     producers); a node-skipped job (node-level step_skipped) is not
//     restarted: it takes 0 s, and its jobs[].action is now "replan" where
//     2.2.0 said "restart" (state stays "cancelled"; a job-level skip or any
//     other cancel keeps "restart") (E7). schedule.finishUnknownBy lists the
//     blocked, cancelled and node-skipped jobs in job order; when it is
//     non-empty makespan is a lower bound.
//   - E2, E4 and E7, the drift plan change above, E6 (activity 11 rows now
//     link to reaction jobs, which 2.2.0 left unmatched) and E8 (busyUntil
//     now delays the drift and basis plans) fix spec behaviour in a minor and
//     can change values a 2.2.0 caller reads, as the 2.2.0 "Track netting"
//     item did (ruling 10).
//   - engineVersion is the only change to Plan bytes.
//
// Changes in 2.2.0 (additive, minor; the Assist lane, spec 18 C17):
//   - New op Assist (AssistInput in, AssistResult out; Go function Assist):
//     proposals for who runs which job. A proposal is data; the engine never
//     applies one.
//   - Plan reads assignmentUnit {member, characterId} and assistPins and
//     schedules per character: every character has its own slot pools
//     (Snapshots.slots) and its own busy slots (Snapshots.busyUntil, the
//     time each slot held by a job outside the plan frees). A plan that
//     sets neither keeps the 2.1.0 bytes apart from engineVersion,
//     packSha256 and the node "stage" (TestPlanBytesUnassigned).
//   - PlanNode: "stage" (the stage name an assignment key can name).
//   - PlanJob: "characterId" and "member" (omitempty; set when assigned).
//   - Snapshots: "busyUntil".
//   - The pack carries the required skills of each activity (ReqSkills);
//     Assist reads them, and a pack without them raises
//     assist_req_skills_unavailable.
//   - Track: the drift plan's live stock (driftStock) is clamped at both
//     ends: a place below zero reads as empty, one above maxDemand reads as
//     maxDemand, so no valid Track input makes the drift plan bad_request.
//   - Track netting: a job with no place (PI, or a facility profile with no
//     placeId) draws place 0 first, then each stock place's surplus over
//     what the open jobs placed there still need, then those held units,
//     both in StockPlaces order. 2.1.0 drew the stock places in order, so a
//     job with no place that started first could leave a later placed job a
//     false input_short. The open claims (claimsOpen) draw the same way in
//     job order, the held units being what the started placed jobs take,
//     and a started job with no place takes its inputs at its row's
//     facility id when it has one, as the started gap does; 2.1.0 could
//     report a false open claim at a later stock place.
//   - New warning codes: assignment_invalid, assignment_key_unknown,
//     assignment_no_slots, assignment_skills_missing, assist_pins_invalid,
//     pin_target_unknown, pin_duplicate, pin_skills_differ,
//     pin_overrides_assignment, pin_slot_conflict, pin_dependency_conflict,
//     skills_unknown, skills_invalid, slots_unknown, slots_busy_invalid,
//     assist_pin_delayed, assist_pins_capped, assist_budget_exhausted and
//     assist_req_skills_unavailable (19 codes). An invalid
//     assistPins list is bad_request for Assist and the warning
//     assist_pins_invalid for Plan.
//   - Info: "ops" lists Assist after Track.
//
// Changes in 2.1.0 (additive, minor; the Track lane, spec 18 C1 and C12 to C16):
//   - New op Track (TrackInput in, TrackResult out; Go function Track): the
//     live state of one stored revision, its next steps and its drift.
//   - Info: "ops" lists the wire ops in a fixed order.
//   - PlanWarning: "action" (omitempty).
//   - PlanNode: "name", "groupId" and "categoryId".
//   - PlanInput: "frozen" (the revision's node decisions, blueprint ME and TE);
//     PlanResult: "frozen", "carried" and "stockTaken" (what a Track basis
//     stores).
//   - Fix, not a major bump: the schedule waits for the whole producer
//     prefix of a job, not for the last producer job. Makespans can grow when
//     a split leaves a short remainder job.
//
// The C1 ruling (what a revision stores and what Track rebuilds): a revision
// stores the node decisions, the blueprint ME and TE, createdAt and a basis
// (the stock it claimed, the units it carried, the frozen decisions). Track
// rebuilds the fixed job list as Plan(rev.input + basis.frozen, Stock =
// basis.claims, WIP = basis.carried, everything else live). A second plan on
// the live snapshots only detects drift (drift[] and replan_suggested);
// nothing is applied silently. A null basis falls back to the live plan (the
// option A of C1) and raises basis_missing.
// Since 2.3.0 Track also returns replanBase, the stock and WIP that second
// plan used, for the plugin's re-plan (see TrackReplanBase).
//
// Changes from 1.0.0, in one list:
//   - PlanInput: "facilities" and "assign" are read (1.0.0 carried
//     "facilities"); "rigOverlap" defaults to "multiply".
//   - Facility: "services" and "activityTaxE4" are new.
//   - PlanJob: "modifier" is gone; "material", "time" and "facility" are new.
//   - PlanNode: "key", "activity", "rebuildKey", "buildCost" and "buyCost".
//   - PlanWarning: "node".
//   - HaulItem: "volumeE4". PackFormat is 3.
//   - New op FacilityTerms; new warning codes adjusted_price_missing,
//     facility_place_unknown, rig_factor_nonpositive, service_missing and
//     cheapest_unstable; the code cheapest_price_only is retired; "cheapest"
//     plans in two passes.
//   - Job ids are stable across re-plans; PlanResult.coveredJobs lists the
//     WIP jobs a plan counts on; WIPEntry.readyAt is read.
//
// # Frozen Go API
//
// The operations, each also an op of the line protocol:
//
//	func Plan(d *Data, in PlanInput, snap Snapshots) (*PlanResult, error)
//	func Info(d *Data) InfoResult
//	func Catalog(d *Data, in CatalogInput) CatalogResult
//	func Search(d *Data, in SearchInput) ([]SearchHit, error)
//	func Recipe(d *Data, in RecipeInput) (*RecipeResult, error)
//	func FacilityTermsOp(d *Data, in FacilityTermsInput) (*FacilityTermsResult, error)
//	func Track(d *Data, in TrackInput) (*TrackResult, error)
//	func Assist(d *Data, in AssistInput) (*AssistResult, error)
//
// The wire ops are Info, Catalog, Search, Recipe, Plan, FacilityTerms, Track
// and Assist (FacilityTerms is FacilityTermsOp).
//
// The pack and its frozen accessors:
//
//	func LoadPack(gzBytes []byte) (*Data, error)
//	func (d *Data) SDEBuild() string
//	func (d *Data) SHA256() string
//	func (d *Data) Format() int
//	func (d *Data) LoadWarnings() []string
//
// The error sentinels, matched with errors.Is: ErrBadInput (a rejected
// input), ErrUnknownType (a type id the pack does not hold), ErrCycle (a
// recipe cycle, from Expand only) and ErrPackFormat (a pack of another
// format). Plan with an unknown target matches both ErrBadInput and
// ErrUnknownType.
//
// The frozen types: the inputs and outputs of the operations above (PlanInput,
// Snapshots, PlanResult, InfoResult, CatalogInput, CatalogResult,
// SearchInput, SearchHit, RecipeInput, RecipeResult, FacilityTermsInput,
// FacilityTermsResult, TrackInput, TrackResult, AssistInput, AssistResult),
// Data, and every struct type reachable from them on the
// wire, as listed in testdata/goldens/shapes/nested.json (Target, Facility,
// Skills, PlanWarning, PlanJob, PlanCoveredJob, PlanMaterialTerms,
// PlanTimeTerms, PlanRigTerm, HaulItem, NodeDecision, BlueprintInput,
// PlanCost, RecipeActivity, FacilityTermsRow and the rest); the named types
// NodeKey, NodeKind, TargetGoal, Policy, Choice, PIPolicy and RigOverlap.
//
// The frozen constants: EngineVersion, PackFormat; the rule labels RuleTie,
// RuleTimeRounding and RuleThirtyDay; SeverityInfo, SeverityWarn and
// SeverityBlocking; GoalBuild and GoalKeep; PolicyBuild, PolicyBuy and
// PolicyCheapest; ChoiceBuild, ChoiceBuy and ChoiceStock; PIPlanned and
// PIBought; the NodeKind values KindManufacturing, KindReaction,
// KindSchematic, KindInvention, KindCopy, KindResearch and KindLeaf (the
// strings of PlanNode.kind and Recipe kind); RigOverlapMultiply ("multiply",
// the default when absent), RigOverlapSum ("sum") and RigOverlapStrongest
// ("strongest"); SearchBuildable, SearchPlannable and SearchAny;
// SlotManufacturing, SlotScience and SlotReactions; every warning code of
// warningSeverity.
//
// Everything else exported is not frozen and may change in a minor version:
// Expand and the graph-only types (Graph, GraphNode, ExpandOptions,
// ActivityID, EdgeType, Counts and their constants); ActivityFromESI; the
// arithmetic helpers (RequiredMaterial, JobSeconds, ResearchSeconds,
// ThirtyDayCap, InventionProbability, Attempts, AttemptsForConfidence, their
// Checked forms, MaterialModifier, TimeModifier, NoBonus and
// ThirtyDaySeconds); the pack row types (Pack and its rows, Producer,
// ProducerKind, LoadWarning); the term types (Terms, TermOptions, RigMatch,
// RigOverlapNote, Terms.MaterialBlock and TimeBlock); the other Data
// accessors (DroppedRows among them: the dropped rows are not in the Info
// output); TargetInputs, ActivityName, Rules and WarningSeverities;
// cmd/industrypack and its flags; the test helpers and industry/internal.
//
// # Line protocol (cmd/industry-wasm)
//
// One JSON object per line. A request is {"id", "op", "params"}; a response
// is {"id", "ok": true, "result"} or {"id", "ok": false, "error": {"code",
// "message"}}. The id is a string or a number; a string is echoed re-encoded,
// a number is echoed as the raw token the caller wrote (7 stays 7, never
// "7"), and a missing or null id is echoed as "". Any other id type is
// bad_request. The message is for people and is not frozen; the code is one
// of:
//
//   - bad_request: a line that is not JSON, an id of another type, params that
//     fail the strict decode (an unknown field, the wrong type, missing
//     params where they are required; a short plain field name is named in
//     the message, no other caller text is echoed), or ErrBadInput;
//   - unknown_op: an op the bridge does not know (the Rigs op of 1.0.0 was
//     removed and answers unknown_op);
//   - unknown_type: ErrUnknownType, checked before ErrBadInput;
//   - cycle: ErrCycle. Plan never returns it (a cycle is the blocking
//     recipe_cycle warning), so no op answers it today; the code stays
//     reserved;
//   - internal: anything else, such as a pack that does not load.
//
// Params per op: Plan takes the PlanInput fields plus "snapshots"; Info
// takes none; Catalog takes an optional {"rigTypeIds"}; Search takes {"text",
// "limit", "kind"} with kind "buildable", "plannable" or "any"; Recipe takes
// {"typeId"}; FacilityTerms takes the FacilityTermsInput fields (see
// FacilityTerms); Track takes the TrackInput fields and Assist the
// AssistInput fields. Params are decoded strictly: an unknown name is bad_request.
// Catalog's params may be left out or null (the whole catalog); when present
// and not null they are decoded strictly too.
//
// # Plan input
//
// PlanInput JSON names: targets [{typeId, quantity, goal}], defaultPolicy, pi,
// decisions, me, te, split, manufacturing, reactions, skills, invention,
// research, alpha, facilities, assign, blueprints, splits, stockPlaces,
// reserve, assignmentUnit, assistPins, priceBasis, rigOverlap, frozen.
// Snapshots JSON names: adjustedPrices, blueprints, busyUntil, indices,
// prices, skills, slots, stock, wip.
//
// Enums: goal is "build" (or empty) or "keep"; defaultPolicy is "build" (or
// empty), "buy" or "cheapest"; pi is "planned" or "bought" (empty means
// bought); a decision's choice is "build", "buy" or "stock"; rigOverlap is
// "multiply" (the default, also empty), "sum" or "strongest"; a decision's
// decidedBy is "" (unset), "user", "default" or "assist", and any other value
// is bad_request. There is one plan-wide defaultPolicy; the per-category
// default policy of spec 7.2 is not in 2.0.0.
//
// A Facility is {structureTypeId, rigTypeIds, security, placeId, systemId,
// taxE4, activityTaxE4, services, exordium, sovUpgradeConfirmed}. taxE4 is
// the default facility tax; activityTaxE4 (activity id to tax E4, activities 1,
// 3, 4, 5, 8 and 11, each 0..10000) overrides it for the activity it names.
// Both obey the pack's structure tax cap. A SplitPolicy is
// {maxProductionLimit, thirtyDays, maxRuns, jobs}; splits overrides it per
// node key.
//
// Input rules (a broken one is bad_request): at least one target; quantity
// 1..1e12, and the merged quantity of targets sharing a type is also 1..1e12;
// me 0..10 and te 0..20; skill levels 0..5; at most 10 implants; skills.levels
// holds at most 64 entries, each a skill type id to a level 0..5, and gives
// the time skills of a recipe (without it the plan warns time_skills_unset and
// plans no time skill bonus). Since 2.2.0 a node whose character is known
// (assistPins or assignmentUnit with a characterId) is timed with that
// character's snapshots.skills entry instead; a character with no entry warns
// skills_unknown and one with an invalid entry warns skills_invalid, and both
// fall back to the input's skills; every
// taxE4 and activityTaxE4 value 0..10000; invention confidenceE4 0..9999; at
// most 1,000,000 snapshot blueprints; a wip key's ordinal 1..1e12 and its
// readyAt 0..1e12 seconds. A bad research request is a blocking warning, not
// a refusal.
//
// Invention settings are plan-global: PlanInput.Invention holds one decryptor
// and one skill triple (science1, science2, encryption), read for every
// invention node; a node decision cannot override them. InventionProbability
// is capped at 1.
//
// Carried fields: reserve {countBuilt, reserve, priority} and priceBasis are
// accepted and read by no one: a plan that sets one gets input_not_used naming
// it. assignmentUnit {member, characterId} and assistPins are read since 2.2.0.
// blueprints {me, te, runs, assumed} is read for me and te; runs is carried
// and a non-zero one warns input_not_used ("blueprints[].runs"); assumed is
// carried for the plugin and never read, with no warning. snapshots.skills is
// read per character since 2.2.0 (see Plan input); a plan that sets it but
// reads no character's entry (no node has a character with an entry) warns
// input_not_used ("snapshots.skills"). A decision's decidedBy is carried for
// the plugin and never changes the plan. A later minor version may start
// reading a carried field; its name does not change.
//
// # Facilities and assignment
//
// "manufacturing" and "reactions" are the two reserved facility profiles, the
// defaults. "facilities" adds named profiles: profile id to Facility. A
// profile id matches [A-Za-z0-9_:-]{1,64} and is not reserved. "assign" maps a
// selector to a profile id, which is reserved or a key of facilities:
//
//   - "activity:<id>", id 1, 3, 4, 5, 8 or 11;
//   - "group:<groupId>", the SDE group of the node's type (the product, or the
//     blueprint for an invention, copy or research node);
//   - "node:<typeId>:<activity>", one node key, activity as for "activity:".
//
// A node runs at its node selector, else its group selector, else its
// activity selector, else the default: "reactions" for activity 11 and
// "manufacturing" for every other activity. Numbers are canonical decimal (no
// sign, no leading zero). A malformed selector, two selectors of one level
// naming the same thing, an unknown profile id, a reserved or malformed id in
// "facilities" is bad_request; the message names the entry by its index, never
// by its text.
//
// Every job carries the profile id it ran at in PlanJob.facility, except the
// planetary (activity 0) jobs, which run at no facility and carry "".
//
// Facility.placeId drives the haul list. Job outputs that move between jobs
// at two profiles with two known, different places are haul lines too (stock
// moves to a facility's place as before). When a profile has no place
// (placeId 0), no line is possible and the plan warns facility_place_unknown
// (warn, detail the profile id, once per profile). A plan whose two profiles
// are only the reserved defaults with no place on either asks for no hauls
// and stays silent. A HaulItem is {typeId, from, to, quantity, volumeE4}:
// volumeE4 is the quantity times the type's volume in m3 times 10000, from
// the pack (the SDE packaged volume where set, else the volume); 0 for a type
// the pack has no volume for. A job's output leaves the job packaged.
//
// # Service and placement rules
//
// A job that runs at a facility is checked before it is planned; a broken
// rule blocks the node (no job, a blocking warning). The checks, in order:
// reaction_highsec (a reaction in high security space), facility_activity_
// unsupported (the structure type cannot run the activity), the hull rules
// (supercap_requires_sotiyo, capital_requires_35881) and service_missing.
//
// Facility.services lists the service module type ids online in the
// structure. Absent (null) means not judged and no service rule runs; present,
// even empty, means judged, and a job whose module is missing is blocked with
// service_missing naming the module (the game refuses the job). Only decoding
// tells nil from []: a Go re-encode of Facility uses omitempty and turns []
// into absent, so a client must not round-trip the field.
//
//   - manufacturing of a supercapital (the Titan and Supercarrier groups): 35877
//     Supercapital Shipyard;
//   - manufacturing of any other capital ship: 35881 Capital Shipyard or 35877;
//   - manufacturing of anything else: 35878 Manufacturing Plant;
//   - research and copying (3, 4, 5): 35891 Research Lab or 45550 Hyasyoda
//     Research Lab;
//   - invention (8): 35886 Invention Lab;
//   - a reaction (11) by the group of its product: groups 428, 429 and 4932
//     need 45537 (Composite), group 974 needs 45538 (Hybrid), group 712 needs
//     45539 (Biochemical). A product of group 4096 has no known reactor: the
//     plan assumes 45539, warns rule_unverified and never blocks, with or
//     without the module. Another product group is not judged.
//
// Without services the hull rules still check the hull and the security class
// (necessary conditions, not proof that the module is installed); a
// supercapital in a Sotiyo whose sovereignty upgrade is not confirmed
// (sovUpgradeConfirmed) warns sov_upgrade_unconfirmed when the placement passes.
//
// # Rigs
//
// Rigs of one kind (material, time or cost) combine by rigOverlap:
// "multiply" (the default) applies each rig as its own factor, "strongest"
// applies the strongest one only, "sum" adds the bonuses into one factor. A
// rig factor is 1e10 plus the bonus times the security multiplier (E10). A
// material or time factor at or below zero blocks the node, or the research
// request (rig_factor_nonpositive); on the cost rigs of a job it stops that
// job's fee only. Overlapping rigs warn rig_overlap.
// A facility with no structure installs none (rig_no_structure).
//
// A rig's bonusE4 is the percent times 1e4 (-20000 is -2 %).
//
// PlanJob.material is {me, structureE4, securityE4, rigs [{typeId, bonusE4}],
// rigOverlap, rigFactorsE10}; PlanJob.time is {te, skillsE4, structureE4,
// securityE4, rigs, rigOverlap, rigFactorsE10}. rigFactorsE10 are the factors
// after the overlap mode: one per rig for multiply, one for sum or strongest,
// none with no rig. Every job carries both blocks (me 0 and no rigs when the
// job has no bonus). Reactions ignore me and te.
//
// # Choosing build or buy (policy cheapest)
//
// A node buys only where a decision, the default policy or the cheapest rule
// says so. The cheapest policy (and any plan that buys a node it could build)
// plans in exactly two passes. Pass 1 builds every node it can and prices the
// plan bottom-up; a cheapest node then buys when its buyCost is strictly
// below its buildCost (a tie builds; a node with no buyCost builds; one with
// only a buyCost buys; a cheapest node whose buildCost is nil because an input
// is blocked or under-costed stays blocked and is built, reporting the real
// block, it does not buy). Pass 2 plans again with every choice fixed and its
// values are the ones reported; it is not repeated. When the pass-2 values
// would flip a pass-1 choice the choice stays and the plan warns
// cheapest_unstable (warn). A node that buys or builds for lack of one value
// warns price_missing (blocking): so a priced plan without fee snapshots (no
// adjustedPrices or indices) has no buildCost, buys, and warns price_missing.
// cheapest_price_only of 1.0.0 is retired. A target is built under any
// default policy and a planetary product follows pi.
//
// PlanNode.buildCost and buyCost are hundredths of ISK. buildCost is the fees
// of the node's jobs plus each input at the cost its producer node chose
// (its buildCost when built, its buyCost when bought) times the share of that
// node's demand this node takes, rounded half up once per consumer and input;
// it is omitted for a leaf, a blocked node, or when a fee or price is missing.
// buyCost is the node's net need (demand less stock and WIP) on the market
// ladder; it is omitted without a price, and for invention, copy, research and
// blocked nodes. price_top_of_book and price_depth_short are warned only for
// nodes the plan buys.
//
// # Plan result
//
// PlanResult JSON names: engineVersion, sdeBuild, packSha256, rules, targets,
// nodes, jobs, buyList, surplus, haulList, totals, warnings, suggestions,
// makespan, criticalPath, slotLoad, slotPeak, coveredJobs, stockTaken,
// carried, frozen.
//
// PlanNode: key ("<typeId>:<activity>", always set and unique; a research node
// uses its blueprint type and 3 or 4), activity (always set; 0 for a bought
// leaf), typeId, name, groupId, categoryId, kind, stage (2.2.0; omitted when
// the node has no stage), depth, demand, stock, wip, runs, unitsPerRun, produced,
// surplus, jobIds, marketOnly, rebuildKey (set only on a leaf the plan bought
// that a decision can build: "<typeId>:1" or "<typeId>:0" for a planetary
// product), me, te, invention, blueprint, research, buildCost, buyCost.
//
// PlanJob: id, typeId, activity, blueprintTypeId, runs, me, te, inputs,
// outputs, material, time, seconds, facility, characterId and member (2.2.0;
// omitted when unassigned), needs, start, end, attemptsRule,
// confidenceE4 and fee. The outputs of an invention job are its maximum
// yield. PlanWarning: {code, typeId, jobId, node, detail, severity}; node
// ("<typeId>:<activity>") is set whenever the warning is about a node.
//
// Rule labels (PlanRules, in every PlanResult and in Info): tie "HalfUp",
// timeRounding "ceil", thirtyDay "oneRunMoreThanFits", maxJobsPerNode 100000,
// maxDemand 1e15.
//
// # Node keys, job ids and work in progress
//
// A NodeKey's text form is "<typeId>:<activity>", canonical only: decimal,
// no sign, no leading zeros. It keys decisions and splits and names the node
// in PlanNode.key, PlanJob needs and the critical path. A job id is
// "<typeId>:<activity>:<ordinal>", the ordinal counting from 1, or from the
// one after the highest ordinal of that type and activity in snapshots.wip, so
// a job keeps its id across re-plans (C10). A job's needs is a list of
// {node, through}: the job needs the named node's output through the given
// index (0-based, job order) of the node's job list, not an ordinal.
//
// A WIPEntry is {done, delivered, place, readyAt}: done is the units the job
// made (or makes, when readyAt is set), delivered the units already in stock,
// readyAt the seconds from the plan's start at which a running job ends (absent
// or 0 is available now), place where the units are. Netting matches type and
// activity. PlanResult.coveredJobs lists the manufacturing, reaction and
// schematic WIP entries the plan takes at least one unit from, each {id,
// typeId, activity, units, readyAt, place, boughtLeaf} with units the units
// it takes; a covered job has no fee, inputs or runs and is not in the totals.
// An entry that gives none, and invention, copy and research WIP, are not
// listed, though their ordinals still move the new jobs' ordinals.
// PlanResult.carried maps every key of snapshots.wip, of any activity, to the
// units the plan takes from it (0 when it takes none); a re-plan with stock =
// stockTaken and wip = carried as {done: units} makes the same job ids.
//
// PlanInput.frozen and PlanResult.frozen are the decisions the live skills
// and blueprint snapshots would re-derive (C13: skills are never stored, the
// decisions are): attempts {"<typeId>:8": attempts}, runCaps
// {"<typeId>:1|11": [run cap per blueprint segment]} and blueprints
// {"<blueprintTypeId>": {original {me, te}} or {copies [{runs, me, te}]}}.
// Absent input changes nothing and gives no output; a present one (even {})
// is used key by key, the rest derived, and every decision taken is returned,
// all three maps on the wire. A non-nil frozen.blueprints is the whole
// ownership in place of snapshots.blueprints, and holds only what the plan
// used (C12, C13): the original's levels when a node of the plan uses it,
// else one entry per copy a node of the plan uses (recorded when the node's
// segments are built, so a node blocked later keeps them; replay is
// unaffected) with the runs it takes from it (not the runs the copy has
// left); a blueprint or copy the plan does not use has no entry. An entry
// naming nothing, or an original and copies, is rejected. A re-plan
// with frozen, stock = stockTaken and wip = carried makes the same job ids,
// runs and inputs whatever the live skills and blueprints are.
// An absent map inside frozen derives that decision; an absent blueprints key
// reads the live snapshots.blueprints, so a caller storing frozen (the Track
// plugin, revision.basis.frozen) keeps every map on the wire as Plan returned
// it, empty ones included. Track replays revision.basis.frozen only, never a
// frozen of the stored input.
// makespan is the end of the last job, or the latest readyAt of the WIP units
// the plan takes when that is later, also where a target takes them directly
// with no job; delivered units have no readyAt.
//
// # FacilityTerms
//
// The FacilityTerms op answers what a facility gives a product, as the
// Facilities screen shows it. Input {productTypeId | filterId, activity,
// facility, me, te, skills, rigOverlap}: exactly one of productTypeId and
// filterId; activity is 1 or 11 (any other is bad_request); the facility,
// skills, levels and overlap obey the plan's input rules. Output {rows:
// [{groupId, typeId, material, time, canBuild, warnings}]}. With productTypeId
// there is one row for that type, which must have a blueprint for the
// activity (else bad_request; an unknown type is unknown_type). With filterId
// (a target filter of the pack) there is one row per product group of the
// filter, in group id order, and the row's typeId is the lowest type id of the
// group that has a blueprint for the activity. material and time equal the
// blocks of a plan job of the same facility and product; the verdicts come
// from the planner's own validation, so the screen and a plan cannot
// disagree. warnings are sorted as a plan sorts them and include info level
// ones; canBuild is false when any warning is blocking, and a blocked row has
// no term warnings.
//
// # ESI activity ids
//
// ESI reports reactions as activity 9 or 11 (the live value is UNVERIFIED, so
// both are accepted); the engine and the SDE use 11. ActivityFromESI maps an
// ESI id to the engine id (9 and 11 to 11; 1, 3, 4, 5, 7 and 8 to themselves;
// any other is not known) and is the only place that knows 9.
//
// int64 fields may exceed 2^53 (haul or line quantities are capped at MaxInt64
// with int64_overflow): a JS or TS client must parse them as bigint or string.
//
// # Warnings
//
// A warning's severity is "blocking", "warn" or "info". The registry is
// warningSeverity (plan_result.go), frozen in testdata/goldens/shapes/
// warnings.json: a code may be added in a minor version, never removed or
// given another severity in 2.x.
//
// Every blocking warning sets totals.incomplete, and no other does. Most also
// stop what they name: job_limit, int64_overflow, demand_implausible,
// recipe_cycle, research_invalid, research_overflow, confidence_unreachable,
// facility_activity_unsupported, supercap_requires_sotiyo,
// capital_requires_35881, reaction_highsec, service_missing and
// rig_factor_nonpositive (the node, or the research job, is not planned).
// Five keep the jobs in place and only mark the cost incomplete:
// price_missing (a market price, or a cheapest comparison, is missing),
// adjusted_price_missing (a job input has no adjusted price, so no fee for the
// jobs that use it), fee_incomplete, index_missing and
// invention_probability_zero.
//
// info: structure_unknown, slots_short, time_skills_unset; Track's
// drift_deferred, estimate_inputs, job_activity_unknown and job_runs_differ;
// and since 2.2.0 assignment_skills_missing, assist_budget_exhausted,
// assist_pins_capped, pin_overrides_assignment, pin_skills_differ,
// skills_unknown and slots_unknown. Every other code is warn, among them market_only, input_not_used, rule_unverified,
// fee_rule_unverified, facility_place_unknown and cheapest_unstable.
//
// Warnings are sorted by code, type id, job id, node text, then detail; the
// node text sorts as text, so "100:10" comes before "100:3".
//
// # Pack
//
// PackFormat is 3 (format 2 had no TypeRow.VolumeE4). LoadPack refuses another
// format, a format 2 pack included, with ErrPackFormat. Info reports
// packFormat, packSha256 (the sha256 of the unzipped pack JSON) and sdeBuild.
// industry/embedded/pack.json.gz is generated and git-ignored: anyone who
// still has a format 2 file must rebuild it with cmd/industrypack.
//
// # Unverified rules
//
// These rules are implemented from public sources but not checked against the
// game. A plan that uses a fee constant warns fee_rule_unverified; one that
// uses a rule warns rule_unverified with the rule's name and reading; the
// rule labels of PlanRules name the rest:
//
//   - overlapping rigs multiply (spec C9, rigOverlap "multiply"), and the
//     readings "sum" (EVE Ref's) and "strongest";
//   - fee rounding: one HalfUp in hundredths against whole ISK per component
//     (analysis 34 section 4.4);
//   - wormhole space counted as null security;
//   - the research fee level term: forum thread 420677 post 3 and the Crius
//     blog give it, an in-game check of a multi-level job is still pending;
//   - the reactor module per reaction class: groups 428, 429 and 4932
//     45537, group 974 45538, group 712 45539, and group 4096 assumed 45539;
//   - copy materials charged once per job;
//   - 35877 alone allowing capital ships (the SDE description says it allows
//     Capital and Supercapital manufacturing);
//   - the fee constants copy_base, invention_base, research_base and
//     research_scc (the 2 % EIV base and the research SCC 2 %), and the game
//     patch each fee constant names;
//   - the Exordium fee rules, which are not modelled: a facility with
//     exordium set warns fee_rule_unverified and pays the standard fee;
//   - the research level table and research_materials;
//   - the research implant and skill ids: the builder finds them by
//     attribute, and warns nothing;
//   - whether Advanced Industry applies to copy and research: the pack's
//     skill activities decide, and the plan warns nothing;
//   - the Tatara reaction time bonus 0.75 (SDE attribute 2721), which warns
//     nothing; with it the Fermionic Condensates reaction diverges from EVE
//     Ref (673,920 s there, 505,440 s here). EVE Ref structures.csv lists
//     `35836,Tatara,1.0,1.0,1.0` and no source reads attribute 2721 (eve-ref
//     commit 5072ec7), so 673,920 = 505,440/0.75 looks like an EVE Ref
//     omission; still UNVERIFIED in game;
//   - the tie rule HalfUp, the thirty-day rule and the time rounding: the
//     engine rounds a job time up (ceil), EVE Ref rounds half up, so the two
//     can differ by 1 s;
//   - two rigs on one product: the engine multiplies their bonuses (C9), EVE
//     Ref adds them;
//   - the invention attempts rule (invention_attempts);
//   - the freighter, jump freighter and Orca rule of the manufacturing
//     filter (groups 513, 902 and 941), which follows the filter and warns
//     nothing;
//   - the reading of the rig applicability filter;
//   - that the SDE volumes are exact in E4 (the pack builder rounds them).
//
// Track (2.1.0) adds these, none of which warns:
//
//   - the product an ESI row of a copy or an ME/TE research job reports is
//     the blueprint type itself (Q3), and that of an invention job the T2
//     blueprint type it makes (Q4) (trackProducts); manufacturing and
//     reactions are pinned by the fixtures;
//   - the worker of a next step is looked up by node key only (Q13). Since
//     2.2.0 the engine is the only source of stages (D3, PlanNode.stage), and
//     Plan reads a stage entry of assignmentUnit after the node key entry;
//     the step's worker does not read it yet, so a node assigned by stage
//     only has a step with no member;
//   - that the sync never lists a BPC as stock: a job's blueprint input is
//     read from the blueprint snapshots;
//   - whether a cancelled job's materials come back: none are counted either
//     way;
//   - that ESI always sends a startAt: a linked row with none counts no gap
//     and, since 2.3.0, releases its claimsOpen;
//   - the live ESI reaction activity id (9 or 11; see "ESI activity ids");
//   - that a facility id is the stock place the sync reports, for a started
//     job with no place;
//   - the units per run of an unmatched running row (otherWip), for a node
//     whose output per run is not a whole number: rounded down;
//   - the decryptor of an inside invention row, which is not on the row and
//     is not counted;
//   - the carried units' hold on the live schedule: Plan holds a job back
//     only for the WIP units its own take used, which the revision does not
//     keep; Track holds back every open job that takes the type.
//
// # Known limits of 2.0.0
//
//   - Need.Through is an index into the node's job list, not an ordinal.
//   - CriticalPath ends at the last job, so it is empty with no job even when
//     WIP sets the makespan.
//   - A blocked node keeps its WIP netting: its demand is still met by stock
//     and WIP though it has no job.
//   - A WIP key whose type and activity have no recipe is ignored, with no
//     warning.
//   - validateSnap accepts any int8 activity in a WIP key.
//   - One blueprint serves one job at a time in the game, but the schedule
//     starts every job of a node at once, so the makespan is understated where
//     a node has several jobs on one blueprint.
//   - Invention settings are plan-global (see Plan input).
package industry

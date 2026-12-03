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
// # Version and freeze
//
// EngineVersion is "1.0.0". It is in every PlanResult and InfoResult. From
// 1.0.0 the names below are frozen: removing or renaming one, changing a JSON
// name or tag, or changing a warning's severity bumps the major version. A new
// field, op, enum value or warning code bumps the minor version. The shape
// goldens in testdata/goldens/shapes pin the names (TestShapesFrozen, and
// TestShapesFrozenEnvelope in cmd/industry-wasm); a changed golden needs
// -update and a version bump.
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
// SearchInput, SearchHit, RecipeInput, RecipeResult), Data, and every struct
// type reachable from them on the wire, as listed in testdata/goldens/shapes/
// nested.json (Target, Facility, Skills, PlanWarning, PlanJob, NodeDecision,
// BlueprintInput, PlanCost, RecipeActivity and the rest); the named types
// NodeKey, NodeKind, TargetGoal, Policy, Choice, PIPolicy and RigOverlap.
//
// The frozen constants: EngineVersion, PackFormat; the rule labels RuleTie,
// RuleTimeRounding and RuleThirtyDay; SeverityInfo, SeverityWarn and
// SeverityBlocking; GoalBuild and GoalKeep; PolicyBuild, PolicyBuy and
// PolicyCheapest; ChoiceBuild, ChoiceBuy and ChoiceStock; PIPlanned and
// PIBought; the NodeKind values KindManufacturing, KindReaction,
// KindSchematic, KindInvention, KindCopy, KindResearch and KindLeaf (the
// strings of PlanNode.kind and Recipe kind); RigOverlapSum and RigOverlapStrongest; SearchBuildable,
// SearchPlannable and SearchAny; SlotManufacturing, SlotScience and
// SlotReactions.
//
// Everything else exported is not frozen and may change in a minor version:
// Expand and the graph-only types (Graph, GraphNode, ExpandOptions,
// ActivityID, EdgeType, Counts and their constants); the arithmetic helpers
// (RequiredMaterial, JobSeconds, ResearchSeconds, ThirtyDayCap,
// InventionProbability, Attempts, AttemptsForConfidence, their Checked forms,
// MaterialModifier, TimeModifier, NoBonus and ThirtyDaySeconds); the pack row
// types (Pack and its rows, Producer, ProducerKind, LoadWarning); the term
// types (Terms, TermOptions, RigMatch, RigOverlapNote); the other Data
// accessors (DroppedRows among them: the dropped rows are not in the Info
// output); TargetInputs, ActivityName, Rules and WarningSeverities;
// cmd/industrypack and its flags; the test helpers and industry/internal.
//
// # Line protocol (cmd/industry-wasm)
//
// One JSON object per line. A request is {"id", "op", "params"}; a response
// is {"id", "ok": true, "result"} or {"id", "ok": false, "error": {"code",
// "message"}}. The message is for people and is not frozen; the code is one
// of:
//
//   - bad_request: a line that is not JSON, unknown params, or ErrBadInput;
//   - unknown_op: an op the bridge does not know (the Rigs op was removed and
//     answers unknown_op);
//   - unknown_type: ErrUnknownType, checked before ErrBadInput;
//   - cycle: ErrCycle. Plan never returns it (a cycle is the blocking
//     recipe_cycle warning), so no 1.0 op answers it today; the code stays
//     reserved;
//   - internal: anything else, such as a pack that does not load.
//
// Params per op: Plan takes the PlanInput fields plus "snapshots"; Info
// takes none; Catalog takes an optional {"rigTypeIds"}; Search takes {"text",
// "limit", "kind"} with kind "buildable", "plannable" or "any"; Recipe takes
// {"typeId"}. Params are decoded strictly: an unknown name is bad_request.
// Catalog's params may be left out or null (the whole catalog); when present
// and not null they are decoded strictly too.
//
// # Plan input
//
// PlanInput JSON names: targets [{typeId, quantity, goal}], defaultPolicy, pi,
// decisions, me, te, split, manufacturing, reactions, skills, invention,
// research, alpha, facilities, blueprints, splits, stockPlaces, reserve,
// assignmentUnit, assistPins, priceBasis, rigOverlap. Snapshots JSON names:
// adjustedPrices, blueprints, indices, prices, skills, slots, stock, wip.
//
// Enums: goal is "build" (or empty) or "keep"; defaultPolicy is "build" (or
// empty), "buy" or "cheapest"; pi is "planned" or "bought" (empty means
// bought); a decision's choice is "build", "buy" or "stock"; rigOverlap is
// "multiply" (the default, also empty), "sum" or "strongest"; a rig factor at
// or below zero blocks the node (rig_factor_nonpositive); a decision's
// decidedBy is "" (unset),
// "user", "default" or "assist", and any other value is bad_request. There is
// one plan-wide defaultPolicy;
// the per-category default policy of spec 7.2 is not in 1.0.
//
// A Facility is {structureTypeId, rigTypeIds, security, placeId, systemId,
// taxE4, exordium, sovUpgradeConfirmed}. A SplitPolicy is
// {maxProductionLimit, thirtyDays, maxRuns, jobs}; splits overrides it per
// node key.
//
// Input rules (a broken one is bad_request): at least one target; quantity
// 1..1e12, and the merged quantity of targets sharing a type is also 1..1e12; me 0..10 and te 0..20; skill levels 0..5; at most 10 implants;
// skills.levels holds at most 64 entries, each a skill type id to a level
// 0..5, and gives the time skills of a recipe (without it the plan warns
// time_skills_unset and plans no time skill bonus; snapshots.skills does not
// supply them); taxE4 0..10000;
// invention confidenceE4 0..9999; at most 1,000,000 snapshot blueprints; a
// wip key's ordinal 1..1e12 and its readyAt 0..1e12 seconds. A
// bad research request is a blocking warning, not a refusal.
//
// Carried fields: facilities, reserve {countBuilt, reserve, priority},
// assignmentUnit {member, characterId}, assistPins (opaque JSON) and
// priceBasis are accepted and returned to no one: the engine does not read
// them yet, and a plan that sets one gets input_not_used naming it.
// blueprints {me, te, runs, assumed} is read for me and te; runs is carried
// and a non-zero one warns input_not_used ("blueprints[].runs"); assumed is
// carried for the plugin and never read, with no warning. snapshots.skills is
// carried and warns input_not_used ("snapshots.skills"): the plan's skills
// come from the input's skills only. A decision's decidedBy is carried for
// the plugin and never changes the plan. A later minor version may
// start reading a carried field; its name does not change.
//
// # Node keys and job ids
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
// # Plan result
//
// PlanResult JSON names: engineVersion, sdeBuild, packSha256, rules, targets,
// nodes, jobs, buyList, surplus, haulList, totals, warnings, suggestions,
// makespan, criticalPath, slotLoad, slotPeak, coveredJobs (each {id, typeId,
// activity, units, readyAt, place, boughtLeaf}). makespan is the end of the
// last job, or the latest readyAt of the WIP units the plan takes when that
// is later, also where a target takes them directly with no job; delivered
// units have no readyAt. coveredJobs lists only the manufacturing, reaction
// and schematic WIP entries the plan takes at least one unit from, with units
// the units it takes; an entry that gives none (nothing made yet, or
// surplus) and invention, copy and research WIP are not listed, though their
// ordinals still move the new jobs' ordinals. A PlanJob has id, typeId,
// activity, blueprintTypeId, runs, me, te, seconds, start, end, fee,
// inputs, outputs, needs, modifier, attemptsRule and confidenceE4. A warning
// is {code, typeId, jobId, detail, severity}.
//
// Rule labels (PlanRules, in every PlanResult and in Info): tie "HalfUp",
// timeRounding "ceil", thirtyDay "oneRunMoreThanFits", maxJobsPerNode 100000,
// maxDemand 1e15.
//
// # Warnings
//
// A warning's severity is "blocking", "warn" or "info". The registry is
// warningSeverity (plan_result.go), frozen in testdata/goldens/shapes/
// warnings.json: a code may be added in a minor version, never removed or
// given another severity in 1.x.
//
// Every blocking warning sets totals.incomplete. Most also stop what they
// name: job_limit, int64_overflow, demand_implausible, recipe_cycle,
// research_invalid, research_overflow, confidence_unreachable,
// facility_activity_unsupported, supercap_requires_sotiyo,
// capital_requires_35881, reaction_highsec and rig_factor_nonpositive (a
// material or time rig factor at or below zero: the node, or the research
// job, is not planned). Five keep the jobs in place and only mark the cost
// incomplete: price_missing, adjusted_price_missing, fee_incomplete, index_missing and
// invention_probability_zero. rig_factor_nonpositive on the cost rigs does
// the same: the job keeps its place and has no fee.
//
// info: structure_unknown, slots_short, time_skills_unset. Every other code
// is warn, among them market_only, input_not_used, cheapest_price_only,
// rule_unverified and fee_rule_unverified.
//
// # Pack
//
// PackFormat is 3. LoadPack refuses another format with ErrPackFormat. Info
// reports packFormat, packSha256 (the sha256 of the unzipped pack JSON) and
// sdeBuild.
//
// # Unverified rules
//
// These rules are implemented from public sources but not checked against the
// game. A plan that uses a fee constant warns fee_rule_unverified; one that
// uses a rule warns rule_unverified with the rule's name and reading; the
// rule labels of PlanRules name the rest:
//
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
//     Ref (673,920 s there, 505,440 s here), and which side is right is open;
//   - the tie rule HalfUp, the time rounding ceil and the thirty-day rule;
//   - the invention attempts rule (invention_attempts);
//   - the freighter, jump freighter and Orca rule of the manufacturing
//     filter (groups 513, 902 and 941), which follows the filter and warns
//     nothing;
//   - rigOverlap, both "sum" (EVE Ref's reading) and "strongest";
//   - the reading of the rig applicability filter.
//
// Limit of 2.0.0: invention settings are plan-global. PlanInput.Invention
// holds one decryptor and one skill triple (science1, science2, encryption);
// the planner reads them for every invention node (decryptor, inventedMETE
// and invent in plan_jobs.go), and a node decision cannot override them.
// Per-node settings would be a later additive minor.
//
// Known gap: one blueprint serves one job at a time in the game, but 1.0
// starts every job of a node at once, so the makespan is understated where a
// node has several jobs on one blueprint.
package industry

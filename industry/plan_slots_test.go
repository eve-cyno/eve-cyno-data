package industry

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"sort"
	"testing"

	"github.com/stretchr/testify/require"
)

// slotJob is a test job: an id "<type>:<act>:<ord>", its seconds and Needs.
func slotJob(id string, secs int64, needs ...Need) PlanJob {
	var typ int32
	var act int8
	var ord int64
	for i, part := range splitColon(id) {
		switch i {
		case 0:
			typ = int32(part)
		case 1:
			act = int8(part)
		case 2:
			ord = part
		}
	}
	_ = ord
	if needs == nil {
		needs = []Need{}
	}
	return PlanJob{ID: id, TypeID: typ, Activity: act, Seconds: secs, Needs: needs}
}

func splitColon(id string) []int64 {
	var out []int64
	var n int64
	for i := 0; i <= len(id); i++ {
		if i == len(id) || id[i] == ':' {
			out = append(out, n)
			n = 0
			continue
		}
		n = n*10 + int64(id[i]-'0')
	}
	return out
}

func pathIDs(jobs []PlanJob, idx []int) []string {
	out := make([]string, 0, len(idx))
	for _, i := range idx {
		out = append(out, jobs[i].ID)
	}
	return out
}

// bl(j) = ref(j) + the largest bl of the jobs whose Need prefix holds j.
func TestBottomLevels(t *testing.T) {
	jobs := []PlanJob{
		slotJob("1:1:1", 10),
		slotJob("1:1:2", 5),
		slotJob("2:1:1", 3, Need{Node: "1:1", Through: 0}),
		slotJob("3:1:1", 7, Need{Node: "1:1", Through: 1}),
		slotJob("4:1:1", 2, Need{Node: "3:1", Through: 0}),
	}
	// ref nil: the job seconds.
	require.Equal(t, []int64{19, 14, 3, 9, 2}, bottomLevels(jobs, nil))
	// Reference seconds, not the job seconds, set the levels.
	require.Equal(t, []int64{3, 3, 1, 2, 1}, bottomLevels(jobs, []int64{1, 1, 1, 1, 1}))
	// A Need past its node's jobs, or on no node, holds no producer.
	odd := []PlanJob{slotJob("1:1:1", 4), slotJob("2:1:1", 6, Need{Node: "1:1", Through: 3}, Need{Node: "9:1", Through: 0})}
	require.Equal(t, []int64{4, 6}, bottomLevels(odd, nil))
	// Saturation, not a wrap.
	big := []PlanJob{slotJob("1:1:1", 1<<62), slotJob("2:1:1", 1<<62, Need{Node: "1:1", Through: 0})}
	require.Equal(t, int64(1<<63-1), bottomLevels(big, nil)[0])
}

func TestPoolInit(t *testing.T) {
	snap := &Snapshots{
		Slots: map[int64]SlotCount{90: {Manufacturing: 2, Science: 0, Reactions: 1}},
		BusyUntil: map[int64]SlotBusy{
			90: {Manufacturing: []int64{100}, Reactions: []int64{5, 30, 20}},
			91: {Science: []int64{8, 7}},
		},
	}
	for _, c := range []struct {
		cid   int64
		fam   string
		size  int64
		free  []int64
		warns []string
	}{
		{90, SlotManufacturing, 2, []int64{0, 100}, nil},
		// A list longer than the total keeps the size latest entries.
		{90, SlotReactions, 1, []int64{30}, []string{"slots_busy_invalid"}},
		{90, SlotScience, 0, nil, []string{"assignment_no_slots"}},
		// No slots entry: one slot, slots_unknown; the list is read against it.
		{91, SlotScience, 1, []int64{8}, []string{"slots_unknown", "slots_busy_invalid"}},
		{92, SlotManufacturing, 1, []int64{0}, []string{"slots_unknown"}},
	} {
		size, free, warns := poolInit(snap, c.cid, c.fam)
		require.Equal(t, c.size, size, "%d %s", c.cid, c.fam)
		require.Equal(t, c.free, free, "%d %s", c.cid, c.fam)
		require.Equal(t, c.warns, warns, "%d %s", c.cid, c.fam)
	}
}

func TestRunSlots(t *testing.T) {
	jobs := []PlanJob{
		slotJob("10:1:1", 10),
		slotJob("11:1:1", 20),
		slotJob("12:1:1", 5),
		slotJob("13:1:1", 100),                               // unassigned
		slotJob("14:1:1", 1, Need{Node: "10:1", Through: 0}), // char 91, no pool
	}
	char := []int64{90, 90, 90, 0, 91}
	newPools := func() map[poolKey]*pool {
		return map[poolKey]*pool{{90, SlotManufacturing}: newPool([]int64{0})}
	}
	s := runSlots(jobs, nil, nil, nil, char, newPools())
	// One slot, largest bottom level first: 11 (20 s), 10 (10 s), 12 (5 s).
	require.Equal(t, []int64{20, 0, 30, 0, 30}, s.start)
	require.Equal(t, []int64{30, 20, 35, 100, 31}, s.end)
	require.Equal(t, int64(100), s.makespan)
	require.Equal(t, []string{"13:1:1"}, pathIDs(jobs, s.critical))
	// Without the long unassigned job the path runs through the slot.
	s = runSlots(jobs[:3], nil, nil, nil, char[:3], newPools())
	require.Equal(t, int64(35), s.makespan)
	require.Equal(t, []string{"11:1:1", "10:1:1", "12:1:1"}, pathIDs(jobs, s.critical))
	// startAfter holds 10:1:1 back, and its slot with it: there is no
	// backfilling, so 12:1:1 (floor 3) waits for the slot after it.
	s = runSlots(jobs[:3], nil, []int64{0, 0, 3}, []int64{50, 0, 0}, char[:3], newPools())
	require.Equal(t, []int64{50, 0, 60}, s.start)
	require.Equal(t, []int64{60, 20, 65}, s.end)
	// 10:1:1 waits for startAfter, not for its slot: the path starts there.
	require.Equal(t, []string{"10:1:1", "12:1:1"}, pathIDs(jobs, s.critical))
	// A tie of bottom levels goes to the lowest job key.
	tie := []PlanJob{slotJob("21:1:1", 5), slotJob("20:1:1", 5)}
	s = runSlots(tie, nil, nil, nil, []int64{90, 90}, newPools())
	require.Equal(t, []int64{5, 0}, s.start)
	// A zero-second job takes no slot.
	zero := []PlanJob{slotJob("20:1:1", 5), slotJob("21:1:1", 0)}
	s = runSlots(zero, nil, nil, nil, []int64{90, 90}, newPools())
	require.Equal(t, []int64{0, 0}, s.start)
	// A job waits for the whole prefix of its Need, each producer in its slot.
	pre := []PlanJob{slotJob("1:1:1", 10), slotJob("1:1:2", 4), slotJob("2:1:1", 1, Need{Node: "1:1", Through: 1})}
	s = runSlots(pre, nil, nil, nil, []int64{90, 90, 0}, newPools())
	require.Equal(t, []int64{0, 10, 14}, s.start)
	require.Equal(t, []string{"1:1:1", "1:1:2", "2:1:1"}, pathIDs(pre, s.critical))
}

// slotsPlan is the plan of 10 units of 1001 with node 1001:1 assigned to
// character 90 (member m1).
func slotsPlan(t *testing.T, snap Snapshots) *PlanResult {
	t.Helper()
	in := PlanInput{Targets: TargetInputs(Target{1001, 10}), PI: PIPlanned,
		Manufacturing: Facility{Security: "high"}, Reactions: Facility{Security: "null"},
		AssignmentUnit: map[string]AssignmentUnit{"1001:1": {Member: "m1", CharacterID: 90}}}
	r, err := Plan(loadTestPack(t, "mini.json"), in, snap)
	require.NoError(t, err)
	return r
}

func slotWarns(r *PlanResult, codes ...string) []string {
	var out []string
	for _, w := range r.Warnings {
		for _, c := range codes {
			if w.Code == c {
				out = append(out, w.Code+"|"+w.JobID+"|"+string(w.Severity))
			}
		}
	}
	return out
}

func TestRunSlotsBusyUntil(t *testing.T) {
	codes := []string{"slots_unknown", "slots_busy_invalid", "assignment_no_slots"}
	// Every slot busy: the job starts at the least busyUntil.
	r := slotsPlan(t, Snapshots{Slots: map[int64]SlotCount{90: {Manufacturing: 2}},
		BusyUntil: map[int64]SlotBusy{90: {Manufacturing: []int64{500, 300}}}})
	j := r.Jobs[0]
	require.Equal(t, "1001:1:1", j.ID)
	require.Equal(t, int64(90), j.CharacterID)
	require.Equal(t, "m1", j.Member)
	require.Equal(t, int64(300), j.Start)
	require.Equal(t, 300+j.Seconds, j.End)
	require.Equal(t, j.End, r.Makespan)
	require.Equal(t, []string{"1001:1:1"}, r.CriticalPath)
	require.Empty(t, slotWarns(r, codes...))
	// A list longer than the total: slots_busy_invalid, the size latest kept.
	r = slotsPlan(t, Snapshots{Slots: map[int64]SlotCount{90: {Manufacturing: 1}},
		BusyUntil: map[int64]SlotBusy{90: {Manufacturing: []int64{500, 300, 700}}}})
	require.Equal(t, int64(700), r.Jobs[0].Start)
	require.Equal(t, []string{"slots_busy_invalid|1001:1:1|warn"}, slotWarns(r, codes...))
	// A total of 0: assignment_no_slots, the job runs unlimited.
	r = slotsPlan(t, Snapshots{Slots: map[int64]SlotCount{90: {Science: 3}},
		BusyUntil: map[int64]SlotBusy{90: {Manufacturing: []int64{500}}}})
	require.Equal(t, int64(0), r.Jobs[0].Start)
	require.Equal(t, int64(90), r.Jobs[0].CharacterID)
	require.Equal(t, []string{"assignment_no_slots|1001:1:1|warn"}, slotWarns(r, codes...))
	// No slots entry: one slot and slots_unknown.
	r = slotsPlan(t, Snapshots{BusyUntil: map[int64]SlotBusy{90: {Manufacturing: []int64{40}}}})
	require.Equal(t, int64(40), r.Jobs[0].Start)
	require.Equal(t, []string{"slots_unknown|1001:1:1|info"}, slotWarns(r, codes...))
	// busyUntil of a character no job uses is not read.
	r = slotsPlan(t, Snapshots{Slots: map[int64]SlotCount{90: {Manufacturing: 1}},
		BusyUntil: map[int64]SlotBusy{91: {Manufacturing: []int64{1, 2, 3}}}})
	require.Equal(t, int64(0), r.Jobs[0].Start)
	require.Empty(t, slotWarns(r, codes...))
}

func TestValidateSnapBusyUntil(t *testing.T) {
	long := make([]int64, maxSlotCount+1)
	for _, c := range []struct {
		name string
		b    map[int64]SlotBusy
		err  string
	}{
		{"character id", map[int64]SlotBusy{0: {Manufacturing: []int64{1}}}, "snapshots.busyUntil: a character id <= 0"},
		{"negative id", map[int64]SlotBusy{-4: {}}, "snapshots.busyUntil: a character id <= 0"},
		{"long", map[int64]SlotBusy{90: {Science: long}}, "snapshots.busyUntil[90].science: 1001 entries, at most 1000"},
		{"negative", map[int64]SlotBusy{90: {Reactions: []int64{3, -1}}}, "snapshots.busyUntil[90].reactions[1] out of range 0..1000000000000"},
		{"late", map[int64]SlotBusy{90: {Manufacturing: []int64{maxReadyAt + 1}}}, "snapshots.busyUntil[90].manufacturing[0] out of range"},
	} {
		err := validateSnap(Snapshots{BusyUntil: c.b})
		require.ErrorIs(t, err, ErrBadInput, c.name)
		require.ErrorContains(t, err, c.err, c.name)
	}
	require.NoError(t, validateSnap(Snapshots{BusyUntil: map[int64]SlotBusy{90: {
		Manufacturing: make([]int64, maxSlotCount), Reactions: []int64{0, maxReadyAt}}}}))
}

// l5Assign adds characters to a generated input: assignment units on the
// mini nodes and stages, and slots, busyUntil and skills snapshots for
// characters 90 and 91 (92 has none).
func l5Assign(s l5Src, in *PlanInput, snap *Snapshots) {
	chars := []int64{90, 91, 92}
	keys := []string{"1001:1", "1002:1", "1003:1", "1101:11", "2003:1", "2001:5", "1003:8", "components", "reactions", "invention", "hull-assembly"}
	in.AssignmentUnit = map[string]AssignmentUnit{}
	for i, n := 0, 1+s.intn(5); i < n; i++ {
		in.AssignmentUnit[l5Pick(s, keys...)] = AssignmentUnit{Member: l5Pick(s, "m1", "m2"), CharacterID: l5Pick(s, chars...)}
	}
	slot := func() int64 { return int64(l5Pick(s, 0, 1, 1, 2, 3)) }
	busy := func() []int64 {
		var out []int64
		for i, n := 0, s.intn(4); i < n; i++ {
			out = append(out, int64(l5Pick(s, 0, 100, 5000, 50000)))
		}
		return out
	}
	snap.Slots = map[int64]SlotCount{}
	snap.BusyUntil = map[int64]SlotBusy{}
	for _, c := range chars[:2] {
		if s.intn(4) > 0 {
			snap.Slots[c] = SlotCount{Manufacturing: slot(), Science: slot(), Reactions: slot()}
		}
		if s.intn(3) > 0 {
			snap.BusyUntil[c] = SlotBusy{Manufacturing: busy(), Science: busy(), Reactions: busy()}
		}
		if s.intn(2) == 0 {
			if snap.Skills == nil {
				snap.Skills = map[int64]Skills{}
			}
			snap.Skills[c] = Skills{Industry: int64(s.intn(6)), AdvancedIndustry: int64(s.intn(6)),
				Reactions: int64(s.intn(6)), Science: int64(s.intn(6)), Research: int64(s.intn(6))}
		}
	}
	// Pins last, so the choices above keep their place in the stream: job
	// ids, node keys and stages, with a startAfter before, inside or after
	// the mini chains (a copy and an invention take about 160000 s).
	if s.intn(3) == 0 {
		return
	}
	targets := append([]string{"1001:1:1", "1001:1:2", "1002:1:1", "1003:1:1", "1003:1:2", "1003:1:3",
		"2003:8:1", "2001:5:1", "1101:11:1"}, keys...)
	var pins []AssistPin
	for i, n := 0, s.intn(4); i < n; i++ {
		pins = append(pins, AssistPin{Target: l5Pick(s, targets...), CharacterID: l5Pick(s, chars...),
			StartAfter: l5Pick[int64](s, 0, 0, 50, 5000, 20000, 200000)})
	}
	b, err := json.Marshal(pins)
	if err != nil {
		panic(err)
	}
	in.AssistPins = b
}

// l5EachAssigned runs f over tame generated inputs with characters.
func l5EachAssigned(t *testing.T, f func(t *testing.T, in PlanInput, snap Snapshots, r *PlanResult)) {
	d := loadTestPack(t, "mini.json")
	assigned := 0
	for seed := int64(1); seed <= l5Cases; seed++ {
		s := l5Rand{rand.New(rand.NewSource(seed))}
		in, snap := l5Gen(s, false)
		l5Assign(s, &in, &snap)
		r, err := Plan(d, in, snap)
		require.NoError(t, err, "seed %d: %s", seed, l5JSON(in, snap))
		for _, j := range r.Jobs {
			if j.CharacterID != 0 {
				assigned++
				break
			}
		}
		f(t, in, snap, r)
		if t.Failed() {
			t.Logf("seed %d: input %s", seed, l5JSON(in, snap))
			return
		}
	}
	require.Greater(t, assigned, l5Cases/4, "the generator must reach assigned plans")
}

// P4: with no character, or with pools no job ever waits on, the list
// scheduler gives the unlimited schedule.
func TestLayer5ListEqualsUnlimited(t *testing.T) {
	l5Each(t, false, func(t *testing.T, d *Data, in PlanInput, snap Snapshots) {
		l5ListEqualsCheck(t, d, in, snap)
	})
}

// l5ListEqualsCheck is P4 on one input with no character and no startAfter.
func l5ListEqualsCheck(t testing.TB, d *Data, in PlanInput, snap Snapshots) {
	r, _, err := l5Plan(t, d, in, snap)
	require.NoError(t, err)
	want := runSchedule(r.Jobs, nil)
	got := runSlots(r.Jobs, nil, nil, nil, nil, nil)
	require.Equal(t, want, got)
	n := len(r.Jobs)
	char := make([]int64, n)
	big := map[poolKey]*pool{}
	for i := range char {
		char[i] = 90
	}
	for _, fam := range slotFamilies {
		big[poolKey{90, fam}] = newPool(make([]int64, n+1))
	}
	got = runSlots(r.Jobs, nil, nil, nil, char, big)
	require.Equal(t, want, got)
	// Through Plan: every node on character 90, with slots to spare.
	if n == 0 || n >= maxSlotCount {
		return
	}
	in.AssignmentUnit = map[string]AssignmentUnit{}
	for _, nd := range r.Nodes {
		if nd.Kind != KindResearch {
			in.AssignmentUnit[nodeText(nd.Key)] = AssignmentUnit{Member: "m1", CharacterID: 90}
		}
	}
	snap.Slots = map[int64]SlotCount{90: {Manufacturing: maxSlotCount, Science: maxSlotCount, Reactions: maxSlotCount}}
	r2, _, err := l5Plan(t, d, in, snap)
	require.NoError(t, err)
	require.Equal(t, r.Makespan, r2.Makespan)
	require.Equal(t, r.CriticalPath, r2.CriticalPath)
	require.Len(t, r2.Jobs, n)
	for i := range r.Jobs {
		require.Equal(t, r.Jobs[i].Start, r2.Jobs[i].Start, r.Jobs[i].ID)
		require.Equal(t, r.Jobs[i].End, r2.Jobs[i].End, r.Jobs[i].ID)
	}
}

// P1: no pool ever runs more jobs than its size, a busyUntil entry e holding
// one slot over [0, e).
func TestLayer5PoolSlots(t *testing.T) {
	pooled := 0
	l5EachAssigned(t, func(t *testing.T, in PlanInput, snap Snapshots, r *PlanResult) {
		pooled += l5PoolCheck(t, &snap, r)
	})
	require.Positive(t, pooled, "the generator must reach pooled jobs")
}

// l5PoolCheck is P1 on one plan; it returns the number of pools checked.
func l5PoolCheck(t testing.TB, snap *Snapshots, r *PlanResult) int {
	type ev struct{ at, d int64 }
	evs := map[poolKey][]ev{}
	for _, j := range r.Jobs {
		fam := slotFamily(j.Activity)
		if j.CharacterID == 0 || j.Seconds == 0 || fam == "" {
			continue
		}
		k := poolKey{j.CharacterID, fam}
		evs[k] = append(evs[k], ev{j.Start, 1}, ev{j.End, -1})
	}
	pooled := 0
	for k, e := range evs {
		size, free, _ := poolInit(snap, k.char, k.fam)
		if size == 0 {
			continue // assignment_no_slots: the jobs run outside any pool
		}
		pooled++
		for _, f := range free {
			if f > 0 {
				e = append(e, ev{0, 1}, ev{f, -1})
			}
		}
		sort.Slice(e, func(a, b int) bool {
			if e[a].at != e[b].at {
				return e[a].at < e[b].at
			}
			return e[a].d < e[b].d // an end frees the slot before a start takes it
		})
		var run int64
		for _, x := range e {
			run += x.d
			require.LessOrEqual(t, run, size, "pool %d %s at %d", k.char, k.fam, x.at)
		}
	}
	return pooled
}

// P2: no job starts before every producer job of each Need prefix has ended,
// with pools in play; the critical path is a chain of jobs that end where the
// next starts, ending at the makespan.
func TestLayer5PrefixOrder(t *testing.T) {
	l5EachAssigned(t, func(t *testing.T, in PlanInput, snap Snapshots, r *PlanResult) {
		l5PrefixCheck(t, r)
	})
}

// l5PrefixCheck is P2 on one plan.
func l5PrefixCheck(t testing.TB, r *PlanResult) {
	prod := producerJobs(r.Jobs)
	for _, j := range r.Jobs {
		require.Equal(t, j.Start+j.Seconds, j.End, j.ID)
		for _, nd := range j.Needs {
			for _, p := range needProducers(prod, nd) {
				require.LessOrEqual(t, r.Jobs[p].End, j.Start, "%s before %s", j.ID, r.Jobs[p].ID)
			}
		}
	}
	at := map[string]PlanJob{}
	for _, j := range r.Jobs {
		at[j.ID] = j
	}
	for i := 1; i < len(r.CriticalPath); i++ {
		require.Equal(t, at[r.CriticalPath[i-1]].End, at[r.CriticalPath[i]].Start, "critical step %d", i)
	}
	if n := len(r.CriticalPath); n > 0 {
		require.Equal(t, r.Makespan, at[r.CriticalPath[n-1]].End)
	}
}

// pinPlan plans 2 units of the mini T2 product, whose chain is a copy, an
// invention and two manufacturing jobs, with the given pins and snapshot.
func pinPlan(t *testing.T, pins string, units map[string]AssignmentUnit, snap Snapshots) *PlanResult {
	t.Helper()
	in := PlanInput{Targets: TargetInputs(Target{1003, 2}), PI: PIPlanned,
		Manufacturing: Facility{Security: "high"}, Reactions: Facility{Security: "null"},
		AssignmentUnit: units}
	in.Invention.Enabled = true
	if pins != "" {
		in.AssistPins = json.RawMessage(pins)
	}
	r, err := Plan(loadTestPack(t, "mini.json"), in, snap)
	require.NoError(t, err)
	return r
}

func pinJob(t *testing.T, r *PlanResult, id string) PlanJob {
	t.Helper()
	for _, j := range r.Jobs {
		if j.ID == id {
			return j
		}
	}
	t.Fatalf("no job %s", id)
	return PlanJob{}
}

func pinWarns(r *PlanResult) []string {
	var out []string
	for _, w := range r.Warnings {
		if w.Code == "pin_dependency_conflict" || w.Code == "pin_slot_conflict" {
			out = append(out, w.Code+"|"+w.JobID+"|"+w.Node+"|"+string(w.Severity)+"|"+w.Detail)
		}
	}
	return out
}

func TestPinWarnings(t *testing.T) {
	base := pinPlan(t, "", nil, Snapshots{})
	ready := pinJob(t, base, "1003:1:1").Start // the invention job's end
	require.Equal(t, pinJob(t, base, "2003:8:1").End, ready)
	require.Positive(t, ready)
	secs := pinJob(t, base, "1003:1:1").Seconds
	require.Positive(t, secs)
	one := Snapshots{Slots: map[int64]SlotCount{90: {Manufacturing: 1, Science: 1}}}

	// startAfter before the inputs: the inputs win, pin_dependency_conflict.
	r := pinPlan(t, `[{"target":"1003:1:1","characterId":90,"startAfter":100}]`, nil, one)
	require.Equal(t, ready, pinJob(t, r, "1003:1:1").Start)
	require.Equal(t, []string{fmt.Sprintf("pin_dependency_conflict|1003:1:1|1003:1|warn|inputs ready %d s after startAfter", ready-100)}, pinWarns(r))

	// startAfter at or after the inputs: the job waits for it, no warning.
	for _, after := range []int64{ready, ready + 1000} {
		r = pinPlan(t, fmt.Sprintf(`[{"target":"1003:1:1","characterId":90,"startAfter":%d}]`, after), nil, one)
		require.Equal(t, after, pinJob(t, r, "1003:1:1").Start)
		require.Equal(t, ready, pinJob(t, r, "1003:1:2").Start)
		require.Empty(t, pinWarns(r))
	}

	// Both jobs pinned by node key to one slot: the second waits for it. A
	// pin without startAfter sets no start, so waiting for its pool is no
	// conflict (coordinator ruling 2026-12-05).
	r = pinPlan(t, `[{"target":"1003:1","characterId":90}]`, nil, one)
	require.Equal(t, ready, pinJob(t, r, "1003:1:1").Start)
	require.Equal(t, ready+secs, pinJob(t, r, "1003:1:2").Start)
	require.Empty(t, pinWarns(r))

	// The same with a startAfter at the inputs: the second job waits past
	// it for the slot, pin_slot_conflict.
	r = pinPlan(t, fmt.Sprintf(`[{"target":"1003:1","characterId":90,"startAfter":%d}]`, ready), nil, one)
	require.Equal(t, ready+secs, pinJob(t, r, "1003:1:2").Start)
	require.Equal(t, []string{fmt.Sprintf("pin_slot_conflict|1003:1:2|1003:1|warn|waited %d s for a manufacturing slot", secs)}, pinWarns(r))

	// The same by stage, and a busy slot held past startAfter.
	busy := one
	busy.BusyUntil = map[int64]SlotBusy{90: {Manufacturing: []int64{ready + 5000}}}
	r = pinPlan(t, `[{"target":"hull-assembly","characterId":90,"startAfter":`+fmt.Sprint(ready+200)+`}]`, nil, busy)
	require.Equal(t, ready+5000, pinJob(t, r, "1003:1:1").Start)
	require.Equal(t, ready+5000+secs, pinJob(t, r, "1003:1:2").Start)
	require.Equal(t, []string{
		"pin_slot_conflict|1003:1:1|1003:1|warn|waited 4800 s for a manufacturing slot",
		fmt.Sprintf("pin_slot_conflict|1003:1:2|1003:1|warn|waited %d s for a manufacturing slot", 4800+secs),
	}, pinWarns(r))

	// An assignment unit is no pin: waiting for its slot raises nothing.
	r = pinPlan(t, "", map[string]AssignmentUnit{"1003:1": {Member: "m1", CharacterID: 90}}, one)
	require.Equal(t, ready+secs, pinJob(t, r, "1003:1:2").Start)
	require.Empty(t, pinWarns(r))

	// WIP units ready at 3600 are inputs too: before them startAfter is a
	// dependency conflict, and waiting for them is no slot wait.
	in := miniInput(Target{1001, 1})
	in.ME = 9
	in.AssistPins = json.RawMessage(`[{"target":"1001:1:1","characterId":90,"startAfter":600}]`)
	r = planBuildable3001(t, in, Snapshots{WIP: map[string]WIPEntry{"3001:1:1": {Done: 158, ReadyAt: 3600}}})
	require.Equal(t, int64(3600), pinJob(t, r, "1001:1:1").Start)
	require.Equal(t, []string{"pin_dependency_conflict|1001:1:1|1001:1|warn|inputs ready 3000 s after startAfter"}, pinWarns(r))
}

// P3: a pin is a constraint, never an override. A pinned job starts no
// earlier than its startAfter and no earlier than its inputs; a startAfter
// before the inputs raises pin_dependency_conflict and a job pinned with a
// startAfter kept waiting by its pool raises pin_slot_conflict (only then),
// both warn severity, never an
// error, on the pinned job only. P1 and P2 run over the same pinned inputs.
func TestLayer5PinConflict(t *testing.T) {
	seen := map[string]int{}
	l5EachAssigned(t, func(t *testing.T, in PlanInput, snap Snapshots, r *PlanResult) {
		l5PinConflictCheck(t, in, r, seen)
	})
	require.Positive(t, seen["pin_dependency_conflict"], "the generator must reach a dependency conflict")
	require.Positive(t, seen["pin_slot_conflict"], "the generator must reach a slot conflict")
}

// l5PinConflictCheck is P3 on one plan with no WIP: it counts the conflict
// warnings in seen.
func l5PinConflictCheck(t testing.TB, in PlanInput, r *PlanResult, seen map[string]int) {
	var pins []AssistPin
	if len(in.AssistPins) > 0 {
		require.NoError(t, json.Unmarshal(in.AssistPins, &pins))
	}
	pinAt := map[string]AssistPin{}
	for _, p := range pins {
		if _, ok := pinAt[p.Target]; !ok {
			pinAt[p.Target] = p
		}
	}
	stage := map[NodeKey]string{}
	for _, n := range r.Nodes {
		stage[n.Key] = n.Stage
	}
	pinOf := func(j PlanJob) (AssistPin, bool) {
		for _, k := range []string{j.ID, nodeText(jobNode(j)), stage[jobNode(j)]} {
			if p, ok := pinAt[k]; ok && k != "" {
				return p, true
			}
		}
		return AssistPin{}, false
	}
	warned := map[string]PlanWarning{}
	for _, w := range r.Warnings {
		if w.Code != "pin_dependency_conflict" && w.Code != "pin_slot_conflict" {
			continue
		}
		require.Equal(t, SeverityWarn, w.Severity, w.Code)
		require.NotEmpty(t, w.JobID, w.Code)
		require.NotEmpty(t, w.Node, w.Code)
		warned[w.Code+"|"+w.JobID] = w
		seen[w.Code]++
	}
	prod := producerJobs(r.Jobs)
	for _, j := range r.Jobs {
		var inputs int64
		for _, nd := range j.Needs {
			for _, p := range needProducers(prod, nd) {
				inputs = max64(inputs, r.Jobs[p].End)
			}
		}
		pin, pinned := pinOf(j)
		_, dep := warned["pin_dependency_conflict|"+j.ID]
		_, slot := warned["pin_slot_conflict|"+j.ID]
		if !pinned {
			require.False(t, dep || slot, "%s: a conflict on a job with no pin", j.ID)
			continue
		}
		require.Equal(t, pin.CharacterID, j.CharacterID, j.ID)
		require.GreaterOrEqual(t, j.Start, pin.StartAfter, j.ID)
		require.GreaterOrEqual(t, j.Start, inputs, j.ID)
		if pin.StartAfter > 0 && inputs > pin.StartAfter {
			require.True(t, dep, "%s: inputs at %d after startAfter %d", j.ID, inputs, pin.StartAfter)
		}
		if dep {
			require.Positive(t, pin.StartAfter, j.ID)
			require.Greater(t, j.Start, pin.StartAfter, j.ID)
		}
		if slot {
			require.NotEmpty(t, slotFamily(j.Activity), j.ID)
			require.Positive(t, pin.StartAfter, "%s: a slot conflict on a pin with no startAfter", j.ID)
			require.Greater(t, j.Start, max64(inputs, pin.StartAfter), j.ID)
		}
		// The generator sends no WIP, so the inputs are the whole floor:
		// a pin with startAfter whose job starts past it and its inputs
		// waited for its pool.
		if pin.StartAfter > 0 && j.Start > max64(inputs, pin.StartAfter) {
			require.True(t, slot, "%s: waited for a slot with no pin_slot_conflict", j.ID)
		}
	}
}

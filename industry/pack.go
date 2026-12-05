package industry

// This file holds the embedded SDE data pack of the industry engine and its
// loader (the package doc is in doc.go).

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
)

// Qty is a type id with a quantity.
type Qty struct {
	Type int32
	N    int64
}

// Activity is one industry activity of a blueprint. ProbE4 is set for
// activity 8 only (0.26 is 2600). TimeSkills is set for activity 1 only: the
// activity's required skills that carry manufactureTimePerLevel (SDE
// attribute 1982), sorted by skill id; an additive field, absent from older
// packs. ReqSkills is every skill the activity requires with its level (SDE
// industryActivitySkills), sorted by skill id, on any activity; an additive
// field (engine 2.2.0), absent from older packs (Data.hasReqSkills).
type Activity struct {
	ID         int8
	Time       int64
	Mats       []Qty
	Prods      []Qty
	ProbE4     int64
	TimeSkills []TimeSkill `json:",omitempty"`
	ReqSkills  []ReqSkill  `json:",omitempty"`
}

// ReqSkill is a skill an activity requires, at a level 0..5 (SDE
// industryActivitySkills).
type ReqSkill struct {
	Type  int32
	Level int8
}

// TimeSkill is a required skill of a manufacturing activity with its
// manufactureTimePerLevel in percent x 10000 (-1 is -10000): each trained
// level shortens the job by that percent (the Tech II construction and
// science skills; analysis 34 section 4.3).
type TimeSkill struct {
	Type int32
	E4   int64
}

// Blueprint is a published blueprint or reaction formula.
type Blueprint struct {
	ID      int32
	MaxRuns int64
	Acts    []Activity
}

// CopyRecipe is the copy activity (5) of a Tech I blueprint: the base seconds
// of one copy run, the most runs one copy may hold and the type the blueprint
// manufactures (0 when it has none), which keys the facility's rig filters.
// Mats are the materials one copy job consumes (SDE activity 5 has them for
// some blueprints, such as 13000).
type CopyRecipe struct {
	BlueprintID int32
	Time        int64
	MaxRuns     int64
	Product     int32
	Mats        []Qty
}

// CopyRecipe is the copy recipe of a blueprint, when the pack has one.
func (d *Data) CopyRecipe(blueprintID int32) (CopyRecipe, bool) {
	c, ok := d.copies[blueprintID]
	return c, ok
}

// ResearchRecipe is a research activity (3 TE, 4 ME) of a blueprint: the base
// seconds of the first level (level 1 of the research table) and the type the
// blueprint manufactures (0 when it has no manufacturing product), which keys
// the facility's rig filters. Mats are the materials one research job
// consumes, whatever the levels.
type ResearchRecipe struct {
	BlueprintID int32
	Activity    int8
	Time        int64
	Product     int32
	Mats        []Qty
}

type researchKey struct {
	bp  int32
	act int8
}

// mfgProduct is the first product of the blueprint's manufacturing activity.
func mfgProduct(bp Blueprint) int32 {
	for _, a := range bp.Acts {
		if a.ID == 1 && len(a.Prods) > 0 {
			return a.Prods[0].Type
		}
	}
	return 0
}

// ResearchRecipe is the research recipe of a blueprint and activity (3 or 4),
// when the pack has one.
func (d *Data) ResearchRecipe(blueprintID int32, activity int8) (ResearchRecipe, bool) {
	r, ok := d.research[researchKey{blueprintID, activity}]
	return r, ok
}

// Schematic is a planetary-industry schematic.
type Schematic struct {
	ID           int32
	CycleSeconds int64
	In           []Qty
	Out          Qty
}

// TypeRow is a type with its group and category. Name is empty when the pack
// was built without names. VolumeE4 is the volume in m3 times 10000: the
// SDE's packaged volume where it is set and above zero, otherwise its volume;
// zero means the SDE has none.
type TypeRow struct {
	ID, Group, Category int32
	Name                string
	VolumeE4            int64
}

// Filter is a target filter: the group set and the category set it matches.
type Filter struct {
	ID         int32
	Name       string
	Groups     []int32
	Categories []int32
}

// ModSource is one industry modifier source (a rig or a structure).
// Kind is material, time or cost; Filter is 0 when the SDE has none.
// BonusAttr is, for a rig row, the rig attribute that bonuses StructAttr: the
// modifyingAttributeID of the rig's structureID-domain effect on that
// structure attribute (2593/2594/2595 on most rigs, 2653 on Thukker rigs,
// 2713/2714 on reactor rigs). It is 0 on a structure's own row.
type ModSource struct {
	Type       int32
	Activity   int8
	Kind       string
	StructAttr int32
	Filter     int32
	BonusAttr  int32
}

// Attr is a dogma attribute value times 10000.
type Attr struct {
	Type, Attr int32
	E4         int64
}

// Pack is the JSON shape of the embedded data pack.
type Pack struct {
	Format     int
	SDEBuild   string
	Types      []TypeRow
	Blueprints []Blueprint
	Schematics []Schematic
	Filters    []Filter
	ModSources []ModSource
	Attrs      []Attr
	Seeded     []int32

	// Format 2 sections. A zero E4 field means the SDE has no such value.
	Decryptors []Decryptor
	Implants   []Implant
	Skills     []Skill
	Structures []Structure
	RigAttrs   []RigAttr
	Fees       []Fee
	MarketOnly []int32
	Research   Research
	Names      []NameRow
	Special    Special
}

// Decryptor is an invention decryptor: probability multiplier times 10000,
// and the ME, TE and max-run changes in whole units (percentage points for
// ME and TE).
type Decryptor struct {
	Type   int32
	ProbE4 int64
	ME     int64
	TE     int64
	Runs   int64
}

// Implant is a character implant that changes job time. Attr is the implant's
// own bonus attribute and E4 its value times 10000 (-1 percent is -10000).
// Activities lists the activity ids the bonus applies to.
type Implant struct {
	Type       int32
	Attr       int32
	E4         int64
	Activities []int8
}

// Skill is a skill whose per-level bonus changes job time. Attr is the
// skill's bonus attribute and E4 the value per level times 10000.
// Activities lists the activity ids the bonus applies to.
type Skill struct {
	Type       int32
	Attr       int32
	E4         int64
	Activities []int8
}

// Structure is an Upwell industry structure. The E4 fields are multipliers
// times 10000 (0.99 is 9900); ReactionTimeE4 is attribute 2721. There is no
// security-class field: the SDE has no per-structure sec-class attribute, the
// security multipliers live on the rigs (RigAttr) and the class of the system
// is the caller's input.
type Structure struct {
	Type           int32
	Group          int32
	RigSize        int32
	MaterialE4     int64
	CostE4         int64
	TimeE4         int64
	ReactionTimeE4 int64
}

// RigAttr is the size and the security multipliers 2355-2357 of one structure
// rig, times 10000. Its bonus values are in Pack.Attrs, found through
// ModSource.BonusAttr.
type RigAttr struct {
	Type   int32
	Size   int32
	HighE4 int64
	LowE4  int64
	NullE4 int64
}

// Fee is a job fee constant, a fraction times 10000 (4 percent is 400), with
// the game patch it comes from and its source. Source holds "UNVERIFIED"
// where the value is not confirmed.
type Fee struct {
	Key    string
	E4     int64
	Patch  string
	Source string
}

// Research is the research level table: Levels[i] is the raw multiplier for
// research level i+1, as the game states it (105 is 1.05), not times 10000 like E4 values. Source says where it comes from; "UNVERIFIED" until an
// in-game job confirms it.
type Research struct {
	Source string
	Levels []int64
}

// NameRow is a type name that is not in Types (a blueprint).
type NameRow struct {
	ID   int32
	Name string
}

// Special holds the ids of the types the capital and supercapital rules name.
type Special struct {
	SupercapShipyard int32
	CapShipyard      int32
	SovUpgrade       int32
}

// ProducerKind says how a type is produced.
type ProducerKind string

const (
	ProducerManufacturing ProducerKind = "manufacturing"
	ProducerReaction      ProducerKind = "reaction"
	ProducerSchematic     ProducerKind = "schematic"
	ProducerInvention     ProducerKind = "invention"
)

// Producer is the recipe that makes a type (or, for an invention, a blueprint).
type Producer struct {
	Kind        ProducerKind
	BlueprintID int32
	Activity    int8
	OutQty      int64
	Inputs      []Qty
	Time        int64
	MaxRuns     int64
	ProbE4      int64
}

// PackFormat is the pack format this loader reads.
const PackFormat = 3

// ErrPackFormat is wrapped by LoadPack when the pack has another format.
var ErrPackFormat = errors.New("industry pack: unsupported format")

type attrKey struct{ t, a int32 }

// LoadWarning is one load-time row drop. Code is "row_dropped" (a row the Data
// does not hold) or "duplicate_row" (a same-kind row with the same blueprint id
// repeated for one type; the first is kept). TypeID is the type the row would have
// made and Activity its activity (0 for a schematic). Detail is the reason: for
// row_dropped zero_output, zero_probability or unknown_input (an output or input type
// missing from Types); for duplicate_row "blueprint N repeated".
type LoadWarning struct {
	Code     string
	TypeID   int32
	Activity int8
	Detail   string
}

func (w LoadWarning) String() string {
	return fmt.Sprintf("%s: type %d activity %d: %s", w.Code, w.TypeID, w.Activity, w.Detail)
}

// Data is a loaded pack with its indexes. Every slice a Data method returns
// is a copy that the caller may change.
type Data struct {
	pack             Pack
	sha              string
	types            map[int32]TypeRow
	producers        map[int32][]Producer
	inventors        map[int32][]Producer
	copies           map[int32]CopyRecipe
	research         map[researchKey]ResearchRecipe
	seeded           map[int32]bool
	attrs            map[attrKey]int64
	modSourcesByType map[int32][]int
	timeSkills       map[int32][]TimeSkill // blueprint id -> manufacturing TimeSkills
	reqSkillsBy      map[reqSkillKey][]ReqSkill
	warnings         []string
	dropped          []LoadWarning
}

// LoadPack gunzips and decodes a pack (unknown fields and trailing bytes are
// an error, a wrong Format wraps ErrPackFormat) and builds the indexes. A row
// that would divide by zero or names an unknown type is dropped with a
// LoadWarning, so the Data never holds one.
func LoadPack(gzBytes []byte) (*Data, error) {
	zr, err := gzip.NewReader(bytes.NewReader(gzBytes))
	if err != nil {
		return nil, fmt.Errorf("industry pack: gunzip: %w", err)
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		return nil, fmt.Errorf("industry pack: gunzip: %w", err)
	}
	var head struct{ Format int }
	if err := json.NewDecoder(bytes.NewReader(raw)).Decode(&head); err != nil {
		return nil, fmt.Errorf("industry pack: decode: %w", err)
	}
	if head.Format != PackFormat {
		return nil, fmt.Errorf("%w: got %d, want %d", ErrPackFormat, head.Format, PackFormat)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var p Pack
	if err := dec.Decode(&p); err != nil {
		return nil, fmt.Errorf("industry pack: decode: %w", err)
	}
	if dec.More() {
		return nil, errors.New("industry pack: decode: trailing data after the pack")
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, errors.New("industry pack: decode: trailing data after the pack")
	}
	if !slices.IsSorted(p.MarketOnly) {
		return nil, errors.New("industry pack: MarketOnly is not sorted by type id")
	}
	if !slices.IsSortedFunc(p.Names, func(a, b NameRow) int { return cmp.Compare(a.ID, b.ID) }) {
		return nil, errors.New("industry pack: Names is not sorted by id")
	}
	sum := sha256.Sum256(raw)
	d := &Data{
		pack:             p,
		sha:              hex.EncodeToString(sum[:]),
		types:            make(map[int32]TypeRow, len(p.Types)),
		producers:        map[int32][]Producer{},
		inventors:        map[int32][]Producer{},
		copies:           map[int32]CopyRecipe{},
		research:         map[researchKey]ResearchRecipe{},
		seeded:           make(map[int32]bool, len(p.Seeded)),
		attrs:            make(map[attrKey]int64, len(p.Attrs)),
		modSourcesByType: map[int32][]int{},
		timeSkills:       map[int32][]TimeSkill{},
		reqSkillsBy:      map[reqSkillKey][]ReqSkill{},
		warnings:         []string{},
	}
	for _, t := range p.Types {
		d.types[t.ID] = t
	}
	for _, a := range p.Attrs {
		d.attrs[attrKey{a.Type, a.Attr}] = a.E4
	}
	for _, id := range p.Seeded {
		d.seeded[id] = true
	}
	for i, ms := range p.ModSources {
		d.modSourcesByType[ms.Type] = append(d.modSourcesByType[ms.Type], i)
	}
	for _, bp := range p.Blueprints {
		for _, act := range bp.Acts {
			if err := checkTimeSkills(bp.ID, act); err != nil {
				return nil, err
			}
			if err := checkReqSkills(bp.ID, act); err != nil {
				return nil, err
			}
			if len(act.ReqSkills) > 0 {
				d.reqSkillsBy[reqSkillKey{bp.ID, ActivityID(act.ID)}] = act.ReqSkills
			}
			if act.ID == 5 && act.Time > 0 {
				d.copies[bp.ID] = CopyRecipe{BlueprintID: bp.ID, Time: act.Time, MaxRuns: bp.MaxRuns,
					Product: mfgProduct(bp), Mats: act.Mats}
			}
			if (act.ID == 3 || act.ID == 4) && act.Time > 0 {
				d.research[researchKey{bp.ID, act.ID}] = ResearchRecipe{
					BlueprintID: bp.ID, Activity: act.ID, Time: act.Time, Product: mfgProduct(bp),
					Mats: act.Mats}
			}
			if act.ID == 1 && len(act.TimeSkills) > 0 {
				d.timeSkills[bp.ID] = act.TimeSkills
			}
			if act.ID != 1 && act.ID != 11 && act.ID != 8 {
				continue
			}
			for _, pr := range act.Prods {
				if why := d.rowProblem(pr, act.Mats, act.ID == 8, act.ProbE4); why != "" {
					d.drop(pr.Type, act.ID, why)
					continue
				}
				switch act.ID {
				case 1, 11:
					kind := ProducerManufacturing
					if act.ID == 11 {
						kind = ProducerReaction
					}
					d.addProducer(pr.Type, Producer{Kind: kind, BlueprintID: bp.ID, Activity: act.ID,
						OutQty: pr.N, Inputs: act.Mats, Time: act.Time, MaxRuns: bp.MaxRuns})
				case 8:
					d.addInventor(pr.Type, Producer{Kind: ProducerInvention,
						BlueprintID: bp.ID, Activity: 8, OutQty: pr.N, Inputs: act.Mats, Time: act.Time,
						MaxRuns: bp.MaxRuns, ProbE4: act.ProbE4})
				}
			}
		}
	}
	for _, s := range p.Schematics {
		if why := d.rowProblem(s.Out, s.In, false, 0); why != "" {
			d.drop(s.Out.Type, 0, why)
			continue
		}
		d.addProducer(s.Out.Type, Producer{Kind: ProducerSchematic, BlueprintID: s.ID,
			OutQty: s.Out.N, Inputs: s.In, Time: s.CycleSeconds})
	}
	for _, list := range d.producers {
		sort.SliceStable(list, func(i, j int) bool {
			if kindRank(list[i].Kind) != kindRank(list[j].Kind) {
				return kindRank(list[i].Kind) < kindRank(list[j].Kind)
			}
			return list[i].BlueprintID < list[j].BlueprintID
		})
	}
	typeIDs := make([]int32, 0, len(d.producers))
	for id := range d.producers {
		typeIDs = append(typeIDs, id)
	}
	slices.Sort(typeIDs)
	for _, id := range typeIDs {
		list := d.producers[id]
		if list[0].Kind != list[len(list)-1].Kind {
			d.warnings = append(d.warnings, fmt.Sprintf(
				"type %d has producers of several kinds; %s preferred", id, list[0].Kind))
		}
	}
	multi := 0
	for _, list := range d.inventors {
		slices.SortStableFunc(list, func(a, b Producer) int { return cmp.Compare(a.BlueprintID, b.BlueprintID) })
		if len(list) > 1 {
			multi++
		}
	}
	if multi > 0 {
		d.warnings = append(d.warnings, fmt.Sprintf(
			"%d invented blueprints have several inventors; lowest blueprint id used by Inventor", multi))
	}
	for _, w := range d.dropped {
		d.warnings = append(d.warnings, w.String())
	}
	sort.Strings(d.warnings)
	return d, nil
}

// rowProblem names why a row must be dropped, or returns "".
func (d *Data) rowProblem(out Qty, in []Qty, invention bool, probE4 int64) string {
	if out.N <= 0 {
		return "zero_output"
	}
	if invention && probE4 <= 0 {
		return "zero_probability"
	}
	if _, ok := d.types[out.Type]; !ok {
		return "unknown_input"
	}
	for _, m := range in {
		if _, ok := d.types[m.Type]; !ok {
			return "unknown_input"
		}
	}
	return ""
}

func (d *Data) drop(typeID int32, activity int8, detail string) {
	d.dropped = append(d.dropped, LoadWarning{Code: "row_dropped", TypeID: typeID, Activity: activity, Detail: detail})
}

func kindRank(k ProducerKind) int {
	switch k {
	case ProducerManufacturing:
		return 0
	case ProducerReaction:
		return 1
	case ProducerSchematic:
		return 2
	}
	return 3
}

// addInventor records an invention recipe for an invented blueprint. A blueprint id
// repeated for one product is a duplicate row: the first is kept and a duplicate_row
// warning is recorded, as addProducer does.
func (d *Data) addInventor(typeID int32, np Producer) {
	for _, cur := range d.inventors[typeID] {
		if cur.BlueprintID == np.BlueprintID {
			d.dropped = append(d.dropped, LoadWarning{Code: "duplicate_row", TypeID: typeID, Activity: np.Activity,
				Detail: fmt.Sprintf("blueprint %d repeated", np.BlueprintID)})
			return
		}
	}
	d.inventors[typeID] = append(d.inventors[typeID], np)
}

// addProducer records a producer. Producers of different kinds are all kept
// (ids are only compared inside a kind); for two producers of one kind the
// lowest id is kept and a warning is recorded.
func (d *Data) addProducer(typeID int32, np Producer) {
	list := d.producers[typeID]
	for i, cur := range list {
		if cur.Kind != np.Kind {
			continue
		}
		if cur.BlueprintID == np.BlueprintID {
			d.dropped = append(d.dropped, LoadWarning{Code: "duplicate_row", TypeID: typeID, Activity: np.Activity,
				Detail: fmt.Sprintf("blueprint %d repeated", np.BlueprintID)})
			return
		}
		keep, drop := cur, np
		if np.BlueprintID < cur.BlueprintID {
			keep, drop = np, cur
			list[i] = np
		}
		d.warnings = append(d.warnings, fmt.Sprintf("type %d has two producers: %s %d kept, %s %d ignored",
			typeID, keep.Kind, keep.BlueprintID, drop.Kind, drop.BlueprintID))
		return
	}
	d.producers[typeID] = append(list, np)
}

func cloneProducer(p Producer) Producer {
	p.Inputs = slices.Clone(p.Inputs)
	return p
}

func cloneProducers(l []Producer) []Producer {
	if l == nil {
		return nil
	}
	out := make([]Producer, len(l))
	for i, p := range l {
		out[i] = cloneProducer(p)
	}
	return out
}

// SHA256 is the hex SHA-256 of the uncompressed pack JSON.
func (d *Data) SHA256() string { return d.sha }

// SDEBuild is the SDE build the pack was made from.
func (d *Data) SDEBuild() string { return d.pack.SDEBuild }

// Format is the pack format version.
func (d *Data) Format() int { return d.pack.Format }

// LoadWarnings lists load-time anomalies, sorted; empty, never nil.
func (d *Data) LoadWarnings() []string { return slices.Clone(d.warnings) }

// DroppedRows lists the rows the loader dropped, in pack order; nil when none.
func (d *Data) DroppedRows() []LoadWarning { return slices.Clone(d.dropped) }

// Type returns the type row.
func (d *Data) Type(id int32) (TypeRow, bool) { t, ok := d.types[id]; return t, ok }

// AttrE4 returns a kept dogma attribute times 10000.
func (d *Data) AttrE4(typeID, attr int32) (int64, bool) {
	v, ok := d.attrs[attrKey{typeID, attr}]
	return v, ok
}

// Producer returns the preferred recipe that makes a type: the first of
// Producers.
func (d *Data) Producer(typeID int32) (Producer, bool) {
	l := d.producers[typeID]
	if len(l) == 0 {
		return Producer{}, false
	}
	return cloneProducer(l[0]), true
}

// Producers returns every recipe that makes a type, one per kind, in kind
// order manufacturing, reaction, schematic; nil when none.
func (d *Data) Producers(typeID int32) []Producer { return cloneProducers(d.producers[typeID]) }

// TimeSkills is the manufacturing TimeSkills of a blueprint (nil when it has none).
func (d *Data) TimeSkills(blueprintID int32) []TimeSkill {
	return slices.Clone(d.timeSkills[blueprintID])
}

// checkTimeSkills rejects TimeSkills the time term cannot read: on an activity
// other than manufacturing (1), not strictly increasing by skill id (the
// builder sorts them, and a repeated skill would apply twice), or with an E4
// outside -100000..0 (at most -10 % per level; a positive value would slow
// the job).
func checkTimeSkills(bpID int32, act Activity) error {
	if len(act.TimeSkills) == 0 {
		return nil
	}
	if act.ID != 1 {
		return fmt.Errorf("industry pack: blueprint %d activity %d has TimeSkills; only manufacturing (1) may", bpID, act.ID)
	}
	for i, ts := range act.TimeSkills {
		if i > 0 && ts.Type <= act.TimeSkills[i-1].Type {
			return fmt.Errorf("industry pack: blueprint %d TimeSkills are not strictly increasing by skill id", bpID)
		}
		if ts.E4 < -100000 || ts.E4 > 0 {
			return fmt.Errorf("industry pack: blueprint %d TimeSkills skill %d E4 %d out of range -100000..0", bpID, ts.Type, ts.E4)
		}
	}
	return nil
}

// reqSkillKey is a blueprint activity.
type reqSkillKey struct {
	bp  int32
	act ActivityID
}

// reqSkills is the required skills of a blueprint's activity (a copy; nil
// when it requires none or the pack has no ReqSkills, see hasReqSkills).
func (d *Data) reqSkills(blueprintID int32, act ActivityID) []ReqSkill {
	return slices.Clone(d.reqSkillsBy[reqSkillKey{blueprintID, act}])
}

// hasReqSkills reports whether the pack carries ReqSkills: true when any
// activity has a non-empty list. A pack built before engine 2.2.0 has none,
// and then no activity's requirements are known (plan D13).
func (d *Data) hasReqSkills() bool { return len(d.reqSkillsBy) > 0 }

// checkReqSkills rejects ReqSkills the skill check cannot read: not strictly
// increasing by skill id (the builder sorts them), a skill id <= 0, or a
// level outside 0..5.
func checkReqSkills(bpID int32, act Activity) error {
	for i, rs := range act.ReqSkills {
		if i > 0 && rs.Type <= act.ReqSkills[i-1].Type {
			return fmt.Errorf("industry pack: blueprint %d activity %d ReqSkills are not strictly increasing by skill id", bpID, act.ID)
		}
		if rs.Type <= 0 {
			return fmt.Errorf("industry pack: blueprint %d activity %d ReqSkills skill id %d", bpID, act.ID, rs.Type)
		}
		if rs.Level < 0 || rs.Level > 5 {
			return fmt.Errorf("industry pack: blueprint %d activity %d ReqSkills skill %d level %d out of range 0..5", bpID, act.ID, rs.Type, rs.Level)
		}
	}
	return nil
}

// mfgTimeSkills is the TimeSkills of the blueprint that manufactures a type:
// the manufacturing producer the planner uses. The loader keeps one producer
// per kind (the lowest blueprint id, addProducer), so it is the blueprint of
// every manufacturing job of the type (TestTimeSkillsTwoProducers).
func (d *Data) mfgTimeSkills(productTypeID int32) []TimeSkill {
	for _, pr := range d.producers[productTypeID] {
		if pr.Kind == ProducerManufacturing {
			return d.timeSkills[pr.BlueprintID]
		}
	}
	return nil
}

// Seeded reports whether an NPC corporation sells the blueprint.
func (d *Data) Seeded(blueprintID int32) bool { return d.seeded[blueprintID] }

// Inventor returns the invention recipe with the lowest blueprint id that
// makes a blueprint; Inventors lists all of them.
func (d *Data) Inventor(blueprintID int32) (Producer, bool) {
	l := d.inventors[blueprintID]
	if len(l) == 0 {
		return Producer{}, false
	}
	return cloneProducer(l[0]), true
}

// PickInventor chooses the invention recipe of a T2 blueprint. One inventor
// leaves nothing to choose. With several, products maps a T1 blueprint to the
// product the user picked for it (a T2 blueprint id or the type id of the T2
// item it builds); the first inventor, in blueprint-id order, whose pick
// names this T2 blueprint wins. With no such pick the lowest blueprint id is
// used and defaulted is true. ok is false when nothing invents the blueprint.
func (d *Data) PickInventor(t2bp int32, products map[int32]int32) (p Producer, defaulted, ok bool) {
	l := d.inventors[t2bp]
	if len(l) == 0 {
		return Producer{}, false, false
	}
	if len(l) == 1 {
		return cloneProducer(l[0]), false, true
	}
	for _, c := range l {
		if want, has := products[c.BlueprintID]; has && d.namesBlueprint(want, t2bp) {
			return cloneProducer(c), false, true
		}
	}
	return cloneProducer(l[0]), true, true
}

// namesBlueprint reports whether id is the T2 blueprint or the item it builds.
func (d *Data) namesBlueprint(id, t2bp int32) bool {
	if id == t2bp {
		return true
	}
	for _, pr := range d.producers[id] {
		if pr.Kind == ProducerManufacturing && pr.BlueprintID == t2bp {
			return true
		}
	}
	return false
}

// Inventors returns every invention recipe that makes a blueprint, sorted by
// blueprint id (then by input order, stable); nil when none.
func (d *Data) Inventors(blueprintID int32) []Producer {
	return cloneProducers(d.inventors[blueprintID])
}

// Decryptors lists the invention decryptors, sorted by type id.
func (d *Data) Decryptors() []Decryptor { return slices.Clone(d.pack.Decryptors) }

// Implants lists the job-time implants, sorted by type id.
func (d *Data) Implants() []Implant {
	return cloneActs(d.pack.Implants, func(i Implant) []int8 { return i.Activities }, func(i *Implant, a []int8) { i.Activities = a })
}

// Skills lists the job-time skills, sorted by type id.
func (d *Data) Skills() []Skill {
	return cloneActs(d.pack.Skills, func(s Skill) []int8 { return s.Activities }, func(s *Skill, a []int8) { s.Activities = a })
}

func cloneActs[T any](in []T, get func(T) []int8, set func(*T, []int8)) []T {
	out := slices.Clone(in)
	for i := range out {
		set(&out[i], slices.Clone(get(out[i])))
	}
	return out
}

// Structures lists the Upwell industry structures, sorted by type id.
func (d *Data) Structures() []Structure { return slices.Clone(d.pack.Structures) }

// RigAttrs lists the structure rig attributes, sorted by type id.
func (d *Data) RigAttrs() []RigAttr { return slices.Clone(d.pack.RigAttrs) }

// Fees lists the fee constants, sorted by key.
func (d *Data) Fees() []Fee { return slices.Clone(d.pack.Fees) }

// Fee returns the fee constant with the key.
func (d *Data) Fee(key string) (Fee, bool) {
	for _, f := range d.pack.Fees {
		if f.Key == key {
			return f, true
		}
	}
	return Fee{}, false
}

// ResearchTable returns the research level table.
func (d *Data) ResearchTable() Research {
	r := d.pack.Research
	r.Levels = slices.Clone(r.Levels)
	return r
}

// MarketOnly lists the types that have no producer and no seeding, sorted.
func (d *Data) MarketOnly() []int32 { return slices.Clone(d.pack.MarketOnly) }

// IsMarketOnly reports whether a type has no producer and no seeding.
func (d *Data) IsMarketOnly(id int32) bool {
	_, ok := slices.BinarySearch(d.pack.MarketOnly, id)
	return ok
}

// Special returns the ids of the capital-rule types.
func (d *Data) Special() Special { return d.pack.Special }

// Name returns the name of a type or a blueprint, empty when unknown.
func (d *Data) Name(id int32) string {
	if t, ok := d.types[id]; ok && t.Name != "" {
		return t.Name
	}
	i, ok := slices.BinarySearchFunc(d.pack.Names, id, func(n NameRow, id int32) int { return cmp.Compare(n.ID, id) })
	if ok {
		return d.pack.Names[i].Name
	}
	return ""
}

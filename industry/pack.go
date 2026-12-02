// Package industry holds the embedded SDE data pack of the industry engine and
// its loader. It must stay free of the sde and sqlite packages, which do not
// build for js/wasm; only cmd/industrypack reads the SDE.
//
// Data is read-only after LoadPack. Every slice a Data method returns is a
// copy, so callers may change it without touching the pack.
package industry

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
// activity 8 only (0.26 is 2600).
type Activity struct {
	ID     int8
	Time   int64
	Mats   []Qty
	Prods  []Qty
	ProbE4 int64
}

// Blueprint is a published blueprint or reaction formula.
type Blueprint struct {
	ID      int32
	MaxRuns int64
	Acts    []Activity
}

// Schematic is a planetary-industry schematic.
type Schematic struct {
	ID           int32
	CycleSeconds int64
	In           []Qty
	Out          Qty
}

// TypeRow is a type with its group and category. Name is empty when the pack
// was built without names.
type TypeRow struct {
	ID, Group, Category int32
	Name                string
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
type ModSource struct {
	Type       int32
	Activity   int8
	Kind       string
	StructAttr int32
	Filter     int32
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
const PackFormat = 1

// ErrPackFormat is wrapped by LoadPack when the pack has another format.
var ErrPackFormat = errors.New("industry pack: unsupported format")

type attrKey struct{ t, a int32 }

// LoadWarning is one load-time row drop: Code is "row_dropped", TypeID the
// type the row would have made, Activity its activity (0 for a schematic) and
// Detail the reason: zero_output, zero_probability or unknown_input (an
// output or input type missing from Types).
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
	seeded           map[int32]bool
	attrs            map[attrKey]int64
	modSourcesByType map[int32][]int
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
	if p.Format != PackFormat {
		return nil, fmt.Errorf("%w: got %d, want %d", ErrPackFormat, p.Format, PackFormat)
	}
	sum := sha256.Sum256(raw)
	d := &Data{
		pack:             p,
		sha:              hex.EncodeToString(sum[:]),
		types:            make(map[int32]TypeRow, len(p.Types)),
		producers:        map[int32][]Producer{},
		inventors:        map[int32][]Producer{},
		seeded:           make(map[int32]bool, len(p.Seeded)),
		attrs:            make(map[attrKey]int64, len(p.Attrs)),
		modSourcesByType: map[int32][]int{},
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
					d.inventors[pr.Type] = append(d.inventors[pr.Type], Producer{Kind: ProducerInvention,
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

// Inventors returns every invention recipe that makes a blueprint, sorted by
// blueprint id (then by input order, stable); nil when none.
func (d *Data) Inventors(blueprintID int32) []Producer {
	return cloneProducers(d.inventors[blueprintID])
}

// Package industry holds the embedded SDE data pack of the industry engine and
// its loader. It must stay free of the sde and sqlite packages, which do not
// build for js/wasm; only cmd/industrypack reads the SDE.
package industry

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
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

type attrKey struct{ t, a int32 }

// Data is a loaded pack with its indexes.
type Data struct {
	pack      Pack
	sha       string
	types     map[int32]TypeRow
	producers map[int32]Producer
	inventors map[int32][]Producer
	seeded    map[int32]bool
	attrs     map[attrKey]int64
	warnings  []string
}

// LoadPack gunzips and decodes a pack (unknown fields are an error) and
// builds the indexes.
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
	sum := sha256.Sum256(raw)
	d := &Data{
		pack:      p,
		sha:       hex.EncodeToString(sum[:]),
		types:     make(map[int32]TypeRow, len(p.Types)),
		producers: map[int32]Producer{},
		inventors: map[int32][]Producer{},
		seeded:    make(map[int32]bool, len(p.Seeded)),
		attrs:     make(map[attrKey]int64, len(p.Attrs)),
		warnings:  []string{},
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
	for _, bp := range p.Blueprints {
		for _, act := range bp.Acts {
			switch act.ID {
			case 1, 11:
				kind := ProducerManufacturing
				if act.ID == 11 {
					kind = ProducerReaction
				}
				for _, pr := range act.Prods {
					d.addProducer(pr.Type, Producer{Kind: kind, BlueprintID: bp.ID, Activity: act.ID,
						OutQty: pr.N, Inputs: act.Mats, Time: act.Time, MaxRuns: bp.MaxRuns})
				}
			case 8:
				for _, pr := range act.Prods {
					d.inventors[pr.Type] = append(d.inventors[pr.Type], Producer{Kind: ProducerInvention,
						BlueprintID: bp.ID, Activity: 8, OutQty: pr.N, Inputs: act.Mats, Time: act.Time,
						MaxRuns: bp.MaxRuns, ProbE4: act.ProbE4})
				}
			}
		}
	}
	for _, s := range p.Schematics {
		d.addProducer(s.Out.Type, Producer{Kind: ProducerSchematic, BlueprintID: s.ID,
			OutQty: s.Out.N, Inputs: s.In, Time: s.CycleSeconds})
	}
	multi := 0
	for _, list := range d.inventors {
		sort.Slice(list, func(i, j int) bool { return list[i].BlueprintID < list[j].BlueprintID })
		if len(list) > 1 {
			multi++
		}
	}
	if multi > 0 {
		d.warnings = append(d.warnings, fmt.Sprintf(
			"%d invented blueprints have several inventors; lowest blueprint id used by Inventor", multi))
	}
	sort.Strings(d.warnings)
	return d, nil
}

// addProducer keeps the lowest blueprint id when a type has two producers
// and records a warning.
func (d *Data) addProducer(typeID int32, np Producer) {
	cur, ok := d.producers[typeID]
	if !ok {
		d.producers[typeID] = np
		return
	}
	keep, drop := cur, np
	if np.BlueprintID < cur.BlueprintID {
		keep, drop = np, cur
		d.producers[typeID] = np
	}
	d.warnings = append(d.warnings, fmt.Sprintf("type %d has two producers: %s %d kept, %s %d ignored",
		typeID, keep.Kind, keep.BlueprintID, drop.Kind, drop.BlueprintID))
}

// SHA256 is the hex SHA-256 of the uncompressed pack JSON.
func (d *Data) SHA256() string { return d.sha }

// SDEBuild is the SDE build the pack was made from.
func (d *Data) SDEBuild() string { return d.pack.SDEBuild }

// Format is the pack format version.
func (d *Data) Format() int { return d.pack.Format }

// LoadWarnings lists load-time anomalies, sorted; empty, never nil.
func (d *Data) LoadWarnings() []string { return d.warnings }

// Type returns the type row.
func (d *Data) Type(id int32) (TypeRow, bool) { t, ok := d.types[id]; return t, ok }

// AttrE4 returns a kept dogma attribute times 10000.
func (d *Data) AttrE4(typeID, attr int32) (int64, bool) {
	v, ok := d.attrs[attrKey{typeID, attr}]
	return v, ok
}

// Producer returns the recipe that makes a type.
func (d *Data) Producer(typeID int32) (Producer, bool) { p, ok := d.producers[typeID]; return p, ok }

// Seeded reports whether an NPC corporation sells the blueprint.
func (d *Data) Seeded(blueprintID int32) bool { return d.seeded[blueprintID] }

// Inventor returns the invention recipe with the lowest blueprint id that
// makes a blueprint; Inventors lists all of them.
func (d *Data) Inventor(blueprintID int32) (Producer, bool) {
	l := d.inventors[blueprintID]
	if len(l) == 0 {
		return Producer{}, false
	}
	return l[0], true
}

// Inventors returns every invention recipe that makes a blueprint, sorted by
// blueprint id; nil when none.
func (d *Data) Inventors(blueprintID int32) []Producer { return d.inventors[blueprintID] }

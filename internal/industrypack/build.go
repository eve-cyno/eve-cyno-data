// Package industrypack builds the industry data pack from the SDE SQLite file. It is
// the only SDE reader of the industry engine. cmd/industrypack writes the embedded
// pack with it; dataapi builds the pack in memory at startup.
package industrypack

import (
	"bytes"
	"compress/gzip"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	_ "modernc.org/sqlite"

	"eve-cyno.dev/go/data/industry"
)

var activityIDs = map[string]int8{
	"manufacturing": 1, "researchTime": 3, "researchMaterial": 4,
	"copying": 5, "invention": 8, "reaction": 11,
}

var keptAttrs = []int32{2600, 2601, 2602, 2721, 2593, 2594, 2595, 2713, 2714, 2355, 2356, 2357, 1547}

// Run builds the pack from the SDE at sdePath and writes it gzipped to out. An empty
// version reads the "<sdePath>.build" label. It returns the one-line summary.
func Run(sdePath, out string, names bool, version string) (string, error) {
	p, err := BuildFile(sdePath, version, names)
	if err != nil {
		return "", err
	}
	raw, gz, err := Encode(p, gzip.BestCompression)
	if err != nil {
		return "", err
	}
	if err := writeAtomic(out, gz); err != nil {
		return "", err
	}
	return fmt.Sprintf("pack: %d types, %d blueprints, %d schematics, %d filters, %d modsources, %d attrs, %d seeded; %d decryptors, %d implants, %d skills, %d structures, %d rigs, %d market-only; %d bytes json, %d bytes gz",
		len(p.Types), len(p.Blueprints), len(p.Schematics), len(p.Filters), len(p.ModSources), len(p.Attrs), len(p.Seeded),
		len(p.Decryptors), len(p.Implants), len(p.Skills), len(p.Structures), len(p.RigAttrs), len(p.MarketOnly), len(raw), len(gz)), nil
}

// BuildFile builds the pack from the SDE SQLite file at sdePath, read-only. An empty
// version reads the label from "<sdePath>.build".
func BuildFile(sdePath, version string, names bool) (*industry.Pack, error) {
	if version == "" {
		b, err := os.ReadFile(sdePath + ".build")
		if err != nil {
			return nil, fmt.Errorf("no version and no %s.build: %w", sdePath, err)
		}
		version = strings.TrimSpace(string(b))
	}
	db, err := sql.Open("sqlite", "file:"+sdePath+"?mode=ro")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	return build(db, version, names)
}

// Encode returns the pack JSON and its gzip at the given compression level.
func Encode(p *industry.Pack, level int) (raw, gz []byte, err error) {
	raw, err = json.Marshal(p)
	if err != nil {
		return nil, nil, err
	}
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, level)
	if err != nil {
		return nil, nil, err
	}
	if _, err := zw.Write(raw); err != nil {
		return nil, nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, nil, err
	}
	return raw, buf.Bytes(), nil
}

// Load builds the pack from the SDE file and loads it through the same decoder as the
// embedded pack, so both paths share one validation. The gzip level is the fastest one:
// the bytes never leave memory.
func Load(sdePath string) (*industry.Data, error) {
	p, err := BuildFile(sdePath, "", true)
	if err != nil {
		return nil, err
	}
	_, gz, err := Encode(p, gzip.BestSpeed)
	if err != nil {
		return nil, err
	}
	return industry.LoadPack(gz)
}

func writeAtomic(out string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(out), ".pack-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), out)
}

func e4(f float64, what string) (int64, error) {
	x := f * 10000
	r := math.Round(x)
	if math.Abs(x-r) > 1e-9 {
		return 0, fmt.Errorf("%s: %v is not an integer E4 value", what, f)
	}
	return int64(r), nil
}

func build(db *sql.DB, version string, names bool) (*industry.Pack, error) {
	p := &industry.Pack{Format: industry.PackFormat, SDEBuild: version,
		Types: []industry.TypeRow{}, Blueprints: []industry.Blueprint{}, Schematics: []industry.Schematic{},
		Filters: []industry.Filter{}, ModSources: []industry.ModSource{}, Attrs: []industry.Attr{}, Seeded: []int32{},
		Decryptors: []industry.Decryptor{}, Implants: []industry.Implant{}, Skills: []industry.Skill{},
		Structures: []industry.Structure{}, RigAttrs: []industry.RigAttr{}, Fees: fees(), MarketOnly: []int32{},
		Research: researchTable(), Names: []industry.NameRow{}}
	need := map[int32]bool{}

	// Published blueprints and their activities.
	bpIdx := map[int32]*industry.Blueprint{}
	rows, err := db.Query(`SELECT CAST(b.typeID AS INTEGER), CAST(b.maxProductionLimit AS INTEGER)
		FROM industryBlueprints b JOIN invTypes t ON t.typeID = CAST(b.typeID AS INTEGER)
		WHERE t.published = 1 ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var b industry.Blueprint
		if err := rows.Scan(&b.ID, &b.MaxRuns); err != nil {
			return nil, err
		}
		b.Acts = []industry.Activity{}
		p.Blueprints = append(p.Blueprints, b)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for i := range p.Blueprints {
		bpIdx[p.Blueprints[i].ID] = &p.Blueprints[i]
	}
	actIdx := map[[2]int32]*industry.Activity{}
	rows, err = db.Query(`SELECT blueprint_typeID, activityID, time FROM industryActivity
		WHERE activityID IN (1,3,4,5,8,11) ORDER BY 1, 2`)
	if err != nil {
		return nil, err
	}
	type actRow struct {
		bp  int32
		act industry.Activity
	}
	var acts []actRow
	for rows.Next() {
		var bp int32
		var a industry.Activity
		if err := rows.Scan(&bp, &a.ID, &a.Time); err != nil {
			return nil, err
		}
		a.Mats, a.Prods = []industry.Qty{}, []industry.Qty{}
		acts = append(acts, actRow{bp, a})
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for _, ar := range acts {
		b := bpIdx[ar.bp]
		if b == nil {
			continue
		}
		b.Acts = append(b.Acts, ar.act)
	}
	// Index after every append: the pointers must not outlive a reallocation.
	for i := range p.Blueprints {
		b := &p.Blueprints[i]
		for j := range b.Acts {
			actIdx[[2]int32{b.ID, int32(b.Acts[j].ID)}] = &b.Acts[j]
		}
	}
	for _, q := range []struct {
		sql  string
		prod bool
	}{
		{`SELECT blueprint_typeID, activityID, material_typeID, quantity FROM industryActivityMaterials
			WHERE activityID IN (1,3,4,5,8,11) ORDER BY 1,2,3`, false},
		{`SELECT blueprint_typeID, activityID, product_typeID, quantity FROM industryActivityProducts
			WHERE activityID IN (1,3,4,5,8,11) ORDER BY 1,2,3`, true},
	} {
		rows, err := db.Query(q.sql)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var bp, act int32
			var qt industry.Qty
			if err := rows.Scan(&bp, &act, &qt.Type, &qt.N); err != nil {
				return nil, err
			}
			a := actIdx[[2]int32{bp, act}]
			if a == nil {
				continue
			}
			need[qt.Type] = true
			if q.prod {
				a.Prods = append(a.Prods, qt)
			} else {
				a.Mats = append(a.Mats, qt)
			}
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	// Invention probability: one value per activity.
	rows, err = db.Query(`SELECT blueprint_typeID, product_typeID, probability FROM industryActivityProbabilities
		WHERE activityID = 8 ORDER BY 1, 2`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var bp, prod int32
		var pr float64
		if err := rows.Scan(&bp, &prod, &pr); err != nil {
			return nil, err
		}
		a := actIdx[[2]int32{bp, 8}]
		if a == nil {
			continue
		}
		v, err := e4(pr, fmt.Sprintf("probability of blueprint %d product %d", bp, prod))
		if err != nil {
			return nil, err
		}
		if a.ProbE4 != 0 && a.ProbE4 != v {
			return nil, fmt.Errorf("blueprint %d: invention probabilities differ per product (%d vs %d)", bp, a.ProbE4, v)
		}
		a.ProbE4 = v
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	// Time-skill term: manufacturing's required skills with attribute 1982
	// (manufactureTimePerLevel), by skill id; not only Tech II blueprints.
	rows, err = db.Query(`SELECT s.blueprint_typeID, s.skill_typeID, a.valueInt, a.valueFloat
		FROM industryActivitySkills s JOIN dgmTypeAttributes a ON a.typeID = s.skill_typeID AND a.attributeID = 1982
		WHERE s.activityID = 1 ORDER BY 1, 2`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var bp, skill int32
		var vi, vf sql.NullFloat64
		if err := rows.Scan(&bp, &skill, &vi, &vf); err != nil {
			return nil, err
		}
		a := actIdx[[2]int32{bp, 1}]
		if a == nil {
			continue
		}
		f := vf.Float64
		if !vf.Valid {
			f = vi.Float64
		}
		v, err := e4(f, fmt.Sprintf("manufactureTimePerLevel of skill %d", skill))
		if err != nil {
			return nil, err
		}
		a.TimeSkills = append(a.TimeSkills, industry.TimeSkill{Type: skill, E4: v})
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	// Required skills: every activity's skills and levels, by skill id.
	rows, err = db.Query(`SELECT blueprint_typeID, activityID, skill_typeID, level FROM industryActivitySkills
		WHERE activityID IN (1,3,4,5,8,11) ORDER BY 1, 2, 3`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var bp, act, skill, level int32
		if err := rows.Scan(&bp, &act, &skill, &level); err != nil {
			return nil, err
		}
		a := actIdx[[2]int32{bp, act}]
		if a == nil {
			continue
		}
		if level < 0 || level > 5 {
			return nil, fmt.Errorf("blueprint %d activity %d: skill %d level %d out of range 0..5", bp, act, skill, level)
		}
		a.ReqSkills = append(a.ReqSkills, industry.ReqSkill{Type: skill, Level: int8(level)})
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	// Schematics.
	scIdx := map[int32]*industry.Schematic{}
	rows, err = db.Query(`SELECT CAST(schematicID AS INTEGER), CAST(cycleTime AS INTEGER) FROM planetSchematics ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var s industry.Schematic
		if err := rows.Scan(&s.ID, &s.CycleSeconds); err != nil {
			return nil, err
		}
		s.In = []industry.Qty{}
		p.Schematics = append(p.Schematics, s)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for i := range p.Schematics {
		scIdx[p.Schematics[i].ID] = &p.Schematics[i]
	}
	rows, err = db.Query(`SELECT CAST(schematicID AS INTEGER), CAST(typeID AS INTEGER), CAST(quantity AS INTEGER), CAST(isInput AS INTEGER)
		FROM planetSchematicsTypeMap ORDER BY 1, 4 DESC, 2`)
	if err != nil {
		return nil, err
	}
	outSeen := map[int32]bool{}
	for rows.Next() {
		var id, isIn int32
		var q industry.Qty
		if err := rows.Scan(&id, &q.Type, &q.N, &isIn); err != nil {
			return nil, err
		}
		s := scIdx[id]
		if s == nil {
			return nil, fmt.Errorf("schematic type map names unknown schematic %d", id)
		}
		need[q.Type] = true
		if isIn == 1 {
			s.In = append(s.In, q)
		} else {
			if outSeen[id] {
				return nil, fmt.Errorf("schematic %d has two outputs", id)
			}
			outSeen[id] = true
			s.Out = q
		}
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for _, s := range p.Schematics {
		if !outSeen[s.ID] {
			return nil, fmt.Errorf("schematic %d has no output", s.ID)
		}
	}

	// Filters.
	fIdx := map[int32]*industry.Filter{}
	rows, err = db.Query(`SELECT CAST(targetFilterID AS INTEGER), name FROM indTargetFilters ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var f industry.Filter
		if err := rows.Scan(&f.ID, &f.Name); err != nil {
			return nil, err
		}
		f.Groups, f.Categories = []int32{}, []int32{}
		p.Filters = append(p.Filters, f)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for i := range p.Filters {
		fIdx[p.Filters[i].ID] = &p.Filters[i]
	}
	for _, q := range []struct{ sql, what string }{
		{`SELECT CAST(targetFilterID AS INTEGER), CAST(groupID AS INTEGER) FROM indTargetFilterGroups ORDER BY 1,2`, "g"},
		{`SELECT CAST(targetFilterID AS INTEGER), CAST(categoryID AS INTEGER) FROM indTargetFilterCategories ORDER BY 1,2`, "c"},
	} {
		rows, err := db.Query(q.sql)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var fid, v int32
			if err := rows.Scan(&fid, &v); err != nil {
				return nil, err
			}
			f := fIdx[fid]
			if f == nil {
				return nil, fmt.Errorf("filter member names unknown filter %d", fid)
			}
			if q.what == "g" {
				f.Groups = append(f.Groups, v)
			} else {
				f.Categories = append(f.Categories, v)
			}
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}

	// Modifier sources.
	rows, err = db.Query(`SELECT CAST(typeID AS INTEGER), activityName, modifierType, CAST(dogmaAttributeID AS INTEGER),
		CASE WHEN filterID IS NULL OR filterID = '' THEN 0 ELSE CAST(filterID AS INTEGER) END FROM indModifierSources`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var m industry.ModSource
		var an string
		if err := rows.Scan(&m.Type, &an, &m.Kind, &m.StructAttr, &m.Filter); err != nil {
			return nil, err
		}
		id, ok := activityIDs[an]
		if !ok {
			return nil, fmt.Errorf("unknown modifier activity %q", an)
		}
		switch m.Kind {
		case "material", "time", "cost":
		default:
			return nil, fmt.Errorf("unknown modifier kind %q", m.Kind)
		}
		m.Activity = id
		need[m.Type] = true
		p.ModSources = append(p.ModSources, m)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	sort.Slice(p.ModSources, func(i, j int) bool {
		a, b := p.ModSources[i], p.ModSources[j]
		if a.Type != b.Type {
			return a.Type < b.Type
		}
		if a.Activity != b.Activity {
			return a.Activity < b.Activity
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.StructAttr != b.StructAttr {
			return a.StructAttr < b.StructAttr
		}
		return a.Filter < b.Filter
	})

	// Types.
	ids := make([]int32, 0, len(need))
	for id := range need {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	st, err := db.Prepare(`SELECT t.typeName, t.groupID, g.categoryID, t.volume, t.packagedVolume FROM invTypes t JOIN invGroups g ON g.groupID = t.groupID WHERE t.typeID = ?`)
	if err != nil {
		return nil, err
	}
	defer st.Close()
	inPack := map[int32]bool{}
	for _, id := range ids {
		r := industry.TypeRow{ID: id}
		var volume sql.NullFloat64
		var packaged sql.NullString
		if err := st.QueryRow(id).Scan(&r.Name, &r.Group, &r.Category, &volume, &packaged); err != nil {
			return nil, fmt.Errorf("type %d: %w", id, err)
		}
		v, err := typeVolumeE4(volume, packaged)
		if err != nil {
			return nil, fmt.Errorf("type %d volume: %w", id, err)
		}
		r.VolumeE4 = v
		if !names {
			r.Name = ""
		}
		p.Types = append(p.Types, r)
		inPack[id] = true
	}

	// Attrs, for the types in the pack.
	ph := strings.TrimSuffix(strings.Repeat("?,", len(keptAttrs)), ",")
	args := make([]any, len(keptAttrs))
	for i, a := range keptAttrs {
		args[i] = a
	}
	rows, err = db.Query(`SELECT typeID, attributeID, valueInt, valueFloat FROM dgmTypeAttributes
		WHERE attributeID IN (`+ph+`) ORDER BY 1, 2`, args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var t, a int32
		var vi, vf sql.NullFloat64
		if err := rows.Scan(&t, &a, &vi, &vf); err != nil {
			return nil, err
		}
		if !inPack[t] {
			continue
		}
		v := vf.Float64
		if !vf.Valid {
			v = vi.Float64
		}
		e, err := e4(v, fmt.Sprintf("attribute %d of type %d", a, t))
		if err != nil {
			return nil, err
		}
		p.Attrs = append(p.Attrs, industry.Attr{Type: t, Attr: a, E4: e})
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	// Seeded blueprints.
	rows, err = db.Query(`SELECT DISTINCT CAST(typeID AS INTEGER) FROM crpNPCCorporationTrades ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int32
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		if bpIdx[id] != nil {
			p.Seeded = append(p.Seeded, id)
		}
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := buildFormat2(db, p, names); err != nil {
		return nil, err
	}
	return p, nil
}

// typeVolumeE4 is the type's volume in m3 times 10000: the packaged volume
// (stored as text) where it is set and above zero, otherwise the volume. The
// float is rounded, not truncated: 0.07 times 10000 is 700.0000000000001.
func typeVolumeE4(volume sql.NullFloat64, packaged sql.NullString) (int64, error) {
	v := 0.0
	if volume.Valid {
		v = volume.Float64
	}
	if packaged.Valid && packaged.String != "" {
		pv, err := strconv.ParseFloat(packaged.String, 64)
		if err != nil {
			return 0, fmt.Errorf("packagedVolume %q: %w", packaged.String, err)
		}
		if pv > 0 {
			v = pv
		}
	}
	if v < 0 || v > 1e12 {
		return 0, fmt.Errorf("volume %v out of range", v)
	}
	return int64(math.Round(v * 10000)), nil
}

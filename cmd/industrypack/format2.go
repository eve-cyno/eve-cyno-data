package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"

	"eve-cyno.dev/go/data/industry"
)

const (
	groupDecryptors   = 1304
	groupEngineering  = 1404 // Raitaru, Azbel, Sotiyo
	groupRefinery     = 1406 // Athanor, Tatara
	groupCommodities  = 526
	marketGroupMats   = 533
	categorySkill     = 16
	categoryImplant   = 20
	categoryStructRig = 66
	groupCyberProd    = 743
	groupCyberScience = 748

	typeSupercapShipyard = 35877
	typeCapShipyard      = 35881
	typeSovUpgrade       = 81623
)

// charActivity maps a character attribute that job modifiers change to the
// industry activity id. Skills and implants are found through the dogma
// effects that modify these attributes, not through the attributes 385 and
// 398 themselves, which sit only on unpublished character types.
var charActivity = map[int32]int8{219: 1, 387: 5, 1959: 8, 385: 3, 398: 4, 2662: 11}

func fees() []industry.Fee {
	const (
		viridian = "Viridian expansion notes, 2023-06-09"
		fc       = "analysis 34 section 4.4 (FC Viridian notes)"
		evref    = "EVE Ref JOB_COST_BASE_RATE, UNVERIFIED"
	)
	return []industry.Fee{
		{Key: "alpha_tax", E4: 25, Patch: viridian, Source: fc},
		{Key: "copy_base", E4: 200, Patch: "", Source: evref},
		{Key: "invention_base", E4: 200, Patch: "", Source: evref},
		{Key: "npc_tax", E4: 25, Patch: viridian, Source: fc},
		{Key: "research_base", E4: 200, Patch: "", Source: evref},
		{Key: "research_scc", E4: 200, Patch: "2025-07-17, halved, temporary", Source: "analysis 34 section 4.4, UNVERIFIED (still holds?)"},
		{Key: "scc_surcharge", E4: 400, Patch: "21.06 (2024-02-01)", Source: "analysis 34 section 4.4 (FC patch notes)"},
		{Key: "structure_tax_cap", E4: 1000, Patch: viridian, Source: fc},
	}
}

// researchTable is the published per-level research multiplier table (EVE
// University / EVE Ref). It is not read from the SDE and stays UNVERIFIED
// until an in-game research job confirms it.
func researchTable() industry.Research {
	return industry.Research{
		Source: "UNVERIFIED: EVE University wiki / EVE Ref published table, not in the SDE",
		Levels: []int64{105, 250, 595, 1414, 3360, 8000, 19000, 45255, 107700, 256000},
	}
}

func scanTypeIDs(db *sql.DB, q string, args ...any) ([]int32, error) {
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int32
	for rows.Next() {
		var id int32
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// typeAttrs reads the attribute values of the types as float64.
func typeAttrs(db *sql.DB, ids []int32, attrs []int32) (map[int32]map[int32]float64, error) {
	want := map[int32]bool{}
	for _, a := range attrs {
		want[a] = true
	}
	have := map[int32]bool{}
	for _, id := range ids {
		have[id] = true
	}
	rows, err := db.Query(`SELECT typeID, attributeID, valueInt, valueFloat FROM dgmTypeAttributes ORDER BY 1, 2`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int32]map[int32]float64{}
	for rows.Next() {
		var t, a int32
		var vi, vf sql.NullFloat64
		if err := rows.Scan(&t, &a, &vi, &vf); err != nil {
			return nil, err
		}
		if !have[t] || !want[a] {
			continue
		}
		v := vf.Float64
		if !vf.Valid {
			v = vi.Float64
		}
		if out[t] == nil {
			out[t] = map[int32]float64{}
		}
		out[t][a] = v
	}
	return out, rows.Err()
}

func whole(f float64, what string) (int64, error) {
	e, err := e4(f, what)
	if err != nil {
		return 0, err
	}
	if e%10000 != 0 {
		return 0, fmt.Errorf("%s: %v is not a whole number", what, f)
	}
	return e / 10000, nil
}

func buildFormat2(db *sql.DB, p *industry.Pack, names bool) error {
	if err := buildDecryptors(db, p); err != nil {
		return fmt.Errorf("decryptors: %w", err)
	}
	if err := buildBonusTypes(db, p); err != nil {
		return fmt.Errorf("skills and implants: %w", err)
	}
	if err := buildStructures(db, p); err != nil {
		return fmt.Errorf("structures: %w", err)
	}
	if err := buildRigAttrs(db, p); err != nil {
		return fmt.Errorf("rig attrs: %w", err)
	}
	if err := buildMarketOnly(db, p); err != nil {
		return fmt.Errorf("market-only: %w", err)
	}
	if err := buildNamesSpecial(db, p, names); err != nil {
		return fmt.Errorf("names: %w", err)
	}
	return nil
}

func buildDecryptors(db *sql.DB, p *industry.Pack) error {
	ids, err := scanTypeIDs(db, `SELECT typeID FROM invTypes WHERE published = 1 AND groupID = ? ORDER BY 1`, groupDecryptors)
	if err != nil {
		return err
	}
	at, err := typeAttrs(db, ids, []int32{1112, 1113, 1114, 1124})
	if err != nil {
		return err
	}
	for _, id := range ids {
		a := at[id]
		prob, err := e4(a[1112], fmt.Sprintf("decryptor %d probability", id))
		if err != nil {
			return err
		}
		d := industry.Decryptor{Type: id, ProbE4: prob}
		if d.ME, err = whole(a[1113], fmt.Sprintf("decryptor %d ME", id)); err != nil {
			return err
		}
		if d.TE, err = whole(a[1114], fmt.Sprintf("decryptor %d TE", id)); err != nil {
			return err
		}
		if d.Runs, err = whole(a[1124], fmt.Sprintf("decryptor %d runs", id)); err != nil {
			return err
		}
		p.Decryptors = append(p.Decryptors, d)
	}
	return nil
}

type modifier struct {
	Domain   string `json:"domain"`
	Func     string `json:"func"`
	Modified int32  `json:"modifiedAttributeID"`
	By       int32  `json:"modifyingAttributeID"`
	Op       int    `json:"operation"`
}

// buildBonusTypes finds the skills and implants whose dogma effects change a
// character job attribute (operation 6, post-percent) and records, per type,
// the modifying attribute, its value and the activities it applies to.
func buildBonusTypes(db *sql.DB, p *industry.Pack) error {
	rows, err := db.Query(`SELECT t.typeID, g.categoryID, g.groupID, t.typeName, e.modifierInfo
		FROM invTypes t JOIN invGroups g ON g.groupID = t.groupID
		JOIN dgmTypeEffects te ON te.typeID = t.typeID JOIN dgmEffects e ON e.effectID = te.effectID
		WHERE t.published = 1 AND e.modifierInfo IS NOT NULL AND e.modifierInfo != ''
		  AND (g.categoryID = ? OR (g.categoryID = ? AND g.groupID IN (?, ?)))
		ORDER BY 1, e.effectID`, categorySkill, categoryImplant, groupCyberProd, groupCyberScience)
	if err != nil {
		return err
	}
	defer rows.Close()
	type acc struct {
		category int32
		attr     int32
		acts     map[int8]bool
	}
	found := map[int32]*acc{}
	for rows.Next() {
		var id, cat, grp int32
		var name, info string
		if err := rows.Scan(&id, &cat, &grp, &name, &info); err != nil {
			return err
		}
		if cat == categoryImplant && len(name) >= 8 && name[:8] == "Serenity" {
			continue // Chinese-server implants
		}
		var mods []modifier
		if err := json.Unmarshal([]byte(info), &mods); err != nil {
			return fmt.Errorf("type %d modifierInfo: %w", id, err)
		}
		for _, m := range mods {
			act, ok := charActivity[m.Modified]
			if !ok || m.Domain != "charID" || m.Op != 6 {
				continue
			}
			a := found[id]
			if a == nil {
				a = &acc{category: cat, attr: m.By, acts: map[int8]bool{}}
				found[id] = a
			}
			if a.attr != m.By {
				return fmt.Errorf("type %d modifies jobs through attributes %d and %d", id, a.attr, m.By)
			}
			a.acts[act] = true
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	ids := make([]int32, 0, len(found))
	attrs := map[int32]bool{}
	for id, a := range found {
		ids = append(ids, id)
		attrs[a.attr] = true
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	var al []int32
	for a := range attrs {
		al = append(al, a)
	}
	at, err := typeAttrs(db, ids, al)
	if err != nil {
		return err
	}
	for _, id := range ids {
		a := found[id]
		v, ok := at[id][a.attr]
		if !ok {
			return fmt.Errorf("type %d has no attribute %d", id, a.attr)
		}
		e, err := e4(v, fmt.Sprintf("type %d attribute %d", id, a.attr))
		if err != nil {
			return err
		}
		var acts []int8
		for k := range a.acts {
			acts = append(acts, k)
		}
		sort.Slice(acts, func(i, j int) bool { return acts[i] < acts[j] })
		if a.category == categorySkill {
			p.Skills = append(p.Skills, industry.Skill{Type: id, Attr: a.attr, E4: e, Activities: acts})
		} else {
			p.Implants = append(p.Implants, industry.Implant{Type: id, Attr: a.attr, E4: e, Activities: acts})
		}
	}
	return nil
}

func buildStructures(db *sql.DB, p *industry.Pack) error {
	rows, err := db.Query(`SELECT typeID, groupID FROM invTypes WHERE published = 1 AND groupID IN (?, ?) ORDER BY 1`,
		groupEngineering, groupRefinery)
	if err != nil {
		return err
	}
	var ids []int32
	grp := map[int32]int32{}
	for rows.Next() {
		var id, g int32
		if err := rows.Scan(&id, &g); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
		grp[id] = g
	}
	if err := rows.Close(); err != nil {
		return err
	}
	at, err := typeAttrs(db, ids, []int32{2600, 2601, 2602, 2721, 1547})
	if err != nil {
		return err
	}
	for _, id := range ids {
		s := industry.Structure{Type: id, Group: grp[id]}
		a := at[id]
		for _, f := range []struct {
			dst  *int64
			attr int32
		}{{&s.MaterialE4, 2600}, {&s.CostE4, 2601}, {&s.TimeE4, 2602}, {&s.ReactionTimeE4, 2721}} {
			if v, ok := a[f.attr]; ok {
				if *f.dst, err = e4(v, fmt.Sprintf("structure %d attribute %d", id, f.attr)); err != nil {
					return err
				}
			}
		}
		if v, ok := a[1547]; ok {
			sz, err := whole(v, fmt.Sprintf("structure %d rig size", id))
			if err != nil {
				return err
			}
			s.RigSize = int32(sz)
		}
		p.Structures = append(p.Structures, s)
	}
	return nil
}

func buildRigAttrs(db *sql.DB, p *industry.Pack) error {
	ids, err := scanTypeIDs(db, `SELECT DISTINCT t.typeID FROM invTypes t JOIN invGroups g ON g.groupID = t.groupID
		JOIN indModifierSources m ON CAST(m.typeID AS INTEGER) = t.typeID
		WHERE t.published = 1 AND g.categoryID = ? ORDER BY 1`, categoryStructRig)
	if err != nil {
		return err
	}
	at, err := typeAttrs(db, ids, []int32{2594, 2593, 2595, 2714, 2713, 2355, 2356, 2357, 1547})
	if err != nil {
		return err
	}
	for _, id := range ids {
		a := at[id]
		r := industry.RigAttr{Type: id}
		for _, f := range []struct {
			dst  *int64
			attr int32
		}{{&r.MaterialE4, 2594}, {&r.TimeE4, 2593}, {&r.CostE4, 2595}, {&r.ReactorMaterialE4, 2714},
			{&r.ReactorTimeE4, 2713}, {&r.HighE4, 2355}, {&r.LowE4, 2356}, {&r.NullE4, 2357}} {
			if v, ok := a[f.attr]; ok {
				if *f.dst, err = e4(v, fmt.Sprintf("rig %d attribute %d", id, f.attr)); err != nil {
					return err
				}
			}
		}
		if v, ok := a[1547]; ok {
			sz, err := whole(v, fmt.Sprintf("rig %d size", id))
			if err != nil {
				return err
			}
			r.Size = int32(sz)
		}
		p.RigAttrs = append(p.RigAttrs, r)
	}
	return nil
}

// buildMarketOnly lists the commodity materials that a manufacturing or
// reaction recipe consumes but nothing produces and no NPC seeds.
func buildMarketOnly(db *sql.DB, p *industry.Pack) error {
	inputs, produced := map[int32]bool{}, map[int32]bool{}
	for _, b := range p.Blueprints {
		for _, a := range b.Acts {
			if a.ID != 1 && a.ID != 11 {
				continue
			}
			for _, q := range a.Mats {
				inputs[q.Type] = true
			}
			for _, q := range a.Prods {
				produced[q.Type] = true
			}
		}
	}
	for _, s := range p.Schematics {
		for _, q := range s.In {
			inputs[q.Type] = true
		}
		produced[s.Out.Type] = true
	}
	traded, err := scanTypeIDs(db, `SELECT DISTINCT CAST(typeID AS INTEGER) FROM crpNPCCorporationTrades`)
	if err != nil {
		return err
	}
	for _, id := range traded {
		produced[id] = true
	}
	cands, err := scanTypeIDs(db, `SELECT t.typeID FROM invTypes t
		JOIN invMarketGroups mg ON mg.marketGroupID = CAST(t.marketGroupID AS INTEGER)
		WHERE t.published = 1 AND t.groupID = ? AND mg.parentGroupID = ? ORDER BY 1`, groupCommodities, marketGroupMats)
	if err != nil {
		return err
	}
	for _, id := range cands {
		if inputs[id] && !produced[id] {
			p.MarketOnly = append(p.MarketOnly, id)
		}
	}
	return nil
}

func buildNamesSpecial(db *sql.DB, p *industry.Pack, names bool) error {
	if names {
		for _, b := range p.Blueprints {
			var n string
			if err := db.QueryRow(`SELECT typeName FROM invTypes WHERE typeID = ?`, b.ID).Scan(&n); err != nil {
				return fmt.Errorf("blueprint %d: %w", b.ID, err)
			}
			p.Names = append(p.Names, industry.NameRow{ID: b.ID, Name: n})
		}
	}
	for _, f := range []struct {
		dst *int32
		id  int32
	}{{&p.Special.SupercapShipyard, typeSupercapShipyard}, {&p.Special.CapShipyard, typeCapShipyard}, {&p.Special.SovUpgrade, typeSovUpgrade}} {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM invTypes WHERE typeID = ?`, f.id).Scan(&n); err != nil {
			return err
		}
		if n == 1 {
			*f.dst = f.id
		}
	}
	return nil
}

package industrypack

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
)

const fixtureSQL = `
CREATE TABLE invGroups (groupID INTEGER, categoryID INTEGER);
CREATE TABLE invTypes (typeID INTEGER, typeName TEXT, groupID INTEGER, published INTEGER, marketGroupID TEXT);
CREATE TABLE invMarketGroups (marketGroupID INTEGER, parentGroupID INTEGER);
CREATE TABLE dgmEffects (effectID INTEGER, modifierInfo TEXT);
CREATE TABLE dgmTypeEffects (typeID INTEGER, effectID INTEGER);
CREATE TABLE industryBlueprints (typeID INTEGER, maxProductionLimit INTEGER);
CREATE TABLE industryActivity (blueprint_typeID INTEGER, activityID INTEGER, time INTEGER);
CREATE TABLE industryActivityMaterials (blueprint_typeID INTEGER, activityID INTEGER, material_typeID INTEGER, quantity INTEGER);
CREATE TABLE industryActivityProducts (blueprint_typeID INTEGER, activityID INTEGER, product_typeID INTEGER, quantity INTEGER);
CREATE TABLE industryActivityProbabilities (blueprint_typeID INTEGER, activityID INTEGER, product_typeID INTEGER, probability REAL);
CREATE TABLE planetSchematics (schematicID INTEGER, cycleTime INTEGER);
CREATE TABLE planetSchematicsTypeMap (schematicID INTEGER, typeID INTEGER, quantity INTEGER, isInput INTEGER);
CREATE TABLE indTargetFilters (targetFilterID INTEGER, name TEXT);
CREATE TABLE indTargetFilterGroups (targetFilterID INTEGER, groupID INTEGER);
CREATE TABLE indTargetFilterCategories (targetFilterID INTEGER, categoryID INTEGER);
CREATE TABLE indModifierSources (typeID INTEGER, activityName TEXT, modifierType TEXT, dogmaAttributeID INTEGER, filterID INTEGER);
CREATE TABLE dgmTypeAttributes (typeID INTEGER, attributeID INTEGER, valueInt INTEGER, valueFloat REAL);
CREATE TABLE crpNPCCorporationTrades (typeID INTEGER);
CREATE TABLE industryActivitySkills (blueprint_typeID INTEGER, activityID INTEGER, skill_typeID INTEGER, level INTEGER);

INSERT INTO invGroups VALUES (18, 4), (25, 6), (105, 9), (1136, 42),
 (1304, 17), (1404, 65), (1406, 65), (526, 17), (255, 16), (743, 20), (303, 20), (1816, 66);
INSERT INTO invMarketGroups VALUES (100, 533), (101, 19);
INSERT INTO invTypes VALUES
 (34, 'Tritanium', 18, 1, NULL), (35, 'Pyerite', 18, 1, NULL),
 (587, 'Rifter', 25, 1, NULL), (590, 'Rifter Blueprint', 105, 1, NULL),
 (2393, 'Bacterial Colony', 1136, 1, NULL), (2395, 'Biofuels', 1136, 1, NULL),
 (34201, 'Accelerant Decryptor', 1304, 1, NULL),
 (3388, 'Advanced Industry', 255, 1, NULL), (3403, 'Research', 255, 1, NULL),
 (27180, 'RR-601', 743, 1, NULL), (59797, 'Serenity RP-108', 743, 1, NULL), (28000, 'Booster', 303, 1, NULL),
 (35825, 'Raitaru', 1404, 1, NULL), (35836, 'Tatara', 1406, 1, NULL),
 (37000, 'Test Rig', 1816, 1, NULL), (37001, 'Test Thukker Rig', 1816, 1, NULL),
 (57442, 'Market Only', 526, 1, '100'), (57443, 'Seeded Commodity', 526, 1, '100'),
 (57444, 'Wrong Market Group', 526, 1, '101'), (57445, 'Unused', 526, 1, '100'),
 (35877, 'Supercap Shipyard', 25, 1, NULL), (35881, 'Cap Shipyard', 25, 1, NULL), (81623, 'Sov Upgrade', 25, 1, NULL);
ALTER TABLE invTypes ADD COLUMN volume REAL;
ALTER TABLE invTypes ADD COLUMN packagedVolume TEXT;
UPDATE invTypes SET volume = 0.01, packagedVolume = '0.01' WHERE typeID = 34;
UPDATE invTypes SET volume = 0.07 WHERE typeID = 35;
UPDATE invTypes SET volume = 27289.0, packagedVolume = '2500.0' WHERE typeID = 587;
UPDATE invTypes SET volume = 5.0, packagedVolume = '0' WHERE typeID = 2393;
INSERT INTO dgmEffects VALUES
 (5903, '[{"domain": "charID", "func": "ItemModifier", "modifiedAttributeID": 219, "modifyingAttributeID": 1961, "operation": 6}]'),
 (5909, '[{"domain": "charID", "func": "ItemModifier", "modifiedAttributeID": 385, "modifyingAttributeID": 1961, "operation": 6}]'),
 (433, '[{"domain": "charID", "func": "ItemModifier", "modifiedAttributeID": 385, "modifyingAttributeID": 453, "operation": 6}]'),
 (6824, '[{"domain": "structureID", "func": "ItemModifier", "modifiedAttributeID": 2592, "modifyingAttributeID": 2594, "operation": 6}]'),
 (6887, '[{"domain": "structureID", "func": "ItemModifier", "modifiedAttributeID": 2559, "modifyingAttributeID": 2653, "operation": 6}]'),
 (6842, '[{"domain": "itemID", "func": "ItemModifier", "modifiedAttributeID": 2594, "modifyingAttributeID": 2358, "operation": 4}]');
INSERT INTO dgmTypeEffects VALUES (3388, 5903), (3388, 5909), (3403, 433), (27180, 433), (59797, 433), (28000, 433),
 (37000, 6824), (37000, 6842), (37001, 6887), (37001, 6824);
INSERT INTO dgmTypeAttributes VALUES
 (34201, 1112, NULL, 1.2), (34201, 1113, 2, NULL), (34201, 1114, 10, NULL), (34201, 1124, 1, NULL),
 (3388, 1961, NULL, -3.0), (3403, 453, NULL, -5.0), (27180, 453, NULL, -1.0), (59797, 453, NULL, -8.0), (28000, 453, NULL, -1.0),
 (35825, 2600, NULL, 0.99), (35825, 2601, NULL, 0.97), (35825, 2602, NULL, 0.85), (35825, 1547, 2, NULL),
 (35836, 2721, NULL, 0.75), (35836, 1547, 3, NULL),
 (37000, 2594, NULL, -2.4), (37000, 1547, 2, NULL),
 (37001, 2653, NULL, -3.7), (37001, 2594, NULL, -2.0), (37001, 1547, 2, NULL);
INSERT INTO indModifierSources VALUES (37000, 'manufacturing', 'material', 2592, 1),
 (37001, 'manufacturing', 'material', 2559, 1), (37001, 'manufacturing', 'material', 2592, 1);
INSERT INTO industryActivityMaterials VALUES (590, 1, 57442, 3), (590, 1, 57443, 4), (590, 1, 57444, 5);
INSERT INTO industryBlueprints VALUES (590, 300);
INSERT INTO industryActivity VALUES (590, 1, 6000), (590, 5, 480);
INSERT INTO industryActivityMaterials VALUES (590, 1, 34, 32000), (590, 1, 35, 6000);
INSERT INTO industryActivityProducts VALUES (590, 1, 587, 1);
INSERT INTO planetSchematics VALUES (65, 1800);
INSERT INTO planetSchematicsTypeMap VALUES (65, 2393, 40, 1), (65, 2395, 5, 0);
INSERT INTO indTargetFilters VALUES (1, 'Ships');
INSERT INTO indTargetFilterGroups VALUES (1, 25);
INSERT INTO indTargetFilterCategories VALUES (1, 6);
INSERT INTO indModifierSources VALUES (35, 'manufacturing', 'material', 2594, 1);
INSERT INTO dgmTypeAttributes VALUES (35, 2594, NULL, 0.01), (34, 99999, 1, NULL);
INSERT INTO crpNPCCorporationTrades VALUES (590), (34), (57443);
INSERT INTO industryActivitySkills VALUES (590, 1, 11452, 2), (590, 1, 3380, 1), (590, 1, 3397, 1), (590, 5, 11450, 1);
INSERT INTO dgmTypeAttributes VALUES (3397, 1982, NULL, -1.0), (11452, 1982, -2, NULL), (11450, 1982, NULL, -1.0);
`

func fixtureSDE(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "sde.sqlite")
	db, err := sql.Open("sqlite", p)
	require.NoError(t, err)
	_, err = db.Exec(fixtureSQL)
	require.NoError(t, err)
	require.NoError(t, db.Close())
	return p
}

func TestRunWritesWorldReadable(t *testing.T) {
	out := filepath.Join(t.TempDir(), "pack.json.gz")
	_, err := Run(fixtureSDE(t), out, true, "test-build")
	require.NoError(t, err)
	fi, err := os.Stat(out)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o644), fi.Mode().Perm())
}

func TestBuildDeterministic(t *testing.T) {
	sde := fixtureSDE(t)
	a, b := filepath.Join(t.TempDir(), "a.gz"), filepath.Join(t.TempDir(), "b.gz")
	_, err := Run(sde, a, true, "test-build")
	require.NoError(t, err)
	_, err = Run(sde, b, true, "test-build")
	require.NoError(t, err)
	ba, err := os.ReadFile(a)
	require.NoError(t, err)
	bb, err := os.ReadFile(b)
	require.NoError(t, err)
	require.True(t, bytes.Equal(ba, bb))
}

// TestBuildJSONShaStable: the builder gives the same JSON sha twice, the property the pinned hash relies on.
func TestBuildJSONShaStable(t *testing.T) {
	sum := func() [32]byte {
		db, err := sql.Open("sqlite", "file:"+fixtureSDE(t)+"?mode=ro")
		require.NoError(t, err)
		defer db.Close()
		p, err := build(db, "test-build", true)
		require.NoError(t, err)
		raw, err := json.Marshal(p)
		require.NoError(t, err)
		return sha256.Sum256(raw)
	}
	require.Equal(t, sum(), sum())
}

func TestBuildFixtureCounts(t *testing.T) {
	out := filepath.Join(t.TempDir(), "pack.json.gz")
	_, err := Run(fixtureSDE(t), out, true, "test-build")
	require.NoError(t, err)
	raw, err := os.ReadFile(out)
	require.NoError(t, err)
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	require.NoError(t, err)
	var p industry.Pack
	require.NoError(t, json.NewDecoder(zr).Decode(&p))
	require.Equal(t, "test-build", p.SDEBuild)
	require.Len(t, p.Types, 10) // referenced types only: the blueprint itself is not one
	require.Len(t, p.Blueprints, 1)
	require.Len(t, p.Schematics, 1)
	require.Len(t, p.Filters, 1)
	require.Len(t, p.ModSources, 4)
	require.Equal(t, []int32{590}, p.Seeded)

	d, err := industry.LoadPack(raw)
	require.NoError(t, err)
	_, ok := d.Producer(587)
	require.True(t, ok)
	require.Empty(t, d.DroppedRows())
}

func buildFixture(t *testing.T) *industry.Pack {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+fixtureSDE(t)+"?mode=ro")
	require.NoError(t, err)
	defer db.Close()
	p, err := build(db, "test-build", true)
	require.NoError(t, err)
	return p
}

// TestBuildTypeVolumeFixture: packaged volume where set and above zero, else volume, as exact E4
// (0.07 is 700.0000000000001 after the float multiply, so it is rounded, not truncated).
func TestBuildTypeVolumeFixture(t *testing.T) {
	p := buildFixture(t)
	got := map[int32]int64{}
	for _, tr := range p.Types {
		got[tr.ID] = tr.VolumeE4
	}
	require.Equal(t, int64(100), got[34])
	require.Equal(t, int64(700), got[35])
	require.Equal(t, int64(25000000), got[587], "packaged volume wins")
	require.Equal(t, int64(50000), got[2393], "packaged volume 0 falls back to volume")
	require.Zero(t, got[2395], "no volume in the SDE")
}

func TestBuildFormat2Fixture(t *testing.T) {
	p := buildFixture(t)
	require.Equal(t, 3, p.Format)
	require.Equal(t, []industry.Decryptor{{Type: 34201, ProbE4: 12000, ME: 2, TE: 10, Runs: 1}}, p.Decryptors)
	// Serenity and booster-group implants are left out.
	require.Equal(t, []industry.Implant{{Type: 27180, Attr: 453, E4: -10000, Activities: []int8{3}}}, p.Implants)
	require.Equal(t, []industry.Skill{
		{Type: 3388, Attr: 1961, E4: -30000, Activities: []int8{1, 3}},
		{Type: 3403, Attr: 453, E4: -50000, Activities: []int8{3}},
	}, p.Skills)
	require.Equal(t, []industry.Structure{
		{Type: 35825, Group: 1404, RigSize: 2, MaterialE4: 9900, CostE4: 9700, TimeE4: 8500},
		{Type: 35836, Group: 1406, RigSize: 3, ReactionTimeE4: 7500},
	}, p.Structures)
	require.Equal(t, []industry.RigAttr{{Type: 37000, Size: 2}, {Type: 37001, Size: 2}}, p.RigAttrs)
	require.Contains(t, p.Attrs, industry.Attr{Type: 37001, Attr: 2653, E4: -37000}, "bonus value outside keptAttrs is added")
	// The bonus attribute follows the rig's own effect per modified structure
	// attribute: 2594 on 2592, 2653 on 2559 (Thukker), never a fixed column.
	bonus := map[[2]int32]int32{}
	for _, ms := range p.ModSources {
		bonus[[2]int32{ms.Type, ms.StructAttr}] = ms.BonusAttr
	}
	require.Equal(t, map[[2]int32]int32{
		{37000, 2592}: 2594, {37001, 2559}: 2653, {37001, 2592}: 2594, {35, 2594}: 0,
	}, bonus)
	// Manufacturing's required skills with manufactureTimePerLevel (1982), by
	// skill id; Industry (3380) has no such attribute and the copy row is left out.
	require.Equal(t, []industry.TimeSkill{{Type: 3397, E4: -10000}, {Type: 11452, E4: -20000}}, p.Blueprints[0].Acts[0].TimeSkills)
	require.Equal(t, int8(5), p.Blueprints[0].Acts[1].ID)
	require.Empty(t, p.Blueprints[0].Acts[1].TimeSkills)
	require.Equal(t, []int32{57442}, p.MarketOnly)
	require.Equal(t, []industry.NameRow{{ID: 590, Name: "Rifter Blueprint"}}, p.Names)
	require.Equal(t, industry.Special{SupercapShipyard: 35877, CapShipyard: 35881, SovUpgrade: 81623}, p.Special)
	require.Equal(t, []int64{105, 250, 595, 1414, 3360, 8000, 19000, 45255, 107700, 256000}, p.Research.Levels)
	require.Contains(t, p.Research.Source, "UNVERIFIED")
	require.Len(t, p.Fees, 8)
	const (
		viridian = "Viridian expansion notes, 2023-06-09"
		evref    = "EVE Ref JOB_COST_BASE_RATE, UNVERIFIED"
	)
	require.Equal(t, []industry.Fee{
		{Key: "alpha_tax", E4: 25, Patch: viridian, Source: "analysis 34 section 4.4 (FC Viridian notes)"},
		{Key: "copy_base", E4: 200, Patch: "", Source: evref},
		{Key: "invention_base", E4: 200, Patch: "", Source: evref},
		{Key: "npc_tax", E4: 25, Patch: viridian, Source: "analysis 34 section 4.4 (FC Viridian notes)"},
		{Key: "research_base", E4: 200, Patch: "", Source: evref},
		{Key: "research_scc", E4: 200, Patch: "2025-07-17, halved, temporary", Source: "analysis 34 section 4.4, UNVERIFIED (still holds?)"},
		{Key: "scc_surcharge", E4: 400, Patch: "21.06 (2024-02-01)", Source: "analysis 34 section 4.4 (FC patch notes)"},
		{Key: "structure_tax_cap", E4: 1000, Patch: viridian, Source: "analysis 34 section 4.4 (FC Viridian notes)"},
	}, p.Fees)
}

// A rig modifier row whose rig has no effect on that structure attribute is a
// build error, not a silent zero bonus.
func TestBuildRigRowWithoutEffectFails(t *testing.T) {
	path := fixtureSDE(t)
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO indModifierSources VALUES (37000, 'manufacturing', 'time', 2591, 1)`)
	require.NoError(t, err)
	_, err = build(db, "test-build", true)
	require.NoError(t, db.Close())
	require.ErrorContains(t, err, "rig 37000")
	require.ErrorContains(t, err, "2591")
}

// TestBuildReqSkills: every activity's required skills and levels from
// industryActivitySkills, sorted by skill id, whether or not the skill sets
// the time (Industry 3380 has no attribute 1982 and is kept).
func TestBuildReqSkills(t *testing.T) {
	p := buildFixture(t)
	require.Equal(t, int8(1), p.Blueprints[0].Acts[0].ID)
	require.Equal(t, []industry.ReqSkill{{Type: 3380, Level: 1}, {Type: 3397, Level: 1}, {Type: 11452, Level: 2}},
		p.Blueprints[0].Acts[0].ReqSkills)
	require.Equal(t, []industry.ReqSkill{{Type: 11450, Level: 1}}, p.Blueprints[0].Acts[1].ReqSkills)
}

// A required level outside 0..5 is a build error.
func TestBuildReqSkillLevelFails(t *testing.T) {
	path := fixtureSDE(t)
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE industryActivitySkills SET level = 6 WHERE skill_typeID = 11450`)
	require.NoError(t, err)
	_, err = build(db, "test-build", true)
	require.NoError(t, db.Close())
	require.ErrorContains(t, err, "blueprint 590")
	require.ErrorContains(t, err, "level 6")
}

// pinnedFixtureSHA is the sha256 of the gzip pack the builder writes for fixtureSDE with
// build label "test-build". It guards the byte-identical output across the move into
// internal/industrypack.
const pinnedFixtureSHA = "0b599d8295c17abe3a8cd17d49c8ff7aeb42b963fe10e94bf77d21344024b34d"

func TestRunOutputShaPinned(t *testing.T) {
	out := filepath.Join(t.TempDir(), "pack.json.gz")
	_, err := Run(fixtureSDE(t), out, true, "test-build")
	require.NoError(t, err)
	b, err := os.ReadFile(out)
	require.NoError(t, err)
	require.Equal(t, pinnedFixtureSHA, fmt.Sprintf("%x", sha256.Sum256(b)))
}

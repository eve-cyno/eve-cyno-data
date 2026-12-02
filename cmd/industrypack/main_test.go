package main

import (
	"bytes"
	"compress/gzip"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"eve-cyno.dev/go/data/industry"
)

const fixtureSQL = `
CREATE TABLE invGroups (groupID INTEGER, categoryID INTEGER);
CREATE TABLE invTypes (typeID INTEGER, typeName TEXT, groupID INTEGER, published INTEGER);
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

INSERT INTO invGroups VALUES (18, 4), (25, 6), (105, 9), (1136, 42);
INSERT INTO invTypes VALUES
 (34, 'Tritanium', 18, 1), (35, 'Pyerite', 18, 1),
 (587, 'Rifter', 25, 1), (590, 'Rifter Blueprint', 105, 1),
 (2393, 'Bacterial Colony', 1136, 1), (2395, 'Biofuels', 1136, 1);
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
INSERT INTO crpNPCCorporationTrades VALUES (590), (34);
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
	require.NoError(t, run(fixtureSDE(t), out, true, "test-build"))
	fi, err := os.Stat(out)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o644), fi.Mode().Perm())
}

func TestBuildDeterministic(t *testing.T) {
	sde := fixtureSDE(t)
	a, b := filepath.Join(t.TempDir(), "a.gz"), filepath.Join(t.TempDir(), "b.gz")
	require.NoError(t, run(sde, a, true, "test-build"))
	require.NoError(t, run(sde, b, true, "test-build"))
	ba, err := os.ReadFile(a)
	require.NoError(t, err)
	bb, err := os.ReadFile(b)
	require.NoError(t, err)
	require.True(t, bytes.Equal(ba, bb))
}

func TestBuildFixtureCounts(t *testing.T) {
	out := filepath.Join(t.TempDir(), "pack.json.gz")
	require.NoError(t, run(fixtureSDE(t), out, true, "test-build"))
	raw, err := os.ReadFile(out)
	require.NoError(t, err)
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	require.NoError(t, err)
	var p industry.Pack
	require.NoError(t, json.NewDecoder(zr).Decode(&p))
	require.Equal(t, "test-build", p.SDEBuild)
	require.Len(t, p.Types, 5) // referenced types only: the blueprint itself is not one
	require.Len(t, p.Blueprints, 1)
	require.Len(t, p.Schematics, 1)
	require.Len(t, p.Filters, 1)
	require.Len(t, p.ModSources, 1)
	require.Equal(t, []int32{590}, p.Seeded)

	d, err := industry.LoadPack(raw)
	require.NoError(t, err)
	_, ok := d.Producer(587)
	require.True(t, ok)
	require.Empty(t, d.DroppedRows())
}

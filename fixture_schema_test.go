package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/budgetgate/soroban-budget-core/internal/fixtureschema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func readFixtureSchema(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("schema", "fixture.schema.json"))
	require.NoError(t, err)
	return data
}

// coreAcceptsFixture mirrors the checks core runs on a fixture before measurement: JSON decoding
// into FixtureEntry, required non-empty fields, the unique-name rule and the execute flag type.
func coreAcceptsFixture(data []byte) (bool, string) {
	var fixtures []FixtureEntry
	if err := json.Unmarshal(data, &fixtures); err != nil {
		return false, err.Error()
	}
	if err := validateFixtureFields(fixtures); err != nil {
		return false, err.Error()
	}
	if dups := duplicateNames(fixtures, func(f FixtureEntry) string { return f.Name }); len(dups) > 0 {
		return false, `duplicate name "` + dups[0] + `"`
	}
	if _, err := executionSkips(fixtures, nil); err != nil {
		return false, err.Error()
	}
	return true, ""
}

func TestFixtureSchema_AllTestdataFixturesValidate(t *testing.T) {
	schema := readFixtureSchema(t)
	paths := []string{
		"testdata/fixture.json",
		"testdata/fixture_unknown_field.json",
		"testdata/counter/fixture_v1.json",
		"testdata/counter/fixture_v2.json",
	}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.Empty(t, fixtureschema.ValidateFixture(schema, data), "%s must validate against the schema", path)
			ok, reason := coreAcceptsFixture(data)
			assert.True(t, ok, "%s must be accepted by core: %s", path, reason)
		})
	}
}

func TestFixtureSchema_ValidatesSchemaShape(t *testing.T) {
	schema := readFixtureSchema(t)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(schema, &doc))
	assert.Equal(t, "https://json-schema.org/draft/2020-12/schema", doc["$schema"])
	assert.Equal(t, "https://raw.githubusercontent.com/BudgetGate/soroban-budget-core/main/schema/fixture.schema.json", doc["$id"])
	assert.Equal(t, "1.1", doc["x-schema-version"])
	assert.Equal(t, "array", doc["type"])

	items := doc["items"].(map[string]any)
	props := items["properties"].(map[string]any)
	for _, field := range []string{"name", "fixture_id", "xdr", "contract", "function", "args", "source", "execute"} {
		p, ok := props[field].(map[string]any)
		require.True(t, ok, "schema needs a %s property", field)
		desc, _ := p["description"].(string)
		assert.NotEmpty(t, desc, "schema property %s needs a description", field)
		// SCHEMA.md uses the schema's descriptions, so the two cannot drift. Backticks around a
		// code span are Markdown only, so they are ignored in the comparison.
		sc, err := os.ReadFile("SCHEMA.md")
		require.NoError(t, err)
		norm := func(s string) string { return strings.ReplaceAll(s, "`", "") }
		assert.Contains(t, norm(string(sc)), norm(desc), "SCHEMA.md must contain the %s description from the schema", field)
	}
}

func TestFixtureSchema_BrokenFixturesRejectedBySchemaAndCore(t *testing.T) {
	schema := readFixtureSchema(t)
	files, err := filepath.Glob(filepath.Join("testdata", "broken", "*.json"))
	require.NoError(t, err)
	require.NotEmpty(t, files)

	for _, path := range files {
		t.Run(filepath.Base(path), func(t *testing.T) {
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			errs := fixtureschema.ValidateFixture(schema, data)
			assert.NotEmpty(t, errs, "%s must be rejected by the schema check", path)
			ok, reason := coreAcceptsFixture(data)
			assert.False(t, ok, "%s must be rejected by core too", path)

			// Every error names the entry or field that is wrong.
			for _, e := range errs {
				if !strings.HasPrefix(e, "root:") {
					assert.Contains(t, e, "entry 0")
				}
			}
			if filepath.Base(path) == "duplicate-name.json" {
				// JSON Schema cannot express unique names. The command adds the rule, and the
				// error names the entry and the field.
				assert.Empty(t, fixtureschema.Validate(schema, data), "JSON Schema itself cannot express a unique name")
				assert.Contains(t, strings.Join(errs, "\n"), "entry 1 field \"name\": duplicate")
				assert.Contains(t, reason, "duplicate")
			}
			joined := strings.Join(errs, "\n")
			switch filepath.Base(path) {
			case "missing-xdr.json":
				assert.Contains(t, joined, "entry 0")
				assert.Contains(t, joined, "\"xdr\"")
			case "wrong-type-name.json":
				assert.Contains(t, joined, "entry 0")
				assert.Contains(t, joined, "\"name\"")
			}
		})
	}
}

func TestFixtureSchema_UnknownFieldsIgnoredByBoth(t *testing.T) {
	schema := readFixtureSchema(t)
	data, err := os.ReadFile("testdata/fixture_unknown_field.json")
	require.NoError(t, err)
	assert.Empty(t, fixtureschema.ValidateFixture(schema, data), "schema allows unknown fields")
	ok, reason := coreAcceptsFixture(data)
	assert.True(t, ok, "core ignores unknown fields: %s", reason)
}

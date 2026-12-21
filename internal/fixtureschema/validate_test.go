package fixtureschema

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readFile(t *testing.T, parts ...string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(append([]string{"..", ".."}, parts...)...))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// The committed fixtures validate, and every broken fixture under testdata/broken fails with an
// error that names the entry or the root.
func TestValidateFixture_CommittedFiles(t *testing.T) {
	schema := readFile(t, "schema", "fixture.schema.json")
	for _, path := range [][]string{
		{"testdata", "fixture.json"},
		{"testdata", "counter", "fixture_v1.json"},
		{"testdata", "counter", "fixture_v2.json"},
	} {
		if errs := ValidateFixture(schema, readFile(t, path...)); len(errs) > 0 {
			t.Errorf("%s: unexpected errors %v", filepath.Join(path...), errs)
		}
	}
	broken, err := filepath.Glob(filepath.Join("..", "..", "testdata", "broken", "*.json"))
	if err != nil || len(broken) == 0 {
		t.Fatalf("no broken fixtures found: %v", err)
	}
	for _, path := range broken {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		errs := ValidateFixture(schema, data)
		if len(errs) == 0 {
			t.Errorf("%s: want an error, got none", path)
			continue
		}
		for _, e := range errs {
			if !strings.HasPrefix(e, "entry ") && !strings.HasPrefix(e, "root") {
				t.Errorf("%s: error %q does not name the entry or the root", path, e)
			}
		}
	}
}

func TestValidate_Errors(t *testing.T) {
	schema := readFile(t, "schema", "fixture.schema.json")
	tests := []struct {
		name, schema, data, want string
	}{
		{"unreadable schema", "{", "[]", "schema: "},
		{"unreadable data", string(schema), "[", "root: "},
		{"number for a string", string(schema), `[{"name": 1.5, "fixture_id": "a", "xdr": "AAAA"}]`, `"name"`},
		{"integer for a string", string(schema), `[{"name": 1, "fixture_id": "a", "xdr": "AAAA"}]`, `"name"`},
		{"null for a string", string(schema), `[{"name": null, "fixture_id": "a", "xdr": "AAAA"}]`, `"name"`},
		{"array entry", string(schema), `[[]]`, "entry 0"},
		{"object root", string(schema), `{}`, "root"},
		{"string execute", string(schema), `[{"name": "a", "fixture_id": "a", "xdr": "AAAA", "execute": "yes"}]`, `"execute"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			errs := Validate([]byte(tt.schema), []byte(tt.data))
			if len(errs) == 0 || !strings.Contains(strings.Join(errs, "\n"), tt.want) {
				t.Errorf("Validate errors %v, want one containing %q", errs, tt.want)
			}
		})
	}
}

func TestValidateFixture_DuplicateAndUnknownFields(t *testing.T) {
	schema := readFile(t, "schema", "fixture.schema.json")
	dup := `[{"name": "a", "fixture_id": "1", "xdr": "AAAA"}, {"name": "a", "fixture_id": "2", "xdr": "AAAA"}]`
	errs := ValidateFixture(schema, []byte(dup))
	if len(errs) != 1 || !strings.Contains(errs[0], `duplicate name "a"`) {
		t.Errorf("duplicate name: got %v", errs)
	}
	extra := `[{"name": "a", "fixture_id": "1", "xdr": "AAAA", "comment": "kept"}]`
	if errs := ValidateFixture(schema, []byte(extra)); len(errs) > 0 {
		t.Errorf("unknown field: got %v", errs)
	}
	if errs := ValidateFixture([]byte("{"), []byte("[]")); len(errs) != 1 {
		t.Errorf("unreadable schema: got %v", errs)
	}
}

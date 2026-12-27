package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v5"
)

func compileSnapshotSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource("schema/snapshot.schema.json", strings.NewReader(mustReadFile(t, "schema/snapshot.schema.json"))); err != nil {
		t.Fatal(err)
	}
	schema, err := compiler.Compile("schema/snapshot.schema.json")
	if err != nil {
		t.Fatalf("compile snapshot schema: %v", err)
	}
	return schema
}

func mustReadFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func snapshotDocuments(t *testing.T) []string {
	t.Helper()
	var paths []string
	err := filepath.WalkDir("testdata", func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".json") {
			return err
		}
		var doc map[string]json.RawMessage
		data, readErr := os.ReadFile(path)
		if readErr != nil || json.Unmarshal(data, &doc) != nil {
			return nil
		}
		if _, ok := doc["schema_version"]; !ok {
			return nil
		}
		if _, ok := doc["functions"]; !ok {
			return nil
		}
		if _, ok := doc["rows"]; ok { // report, not snapshot
			return nil
		}
		paths = append(paths, path)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return paths
}

func TestSnapshotSchemaValidatesTestdataSnapshots(t *testing.T) {
	schema := compileSnapshotSchema(t)
	paths := snapshotDocuments(t)
	if len(paths) == 0 {
		t.Fatal("no snapshot documents found under testdata")
	}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			var doc any
			if err := json.Unmarshal([]byte(mustReadFile(t, path)), &doc); err != nil {
				t.Fatal(err)
			}
			if err := schema.Validate(doc); err != nil {
				t.Fatalf("valid snapshot %s rejected: %v", path, err)
			}
		})
	}
}

func TestSnapshotSchemaRejectsBrokenSnapshots(t *testing.T) {
	schema := compileSnapshotSchema(t)
	valid := map[string]any{
		"schema_version": "2.0",
		"network":        "testnet",
		"generated_at":   "2026-10-26T23:21:33Z",
		"commit_sha":     "abc1234",
		"functions": []any{map[string]any{
			"name": "mint", "fixture_id": "f", "cpu_instructions": 10, "memory_bytes": nil,
			"read_bytes": 1, "write_bytes": 2, "pct_of_network_cap": 0.5,
		}},
	}
	if err := schema.Validate(valid); err != nil {
		t.Fatalf("valid 2.0 snapshot rejected: %v", err)
	}
	wasm21 := map[string]any{
		"schema_version": "2.1", "network": "testnet", "generated_at": "2026-10-26T23:21:33Z",
		"commit_sha": "", "protocol_version": 29, "caps_ledger": 123,
		"network_limits": map[string]any{
			"cpu_instructions": 400000000, "read_bytes": 200000, "write_bytes": 132096,
			"read_entries": 400, "write_entries": 200,
		},
		"functions": []any{},
	}
	if err := schema.Validate(wasm21); err != nil {
		t.Fatalf("valid 2.1 snapshot rejected: %v", err)
	}
	v10 := map[string]any{
		"schema_version": "1.0", "network": "testnet", "generated_at": "2026-01-01T00:00:00Z",
		"commit_sha": "abc", "functions": []any{map[string]any{
			"name": "old", "fixture_id": "f", "cpu_instructions": 10, "memory_bytes": 128,
			"read_bytes": 1, "write_bytes": 2, "pct_of_network_cap": 0.5,
		}},
	}
	if err := schema.Validate(v10); err != nil {
		t.Fatalf("valid 1.0 snapshot rejected: %v", err)
	}

	broken := []struct {
		name string
		doc  map[string]any
	}{
		{"unknown version", map[string]any{"schema_version": "9.9", "network": "testnet", "generated_at": "", "commit_sha": "", "functions": []any{}}},
		{"missing functions", map[string]any{"schema_version": "2.0", "network": "testnet", "generated_at": "", "commit_sha": ""}},
		{"negative cpu", map[string]any{"schema_version": "2.0", "network": "testnet", "generated_at": "", "commit_sha": "", "functions": []any{map[string]any{
			"name": "x", "fixture_id": "f", "cpu_instructions": -1, "memory_bytes": nil, "read_bytes": 1, "write_bytes": 2, "pct_of_network_cap": 0.5,
		}}}},
		{"wrong memory type", map[string]any{"schema_version": "2.0", "network": "testnet", "generated_at": "", "commit_sha": "", "functions": []any{map[string]any{
			"name": "x", "fixture_id": "f", "cpu_instructions": 1, "memory_bytes": "lots", "read_bytes": 1, "write_bytes": 2, "pct_of_network_cap": 0.5,
		}}}},
		{"2.1 missing metadata", map[string]any{"schema_version": "2.1", "network": "testnet", "generated_at": "", "commit_sha": "", "functions": []any{}}},
		{"2.1 zero network limit", func() map[string]any {
			d := map[string]any{}
			for k, v := range wasm21 {
				d[k] = v
			}
			d["network_limits"] = map[string]any{"cpu_instructions": 0, "read_bytes": 1, "write_bytes": 1, "read_entries": 1, "write_entries": 1}
			return d
		}()},
	}
	for _, tc := range broken {
		t.Run(tc.name, func(t *testing.T) {
			if err := schema.Validate(tc.doc); err == nil {
				t.Fatal("broken snapshot accepted by schema")
			}
		})
	}
}

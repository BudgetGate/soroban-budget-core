package main

import (
	"os"
	"path/filepath"
	"testing"
)

// TestRun checks the command's exit codes: 0 for a valid fixture, 1 for an invalid one, 2 for a
// missing file. The schema path is resolved relative to the repository root, so the test runs
// from the module root.
func TestRun(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	schema := filepath.Join(root, "schema", "fixture.schema.json")
	valid := filepath.Join(root, "testdata", "fixture.json")
	broken := filepath.Join(root, "testdata", "broken", "missing-xdr.json")
	if got := run([]string{"--schema", schema, valid}); got != 0 {
		t.Fatalf("valid fixture: exit %d, want 0", got)
	}
	if got := run([]string{"--schema", schema, broken}); got != 1 {
		t.Fatalf("broken fixture: exit %d, want 1", got)
	}
	if got := run([]string{"--schema", schema, filepath.Join(root, "testdata", "missing.json")}); got != 2 {
		t.Fatalf("missing fixture: exit %d, want 2", got)
	}
	if got := run(nil); got != 2 {
		t.Fatalf("no arguments: exit %d, want 2", got)
	}
	tmp, err := os.CreateTemp(t.TempDir(), "schema-*.json")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = tmp.WriteString(`{"type":"array"}`)
	_ = tmp.Close()
	if got := run([]string{"--schema", tmp.Name(), valid}); got != 0 {
		t.Fatalf("alternative schema: exit %d, want 0", got)
	}
}

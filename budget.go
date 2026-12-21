package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
)

const CurrentBudgetSchemaVersion = "1.0"

// BudgetMetrics holds per-metric absolute ceilings for a function or default.
type BudgetMetrics struct {
	CPUInstructions *int64 `json:"cpu_instructions"`
	ReadBytes       *int64 `json:"read_bytes"`
	WriteBytes      *int64 `json:"write_bytes"`
	ReadEntries     *int64 `json:"read_entries"`
	WriteEntries    *int64 `json:"write_entries"`
}

// BudgetFile is the JSON shape documented under "Budget File (Input)" in SCHEMA.md.
type BudgetFile struct {
	SchemaVersion string                   `json:"schema_version"`
	Default       *BudgetMetrics           `json:"default"`
	Functions     map[string]BudgetMetrics `json:"functions"`
}

func loadBudgetFile(path string) (*BudgetFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open budget file: %w", err)
	}
	defer f.Close()

	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	var bf BudgetFile
	if err := dec.Decode(&bf); err != nil {
		return nil, fmt.Errorf("decode budget file %s: %w", path, err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			err = errors.New("unexpected data after the JSON object")
		}
		return nil, fmt.Errorf("decode budget file %s: %w", path, err)
	}
	if bf.SchemaVersion != CurrentBudgetSchemaVersion {
		return nil, fmt.Errorf("budget file %s: unsupported schema_version %q (expected %q)", path, bf.SchemaVersion, CurrentBudgetSchemaVersion)
	}
	if bf.Default != nil {
		if err := bf.Default.validate("default"); err != nil {
			return nil, fmt.Errorf("budget file %s: %w", path, err)
		}
	}
	for name, bm := range bf.Functions {
		if strings.TrimSpace(name) == "" {
			return nil, fmt.Errorf("budget file %s: function name must not be empty", path)
		}
		if err := bm.validate("functions." + name); err != nil {
			return nil, fmt.Errorf("budget file %s: %w", path, err)
		}
	}
	return &bf, nil
}

func (bm BudgetMetrics) validate(prefix string) error {
	for _, field := range []struct {
		key string
		val *int64
	}{
		{"cpu_instructions", bm.CPUInstructions},
		{"read_bytes", bm.ReadBytes},
		{"write_bytes", bm.WriteBytes},
		{"read_entries", bm.ReadEntries},
		{"write_entries", bm.WriteEntries},
	} {
		if field.val != nil && *field.val < 0 {
			return fmt.Errorf("%s.%s must not be negative (got %d)", prefix, field.key, *field.val)
		}
	}
	return nil
}

func (bm BudgetMetrics) ceilingFor(metric string) (int64, bool) {
	var ptr *int64
	switch metric {
	case "CPUInstructions":
		ptr = bm.CPUInstructions
	case "ReadBytes":
		ptr = bm.ReadBytes
	case "WriteBytes":
		ptr = bm.WriteBytes
	case "ReadEntries":
		ptr = bm.ReadEntries
	case "WriteEntries":
		ptr = bm.WriteEntries
	}
	if ptr == nil {
		return 0, false
	}
	return *ptr, true
}

func (bf *BudgetFile) ceilingFor(fnName, metric string) (int64, bool) {
	if bf == nil {
		return 0, false
	}
	if bm, ok := bf.Functions[fnName]; ok {
		if c, has := bm.ceilingFor(metric); has {
			return c, true
		}
	}
	if bf.Default != nil {
		if c, has := bf.Default.ceilingFor(metric); has {
			return c, true
		}
	}
	return 0, false
}

// applyBudgets checks each measured metric in results against the budget file.
// Any function listed in the budget file but absent from newSnapshot triggers a warning on stderr.
func applyBudgets(results []DiffResult, bf *BudgetFile, newSnapshot *Snapshot, stderr io.Writer) []DiffResult {
	if bf == nil {
		return results
	}
	present := make(map[string]bool, len(newSnapshot.Functions))
	for _, fn := range newSnapshot.Functions {
		present[fn.Name] = true
	}
	var unused []string
	for name := range bf.Functions {
		if !present[name] {
			unused = append(unused, name)
		}
	}
	if len(unused) > 0 {
		slices.Sort(unused)
		fmt.Fprintf(stderr, "Warning: budget file has entries for functions not in the new snapshot: %s.\n", quotedList(unused))
	}

	out := make([]DiffResult, len(results))
	copy(out, results)
	for i := range out {
		r := &out[i]
		if r.Removed || r.Failed || r.Unavailable {
			continue
		}
		ceiling, ok := bf.ceilingFor(r.FunctionName, r.Metric)
		if !ok {
			continue
		}
		r.HasBudget = true
		r.BudgetCeiling = ceiling
		if r.NewValue > ceiling {
			r.BrokenBudget = true
			r.Regression = true
		}
	}
	return out
}

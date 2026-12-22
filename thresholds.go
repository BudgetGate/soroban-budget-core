package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
)

// FunctionOverrides are the per-function threshold overrides read from --thresholds. A nil field
// falls back to the command-line flag for that key. A pointer set to 0 disables that check for
// the function, like a 0 on the command line.
type FunctionOverrides struct {
	MaxDeltaPct             *float64 `json:"max_delta_pct"`
	CapWarningPct           *float64 `json:"cap_warning_pct"`
	MaxCPUIncrease          *int64   `json:"max_cpu_increase"`
	MaxReadBytesIncrease    *int64   `json:"max_read_bytes_increase"`
	MaxWriteBytesIncrease   *int64   `json:"max_write_bytes_increase"`
	MaxReadEntriesIncrease  *int64   `json:"max_read_entries_increase"`
	MaxWriteEntriesIncrease *int64   `json:"max_write_entries_increase"`
	MinCPUIncrease          *int64   `json:"min_cpu_increase"`
	MinReadBytesIncrease    *int64   `json:"min_read_bytes_increase"`
	MinWriteBytesIncrease   *int64   `json:"min_write_bytes_increase"`
	MinReadEntriesIncrease  *int64   `json:"min_read_entries_increase"`
	MinWriteEntriesIncrease *int64   `json:"min_write_entries_increase"`
}

// thresholdsFile is the JSON shape documented under "Thresholds File (Input)" in SCHEMA.md.
type thresholdsFile struct {
	Functions map[string]FunctionOverrides `json:"functions"`
}

// loadThresholdsFile reads and validates a thresholds file. Unknown keys at any level, values of
// the wrong JSON type, negative values, non-finite numbers and trailing data are errors.
func loadThresholdsFile(path string) (map[string]FunctionOverrides, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open thresholds file: %w", err)
	}
	defer f.Close()

	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	var file thresholdsFile
	if err := dec.Decode(&file); err != nil {
		return nil, fmt.Errorf("decode thresholds file %s: %w", path, err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			err = errors.New("unexpected data after the JSON object")
		}
		return nil, fmt.Errorf("decode thresholds file %s: %w", path, err)
	}

	for name, ov := range file.Functions {
		if strings.TrimSpace(name) == "" {
			return nil, fmt.Errorf("thresholds file %s: function name must not be empty", path)
		}
		if err := ov.validate(name); err != nil {
			return nil, fmt.Errorf("thresholds file %s: %w", path, err)
		}
	}
	return file.Functions, nil
}

// validate checks every override that is present.
func (ov FunctionOverrides) validate(name string) error {
	for _, v := range []struct {
		key   string
		value *float64
	}{
		{"max_delta_pct", ov.MaxDeltaPct},
		{"cap_warning_pct", ov.CapWarningPct},
	} {
		if v.value == nil {
			continue
		}
		if math.IsNaN(*v.value) || math.IsInf(*v.value, 0) {
			return fmt.Errorf("functions.%s.%s must be a finite number", name, v.key)
		}
		if *v.value < 0 {
			return fmt.Errorf("functions.%s.%s must not be negative", name, v.key)
		}
	}
	for _, v := range []struct {
		key   string
		value *int64
	}{
		{"max_cpu_increase", ov.MaxCPUIncrease},
		{"max_read_bytes_increase", ov.MaxReadBytesIncrease},
		{"max_write_bytes_increase", ov.MaxWriteBytesIncrease},
		{"max_read_entries_increase", ov.MaxReadEntriesIncrease},
		{"max_write_entries_increase", ov.MaxWriteEntriesIncrease},
		{"min_cpu_increase", ov.MinCPUIncrease},
		{"min_read_bytes_increase", ov.MinReadBytesIncrease},
		{"min_write_bytes_increase", ov.MinWriteBytesIncrease},
		{"min_read_entries_increase", ov.MinReadEntriesIncrease},
		{"min_write_entries_increase", ov.MinWriteEntriesIncrease},
	} {
		if v.value != nil && *v.value < 0 {
			return fmt.Errorf("functions.%s.%s must not be negative", name, v.key)
		}
	}
	return nil
}

// forFunction returns the thresholds that apply to one function and whether the thresholds file
// listed it. Only the keys set for that function replace the global values; the map is copied
// before a per-function absolute limit is written, so the caller's Thresholds is never changed.
func (t Thresholds) forFunction(name string) (Thresholds, bool) {
	ov, ok := t.Overrides[name]
	if !ok {
		return t, false
	}
	eff := t
	if ov.MaxDeltaPct != nil {
		eff.MaxDeltaPct = *ov.MaxDeltaPct
	}
	if ov.CapWarningPct != nil {
		eff.CapWarningPct = *ov.CapWarningPct
	}
	limits := []struct {
		metric string
		value  *int64
	}{
		{"CPUInstructions", ov.MaxCPUIncrease},
		{"ReadBytes", ov.MaxReadBytesIncrease},
		{"WriteBytes", ov.MaxWriteBytesIncrease},
		{"ReadEntries", ov.MaxReadEntriesIncrease},
		{"WriteEntries", ov.MaxWriteEntriesIncrease},
	}
	floors := []struct {
		metric string
		value  *int64
	}{
		{"CPUInstructions", ov.MinCPUIncrease},
		{"ReadBytes", ov.MinReadBytesIncrease},
		{"WriteBytes", ov.MinWriteBytesIncrease},
		{"ReadEntries", ov.MinReadEntriesIncrease},
		{"WriteEntries", ov.MinWriteEntriesIncrease},
	}
	changed := false
	for _, l := range limits {
		if l.value != nil {
			changed = true
			break
		}
	}
	if changed {
		eff.MaxIncrease = make(map[string]int64, len(t.MaxIncrease))
		for k, v := range t.MaxIncrease {
			eff.MaxIncrease[k] = v
		}
		for _, l := range limits {
			if l.value != nil {
				eff.MaxIncrease[l.metric] = *l.value
			}
		}
	}
	floorChanged := false
	for _, l := range floors {
		if l.value != nil {
			floorChanged = true
			break
		}
	}
	if floorChanged {
		eff.MinIncrease = make(map[string]int64, len(t.MinIncrease))
		for k, v := range t.MinIncrease {
			eff.MinIncrease[k] = v
		}
		for _, l := range floors {
			if l.value != nil {
				eff.MinIncrease[l.metric] = *l.value
			}
		}
	}
	return eff, true
}

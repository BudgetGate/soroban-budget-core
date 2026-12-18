package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

// CurrentSchemaVersion is the snapshot schema version core writes. See SCHEMA.md.
const CurrentSchemaVersion = "2.1"

// ErrUnsupportedSchema is returned by ParseSnapshot for a missing or unknown schema_version.
var ErrUnsupportedSchema = errors.New("unsupported snapshot schema_version")

type FixtureEntry struct {
	Name      string `json:"name"`
	FixtureID string `json:"fixture_id"`
	XDR       string `json:"xdr"`
	// Execute is "execute" as written: absent or true means the call is submitted with --execute,
	// false means it is only measured. It stays raw so that a value of another type is reported
	// with the entry's name (see executeEnabled).
	Execute json.RawMessage `json:"execute,omitempty"`
}

// executeEnabled reports whether --execute submits this entry. The default is true; a value that
// is not the JSON literal true or false is an error naming the entry.
func (f FixtureEntry) executeEnabled() (bool, error) {
	switch raw := strings.TrimSpace(string(f.Execute)); raw {
	case "", "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return false, fmt.Errorf("fixture entry %s: \"execute\" must be true or false, not %s", strconv.Quote(f.Name), truncate(raw, 40))
	}
}

// stringList is a flag that can be repeated.
type stringList []string

func (l *stringList) String() string     { return strings.Join(*l, ",") }
func (l *stringList) Set(v string) error { *l = append(*l, v); return nil }

// executionSkips decides which fixture calls --execute does not submit, and why: a name maps to
// the reason shown in the table. A call is skipped when its entry sets "execute": false, or when
// --execute-only is used and does not name it. A --execute-only name that is not in the fixture is
// an error, and so is an "execute" value that is not true or false.
func executionSkips(fixtures []FixtureEntry, only []string) (map[string]string, error) {
	skips := map[string]string{}
	known := map[string]bool{}
	for _, f := range fixtures {
		known[f.Name] = true
		enabled, err := f.executeEnabled()
		if err != nil {
			return nil, err
		}
		if !enabled {
			skips[f.Name] = `the fixture entry sets "execute": false`
		}
	}
	var unknown []string
	for _, n := range only {
		if !known[n] {
			unknown = append(unknown, n)
		}
	}
	if len(unknown) > 0 {
		return nil, fmt.Errorf("--execute-only names %s, which the fixture does not have; nothing was submitted", quotedList(unknown))
	}
	if len(only) > 0 {
		for _, f := range fixtures {
			if _, skipped := skips[f.Name]; !skipped && !slices.Contains(only, f.Name) {
				skips[f.Name] = "not named in --execute-only"
			}
		}
	}
	return skips, nil
}

type FunctionCost struct {
	Name            string  `json:"name"`
	FixtureID       string  `json:"fixture_id"`
	CPUInstructions int64   `json:"cpu_instructions"`
	MemoryBytes     *int64  `json:"memory_bytes"` // nil when the RPC does not report memory
	ReadBytes       int64   `json:"read_bytes"`
	WriteBytes      int64   `json:"write_bytes"`
	ReadEntries     *int64  `json:"read_entries"`  // nil in snapshots written before entry counts existed
	WriteEntries    *int64  `json:"write_entries"` // nil in snapshots written before entry counts existed
	PctOfNetworkCap float64 `json:"pct_of_network_cap"`
}

type Snapshot struct {
	SchemaVersion   string           `json:"schema_version"`
	ProtocolVersion int              `json:"protocol_version,omitempty"`
	CapsLedger      int64            `json:"caps_ledger,omitempty"`
	NetworkLimits   map[string]int64 `json:"network_limits,omitempty"`
	Network         string           `json:"network"`
	GeneratedAt     string           `json:"generated_at"`
	CommitSHA       string           `json:"commit_sha"`
	Functions       []FunctionCost   `json:"functions"`
}

func ParseSnapshot(r io.Reader) (*Snapshot, error) {
	var s Snapshot
	err := json.NewDecoder(r).Decode(&s)
	if err != nil {
		return nil, err
	}
	if err := checkSchemaVersion(s.SchemaVersion); err != nil {
		return nil, err
	}
	if s.SchemaVersion == "2.1" {
		if s.ProtocolVersion <= 0 {
			return nil, fmt.Errorf("snapshot 2.1: missing or invalid protocol_version")
		}
		if s.CapsLedger <= 0 {
			return nil, fmt.Errorf("snapshot 2.1: missing or invalid caps_ledger")
		}
		if len(s.NetworkLimits) == 0 {
			return nil, fmt.Errorf("snapshot 2.1: missing or zero network_limits")
		}
		for _, k := range []string{"cpu_instructions", "read_bytes", "write_bytes", "read_entries", "write_entries"} {
			if _, ok := s.NetworkLimits[k]; !ok {
				return nil, fmt.Errorf("snapshot 2.1: missing network_limits entry %s", k)
			}
		}
	}
	return &s, nil
}

// duplicateNames returns each name that occurs more than once in items, once, in the order the
// repeats appear. Snapshots are compared by function name, so a repeated name is ambiguous.
func duplicateNames[T any](items []T, name func(T) string) []string {
	seen := make(map[string]int)
	var dups []string
	for _, item := range items {
		n := name(item)
		seen[n]++
		if seen[n] == 2 {
			dups = append(dups, n)
		}
	}
	return dups
}

func functionName(fn FunctionCost) string { return fn.Name }

// withoutNames returns funcs minus every function whose name is in names.
func withoutNames(funcs []FunctionCost, names []string) []FunctionCost {
	var kept []FunctionCost
	for _, fn := range funcs {
		if !slices.Contains(names, fn.Name) {
			kept = append(kept, fn)
		}
	}
	return kept
}

// quotedList formats names as "a", "b" for messages.
func quotedList(names []string) string {
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = strconv.Quote(n)
	}
	return strings.Join(quoted, ", ")
}

// checkSchemaVersion accepts the versions core can compare. 1.0 snapshots differ from 2.0 only
// in ways the comparison already handles: memory_bytes may be a number (it is not compared) and
// read_entries/write_entries may be absent (reported as unavailable).
func checkSchemaVersion(v string) error {
	switch v {
	case "1.0", "2.0", "2.1":
		return nil
	case "":
		return fmt.Errorf("%w: missing", ErrUnsupportedSchema)
	}
	return fmt.Errorf("%w: %q (this build reads 1.0, 2.0 and %s)", ErrUnsupportedSchema, v, CurrentSchemaVersion)
}

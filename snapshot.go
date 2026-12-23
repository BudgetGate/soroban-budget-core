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

// schemaVersion20 is the snapshot schema before the network metadata of 2.1 (protocol_version,
// caps_ledger, network_limits). It is still read, and migrate upgrades 1.0 snapshots to it
// because a migration has no network to read the metadata from and must not invent it.
const schemaVersion20 = "2.0"

// networkLimitMetrics maps each limit core records in a 2.1 snapshot's network_limits to the
// NetworkCaps.Limits key it comes from. The JSON names are the snapshot's own metric fields.
var networkLimitMetrics = []struct{ jsonName, capsKey string }{
	{"cpu_instructions", "CPUInstructions"},
	{"read_bytes", "ReadBytes"},
	{"write_bytes", "WriteBytes"},
	{"read_entries", "ReadEntries"},
	{"write_entries", "WriteEntries"},
}

// networkLimitsFromCaps returns the network_limits object for a snapshot measured under caps.
func networkLimitsFromCaps(caps NetworkCaps) map[string]int64 {
	limits := make(map[string]int64, len(networkLimitMetrics))
	for _, m := range networkLimitMetrics {
		limits[m.jsonName] = caps.Limits[m.capsKey]
	}
	return limits
}

// ErrUnsupportedSchema is returned by ParseSnapshot for a missing or unknown schema_version.
var ErrUnsupportedSchema = errors.New("unsupported snapshot schema_version")

type FixtureEntry struct {
	Name      string `json:"name"`
	FixtureID string `json:"fixture_id"`
	XDR       string `json:"xdr,omitempty"`
	// Contract, Function, Args and Source describe a call in plain JSON instead of XDR (see
	// SCHEMA.md). Give either xdr or these fields, never both.
	Contract string          `json:"contract,omitempty"`
	Function string          `json:"function,omitempty"`
	Args     json.RawMessage `json:"args,omitempty"`
	Source   string          `json:"source,omitempty"`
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

// validateFixtureFields checks the fields the fixture format requires: every entry needs a
// non-empty name, fixture_id and xdr. It matches schema/fixture.schema.json so a malformed fixture
// is rejected before anything is simulated, with the entry and field named.
func validateFixtureFields(fixtures []FixtureEntry) error {
	for i, f := range fixtures {
		for _, req := range []struct{ field, value string }{{"name", f.Name}, {"fixture_id", f.FixtureID}, {"xdr", f.XDR}} {
			// A plain-JSON call has no xdr; validateFixtureEntries checks that it has one form only.
			if req.value == "" && !(req.field == "xdr" && f.isJSONCall()) {
				return fmt.Errorf("fixture entry %d: %q is required", i, req.field)
			}
		}
	}
	return nil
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
	SchemaVersion string         `json:"schema_version"`
	Network       string         `json:"network"`
	GeneratedAt   string         `json:"generated_at"`
	CommitSHA     string         `json:"commit_sha"`
	Functions     []FunctionCost `json:"functions"`
	// ProtocolVersion, CapsLedger and NetworkLimits record which network limits the snapshot's
	// pct_of_network_cap was computed under (schema 2.1). They are absent in 1.0 and 2.0 files.
	ProtocolVersion int              `json:"protocol_version,omitempty"`
	CapsLedger      int64            `json:"caps_ledger,omitempty"`
	NetworkLimits   map[string]int64 `json:"network_limits,omitempty"`
}

// decodeJSONStrict decodes one JSON value from r and rejects any content after it, including a
// second value. Whitespace after the value is allowed.
func decodeJSONStrict(r io.Reader, v any) error {
	dec := json.NewDecoder(r)
	if err := dec.Decode(v); err != nil {
		return err
	}
	var extra json.RawMessage
	switch err := dec.Decode(&extra); {
	case err == io.EOF:
		return nil
	case err == nil:
		return errors.New("unexpected content after the JSON value")
	default:
		return fmt.Errorf("unexpected content after the JSON value: %w", err)
	}
}

func ParseSnapshot(r io.Reader) (*Snapshot, error) {
	var s Snapshot
	if err := decodeJSONStrict(r, &s); err != nil {
		return nil, err
	}
	if err := checkSchemaVersion(s.SchemaVersion); err != nil {
		return nil, err
	}
	if err := validateSnapshotValues(&s); err != nil {
		return nil, err
	}
	if err := validateSnapshotMetadata(&s); err != nil {
		return nil, err
	}
	return &s, nil
}

// validateSnapshotMetadata checks the network metadata a 2.1 snapshot must carry: a protocol
// version, the ledger the limits were read at, and every limit in network_limits, each above
// zero. The error names the first missing field. 1.0 and 2.0 snapshots never have these fields,
// so they are not required there.
func validateSnapshotMetadata(s *Snapshot) error {
	if s.SchemaVersion != "2.1" {
		return nil
	}
	if s.ProtocolVersion <= 0 {
		return fmt.Errorf("snapshot schema_version 2.1 needs protocol_version above 0")
	}
	if s.CapsLedger <= 0 {
		return fmt.Errorf("snapshot schema_version 2.1 needs caps_ledger above 0")
	}
	for _, m := range networkLimitMetrics {
		if s.NetworkLimits[m.jsonName] <= 0 {
			return fmt.Errorf("snapshot schema_version 2.1 needs network_limits.%s above 0", m.jsonName)
		}
	}
	return nil
}

// validateSnapshotValues rejects negative metric values. Empty function names are handled by the
// caller: a new snapshot rejects them, while a baseline warns and drops them.
func validateSnapshotValues(s *Snapshot) error {
	for _, fn := range s.Functions {
		values := []struct {
			name  string
			value int64
		}{
			{"cpu_instructions", fn.CPUInstructions},
			{"read_bytes", fn.ReadBytes},
			{"write_bytes", fn.WriteBytes},
		}
		if fn.MemoryBytes != nil {
			values = append(values, struct {
				name  string
				value int64
			}{"memory_bytes", *fn.MemoryBytes})
		}
		if fn.ReadEntries != nil {
			values = append(values, struct {
				name  string
				value int64
			}{"read_entries", *fn.ReadEntries})
		}
		if fn.WriteEntries != nil {
			values = append(values, struct {
				name  string
				value int64
			}{"write_entries", *fn.WriteEntries})
		}
		for _, v := range values {
			if v.value < 0 {
				return fmt.Errorf("function %s: %s must not be negative (got %d)", strconv.Quote(fn.Name), v.name, v.value)
			}
		}
		if fn.PctOfNetworkCap < 0 {
			return fmt.Errorf("function %s: pct_of_network_cap must not be negative (got %v)", strconv.Quote(fn.Name), fn.PctOfNetworkCap)
		}
	}
	return nil
}

// validateFixtures checks a whole fixture before anything is measured or submitted: names and
// fixture_ids must be present and unique, and every xdr must decode as a transaction envelope.
func validateFixtures(fixtures []FixtureEntry) error {
	for i, f := range fixtures {
		if f.Name == "" {
			return fmt.Errorf("fixture entry %d has an empty name; each entry needs a name", i+1)
		}
	}
	if dups := duplicateNames(fixtures, func(f FixtureEntry) string { return f.Name }); len(dups) > 0 {
		return fmt.Errorf("fixture has more than one entry named %s; each name must be unique, since the baseline is matched by name", quotedList(dups))
	}
	for _, f := range fixtures {
		if f.FixtureID == "" {
			return fmt.Errorf("fixture entry %s has an empty fixture_id; each entry needs a unique fixture_id", strconv.Quote(f.Name))
		}
	}
	if dups := duplicateNames(fixtures, func(f FixtureEntry) string { return f.FixtureID }); len(dups) > 0 {
		return fmt.Errorf("fixture has more than one entry with fixture_id %s; each fixture_id must be unique", quotedList(dups))
	}
	return nil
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
// read_entries/write_entries may be absent (reported as unavailable). 2.1 only adds optional
// network metadata, so it compares exactly like 2.0.
func checkSchemaVersion(v string) error {
	switch v {
	case "1.0", schemaVersion20, CurrentSchemaVersion:
		return nil
	case "":
		return fmt.Errorf("%w: missing", ErrUnsupportedSchema)
	}
	return fmt.Errorf("%w: %q (this build reads 1.0, %s and %s)", ErrUnsupportedSchema, v, schemaVersion20, CurrentSchemaVersion)
}

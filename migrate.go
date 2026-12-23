package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
)

const migrateUsage = "Usage: budget-core migrate <snapshot.json|history.json> --output <file>"

// migrateWarning explains what changes for 1.0 snapshots and why nothing is estimated.
const migrateWarning = "Warning: migrated from schema 1.0 to 2.0. cpu_instructions in 1.0 snapshots include the RPC's simulation padding, so they are not comparable with 2.0 CPU values; they were kept as recorded and not adjusted. Values that 1.0 did not record (read_entries, write_entries) stay null, marked unknown, and nothing is estimated."

// runMigrate upgrades a 1.0 snapshot, or a history file with a "snapshots" array, to the
// current schema. A snapshot that is already current is copied unchanged.
func runMigrate(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	output := ""
	var files []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-h" || a == "--help" || a == "-help":
			fmt.Fprintln(stdout, migrateUsage)
			return exitOK
		case a == "--output" || a == "-output" || a == "-o":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "--output needs a value.")
				fmt.Fprintln(stderr, migrateUsage)
				return exitError
			}
			i++
			output = args[i]
		case strings.HasPrefix(a, "--output=") || strings.HasPrefix(a, "-output="):
			output = a[strings.Index(a, "=")+1:]
		case strings.HasPrefix(a, "-o="):
			output = a[len("-o="):]
		case strings.HasPrefix(a, "-") && a != "-":
			fmt.Fprintf(stderr, "Unknown option %s.\n", a)
			fmt.Fprintln(stderr, migrateUsage)
			return exitError
		default:
			files = append(files, a)
		}
	}
	if len(files) != 1 || output == "" {
		fmt.Fprintln(stderr, migrateUsage)
		return exitError
	}
	path := files[0]
	var input []byte
	var err error
	if path == "-" {
		input, err = io.ReadAll(io.LimitReader(stdin, maxInputBytes+1))
	} else {
		input, err = os.ReadFile(path)
	}
	if err != nil {
		fmt.Fprintf(stderr, "Error reading %s: %v\n", path, err)
		return exitError
	}
	if len(input) > maxInputBytes {
		fmt.Fprintf(stderr, "Error reading %s: input is larger than %d bytes\n", path, maxInputBytes)
		return exitError
	}
	trimmed := bytes.TrimSpace(input)
	if len(trimmed) == 0 {
		fmt.Fprintf(stderr, "Error reading %s: input is empty\n", path)
		return exitError
	}

	var result []byte
	var notes []string
	if trimmed[0] == '[' {
		fmt.Fprintf(stderr, "Error reading %s: expected a snapshot or a history file with a \"snapshots\" array\n", path)
		return exitError
	}
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &probe); err != nil {
		fmt.Fprintf(stderr, "Error reading %s: %v\n", path, err)
		return exitError
	}
	if rawSnaps, ok := probe["snapshots"]; ok {
		var snaps []json.RawMessage
		if err := json.Unmarshal(rawSnaps, &snaps); err != nil {
			fmt.Fprintf(stderr, "Error reading %s: \"snapshots\" must be an array: %v\n", path, err)
			return exitError
		}
		out := make([]json.RawMessage, len(snaps))
		migrated := 0
		for i, raw := range snaps {
			migratedOne, note, err := migrateSnapshotBytes(raw)
			if err != nil {
				fmt.Fprintf(stderr, "Error reading %s: snapshot %d: %v\n", path, i+1, err)
				return exitError
			}
			out[i] = migratedOne
			if note != "" {
				notes = append(notes, fmt.Sprintf("snapshot %d: %s", i+1, note))
			}
			if note == migrateWarning {
				migrated++
			}
		}
		encodedSnaps, err := json.MarshalIndent(out, "  ", "  ")
		if err != nil {
			fmt.Fprintf(stderr, "Error encoding migrated history: %v\n", err)
			return exitError
		}
		// Rebuild the object with every original top-level key, replacing only "snapshots".
		var buf bytes.Buffer
		buf.WriteString("{\n")
		keys := make([]string, 0, len(probe))
		for k := range probe {
			keys = append(keys, k)
		}
		// Keep "snapshots" last, as the Action writes it.
		for pass := 0; pass < 2; pass++ {
			for _, k := range keys {
				if (k == "snapshots") != (pass == 1) {
					continue
				}
				name, _ := json.Marshal(k)
				if k == "snapshots" {
					fmt.Fprintf(&buf, "  %s: %s", name, indentRaw(encodedSnaps, "  "))
				} else {
					fmt.Fprintf(&buf, "  %s: %s", name, indentRaw(probe[k], "  "))
				}
				if !(pass == 1 && k == "snapshots") {
					buf.WriteString(",")
				}
				buf.WriteString("\n")
			}
		}
		buf.WriteString("}\n")
		result = buf.Bytes()
		if migrated > 0 {
			notes = append([]string{migrateWarning, fmt.Sprintf("Migrated %d of %d snapshots; %d were already current.", migrated, len(snaps), len(snaps)-migrated)}, notes[migrated:]...)
		} else {
			notes = append([]string{fmt.Sprintf("All %d snapshots are already current (schema %s or later); copied unchanged.", len(snaps), schemaVersion20)}, notes...)
		}
	} else {
		migratedBytes, note, err := migrateSnapshotBytes(trimmed)
		if err != nil {
			fmt.Fprintf(stderr, "Error reading %s: %v\n", path, err)
			return exitError
		}
		if strings.HasPrefix(note, "Already current") {
			// Copy the snapshot byte-for-byte, as recorded.
			result = input
		} else {
			var pretty bytes.Buffer
			if err := json.Indent(&pretty, migratedBytes, "", "  "); err != nil {
				// Should not happen: migratedBytes was produced by encoding/json.
				fmt.Fprintf(stderr, "Error encoding migrated snapshot: %v\n", err)
				return exitError
			}
			pretty.WriteByte('\n')
			result = pretty.Bytes()
		}
		notes = append(notes, note)
	}

	for _, n := range notes {
		if n != "" {
			fmt.Fprintln(stderr, n)
		}
	}
	if output == "-" {
		if _, err := stdout.Write(result); err != nil {
			fmt.Fprintf(stderr, "Error writing migrated output: %v\n", err)
			return exitError
		}
		return exitOK
	}
	if err := writeFileAtomic(output, func(w io.Writer) error {
		_, err := w.Write(result)
		return err
	}); err != nil {
		fmt.Fprintf(stderr, "Error writing %s: %v\n", output, err)
		return exitError
	}
	fmt.Fprintf(stderr, "Wrote %s.\n", output)
	return exitOK
}

// migrateSnapshotBytes returns a current-schema snapshot and a note describing what was done.
// A snapshot that is already current is returned byte-for-byte unchanged.
func migrateSnapshotBytes(raw []byte) ([]byte, string, error) {
	var head struct {
		SchemaVersion string `json:"schema_version"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return nil, "", err
	}
	if err := checkSchemaVersion(head.SchemaVersion); err != nil {
		return nil, "", err
	}
	if head.SchemaVersion == schemaVersion20 || head.SchemaVersion == CurrentSchemaVersion {
		return raw, fmt.Sprintf("Already current (schema %s); copied unchanged.", head.SchemaVersion), nil
	}
	// 1.0: decode into the current structure. Fields 1.0 did not record stay nil and are written
	// as null, meaning unknown. CPU values are kept as recorded; the warning says they are padded.
	var s Snapshot
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, "", err
	}
	// Upgrade to 2.0, not 2.1: a 1.0 snapshot has no protocol or limits on record, and a
	// migration reads no network, so it must not invent the 2.1 metadata.
	s.SchemaVersion = schemaVersion20
	out, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return nil, "", err
	}
	return out, migrateWarning, nil
}

// indentRaw indents a raw JSON value by prefix on every line but the first.
func indentRaw(raw []byte, prefix string) string {
	lines := strings.Split(string(raw), "\n")
	for i := 1; i < len(lines); i++ {
		lines[i] = prefix + lines[i]
	}
	return strings.Join(lines, "\n")
}

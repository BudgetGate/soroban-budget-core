package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

func reorderFlags(fs *flag.FlagSet, args []string) []string {
	// Allow flags before or after positional args (Go's flag package stops at the first positional).
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			name := strings.TrimLeft(a, "-")
			if eq := strings.IndexByte(name, '='); eq >= 0 {
				name = name[:eq]
			}
			if f := fs.Lookup(name); f != nil {
				flags = append(flags, a)
				// non-bool flags take a following value when not in --name=value form
				if !strings.Contains(a, "=") {
					isBool := false
					if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); ok {
						isBool = bf.IsBoolFlag()
					}
					if !isBool && i+1 < len(args) {
						i++
						flags = append(flags, args[i])
					}
				}
				continue
			}
			// Unknown flag: keep in place so flag.Parse reports it.
			flags = append(flags, a)
			continue
		}
		pos = append(pos, a)
	}
	return append(flags, pos...)
}

func runValidate(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("validate", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	if err := fs.Parse(reorderFlags(fs, args)); err != nil {
		fmt.Fprintln(stderr, "Usage: budget-core validate <file>...")
		return exitError
	}
	paths := fs.Args()
	if len(paths) == 0 {
		fmt.Fprintln(stderr, "validate needs at least one snapshot file.")
		fmt.Fprintln(stderr, "Usage: budget-core validate <file>...")
		return exitError
	}
	allOK := true
	for _, path := range paths {
		problems := validateSnapshotFile(path)
		if len(problems) == 0 {
			fmt.Fprintf(stdout, "ok\t%s\n", path)
			continue
		}
		allOK = false
		fmt.Fprintf(stdout, "invalid\t%s\t%s\n", path, strings.Join(problems, "; "))
	}
	if allOK {
		return exitOK
	}
	return exitError
}

// validateSnapshotFile checks one snapshot with the parser a run uses (ParseSnapshot), then the
// rules a run applies after parsing: function names must be present and unique. The name rules
// are also checked when parsing fails, as long as the file is JSON, so one pass lists every
// problem it can find.
func validateSnapshotFile(path string) []string {
	data, err := os.ReadFile(path)
	if err != nil {
		return []string{err.Error()}
	}
	var problems []string
	var functions []FunctionCost
	if s, err := ParseSnapshot(bytes.NewReader(data)); err != nil {
		problems = append(problems, err.Error())
		var loose struct {
			Functions []FunctionCost `json:"functions"`
		}
		if json.Unmarshal(data, &loose) == nil {
			functions = loose.Functions
		}
	} else {
		functions = s.Functions
	}
	if slices.ContainsFunc(functions, func(fn FunctionCost) bool { return fn.Name == "" }) {
		problems = append(problems, "a function has an empty name")
	}
	if dups := duplicateNames(functions, functionName); len(dups) > 0 {
		problems = append(problems, fmt.Sprintf("duplicate function name(s): %s", quotedList(dups)))
	}
	return problems
}

func runMerge(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("merge", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	output := fs.String("output", "", "Write the merged snapshot to this file.")
	prefix := fs.Bool("prefix", false, "Prefix function names with the source file base name to make them unique.")
	if err := fs.Parse(reorderFlags(fs, args)); err != nil {
		fmt.Fprintln(stderr, "Usage: budget-core merge <file> <file>... --output <file> [--prefix]")
		return exitError
	}
	paths := fs.Args()
	if len(paths) < 2 {
		fmt.Fprintln(stderr, "merge needs at least two snapshot files.")
		fmt.Fprintln(stderr, "Usage: budget-core merge <file> <file>... --output <file> [--prefix]")
		return exitError
	}
	if *output == "" {
		fmt.Fprintln(stderr, "--output is required.")
		fmt.Fprintln(stderr, "Usage: budget-core merge <file> <file>... --output <file> [--prefix]")
		return exitError
	}
	var snaps []*Snapshot
	for _, p := range paths {
		s, code := readSnapshot("snapshot", p, stdin, stderr)
		if code != exitOK {
			return code
		}
		if dups := duplicateNames(s.Functions, functionName); len(dups) > 0 {
			fmt.Fprintf(stderr, "snapshot %s has duplicate function name(s): %s\n", p, quotedList(dups))
			return exitError
		}
		snaps = append(snaps, s)
	}

	first := snaps[0]
	for i, s := range snaps[1:] {
		if s.Network != first.Network {
			fmt.Fprintf(stderr, "snapshots have different networks: %q (%s) and %q (%s)\n", first.Network, paths[0], s.Network, paths[i+1])
			return exitError
		}
		if s.SchemaVersion != first.SchemaVersion {
			fmt.Fprintf(stderr, "snapshots have different schema versions: %q (%s) and %q (%s)\n", first.SchemaVersion, paths[0], s.SchemaVersion, paths[i+1])
			return exitError
		}
		if s.CommitSHA != first.CommitSHA {
			fmt.Fprintf(stderr, "snapshots have different commit_sha values: %q (%s) and %q (%s)\n", first.CommitSHA, paths[0], s.CommitSHA, paths[i+1])
			return exitError
		}
	}

	type named struct {
		fn     FunctionCost
		source string
	}
	var all []named
	for i, s := range snaps {
		src := paths[i]
		base := strings.TrimSuffix(filepath.Base(src), filepath.Ext(src))
		for _, fn := range s.Functions {
			n := fn
			if *prefix {
				n.Name = base + "." + fn.Name
			}
			all = append(all, named{fn: n, source: src})
		}
	}

	seen := map[string]string{}
	var dups []string
	for _, n := range all {
		if prev, ok := seen[n.fn.Name]; ok {
			dups = append(dups, fmt.Sprintf("%s (in %s and %s)", strconv.Quote(n.fn.Name), prev, n.source))
		} else {
			seen[n.fn.Name] = n.source
		}
	}
	if len(dups) > 0 {
		sort.Strings(dups)
		fmt.Fprintln(stderr, "merged snapshot would contain duplicate function names:")
		for _, d := range dups {
			fmt.Fprintln(stderr, "  - "+d)
		}
		fmt.Fprintln(stderr, "Use --prefix to make names unique by source file.")
		return exitError
	}

	sort.Slice(all, func(i, j int) bool { return all[i].fn.Name < all[j].fn.Name })
	merged := &Snapshot{
		SchemaVersion: first.SchemaVersion,
		Network:       first.Network,
		GeneratedAt:   latestGeneratedAt(snaps),
		CommitSHA:     first.CommitSHA,
		Functions:     make([]FunctionCost, 0, len(all)),
	}
	for _, n := range all {
		merged.Functions = append(merged.Functions, n.fn)
	}
	if err := writeSnapshot(*output, merged); err != nil {
		fmt.Fprintf(stderr, "Error writing merged snapshot: %v\n", err)
		return exitError
	}
	fmt.Fprintf(stdout, "merged %d snapshots (%d functions) -> %s\n", len(snaps), len(merged.Functions), *output)
	return exitOK
}

func latestGeneratedAt(snaps []*Snapshot) string {
	latest := ""
	var latestT time.Time
	for _, s := range snaps {
		if s.GeneratedAt == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339, s.GeneratedAt)
		if err != nil {
			// Keep a deterministic fallback: prefer lexicographically max valid/invalid string.
			if s.GeneratedAt > latest && latestT.IsZero() {
				latest = s.GeneratedAt
			}
			continue
		}
		if latest == "" || t.After(latestT) {
			latestT = t
			latest = s.GeneratedAt
		}
	}
	if latest == "" && len(snaps) > 0 {
		return snaps[0].GeneratedAt
	}
	return latest
}

type HistoryFile struct {
	Snapshots []Snapshot `json:"snapshots"`
}

func runHistory(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "Usage: budget-core history <append|report> ...")
		return exitError
	}
	switch args[0] {
	case "append":
		return runHistoryAppend(args[1:], stdin, stdout, stderr)
	case "report":
		return runHistoryReport(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "Unknown history command %q.\n", args[0])
		fmt.Fprintln(stderr, "Usage: budget-core history <append|report> ...")
		return exitError
	}
}

func runHistoryAppend(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("history append", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	historyPath := fs.String("history", "", "Path to history JSON file to create or update.")
	limit := fs.Int("limit", 200, "Maximum number of snapshots to keep (drops oldest).")
	if err := fs.Parse(reorderFlags(fs, args)); err != nil {
		fmt.Fprintln(stderr, "Usage: budget-core history append --history <file> <snapshot.json> [--limit N]")
		return exitError
	}
	rest := fs.Args()
	if *historyPath == "" || len(rest) != 1 {
		fmt.Fprintln(stderr, "Usage: budget-core history append --history <file> <snapshot.json> [--limit N]")
		return exitError
	}
	if *limit < 1 {
		fmt.Fprintln(stderr, "--limit must be at least 1.")
		return exitError
	}
	snap, code := readSnapshot("snapshot", rest[0], stdin, stderr)
	if code != exitOK {
		return code
	}
	if dups := duplicateNames(snap.Functions, functionName); len(dups) > 0 {
		fmt.Fprintf(stderr, "snapshot has duplicate function name(s): %s\n", quotedList(dups))
		return exitError
	}

	h, err := readHistoryFile(*historyPath)
	if err != nil {
		fmt.Fprintf(stderr, "Error reading history %s: %v\n", *historyPath, err)
		return exitError
	}
	h.Snapshots = append(h.Snapshots, *snap)
	if len(h.Snapshots) > *limit {
		h.Snapshots = h.Snapshots[len(h.Snapshots)-*limit:]
	}
	if err := writeHistoryFile(*historyPath, h); err != nil {
		fmt.Fprintf(stderr, "Error writing history %s: %v\n", *historyPath, err)
		return exitError
	}
	fmt.Fprintf(stdout, "appended %s (%d snapshots)\n", rest[0], len(h.Snapshots))
	return exitOK
}

func readHistoryFile(path string) (*HistoryFile, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &HistoryFile{Snapshots: []Snapshot{}}, nil
		}
		return nil, err
	}
	var h HistoryFile
	if err := json.Unmarshal(b, &h); err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	if h.Snapshots == nil {
		// Accept {"snapshots":null} as empty.
		h.Snapshots = []Snapshot{}
	}
	// Validate entries so we never append to/overwrite a corrupted or incompatible history.
	for i, s := range h.Snapshots {
		if err := checkSchemaVersion(s.SchemaVersion); err != nil {
			return nil, fmt.Errorf("snapshots[%d]: %w", i, err)
		}
		if err := validateSnapshotValues(&h.Snapshots[i]); err != nil {
			return nil, fmt.Errorf("snapshots[%d]: %w", i, err)
		}
		if err := validateSnapshotMetadata(&h.Snapshots[i]); err != nil {
			return nil, fmt.Errorf("snapshots[%d]: %w", i, err)
		}
		if dups := duplicateNames(s.Functions, functionName); len(dups) > 0 {
			return nil, fmt.Errorf("snapshots[%d]: duplicate function name(s): %s", i, quotedList(dups))
		}
	}
	return &h, nil
}

func writeHistoryFile(path string, h *HistoryFile) error {
	data, err := json.MarshalIndent(h, "", "  ")
	if err != nil {
		return fmt.Errorf("encode history: %w", err)
	}
	return writeFileAtomic(path, func(w io.Writer) error {
		_, err := w.Write(append(data, '\n'))
		return err
	})
}

type metricVal struct {
	v   int64
	set bool
}

func metricOf(fn FunctionCost, metric string) metricVal {
	switch metric {
	case "CPUInstructions":
		return metricVal{v: fn.CPUInstructions, set: true}
	case "ReadBytes":
		return metricVal{v: fn.ReadBytes, set: true}
	case "WriteBytes":
		return metricVal{v: fn.WriteBytes, set: true}
	case "ReadEntries":
		if fn.ReadEntries == nil {
			return metricVal{}
		}
		return metricVal{v: *fn.ReadEntries, set: true}
	case "WriteEntries":
		if fn.WriteEntries == nil {
			return metricVal{}
		}
		return metricVal{v: *fn.WriteEntries, set: true}
	default:
		return metricVal{}
	}
}

var historyMetrics = []string{"CPUInstructions", "ReadBytes", "WriteBytes", "ReadEntries", "WriteEntries"}

func runHistoryReport(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("history report", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	since := fs.String("since", "", "Limit to snapshots at/after this commit SHA or RFC3339 date.")
	if err := fs.Parse(reorderFlags(fs, args)); err != nil {
		fmt.Fprintln(stderr, "Usage: budget-core history report <history.json> [--since <commit|date>]")
		return exitError
	}
	rest := fs.Args()
	if len(rest) != 1 {
		fmt.Fprintln(stderr, "Usage: budget-core history report <history.json> [--since <commit|date>]")
		return exitError
	}
	h, err := readHistoryFile(rest[0])
	if err != nil {
		fmt.Fprintf(stderr, "Error reading history %s: %v\n", rest[0], err)
		return exitError
	}
	if len(h.Snapshots) == 0 {
		fmt.Fprintln(stderr, "history has no snapshots.")
		return exitError
	}
	// Validate all (readHistoryFile already does) and pick range.
	start := 0
	if *since != "" {
		idx := -1
		// Try commit match first, then date.
		for i, s := range h.Snapshots {
			if s.CommitSHA == *since {
				idx = i
				break
			}
		}
		if idx == -1 {
			if t, err := time.Parse(time.RFC3339, *since); err == nil {
				for i, s := range h.Snapshots {
					st, err := time.Parse(time.RFC3339, s.GeneratedAt)
					if err == nil && !st.Before(t) {
						idx = i
						break
					}
				}
			} else if t, err2 := time.Parse("2006-01-02", *since); err2 == nil {
				for i, s := range h.Snapshots {
					st, err := time.Parse(time.RFC3339, s.GeneratedAt)
					if err == nil && !st.Before(t) {
						idx = i
						break
					}
				}
			}
		}
		if idx == -1 {
			fmt.Fprintf(stderr, "No snapshot found matching --since %q.\n", *since)
			return exitError
		}
		start = idx
	}
	window := h.Snapshots[start:]
	if len(window) == 0 {
		fmt.Fprintln(stderr, "No snapshots in selected range.")
		return exitError
	}
	// Network consistency check.
	networks := map[string]bool{}
	for _, s := range window {
		n := snapshotNetwork(&s)
		if n == "" {
			n = "(unknown)"
		}
		networks[n] = true
	}
	if len(networks) > 1 {
		parts := make([]string, 0, len(networks))
		for n := range networks {
			parts = append(parts, strconv.Quote(n))
		}
		sort.Strings(parts)
		fmt.Fprintf(stderr, "history range spans multiple networks: %s; changes are not comparable\n", strings.Join(parts, ", "))
		return exitError
	}

	// Collect function order: first appearance, then any new ones.
	index := map[string]int{}
	var names []string
	for _, s := range window {
		for _, fn := range s.Functions {
			if _, ok := index[fn.Name]; !ok {
				index[fn.Name] = len(names)
				names = append(names, fn.Name)
			}
		}
	}
	first := window[0]
	last := window[len(window)-1]
	firstByName := map[string]FunctionCost{}
	for _, fn := range first.Functions {
		firstByName[fn.Name] = fn
	}
	lastByName := map[string]FunctionCost{}
	for _, fn := range last.Functions {
		lastByName[fn.Name] = fn
	}

	fmt.Fprintf(stdout, "History report: %d snapshots", len(window))
	if first.GeneratedAt != "" || last.GeneratedAt != "" {
		fmt.Fprintf(stdout, " (%s -> %s)", displayTime(first.GeneratedAt), displayTime(last.GeneratedAt))
	}
	fmt.Fprintln(stdout)
	if n := snapshotNetwork(&first); n != "" {
		fmt.Fprintf(stdout, "Network: %s\n", n)
	}
	fmt.Fprintln(stdout)
	fmt.Fprintln(stdout, "| Function | Metric | First | Latest | Change | Note |")
	fmt.Fprintln(stdout, "|----------|--------|------:|-------:|-------:|------|")
	for _, name := range names {
		f, hasFirst := firstByName[name]
		l, hasLast := lastByName[name]
		for _, metric := range historyMetrics {
			var fv, lv metricVal
			if hasFirst {
				fv = metricOf(f, metric)
			}
			if hasLast {
				lv = metricOf(l, metric)
			}
			note := ""
			firstCell := "n/a"
			lastCell := "n/a"
			changeCell := "n/a"
			switch {
			case !hasFirst:
				note = "added after first snapshot"
				if lv.set {
					lastCell = fmt.Sprintf("%d", lv.v)
				} else {
					note = "added after first snapshot; latest value missing"
				}
			case !hasLast:
				note = "missing in latest snapshot"
				if fv.set {
					firstCell = fmt.Sprintf("%d", fv.v)
				} else {
					note = "missing in latest snapshot; first value missing"
				}
			case !fv.set && !lv.set:
				note = "missing in both"
			case !fv.set:
				lastCell = fmt.Sprintf("%d", lv.v)
				note = "first value missing"
			case !lv.set:
				firstCell = fmt.Sprintf("%d", fv.v)
				note = "latest value missing"
			default:
				firstCell = fmt.Sprintf("%d", fv.v)
				lastCell = fmt.Sprintf("%d", lv.v)
				delta := lv.v - fv.v
				if fv.v == 0 {
					if delta == 0 {
						changeCell = "0 (0.00%)"
					} else {
						changeCell = fmt.Sprintf("%+d (from 0)", delta)
					}
				} else {
					pct := (float64(delta) / float64(fv.v)) * 100.0
					if delta == 0 {
						changeCell = "0 (0.00%)"
					} else {
						changeCell = fmt.Sprintf("%+d (%+.2f%%)", delta, pct)
					}
				}
			}
			fmt.Fprintf(stdout, "| %s | %s | %s | %s | %s | %s |\n", escapeCell(name), metric, firstCell, lastCell, changeCell, note)
		}
	}
	return exitOK
}

func displayTime(s string) string {
	if s == "" {
		return "unknown"
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return s
	}
	return t.UTC().Format("2006-01-02")
}

// subcommandHelp is the list of word commands shown by --help. Each one is given before any flag.
const subcommandHelp = `Commands (before any flag; all but doctor work offline):
  accept     Copy the new costs of chosen functions into a baseline.
  validate   Check snapshot files with the parser a run uses.
  merge      Join snapshots from parallel jobs into one.
  history    append: add a snapshot to a local history; report: summarise it.
  show       Print one snapshot as a table (--sort name or a metric).
  migrate    Upgrade a 1.0 snapshot or a history file to schema 2.0.
  inspect    Decode a fixture's calls (source, contract, function, args).
  doctor     Check an RPC and a fixture's accounts and contracts (uses the RPC).`

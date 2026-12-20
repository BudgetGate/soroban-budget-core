package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
)

// showSortKeys lists the values --sort accepts: the function name or a snapshot metric.
var showSortKeys = []string{"name", "cpu_instructions", "memory_bytes", "read_bytes", "write_bytes", "read_entries", "write_entries", "pct_of_network_cap"}

const showUsage = "Usage: budget-core show <snapshot.json> [--sort name|metric]"

// runShow prints one snapshot as a table without any network access.
func runShow(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	sortBy := "name"
	var files []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-h" || a == "--help" || a == "-help":
			fmt.Fprintln(stdout, showUsage)
			fmt.Fprintf(stdout, "Sort keys: %s.\n", strings.Join(showSortKeys, ", "))
			return exitOK
		case a == "--sort" || a == "-sort":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "--sort needs a value.")
				fmt.Fprintln(stderr, showUsage)
				return exitError
			}
			i++
			sortBy = args[i]
		case strings.HasPrefix(a, "--sort=") || strings.HasPrefix(a, "-sort="):
			sortBy = a[strings.Index(a, "=")+1:]
		case strings.HasPrefix(a, "-") && a != "-":
			fmt.Fprintf(stderr, "Unknown option %s.\n", a)
			fmt.Fprintln(stderr, showUsage)
			return exitError
		default:
			files = append(files, a)
		}
	}
	if len(files) != 1 {
		fmt.Fprintln(stderr, showUsage)
		return exitError
	}
	if !validShowSort(sortBy) {
		fmt.Fprintf(stderr, "Unknown --sort key %s; use one of %s.\n", strconv.Quote(sortBy), strings.Join(showSortKeys, ", "))
		return exitError
	}

	path := files[0]
	var data []byte
	var err error
	if path == "-" {
		data, err = io.ReadAll(io.LimitReader(os.Stdin, maxInputBytes+1))
	} else {
		data, err = os.ReadFile(path)
	}
	if err != nil {
		fmt.Fprintf(stderr, "Error reading snapshot %s: %v\n", path, err)
		return exitError
	}
	if len(data) > maxInputBytes {
		fmt.Fprintf(stderr, "Error reading snapshot %s: input is larger than %d bytes\n", path, maxInputBytes)
		return exitError
	}
	s, err := ParseSnapshot(bytes.NewReader(data))
	if err != nil {
		fmt.Fprintf(stderr, "Error reading snapshot %s: %v\n", path, err)
		return exitError
	}
	if dups := duplicateNames(s.Functions, functionName); len(dups) > 0 {
		fmt.Fprintf(stderr, "Warning: the snapshot has more than one function named %s.\n", quotedList(dups))
	}

	funcs := append([]FunctionCost(nil), s.Functions...)
	sortShowFunctions(funcs, sortBy)

	fmt.Fprintf(stdout, "Schema: %s\n", notReported(s.SchemaVersion))
	fmt.Fprintf(stdout, "Network: %s\n", notReported(s.Network))
	fmt.Fprintf(stdout, "Generated at: %s\n", notReported(s.GeneratedAt))
	fmt.Fprintf(stdout, "Commit: %s\n", notReported(s.CommitSHA))
	fmt.Fprintf(stdout, "Functions: %d\n\n", len(funcs))
	stdout.Write([]byte("| Function | CPU Instructions | Memory (bytes) | Read Bytes | Write Bytes | Read Entries | Write Entries | % of Network Cap |\n"))
	stdout.Write([]byte("|----------|------------------|----------------|------------|-------------|--------------|---------------|------------------|\n"))
	for _, fn := range funcs {
		fmt.Fprintf(stdout, "| %s | %d | %s | %d | %d | %s | %s | %s |\n",
			escapeCell(fn.Name),
			fn.CPUInstructions,
			optionalShowValue(fn.MemoryBytes),
			fn.ReadBytes,
			fn.WriteBytes,
			optionalShowValue(fn.ReadEntries),
			optionalShowValue(fn.WriteEntries),
			formatSnapshotCap(fn.PctOfNetworkCap))
	}
	return exitOK
}

// validShowSort reports whether key is a sort key --sort accepts.
func validShowSort(key string) bool {
	for _, k := range showSortKeys {
		if key == k {
			return true
		}
	}
	return false
}

// notReported renders a missing metadata value.
func notReported(s string) string {
	if strings.TrimSpace(s) == "" {
		return "not reported"
	}
	return printable(s)
}

// optionalShowValue renders an optional metric: "not reported" when it is unknown.
func optionalShowValue(v *int64) string {
	if v == nil {
		return "not reported"
	}
	return strconv.FormatInt(*v, 10)
}

// formatSnapshotCap renders pct_of_network_cap from a snapshot. A stored 0 predates cap
// recording (or was not built from a fixture), so it says "not recorded" instead of "0.00%".
func formatSnapshotCap(pct float64) string {
	if pct == 0 {
		return "not recorded"
	}
	return fmt.Sprintf("%.2f%%", pct)
}

// sortShowFunctions sorts funcs in place: by name ascending, or by a metric with the highest
// values first. Functions without the metric sort last.
func sortShowFunctions(funcs []FunctionCost, key string) {
	metric := func(fn FunctionCost) (float64, bool) {
		switch key {
		case "cpu_instructions":
			return float64(fn.CPUInstructions), true
		case "memory_bytes":
			if fn.MemoryBytes == nil {
				return 0, false
			}
			return float64(*fn.MemoryBytes), true
		case "read_bytes":
			return float64(fn.ReadBytes), true
		case "write_bytes":
			return float64(fn.WriteBytes), true
		case "read_entries":
			if fn.ReadEntries == nil {
				return 0, false
			}
			return float64(*fn.ReadEntries), true
		case "write_entries":
			if fn.WriteEntries == nil {
				return 0, false
			}
			return float64(*fn.WriteEntries), true
		case "pct_of_network_cap":
			return fn.PctOfNetworkCap, true
		}
		return 0, false
	}
	sort.SliceStable(funcs, func(i, j int) bool {
		if key == "name" {
			return funcs[i].Name < funcs[j].Name
		}
		a, aok := metric(funcs[i])
		b, bok := metric(funcs[j])
		if aok != bok {
			return aok
		}
		if a != b {
			return a > b
		}
		return funcs[i].Name < funcs[j].Name
	})
}

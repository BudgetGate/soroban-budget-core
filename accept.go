package main

import (
	"flag"
	"errors"
	"fmt"
	"io"
	"strconv"
)

// acceptOptions holds options for the accept subcommand.
type acceptOptions struct {
	baseline, newPath, output *string
	only                      *stringList
}

// newAcceptFlagSet defines flags for the accept subcommand.
func newAcceptFlagSet() (*flag.FlagSet, *acceptOptions) {
	fs := flag.NewFlagSet("budget-core accept", flag.ContinueOnError)
	o := &acceptOptions{}
	o.baseline = fs.String("baseline", "", "Path to baseline snapshot JSON (required).")
	o.newPath = fs.String("new", "", "Path to new snapshot JSON (required).")
	o.output = fs.String("output", "", "Path to write the updated baseline snapshot (required).")
	o.only = &stringList{}
	fs.Var(o.only, "only", "Name of a function to accept from the new snapshot (repeatable).")
	return fs, o
}

// runAccept handles the budget-core accept subcommand logic.
func runAccept(args []string, stdout, stderr io.Writer) int {
	fs, o := newAcceptFlagSet()
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			writeAcceptHelp(stdout, fs)
			return exitOK
		}
		fmt.Fprintln(stderr, parseErrorMessage(fs, err))
		fmt.Fprintln(stderr, acceptUsage)
		return exitError
	}

	var problems []string
	if *o.baseline == "" {
		problems = append(problems, "--baseline is required.")
	}
	if *o.newPath == "" {
		problems = append(problems, "--new is required.")
	}
	if *o.output == "" {
		problems = append(problems, "--output is required.")
	}
	if len(*o.only) == 0 {
		problems = append(problems, "At least one --only function name must be specified.")
	}
	if len(problems) > 0 {
		for _, p := range problems {
			fmt.Fprintln(stderr, p)
		}
		fmt.Fprintln(stderr, acceptUsage)
		return exitError
	}

	base, code := readSnapshot("baseline", *o.baseline, io.Discard, stderr)
	if code != exitOK {
		return code
	}

	newSnap, code := readSnapshot("new snapshot", *o.newPath, io.Discard, stderr)
	if code != exitOK {
		return code
	}

	// Both snapshots must be from the same network and a supported schema version.
	if base.Network != newSnap.Network {
		fmt.Fprintf(stderr, "Error: network mismatch: baseline has %q, new snapshot has %q.\n", base.Network, newSnap.Network)
		return exitError
	}
	if base.SchemaVersion != newSnap.SchemaVersion {
		fmt.Fprintf(stderr, "Error: schema version mismatch: baseline has %q, new snapshot has %q.\n", base.SchemaVersion, newSnap.SchemaVersion)
		return exitError
	}

	newMap := make(map[string]FunctionCost)
	for _, fn := range newSnap.Functions {
		newMap[fn.Name] = fn
	}

	baseMap := make(map[string]FunctionCost)
	for _, fn := range base.Functions {
		baseMap[fn.Name] = fn
	}

	var acceptedFuncs []FunctionCost
	// Track which names have been processed to maintain baseline function order or add new ones correctly.
	processed := make(map[string]bool)

	for _, name := range *o.only {
		newFn, found := newMap[name]
		if !found {
			fmt.Fprintf(stderr, "Error: unknown function %s in new snapshot.\n", strconv.Quote(name))
			var candidates []string
			for k := range newMap {
				candidates = append(candidates, k)
			}
			if closeNames := closeMatches(name, candidates); len(closeNames) > 0 {
				fmt.Fprintf(stderr, "Did you mean %s?\n", quotedList(closeNames))
			}
			return exitError
		}

		oldFn, oldFound := baseMap[name]
		if oldFound {
			fmt.Fprintf(stderr, "Accepted %s (CPU: %d -> %d, Read Bytes: %d -> %d, Write Bytes: %d -> %d)\n",
				name, oldFn.CPUInstructions, newFn.CPUInstructions,
				oldFn.ReadBytes, newFn.ReadBytes,
				oldFn.WriteBytes, newFn.WriteBytes)
		} else {
			fmt.Fprintf(stderr, "Accepted new function %s (CPU: %d, Read Bytes: %d, Write Bytes: %d)\n",
				name, newFn.CPUInstructions, newFn.ReadBytes, newFn.WriteBytes)
		}

		processed[name] = true
	}

	// Reconstruct baseline functions: replace accepted ones, keep others as they were.
	for _, fn := range base.Functions {
		if processed[fn.Name] {
			acceptedFuncs = append(acceptedFuncs, newMap[fn.Name])
		} else {
			acceptedFuncs = append(acceptedFuncs, fn)
		}
	}
	// Add any requested --only functions that weren't in the original baseline at all
	for _, name := range *o.only {
		foundInBase := false
		for _, fn := range base.Functions {
			if fn.Name == name {
				foundInBase = true
				break
			}
		}
		if !foundInBase {
			acceptedFuncs = append(acceptedFuncs, newMap[name])
		}
	}

	// Explanation for commit_sha and generated_at: since the result mixes two measurements,
	// commit_sha and generated_at are taken from the new snapshot (or updated to reflect the latest accepted state),
	// or kept appropriately. Per requirements, mixing two measurements updates generated_at to now (or new snapshot's generated_at)
	// and commit_sha to new snapshot's commit_sha if present.
	base.Functions = acceptedFuncs
	base.GeneratedAt = newSnap.GeneratedAt
	if newSnap.CommitSHA != "" {
		base.CommitSHA = newSnap.CommitSHA
	}

	if err := writeSnapshot(*o.output, base); err != nil {
		fmt.Fprintf(stderr, "Error writing output snapshot: %v\n", err)
		return exitError
	}

	return exitOK
}

const acceptUsage = "Usage: budget-core accept --baseline <file> --new <file> --only <func> --output <file>"

func writeAcceptHelp(w io.Writer, fs *flag.FlagSet) {
	fmt.Fprintln(w, "budget-core accept: accept a regression for chosen functions only.")
	fmt.Fprintln(w, acceptUsage)
}

func closeMatches(target string, candidates []string) []string {
	var best []string
	minDist := 3
	for _, c := range candidates {
		d := editDistance(target, c)
		if d < minDist {
			minDist = d
			best = []string{c}
		} else if d == minDist {
			best = append(best, c)
		}
	}
	return best
}

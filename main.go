package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stellar/go-stellar-sdk/network"
)

// Exit codes. A regression must be distinguishable from a run that could not compare at all.
const (
	exitOK         = 0
	exitRegression = 1
	exitError      = 2 // usage or runtime error
)

const (
	defaultRPCURL = "https://soroban-testnet.stellar.org"
	rpcURLEnv     = "SOROBAN_RPC_URL"
)

// version is the release this binary was built from. The release workflow sets it at link time
// (-ldflags "-X main.version=<tag>", or "dev" for a build that is not a tag). It is empty in every
// other build, and then currentVersion works it out from the build information Go records (see
// version.go). It is written once, before main starts, and only read afterwards, so it is not
// mutable state at run time.
var version = ""

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// envOrDefault returns the value of the environment variable key, or fallback when it is unset or empty.
func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// options holds the value of every flag of one run.
type options struct {
	baseline, newPath, fixture, rpcURL, outputJSON, commitSHA, explorerURL *string
	maxDeltaPct, capWarningPct                                             *float64
	failOnCapWarning, showVersion, verbose, execute                        *bool
	failOnRemoved, fullTable                                               *bool
	executeTimeout                                                         *time.Duration
	inclusionFee, maxTotalFee                                              *int64
	executeOnly, allowRemoved                                              *stringList
	userAgentSuffix                                                        *string
	maxIncrease                                                            map[string]*int64
}

// newFlagSet defines every flag. The usage text of each flag is what --help prints (see help.go).
func newFlagSet() (*flag.FlagSet, *options) {
	fs := flag.NewFlagSet("budget-core", flag.ContinueOnError)
	o := &options{}
	o.baseline = fs.String("baseline", "", "Path to baseline snapshot JSON (required).")
	o.newPath = fs.String("new", "", "Path to new snapshot JSON. Not needed with --fixture.")
	o.fixture = fs.String("fixture", "", "Path to fixture JSON with the calls to simulate. Wins over --new.")
	// The default is resolved after parsing, not set here: flag prints a default in -h, and a URL
	// from SOROBAN_RPC_URL may carry an API token.
	o.rpcURL = fs.String("rpc-url", "", "Soroban RPC URL (default: $"+rpcURLEnv+" if set, else "+defaultRPCURL+").")
	o.outputJSON = fs.String("output-json", "", "Write the new snapshot to this file.")
	o.commitSHA = fs.String("commit-sha", "", "Commit of the contract code being measured, recorded in the snapshot (fixture runs).")
	o.maxDeltaPct = fs.Float64("max-delta-pct", 10.0, "Regression when a metric rises by more than this percentage.")
	o.capWarningPct = fs.Float64("cap-warning-pct", 80.0, "Warn when a metric exceeds this percentage of its network cap. At 0, a --new run needs no network.")
	o.failOnCapWarning = fs.Bool("fail-on-cap-warning", false, "Exit 1 when any metric has a cap warning. Needs --cap-warning-pct above 0.")
	o.showVersion = fs.Bool("version", false, "Print the version and exit.")
	o.verbose = fs.Bool("verbose", false, "With --version: also print the Go version, platform and commit, for bug reports.")
	o.execute = fs.Bool("execute", false, "After measuring, submit each fixture call signed with $"+secretKeyEnv+" and exit 1 if one fails. Changes ledger state; refuses the public network.")
	o.executeTimeout = fs.Duration("execute-timeout", defaultExecuteTimeout, "With --execute: how long to wait for each call to be applied (default 90s, at most 5m). One call can take up to twice this.")
	o.inclusionFee = fs.Int64("inclusion-fee", minInclusionFee, "With --execute: fee in stroops paid on top of each call's resource fee (at least 100, the network minimum).")
	o.maxTotalFee = fs.Int64("max-total-fee", 0, "With --execute: stop before a call that could take the run's fees above this many stroops (0 disables).")
	o.fullTable = fs.Bool("full-table", false, "Show every row in one table instead of folding unchanged rows into a details block, for places that do not render HTML.")
	o.failOnRemoved = fs.Bool("fail-on-removed", false, "Exit 1 when a baseline function is missing from the new snapshot.")
	o.allowRemoved = &stringList{}
	fs.Var(o.allowRemoved, "allow-removed", "With --fail-on-removed: accept the removal of this function (repeat the flag for several).")
	o.userAgentSuffix = fs.String("user-agent-suffix", "", "Add a short token (letters, digits, '.', '_', '-') to the User-Agent so an organisation can recognise its own traffic.")
	o.executeOnly = &stringList{}
	fs.Var(o.executeOnly, "execute-only", "With --execute: submit only the fixture call with this name (repeat the flag for several); the others are measured and shown as NOT RUN.")
	o.explorerURL = fs.String("explorer-url", "", "With --execute: https address that a transaction hash is appended to, for the links in the report. Replaces the built-in explorer.")
	o.maxIncrease = map[string]*int64{
		"CPUInstructions": fs.Int64("max-cpu-increase", 0, "Regression when CPU instructions rise by more than this."),
		"ReadBytes":       fs.Int64("max-read-bytes-increase", 0, "Regression when read bytes rise by more than this."),
		"WriteBytes":      fs.Int64("max-write-bytes-increase", 0, "Regression when write bytes rise by more than this."),
		"ReadEntries":     fs.Int64("max-read-entries-increase", 0, "Regression when read entries rise by more than this."),
		"WriteEntries":    fs.Int64("max-write-entries-increase", 0, "Regression when write entries rise by more than this."),
	}
	return fs, o
}

// run executes the CLI and returns its exit code. stdout carries only the Markdown report, so
// callers can use it as-is; progress and error messages go to stderr. Help asked for with -h goes
// to stdout and exits 0; usage shown after an error goes to stderr and exits 2.
func run(args []string, stdout, stderr io.Writer) int {
	var server runServer
	code := runWith(args, stdout, stderr, &server)
	// The server's version matters most when a run fails, so it is also reported then.
	if code == exitError && server.Version.Line() != "" {
		fmt.Fprintln(stderr, server.Version.Line())
	}
	return code
}

// runServer carries what run learned about the RPC server, for the report footer and for errors.
type runServer struct {
	Version RPCVersion
}

func runWith(args []string, stdout, stderr io.Writer, server *runServer) int {
	fs, o := newFlagSet()
	// The flag package would print its own message and usage; both are written below instead.
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			writeHelp(stdout, fs)
			return exitOK
		}
		fmt.Fprintln(stderr, parseErrorMessage(fs, err))
		fmt.Fprintln(stderr, shortUsage)
		return exitError
	}
	baselinePath, newPath, fixturePath, rpcURL := o.baseline, o.newPath, o.fixture, o.rpcURL
	outputJSON, commitSHA := o.outputJSON, o.commitSHA
	maxDeltaPct, capWarningPct := o.maxDeltaPct, o.capWarningPct
	failOnCapWarning, showVersion, execute := o.failOnCapWarning, o.showVersion, o.execute
	failOnRemoved, fullTable := o.failOnRemoved, o.fullTable
	maxIncrease := o.maxIncrease
	inclusionFee, maxTotalFee, verbose, executeOnly := o.inclusionFee, o.maxTotalFee, o.verbose, *o.executeOnly
	allowRemoved := *o.allowRemoved
	userAgentSuffix := *o.userAgentSuffix
	if *rpcURL == "" {
		*rpcURL = envOrDefault(rpcURLEnv, defaultRPCURL)
	}
	if *verbose && !*showVersion {
		fmt.Fprintln(stderr, "--verbose only works with --version.")
		return exitError
	}
	if *showVersion {
		if *verbose {
			fmt.Fprint(stdout, verboseVersion())
		} else {
			fmt.Fprintf(stdout, "budget-core %s\n", currentVersion())
		}
		return exitOK
	}

	// Every problem with the options is collected and printed together, so fixing one does not
	// reveal the next.
	var problems []string
	thresholds := Thresholds{MaxDeltaPct: *maxDeltaPct, CapWarningPct: *capWarningPct, MaxIncrease: map[string]int64{}}
	// flag accepts NaN and Inf. Every comparison with NaN is false, so it would pass validation
	// and then silently never report a regression.
	for _, v := range []float64{*maxDeltaPct, *capWarningPct} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			problems = append(problems, "Thresholds must be finite numbers (use 0 to disable a check).")
			break
		}
	}
	negative := *maxDeltaPct < 0 || *capWarningPct < 0
	for metric, v := range maxIncrease {
		negative = negative || *v < 0
		thresholds.MaxIncrease[metric] = *v
	}
	if negative {
		problems = append(problems, "Thresholds must not be negative.")
	}
	feeFlags := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { feeFlags[f.Name] = true })
	if !*execute && (feeFlags["inclusion-fee"] || feeFlags["max-total-fee"]) {
		problems = append(problems, "--inclusion-fee and --max-total-fee only apply with --execute.")
	}
	if *inclusionFee < minInclusionFee || *inclusionFee > maxTxFee {
		problems = append(problems, fmt.Sprintf("--inclusion-fee must be between %d (the network minimum) and %d stroops.", int64(minInclusionFee), int64(maxTxFee)))
	}
	if *maxTotalFee < 0 {
		problems = append(problems, "--max-total-fee must not be negative.")
	}
	if *failOnCapWarning && *capWarningPct == 0 {
		problems = append(problems, "--fail-on-cap-warning needs --cap-warning-pct above 0.")
	}
	if len(allowRemoved) > 0 && !*failOnRemoved {
		problems = append(problems, "--allow-removed needs --fail-on-removed.")
	}
	for _, name := range allowRemoved {
		if strings.TrimSpace(name) == "" {
			problems = append(problems, "--allow-removed needs a function name.")
			break
		}
	}
	if userAgentSuffix != "" {
		if err := validateUserAgentSuffix(userAgentSuffix); err != nil {
			problems = append(problems, err.Error()+".")
		}
	}
	if *baselinePath == "" {
		problems = append(problems, "--baseline is required.")
	}
	if *fixturePath == "" && *newPath == "" {
		problems = append(problems, "Must provide either --new or --fixture.")
	}
	if *execute && *fixturePath == "" {
		problems = append(problems, "--execute needs --fixture.")
	}
	if !*execute {
		var orphans []string
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "execute-timeout" || f.Name == "explorer-url" {
				orphans = append(orphans, "--"+f.Name)
			}
		})
		if len(orphans) > 0 {
			problems = append(problems, strings.Join(orphans, " and ")+" only work with --execute.")
		}
	} else {
		if *o.executeTimeout <= 0 || *o.executeTimeout > executeTimeBound {
			problems = append(problems, fmt.Sprintf("--execute-timeout must be above 0 and at most %s, how long a submitted transaction stays valid: after that it can never be applied, so waiting longer cannot help.", executeTimeBound))
		}
		if *o.explorerURL != "" {
			if _, err := parseExplorerURL(*o.explorerURL); err != nil {
				problems = append(problems, err.Error()+".")
			}
		}
	}
	if len(problems) == 1 {
		fmt.Fprintln(stderr, problems[0])
	} else if len(problems) > 1 {
		fmt.Fprintln(stderr, "These options cannot be used as given:")
		for _, p := range problems {
			fmt.Fprintln(stderr, "  - "+p)
		}
	}
	if len(problems) > 0 {
		fmt.Fprintln(stderr, shortUsage)
		return exitError
	}

	var executor *Executor
	if len(executeOnly) > 0 && !*execute {
		fmt.Fprintln(stderr, "--execute-only needs --execute.")
		return exitError
	}
	if *execute {
		key, err := loadSecretKey(os.Getenv)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return exitError
		}
		executor = &Executor{RPCURL: *rpcURL, Key: key, PollInterval: time.Second, Timeout: *o.executeTimeout, InclusionFee: *inclusionFee,
			OnSubmit: func(name, hash string) { fmt.Fprintf(stderr, "Submitted %s: tx %s\n", name, hash) }}
		if *maxTotalFee > 0 {
			executor.Budget = &feeBudget{Limit: *maxTotalFee}
		}
	}

	ctx := withUserAgentSuffix(context.Background(), userAgentSuffix)

	baseline, code := readSnapshot("baseline", *baselinePath, stderr)
	if code != exitOK {
		return code
	}
	var reportNotes []string
	// A baseline written before names had to be unique may repeat one. Comparing against either
	// entry would be a guess, so those functions get no baseline and show as new; the next
	// baseline saved from this run no longer has the duplicate.
	if dups := duplicateNames(baseline.Functions, functionName); len(dups) > 0 {
		fmt.Fprintf(stderr, "Warning: the baseline has more than one function named %s; comparing them as new functions.\n", quotedList(dups))
		reportNotes = append(reportNotes, fmt.Sprintf("The baseline had more than one function named %s; those functions are compared as new.", escapeCell(quotedList(dups))))
		baseline.Functions = withoutNames(baseline.Functions, dups)
	}

	// Caps are read live so they match the network and its current protocol version; there is no
	// built-in fallback. A fixture run needs the network anyway. A --new run skips the lookup when
	// cap warnings are off, so it can work offline; % of Cap then shows n/a.
	var caps NetworkCaps
	if *fixturePath != "" || *capWarningPct > 0 {
		fmt.Fprintf(stderr, "Reading network caps from %s...\n", redactURL(*rpcURL))
		// Best effort, with its own short time limit: it never fails or slows the run.
		if v, ok := FetchRPCVersion(ctx, *rpcURL); ok {
			server.Version = v
		}
		var err error
		caps, err = FetchNetworkCaps(ctx, *rpcURL)
		if err != nil {
			fmt.Fprintf(stderr, "Error reading network caps from %s: %v\n", redactURL(*rpcURL), err)
			return exitError
		}
		thresholds.NetworkCaps = caps.Limits
	}

	var newSnapshot *Snapshot
	var execResults []ExecResult

	if *fixturePath != "" {
		fmt.Fprintf(stderr, "Simulating transactions from fixture via %s...\n", redactURL(*rpcURL))

		fixtureFile, err := os.Open(*fixturePath)
		if err != nil {
			fmt.Fprintf(stderr, "Error opening fixture: %v\n", err)
			return exitError
		}
		defer fixtureFile.Close()

		var fixtures []FixtureEntry
		if err := json.NewDecoder(fixtureFile).Decode(&fixtures); err != nil {
			fmt.Fprintf(stderr, "Error decoding fixture JSON: %v\n", err)
			return exitError
		}
		if dups := duplicateNames(fixtures, func(f FixtureEntry) string { return f.Name }); len(dups) > 0 {
			fmt.Fprintf(stderr, "Fixture has more than one entry named %s; each name must be unique, since the baseline is matched by name.\n", quotedList(dups))
			return exitError
		}

		// Checked before anything is measured or submitted: a typo must not run the wrong calls. An
		// "execute" value is checked even without --execute, but only --execute makes use of it.
		skips, err := executionSkips(fixtures, executeOnly)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return exitError
		}

		if executor != nil {
			if caps.Passphrase == network.PublicNetworkPassphrase {
				fmt.Fprintln(stderr, "--execute does not run on the public network: it submits every fixture call and changes ledger state.")
				return exitError
			}
			executor.Passphrase = caps.Passphrase
		}

		var funcs []FunctionCost
		for _, f := range fixtures {
			res, simResp, err := MeasureResources(ctx, *rpcURL, f.XDR)
			if err != nil {
				fmt.Fprintf(stderr, "Failed to measure resources for %s: %v\n", f.Name, err)
				return exitError
			}

			// Memory is only available from the legacy cost field; record it as unknown otherwise.
			var memBytes *int64
			if simResp.Result.Cost != nil {
				memBytes, err = parseOptionalInt(simResp.Result.Cost.MemoryBytes)
				if err != nil {
					fmt.Fprintf(stderr, "Invalid memBytes for %s: %v\n", f.Name, err)
					return exitError
				}
			}

			fc := FunctionCost{
				Name:            f.Name,
				FixtureID:       f.FixtureID,
				CPUInstructions: res.CPUInstructions,
				MemoryBytes:     memBytes,
				ReadBytes:       res.ReadBytes,
				WriteBytes:      res.WriteBytes,
				ReadEntries:     &res.ReadEntries,
				WriteEntries:    &res.WriteEntries,
			}
			fc.PctOfNetworkCap = pctOfNetworkCap(fc, caps.Limits)
			funcs = append(funcs, fc)
		}

		// A fixture run always reads the network caps, so the network is known here.
		newSnapshot = &Snapshot{
			SchemaVersion: CurrentSchemaVersion,
			Network:       networkName(caps.Passphrase),
			GeneratedAt:   time.Now().UTC().Format(time.RFC3339),
			CommitSHA:     *commitSHA,
			Functions:     funcs,
		}

		// Every call is measured before any runs, so execution never changes the measured state.
		if executor != nil {
			// Ctrl-C stops the wait; the hashes of what was already submitted are printed below.
			execCtx, stop := signal.NotifyContext(ctx, os.Interrupt)
			defer stop()
			for _, f := range fixtures {
				if reason, skip := skips[f.Name]; skip {
					execResults = append(execResults, ExecResult{Name: f.Name, NotRun: reason})
					continue
				}
				fmt.Fprintf(stderr, "Executing %s...\n", f.Name)
				res, err := executor.Execute(execCtx, f)
				if err != nil {
					fmt.Fprintf(stderr, "Failed to execute %s: %v\n", f.Name, err)
					reportSubmitted(stderr, append(execResults, res))
					return exitError
				}
				execResults = append(execResults, res)
			}
			if !slices.ContainsFunc(execResults, func(r ExecResult) bool { return r.TxHash != "" }) {
				fmt.Fprintln(stderr, "Warning: nothing was executed: no call was submitted (see NOT RUN in the table).")
			}
		}
	} else {
		newSnapshot, code = readSnapshot("new snapshot", *newPath, stderr)
		if code != exitOK {
			return code
		}
		if dups := duplicateNames(newSnapshot.Functions, functionName); len(dups) > 0 {
			fmt.Fprintf(stderr, "New snapshot has more than one function named %s; each name must be unique, since the baseline is matched by name.\n", quotedList(dups))
			return exitError
		}
	}

	header := FormatReportHeader(baseline, newSnapshot, caps.ProtocolVersion)

	// Costs measured on another network are not comparable. Like a repeated name, this compares
	// every function as new instead of failing, so a caller that saves this run's snapshot as the
	// next baseline (the Action on the default branch) recovers on its own.
	networkNote := ""
	baselineCleared := false
	if base, cur := snapshotNetwork(baseline), snapshotNetwork(newSnapshot); base != "" && cur != "" && base != cur {
		fmt.Fprintf(stderr, "Warning: the baseline was measured on %s and the new snapshot on %s; comparing every function as new.\n", strconv.Quote(base), strconv.Quote(cur))
		networkNote = fmt.Sprintf("\nThe baseline was measured on %s, not %s, so every function is compared as new.\n", escapeCell(base), escapeCell(cur))
		baseline.Functions = nil
		baselineCleared = true
	}

	results := CompareSnapshots(baseline, newSnapshot, thresholds)

	// Mark removals that --allow-removed accepts and, when --fail-on-removed is set, those that
	// fail the run. The report uses these to tell the two apart.
	allowed := map[string]bool{}
	for _, name := range allowRemoved {
		allowed[name] = true
	}
	var removedNames []string
	for i := range results {
		if !results[i].Removed {
			continue
		}
		removedNames = append(removedNames, results[i].FunctionName)
		switch {
		case allowed[results[i].FunctionName]:
			results[i].RemovalAllowed = true
		case *failOnRemoved:
			results[i].RemovalFailed = true
		}
	}
	for _, name := range allowRemoved {
		if !slices.Contains(removedNames, name) {
			fmt.Fprintf(stderr, "Warning: --allow-removed names %s, which was not removed.\n", strconv.Quote(name))
		}
	}

	// An empty new snapshot or one where nothing matches the baseline makes a green run look like
	// a real comparison. Say so on stderr and under the table.
	if len(newSnapshot.Functions) == 0 {
		msg := "Warning: the new snapshot has no functions; nothing was compared."
		fmt.Fprintln(stderr, msg)
		reportNotes = append(reportNotes, msg)
	} else if len(baseline.Functions) > 0 && !baselineCleared {
		matched := false
		for _, d := range results {
			if !d.Added && !d.Removed {
				matched = true
				break
			}
		}
		if !matched {
			msg := "Warning: no function in the new snapshot matches the baseline; nothing was compared."
			fmt.Fprintln(stderr, msg)
			reportNotes = append(reportNotes, msg)
		}
	}

	markdown := FormatDiffs(results)
	if *fullTable {
		markdown = FormatDiffsFull(results)
	}
	fmt.Fprint(stdout, header)
	fmt.Fprint(stdout, "\n")
	fmt.Fprint(stdout, markdown)
	fmt.Fprint(stdout, networkNote)
	for _, note := range reportNotes {
		fmt.Fprintf(stdout, "\n%s\n", note)
	}
	if caps.Limits != nil {
		fmt.Fprintf(stdout, "\n%% of Cap uses the network's per-transaction limits at protocol %d, ledger %d.\n", caps.ProtocolVersion, caps.Ledger)
		if line := server.Version.Line(); line != "" {
			fmt.Fprintln(stdout, line)
		}
		if note := server.Version.ProtocolNote(caps.ProtocolVersion); note != "" {
			fmt.Fprintln(stdout, note)
		}
	}
	execFailed := false
	if executor != nil {
		if *fullTable {
			fmt.Fprint(stdout, FormatExecutionsFull(newSnapshot.Network, *o.explorerURL, execResults))
		} else {
			fmt.Fprint(stdout, FormatExecutions(newSnapshot.Network, *o.explorerURL, execResults))
		}
		for _, r := range execResults {
			execFailed = execFailed || r.Failed()
		}
	}

	// A snapshot that was asked for but not written fails the run, even after a regression: a
	// caller that saves it as the next baseline must not continue with a missing or stale file.
	// The report above still shows any regression.
	if *outputJSON != "" {
		if err := writeSnapshot(*outputJSON, newSnapshot); err != nil {
			fmt.Fprintf(stderr, "Error writing --output-json: %v\n", err)
			return exitError
		}
	}

	if execFailed {
		fmt.Fprintln(stderr, "Failing: a fixture call failed when executed.")
		return exitRegression
	}
	var failedRemovals []string
	for _, d := range results {
		if d.RemovalFailed {
			failedRemovals = append(failedRemovals, d.FunctionName)
		}
	}
	if len(failedRemovals) > 0 {
		fmt.Fprintf(stderr, "Failing: functions removed: %s and --fail-on-removed is set.\n", quotedList(failedRemovals))
	}
	capWarnings := 0
	regressed := false
	for _, d := range results {
		if d.Regression {
			regressed = true
		}
		if d.CapWarning {
			capWarnings++
		}
	}
	if *failOnCapWarning && capWarnings > 0 {
		fmt.Fprintf(stderr, "Failing: %d cap warning(s) and --fail-on-cap-warning is set.\n", capWarnings)
		return exitRegression
	}
	if regressed || len(failedRemovals) > 0 {
		return exitRegression
	}
	return exitOK
}

// reportSubmitted prints the full hash of every call that was submitted, so a run that stopped
// early (an error, or Ctrl-C) leaves the user a way to look each one up.
func reportSubmitted(stderr io.Writer, results []ExecResult) {
	header := false
	for _, r := range results {
		if r.TxHash == "" {
			continue
		}
		if !header {
			fmt.Fprintln(stderr, "Calls submitted before the run stopped (their transactions may still be applied):")
			header = true
		}
		fmt.Fprintf(stderr, "  %s: tx %s\n", r.Name, r.TxHash)
	}
}

// snapshotNetwork returns the network a snapshot was measured on, or "" when it is unknown.
// Snapshots written before core filled the metadata say "testnet" whatever the network was;
// they are the ones with an empty generated_at (SCHEMA.md).
func snapshotNetwork(s *Snapshot) string {
	if s.GeneratedAt == "" {
		return ""
	}
	return s.Network
}

// writeSnapshot writes s as indented JSON, ending with a newline, atomically (see writeFileAtomic).
func writeSnapshot(path string, s *Snapshot) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("encode snapshot: %w", err)
	}
	return writeFileAtomic(path, func(w io.Writer) error {
		_, err := w.Write(append(data, '\n'))
		return err
	})
}

// readSnapshot opens and parses a snapshot file. On failure it prints the error to stderr and
// returns exitError.
func readSnapshot(label, path string, stderr io.Writer) (*Snapshot, int) {
	f, err := os.Open(path)
	if err != nil {
		fmt.Fprintf(stderr, "Error opening %s: %v\n", label, err)
		return nil, exitError
	}
	defer f.Close()

	s, err := ParseSnapshot(f)
	if err != nil {
		fmt.Fprintf(stderr, "Error reading %s %s: %v\n", label, path, err)
		return nil, exitError
	}
	return s, exitOK
}

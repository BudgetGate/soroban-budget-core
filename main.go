package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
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
	asciiEnv      = "BUDGET_GATE_ASCII"
)

// maxInputBytes is the largest snapshot, fixture or standard input core reads.
const maxInputBytes = 16 << 20

// version is the release this binary was built from. The release workflow sets it at link time
// (-ldflags "-X main.version=<tag>", or "dev" for a build that is not a tag). It is empty in every
// other build, and then currentVersion works it out from the build information Go records (see
// version.go). It is written once, before main starts, and only read afterwards, so it is not
// mutable state at run time.
var version = ""

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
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
	baseline, newPath, fixture, rpcURL, outputJSON, outputReportJSON, commitSHA, explorerURL, expectNetwork     *string
	outputReportCSV, outputJUnit, outputReportHTML, layout                                                      *string
	fixtures                                                                                                    *stringList
	configPath, reference                                                                                       *string
	maxReferenceDeltaPct                                                                                        *float64
	thresholds                                                                                                  *string
	maxDeltaPct, warnDeltaPct, improvementPct, capWarningPct, staleBaselinePct                                  *float64
	failOnCapWarning, failOnWarning, failOnStaleBaseline, showVersion, verbose, quiet, execute, showCaps, ascii *bool
	totals, showLedgerShare                                                                                     *bool
	capsRPCURL                                                                                                  *string
	capWarnings                                                                                                 *capWarningList
	keepGoing, showResults, showStateChanges, failOnRemoved, fullTable, showFootprint, dryRun, showEntryTypes   *bool
	showWasmSize, failOnWasmSize                                                                                *bool
	executeTimeout, maxDuration, rpcTimeout                                                                     *time.Duration
	inclusionFee, maxTotalFee                                                                                   *int64
	executeOnly, allowRemoved, only, skip                                                                       *stringList
	userAgentSuffix                                                                                             *string
	simConcurrency, rpcRetries, top                                                                             *int
	sortOrder                                                                                                   *string
	maxIncrease, minIncrease, warnIncrease, minDecrease, ceilings                                               map[string]*int64
	explain                                                                                                     *bool
	ttlWarningLedgers                                                                                           *int64
	fallbackRPCURLs                                                                                             *stringList
	rpcRPS                                                                                                      *float64
	format, templatePath, budgetPath, setupPath                                                                 *string
}

// defaultConfigFile is read from the current directory when --config is not given.
const defaultConfigFile = ".budgetgate.json"

// capWarningList is the repeatable --cap-warning flag: Metric=percentage. A value of 0 turns the
// cap warning off for that metric. Unknown metric names are rejected and the valid ones listed.
type capWarningList struct {
	values map[string]float64
}

func (c *capWarningList) String() string {
	if len(c.values) == 0 {
		return ""
	}
	parts := make([]string, 0, len(c.values))
	for _, metric := range limitMetrics {
		if v, ok := c.values[metric]; ok {
			parts = append(parts, metric+"="+strconv.FormatFloat(v, 'f', -1, 64))
		}
	}
	return strings.Join(parts, ",")
}

func (c *capWarningList) Set(raw string) error {
	metric, pctText, ok := strings.Cut(raw, "=")
	metric = strings.TrimSpace(metric)
	if !ok {
		return fmt.Errorf("--cap-warning must be Metric=percentage, such as WriteEntries=50; valid metrics: %s", strings.Join(limitMetrics, ", "))
	}
	if !slices.Contains(limitMetrics, metric) {
		return fmt.Errorf("--cap-warning: unknown metric %q; valid metrics: %s", metric, strings.Join(limitMetrics, ", "))
	}
	pct, err := strconv.ParseFloat(strings.TrimSpace(pctText), 64)
	if err != nil {
		return fmt.Errorf("--cap-warning %s: percentage must be a number, got %q", metric, pctText)
	}
	if math.IsNaN(pct) || math.IsInf(pct, 0) {
		return fmt.Errorf("--cap-warning %s: percentage must be a finite number", metric)
	}
	if pct < 0 {
		return fmt.Errorf("--cap-warning %s: percentage must not be negative", metric)
	}
	if c.values == nil {
		c.values = make(map[string]float64)
	}
	c.values[metric] = pct
	return nil
}

// newFlagSet defines every flag. The usage text of each flag is what --help prints (see help.go).
func newFlagSet() (*flag.FlagSet, *options) {
	fs := flag.NewFlagSet("budget-core", flag.ContinueOnError)
	o := &options{}
	o.configPath = fs.String("config", "", "Path to a JSON config file whose keys are flag names. Without it, "+defaultConfigFile+" in the current directory is used when present.")
	o.baseline = fs.String("baseline", "", "Path to baseline snapshot JSON (optional: without it, every function is compared as new).")
	o.reference = fs.String("reference", "", "Path to an older snapshot: adds a section with the change since it, to catch slow growth.")
	o.newPath = fs.String("new", "", "Path to new snapshot JSON. Not needed with --fixture.")
	o.fixture = new(string)
	o.fixtures = &stringList{}
	fs.Var(o.fixtures, "fixture", "Path or glob pattern of a fixture JSON file with the calls to simulate. Repeat it to measure several files in one run; a glob's matches are read in sorted order. Give only one of --new or --fixture.")
	// The default is resolved after parsing, not set here: flag prints a default in -h, and a URL
	// from SOROBAN_RPC_URL may carry an API token.
	o.rpcURL = fs.String("rpc-url", "", "Soroban RPC URL (default: $"+rpcURLEnv+" if set, else "+defaultRPCURL+").")
	o.capsRPCURL = fs.String("caps-rpc-url", "", "Read the network limits from this second Soroban RPC URL while calls are simulated on --rpc-url. There is no fallback to the measuring network.")
	o.fallbackRPCURLs = &stringList{}
	fs.Var(o.fallbackRPCURLs, "fallback-rpc-url", "Extra Soroban RPC URL tried in order when the main one cannot be reached (repeatable); it must serve the same network.")
	o.rpcRPS = fs.Float64("rpc-rps", 0, "Limit RPC requests per second across every method; 0 means no limit. Fractions such as 0.5 work.")
	o.rpcTimeout = fs.Duration("rpc-timeout", defaultRPCTimeout, "Time limit for one RPC request, such as 30s or 2m.")
	o.rpcRetries = fs.Int("rpc-retries", 0, "Retry an RPC request this many times after a network error or HTTP 429/502/503/504. Read-only calls only; never sendTransaction.")
	o.sortOrder = fs.String("sort", sortFixture, "Order of functions in the report: fixture, severity or change.")
	o.top = fs.Int("top", 0, "Show only the first N functions in the report order (0 shows all). The exit code still uses every function.")
	o.maxDuration = fs.Duration("max-duration", 0, "Stop with exit code 2 when the whole run takes longer than this, such as 5m (default: no limit).")
	o.expectNetwork = fs.String("expect-network", "", "Exit 2 unless the RPC's network is this one (testnet, mainnet, futurenet, local or a passphrase).")
	o.outputJSON = fs.String("output-json", "", "Write the new snapshot to this file.")
	o.outputReportJSON = fs.String("output-report-json", "", "Write the diff report as JSON to this file.")
	o.outputReportCSV = fs.String("output-report-csv", "", "Write the diff report as CSV to this file.")
	o.outputJUnit = fs.String("output-junit", "", "Write the diff report as JUnit XML to this file.")
	o.outputReportHTML = fs.String("output-report-html", "", "Write a self-contained HTML diff report to this file.")
	o.layout = fs.String("layout", "full", "Report table layout: full or compact.")
	o.showResults = fs.Bool("show-results", false, "With --fixture: add a section with the value each call returned. Display only.")
	o.showStateChanges = fs.Bool("show-state-changes", false, "With --fixture: add a section with the ledger entries each call creates, updates and deletes, with their sizes.")
	o.showEntryTypes = fs.Bool("show-entry-types", false, "With --fixture: add a section with each call's footprint entries by type (persistent, temporary, instance, code, account, trustline, other). Display only.")
	o.totals = fs.Bool("totals", false, "Add one row per metric with the sum over functions present in both snapshots. Informational: never fails the run and shows no % of Cap.")
	o.showLedgerShare = fs.Bool("show-ledger-share", false, "Add a section showing each function's tightest per-ledger limit and the theoretical maximum number of such calls in one otherwise empty ledger. Informational.")
	o.keepGoing = fs.Bool("keep-going", false, "With --fixture: after a call that cannot be measured, measure the rest and list every failure. Still exits 2, and writes no --output-json.")
	o.commitSHA = fs.String("commit-sha", "", "Commit of the contract code being measured, recorded in the snapshot (fixture runs). auto: the working directory's Git commit, with -dirty when tracked files have uncommitted changes.")
	o.thresholds = fs.String("thresholds", "", "Path to per-function threshold overrides JSON (see SCHEMA.md).")
	o.maxDeltaPct = fs.Float64("max-delta-pct", 10.0, "Regression when a metric rises by more than this percentage.")
	o.maxReferenceDeltaPct = fs.Float64("max-reference-delta-pct", 0, "With --reference: exit 1 when a metric rose by more than this percentage since the reference. At 0, the section is informational.")
	o.warnDeltaPct = fs.Float64("warn-delta-pct", 0, "Warning when a metric rises by more than this percentage, below the regression limit. At 0, off.")
	o.improvementPct = fs.Float64("improvement-pct", 5.0, "Improved when a metric falls by at least this percentage. At 0, only the absolute decrease flags count.")
	o.capWarningPct = fs.Float64("cap-warning-pct", 80.0, "Warn when a metric exceeds this percentage of its network cap. At 0, a --new run needs no network.")
	o.capWarnings = &capWarningList{}
	fs.Var(o.capWarnings, "cap-warning", "Override --cap-warning-pct for one metric, as Metric=percentage (repeatable); 0 turns the warning off for that metric. Valid metrics: CPUInstructions, ReadBytes, WriteBytes, ReadEntries, WriteEntries.")
	o.failOnCapWarning = fs.Bool("fail-on-cap-warning", false, "Exit 1 when any metric has a cap warning. Needs --cap-warning-pct above 0.")
	o.failOnWarning = fs.Bool("fail-on-warning", false, "Exit 1 when any metric has a warning (not a cap warning; see --fail-on-cap-warning).")
	o.ascii = fs.Bool("ascii", false, "Print statuses as plain words without emoji, and align the report columns. Also enabled by $"+asciiEnv+"; the flag wins.")
	o.staleBaselinePct = fs.Float64("stale-baseline-pct", 0.0, "Suggest refreshing the baseline when a metric is below it by more than this percentage (0 disables).")
	o.failOnStaleBaseline = fs.Bool("fail-on-stale-baseline", false, "Exit 1 when any metric is below the baseline by more than --stale-baseline-pct. Needs --stale-baseline-pct above 0.")
	o.showVersion = fs.Bool("version", false, "Print the version and exit.")
	o.showCaps = fs.Bool("show-caps", false, "Print the network's protocol version, ledger and per-transaction limits, then exit. Works alone.")
	o.verbose = fs.Bool("verbose", false, "Print more detail on stderr: one line per RPC request (method, host, duration, ledger). With --version: also the Go version, platform and commit, for bug reports.")
	o.quiet = fs.Bool("quiet", false, "Leave out progress lines on stderr; warnings and errors are still printed. The report and exit code do not change.")
	o.execute = fs.Bool("execute", false, "After measuring, submit each fixture call signed with $"+secretKeyEnv+" and exit 1 if one fails. Changes ledger state; refuses the public network.")
	o.setupPath = fs.String("setup", "", "With --fixture: submit this fixture's calls in order (signed with $"+secretKeyEnv+", waiting for each) before measuring anything. Setup calls are excluded from the snapshot; changes ledger state and refuses the public network.")
	o.dryRun = fs.Bool("dry-run", false, "Check all inputs, including the key and fixture source accounts, print what would run, and exit without simulating or submitting.")
	o.showFootprint = fs.Bool("show-footprint", false, "With --fixture: after the report, list the ledger entries each measured call reads and writes.")
	o.showWasmSize = fs.Bool("show-wasm-size", false, "With --fixture: add an informational section with each distinct contract's live wasm size and share of the network's maximum contract size. Built-in asset contracts are listed as having no wasm.")
	fs.BoolVar(o.showWasmSize, "show-contract-size", false, "Alias for --show-wasm-size.")
	o.failOnWasmSize = fs.Bool("fail-on-wasm-size", false, "With --fixture: exit 1 when any contract's wasm size exceeds the live network maximum contract size. Implies --show-wasm-size.")
	o.executeTimeout = fs.Duration("execute-timeout", defaultExecuteTimeout, "With --execute: how long to wait for each call to be applied (default 90s, at most 5m). One call can take up to twice this.")
	o.inclusionFee = fs.Int64("inclusion-fee", minInclusionFee, "With --execute: fee in stroops paid on top of each call's resource fee (at least 100, the network minimum).")
	o.maxTotalFee = fs.Int64("max-total-fee", 0, "With --execute: stop before a call that could take the run's fees above this many stroops (0 disables).")
	o.fullTable = fs.Bool("full-table", false, "Show every row in one table instead of folding unchanged rows into a details block, for places that do not render HTML.")
	o.failOnRemoved = fs.Bool("fail-on-removed", false, "Exit 1 when a baseline function is missing from the new snapshot.")
	o.allowRemoved = &stringList{}
	fs.Var(o.allowRemoved, "allow-removed", "With --fail-on-removed: accept the removal of this function (repeat the flag for several).")
	o.userAgentSuffix = fs.String("user-agent-suffix", "", "Add a short token (letters, digits, '.', '_', '-') to the User-Agent so an organisation can recognise its own traffic.")
	o.ttlWarningLedgers = fs.Int64("ttl-warning-ledgers", defaultTTLWarningLedgers, "With --fixture: warn on stderr when a touched contract instance or wasm expires within this many ledgers (0 disables).")
	o.executeOnly = &stringList{}
	fs.Var(o.executeOnly, "execute-only", "With --execute: submit only the fixture call with this name (repeat the flag for several); the others are measured and shown as NOT RUN.")
	o.only = &stringList{}
	fs.Var(o.only, "only", "With --fixture: measure only calls whose name matches this pattern (repeat for several; * and ? are wildcards). Refused with --output-json.")
	o.skip = &stringList{}
	fs.Var(o.skip, "skip", "With --fixture: skip calls whose name matches this pattern (repeat for several; * and ? are wildcards).")
	o.explorerURL = fs.String("explorer-url", "", "With --execute: https address that a transaction hash is appended to, for the links in the report. Replaces the built-in explorer.")
	o.simConcurrency = fs.Int("sim-concurrency", 1, "Measure fixture entries concurrently, 1 to 8 (default 1).")
	o.format = fs.String("format", "markdown", "Report output format: markdown or text.")
	o.templatePath = fs.String("template", "", "Path to a Go text/template file for rendering the report.")
	o.budgetPath = fs.String("budget", "", "Path to a per-function absolute budget JSON file (see SCHEMA.md).")
	o.explain = fs.Bool("explain", false, "Add a short section after the table explaining only the metrics that regressed or had a cap warning: what each counts, what commonly raises it, and docs links.")
	o.maxIncrease = map[string]*int64{
		"CPUInstructions": fs.Int64("max-cpu-increase", 0, "Regression when CPU instructions rise by more than this."),
		"ReadBytes":       fs.Int64("max-read-bytes-increase", 0, "Regression when read bytes rise by more than this."),
		"WriteBytes":      fs.Int64("max-write-bytes-increase", 0, "Regression when write bytes rise by more than this."),
		"ReadEntries":     fs.Int64("max-read-entries-increase", 0, "Regression when read entries rise by more than this."),
		"WriteEntries":    fs.Int64("max-write-entries-increase", 0, "Regression when write entries rise by more than this."),
	}
	o.minIncrease = map[string]*int64{
		"CPUInstructions": fs.Int64("min-cpu-increase", 0, "A CPU rise at or below this is not a percentage regression (0 disables; absolute limits still apply)."),
		"ReadBytes":       fs.Int64("min-read-bytes-increase", 0, "A read-bytes rise at or below this is not a percentage regression (0 disables; absolute limits still apply)."),
		"WriteBytes":      fs.Int64("min-write-bytes-increase", 0, "A write-bytes rise at or below this is not a percentage regression (0 disables; absolute limits still apply)."),
		"ReadEntries":     fs.Int64("min-read-entries-increase", 0, "A read-entries rise at or below this is not a percentage regression (0 disables; absolute limits still apply)."),
		"WriteEntries":    fs.Int64("min-write-entries-increase", 0, "A write-entries rise at or below this is not a percentage regression (0 disables; absolute limits still apply)."),
	}
	o.warnIncrease = map[string]*int64{
		"CPUInstructions": fs.Int64("warn-cpu-increase", 0, "Warning when CPU instructions rise by more than this, below the regression limit."),
		"ReadBytes":       fs.Int64("warn-read-bytes-increase", 0, "Warning when read bytes rise by more than this, below the regression limit."),
		"WriteBytes":      fs.Int64("warn-write-bytes-increase", 0, "Warning when write bytes rise by more than this, below the regression limit."),
		"ReadEntries":     fs.Int64("warn-read-entries-increase", 0, "Warning when read entries rise by more than this, below the regression limit."),
		"WriteEntries":    fs.Int64("warn-write-entries-increase", 0, "Warning when write entries rise by more than this, below the regression limit."),
	}
	o.minDecrease = map[string]*int64{
		"CPUInstructions": fs.Int64("min-cpu-decrease", 0, "Improved when CPU instructions fall by at least this many."),
		"ReadBytes":       fs.Int64("min-read-bytes-decrease", 0, "Improved when read bytes fall by at least this many."),
		"WriteBytes":      fs.Int64("min-write-bytes-decrease", 0, "Improved when write bytes fall by at least this many."),
		"ReadEntries":     fs.Int64("min-read-entries-decrease", 0, "Improved when read entries fall by at least this many."),
		"WriteEntries":    fs.Int64("min-write-entries-decrease", 0, "Improved when write entries fall by at least this many."),
	}
	o.ceilings = map[string]*int64{
		"CPUInstructions": fs.Int64("ceiling-cpu", 0, "Regression when CPU instructions exceed this absolute ceiling (0 disables)."),
		"ReadBytes":       fs.Int64("ceiling-read-bytes", 0, "Regression when read bytes exceed this absolute ceiling (0 disables)."),
		"WriteBytes":      fs.Int64("ceiling-write-bytes", 0, "Regression when write bytes exceed this absolute ceiling (0 disables)."),
		"ReadEntries":     fs.Int64("ceiling-read-entries", 0, "Regression when read entries exceed this absolute ceiling (0 disables)."),
		"WriteEntries":    fs.Int64("ceiling-write-entries", 0, "Regression when write entries exceed this absolute ceiling (0 disables)."),
	}
	return fs, o
}

// run executes the CLI and returns its exit code. stdout carries only the Markdown report, so
// callers can use it as-is; progress and error messages go to stderr. Help asked for with -h goes
// to stdout and exits 0; usage shown after an error goes to stderr and exits 2.
func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	// Custom RPC headers are read first, so every command that calls an RPC sends them. The error
	// names the pair, never its value.
	headers, err := parseRPCHeaders(os.Getenv(rpcHeadersEnv))
	if err != nil {
		fmt.Fprintf(stderr, "%s.\n", upperFirst(err.Error()))
		return exitError
	}
	ctx = withRPCHeaders(ctx, headers)
	if len(args) > 0 {
		switch args[0] {
		case "accept":
			return runAccept(args[1:], stdin, stdout, stderr)
		case "validate":
			return runValidate(args[1:], stdout, stderr)
		case "merge":
			return runMerge(args[1:], stdin, stdout, stderr)
		case "history":
			return runHistory(args[1:], stdin, stdout, stderr)
		case "show":
			return runShow(args[1:], stdin, stdout, stderr)
		case "migrate":
			return runMigrate(args[1:], stdin, stdout, stderr)
		case "inspect":
			return runInspect(args[1:], stdin, stdout, stderr)
		case "doctor":
			return runDoctor(ctx, args[1:], stdin, stdout, stderr)
		case "scaffold":
			return runScaffold(ctx, args[1:], stdin, stdout, stderr)
		}
	}
	var server runServer
	code := runWith(ctx, args, stdin, stdout, stderr, &server)
	// The server's version matters most when a run fails, so it is also reported then.
	if code == exitError && server.Version.Line() != "" {
		fmt.Fprintln(stderr, server.Version.Line())
	}
	if code == exitError && ctx.Err() != nil {
		fmt.Fprintln(stderr, "Run interrupted (context cancelled).")
	}
	return code
}

// runServer carries what run learned about the RPC server, for the report footer and for errors.
type runServer struct {
	Version RPCVersion
}

// validateOptions checks the options against each other and returns the thresholds they set and
// every problem found, in the order they are printed. It reads only the options: nothing is
// printed and nothing is opened.
func validateOptions(fs *flag.FlagSet, o *options, fixtureArgs []string) (Thresholds, []string) {
	baselinePath, newPath, fixturePath, rpcURL, outputJSON := o.baseline, o.newPath, o.fixture, o.rpcURL, o.outputJSON
	maxDeltaPct, warnDeltaPct, improvementPct, capWarningPct, staleBaselinePct := o.maxDeltaPct, o.warnDeltaPct, o.improvementPct, o.capWarningPct, o.staleBaselinePct
	simConcurrency := o.simConcurrency
	failOnCapWarning, failOnStaleBaseline, execute, showCaps := o.failOnCapWarning, o.failOnStaleBaseline, o.execute, o.showCaps
	failOnRemoved, showFootprint := o.failOnRemoved, o.showFootprint
	maxIncrease, minIncrease, warnIncrease, minDecrease, ceilings := o.maxIncrease, o.minIncrease, o.warnIncrease, o.minDecrease, o.ceilings
	ttlWarningLedgers := *o.ttlWarningLedgers
	inclusionFee, maxTotalFee := o.inclusionFee, o.maxTotalFee
	rpcRPS := *o.rpcRPS
	fallbackRPCs := *o.fallbackRPCURLs
	rpcTimeout, rpcRetries, sortOrder, top := *o.rpcTimeout, *o.rpcRetries, *o.sortOrder, *o.top
	allowRemoved := *o.allowRemoved
	userAgentSuffix := *o.userAgentSuffix
	hasFilter := len(*o.only) > 0 || len(*o.skip) > 0

	var problems []string
	thresholds := Thresholds{
		MaxDeltaPct: *maxDeltaPct, WarnDeltaPct: *warnDeltaPct, ImprovementPct: *improvementPct,
		CapWarningPct: *capWarningPct, CapWarningByMetric: map[string]float64{}, MaxIncrease: map[string]int64{}, MinIncrease: map[string]int64{}, WarnIncrease: map[string]int64{}, MinDecrease: map[string]int64{}, Ceilings: map[string]int64{},
	}
	capWarnNegative := false
	for metric, v := range o.capWarnings.values {
		thresholds.CapWarningByMetric[metric] = v
		if math.IsNaN(v) || math.IsInf(v, 0) {
			problems = append(problems, "Thresholds must be finite numbers (use 0 to disable a check).")
		} else if v < 0 {
			capWarnNegative = true
		}
	}
	// flag accepts NaN and Inf. Every comparison with NaN is false, so it would pass validation
	// and then silently never report a regression.
	for _, v := range []float64{*maxDeltaPct, *warnDeltaPct, *improvementPct, *capWarningPct, *staleBaselinePct, *o.maxReferenceDeltaPct} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			problems = append(problems, "Thresholds must be finite numbers (use 0 to disable a check).")
			break
		}
	}
	negative := *maxDeltaPct < 0 || *warnDeltaPct < 0 || *improvementPct < 0 || *capWarningPct < 0 || *staleBaselinePct < 0 || *o.maxReferenceDeltaPct < 0 || ttlWarningLedgers < 0 || capWarnNegative
	for metric, v := range maxIncrease {
		negative = negative || *v < 0
		thresholds.MaxIncrease[metric] = *v
	}
	for metric, v := range minIncrease {
		negative = negative || *v < 0
		thresholds.MinIncrease[metric] = *v
	}
	for metric, v := range warnIncrease {
		negative = negative || *v < 0
		thresholds.WarnIncrease[metric] = *v
	}
	for metric, v := range minDecrease {
		negative = negative || *v < 0
		thresholds.MinDecrease[metric] = *v
	}
	for metric, v := range ceilings {
		negative = negative || *v < 0
		thresholds.Ceilings[metric] = *v
	}
	if negative {
		problems = append(problems, "Thresholds must not be negative.")
	}
	if *warnDeltaPct > 0 && *maxDeltaPct > 0 && *warnDeltaPct >= *maxDeltaPct {
		problems = append(problems, "--warn-delta-pct must be below --max-delta-pct; at or above it a warning can never show.")
	}
	metricFlagSuffixes := map[string]string{
		"CPUInstructions": "cpu", "ReadBytes": "read-bytes", "WriteBytes": "write-bytes",
		"ReadEntries": "read-entries", "WriteEntries": "write-entries",
	}
	for metric, suffix := range metricFlagSuffixes {
		if w, m := thresholds.WarnIncrease[metric], thresholds.MaxIncrease[metric]; w > 0 && m > 0 && w >= m {
			problems = append(problems, fmt.Sprintf("--warn-%s-increase must be below --max-%s-increase; at or above it a warning can never show.", suffix, suffix))
		}
		if f, m := thresholds.MinIncrease[metric], thresholds.MaxIncrease[metric]; f > 0 && m > 0 && f > m {
			problems = append(problems, fmt.Sprintf("--min-%s-increase must not exceed --max-%s-increase; a rise above the floor would already break the absolute limit.", suffix, suffix))
		}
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
	if rpcTimeout <= 0 {
		problems = append(problems, "--rpc-timeout must be above 0.")
	}
	if rpcRetries < 0 {
		problems = append(problems, "--rpc-retries must not be negative.")
	}
	if !validSortOrder(sortOrder) {
		problems = append(problems, "--sort must be fixture, severity or change.")
	}
	if *o.layout != "full" && *o.layout != "compact" {
		problems = append(problems, "--layout must be full or compact.")
	}
	if *o.layout == "compact" && (*o.format == "text" || *o.templatePath != "") {
		problems = append(problems, "--layout compact changes the Markdown report only; it cannot be used with --format text or --template.")
	}
	if top < 0 {
		problems = append(problems, "--top must not be negative.")
	}
	if *o.maxDuration < 0 {
		problems = append(problems, "--max-duration must not be negative.")
	}
	anyCapWarning := *capWarningPct > 0
	for _, v := range thresholds.CapWarningByMetric {
		if v > 0 {
			anyCapWarning = true
		}
	}
	if *failOnCapWarning && !anyCapWarning {
		problems = append(problems, "--fail-on-cap-warning needs --cap-warning-pct above 0.")
	}
	if *failOnStaleBaseline && *staleBaselinePct == 0 {
		problems = append(problems, "--fail-on-stale-baseline needs --stale-baseline-pct above 0.")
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
	if *fixturePath != "" && *newPath != "" {
		problems = append(problems, "Provide only one of --new or --fixture.")
	}
	if *o.setupPath != "" && *fixturePath == "" {
		problems = append(problems, "--setup requires --fixture.")
	}
	if *simConcurrency < 1 || *simConcurrency > 8 {
		problems = append(problems, "--sim-concurrency must be between 1 and 8.")
	}
	if math.IsNaN(rpcRPS) || math.IsInf(rpcRPS, 0) || rpcRPS < 0 {
		problems = append(problems, "--rpc-rps must be a finite number of 0 or more (0 means no limit).")
	}
	for _, fb := range fallbackRPCs {
		if u, err := url.Parse(fb); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			problems = append(problems, "--fallback-rpc-url must be an absolute http(s) URL.")
			break
		}
	}
	if *showCaps {
		if *baselinePath != "" || *newPath != "" || *fixturePath != "" {
			problems = append(problems, "--show-caps works alone; do not combine it with --baseline, --new or --fixture.")
		}
	} else {
		if *fixturePath == "" && *newPath == "" {
			problems = append(problems, "Must provide either --new or --fixture.")
		}
	}
	stdinUses := 0
	if *o.maxReferenceDeltaPct > 0 && *o.reference == "" {
		problems = append(problems, "--max-reference-delta-pct needs --reference.")
	}
	for _, p := range []*string{baselinePath, newPath, o.reference} {
		if *p == "-" {
			stdinUses++
		}
	}
	for _, a := range fixtureArgs {
		if a == "-" {
			stdinUses++
		}
	}
	if stdinUses > 1 {
		problems = append(problems, "Standard input can be used with - only once, since it can only be read once.")
	}
	if *fixturePath == "" {
		var orphans []string
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "keep-going" || f.Name == "show-results" || f.Name == "show-state-changes" || f.Name == "show-entry-types" {
				orphans = append(orphans, "--"+f.Name)
			}
		})
		if len(orphans) > 0 {
			problems = append(problems, strings.Join(orphans, " and ")+" only work with --fixture.")
		}
	}
	if u, err := url.Parse(*rpcURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		problems = append(problems, "--rpc-url must be an absolute http(s) URL.")
	}
	if *o.capsRPCURL != "" {
		if u, err := url.Parse(*o.capsRPCURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			problems = append(problems, "--caps-rpc-url must be an absolute http(s) URL.")
		}
	}
	if *execute && *fixturePath == "" {
		problems = append(problems, "--execute needs --fixture.")
	}
	if hasFilter && *fixturePath == "" {
		problems = append(problems, "--only and --skip need --fixture.")
	}
	if hasFilter && *outputJSON != "" {
		problems = append(problems, "--output-json cannot be used with --only or --skip: the snapshot would leave out the skipped calls.")
	}
	if (*o.showWasmSize || *o.failOnWasmSize) && *fixturePath == "" {
		problems = append(problems, "--show-wasm-size and --fail-on-wasm-size require --fixture.")
	}
	if *showFootprint && *fixturePath == "" {
		problems = append(problems, "--show-footprint needs --fixture.")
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
	if *o.format != "markdown" && *o.format != "text" {
		problems = append(problems, fmt.Sprintf("--format must be markdown or text, got %q.", *o.format))
	}
	return thresholds, problems
}

// parseArgs parses the command line and applies the config file, if one is used. done is true
// when the run ends here, after help or an error that has been printed, and code is its exit code.
func parseArgs(args []string, stdout, stderr io.Writer) (fs *flag.FlagSet, o *options, code int, done bool) {
	fs, o = newFlagSet()
	// The flag package would print its own message and usage; both are written below instead.
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			writeHelp(stdout, fs)
			return fs, o, exitOK, true
		}
		fmt.Fprintln(stderr, parseErrorMessage(fs, err))
		fmt.Fprintln(stderr, shortUsage)
		return fs, o, exitError, true
	}
	// A config file sets the flags that were not given; it is read before any value is used.
	if !*o.showVersion {
		configSrc, hasConfig, err := resolveConfigPath(fs, *o.configPath)
		if err != nil {
			fmt.Fprintf(stderr, "%s.\n", upperFirst(err.Error()))
			fmt.Fprintln(stderr, shortUsage)
			return fs, o, exitError, true
		}
		if hasConfig {
			if err := applyConfig(fs, configSrc, stderr); err != nil {
				fmt.Fprintf(stderr, "%s.\n", upperFirst(err.Error()))
				return fs, o, exitError, true
			}
		}
	}
	return fs, o, exitOK, false
}

func runWith(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, server *runServer) int {
	fs, o, parsedCode, done := parseArgs(args, stdout, stderr)
	if done {
		return parsedCode
	}
	// o.fixture names the fixture inputs for checks and messages; the files are read from o.fixtures.
	fixtureArgs := slices.DeleteFunc(slices.Clone(*o.fixtures), func(a string) bool { return a == "" })
	*o.fixture = strings.Join(fixtureArgs, ", ")
	baselinePath, newPath, fixturePath, rpcURL := o.baseline, o.newPath, o.fixture, o.rpcURL
	outputJSON, outputReportJSON, expectNetwork, thresholdsPath := o.outputJSON, o.outputReportJSON, o.expectNetwork, o.thresholds
	capWarningPct, staleBaselinePct := o.capWarningPct, o.staleBaselinePct
	failOnCapWarning, failOnWarning, failOnStaleBaseline, showVersion, execute, showCaps := o.failOnCapWarning, o.failOnWarning, o.failOnStaleBaseline, o.showVersion, o.execute, o.showCaps
	failOnRemoved := o.failOnRemoved
	// --ascii wins over BUDGET_GATE_ASCII; the flag is checked with Visit so an explicit
	// --ascii=false turns the environment setting off.
	asciiFlagSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "ascii" {
			asciiFlagSet = true
		}
	})
	ascii := *o.ascii
	if !asciiFlagSet {
		ascii = envEnabled(os.Getenv(asciiEnv))
	}
	if ascii {
		stdout = asciiWriter{stdout}
		stderr = asciiWriter{stderr}
	}
	inclusionFee, maxTotalFee, verbose, executeOnly := o.inclusionFee, o.maxTotalFee, o.verbose, *o.executeOnly
	rpcRPS := *o.rpcRPS
	fallbackRPCs := append([]string(nil), (*o.fallbackRPCURLs)...)
	rpcTimeout, rpcRetries := *o.rpcTimeout, *o.rpcRetries
	allowRemoved := *o.allowRemoved
	userAgentSuffix := *o.userAgentSuffix
	only, skip := *o.only, *o.skip
	hasFilter := len(only) > 0 || len(skip) > 0
	if *rpcURL == "" {
		*rpcURL = envOrDefault(rpcURLEnv, defaultRPCURL)
	}
	if *verbose && *o.quiet {
		fmt.Fprintln(stderr, "Use only one of --quiet and --verbose.")
		return exitError
	}
	// Progress lines go here: stderr, or nowhere with --quiet. Warnings and errors always go to
	// stderr.
	progressOut := stderr
	if *o.quiet {
		progressOut = io.Discard
	}
	var verboseOut *progressWriter
	if *verbose && !*showVersion {
		verboseOut = &progressWriter{w: stderr}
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
	thresholds, problems := validateOptions(fs, o, fixtureArgs)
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

	// One HTTP client and one retry setting for the whole run, carried by ctx to every RPC call.
	// --commit-sha auto is resolved before any network call, so a folder without Git fails fast.
	if *o.commitSHA == commitSHAAuto {
		sha, err := gitCommit(ctx, ".")
		if err != nil {
			fmt.Fprintf(stderr, "Error: %v.\n", err)
			return exitError
		}
		*o.commitSHA = sha
	}
	ctx = withRPCConfig(ctx, rpcConfig{Client: &http.Client{Timeout: rpcTimeout}, Retries: rpcRetries, RetryBase: defaultRetryBase, RetryMax: defaultRetryMax, Stderr: stderr, Verbose: verboseOut})
	// Every RPC request of the run carries the --user-agent-suffix token, if one was given.
	ctx = withUserAgentSuffix(ctx, userAgentSuffix)
	if lim := newRateLimiter(rpcRPS); lim != nil {
		ctx = withRateLimiter(ctx, lim)
		fmt.Fprintf(progressOut, "Limiting RPC requests to %s per second.\n", strconv.FormatFloat(rpcRPS, 'f', -1, 64))
	}
	if *showCaps {
		return runShowCaps(ctx, *rpcURL, fallbackRPCs, stdout, stderr, progressOut)
	}
	if *thresholdsPath != "" {
		overrides, err := loadThresholdsFile(*thresholdsPath)
		if err != nil {
			fmt.Fprintf(stderr, "Error reading thresholds file: %v\n", err)
			return exitError
		}
		thresholds.Overrides = overrides
	}
	var budgetFile *BudgetFile
	if *o.budgetPath != "" {
		var err error
		budgetFile, err = loadBudgetFile(*o.budgetPath)
		if err != nil {
			fmt.Fprintf(stderr, "Error reading budget file: %v\n", err)
			return exitError
		}
	}
	// One context for every network call of the run: Ctrl-C (from main) and --max-duration cancel it.
	if *o.maxDuration > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *o.maxDuration)
		defer cancel()
	}
	// outOfTime reports a run that hit --max-duration, saying where it was, and whether it did.
	outOfTime := func(progress string) bool {
		if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return false
		}
		fmt.Fprintf(stderr, "The run took longer than --max-duration %s and was stopped: %s. No snapshot was written.\n", *o.maxDuration, progress)
		return true
	}

	var executor *Executor
	if len(executeOnly) > 0 && !*execute {
		fmt.Fprintln(stderr, "--execute-only needs --execute.")
		return exitError
	}
	if *execute || *o.setupPath != "" {
		key, err := loadSecretKey(os.Getenv)
		if err != nil {
			if !*execute && *o.setupPath != "" && strings.TrimSpace(os.Getenv(secretKeyEnv)) == "" {
				fmt.Fprintf(stderr, "--setup needs the secret key of the setup calls' source account in %s\n", secretKeyEnv)
			} else {
				fmt.Fprintln(stderr, err)
			}
			return exitError
		}
		authKeys, err := loadAuthKeys(os.Getenv)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return exitError
		}
		executor = &Executor{RPCURL: *rpcURL, Key: key, AuthKeys: authKeys, PollInterval: time.Second, Timeout: *o.executeTimeout, InclusionFee: *inclusionFee,
			OnSubmit: func(name, hash string) { fmt.Fprintf(progressOut, "Submitted %s: tx %s\n", name, hash) },
			OnWait: func(name, hash string) {
				fmt.Fprintf(progressOut, "Waiting for confirmation: %s (tx %s)\n", name, hash)
			}}
		if *maxTotalFee > 0 {
			executor.Budget = &feeBudget{Limit: *maxTotalFee}
		}
	}
	if *o.dryRun {
		return runDryRun(ctx, o, thresholds, executor, stdin, stdout, stderr)
	}

	var baseline *Snapshot
	var code int
	if *baselinePath == "" {
		fmt.Fprintln(progressOut, "No --baseline: comparing against an empty baseline.")
		baseline = &Snapshot{SchemaVersion: CurrentSchemaVersion}
	} else {
		baseline, code = readBaseline(ctx, *baselinePath, stdin, stderr)
		if code != exitOK {
			return code
		}
	}
	var reportNotes []string
	// A baseline written before names had to be unique may repeat one. Comparing against either
	// entry would be a guess, so those functions get no baseline and show as new; the next
	// baseline saved from this run no longer has the duplicate.
	if slices.ContainsFunc(baseline.Functions, func(fn FunctionCost) bool { return fn.Name == "" }) {
		fmt.Fprintln(stderr, "Warning: the baseline has a function with an empty name; ignoring it.")
		baseline.Functions = withoutNames(baseline.Functions, []string{""})
	}
	if dups := duplicateNames(baseline.Functions, functionName); len(dups) > 0 {
		fmt.Fprintf(stderr, "Warning: the baseline has more than one function named %s; comparing them as new functions.\n", quotedList(dups))
		reportNotes = append(reportNotes, fmt.Sprintf("The baseline had more than one function named %s; those functions are compared as new.", escapeCell(quotedList(dups))))
		baseline.Functions = withoutNames(baseline.Functions, dups)
	}
	var reference *Snapshot
	if *o.reference != "" {
		reference, code = readSnapshot("reference", *o.reference, stdin, stderr)
		if code != exitOK {
			return code
		}
		reference.Functions = withoutNames(reference.Functions, []string{""})
		if dups := duplicateNames(reference.Functions, functionName); len(dups) > 0 {
			fmt.Fprintf(stderr, "Warning: the reference has more than one function named %s; comparing them as new functions.\n", quotedList(dups))
			reference.Functions = withoutNames(reference.Functions, dups)
		}
	}

	// The fixture is read and checked completely before any network call, so a bad file fails
	// offline with exit 2 and nothing is spent on a simulation.
	var fixtures []FixtureEntry
	var setupFixtures []FixtureEntry
	var skips map[string]string
	totalFixtures := 0
	var fixtureFiles []string
	if *fixturePath != "" {
		var err error
		if fixtureFiles, err = expandFixtureArgs(fixtureArgs); err != nil {
			fmt.Fprintf(stderr, "%s.\n", upperFirst(err.Error()))
			return exitError
		}
		if fixtures, err = readFixtureFiles(fixtureFiles, stdin, stderr); err != nil {
			fmt.Fprintf(stderr, "%s.\n", upperFirst(err.Error()))
			return exitError
		}
		if err := validateFixtures(fixtures); err != nil {
			fmt.Fprintf(stderr, "%s.\n", upperFirst(err.Error()))
			return exitError
		}
		if err := validateFixtureFields(fixtures); err != nil {
			fmt.Fprintln(stderr, err)
			return exitError
		}
		if err := validateFixtureEntries(fixtures); err != nil {
			fmt.Fprintf(stderr, "%s.\n", upperFirst(err.Error()))
			return exitError
		}
		totalFixtures = len(fixtures)
		if hasFilter {
			var err error
			fixtures, err = filterFixtures(fixtures, only, skip)
			if err != nil {
				fmt.Fprintln(stderr, err)
				return exitError
			}
		}
		// Checked before anything is measured or submitted: a typo must not run the wrong calls. An
		// "execute" value is checked even without --execute, but only --execute makes use of it.
		skips, err = executionSkips(fixtures, executeOnly)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return exitError
		}
		if *o.setupPath != "" {
			setupFixtures, err = loadSetupFixture(*o.setupPath, stdin, stderr)
			if err != nil {
				fmt.Fprintf(stderr, "%s.\n", upperFirst(err.Error()))
				return exitError
			}
		}
	}

	// Caps are read live so they match the network and its current protocol version; there is no
	// built-in fallback. A fixture run needs the network anyway. A --new run skips the lookup when
	// cap warnings are off, so it can work offline; % of Cap then shows n/a.
	capsRPCURL := *o.capsRPCURL
	needsMeasuringCaps := *fixturePath != "" || *expectNetwork != ""
	needsSourceFromMain := capsRPCURL == "" && (*capWarningPct > 0 || *o.showLedgerShare)
	for _, v := range thresholds.CapWarningByMetric {
		if v > 0 {
			needsSourceFromMain = needsSourceFromMain || capsRPCURL == ""
		}
	}
	for _, ov := range thresholds.Overrides {
		if ov.CapWarningPct != nil && *ov.CapWarningPct > 0 {
			needsSourceFromMain = needsSourceFromMain || capsRPCURL == ""
		}
	}
	currentURL := *rpcURL
	remainingFallbacks := fallbackRPCs
	var caps NetworkCaps
	if needsMeasuringCaps || needsSourceFromMain {
		fmt.Fprintf(progressOut, "Reading network caps from %s...\n", redactURL(*rpcURL))
		var err error
		currentURL, caps, remainingFallbacks, err = chooseProvider(ctx, append([]string{*rpcURL}, fallbackRPCs...), stderr)
		// Best effort, with its own short time limit: it never fails or slows the run. It is read
		// from the chosen provider, or from --rpc-url when none answered, so a failed run names it.
		versionURL := currentURL
		if err != nil {
			versionURL = *rpcURL
		}
		if v, ok := FetchRPCVersion(ctx, versionURL); ok {
			server.Version = v
		}
		if err != nil {
			if outOfTime("no call was measured, reading the network caps was in progress") {
				return exitError
			}
			fmt.Fprintf(stderr, "Error reading network caps from %s: %v\n", redactURL(*rpcURL), err)
			return exitError
		}
	}
	reportCaps := caps
	capsFromOther := false
	if capsRPCURL != "" {
		fmt.Fprintf(progressOut, "Reading network caps from %s...\n", redactURL(capsRPCURL))
		_, secondary, _, err := chooseProvider(ctx, []string{capsRPCURL}, stderr)
		if err != nil {
			if outOfTime("no call was measured, reading the network caps was in progress") {
				return exitError
			}
			fmt.Fprintf(stderr, "Error reading network caps from %s: %v\n", redactURL(capsRPCURL), err)
			return exitError
		}
		reportCaps = secondary
		capsFromOther = true
	}
	if reportCaps.Limits != nil {
		thresholds.NetworkCaps = reportCaps.Limits
	}
	if *o.showLedgerShare {
		var missing string
		for _, metric := range ledgerLimitMetrics {
			if reportCaps.LedgerLimits[metric] <= 0 {
				missing = metric
				break
			}
		}
		if missing != "" {
			fmt.Fprintf(stderr, "Error: the network's config settings have no per-ledger limit for %s, so --show-ledger-share cannot be shown.\n", missing)
			return exitError
		}
	}
	if *expectNetwork != "" {
		want := strings.TrimSpace(*expectNetwork)
		got := networkName(caps.Passphrase)
		if !strings.EqualFold(want, got) && want != caps.Passphrase {
			fmt.Fprintf(stderr, "Error: --expect-network %s does not match the RPC's network %s.\n", strconv.Quote(want), strconv.Quote(got))
			return exitError
		}
	}

	var newSnapshot *Snapshot
	var execResults []ExecResult
	var calls []measuredCall
	var failures []callFailure
	var contractSizes []ContractSize

	if *fixturePath != "" {
		if *o.setupPath != "" {
			if code := runSetupFixture(ctx, caps, setupFixtures, executor, currentURL, stderr, progressOut); code != exitOK {
				return code
			}
		}
		fr := measureFixtureRun(ctx, o, caps, fixtures, skips, executor, currentURL, remainingFallbacks, outOfTime, stderr, progressOut)
		if fr.code != exitOK {
			return fr.code
		}
		newSnapshot, calls, failures, execResults, contractSizes = fr.newSnapshot, fr.calls, fr.failures, fr.execResults, fr.contractSizes
	} else {
		newSnapshot, code = readSnapshot("new snapshot", *newPath, stdin, stderr)
		if code != exitOK {
			return code
		}
		if slices.ContainsFunc(newSnapshot.Functions, func(fn FunctionCost) bool { return fn.Name == "" }) {
			fmt.Fprintln(stderr, "New snapshot has a function with an empty name; each function must be named.")
			return exitError
		}
		if dups := duplicateNames(newSnapshot.Functions, functionName); len(dups) > 0 {
			fmt.Fprintf(stderr, "New snapshot has more than one function named %s; each name must be unique, since the baseline is matched by name.\n", quotedList(dups))
			return exitError
		}
	}

	if len(thresholds.Overrides) > 0 {
		present := make(map[string]bool)
		for _, fn := range baseline.Functions {
			present[fn.Name] = true
		}
		for _, fn := range newSnapshot.Functions {
			present[fn.Name] = true
		}
		var unused []string
		for name := range thresholds.Overrides {
			if !present[name] {
				unused = append(unused, name)
			}
		}
		if len(unused) > 0 {
			slices.Sort(unused)
			fmt.Fprintf(stderr, "Warning: thresholds file has entries for functions not in either snapshot: %s.\n", quotedList(unused))
		}
	}

	header := FormatReportHeader(baseline, newSnapshot, reportCaps.ProtocolVersion)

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

	if hasFilter {
		baseline.Functions = filterFunctions(baseline.Functions, only, skip)
	}

	// The same name with another fixture_id may be another call (#60). Only a warning: the
	// comparison and the exit code stay the same. After a network change there is nothing to match.
	if changes := fixtureIDChanges(baseline, newSnapshot); len(changes) > 0 {
		for _, line := range fixtureIDWarnings(changes) {
			fmt.Fprintln(stderr, line)
		}
		reportNotes = append(reportNotes, fixtureIDNote(changes))
	}

	// The reference follows the baseline's rules: another network compares every function as new.
	var refResults []DiffResult
	refNote := ""
	if reference != nil {
		if ref, cur := snapshotNetwork(reference), snapshotNetwork(newSnapshot); ref != "" && cur != "" && ref != cur {
			fmt.Fprintf(stderr, "Warning: the reference was measured on %s and the new snapshot on %s; comparing every function as new.\n", strconv.Quote(ref), strconv.Quote(cur))
			refNote = fmt.Sprintf("\nThe reference was measured on %s, not %s, so every function is compared as new.\n", escapeCell(ref), escapeCell(cur))
			reference.Functions = nil
		}
		if hasFilter {
			reference.Functions = filterFunctions(reference.Functions, only, skip)
		}
		refResults = markFailedCalls(CompareSnapshots(reference, newSnapshot, Thresholds{MaxDeltaPct: *o.maxReferenceDeltaPct}), failures)
	}

	results := markFailedCalls(CompareSnapshots(baseline, newSnapshot, thresholds), failures)
	results = applyBudgets(results, budgetFile, newSnapshot, stderr)

	// With --output-json -, standard output carries the snapshot JSON, so the report goes to
	// standard error instead. Every other mode keeps the report on standard output.
	outputToStdout := *outputJSON == "-"
	reportOut := stdout
	if outputToStdout {
		reportOut = stderr
		fmt.Fprintln(progressOut, "Writing the snapshot to standard output; the report goes to standard error.")
	}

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

	rep := printReport(reportInput{
		o: o, ascii: ascii, baseline: baseline, newSnapshot: newSnapshot, reference: reference,
		results: results, refResults: refResults, thresholds: thresholds, caps: reportCaps, capsFromOther: capsFromOther, server: server,
		calls: calls, contractSizes: contractSizes, fixtures: fixtures, totalFixtures: totalFixtures, fixtureFiles: fixtureFiles,
		executor: executor, execResults: execResults, header: header, networkNote: networkNote, refNote: refNote,
		reportNotes: reportNotes, reportOut: reportOut, stdout: stdout, stderr: stderr,
	})
	if rep.code != exitOK {
		return rep.code
	}
	ordered, staleFuncs, warnCount, sizeCapWarnings, execFailed := rep.ordered, rep.staleFuncs, rep.warnCount, rep.sizeCapWarnings, rep.execFailed

	// Before anything is written: a partial snapshot must never become a baseline.
	if len(failures) > 0 {
		writeFailureSummary(stderr, failures, len(failures)+len(calls), 0)
		noteSnapshotSkipped(stderr, *outputJSON)
		return exitError
	}

	// A snapshot that was asked for but not written fails the run, even after a regression: a
	// caller that saves it as the next baseline must not continue with a missing or stale file.
	// The report above still shows any regression.
	if *outputJSON != "" {
		if outputToStdout {
			data, err := json.MarshalIndent(newSnapshot, "", "  ")
			if err == nil {
				_, err = stdout.Write(append(data, '\n'))
			}
			if err != nil {
				fmt.Fprintf(stderr, "Error writing --output-json to standard output: %v\n", err)
				return exitError
			}
		} else if err := writeSnapshot(*outputJSON, newSnapshot); err != nil {
			fmt.Fprintf(stderr, "Error writing --output-json: %v\n", err)
			return exitError
		}
	}
	if *outputReportJSON != "" {
		report := buildReport(newSnapshot, reportCaps, results, time.Now().UTC())
		if err := writeReportJSON(*outputReportJSON, report); err != nil {
			fmt.Fprintf(stderr, "Error writing --output-report-json %s: %v\n", *outputReportJSON, err)
			return exitError
		}
	}
	if *o.outputReportCSV != "" {
		if err := writeReportCSV(*o.outputReportCSV, ordered); err != nil {
			fmt.Fprintf(stderr, "Error writing --output-report-csv %s: %v\n", *o.outputReportCSV, err)
			return exitError
		}
	}
	if *o.outputJUnit != "" {
		if err := writeReportJUnit(*o.outputJUnit, ordered); err != nil {
			fmt.Fprintf(stderr, "Error writing --output-junit %s: %v\n", *o.outputJUnit, err)
			return exitError
		}
	}
	if *o.outputReportHTML != "" {
		capsFooter := ""
		if reportCaps.Limits != nil {
			capsFooter = fmt.Sprintf("%% of Cap uses the network's per-transaction limits at protocol %d, ledger %d.", reportCaps.ProtocolVersion, reportCaps.Ledger)
			if capsFromOther {
				capsFooter = fmt.Sprintf("%% of Cap uses the per-transaction limits from %s at protocol %d, ledger %d; the costs were measured on %s.", networkName(reportCaps.Passphrase), reportCaps.ProtocolVersion, reportCaps.Ledger, newSnapshot.Network)
			}
		}
		if err := writeReportHTML(*o.outputReportHTML, newSnapshot, ordered, thresholds, *failOnCapWarning, capsFooter); err != nil {
			fmt.Fprintf(stderr, "Error writing --output-report-html %s: %v\n", *o.outputReportHTML, err)
			return exitError
		}
	}

	return exitDecision(stderr, verdict{
		execFailed: execFailed, wasmOver: rep.wasmOver, execResults: execResults, results: results, refResults: refResults,
		staleFuncs: staleFuncs, warnCount: warnCount, sizeCapWarnings: sizeCapWarnings,
		failOnCapWarning: *failOnCapWarning, failOnStaleBaseline: *failOnStaleBaseline, failOnWarning: *failOnWarning,
		capWarningPct: thresholds.CapWarningPct, capWarningByMetric: thresholds.CapWarningByMetric,
		staleBaselinePct: *staleBaselinePct, maxReferenceDeltaPct: *o.maxReferenceDeltaPct,
	})
}

// reportInput is everything the report shows.
type reportInput struct {
	o                                *options
	ascii                            bool
	baseline, newSnapshot, reference *Snapshot
	results, refResults              []DiffResult
	thresholds                       Thresholds
	caps                             NetworkCaps
	capsFromOther                    bool
	server                           *runServer
	calls                            []measuredCall
	contractSizes                    []ContractSize
	fixtures                         []FixtureEntry
	totalFixtures                    int
	fixtureFiles                     []string
	executor                         *Executor
	execResults                      []ExecResult
	header, networkNote, refNote     string
	reportNotes                      []string
	reportOut, stdout, stderr        io.Writer
}

// reportSummary is what the exit decision needs from the report. code is exitOK unless the
// report could not be written.
type reportSummary struct {
	ordered         []DiffResult
	staleFuncs      []string
	warnCount       int
	sizeCapWarnings int
	execFailed      bool
	wasmOver        []ContractSize
	code            int
}

// printReport writes the report: the table in the chosen format, the notes, reasons and limits,
// and the optional sections, with the improvement and warning counts on stderr. It decides
// nothing about the exit code beyond a template that cannot be rendered.
func printReport(in reportInput) reportSummary {
	o, ascii, baseline, newSnapshot, reference := in.o, in.ascii, in.baseline, in.newSnapshot, in.reference
	results, refResults, thresholds, caps, server := in.results, in.refResults, in.thresholds, in.caps, in.server
	calls, fixtures, totalFixtures, fixtureFiles := in.calls, in.fixtures, in.totalFixtures, in.fixtureFiles
	executor, execResults, header, networkNote, refNote, reportNotes := in.executor, in.execResults, in.header, in.networkNote, in.refNote, in.reportNotes
	reportOut, stdout, stderr := in.reportOut, in.stdout, in.stderr
	baselinePath, newPath, fullTable, showFootprint := in.o.baseline, in.o.newPath, in.o.fullTable, in.o.showFootprint
	failOnCapWarning, staleBaselinePct := in.o.failOnCapWarning, in.o.staleBaselinePct
	sortOrder, top := *in.o.sortOrder, *in.o.top
	hasFilter := len(*in.o.only) > 0 || len(*in.o.skip) > 0

	// --sort and --top change what the report shows; the exit code still uses every result.
	ordered := sortResults(results, sortOrder)
	shown, total, omitted := limitResults(ordered, top)
	if *o.templatePath != "" {
		tmplReport := buildTemplateReport(baseline, newSnapshot, thresholds, shown)
		rendered, err := renderReportTemplate(*o.templatePath, tmplReport)
		if err != nil {
			fmt.Fprintf(stderr, "Error rendering template: %v\n", err)
			return reportSummary{code: exitError}
		}
		fmt.Fprint(reportOut, rendered)
	} else if *o.format == "text" {
		fmt.Fprint(reportOut, header)
		fmt.Fprint(reportOut, "\n")
		fmt.Fprint(reportOut, FormatTextDiffs(shown))
	} else {
		// --ascii prints every row in one table, since plain text has no <details>.
		markdown := formatDiffs(shown, *fullTable || ascii, ascii)
		if *o.layout == "compact" {
			markdown = formatCompactDiffs(shown, ascii)
		}
		fmt.Fprint(reportOut, header)
		fmt.Fprint(reportOut, "\n")
		fmt.Fprint(reportOut, markdown)
	}
	if *o.totals {
		fmt.Fprint(reportOut, FormatTotals(ComputeTotals(baseline, newSnapshot)))
	}
	if hasFilter {
		fmt.Fprintf(reportOut, "\nMeasured %d of %d fixture calls; %d skipped by --only/--skip.\n", len(fixtures), totalFixtures, totalFixtures-len(fixtures))
	}
	if omitted > 0 {
		fmt.Fprintf(reportOut, "\nShowing the first %d of %d functions (%d left out by --top); the exit code still uses every function.\n", top, total, omitted)
	}
	fmt.Fprint(reportOut, networkNote)
	for _, note := range reportNotes {
		fmt.Fprintf(reportOut, "\n%s\n", note)
	}
	if reasons := FormatReasons(shown, thresholds); reasons != "" {
		fmt.Fprint(reportOut, reasons)
	}
	if *o.explain {
		if section := FormatExplanations(results); section != "" {
			fmt.Fprint(reportOut, section)
			fmt.Fprint(reportOut, "\n")
		}
	}
	sizeCapWarnings := 0
	if len(calls) > 0 && caps.Limits != nil {
		section, warns := FormatCallSizes(calls, caps, thresholds.CapWarningPct)
		fmt.Fprint(reportOut, section)
		for _, w := range warns {
			fmt.Fprintf(stderr, "Warning: %s is above the cap warning level.\n", w)
		}
		sizeCapWarnings = len(warns)
	}
	if reference != nil {
		fmt.Fprint(reportOut, formatReferenceSection(reference, sortResults(refResults, sortOrder), *fullTable || ascii, ascii))
		fmt.Fprint(reportOut, refNote)
	}
	regressed := false
	warnCount := 0
	for _, d := range results {
		regressed = regressed || d.Regression
		if d.Warning {
			warnCount++
		}
	}
	staleFuncs := staleFunctions(results, *staleBaselinePct)
	if len(staleFuncs) > 0 {
		fmt.Fprint(reportOut, staleBaselineNote(staleFuncs, *staleBaselinePct, *baselinePath, *newPath, fixtureHintArg(fixtureFiles)))
	}
	improved := improvedFunctions(results)
	if improved > 0 && !regressed && len(staleFuncs) == 0 {
		fmt.Fprint(reportOut, baselineUpdateHint(*baselinePath, *newPath, fixtureHintArg(fixtureFiles)))
	}
	if caps.Limits != nil {
		if in.capsFromOther {
			measuredOn := newSnapshot.Network
			if measuredOn == "" {
				measuredOn = notRecorded
			}
			fmt.Fprintf(reportOut, "\n%% of Cap uses the per-transaction limits from %s at protocol %d, ledger %d. The costs were measured on %s.\n", networkName(caps.Passphrase), caps.ProtocolVersion, caps.Ledger, measuredOn)
		} else {
			fmt.Fprintf(reportOut, "\n%% of Cap uses the network's per-transaction limits at protocol %d, ledger %d.\n", caps.ProtocolVersion, caps.Ledger)
		}
		fmt.Fprintln(reportOut, formatLimits(caps.Limits))
		if line := server.Version.Line(); line != "" {
			fmt.Fprintln(reportOut, line)
		}
		if note := server.Version.ProtocolNote(caps.ProtocolVersion); note != "" {
			fmt.Fprintln(reportOut, note)
		}
		fmt.Fprint(reportOut, FormatDiskReads(calls, caps.DiskReadEntries))
	}
	if *o.showResults {
		fmt.Fprint(stdout, FormatCallResults(calls))
	}
	if *o.showStateChanges {
		fmt.Fprint(stdout, FormatStateChanges(calls))
	}
	if *o.showEntryTypes {
		fmt.Fprint(stdout, FormatEntryTypes(calls))
	}
	execFailed := false
	if *showFootprint {
		named := make([]FunctionFootprint, 0, len(calls))
		for _, c := range calls {
			named = append(named, FunctionFootprint{Name: c.Cost.Name, Footprint: c.Footprint})
		}
		fmt.Fprint(reportOut, FormatFootprints(named))
	}
	if executor != nil {
		execShown := orderExecResults(execResults, shown)
		fmt.Fprint(reportOut, formatExecutions(newSnapshot.Network, *o.explorerURL, execShown, *fullTable || ascii, ascii))
		for _, r := range execResults {
			execFailed = execFailed || r.Failed()
		}
	}
	if improved > 0 {
		fmt.Fprintf(stderr, "Improved: %d function(s).\n", improved)
	}
	if warnCount > 0 {
		fmt.Fprintf(stderr, "Warning: %d metric(s) rose above the warning limit.\n", warnCount)
	}
	if *o.showLedgerShare {
		if section, ok := FormatLedgerShare(newSnapshot.Functions, caps.LedgerLimits); ok {
			fmt.Fprint(reportOut, section)
		}
	}
	var wasmOver []ContractSize
	if *o.showWasmSize || *o.failOnWasmSize {
		fmt.Fprint(reportOut, FormatContractSizes(in.contractSizes))
		if *o.failOnWasmSize {
			wasmOver = contractsOverLimit(in.contractSizes)
		}
	}
	fmt.Fprint(reportOut, FormatLimits(thresholds, *failOnCapWarning))
	return reportSummary{ordered: ordered, staleFuncs: staleFuncs, warnCount: warnCount, sizeCapWarnings: sizeCapWarnings, execFailed: execFailed, wasmOver: wasmOver, code: exitOK}
}

// fixtureRun is what measuring a fixture returns: the new snapshot, each measured call and
// each failure, and with --execute each result. code is exitOK unless the run ends here.
type fixtureRun struct {
	newSnapshot   *Snapshot
	calls         []measuredCall
	failures      []callFailure
	execResults   []ExecResult
	contractSizes []ContractSize
	code          int
}

// measureFixtureRun simulates every fixture call, moving to a --fallback-rpc-url when the
// provider cannot be used, builds the new snapshot from the calls and, with --execute, submits
// each call once all of them are measured.
func measureFixtureRun(ctx context.Context, o *options, caps NetworkCaps, fixtures []FixtureEntry, skips map[string]string, executor *Executor, currentURL string, remainingFallbacks []string, outOfTime func(string) bool, stderr, progressOut io.Writer) fixtureRun {
	simConcurrency, outputJSON, commitSHA, ttlWarningLedgers := o.simConcurrency, o.outputJSON, o.commitSHA, *o.ttlWarningLedgers
	var newSnapshot *Snapshot
	var execResults []ExecResult
	var calls []measuredCall
	var failures []callFailure
	var footprints []Footprint

	fmt.Fprintf(progressOut, "Simulating transactions from fixture via %s...\n", redactURL(currentURL))

	if executor != nil {
		if caps.Passphrase == network.PublicNetworkPassphrase {
			fmt.Fprintln(stderr, "--execute does not run on the public network: it submits every fixture call and changes ledger state.")
			return fixtureRun{code: exitError}
		}
		executor.Passphrase = caps.Passphrase
	}

	// Plain-JSON fixture calls are built here, after the network caps are known and before any
	// measurement, so they use the same measure and execution path as XDR fixtures.
	if err := resolveFixtureCalls(ctx, currentURL, fixtures); err != nil {
		fmt.Fprintf(stderr, "Error: %v\n", err)
		return fixtureRun{code: exitError}
	}

	var stopped bool
	for {
		calls, failures, stopped = measureFixture(ctx, currentURL, fixtures, caps.Limits, *o.keepGoing, *simConcurrency, stderr, progressOut)
		if ctx.Err() != nil || !hasUnusableFailure(failures) {
			break
		}
		nextURL, rest, ok := switchProvider(ctx, remainingFallbacks, caps.Passphrase, stderr)
		if !ok {
			break
		}
		currentURL, remainingFallbacks = nextURL, rest
		fmt.Fprintf(progressOut, "Restarting measurement from the first call via %s.\n", redactURL(currentURL))
		calls, failures, stopped = nil, nil, false
	}
	if executor != nil {
		executor.RPCURL = currentURL
	}
	if stopped {
		progress := fmt.Sprintf("%d of %d calls were measured", len(calls), len(fixtures))
		if len(failures) > 0 {
			progress += ", measuring " + strconv.Quote(failures[len(failures)-1].Name) + " was in progress"
		}
		if executor != nil {
			progress += "; no transaction was submitted"
		}
		if outOfTime(progress) {
			return fixtureRun{code: exitError}
		}
	}
	if stopped {
		if *o.keepGoing {
			writeFailureSummary(stderr, failures, len(fixtures), len(fixtures)-len(calls)-len(failures))
			noteSnapshotSkipped(stderr, *outputJSON)
		}
		return fixtureRun{code: exitError}
	}
	var contractSizes []ContractSize
	if *o.showWasmSize || *o.failOnWasmSize {
		if ids := fixtureContractIDs(fixtures); len(ids) > 0 {
			sizes, sizeErr := FetchContractSizes(ctx, currentURL, ids)
			if sizeErr != nil {
				fmt.Fprintf(stderr, "Warning: could not read contract wasm sizes: %v\n", sizeErr)
			} else {
				contractSizes = sizes
			}
		}
	}
	var funcs []FunctionCost
	for _, c := range calls {
		funcs = append(funcs, c.Cost)
		footprints = append(footprints, c.Footprint)
	}

	// A fixture run always reads the network caps, so the network is known here.
	newSnapshot = &Snapshot{
		SchemaVersion: CurrentSchemaVersion,
		Network:       networkName(caps.Passphrase),
		GeneratedAt:   time.Now().UTC().Format(time.RFC3339),
		CommitSHA:     *commitSHA,
		Functions:     funcs,
		// The limits pct_of_network_cap was computed under, so a later protocol upgrade does
		// not make this snapshot's history uninterpretable.
		ProtocolVersion: caps.ProtocolVersion,
		CapsLedger:      caps.Ledger,
		NetworkLimits:   networkLimitsFromCaps(caps),
	}

	// Check TTLs after measuring every call, before any execution can change state. Warnings
	// never affect the exit code or the report.
	CheckExpiringContracts(context.WithoutCancel(ctx), currentURL, footprints, caps.Passphrase, ttlWarningLedgers, stderr)

	// Every call is measured before any runs, so execution never changes the measured state.
	if executor != nil && len(failures) > 0 {
		// The run already fails, so nothing is submitted.
		fmt.Fprintln(stderr, "Nothing was executed, because not every call could be measured.")
		for _, f := range fixtures {
			execResults = append(execResults, ExecResult{Name: f.Name, NotRun: "not every call could be measured"})
		}
	} else if executor != nil {
		// Ctrl-C stops the wait; the hashes of what was already submitted are printed below.
		execCtx, stop := signal.NotifyContext(ctx, os.Interrupt)
		defer stop()
		for i, f := range fixtures {
			if reason, skip := skips[f.Name]; skip {
				execResults = append(execResults, ExecResult{Name: f.Name, NotRun: reason})
				fmt.Fprintf(stderr, "Result %s: NOT RUN: %s\n", f.Name, reason)
				continue
			}
			fmt.Fprintf(progressOut, "Executing %s...\n", f.Name)
			start := time.Now()
			res, err := executor.Execute(execCtx, f)
			res.SimulatedCPU = funcs[i].CPUInstructions
			if err != nil {
				if !outOfTime(fmt.Sprintf("%d of %d calls were measured, executing %s was in progress; submitted transactions may still be applied", len(funcs), len(fixtures), strconv.Quote(f.Name))) {
					fmt.Fprintf(stderr, "Failed to execute %s: %v\n", f.Name, err)
					writeDiagnostics(stderr, err)
				}
				reportSubmitted(stderr, append(execResults, res))
				return fixtureRun{code: exitError}
			}
			execResults = append(execResults, res)
			fmt.Fprintf(stderr, "Result %s: %s in %s\n", f.Name, executionOutcome(res), time.Since(start).Round(time.Millisecond))
		}
		if !slices.ContainsFunc(execResults, func(r ExecResult) bool { return r.TxHash != "" }) {
			fmt.Fprintln(stderr, "Warning: nothing was executed: no call was submitted (see NOT RUN in the table).")
		}
	}
	return fixtureRun{newSnapshot: newSnapshot, calls: calls, failures: failures, execResults: execResults, contractSizes: contractSizes, code: exitOK}
}

// verdict is what decides the exit code once the report and the files are written.
type verdict struct {
	execFailed                                            bool
	wasmOver                                              []ContractSize
	execResults                                           []ExecResult
	results, refResults                                   []DiffResult
	staleFuncs                                            []string
	warnCount                                             int
	sizeCapWarnings                                       int
	failOnCapWarning, failOnStaleBaseline, failOnWarning  bool
	capWarningPct, staleBaselinePct, maxReferenceDeltaPct float64
	capWarningByMetric                                    map[string]float64
}

// exitDecision prints the "Failing:" lines on stderr and returns the run's exit code. The first
// of these that applies fails the run: a call that failed when executed, a broken cost limit, a
// rise since the reference, cap warnings with --fail-on-cap-warning, functions removed with
// --fail-on-removed, a stale baseline with --fail-on-stale-baseline, then warnings with
// --fail-on-warning. The line for removed functions is printed before the cost lines, so both
// show when both apply. Without any of these the run passes.
func exitDecision(stderr io.Writer, v verdict) int {
	if v.execFailed {
		fmt.Fprintln(stderr, "Failing: a fixture call failed when executed.")
		for _, r := range v.execResults {
			if r.Failed() {
				fmt.Fprintf(stderr, "  - %s: %s\n", r.Name, r.Failure)
			}
		}
		return exitRegression
	}
	if len(v.wasmOver) > 0 {
		fmt.Fprintln(stderr, "Failing: contract wasm exceeds the network limit and --fail-on-wasm-size is set.")
		for _, s := range v.wasmOver {
			fmt.Fprintf(stderr, "  - %s: %d bytes exceeds the limit of %d bytes\n", s.Contract, s.WasmSize, s.Limit)
		}
		return exitRegression
	}
	var failedRemovals []string
	for _, d := range v.results {
		if d.RemovalFailed {
			failedRemovals = append(failedRemovals, d.FunctionName)
		}
	}
	if len(failedRemovals) > 0 {
		fmt.Fprintf(stderr, "Failing: functions removed: %s and --fail-on-removed is set.\n", quotedList(failedRemovals))
	}
	var regressions []DiffResult
	capWarnings := 0
	for _, d := range v.results {
		if d.Regression {
			regressions = append(regressions, d)
		}
		if d.CapWarning {
			capWarnings++
		}
	}
	var refRegressions []DiffResult
	for _, d := range v.refResults {
		if d.Regression {
			refRegressions = append(refRegressions, d)
		}
	}
	if len(regressions) > 0 {
		fmt.Fprintln(stderr, "Failing: a cost limit was broken.")
		for _, d := range regressions {
			for _, reason := range regressionReasons(d) {
				fmt.Fprintf(stderr, "  - %s %s: %s\n", d.FunctionName, d.Metric, reason)
			}
		}
		return exitRegression
	}
	if len(refRegressions) > 0 {
		fmt.Fprintf(stderr, "Failing: a cost rose by more than --max-reference-delta-pct %s%% since the reference.\n", strconv.FormatFloat(v.maxReferenceDeltaPct, 'f', -1, 64))
		for _, d := range refRegressions {
			for _, reason := range regressionReasons(d) {
				reason = strings.ReplaceAll(reason, "(--max-delta-pct)", "(--max-reference-delta-pct)")
				fmt.Fprintf(stderr, "  - %s %s: %s\n", d.FunctionName, d.Metric, reason)
			}
		}
		return exitRegression
	}
	if v.failOnCapWarning && capWarnings+v.sizeCapWarnings > 0 {
		fmt.Fprintf(stderr, "Failing: %d cap warning(s) and --fail-on-cap-warning is set.\n", capWarnings+v.sizeCapWarnings)
		for _, d := range v.results {
			if d.CapWarning {
				threshold := v.capWarningPct
				flag := "--cap-warning-pct"
				if t, ok := v.capWarningByMetric[d.Metric]; ok {
					threshold = t
					flag = "--cap-warning " + d.Metric
				}
				fmt.Fprintf(stderr, "  - %s %s: %.2f%% of the network limit, %s left (%s %s%%)\n", d.FunctionName, d.Metric, d.AbsoluteCapPct, formatCount(max(d.CapLimit-d.NewValue, 0)), flag, strconv.FormatFloat(threshold, 'f', -1, 64))
			}
		}
		if v.sizeCapWarnings > 0 {
			fmt.Fprintf(stderr, "  - %d call size warning(s): see the transaction size and events sections in the report\n", v.sizeCapWarnings)
		}
		return exitRegression
	}
	if len(failedRemovals) > 0 {
		return exitRegression
	}
	if v.failOnStaleBaseline && len(v.staleFuncs) > 0 {
		fmt.Fprintf(stderr, "Failing: the baseline is more than %s%% above this run for %s and --fail-on-stale-baseline is set.\n", strconv.FormatFloat(v.staleBaselinePct, 'f', -1, 64), quotedList(v.staleFuncs))
		return exitRegression
	}
	if v.failOnWarning && v.warnCount > 0 {
		fmt.Fprintf(stderr, "Failing: %d warning(s) and --fail-on-warning is set.\n", v.warnCount)
		return exitRegression
	}
	return exitOK
}

// noteSnapshotSkipped says why --output-json was not written after a failed call.
func noteSnapshotSkipped(stderr io.Writer, path string) {
	if path != "" {
		fmt.Fprintf(stderr, "Not writing --output-json %s: calls are missing from this run, and a partial snapshot must not become a baseline.\n", path)
	}
}

// runShowCaps prints the network's protocol version, ledger and limits from the RPC. Everything
// printed comes from FetchNetworkCaps at run time; nothing is hardcoded.
func runShowCaps(ctx context.Context, rpcURL string, fallbacks []string, stdout, stderr, progressOut io.Writer) int {
	fmt.Fprintf(progressOut, "Reading network caps from %s...\n", redactURL(rpcURL))
	_, caps, _, err := chooseProvider(ctx, append([]string{rpcURL}, fallbacks...), stderr)
	if err != nil {
		fmt.Fprintf(stderr, "Error reading network caps from %s: %v\n", redactURL(rpcURL), err)
		return exitError
	}
	fmt.Fprintf(stdout, "Network: %s\nCaps from protocol %d, ledger %d.\n%s\n", networkName(caps.Passphrase), caps.ProtocolVersion, caps.Ledger, formatLimits(caps.Limits))
	return exitOK
}

// executionOutcome is the one-line result of an executed fixture call for progress output.
func executionOutcome(r ExecResult) string {
	switch {
	case r.Ran:
		return "RAN"
	case r.Failed():
		return "FAILED: " + strings.NewReplacer("\r", " ", "\n", " ").Replace(r.Failure)
	default:
		return "NOT RUN: " + r.NotRun
	}
}

// progressWriter prints one plain line at a time from any goroutine, so concurrent fixture
// measurements cannot interleave half-written lines.
type progressWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (p *progressWriter) printf(format string, args ...any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	fmt.Fprintf(p.w, format, args...)
}

// envEnabled reports whether an environment variable's value turns an option on. Only 1, true,
// yes and on turn it on; unset, empty, 0, false, no and off leave it off.
func envEnabled(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// refreshCommand is the command that saves this run's snapshot over the baseline. The paths go
// into a code span as they are, since Markdown escapes would change them there. It is "" when a
// path cannot be written that way, or when there is no baseline file or an input came from
// standard input.
func refreshCommand(baselinePath, newPath, fixturePath string) string {
	input, path := "--new", newPath
	if fixturePath != "" {
		input, path = "--fixture", fixturePath
	}
	for _, p := range []string{baselinePath, path} {
		if p == "" || p == "-" || strings.ContainsAny(p, "`\r\n") {
			return ""
		}
	}
	return fmt.Sprintf("budget-core --baseline %s %s %s --output-json %s", baselinePath, input, path, baselinePath)
}

// baselineUpdateHint suggests the command that saves this run's snapshot over the baseline, so
// an improvement is protected by the next run. It is only text: core never changes a file here.
func baselineUpdateHint(baselinePath, newPath, fixturePath string) string {
	cmd := refreshCommand(baselinePath, newPath, fixturePath)
	if cmd == "" {
		return ""
	}
	return "\nFunctions improved and none got worse. Update the baseline to keep the gain (this run does not change any file):\n\n`" + cmd + "`\n"
}

// staleFunctions lists, in name order, the functions with a metric more than pct percent below
// the baseline. Functions compared as new, removed or unmeasured never count. pct 0 disables it.
func staleFunctions(results []DiffResult, pct float64) []string {
	if pct <= 0 {
		return nil
	}
	seen := map[string]bool{}
	var names []string
	for _, d := range results {
		if d.Unavailable || d.Added || d.Removed || d.BaselineValue <= 0 || d.NewValue >= d.BaselineValue || seen[d.FunctionName] {
			continue
		}
		if float64(d.BaselineValue-d.NewValue)*100/float64(d.BaselineValue) > pct {
			seen[d.FunctionName] = true
			names = append(names, d.FunctionName)
		}
	}
	slices.Sort(names)
	return names
}

// staleBaselineNote names the functions whose baseline has become too generous and gives the
// command that refreshes it.
func staleBaselineNote(names []string, pct float64, baselinePath, newPath, fixturePath string) string {
	escaped := make([]string, len(names))
	for i, n := range names {
		escaped[i] = escapeCell(n)
	}
	note := fmt.Sprintf("\nThe baseline is generous for %s: a metric is more than %s%% below it, so a later rise up to the baseline would pass unnoticed.", strings.Join(escaped, ", "), strconv.FormatFloat(pct, 'f', -1, 64))
	if cmd := refreshCommand(baselinePath, newPath, fixturePath); cmd != "" {
		return note + " Refresh it with (this run does not change any file):\n\n`" + cmd + "`\n"
	}
	return note + " Refresh it by saving this run's snapshot (`--output-json`) over the baseline.\n"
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
	return normalizeNetworkName(s.Network)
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

// readSnapshot opens and parses a snapshot file, or standard input when path is "-". On
// failure it prints the error to stderr and returns exitError.
func readSnapshot(label, path string, stdin io.Reader, stderr io.Writer) (*Snapshot, int) {
	if path == "-" {
		data, err := readStandardInput(label, stdin, stderr)
		if err != nil {
			fmt.Fprintf(stderr, "Error reading %s from standard input: %v\n", label, err)
			return nil, exitError
		}
		s, err := ParseSnapshot(bytes.NewReader(data))
		if err != nil {
			fmt.Fprintf(stderr, "Error reading %s from standard input: %v\n", label, err)
			return nil, exitError
		}
		return s, exitOK
	}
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

// isTerminal reports whether r is a character device, such as a terminal, rather than a pipe or
// a file. Only *os.File can be a terminal; test readers are never one.
func isTerminal(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// readStandardInput reads one snapshot or fixture from stdin. It limits the size, stops on
// Ctrl-C, strips a UTF-8 byte order mark (PowerShell can add one), and rejects empty input.
func readStandardInput(label string, stdin io.Reader, stderr io.Writer) ([]byte, error) {
	if isTerminal(stdin) {
		fmt.Fprintf(stderr, "Reading %s from standard input (type or paste, then press Ctrl-D)...\n", label)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	type result struct {
		data []byte
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		data, err := io.ReadAll(io.LimitReader(stdin, maxInputBytes+1))
		ch <- result{data, err}
	}()
	var r result
	select {
	case <-ctx.Done():
		return nil, errors.New("interrupted while reading standard input")
	case r = <-ch:
	}
	if r.err != nil {
		return nil, r.err
	}
	if len(r.data) > maxInputBytes {
		return nil, fmt.Errorf("input is larger than %d bytes", maxInputBytes)
	}
	data := bytes.TrimPrefix(r.data, []byte{0xEF, 0xBB, 0xBF})
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, errors.New("input is empty")
	}
	return data, nil
}

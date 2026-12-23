package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/stellar/go-stellar-sdk/network"
	"github.com/stellar/go-stellar-sdk/xdr"
)

// runDryRun validates every input that needs no simulation, reads the same network caps a real run
// reads, prints the plan, and stops before simulating or submitting. With --execute it also checks
// that the fixture transactions are from the configured key, which a normal run only discovers
// after measuring every call.
func runDryRun(ctx context.Context, o *options, thresholds Thresholds, executor *Executor, stdin io.Reader, stdout, stderr io.Writer) int {
	rpcURL := *o.rpcURL
	if err := validRPCURL(rpcURL); err != nil {
		fmt.Fprintln(stderr, err)
		return exitError
	}

	baseline := &Snapshot{SchemaVersion: CurrentSchemaVersion}
	code := exitOK
	if *o.baseline == "" {
		fmt.Fprintln(stderr, "No --baseline: comparing against an empty baseline.")
	} else {
		baseline, code = readBaseline(ctx, *o.baseline, stdin, stderr)
		if code != exitOK {
			return code
		}
	}
	if dups := duplicateNames(baseline.Functions, functionName); len(dups) > 0 {
		fmt.Fprintf(stderr, "Warning: the baseline has more than one function named %s; comparing them as new functions.\n", quotedList(dups))
		baseline.Functions = withoutNames(baseline.Functions, dups)
	}

	var fixtures []FixtureEntry
	var newSnapshot *Snapshot
	var skips map[string]string
	if *o.fixture != "" {
		var err error
		fixtures, err = readDryRunFixtures(*o.fixtures, stdin, stderr)
		if err != nil {
			fmt.Fprintln(stderr, upperFirst(err.Error()))
			return exitError
		}
		if len(*o.only) > 0 || len(*o.skip) > 0 {
			if fixtures, err = filterFixtures(fixtures, *o.only, *o.skip); err != nil {
				fmt.Fprintln(stderr, err)
				return exitError
			}
		}
		skips, err = executionSkips(fixtures, *o.executeOnly)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return exitError
		}
		if executor != nil {
			if err := checkExecuteSources(fixtures, skips, executor); err != nil {
				fmt.Fprintln(stderr, upperFirst(err.Error()))
				return exitError
			}
		}
	} else {
		newSnapshot, code = readSnapshot("new snapshot", *o.newPath, stdin, stderr)
		if code != exitOK {
			return code
		}
		if dups := duplicateNames(newSnapshot.Functions, functionName); len(dups) > 0 {
			fmt.Fprintf(stderr, "New snapshot has more than one function named %s; each name must be unique, since the baseline is matched by name.\n", quotedList(dups))
			return exitError
		}
		if base, cur := snapshotNetwork(baseline), snapshotNetwork(newSnapshot); base != "" && cur != "" && base != cur {
			fmt.Fprintf(stderr, "Warning: the baseline was measured on %s and the new snapshot on %s; comparing every function as new.\n", strconv.Quote(base), strconv.Quote(cur))
		}
	}

	// Caps are read on exactly the same terms as a real run, without simulating anything. A
	// fixture run always needs them; a --new run only when cap warnings are on. No progress line
	// is printed here because the plan itself is the dry run's output.
	var caps NetworkCaps
	needsCaps := *o.fixture != "" || thresholds.CapWarningPct > 0 || *o.showLedgerShare
	for _, v := range thresholds.CapWarningByMetric {
		if v > 0 {
			needsCaps = true
		}
	}
	if needsCaps {
		var err error
		caps, err = FetchNetworkCaps(ctx, rpcURL)
		if err != nil {
			fmt.Fprintf(stderr, "Error reading network caps from %s: %v\n", redactURL(rpcURL), err)
			return exitError
		}
		thresholds.NetworkCaps = caps.Limits
		if executor != nil && caps.Passphrase == network.PublicNetworkPassphrase {
			fmt.Fprintln(stderr, "--execute does not run on the public network: it submits every fixture call and changes ledger state.")
			return exitError
		}
	}

	var plan string
	if *o.fixture != "" {
		plan = dryRunFixturePlan(o, thresholds, fixtures, skips, executor, rpcURL, caps)
	} else {
		plan = dryRunSnapshotPlan(o, thresholds, newSnapshot, rpcURL, caps)
	}
	fmt.Fprint(stdout, plan)
	return exitOK
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func validRPCURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("--rpc-url must be an http or https URL")
	}
	return nil
}

func readDryRunFixtures(args []string, stdin io.Reader, stderr io.Writer) ([]FixtureEntry, error) {
	files, err := expandFixtureArgs(slices.DeleteFunc(slices.Clone(args), func(a string) bool { return a == "" }))
	if err != nil {
		return nil, err
	}
	fixtures, err := readFixtureFiles(files, stdin, stderr)
	if err != nil {
		return nil, err
	}
	if dups := duplicateNames(fixtures, func(f FixtureEntry) string { return f.Name }); len(dups) > 0 {
		return nil, fmt.Errorf("fixture has more than one entry named %s; each name must be unique, since the baseline is matched by name", quotedList(dups))
	}
	if err := validateFixtureEntries(fixtures); err != nil {
		return nil, err
	}
	for _, f := range fixtures {
		if f.isJSONCall() {
			// Built and checked against the network by a real run; --dry-run does not simulate.
			continue
		}
		if f.XDR == "" {
			return nil, fmt.Errorf("fixture entry %s has no xdr", strconv.Quote(f.Name))
		}
		if _, err := base64.StdEncoding.DecodeString(f.XDR); err != nil {
			return nil, fmt.Errorf("fixture entry %s has xdr that is not base64: %v", strconv.Quote(f.Name), err)
		}
	}
	return fixtures, nil
}

// checkExecuteSources repeats the fixture checks Execute makes before it contacts the RPC, for
// every call that --execute would submit. Calls that --execute would skip are left alone.
func checkExecuteSources(fixtures []FixtureEntry, skips map[string]string, executor *Executor) error {
	for _, f := range fixtures {
		if _, skipped := skips[f.Name]; skipped {
			continue
		}
		source, err := fixtureSourceAddress(f)
		if err != nil {
			return err
		}
		if source != executor.Key.Address() {
			return fmt.Errorf("fixture entry %s: the fixture's transaction is from %s, but %s is the key for %s", strconv.Quote(f.Name), source, secretKeyEnv, executor.Key.Address())
		}
	}
	return nil
}

func fixtureSourceAddress(f FixtureEntry) (string, error) {
	var env xdr.TransactionEnvelope
	if err := xdr.SafeUnmarshalBase64(f.XDR, &env); err != nil {
		return "", fmt.Errorf("fixture entry %s: failed to decode the fixture's transaction: %v", strconv.Quote(f.Name), err)
	}
	if env.Type != xdr.EnvelopeTypeEnvelopeTypeTx || env.V1 == nil {
		return "", fmt.Errorf("fixture entry %s: the fixture's transaction is not a v1 transaction envelope", strconv.Quote(f.Name))
	}
	tx := env.V1.Tx
	if len(tx.Operations) != 1 || tx.Operations[0].Body.InvokeHostFunctionOp == nil {
		return "", fmt.Errorf("fixture entry %s: the fixture's transaction must have exactly one InvokeHostFunction operation", strconv.Quote(f.Name))
	}
	return tx.SourceAccount.ToAccountId().Address(), nil
}

func dryRunThresholdLines(b *strings.Builder, thresholds Thresholds, failOnCapWarning bool) {
	fmt.Fprintf(b, "- Thresholds:\n")
	fmt.Fprintf(b, "  - --max-delta-pct: %s\n", formatFloat(thresholds.MaxDeltaPct))
	fmt.Fprintf(b, "  - --cap-warning-pct: %s\n", formatFloat(thresholds.CapWarningPct))
	for _, metric := range limitMetrics {
		if v, ok := thresholds.CapWarningByMetric[metric]; ok {
			fmt.Fprintf(b, "  - --cap-warning %s: %s\n", metric, formatFloat(v))
		}
	}
	fmt.Fprintf(b, "  - --fail-on-cap-warning: %t\n", failOnCapWarning)
	for _, name := range []struct{ flag, metric string }{
		{"--max-cpu-increase", "CPUInstructions"},
		{"--max-read-bytes-increase", "ReadBytes"},
		{"--max-write-bytes-increase", "WriteBytes"},
		{"--max-read-entries-increase", "ReadEntries"},
		{"--max-write-entries-increase", "WriteEntries"},
	} {
		fmt.Fprintf(b, "  - %s: %d\n", name.flag, thresholds.MaxIncrease[name.metric])
	}
}

func formatFloat(v float64) string {
	return strconv.FormatFloat(v, 'g', -1, 64)
}

func dryRunFixturePlan(o *options, thresholds Thresholds, fixtures []FixtureEntry, skips map[string]string, executor *Executor, rpcURL string, caps NetworkCaps) string {
	var b strings.Builder
	fmt.Fprintln(&b, "# Dry run")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "No simulation or transaction was sent.")
	fmt.Fprintln(&b)
	fmt.Fprintf(&b, "- RPC: %s\n", redactURL(rpcURL))
	dryRunNetworkLine(&b, caps)
	fmt.Fprintf(&b, "- Baseline: %s\n", *o.baseline)
	names := make([]string, len(fixtures))
	for i, f := range fixtures {
		names[i] = f.Name
	}
	fmt.Fprintf(&b, "- Fixture: %s\n", *o.fixture)
	fmt.Fprintf(&b, "- Calls: %d (%s)\n", len(fixtures), quotedList(names))
	if executor == nil {
		fmt.Fprintln(&b, "- Execution: off (--execute not set)")
	} else {
		wouldRun := 0
		for _, f := range fixtures {
			if _, skipped := skips[f.Name]; !skipped {
				wouldRun++
			}
		}
		fmt.Fprintf(&b, "- Execution: would submit %d of %d call(s) (%s) after measuring\n", wouldRun, len(fixtures), formatExecutePlanOptions(o))
		for _, f := range fixtures {
			if reason, skipped := skips[f.Name]; skipped {
				fmt.Fprintf(&b, "  - skipped %s: %s\n", strconv.Quote(f.Name), reason)
			}
		}
	}
	if *o.outputJSON == "" {
		fmt.Fprintln(&b, "- Files that would be written: none (--output-json not set)")
	} else {
		fmt.Fprintf(&b, "- Files that would be written: %s (not written in a dry run)\n", *o.outputJSON)
	}
	dryRunThresholdLines(&b, thresholds, *o.failOnCapWarning)
	return b.String()
}

func dryRunSnapshotPlan(o *options, thresholds Thresholds, newSnapshot *Snapshot, rpcURL string, caps NetworkCaps) string {
	var b strings.Builder
	fmt.Fprintln(&b, "# Dry run")
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, "No simulation or transaction was sent.")
	fmt.Fprintln(&b)
	fmt.Fprintf(&b, "- RPC: %s\n", redactURL(rpcURL))
	dryRunNetworkLine(&b, caps)
	fmt.Fprintf(&b, "- Baseline: %s\n", *o.baseline)
	fmt.Fprintf(&b, "- New snapshot: %s (%d functions)\n", *o.newPath, len(newSnapshot.Functions))
	fmt.Fprintln(&b, "- Calls: 0 (--new compares snapshot files; no simulations)")
	if *o.outputJSON == "" {
		fmt.Fprintln(&b, "- Files that would be written: none (--output-json not set)")
	} else {
		fmt.Fprintf(&b, "- Files that would be written: %s (not written in a dry run)\n", *o.outputJSON)
	}
	dryRunThresholdLines(&b, thresholds, *o.failOnCapWarning)
	return b.String()
}

func dryRunNetworkLine(b *strings.Builder, caps NetworkCaps) {
	if caps.Passphrase != "" {
		fmt.Fprintf(b, "- Network: %s (protocol %d, ledger %d)\n", escapeCell(networkName(caps.Passphrase)), caps.ProtocolVersion, caps.Ledger)
	}
}

func formatExecutePlanOptions(o *options) string {
	extra := ""
	if *o.inclusionFee != minInclusionFee {
		extra += fmt.Sprintf(", --inclusion-fee %d", *o.inclusionFee)
	}
	if *o.maxTotalFee > 0 {
		extra += fmt.Sprintf(", --max-total-fee %d", *o.maxTotalFee)
	}
	return fmt.Sprintf("--execute-timeout %s%s", *o.executeTimeout, extra)
}

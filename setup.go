package main

import (
	"context"
	"fmt"
	"io"

	"github.com/stellar/go-stellar-sdk/network"
)

// loadSetupFixture reads and validates the fixture passed with --setup. It uses
// the same format and checks as --fixture, so a malformed setup file fails with
// exit code 2 before any network call.
func loadSetupFixture(path string, stdin io.Reader, stderr io.Writer) ([]FixtureEntry, error) {
	fixtures, err := readFixtureFiles([]string{path}, stdin, stderr)
	if err != nil {
		return nil, err
	}
	if err := validateFixtures(fixtures); err != nil {
		return nil, err
	}
	if err := validateFixtureFields(fixtures); err != nil {
		return nil, err
	}
	if err := validateFixtureEntries(fixtures); err != nil {
		return nil, err
	}
	return fixtures, nil
}

// runSetupFixture submits the --setup fixture calls in order, waiting for each
// to be applied, before anything is measured. A failed setup call stops the run
// with exit code 2 and names the call. Setup calls are never added to the new
// snapshot.
func runSetupFixture(ctx context.Context, caps NetworkCaps, fixtures []FixtureEntry, executor *Executor, currentURL string, stderr, progressOut io.Writer) int {
	if caps.Passphrase == network.PublicNetworkPassphrase {
		fmt.Fprintln(stderr, "--setup does not run on the public network: it submits setup calls and changes ledger state.")
		return exitError
	}
	if executor == nil {
		fmt.Fprintln(stderr, "--setup needs the secret key of the setup calls' source account in "+secretKeyEnv)
		return exitError
	}
	executor.Passphrase = caps.Passphrase
	executor.RPCURL = currentURL

	if len(fixtures) == 0 {
		return exitOK
	}
	if err := resolveFixtureCalls(ctx, currentURL, fixtures); err != nil {
		fmt.Fprintf(stderr, "Error: %v\n", err)
		return exitError
	}
	for _, f := range fixtures {
		fmt.Fprintf(progressOut, "Running setup call %s...\n", f.Name)
		res, err := executor.Execute(ctx, f)
		if err != nil {
			fmt.Fprintf(stderr, "Setup call %s failed: %v\n", f.Name, err)
			writeDiagnostics(stderr, err)
			return exitError
		}
		if res.NotRun != "" || !res.Ran {
			reason := res.Failure
			if reason == "" {
				reason = res.NotRun
			}
			if reason == "" {
				reason = res.Status
			}
			if reason == "" {
				reason = "the network did not confirm the call"
			}
			fmt.Fprintf(stderr, "Setup call %s failed: %s\n", f.Name, reason)
			return exitError
		}
		fmt.Fprintf(stderr, "Setup %s: %s\n", f.Name, res.Status)
	}
	return exitOK
}

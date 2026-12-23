// Command recordrpc records a real run of budget-core into testdata/recorded/.
//
// It starts a proxy in front of a Soroban RPC, runs the command you give it with {rpc} replaced by
// the proxy's address, and saves every request and response, with the date, network and protocol
// version, as one JSON file that internal/recordedrpc can serve to a test.
//
//	go run ./cmd/recordrpc -name no-change -out testdata/recorded/no-change.json -- \
//	  go run . --baseline testdata/snapshot_testnet.json --fixture testdata/fixture.json --rpc-url {rpc}
//
// The program's own exit code is printed. Exit 0 and 1 (a regression run exits 1) are recorded; a higher
// code means the run did not finish, and nothing is written.
// The network and protocol version are read from the upstream RPC (getNetwork) when the run did not ask for them. Never point it at a contract
// whose stored state a measurement could change (see CONTRIBUTING.md).
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/budgetgate/soroban-budget-core/internal/recordedrpc"
)

const defaultUpstream = "https://soroban-testnet.stellar.org"

// ignoreFlag collects "method.param" values.
type ignoreFlag map[string][]string

func (f ignoreFlag) String() string { return fmt.Sprint(map[string][]string(f)) }

func (f ignoreFlag) Set(v string) error {
	method, param, ok := strings.Cut(v, ".")
	if !ok || method == "" || param == "" {
		return fmt.Errorf("want METHOD.PARAM, for example sendTransaction.transaction, got %q", v)
	}
	f[method] = append(f[method], param)
	return nil
}

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("recordrpc", flag.ContinueOnError)
	fs.SetOutput(stderr)
	upstream := fs.String("upstream", defaultUpstream, "Soroban RPC to record from.")
	name := fs.String("name", "", "Name of the run, for example no-change (required).")
	out := fs.String("out", "", "File to write, under testdata/recorded/ (required).")
	notes := fs.String("notes", "", "How the run was made, saved in the recording.")
	ignore := ignoreFlag{}
	fs.Var(ignore, "ignore", "METHOD.PARAM left out when a request is matched later (repeatable), for a value a later run cannot repeat, such as sendTransaction.transaction.")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: recordrpc -name NAME -out FILE [flags] -- COMMAND [ARG...]   ({rpc} in the command becomes the proxy URL)")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cmdArgs := fs.Args()
	if *name == "" || *out == "" || len(cmdArgs) == 0 {
		fs.Usage()
		return 2
	}

	rec := recordedrpc.NewRecorder(*upstream, nil, ignore)
	defer rec.Close()
	for i, a := range cmdArgs {
		cmdArgs[i] = strings.ReplaceAll(a, "{rpc}", rec.URL)
	}
	cmd := exec.Command(cmdArgs[0], cmdArgs[1:]...)
	cmd.Stdout, cmd.Stderr, cmd.Stdin = stdout, stderr, os.Stdin
	code := 0
	if err := cmd.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			fmt.Fprintf(stderr, "recordrpc: cannot run %s: %v\n", cmdArgs[0], err)
			return 2
		}
	}
	fmt.Fprintf(stderr, "recordrpc: the command exited %d\n", code)
	// Exit 0 (no regression) and 1 (regression or failed call) are complete runs. 2 means the
	// program could not finish, and a recording of that would replay an error as if it were a result.
	if code > 1 {
		fmt.Fprintln(stderr, "recordrpc: the run did not complete (exit code above 1); nothing recorded")
		return 2
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := rec.ProbeNetwork(ctx); err != nil {
		fmt.Fprintf(stderr, "recordrpc: %v\n", err)
		return 2
	}
	recording, err := rec.Recording(*name, *notes, time.Now())
	if err != nil {
		fmt.Fprintf(stderr, "recordrpc: %v\n", err)
		return 2
	}
	if err := recording.Save(*out); err != nil {
		fmt.Fprintf(stderr, "recordrpc: %v\n", err)
		return 2
	}
	fmt.Fprintf(stderr, "recordrpc: wrote %s: %d calls, network %q, protocol %d, %s\n", *out, len(recording.Calls), recording.Network, recording.Protocol, recording.RecordedAt)
	return 0
}

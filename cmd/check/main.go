// Command check runs the checks that CI runs, in CI's order, and prints a table of the results.
// It uses only the standard library and the tools CI uses, so it works the same on Linux, macOS
// and Windows.
//
//	go run ./cmd/check            every check CI runs on a pull request (offline)
//	go run ./cmd/check -fast      what is worth running before each commit (a few seconds)
//	go run ./cmd/check -network   the checks that need the network: go mod verify, govulncheck
//	go run ./cmd/check -all       both of the first and the last
//
// The exit code is 0 when every check passed, 1 when one failed, 2 when a tool is missing or the
// options are wrong. Run it from the repository root.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

// govulncheckVersion is the version .github/workflows/audit.yml runs.
const govulncheckVersion = "v1.9.0"

// step is one check.
type step struct {
	name    string
	tool    string // program that must be on PATH
	install string // how to get tool, shown when it is missing
	fast    bool   // part of -fast
	network bool   // needs the network; only runs with -network or -all
	// run returns the check's output and an error when it failed. The output is shown only on failure.
	run func() (string, error)
}

// result is the outcome of one step.
type result struct {
	name     string
	err      error
	output   string
	duration time.Duration
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, exec.LookPath))
}

func run(args []string, stdout, stderr io.Writer, lookPath func(string) (string, error)) int {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fast := fs.Bool("fast", false, "run only the quick checks worth running before each commit")
	net := fs.Bool("network", false, "run only the checks that need the network")
	all := fs.Bool("all", false, "run the offline checks and the network checks")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if n := countTrue(*fast, *net, *all); n > 1 {
		fmt.Fprintln(stderr, "Use at most one of -fast, -network and -all.")
		return 2
	}

	python := "python3"
	if _, err := lookPath("python3"); err != nil {
		if _, err := lookPath("python"); err == nil {
			python = "python"
		}
	}
	var selected []step
	for _, s := range allSteps(python) {
		switch {
		case *all:
		case *net:
			if !s.network {
				continue
			}
		case *fast:
			if !s.fast {
				continue
			}
		default:
			if s.network {
				continue
			}
		}
		selected = append(selected, s)
	}

	// Missing tools are found before anything runs, so a long run does not fail at its last step.
	if missing := missingTools(selected, lookPath); len(missing) > 0 {
		fmt.Fprintln(stderr, "Cannot run the checks: a tool is missing.")
		for _, m := range missing {
			fmt.Fprintln(stderr, "  - "+m)
		}
		return 2
	}

	results := runSteps(selected, stdout)
	printTable(stdout, results)
	if failed(results) > 0 {
		return 1
	}
	return 0
}

func countTrue(bs ...bool) int {
	n := 0
	for _, b := range bs {
		if b {
			n++
		}
	}
	return n
}

// missingTools lists each tool the steps need that is not on PATH, with how to install it.
func missingTools(steps []step, lookPath func(string) (string, error)) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range steps {
		if s.tool == "" || seen[s.tool] {
			continue
		}
		seen[s.tool] = true
		if _, err := lookPath(s.tool); err != nil {
			out = append(out, fmt.Sprintf("%s (needed by %q): %s", s.tool, s.name, s.install))
		}
	}
	return out
}

// runSteps runs the steps in order, announcing each on out, and keeps going after a failure so one
// run shows every problem. A failed step's output is printed right away.
func runSteps(steps []step, out io.Writer) []result {
	var results []result
	for i, s := range steps {
		fmt.Fprintf(out, "[%d/%d] %s\n", i+1, len(steps), s.name)
		start := time.Now()
		output, err := s.run()
		r := result{name: s.name, err: err, output: output, duration: time.Since(start)}
		if err != nil {
			fmt.Fprintf(out, "FAILED: %s\n", s.name)
			if strings.TrimSpace(output) != "" {
				fmt.Fprintln(out, strings.TrimRight(output, "\n"))
			}
			fmt.Fprintf(out, "%v\n", err)
		}
		results = append(results, r)
	}
	return results
}

func failed(results []result) int {
	n := 0
	for _, r := range results {
		if r.err != nil {
			n++
		}
	}
	return n
}

// printTable prints each check with its state and time, and a last line with the count.
func printTable(w io.Writer, results []result) {
	width := len("Check")
	for _, r := range results {
		width = max(width, len(r.name))
	}
	fmt.Fprintf(w, "\n%-*s  %-6s  %s\n", width, "Check", "State", "Time")
	for _, r := range results {
		state := "ok"
		if r.err != nil {
			state = "FAILED"
		}
		fmt.Fprintf(w, "%-*s  %-6s  %s\n", width, r.name, state, r.duration.Round(10*time.Millisecond))
	}
	if n := failed(results); n > 0 {
		fmt.Fprintf(w, "\n%d of %d checks failed.\n", n, len(results))
	} else {
		fmt.Fprintf(w, "\nAll %d checks passed.\n", len(results))
	}
}

// allSteps lists the checks in the order CI runs them: ci.yml (format, vet, build, test), then the
// parts of the malware scan that need no container, then the checks audit.yml runs.
func allSteps(python string) []step {
	pythonHint := "install Python 3 (Windows: winget install Python.Python.3.12, macOS: brew install python, Debian/Ubuntu: apt install python3)"
	goHint := "install Go 1.26.12 or later from https://go.dev/dl/ (go.mod requires it)"
	return []step{
		{name: "gofmt", tool: "gofmt", install: goHint, fast: true, run: checkFormat},
		{name: "go vet", tool: "go", install: goHint, fast: true, run: command("go", "vet", "./...")},
		{name: "go build", tool: "go", install: goHint, run: command("go", "build", "./...")},
		{name: "go test", tool: "go", install: goHint, run: command("go", "test", "./...")},
		{name: "malware scan: file check tests", tool: python, install: pythonHint, run: command(python, "-m", "unittest", "discover", ".github/scripts")},
		{name: "malware scan: file check", tool: python, install: pythonHint, fast: true, run: command(python, ".github/scripts/check_files.py")},
		{name: "network: go mod verify", tool: "go", install: goHint, network: true, run: command("go", "mod", "verify")},
		{name: "network: govulncheck", tool: "go", install: goHint, network: true,
			run: command("go", "run", "golang.org/x/vuln/cmd/govulncheck@"+govulncheckVersion, "./...")},
	}
}

// command returns a step function that runs a program and fails when it exits non-zero.
func command(name string, args ...string) func() (string, error) {
	return func() (string, error) {
		out, err := exec.Command(name, args...).CombinedOutput()
		if err != nil {
			return string(out), fmt.Errorf("%s %s failed: %w", name, strings.Join(args, " "), err)
		}
		return string(out), nil
	}
}

// checkFormat fails when gofmt -l lists a file, and says how to fix it.
func checkFormat() (string, error) {
	out, err := exec.Command("gofmt", "-l", ".").CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("gofmt -l . failed: %w", err)
	}
	return formatResult(string(out))
}

// formatResult turns the output of gofmt -l into a check result.
func formatResult(listed string) (string, error) {
	if strings.TrimSpace(listed) == "" {
		return "", nil
	}
	return listed, errors.New("these files are not formatted; fix them with: gofmt -w .   (or: make fmt)")
}

package main

import (
	"bytes"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
)

func fakeStep(name string, err error) step {
	return step{name: name, run: func() (string, error) { return "output of " + name, err }}
}

func TestRunStepsKeepsGoingAndCountsFailures(t *testing.T) {
	tests := []struct {
		name       string
		steps      []step
		wantFailed int
		wantTable  []string
	}{
		{"all pass", []step{fakeStep("a", nil), fakeStep("b", nil)}, 0, []string{"All 2 checks passed."}},
		{"one fails, the rest still run", []step{fakeStep("a", errors.New("boom")), fakeStep("b", nil)}, 1,
			[]string{"a ", "FAILED", "b ", "ok", "1 of 2 checks failed."}},
		{"several fail", []step{fakeStep("a", errors.New("x")), fakeStep("b", errors.New("y")), fakeStep("c", nil)}, 2, []string{"2 of 3 checks failed."}},
		{"none selected", nil, 0, []string{"All 0 checks passed."}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			results := runSteps(tt.steps, &out)
			printTable(&out, results)
			assert.Len(t, results, len(tt.steps))
			assert.Equal(t, tt.wantFailed, failed(results))
			for _, w := range tt.wantTable {
				assert.Contains(t, out.String(), w)
			}
			if tt.wantFailed > 0 {
				assert.Contains(t, out.String(), "output of", "a failed check shows its output")
			}
		})
	}
}

func TestFormatResult(t *testing.T) {
	out, err := formatResult("")
	assert.NoError(t, err)
	assert.Empty(t, out)

	out, err = formatResult("main.go\nrpc.go\n")
	assert.ErrorContains(t, err, "gofmt -w .")
	assert.Contains(t, out, "main.go")
}

func TestMissingTools(t *testing.T) {
	steps := []step{
		{name: "one", tool: "go", install: "get go"},
		{name: "two", tool: "go", install: "get go"},
		{name: "three", tool: "python3", install: "get python"},
	}
	only := func(have ...string) func(string) (string, error) {
		return func(name string) (string, error) {
			for _, h := range have {
				if h == name {
					return name, nil
				}
			}
			return "", errors.New("not found")
		}
	}
	assert.Empty(t, missingTools(steps, only("go", "python3")))
	got := missingTools(steps, only("go"))
	assert.Len(t, got, 1)
	assert.Contains(t, got[0], "python3")
	assert.Contains(t, got[0], "get python")
	assert.Len(t, missingTools(steps, only()), 2, "each tool is reported once")
}

func TestRunOptionsAndExitCodes(t *testing.T) {
	var out, errOut bytes.Buffer
	none := func(string) (string, error) { return "", errors.New("not found") }

	assert.Equal(t, 2, run([]string{"-fast", "-all"}, &out, &errOut, none))
	assert.Contains(t, errOut.String(), "at most one")

	errOut.Reset()
	assert.Equal(t, 2, run([]string{"-fast"}, &out, &errOut, none), "a missing tool is exit 2, before anything runs")
	assert.Contains(t, errOut.String(), "gofmt")
	assert.Contains(t, errOut.String(), "https://go.dev/dl/")
	assert.Empty(t, out.String(), "nothing ran")
}

func TestStepSelection(t *testing.T) {
	names := func(fast, network bool) []string {
		var got []string
		for _, s := range allSteps("python3") {
			if (!fast || s.fast) && s.network == network {
				got = append(got, s.name)
			}
		}
		return got
	}
	assert.Equal(t, []string{"gofmt", "go vet", "go build", "go test"}, names(false, false)[:4], "CI's order")
	assert.Equal(t, []string{"gofmt", "go vet", "malware scan: file check"}, names(true, false))
	assert.Equal(t, []string{"network: go mod verify", "network: govulncheck"}, names(false, true))
}

func TestCommand(t *testing.T) {
	out, err := command("go", "version")()
	assert.NoError(t, err)
	assert.Contains(t, out, "go version")

	out, err = command("go", "no-such-subcommand")()
	assert.ErrorContains(t, err, "go no-such-subcommand failed")
	assert.NotEmpty(t, out, "the output of a failed command is kept for the table")

	_, err = command("a-program-that-does-not-exist")()
	assert.Error(t, err)
}

func TestCheckFormatAcceptsAFormattedPackage(t *testing.T) {
	// The tests run in this package's directory, which CI keeps gofmt-clean.
	out, err := checkFormat()
	assert.NoError(t, err, out)
	assert.Empty(t, out)
}

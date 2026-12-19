package main

import (
	"bytes"
	"context"
	"flag"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Every flag has to be listed in a help group, and every listed name has to be a flag.
func TestHelpGroupsCoverEveryFlag(t *testing.T) {
	fs, _ := newFlagSet()
	listed := map[string]bool{}
	for _, g := range helpGroups() {
		for _, hf := range g.flags {
			assert.NotNil(t, fs.Lookup(hf.name), "help lists --%s, which is not a flag", hf.name)
			assert.False(t, listed[hf.name], "--%s is listed twice", hf.name)
			listed[hf.name] = true
		}
	}
	fs.VisitAll(func(f *flag.Flag) {
		assert.True(t, listed[f.Name], "--%s is missing from the help groups (help.go)", f.Name)
	})
}

// The reference in the README mentions every flag, so the two cannot drift apart unnoticed.
func TestReadmeMentionsEveryFlag(t *testing.T) {
	readme, err := os.ReadFile("README.md")
	require.NoError(t, err)
	fs, _ := newFlagSet()
	fs.VisitAll(func(f *flag.Flag) {
		assert.Contains(t, string(readme), "`--"+f.Name+"`", "README.md does not document --%s", f.Name)
	})
}

func TestHelp(t *testing.T) {
	t.Setenv(rpcURLEnv, "https://rpc.example/SECRET-API-KEY")
	t.Setenv(secretKeyEnv, "SSECRETSEEDVALUE")
	for _, arg := range []string{"-h", "--help", "-help"} {
		t.Run(arg, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			assert.Equal(t, exitOK, run(context.Background(), []string{arg}, strings.NewReader(""), &stdout, &stderr))
			assert.Empty(t, stderr.String(), "help goes to stdout")
			out := stdout.String()
			assert.True(t, strings.HasPrefix(out, "budget-core compares"), "starts with a one-line description")
			for _, want := range []string{"Examples:", "Inputs:", "Thresholds", "Network:", "Output:", "Execution", "Exit codes:", "Environment:",
				"budget-core --baseline snapshot.json --fixture fixture.json", "--execute-timeout <duration>"} {
				assert.Contains(t, out, want)
			}
			assert.NotContains(t, out, "SECRET-API-KEY")
			assert.NotContains(t, out, "SSECRETSEED")
			for _, line := range strings.Split(out, "\n") {
				assert.LessOrEqual(t, len([]rune(line)), 80, "line too long: %q", line)
			}
			assert.NotContains(t, out, "\x1b[", "no colour codes")
		})
	}
}

func TestUsageErrorGoesToStderr(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want []string
	}{
		{"misspelt flag", []string{"--fixtur", "f.json"}, []string{"Unknown option --fixtur. Did you mean --fixture?"}},
		{"close to another", []string{"--max-delta-percent", "5"}, []string{"Did you mean --max-delta-pct?"}},
		{"nothing close", []string{"--zzzzzzzzzz"}, []string{"Unknown option --zzzzzzzzzz."}},
		{"bad value", []string{"--max-delta-pct", "abc"}, []string{"invalid value", "max-delta-pct"}},
		{"missing value", []string{"--baseline"}, []string{"flag needs an argument"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			assert.Equal(t, exitError, run(context.Background(), tt.args, strings.NewReader(""), &stdout, &stderr))
			assert.Empty(t, stdout.String())
			for _, w := range tt.want {
				assert.Contains(t, stderr.String(), w)
			}
			assert.Contains(t, stderr.String(), "Usage: budget-core")
			assert.NotContains(t, stderr.String(), "Exit codes:", "the long help is not printed on an error")
		})
	}
	t.Run("nothing close gets no suggestion", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		run(context.Background(), []string{"--zzzzzzzzzz"}, strings.NewReader(""), &stdout, &stderr)
		assert.NotContains(t, stderr.String(), "Did you mean")
	})
}

func TestImpossibleCombinationsAreReportedTogether(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--execute-timeout", "10s", "--explorer-url", "https://e.example", "--fail-on-cap-warning", "--cap-warning-pct", "0"}, strings.NewReader(""), &stdout, &stderr)
	assert.Equal(t, exitError, code)
	assert.Empty(t, stdout.String())
	for _, want := range []string{
		"--fail-on-cap-warning needs --cap-warning-pct above 0.",
		"Must provide either --new or --fixture.",
		"--execute-timeout and --explorer-url only work with --execute.",
	} {
		assert.Contains(t, stderr.String(), want)
	}
	assert.Equal(t, 1, strings.Count(stderr.String(), "These options cannot be used as given:"))
}

func TestEditDistance(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{{"", "", 0}, {"abc", "abc", 0}, {"abc", "abd", 1}, {"abc", "", 3}, {"fixtur", "fixture", 1}, {"kitten", "sitting", 3}}
	for _, tt := range tests {
		assert.Equal(t, tt.want, editDistance(tt.a, tt.b), "%s %s", tt.a, tt.b)
	}
}

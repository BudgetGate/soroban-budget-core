package main

import (
	"context"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExecutionSkips(t *testing.T) {
	entry := func(name, execute string) FixtureEntry {
		return FixtureEntry{Name: name, Execute: []byte(execute)}
	}
	tests := []struct {
		name     string
		fixtures []FixtureEntry
		only     []string
		want     map[string]string
		wantErr  string
	}{
		{name: "default is to execute", fixtures: []FixtureEntry{entry("a", ""), entry("b", "true")}, want: map[string]string{}},
		{name: "opt out in the fixture", fixtures: []FixtureEntry{entry("a", "false"), entry("b", "")},
			want: map[string]string{"a": `the fixture entry sets "execute": false`}},
		{name: "whitespace around the literal", fixtures: []FixtureEntry{entry("a", " false\n")},
			want: map[string]string{"a": `the fixture entry sets "execute": false`}},
		{name: "only, repeated", fixtures: []FixtureEntry{entry("a", ""), entry("b", ""), entry("c", "")}, only: []string{"a", "c"},
			want: map[string]string{"b": "not named in --execute-only"}},
		{name: "the fixture's opt-out wins over only", fixtures: []FixtureEntry{entry("a", "false"), entry("b", "")}, only: []string{"a", "b"},
			want: map[string]string{"a": `the fixture entry sets "execute": false`}},
		{name: "every entry opts out", fixtures: []FixtureEntry{entry("a", "false"), entry("b", "false")},
			want: map[string]string{"a": `the fixture entry sets "execute": false`, "b": `the fixture entry sets "execute": false`}},
		{name: "unknown only name", fixtures: []FixtureEntry{entry("a", "")}, only: []string{"a", "typo", "other"},
			wantErr: `--execute-only names "typo", "other", which the fixture does not have; nothing was submitted`},
		{name: "a string is not a boolean", fixtures: []FixtureEntry{entry("a", ""), entry("mint", `"no"`)}, wantErr: `fixture entry "mint": "execute" must be true or false, not "no"`},
		{name: "a number is not a boolean", fixtures: []FixtureEntry{entry("a", "0")}, wantErr: `fixture entry "a"`},
		{name: "null is not a boolean", fixtures: []FixtureEntry{entry("a", "null")}, wantErr: `must be true or false, not null`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := executionSkips(tt.fixtures, tt.only)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestRunExecuteOptOut(t *testing.T) {
	dir := t.TempDir()
	kp := keypair.MustRandom()
	base := writeFile(t, dir, "base.json", `{"schema_version": "2.0", "functions": []}`)
	env := transferEnvelope(t, kp)
	fixtureWith := func(second, third string) string {
		entry := func(name, extra string) string {
			return `{"name": "` + name + `", "fixture_id": "` + name + `", "xdr": "` + env + `"` + extra + `}`
		}
		return writeFile(t, dir, "fixture-"+strings.NewReplacer(` `, ``, `"`, ``, `:`, ``, `,`, ``).Replace(second+third)+".json",
			"["+entry("first", "")+","+entry("second", second)+","+entry("third", third)+"]")
	}
	optOut := `, "execute": false`

	tests := []struct {
		name     string
		fixture  string
		args     []string
		execute  bool
		wantCode int
		wantSent int
		wantOut  []string
		wantErr  []string
	}{
		{name: "one call opts out", fixture: fixtureWith(optOut, ""), execute: true, wantCode: exitOK, wantSent: 2,
			wantOut: []string{"| first | ✅ RAN: SUCCESS (tx ", `| second | ➖ NOT RUN: the fixture entry sets "execute": false |`, "| third | ✅ RAN: SUCCESS (tx "}},
		{name: "execute-only", fixture: fixtureWith("", ""), args: []string{"--execute-only", "second"}, execute: true, wantCode: exitOK, wantSent: 1,
			wantOut: []string{"| first | ➖ NOT RUN: not named in --execute-only |", "| second | ✅ RAN: SUCCESS (tx ", "| third | ➖ NOT RUN: not named in --execute-only |"}},
		{name: "execute-only repeated, and a fixture opt-out together", fixture: fixtureWith(optOut, ""),
			args: []string{"--execute-only", "first", "--execute-only", "second"}, execute: true, wantCode: exitOK, wantSent: 1,
			wantOut: []string{"| first | ✅ RAN: SUCCESS (tx ", `| second | ➖ NOT RUN: the fixture entry sets "execute": false |`, "| third | ➖ NOT RUN: not named in --execute-only |"}},
		{name: "every call opts out", fixture: fixtureWith(optOut, optOut), args: []string{"--execute-only", "first"}, execute: true, wantCode: exitOK, wantSent: 1},
		{name: "unknown execute-only name submits nothing", fixture: fixtureWith("", ""), args: []string{"--execute-only", "secnd"}, execute: true,
			wantCode: exitError, wantErr: []string{`--execute-only names "secnd"`}},
		{name: "a bad execute value", fixture: fixtureWith(`, "execute": "no"`, ""), execute: true,
			wantCode: exitError, wantErr: []string{`fixture entry "second": "execute" must be true or false`}},
		{name: "a bad execute value is reported without --execute too", fixture: fixtureWith(`, "execute": 1`, ""),
			wantCode: exitError, wantErr: []string{`fixture entry "second"`}},
		{name: "execute-only needs --execute", fixture: fixtureWith("", ""), args: []string{"--execute-only", "first"},
			wantCode: exitError, wantErr: []string{"--execute-only needs --execute."}},
		{name: "the field does nothing without --execute", fixture: fixtureWith(optOut, optOut), wantCode: exitOK, wantSent: 0,
			wantOut: []string{"| first | CPUInstructions", "| second | CPUInstructions", "| third | CPUInstructions"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(secretKeyEnv, kp.Seed())
			f := &execRPC{t: t, sim: capturedFile(t, "simulate_execute_transfer.json"),
				sends: []string{"sendtransaction_pending.json"}, gets: []string{"gettransaction_success.json"}}
			ts := f.serve()
			defer ts.Close()

			args := []string{"--baseline", base, "--rpc-url", ts.URL, "--fixture", tt.fixture}
			if tt.execute {
				args = append(args, "--execute")
			}
			var stdout, stderr strings.Builder
			code := run(context.Background(), append(args, tt.args...), strings.NewReader(""), &stdout, &stderr)
			assert.Equal(t, tt.wantCode, code, stderr.String())
			assert.Len(t, f.sent, tt.wantSent)
			for _, w := range tt.wantOut {
				assert.Contains(t, stdout.String(), w)
			}
			for _, w := range tt.wantErr {
				assert.Contains(t, stderr.String(), w)
			}
			if tt.name == "every call opts out" {
				// Only the one named call is left, and it is submitted; no warning then.
				assert.NotContains(t, stderr.String(), "nothing was executed")
			}
		})
	}
}

func TestRunExecuteNothingExecuted(t *testing.T) {
	dir := t.TempDir()
	kp := keypair.MustRandom()
	t.Setenv(secretKeyEnv, kp.Seed())
	base := writeFile(t, dir, "base.json", `{"schema_version": "2.0", "functions": []}`)
	fixture := writeFile(t, dir, "fixture.json", `[{"name": "a", "fixture_id": "a", "execute": false, "xdr": "`+transferEnvelope(t, kp)+`"},
		{"name": "b", "fixture_id": "b", "execute": false, "xdr": "`+transferEnvelope(t, kp)+`"}]`)
	f := &execRPC{t: t, sim: capturedFile(t, "simulate_execute_transfer.json"), sends: []string{"sendtransaction_pending.json"}, gets: []string{"gettransaction_success.json"}}
	ts := f.serve()
	defer ts.Close()

	var stdout, stderr strings.Builder
	code := run(context.Background(), []string{"--baseline", base, "--rpc-url", ts.URL, "--fixture", fixture, "--execute"}, strings.NewReader(""), &stdout, &stderr)
	assert.Equal(t, exitOK, code, stderr.String())
	assert.Empty(t, f.sent)
	assert.Contains(t, stderr.String(), "Warning: nothing was executed")
	assert.Contains(t, stdout.String(), `| a | ➖ NOT RUN: the fixture entry sets "execute": false |`)
	assert.Contains(t, stdout.String(), `| b | ➖ NOT RUN: the fixture entry sets "execute": false |`)
}

package main

import (
	"flag"
	"fmt"
	"io"
	"strings"
)

// helpWidth is the widest line --help prints, so the text reads in a plain 80-column terminal.
const helpWidth = 78

// shortUsage is the line shown after a usage error, with a pointer to the full help.
const shortUsage = "Usage: budget-core [--baseline <file>] [options]\n       budget-core [--baseline <file>] --new <file> | --fixture <file>\n       budget-core scaffold --contract <C...> [--output <file>]\nRun budget-core --help for every option, with examples."

// helpFlag is a flag as --help lists it: its name and the placeholder shown for its value.
type helpFlag struct{ name, value string }

type helpGroup struct {
	title string
	flags []helpFlag
}

// helpGroups returns the flags in the order --help prints them. A test fails when a flag defined in
// newFlagSet is missing here, or listed here but not defined.
func helpGroups() []helpGroup {
	return []helpGroup{
		{"Inputs", []helpFlag{{"config", "file"}, {"baseline", "file"}, {"reference", "file"}, {"new", "file"}, {"fixture", "file|glob"}, {"sim-concurrency", "n"}, {"commit-sha", "sha"}, {"only", "pattern"}, {"skip", "pattern"}}},
		{"Thresholds (0 disables a check)", []helpFlag{
			{"thresholds", "file"}, {"budget", "file"}, {"max-delta-pct", "pct"}, {"max-reference-delta-pct", "pct"}, {"warn-delta-pct", "pct"}, {"improvement-pct", "pct"},
			{"max-cpu-increase", "n"}, {"max-read-bytes-increase", "n"}, {"max-write-bytes-increase", "n"}, {"max-read-entries-increase", "n"}, {"max-write-entries-increase", "n"},
			{"warn-cpu-increase", "n"}, {"warn-read-bytes-increase", "n"}, {"warn-write-bytes-increase", "n"}, {"warn-read-entries-increase", "n"}, {"warn-write-entries-increase", "n"},
			{"min-cpu-increase", "n"}, {"min-read-bytes-increase", "n"}, {"min-write-bytes-increase", "n"}, {"min-read-entries-increase", "n"}, {"min-write-entries-increase", "n"},
			{"min-cpu-decrease", "n"}, {"min-read-bytes-decrease", "n"}, {"min-write-bytes-decrease", "n"}, {"min-read-entries-decrease", "n"}, {"min-write-entries-decrease", "n"},
			{"ceiling-cpu", "n"}, {"ceiling-read-bytes", "n"}, {"ceiling-write-bytes", "n"}, {"ceiling-read-entries", "n"}, {"ceiling-write-entries", "n"},
			{"cap-warning-pct", "pct"}, {"cap-warning", "Metric=pct"}, {"fail-on-cap-warning", ""}, {"fail-on-warning", ""}, {"ttl-warning-ledgers", "ledgers"},
			{"stale-baseline-pct", "pct"}, {"fail-on-stale-baseline", ""},
			{"fail-on-removed", ""}, {"allow-removed", "name"},
		}},
		{"Network", []helpFlag{{"rpc-url", "url"}, {"caps-rpc-url", "url"}, {"fallback-rpc-url", "url"}, {"rpc-rps", "n"}, {"rpc-timeout", "duration"}, {"rpc-retries", "n"}, {"user-agent-suffix", "token"}, {"expect-network", "name"}, {"show-caps", ""}, {"show-ledger-share", ""}, {"show-wasm-size", ""}, {"show-contract-size", ""}, {"fail-on-wasm-size", ""}, {"keep-going", ""}, {"max-duration", "duration"}}},
		{"Output", []helpFlag{{"output-json", "file"}, {"output-report-json", "file"}, {"format", "markdown|text"}, {"template", "file"}, {"layout", "full|compact"}, {"output-report-csv", "file"}, {"output-junit", "file"}, {"output-report-html", "file"}, {"sort", "order"}, {"top", "n"}, {"totals", ""}, {"full-table", ""}, {"show-results", ""}, {"show-state-changes", ""}, {"show-footprint", ""}, {"show-entry-types", ""}, {"explain", ""}, {"dry-run", ""}, {"ascii", ""}}},
		{"Execution (changes ledger state; needs --fixture)", []helpFlag{{"execute", ""}, {"setup", "fixture"}, {"execute-only", "name"}, {"execute-timeout", "duration"}, {"inclusion-fee", "stroops"}, {"max-total-fee", "stroops"}, {"explorer-url", "url"}}},
		{"Other", []helpFlag{{"version", ""}, {"verbose", ""}, {"quiet", ""}}},
	}
}

const helpIntro = `budget-core compares the Soroban resource costs of contract calls with a
baseline and fails when a cost grows too much.`

const helpExamples = `Examples:
  Measure the calls in a fixture on the network and compare with a baseline:
    budget-core --baseline snapshot.json --fixture fixture.json

  Compare two snapshot files, with no network access:
    budget-core --baseline old.json --new new.json --cap-warning-pct 0

  Measure, save the result as the next baseline, and fail on any rise over 5%:
    budget-core --baseline snapshot.json --fixture fixture.json \
      --output-json snapshot.json --max-delta-pct 5

  Validate, merge, and keep a local history (offline):
    budget-core validate snapshot.json
    budget-core merge a.json b.json --output merged.json
    budget-core history append --history history.json snapshot.json
    budget-core history report history.json

  Write a fixture skeleton from a deployed contract's spec:
    budget-core scaffold --contract C... --output fixture.json`

const helpExit = `Exit codes:
  0  no regression (also -h and --version)
  1  a metric regressed, a cap warning with --fail-on-cap-warning, or a call
     failed on the network with --execute
  2  usage or runtime error: bad options, unreadable files, RPC failure`

// helpEnv lists the environment variables core reads. It never prints their values: a URL can
// carry an API key and the secret key must not appear anywhere.
const helpEnv = `Environment:
  SOROBAN_RPC_URL         RPC URL used when --rpc-url is not given
                          (default https://soroban-testnet.stellar.org).
                          May contain an API key; it is never printed.
  BUDGET_GATE_SECRET_KEY  Secret key (S...) that --execute signs with. Read only
                          from the environment; never printed.
  BUDGET_GATE_AUTH_KEYS   Secret keys of other accounts whose approval a call
                          needs with --execute, separated by commas or spaces.
                          Never printed.
  BUDGET_GATE_ASCII       Set to 1 to turn on --ascii; the flag wins when given.
  SOROBAN_RPC_HEADERS     Custom HTTP headers for RPC requests, as
                          "Name: value" pairs separated by semicolons or
                          newlines (for example "Authorization: Bearer ...;
                          X-API-Key: ..."). Values are never printed, and
                          headers are not sent after a redirect to another host.

Config file:
  --config reads JSON whose keys are flag names (for example "max-delta-pct").
  When --config is not given, .budgetgate.json in the current directory is used
  if it exists. Precedence: flag > config file > default. The secret key is
  never read from the config file.`

// writeHelp prints the help text: description, examples, grouped flags, exit codes, environment.
// Each flag's description comes from the flag itself, so the text cannot drift from the code.
func writeHelp(w io.Writer, fs *flag.FlagSet) {
	fmt.Fprintf(w, "%s\n\nUsage: budget-core [--baseline <file>] [options]\n       budget-core [--baseline <file>] --new <file> | --fixture <file>\n       budget-core accept --baseline <file> --new <file> --only <name> \\\n                          --output <file>\n\n%s\n\n%s\n", helpIntro, helpExamples, subcommandHelp)
	for _, g := range helpGroups() {
		fmt.Fprintf(w, "\n%s:\n", g.title)
		for _, hf := range g.flags {
			f := fs.Lookup(hf.name)
			if f == nil {
				continue
			}
			head := "  --" + f.Name
			if hf.value != "" {
				head += " <" + hf.value + ">"
			}
			fmt.Fprintln(w, head)
			desc := f.Usage
			if f.DefValue != "" && f.DefValue != "false" && f.DefValue != "0" && !strings.Contains(desc, "default") {
				desc += " (default " + f.DefValue + ")"
			}
			for _, line := range wrapText(desc, helpWidth-6) {
				fmt.Fprintln(w, "      "+line)
			}
		}
	}
	fmt.Fprintf(w, "\n  -h, --help\n      Print this help and exit.\n\n%s\n\n%s\n", helpExit, helpEnv)
}

// wrapText breaks s into lines of at most width characters, at spaces.
func wrapText(s string, width int) []string {
	var lines []string
	line := ""
	for _, word := range strings.Fields(s) {
		if line != "" && len(line)+1+len(word) > width {
			lines = append(lines, line)
			line = ""
		}
		if line != "" {
			line += " "
		}
		line += word
	}
	if line != "" {
		lines = append(lines, line)
	}
	return lines
}

// parseErrorMessage turns an error from the flag package into one line. For a flag that does not
// exist it names the closest one that does.
func parseErrorMessage(fs *flag.FlagSet, err error) string {
	name, ok := strings.CutPrefix(err.Error(), "flag provided but not defined: -")
	if !ok {
		return "Error: " + err.Error() + "."
	}
	msg := "Unknown option --" + name + "."
	best, bestDist := "", len(name)/3+2
	fs.VisitAll(func(f *flag.Flag) {
		if d := editDistance(name, f.Name); d < bestDist {
			best, bestDist = f.Name, d
		}
	})
	if best != "" {
		msg += " Did you mean --" + best + "?"
	}
	return msg
}

// editDistance is the Levenshtein distance between a and b.
func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}

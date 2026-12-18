<p align="center"><img src=".github/avatar.png" width="120" alt="Budget Gate logo: a resource-cost gauge behind a gate bar"></p>

# soroban-budget-core

<p align="center">
  <a href="https://github.com/BudgetGate/soroban-budget-core/actions/workflows/ci.yml"><img src="https://github.com/BudgetGate/soroban-budget-core/actions/workflows/ci.yml/badge.svg" alt="Core CI"></a>
  <a href="https://github.com/BudgetGate/soroban-budget-core/releases/latest"><img src="https://img.shields.io/github/v/release/BudgetGate/soroban-budget-core" alt="Latest release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/BudgetGate/soroban-budget-core" alt="License: MIT"></a>
</p>

<p align="center"><a href="https://budgetgate.github.io/docs/">Docs</a> · <a href="https://budgetgate.github.io/docs/#see-it-run">Demo (75 s)</a> · <a href="https://budgetgate-dashboard.vercel.app/">Dashboard</a> · <a href="https://github.com/BudgetGate/soroban-budget-core/discussions">Discussions</a></p>

**Budget Gate fails a pull request when a Soroban contract function gets more expensive.** It measures each function through a Soroban RPC, testnet in the examples, so there is no local network to set up, and it keeps the history. Soroban enforces resource limits when a transaction executes, so a change that passes every test can still make a call cost more, or push it past a network limit.

`soroban-budget-core` is the Go CLI at the heart of Budget Gate. It simulates Soroban contract calls with the RPC method `simulateTransaction`, compares the measured resource cost against a baseline snapshot, and prints a Markdown report.

**Documentation:** [budgetgate.github.io/docs](https://budgetgate.github.io/docs/core/). This README covers building and running core; the docs site explains how the numbers are measured.

> **Status:** early-stage. Not audited and not production-ready. Latest release: [v0.2.5](https://github.com/BudgetGate/soroban-budget-core/releases/tag/v0.2.5) (Linux, macOS and Windows; x86-64 and arm64).

## 🚀 Features

- **Resource Tracking:** Compares CPU instructions, read/write bytes, and the number of ledger entries read and written. Memory is not compared: current Soroban RPC versions no longer report it from `simulateTransaction`.
- **Regression Detection:** Flags a metric that rises by more than a percentage (10% by default) or by more than an absolute amount you set. Functions added to or removed from the fixture are reported too.
- **Network Caps:** Shows how close each metric is to the network's per-transaction limit, read live from the RPC.
- **CI/CD Ready:** Distinct exit codes, so a regression is never confused with a run that failed (see [Exit codes](#exit-codes)).
- **Markdown Reporting:** Outputs a clean, GitHub-flavored Markdown table summarizing the differences.

## 📦 Installation

### Download a release

<!-- The version in the steps below is checked against the newest entry in CHANGELOG.md by .github/scripts/check_readme_version.py, which CI runs. Update it at every release. -->

The steps install **v0.2.8**, the latest release. Use v0.2.8 or later: v0.2.6 and v0.2.7 were built with a Go version that has known standard-library vulnerabilities (see [CHANGELOG.md](CHANGELOG.md)).

Each release has static binaries for Linux, macOS and Windows on x86-64 and arm64, plus one `SHA256SUMS` file covering them: `budget-core-linux-amd64`, `budget-core-linux-arm64`, `budget-core-darwin-amd64`, `budget-core-darwin-arm64`, `budget-core-windows-amd64.exe`, `budget-core-windows-arm64.exe`.

Linux and macOS (pick your `ASSET`):

```bash
V=v0.2.8; ASSET=budget-core-linux-amd64
curl -sSLO https://github.com/BudgetGate/soroban-budget-core/releases/download/$V/$ASSET
curl -sSLO https://github.com/BudgetGate/soroban-budget-core/releases/download/$V/SHA256SUMS
sha256sum -c --ignore-missing SHA256SUMS      # macOS: shasum -a 256 -c --ignore-missing SHA256SUMS
chmod +x $ASSET && mv $ASSET budget-core
```

Windows (PowerShell; the comparison must print `True`):

```powershell
$V = 'v0.2.8'; $A = 'budget-core-windows-amd64.exe'
$R = "https://github.com/BudgetGate/soroban-budget-core/releases/download/$V"
Invoke-WebRequest "$R/$A" -OutFile $A; Invoke-WebRequest "$R/SHA256SUMS" -OutFile SHA256SUMS
$expected = ((Select-String -Path SHA256SUMS -Pattern " $A$").Line -split '\s+')[0]
(Get-FileHash $A -Algorithm SHA256).Hash.ToLower() -eq $expected
Rename-Item $A budget-core.exe
```

`--ignore-missing` is needed because `SHA256SUMS` lists all six binaries. v0.2.1 and earlier only include `budget-core-linux-amd64`.

A failed checksum is not a warning to ignore. On Linux and macOS `sha256sum -c` (or `shasum`) prints `<asset>: FAILED` and exits non-zero; on Windows the comparison prints `False`. Delete the download, fetch it again, and do not run the binary until the check passes.

Releases from v0.2.4 also carry a signed build provenance attestation for each binary, which proves it was built by this repository's release workflow from the tagged commit. Check it with the GitHub CLI before running the binary (v0.2.3 and earlier have none, so this fails for them):

```bash
gh attestation verify budget-core -R BudgetGate/soroban-budget-core
```

On Windows, run the same command on the renamed file (`gh attestation verify budget-core.exe -R BudgetGate/soroban-budget-core`). If the attestation cannot be verified, `gh` prints an error and exits non-zero: do not run that binary.

`budget-core --version` prints the version, for example `budget-core v0.2.8`, and needs no other flags or network. `--version --verbose` adds the Go version, the platform and the commit, which is what a bug report needs:

```
budget-core v0.2.8
go: go1.26.12
platform: linux/amd64
commit: 35b95e7a5b2c9d8e7f6a5b4c3d2e1f0a9b8c7d6e
```

What it reports depends on how the binary was built:

| Build | `--version` |
|-------|-------------|
| A release binary (above) | Its tag, exactly, for example `v0.2.8`. The release workflow checks this before it publishes. |
| `go install github.com/budgetgate/soroban-budget-core@v0.2.8` | The module version, `v0.2.8` (`@latest` reports the latest release). |
| `go build` in a checkout | `dev+<short commit>`, with `-dirty` added when the files differ from that commit, for example `dev+35b95e7-dirty`. |
| `go run .`, a build without Git, a build from a source archive | `dev` |

### What changed since v0.2.5

- **v0.2.6** added `--execute`, which submits each fixture call signed with the key in `BUDGET_GATE_SECRET_KEY` and exits `1` when one fails on the network (see [Executing the calls](#executing-the-calls---execute)). It is refused on the public network.
- **v0.2.6 and v0.2.7** also fixed Markdown escaping of function names, `NaN` thresholds, and a measurement that could fail when a ledger closed between two simulations.
- **v0.2.8** is built with Go 1.26.12, which fixes the `net/http` advisories in the earlier builds. Measurements and flags are the same as in v0.2.7.

### Upgrade and remove

To upgrade, repeat the steps above with the new version in `V` (or `$V`), and check the checksum and attestation again. The new binary replaces the old file; nothing else is stored. To remove core, delete the `budget-core` (or `budget-core.exe`) file. It writes no configuration, cache or other files outside the paths you pass with `--output-json`.

### Install with `go install`

```bash
go install github.com/budgetgate/soroban-budget-core@latest
```

This builds the latest release from source and puts the program in `$(go env GOBIN)` (by default `$(go env GOPATH)/bin`), where it is named `soroban-budget-core`, after the module, and not `budget-core` as in the release files. Use `@v0.2.8` for one version. The module path is lower case, as in `go.mod`. A weekly workflow (`Install check`) installs the latest release in an empty environment and checks what it reports.

`SHA256SUMS` and the build provenance attestation cover only the files attached to a GitHub release. A binary from `go install` is compiled on your machine, so it has neither; the version it reports names the source it was built from, and Go checks that source against the public checksum database (`sum.golang.org`). Use a release binary when you need to verify the file itself.

### Build from source

Ensure you have [Go](https://golang.org/dl/) 1.26.12 or later installed (`go.mod` requires it; with an older Go, the `go` command downloads 1.26.12 itself unless `GOTOOLCHAIN=local`). No other runtime is needed; XDR is decoded natively with the Stellar Go SDK.

```bash
git clone https://github.com/BudgetGate/soroban-budget-core.git
cd soroban-budget-core
go build -o budget-core .
```

## 🛠️ Usage

1. Provide a baseline snapshot with `--baseline`. For the first run, start from an empty one and save the result as your baseline:
   ```bash
   echo '{"schema_version":"2.0","functions":[]}' > empty.json
   ./budget-core --baseline empty.json --fixture fixture.json --output-json baseline.json
   ```
2. Provide a [fixture](./SCHEMA.md#fixture-schema-input) of contract calls to simulate with `--fixture`, or an existing snapshot with `--new`.
3. Provide a Soroban RPC URL via `--rpc-url`. Without the flag, the URL comes from the `SOROBAN_RPC_URL` environment variable when it is set and not empty, and otherwise is `https://soroban-testnet.stellar.org`. Many provider URLs embed an API key; setting the variable keeps it out of shell history and `ps` output. Any Soroban RPC that serves `simulateTransaction`, `getLedgerEntries` and `getNetwork` works. Contract changes have been measured on testnet. On mainnet (2026-10-30, v0.2.3), a read-only call (the native XLM contract's `balance`) measured the same on three public RPC providers (`https://mainnet.sorobanrpc.com`, `https://soroban-rpc.mainnet.stellar.gateway.fm`, `https://rpc.ankr.com/stellar_soroban`): 91,406 CPU instructions, network caps read at protocol 29, `network` recorded as `mainnet`. Simulating is free and changes nothing, but the source account in each fixture entry must exist on that network. Messages on stderr show only the URL's scheme and host, so a key in its path, query or user part is not printed.
4. (Optional) With `--output-json`, pass `--commit-sha` to record which commit of your contract was measured. The snapshot also records the network (read from the RPC) and when it was generated.
5. (Optional) Tune the thresholds. Each one is off when set to `0`; negative values are rejected.

| Flag | Default | Effect |
|------|---------|--------|
| `--max-delta-pct` | `10` | Regression when a metric rises by more than this percentage. |
| `--warn-delta-pct` | `0` | `⚠️ WARNING` when a metric rises by more than this percentage, below `--max-delta-pct`. `0` turns it off. |
| `--improvement-pct` | `5` | `📉 IMPROVED` when a metric falls by at least this percentage. `0` turns the percentage check off. |
| `--max-cpu-increase` | `0` | Regression when CPU instructions rise by more than this many. |
| `--max-read-bytes-increase` | `0` | Same for read bytes. |
| `--max-write-bytes-increase` | `0` | Same for write bytes. |
| `--max-read-entries-increase` | `0` | Same for read entries. |
| `--max-write-entries-increase` | `0` | Same for write entries. |
| `--warn-cpu-increase` | `0` | `⚠️ WARNING` when CPU instructions rise by more than this many, below `--max-cpu-increase`. |
| `--warn-read-bytes-increase` | `0` | Same for read bytes. |
| `--warn-write-bytes-increase` | `0` | Same for write bytes. |
| `--warn-read-entries-increase` | `0` | Same for read entries. |
| `--warn-write-entries-increase` | `0` | Same for write entries. |
| `--min-cpu-decrease` | `0` | `📉 IMPROVED` when CPU instructions fall by at least this many, even below `--improvement-pct`. |
| `--min-read-bytes-decrease` | `0` | Same for read bytes. |
| `--min-write-bytes-decrease` | `0` | Same for write bytes. |
| `--min-read-entries-decrease` | `0` | Same for read entries. |
| `--min-write-entries-decrease` | `0` | Same for write entries. |
| `--cap-warning-pct` | `80` | `⚠️ CAP WARNING` when a metric is above this percentage of the network's per-transaction cap. |
| `--fail-on-cap-warning` | off | Exit `1` when any metric has a cap warning. Without it, a cap warning never fails the run. Needs `--cap-warning-pct` above `0`. |
| `--fail-on-warning` | off | Exit `1` when any metric has a `⚠️ WARNING` row. Cap warnings still need `--fail-on-cap-warning`. |
| `--ascii` | off | Print statuses as plain words without emoji, align the columns and escape non-ASCII text (see [Statuses and ASCII mode](#statuses-and-ascii-mode)). Also enabled by `BUDGET_GATE_ASCII`; the flag wins. |

A metric regresses if it breaks either its percentage or its absolute limit. `--warn-delta-pct` must be below `--max-delta-pct`, and a per-metric warning limit must be below its regression limit; otherwise core exits `2`, since that warning could never show. A warning never changes the exit code unless `--fail-on-warning` is set.

#### Warning table

The status and exit code for each combination of change and limits (a rise above its limits, or a fall at least `--improvement-pct` for an improvement):

<!-- warn-table-start -->
| Case | Status | Exit (default) | Exit with `--fail-on-warning` |
|------|--------|----------------|-------------------------------|
| ok | ✅ OK | `0` | `0` |
| warning | ⚠️ WARNING | `0` | `1` |
| regression | ❌ REGRESSION | `1` | `1` |
| warning and cap | ⚠️ WARNING & ⚠️ CAP WARNING | `0` | `1` |
| regression and cap | ❌ REGRESSION & ⚠️ CAP WARNING | `1` | `1` |
| cap only | ⚠️ CAP WARNING | `0` | `0` |
<!-- warn-table-end -->

The `ok` row means a fall below the improvement limit or a small rise at or below `--warn-delta-pct`; `warning` is a rise above `--warn-delta-pct` and at or below `--max-delta-pct`; `regression` is a rise above `--max-delta-pct` or a per-metric `--max-*-increase`; `*-cap` rows add a cap warning to the same metric; `cap only` is a cap warning with no notable rise. An improvement shows `📉 IMPROVED`, or `📉 IMPROVED & ⚠️ CAP WARNING` when the same row is over its cap, and never changes the exit code. Removed or not-reported rows never count as improvements.

### Executing the calls (`--execute`)

A simulation can succeed for a call that then fails on the network: the footprint and resources are fixed when the transaction is simulated, and the ledger can change before it is applied (a new ledger, a new timestamp, a call that ran just before). With `--execute`, core measures every fixture call first, exactly as without the flag, and then submits each call in fixture order and waits for the result:

- The key comes from the `BUDGET_GATE_SECRET_KEY` environment variable, never a flag, and must be the source account of the fixture's transactions.
- For each call, core reads the account's sequence number, simulates the call again on the current state, attaches that simulation's resources, fee and authorization, signs, submits with `sendTransaction` and polls `getTransaction` for up to `--execute-timeout` (default `90s`).
- A call that needs a signature from an account other than the source is not run, and the report says so.
- A call can be left out of execution (it is still measured, and shows as `➖ NOT RUN` with the reason). In the fixture, `"execute": false` on an entry does it ([`SCHEMA.md`](./SCHEMA.md#fields)). On the command line, `--execute-only <name>` submits only the named calls and can be repeated; every other call shows as `NOT RUN: not named in --execute-only`. A name that is not in the fixture exits `2` before anything is submitted, and `--execute-only` without `--execute` exits `2`. If an entry opts out in the fixture, it stays out even when `--execute-only` names it. When no call is submitted, core warns on stderr that nothing was executed.
- A table under the report shows each call as `✅ RAN`, `❌ FAILED` with the result code and the host's error message, or `➖ NOT RUN`, with the first 12 characters of the transaction hash, linked to a block explorer (see below), and `SUCCESS` for a call that ran. The full hash of every submitted call is printed on stderr (`Submitted <name>: tx <hash>`) as soon as the network accepts it.
- A failed call exits `1`. A call that could not be tried (sequence lookup, simulation or submission errors, or no result within `--execute-timeout`) exits `2`.
- `--inclusion-fee` sets the fee, in whole stroops, that each call bids **on top of** the resource fee from its simulation (default `100`, the network minimum, which is also the lowest value accepted; the highest is `4294967295`, the most a transaction fee can hold). Raise it when the network is busy and submissions are rejected for the fee or never applied. A rejection because of the fee names the flag.
- Each executed call shows the fee the network charged next to the highest fee offered, for example `fee charged 11185 stroops (0.0011185 XLM) of up to 11185 stroops (0.0011185 XLM) offered`. Amounts are whole stroops (1 XLM is 10,000,000 stroops); the XLM value is only for reading.
- `--max-total-fee <stroops>` stops before a call whose highest fee could take the run past that total; that call and every later one show as `➖ NOT RUN`. `0`, the default, turns the limit off.
- If the account holds less than the highest fee a call offers, the run exits `2` before submitting and the message gives the balance needed.
- `--inclusion-fee` and `--max-total-fee` without `--execute` exit `2`.

On OpenZeppelin `stellar-contracts` before its PR #994 (2026-12-02, testnet, protocol 30, `fungible-votes` example deployed fresh for the run), every call measured, then `transfer` failed when executed, in two runs out of two (exit `1`):

```markdown
| Function | Execution |
|----------|-----------|
| mint | ✅ RAN (tx `9a655ce0f3c7`) |
| transfer | ❌ FAILED: Trapped: Storage(ExceededLimit) trying to access contract data key outside of the footprint CCFYI2IDR3E55F2RZHBW4O2BNOLIWWEHLUA5RX4HP7YFEKMPDKOZO22V \[DelegateCheckpoint GDPYDKDKLVXJKYXBLFRTG2PZYOQLPSUNM3VRHRB5MAWIHMRO5QAPKL2I 4\] (tx `8236922d5c6a`) |
| burn | ✅ RAN (tx `f24515726fa7`) |
| delegate | ➖ NOT RUN: needs a signature from GDEAT5FMUVHJ3CPZHIWJKNDMIIJXTHWA3Z72F5TOUBKRDMTE2A4E22CH |
| get_votes | ✅ RAN (tx `cfd493bca0dc`) |
```

That is the failure OpenZeppelin fixed in #994 (issue #991: a vote checkpoint's storage key depends on the ledger the call lands in). With #994 applied, the same fixture runs every call and exits `0`.

#### How long core waits (`--execute-timeout`)

`--execute-timeout` takes a duration (`90s`, `2m`) and defaults to `90s`. It is how long core waits for each call to be applied, counted from the moment the network accepts the transaction. It is rejected (exit `2`) when it is not above `0` or is longer than `5m`: a submitted transaction stays valid for 5 minutes and can never be applied after that, so a longer wait could not help. Using the flag without `--execute` also exits `2`.

Between two `getTransaction` requests core pauses 1 second, then 1.5, 2.25, 3.4 and 5 seconds, and 5 seconds from then on (one ledger on testnet is about 5 seconds). A 90 second wait therefore costs about 20 requests, a 5 minute wait about 65. When the wait ends without a result, the message says which of three things happened, and always names the transaction hash:

| Message | Meaning | What to do |
|---------|---------|------------|
| `was not found yet after <timeout>` | The RPC answered every time, and the transaction is neither applied nor expired. | Look the hash up in the explorer; it may still be applied. Raise `--execute-timeout` on a busy network. |
| `expired` | The latest ledger closed after the transaction's time bound, so it can never be applied. | Submit the call again. |
| `the RPC did not answer` | The last request failed (a failed request does not end the wait; the next one may succeed). | The transaction may have been applied: look it up. Check the RPC URL. |

Ctrl-C during the wait stops core and prints the hash of every call submitted so far. Every one of these runs exits `2`.

A run waits at most `N x (2 x timeout)` for `N` executed calls, plus measuring: per call, `sendTransaction` is retried while the network answers `TRY_AGAIN_LATER` for at most one timeout, and then the result is awaited for at most one more. The usual cost is one or two ledgers, 5 to 10 seconds per call. With the default, 10 calls take at most 30 minutes in the worst case and usually about a minute and a half.

#### Explorer links

The short hash in the table links to the transaction on a block explorer when the network has one: [Stellar Expert](https://stellar.expert) for `testnet` and `mainnet`, and for `futurenet`, which Stellar Expert does not serve, the public Horizon's record of the transaction (`https://horizon-futurenet.stellar.org/transactions/<hash>`, a JSON document). A network without a known explorer, such as a local one, shows the plain short hash. `--explorer-url` (an `https` address) replaces the built-in choice (the hash is appended to it with a `/`); it must be an `https` address without user info, query or fragment, and works only with `--execute`. A hash is put in a link only when it is exactly 64 hexadecimal characters. As plain text the cell reads `[` + short hash + `]` followed by the address.

The result code from the network is next to the link: `RAN: SUCCESS`, or `FAILED:` with the transaction's result code and the host's error. To read a failed call on Stellar Expert, open the link, then look at the transaction's status (`failed`), the operation's result code (for example `ResourceLimitExceeded` or `Trapped`), and the diagnostic events: the `error` event carries the same host error that core printed. On the Horizon page of a futurenet transaction, `successful` is `false` and `result_xdr` holds the code. The snapshot file (`--output-json`) holds measurements only, so the hashes are in the report and on stderr, not in JSON.

It changes ledger state and spends fees from that account, so use it only on contracts deployed for the run (as the Action's `examples/build-fixture.sh` does), with a throwaway testnet key. It refuses to run on the public network. Measured numbers are unaffected: every call is measured before any runs.

### Fixture JSON Schema

Fixtures follow [`schema/fixture.schema.json`](./schema/fixture.schema.json), a JSON Schema (draft 2020-12, version `1.0`) with a stable address at `https://raw.githubusercontent.com/BudgetGate/soroban-budget-core/main/schema/fixture.schema.json`. Check any fixture with:

```bash
go run ./cmd/validate-fixture testdata/fixture.json
```

The command validates against the schema, checks the unique-name rule JSON Schema cannot express, and prints the entry and field that is wrong (exit `1` for an invalid fixture, `2` for a missing file or schema). To get completion and errors in VS Code, add this to `.vscode/settings.json`:

```json
{
  "json.schemas": [
    { "fileMatch": ["*fixture*.json"], "url": "./schema/fixture.schema.json" }
  ]
}
```

A later breaking change to the fixture format is published as a new versioned schema (for example `schema/fixture-2.0.schema.json`) while `schema/fixture.schema.json` and its `$id` keep serving the current version. Unknown fields are ignored by core and allowed by the schema, so tools can add metadata without breaking validation. See [SCHEMA.md](./SCHEMA.md#fixture-schema-input) for every field and for the rules JSON Schema cannot express.

### Help

`budget-core --help` (or `-h`) prints a description, three examples that work, every flag in groups (inputs, thresholds, network, output, execution), the exit codes and the environment variables, in under 80 columns and without colour. It goes to stdout and exits `0`. After a usage error core prints the error to stderr and exits `2`; a misspelt flag names the closest real one, and all problems with the options are listed in one message. The text is generated from the flag definitions, and a test fails when a flag is missing from the groups or from this README. The flags not described elsewhere in this file: `--baseline` (required), `--new`, `--fixture` (wins over `--new`), `--output-json`, `--commit-sha`, `--rpc-url`, `--version` and `--verbose` (with `--version`: Go version, platform and commit). The ASCII mode can also be turned on with the `BUDGET_GATE_ASCII` environment variable (`1`, `true`, `yes` or `on`); the flag wins when given.

### Troubleshooting RPC errors

Every answer from the RPC is checked before core uses it. A message such as `getNetwork: unusable response from rpc.example.com: ...` quotes a short piece of what the server sent, names the method and the host, and never prints the rest of the URL (it may hold an API key). The run exits `2`. The three most likely causes:

1. **A proxy, gateway or rate limiter answers instead of the RPC.** The response is an HTML page, an empty body, or cut off in the middle. Check the status page of your provider, your plan's request limits, and whether a corporate proxy sits in the way.
2. **The URL is not a Soroban RPC endpoint.** The server answers `{}`, plain text such as `Unsupported path`, or a response to another request (a different `id`). Check the URL's path (some providers need one) and that it is the JSON-RPC endpoint, not a Horizon or website address.
3. **The server software does not match the network.** An old or non-standard RPC may answer with another `jsonrpc` version or leave out fields core needs (`transactionData`, `minResourceFee`, `latestLedger`). The report footer names the RPC server version when the server reports it, and on a failed run it is printed on stderr; compare it with a public endpoint such as `https://soroban-testnet.stellar.org`.

### Network caps

The caps are read from the network on every run, from `--rpc-url`, so they match that network and its current protocol version. Nothing is hardcoded. The report ends with the protocol version and ledger they came from.

| Metric | Network limit |
|--------|---------------|
| CPUInstructions | `txMaxInstructions` |
| ReadBytes | `txMaxDiskReadBytes` |
| WriteBytes | `txMaxWriteBytes` |
| ReadEntries | `txMaxFootprintEntries` (all footprint entries, matching how `read_entries` is counted) |
| WriteEntries | `txMaxWriteLedgerEntries` |

The footer also names the RPC server's version (from `getVersionInfo`) when the server reports it, for example `RPC server version 30.0.1-6b6ec60c8bde5a93984b6290065d3882d384b25d.`; a server without that method just leaves the line out. When the server software is built for another protocol than the one the limits were read at, the footer says so. If the caps can't be read, the run exits `2`. A `--new` run with `--cap-warning-pct 0` skips the lookup and works offline; `% of Cap` then shows `n/a`.

`testdata/fixture.json` targets soroban-testnet, and `testdata/snapshot_testnet.json` is a snapshot core measured from it. After a testnet reset, regenerate the fixture with `go run ./cmd/genfixture > testdata/fixture.json` (see [`testdata/README.md`](./testdata/README.md)).

Example:
```bash
./budget-core --baseline testdata/snapshot_testnet.json --fixture testdata/fixture.json --rpc-url https://soroban-testnet.stellar.org --max-delta-pct 10.0
```

The CLI produces a Markdown table comparing the costs, flagging regressions and metrics close to the network's caps.

### Example Output

Output of the example above on 2026-10-27 (exit code 0; the costs had not changed since the snapshot was taken):

```markdown
| Function | Metric | Baseline | New | Delta | % Change | % of Cap | Status |
|----------|--------|----------|-----|-------|----------|----------|--------|
| balance_check | CPUInstructions | 91406 | 91406 | 0 | 0.00% | 0.02% | ✅ OK |
| balance_check | ReadBytes | 144 | 144 | 0 | 0.00% | 0.07% | ✅ OK |
| balance_check | WriteBytes | 0 | 0 | 0 | 0.00% | 0.00% | ✅ OK |
| balance_check | ReadEntries | 2 | 2 | 0 | 0.00% | 0.50% | ✅ OK |
| balance_check | WriteEntries | 0 | 0 | 0 | 0.00% | 0.00% | ✅ OK |
| transfer_to_contract | CPUInstructions | 218663 | 218663 | 0 | 0.00% | 0.05% | ✅ OK |
| transfer_to_contract | ReadBytes | 144 | 144 | 0 | 0.00% | 0.07% | ✅ OK |
| transfer_to_contract | WriteBytes | 368 | 368 | 0 | 0.00% | 0.28% | ✅ OK |
| transfer_to_contract | ReadEntries | 3 | 3 | 0 | 0.00% | 0.75% | ✅ OK |
| transfer_to_contract | WriteEntries | 2 | 2 | 0 | 0.00% | 1.00% | ✅ OK |

% of Cap uses the network's per-transaction limits at protocol 29, ledger 5406551.
```

A row turns `❌ REGRESSION` when a metric breaks its percentage or absolute limit, and the CLI then exits `1`. When a metric rises from a baseline of `0` there is no percentage to report, so `% Change` shows `from 0`; the row is still a regression whenever the rise exceeds `--max-delta-pct` or an absolute limit. Function names are escaped in the table (`|`, line breaks, HTML, `[`, `]` and backticks), so a name from a fixture cannot add rows, links or images to a PR comment. If the baseline was measured on a different network than the new snapshot (both snapshots' `network`), every function is compared as new, with a note under the table and a warning on stderr. All statuses, including `🆕 NEW` and `🗑️ REMOVED` functions, are listed in the [report reference](https://budgetgate.github.io/docs/core/api-reference#report).

### Statuses and ASCII mode

The status column can be `✅ OK`, `❌ REGRESSION`, `⚠️ WARNING` (a rise above the warning limits but still allowed), `📉 IMPROVED` (a fall of at least `--improvement-pct`, or at least a per-metric `--min-*-decrease`), `⚠️ CAP WARNING`, `🆕 NEW`, `🗑️ REMOVED`, or `➖ NOT REPORTED`. Problems combine with ` & ` on the same row, in that order of severity: an improvement never hides a cap warning, and a regression never hides one either.

When a function improves and none got worse, the report suggests a command that saves the new snapshot over the baseline, so the gain is protected. The hint is text only: core never changes a file here. stderr has a closing line with the number of improved functions, and another with the number of warning rows when there are any.

With `--ascii` (or `BUDGET_GATE_ASCII=1`, if the flag is not given), statuses use plain words (`OK`, `REGRESSION`, `WARNING`, `IMPROVED`, `CAP WARNING`, `NEW`, `REMOVED`, `NOT REPORTED`, `RAN`, `FAILED`, `NOT RUN`), the removed-row dash is `-`, the truncation suffix is `...`, and the tables are padded so their columns line up when read as plain text. Non-ASCII text in a function name, network name or error message is written as `\uXXXX` (or `\UXXXXXXXX`), which keeps it ASCII and still distinguishable; all of stdout and stderr is ASCII in this mode when the input is ASCII. Emoji output is the default and is byte-for-byte unchanged without the flag or variable.

### Files core writes

`--output-json` is written atomically: core writes a temporary file next to it, flushes it to disk and renames it over the target, so an interrupted run or a full disk leaves the old file whole, and no temporary file behind. Missing folders in the path are created. The file ends with a newline, keeps the permissions of the file it replaces (a new file gets `0644` less the umask, as before), and two runs writing the same path leave one complete file. A path that is a folder, a read-only file or a disk that fills up exits `2` with a message naming the path and the cause. The tests run on Windows in the `Windows tests` workflow.

### Exit codes

| Code | Meaning |
|------|---------|
| `0` | No regression. Also `-h`. |
| `1` | At least one metric regressed, a warning with `--fail-on-warning`, a cap warning with `--fail-on-cap-warning`, or a call failed on the network with `--execute`. |
| `2` | The run could not compare: bad or missing flags (including `--inclusion-fee` outside 100 to 4294967295, or `--inclusion-fee` and `--max-total-fee` without `--execute`), an RPC response that does not answer the request, unreadable or invalid files, an unsupported `schema_version`, a fixture or `--new` snapshot that repeats a function name, an RPC failure, a call whose simulation would restore archived contract state (its cost would not be the call's own), a `--output-json` file that could not be written, or, with `--execute`, a missing or invalid key, a fixture transaction from another account, the public network, or a call that could not be submitted or was not applied in time. |

stdout carries only the Markdown report, so it can be redirected or posted as-is. Usage, progress and error messages go to stderr; on an error, stdout is empty, except when only writing `--output-json` failed: the report is printed first, then the run exits `2`.

## 📄 JSON Schema

The tool expects snapshots to follow a specific JSON schema. See the [`SCHEMA.md`](./SCHEMA.md) file for the exact data structure required.

How core fits with the Action and the dashboard, how it measures, and why: [`ARCHITECTURE.md`](./ARCHITECTURE.md). Changes per release: [`CHANGELOG.md`](./CHANGELOG.md).

## 🧪 Development & Testing

```bash
gofmt -l .        # must print nothing
go vet ./...
go test ./...     # no network access needed
```

See [`CONTRIBUTING.md`](./CONTRIBUTING.md) before opening a pull request.

## 🤝 Integration

This core binary is designed to be used independently or wrapped by our GitHub Action (`soroban-budget-action`) for seamless CI/CD integration.
## Community

Questions and ideas: [GitHub Discussions](https://github.com/BudgetGate/soroban-budget-core/discussions). Contributions are welcome; see [`CONTRIBUTING.md`](CONTRIBUTING.md) and the [open issues](https://github.com/BudgetGate/soroban-budget-core/issues).

## 🔒 Security

Report vulnerabilities privately; see [`SECURITY.md`](./SECURITY.md).

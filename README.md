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

**Documentation:** [budgetgate.github.io/docs](https://budgetgate.github.io/docs/core/). This README covers building and running core; the docs site explains how the numbers are measured. Dated evidence and architecture details are in [ARCHITECTURE.md](./ARCHITECTURE.md).

> **Status:** early-stage. Not audited and not production-ready. Latest release: [v0.2.5](https://github.com/BudgetGate/soroban-budget-core/releases/tag/v0.2.5) (Linux, macOS and Windows; x86-64 and arm64).

## Table of Contents

- [What it is](#what-it-is)
- [Installation](#-installation)
- [Quick start](#quick-start-measure-your-own-contract)
- [Usage](#usage)
- [Reference Tables](#reference-tables)
- [Contributing](#contributing)

## What it is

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

Linux and macOS, with the install script, which does the steps below for your system, also verifies the build attestation when the GitHub CLI is installed, and installs nothing if a check fails. Read it before you run it:

```bash
curl -fsSLO https://raw.githubusercontent.com/BudgetGate/soroban-budget-core/main/install.sh
sh install.sh                 # the latest release, into ~/.local/bin
sh install.sh --help          # --version, --dir, --skip-attestation
```

Linux and macOS by hand (pick your `ASSET`):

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

### Reproducible builds

Every release can be rebuilt from its tag bit for bit. `scripts/verify-release.sh <tag>` clones the tag, builds each binary with the Go version in that tag's `go.mod` and the release workflow's command, and compares it with the release's `SHA256SUMS`. It needs Git, Go (any version: the `go` command downloads the one `go.mod` names and checks it against Go's checksum database) and curl:

```bash
scripts/verify-release.sh v0.2.8
```

It prints `OK` and the hash for each binary and exits `0` when all six match; v0.2.8 matched on 2026-12-21, rebuilt on Windows. A `MISMATCH` (exit `1`) means the published binary is not what that tag's code and toolchain produce: do not use it, and report it through [GitHub's private vulnerability reporting](SECURITY.md). Exit `2` means the check itself failed, for example no network. CI's `Reproducible builds` workflow runs it on the latest release on every pull request and weekly, and also builds every target twice from two checkouts in different folders and compares the hashes.

### Use the container image

Releases after v0.2.8 also publish an image for `linux/amd64` and `linux/arm64` at `ghcr.io/budgetgate/soroban-budget-core:<tag>`, tagged with the release's tag only (there is no `latest`). It holds the release's Linux binary on [distroless static](https://github.com/GoogleContainerTools/distroless): CA certificates and a non-root user, no shell. Mount the folder with your files at `/data`, the working folder, and run as your own user so the files core writes belong to you:

```bash
docker run --rm --user "$(id -u):$(id -g)" -v "$PWD:/data" ghcr.io/budgetgate/soroban-budget-core:<tag> \
  --baseline baseline.json --fixture fixture.json --output-json snapshot.json
```

Each image has a provenance attestation, like the binaries: `gh attestation verify oci://ghcr.io/budgetgate/soroban-budget-core:<tag> -R BudgetGate/soroban-budget-core`.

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

## Quick start: measure your own contract

You need a contract deployed on testnet, a funded testnet account and `budget-core` (above). With the [Stellar CLI](https://github.com/stellar/stellar-cli), `stellar keys generate me --network testnet --fund` creates the account, and `stellar keys address me` prints its address. Below, replace `<CONTRACT_ID>` with your contract's address (`C...`) and `<ACCOUNT>` with the account's (`G...`).

**1. Write a fixture**, the calls to measure. `scaffold` reads the contract's interface and writes one call per public function:

```bash
./budget-core scaffold --contract <CONTRACT_ID> --output fixture.json
```

In `fixture.json`, set `"source"` to `<ACCOUNT>` and replace every `REPLACE:` argument with a typed value (see [Plain-JSON fixture calls](#plain-json-fixture-calls-and-scaffold)). For the counter contract in `testdata/counter`, which has one function without arguments, the result is:

```json
[
  {
    "name": "bump",
    "fixture_id": "scaffold_bump",
    "contract": "CAOVKYC3LTY7GVYBVPR4F5VLNQPRM3Y3ZCTGYGCN6EVYDOC7A6AKO4JQ",
    "function": "bump",
    "source": "GAWVWYFBIVDITVMZWH3FTFWCHZS35STVXBYIUUDPN4SXZ5WTIVZRO3G6",
    "args": []
  }
]
```

**2. Measure it and save the result as your baseline.** On a first run every function is new, and the exit code is `0`:

```bash
./budget-core --fixture fixture.json --output-json baseline.json
```

```
| Function | Metric | Baseline | New | Delta | % Change | % of Cap | Status |
|----------|--------|----------|-----|-------|----------|----------|--------|
| bump | CPUInstructions | n/a | 291573 | n/a | n/a | 0.07% | 🆕 NEW |
| bump | ReadBytes | n/a | 0 | n/a | n/a | 0.00% | 🆕 NEW |
| bump | WriteBytes | n/a | 80 | n/a | n/a | 0.06% | 🆕 NEW |
| bump | ReadEntries | n/a | 3 | n/a | n/a | 0.75% | 🆕 NEW |
| bump | WriteEntries | n/a | 1 | n/a | n/a | 0.50% | 🆕 NEW |
```

**3. Change the contract and compare.** Build and deploy the changed contract, point the fixture at the new address, and compare with the baseline:

```bash
stellar contract build
stellar contract deploy --wasm target/wasm32v1-none/release/<crate>.wasm --source me --network testnet   # prints the new address
sed -i 's/<CONTRACT_ID>/<NEW_CONTRACT_ID>/' fixture.json   # macOS: sed -i ''
./budget-core --baseline baseline.json --fixture fixture.json
```

Here the change was the counter's `lib_v2.rs`: three more persistent writes and three `sha256` calls per `bump`. The rise is above the default `--max-delta-pct 10`, so the run exits `1`:

```
| Function | Metric | Baseline | New | Delta | % Change | % of Cap | Status |
|----------|--------|----------|-----|-------|----------|----------|--------|
| bump | CPUInstructions | 291573 | 449005 | 157432 | 53.99% | 0.11% | ❌ REGRESSION |
| bump | WriteBytes | 80 | 380 | 300 | 375.00% | 0.29% | ❌ REGRESSION |
| bump | ReadEntries | 3 | 6 | 3 | 100.00% | 1.50% | ❌ REGRESSION |
| bump | WriteEntries | 1 | 4 | 3 | 300.00% | 2.00% | ❌ REGRESSION |
```

Both outputs are from a run on testnet on 2026-12-21 (protocol 30), shortened to the table; the full report also has a header, the unchanged rows, the reasons and the limits in force. Next: [Usage](#usage) for every input, [Exit codes](#exit-codes-reference), the thresholds in the table under Usage, and the [GitHub Action](https://budgetgate.github.io/docs/) to run this on every pull request.

## Usage

1. (Optional) Provide a baseline snapshot with `--baseline`. Without it, core compares against an empty baseline and reports every function as new. For the first run, save the result as your baseline: `--baseline` also takes an `https://` URL, for a baseline kept on a server: core downloads it with `--rpc-timeout`, at most 16 MiB, and exits `2` on any status other than 200, a redirect away from https or a download that fails; it never falls back to an empty baseline. Plain `http://` is refused. Messages show only the URL's scheme and host, since such URLs often carry a token.
   ```bash
   ./budget-core --fixture fixture.json --output-json baseline.json
   ```
2. Provide a [fixture](./SCHEMA.md#fixture-schema-input) of contract calls to simulate with `--fixture`, or an existing snapshot with `--new`. Give only one of `--new` or `--fixture`; giving both exits `2`. Repeat `--fixture`, or give a glob such as `'fixtures/*.json'` (quoted, so core expands it in the same order on every shell), to measure several files in one run: the calls run in flag order, a glob's matches in sorted order, and a file named twice is read once. A glob that matches nothing, or a function name in two files, exits `2` and names the files. The fixture may also describe calls in plain JSON with `contract`, `function`, `args` and `source` instead of `xdr` (see [Plain-JSON calls](./SCHEMA.md#plain-json-calls)); to start one from a deployed contract's spec, run:
   ```bash
   ./budget-core scaffold --contract C... --output fixture.json
   ```
3. Provide a Soroban RPC URL via `--rpc-url`. It must be an absolute `http` or `https` URL; a URL without a scheme exits `2` before any network call. Without the flag, the URL comes from the `SOROBAN_RPC_URL` environment variable when it is set and not empty, and otherwise is `https://soroban-testnet.stellar.org`. Many provider URLs embed an API key; setting the variable keeps it out of shell history and `ps` output. Any Soroban RPC that serves `simulateTransaction`, `getLedgerEntries` and `getNetwork` works. Contract changes have been measured on testnet. On mainnet (2026-10-30, v0.2.3), a read-only call (the native XLM contract's `balance`) measured the same on three public RPC providers (`https://mainnet.sorobanrpc.com`, `https://soroban-rpc.mainnet.stellar.gateway.fm`, `https://rpc.ankr.com/stellar_soroban`): 91,406 CPU instructions, network caps read at protocol 29, `network` recorded as `mainnet`. Simulating is free and changes nothing, but the source account in each fixture entry must exist on that network. Messages on stderr show only the URL's scheme and host, so a key in its path, query or user part is not printed. For an RPC that needs custom HTTP headers, set `SOROBAN_RPC_HEADERS` to `Name: value` pairs separated by semicolons or newlines (for example `Authorization: Bearer token; X-API-Key: key`); it is environment-only, malformed values exit `2` without echoing them, header values are never printed, and headers are not sent after a redirect to another host.
4. (Optional) With `--output-json`, pass `--commit-sha` to record which commit of your contract was measured. The snapshot also records the network (read from the RPC) and when it was generated. `--commit-sha auto` records the commit checked out in the working directory, with `-dirty` appended when a tracked file has uncommitted changes (staged or not; untracked files do not count, as for `git describe --dirty`), so the snapshot never claims to be a clean commit it is not. Outside a Git working tree, without commits, or without Git installed, it exits `2` before any network call.
5. (Optional) Tune the thresholds. Each one is off when set to `0`; negative values are rejected. For per-function limits, pass `--thresholds <file>`; see [Thresholds file](#thresholds-file).

| Flag | Default | Effect |
|------|---------|--------|
| `--config` | `.budgetgate.json` (if present) | Read options from a JSON file whose keys are flag names. A flag on the command line wins over the file. |
| `--max-delta-pct` | `10` | Regression when a metric rises by more than this percentage. |
| `--warn-delta-pct` | `0` | `⚠️ WARNING` when a metric rises by more than this percentage, below `--max-delta-pct`. `0` turns it off. |
| `--improvement-pct` | `5` | `📉 IMPROVED` when a metric falls by at least this percentage. `0` turns the percentage check off. |
| `--max-cpu-increase` | `0` | Regression when CPU instructions rise by more than this many. |
| `--ceiling-cpu`, `--ceiling-read-bytes`, `--ceiling-write-bytes`, `--ceiling-read-entries`, `--ceiling-write-entries` | `0` | Regression when the new value exceeds this absolute ceiling, regardless of baseline (`0` disables). |
| `--max-read-bytes-increase` | `0` | Same for read bytes. |
| `--max-write-bytes-increase` | `0` | Same for write bytes. |
| `--max-read-entries-increase` | `0` | Same for read entries. |
| `--max-write-entries-increase` | `0` | Same for write entries. |
| `--min-cpu-increase` | `0` | A CPU rise at or below this is not a percentage regression. The row says `✅ OK (within floor)` and is listed under `Small rises excused by floors`. Absolute limits still apply. |
| `--min-read-bytes-increase` | `0` | Same for read bytes. |
| `--min-write-bytes-increase` | `0` | Same for write bytes. |
| `--min-read-entries-increase` | `0` | Same for read entries. |
| `--min-write-entries-increase` | `0` | Same for write entries. A floor above the matching `--max-*-increase` exits `2`. |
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
| `--cap-warning` | none | Override `--cap-warning-pct` for one metric as `Metric=percentage` (repeatable); `0` turns the warning off for that metric only. Valid metrics: `CPUInstructions`, `ReadBytes`, `WriteBytes`, `ReadEntries`, `WriteEntries`. An unknown metric exits `2` and lists the valid names. |
| `--fail-on-cap-warning` | off | Exit `1` when any metric has a cap warning. Without it, a cap warning never fails the run. Needs `--cap-warning-pct` above `0`. |
| `--fail-on-warning` | off | Exit `1` when any metric has a `⚠️ WARNING` row. Cap warnings still need `--fail-on-cap-warning`. |
| `--stale-baseline-pct` | `0` (off) | Add a note under the report when a function's metric is more than this percentage below the baseline, naming the functions and giving the command that refreshes the baseline. A baseline that stays too generous lets a later rise up to it pass unnoticed. Functions compared as new never count. |
| `--fail-on-stale-baseline` | off | Exit `1` when `--stale-baseline-pct` finds a function, for teams that want a ratchet. Needs `--stale-baseline-pct` above `0`. |
| `--ascii` | off | Print statuses as plain words without emoji, align the columns and escape non-ASCII text (see [Statuses and ASCII mode](#statuses-and-ascii-mode)). Also enabled by `BUDGET_GATE_ASCII`; the flag wins. |
| `--explain` | off | Add a short section after the table explaining only the metrics that regressed or had a cap warning: what each counts, what commonly raises it, and links to the docs. Nothing is printed when no metric needs explaining. |
| `--thresholds` | off | Path to a JSON file with per-function threshold overrides (format in [`SCHEMA.md`](./SCHEMA.md#thresholds-file-input)). Unlisted keys and functions fall back to the flags. |
| `--sim-concurrency` | `1` | With `--fixture`: measure this many fixture entries at the same time (1 to 8). Snapshot order stays fixture order. |
| `--expect-network` | none | Exit `2` unless the RPC reports this network (`testnet`, `mainnet`, `futurenet`, `local` or a passphrase). |
| `--fallback-rpc-url` | none | Extra Soroban RPC URL tried in order when the main one cannot be reached (repeatable). A fallback is used only if it reports the same network passphrase, and measurement restarts from the first call so one run never mixes providers. |
| `--caps-rpc-url` | none | Read the network limits from this second RPC URL while the calls are simulated on `--rpc-url`. Failing to read them exits `2`; there is no fallback to the measuring network. The URL is redacted in messages. |
| `--show-ledger-share` | off | Add a section with each function's tightest per-ledger limit and the theoretical maximum number of such calls in one ledger holding nothing else. Informational; never changes the exit code. |
| `--rpc-rps` | `0` | Limit RPC requests per second across every method. `0` means no limit; fractions such as `0.5` (one request every 2 seconds) work. Negative, `NaN` and infinite values exit `2`. |
| `--ttl-warning-ledgers` | `120960` | With `--fixture`: warn on stderr when a contract instance or wasm touched by the fixture expires within this many ledgers. `120960` is about seven days at 5 seconds per ledger, testnet's minimum persistent TTL; `0` disables the check. |
| `--fail-on-removed` | off | Exit `1` when a baseline function is missing from the new snapshot. The stderr message names the missing functions. It does not fire when the network changed or the baseline had duplicate names; those runs compare every function as new. |
| `--allow-removed` | off | With `--fail-on-removed`: accept the removal of this function (repeat the flag for several). A name that was not removed prints a warning on stderr. |
| `--totals` | off | Add one row per metric with the sum over functions present in both snapshots. A metric unknown in any of them shows as not reported. New and removed functions are excluded, and the count is stated. Informational: never causes a regression and shows no `% of Cap`. |
| `--full-table` | off | Print every row in one table instead of folding unchanged rows into a `<details>` block, for places that do not render HTML. |
| `--user-agent-suffix` | off | Add a short token (1 to 32 letters, digits, `.`, `_` or `-`, starting with a letter or digit) to the User-Agent so an organisation can recognise its own traffic. |

A metric regresses if it breaks either its percentage or its absolute limit. `--warn-delta-pct` must be below `--max-delta-pct`, and a per-metric warning limit must be below its regression limit; otherwise core exits `2`, since that warning could never show. A warning never changes the exit code unless `--fail-on-warning` is set. `--expect-network testnet` exits `2` when the RPC reports another network, before any comparison.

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

### Rate-limited RPC providers (`--rpc-rps`)

Free RPC plans often allow only a few requests per second. `--rpc-rps 2` sends at most two requests per second across every RPC method (`getNetwork`, `getLedgerEntries`, `simulateTransaction` and, with `--execute`, `sendTransaction` and `getTransaction`). The first request is sent at once, the limiter respects cancellation and `--max-duration`, and `0` (the default) disables it. For example, against a provider that allows two requests per second:

```bash
./budget-core --baseline snapshot.json --fixture fixture.json \\
  --rpc-url https://rpc.example.com/key --rpc-rps 2
```

### Fallback RPCs (`--fallback-rpc-url`)

Public RPCs have outages. Give one or more extra URLs with `--fallback-rpc-url` (repeatable) and core tries them in order when the main one cannot be reached or cannot serve the network caps. A fallback is used only after core checks that its `getNetwork` reports the same network passphrase; a fallback on another network is named and skipped. When measurement is restarted on a fallback, it starts again from the first fixture call, so one run never mixes providers. A simulation error from the contract is a result and never triggers a fallback. Progress on stderr names the redacted host that was used:

```bash
./budget-core --baseline snapshot.json --fixture fixture.json \\
  --rpc-url https://primary.example/key \\
  --fallback-rpc-url https://backup.example/key
```

### Local networks

A local `stellar/quickstart` network is a first-class choice. Its standard passphrase (`Standalone Network ; February 2017`) is recorded as network `local`, and snapshots that recorded the raw passphrase compare with new ones instead of showing every function as new. Start one and measure against it:

```bash
docker run --rm -it -p 8000:8000 --name stellar stellar/quickstart:testing --local
```

The RPC answers at `http://localhost:8000/rpc`. Fund or create the fixture's source account and deploy its contract on that network, then run:

```bash
./budget-core --baseline snapshot.json --fixture fixture.json \\
  --rpc-url http://localhost:8000/rpc --expect-network local
```

Limits on a local network can differ from testnet and mainnet: quickstart's `--limits` option sets them to `testnet` (quickstart's default configuration), `default` (stellar-core's very low defaults) or `unlimited`. Core reads the limits live from the network on every run, so the report's `% of Cap` always uses the local network's own limits. A local network is ephemeral: restarting the container removes its accounts and contracts, and its history cannot be compared with another network's costs.

### Doctor (`budget-core doctor`)

`budget-core doctor [--fixture <file>] [--rpc-url <url>]` checks a setup in one command and prints a `[PASS]` or `[FAIL]` line with advice for each check: RPC reachable, all needed methods served (`getNetwork`, `getLedgerEntries`, `simulateTransaction`), network and protocol readable, network limits readable, and, when `--fixture` is given, that each source account and contract exists on the network. One failure does not stop the remaining independent checks. URLs are always redacted, so the output is safe to paste in an issue. It exits `0` when every check passes and `2` otherwise.

### Thresholds file

One noisy or intentionally growing function does not have to loosen the limit for every function. A `--thresholds` file sets limits by function:

```json
{
  "functions": {
    "transfer": { "max_delta_pct": 5 },
    "batch_mint": { "max_delta_pct": 25, "max_cpu_increase": 2000000 }
  }
}
```

The keys mirror the flags (`max_delta_pct`, `cap_warning_pct`, `max_cpu_increase`, `max_read_bytes_increase`, `max_write_bytes_increase`, `max_read_entries_increase`, `max_write_entries_increase`). Only the keys set for a function override the command-line flags; a function not listed uses the flags as before. Unknown keys, wrong types, negative and non-finite values, unreadable files and invalid JSON exit `2`. A name that is in neither snapshot warns on stderr but does not fail the run. The report marks rows judged with an override with `†` and adds a line under the table. The full format is in [`SCHEMA.md`](./SCHEMA.md#thresholds-file-input).

### Plain-JSON fixture calls and `scaffold`

A fixture entry can give `contract`, `function`, `args` and `source` instead of `xdr` (format and typed argument list in [`SCHEMA.md`](./SCHEMA.md#plain-json-calls)). Arguments carry explicit types such as `{"i128": "10000000"}`, so nothing is guessed from a JSON number; an unsupported type exits `2` naming the entry and argument. Core builds the envelope, records the authorization entries the call needs by simulation, and then measures it like any XDR fixture. An entry with both `xdr` and call fields exits `2`. Existing XDR fixtures are unchanged.

`budget-core scaffold --contract <C...>` reads a deployed contract's instance and wasm, parses its `contractspecv0` section, and writes a fixture skeleton with one JSON call per public function. Each argument lists its name and type with a `REPLACE:` placeholder, and `source` is a placeholder too. Constructors (`__constructor`) cannot be called directly and are skipped. Built-in Stellar Asset Contracts have no custom spec and get a message saying so. `--output <file>` writes the skeleton to a file; without it the skeleton goes to stdout and the next steps go to stderr.

### Fixture progress

With `--fixture`, core prints progress on stderr for each entry: `Measuring i/N: name...`, then `Measured i/N: name in <time>`. When a ledger closes between the two leeway simulations and the pair is measured again, a line says so and gives the attempt. The run ends with the number of calls and total time. With `--execute`, stderr also shows `Executing`, `Submitted`, `Waiting for confirmation`, and the result of each call. Every line is plain text (no cursor movement or colour), and no line contains the RPC URL's path or query. `--sim-concurrency N` measures up to `N` fixture entries at once (default `1`); the snapshot and report stay in fixture order, while execution still submits calls one at a time in fixture order.

### Seeing more than the cost

With `--fixture`, the report always adds two informational sections after the reasons: **Transaction size**, the XDR size of the transaction envelope with the simulation's resource data and auth attached against the network's `tx_max_size_bytes` limit, and **Events and return value size**, the XDR size of successful contract events plus the top-level return value against `tx_max_contract_events_size_bytes`. Diagnostic events and events from failed calls do not count toward the events limit. Both limits are read live from the network. A call above `--cap-warning-pct` shows `⚠️ CAP WARNING` and counts toward `--fail-on-cap-warning`. `--explain` adds a short section after the table explaining only the metrics that regressed or had a cap warning (works with `--new` too).

These flags also need `--fixture`.

- `--show-results` adds a section with the value each call returned, shortened to 200 characters. A call can simulate successfully and still return an error value early, which makes it look cheap: such a value is marked `⚠️ ERROR RETURNED`, or `⚠️ CONTAINS AN ERROR` when it is inside a vector or map. Core only displays values; it does not check them.
- `--show-state-changes` adds a section with the ledger entries each call creates, updates and deletes, and the size of each in bytes before and after (at most 50 entries per call). It comes from `stateChanges` in the simulation. A call that declares written entries while the server sends none shows as `not reported`.
- `--show-entry-types` adds a section that breaks each call's footprint entries down by type. `Read` counts every footprint entry (read-only and read-write), like `ReadEntries`; `Write` counts read-write entries, like `WriteEntries`. Each call ends with a `Total` row that equals its `ReadEntries` and `WriteEntries`, so the numbers always add up. The types are:
  - `persistent`: contract data in persistent storage, kept until deleted or archived.
  - `temporary`: contract data in temporary storage, which expires unless its TTL is extended.
  - `instance`: the contract's instance entry (code reference and instance storage), a persistent contract data key.
  - `code`: a deployed contract's WASM code entry.
  - `account`: a Stellar account entry.
  - `trustline`: an account's trustline entry.
  - `other`: any other ledger key (offers, data entries, claimable balances, liquidity pools, TTL, config settings, or an unknown key type); an unknown type is counted here and never fails the run.
- `--keep-going` measures the remaining calls after one that cannot be measured. The report shows the failed ones as `❗ NOT MEASURED`, stderr ends with a list of every failure, and the run still exits `2`. `--output-json` is not written, since a partial snapshot must not become a baseline, and with `--execute` nothing is submitted. When the RPC stops answering altogether, the run stops early without a report.

These sections change neither the snapshot nor the exit code. From a testnet run on 2026-12-18 (protocol 30) of `testdata/fixture.json`:

```markdown
| Function | Returned |
|----------|----------|
| balance_check | 100000000000 |
| transfer_to_contract | void |

| Function | Change | Entry | Before | After |
|----------|--------|-------|--------|-------|
| balance_check | none | — | — | — |
| transfer_to_contract | updated | account GAUCRY35HXVR46RCJVZ6TEDTWAKIAYEXBC25POJ4MPEPEBELU2RDCQJJ | 144 | 144 |
| transfer_to_contract | updated | persistent data \[Balance, CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC\] of CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC | 224 | 224 |
```

When a simulation fails, stderr also shows its diagnostic events in order, such as the failing contract, its error code and the values it reported. At most the last 20 are shown, each cut at 300 characters, and the output says when something was left out.

### Limiting the whole run (`--max-duration`)

`--max-duration` takes a duration such as `5m` and covers every network call of the run; without it (or at `0`) there is no limit. When time runs out, core exits `2`, says how many calls were measured and which one was in progress, and writes no snapshot. With `--execute`, transactions already submitted may still be applied, so the message says so and lists their hashes.

### Removing or renaming a function

A function removed from the fixture still shows as `🗑️ REMOVED` in the report, and the check stays green unless `--fail-on-removed` is set. With `--fail-on-removed`, an intended removal passes when its name is given with `--allow-removed` (the row reads `🗑️ REMOVED (allowed)`); a removal that fails the run reads `❌ REMOVED`. The flag works the same for `--fixture` and `--new`. An empty fixture, or one whose function names match nothing in the baseline, prints a warning on stderr and under the report table.

### Requests to the RPC

Core identifies itself to RPC providers with the User-Agent `soroban-budget-core/<version> (+https://github.com/BudgetGate/soroban-budget-core)`. It carries nothing about the user, repository or machine. `--user-agent-suffix` adds one validated token to it. The `cmd/genfixture` helper sends its own User-Agent too. Core sends only the JSON-RPC method names and parameters it needs: config setting keys for `getLedgerEntries`, `simulateTransaction` with the fixture or transaction XDR, `getNetwork`, `getVersionInfo`, and with `--execute` the account key, signed transaction and transaction hash. No other network calls are made except to the RPC URL you give.

### Measuring selected calls (`--only`, `--skip`)

With `--fixture`, `--only <pattern>` measures only the calls whose name matches the pattern, and `--skip <pattern>` leaves matching calls out. Repeat either flag to give several patterns. A pattern is a whole name or a simple pattern where `*` matches any run of characters and `?` one character (character classes such as `[0-9]` work too). When both flags are used, a call must match an `--only` pattern and no `--skip` pattern.

A call that is left out is not simulated, not executed, not shown in the report, and not shown as removed from the baseline. Every pattern must match at least one fixture call, and at least one call must be selected; otherwise the run exits `2` before simulating anything. A line under the report states how many fixture calls were measured and how many were skipped, for example:

```markdown
Measured 1 of 3 fixture calls; 2 skipped by --only/--skip.
```

A filtered run is partial, so `--only` and `--skip` cannot be combined with `--output-json`; core exits `2` instead of writing a snapshot that leaves calls out.

### Checking the setup first (`--dry-run`)

`--dry-run` checks every input that can be checked without simulating: the options and thresholds, the baseline and new snapshot files and their schema, the fixture JSON, duplicate names and `execute` fields, and with `--execute` that each call to be submitted is a valid transaction from the key in `BUDGET_GATE_SECRET_KEY`. It reads the same network caps a real run reads (only when a fixture run or cap warnings are enabled), then stops: it does not simulate or submit anything, and it does not write `--output-json`.

It prints the plan to stdout: the redacted RPC host and network, the number and names of fixture calls (or the snapshot being compared), what `--execute` would submit or skip, the output file that would be written, and every threshold in force. It exits `0` when the run could start and `2` when an input or check fails, with the error on stderr and nothing on stdout.

```bash
./budget-core --baseline snapshot.json --fixture fixture.json --dry-run
```

### RPC timeouts and retries

| Flag | Default | Effect |
|------|---------|--------|
| `--rpc-timeout` | `30s` | Time limit for one RPC request, including reading the response. Must be above `0`. All requests in a run share one HTTP client, so connections stay open and are reused. |
| `--rpc-retries` | `0` | Retry a read-only RPC request this many times after a network error from `client.Do` or HTTP `429`, `502`, `503` or `504`. Must not be negative. Waits grow exponentially from `1s` (capped at `30s`); a `429` with `Retry-After` waits as asked, up to `30s`. `sendTransaction` with `--execute` is never retried: a lost response does not mean the transaction was not accepted. Other HTTP statuses, JSON-RPC errors, simulation errors, decode errors and cancelled contexts are not retried. Each retry prints one line to stderr with the method, attempt and reason, never the full URL. `0` keeps one attempt per request. |

Config file example (`.budgetgate.json`):

```json
{
  "baseline": "baseline.json",
  "fixture": "fixture.json",
  "max-delta-pct": 5,
  "cap-warning-pct": 80
}
```

Precedence is flag, then config file, then default. An unknown key or a wrong value type exits `2` and names the key. The secret key is never read from the config file; if `rpc-url` in the file contains credentials, core warns and suggests `SOROBAN_RPC_URL`. When `.budgetgate.json` is picked up without `--config`, stderr says `Using config file .budgetgate.json`. Paths in the file are read relative to the current directory. A pull request can edit this file and loosen its own limits, so a CI check of pull requests should pass `--config` with a copy taken from the base branch.

### Executing the calls (`--execute`)

A simulation can succeed for a call that then fails on the network: the footprint and resources are fixed when the transaction is simulated, and the ledger can change before it is applied (a new ledger, a new timestamp, a call that ran just before). With `--execute`, core measures every fixture call first, exactly as without the flag, and then submits each call in fixture order and waits for the result:

- The key comes from the `BUDGET_GATE_SECRET_KEY` environment variable, never a flag, and must be the source account of the fixture's transactions.
- A call that other accounts must approve needs their secret keys in `BUDGET_GATE_AUTH_KEYS`, separated by commas or whitespace (never a flag, never printed). Each key signs the authorization entries of its own address, and the call is simulated again with the signatures before it is submitted. Without a matching key the call shows as `➖ NOT RUN` with every address it still needs. Contract addresses, delegated signatures and accounts that need more than one signature are not supported.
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
**2 failed · 1 not run · 2 ran** (5 calls)

| Function | Execution |
|----------|-----------|
| transfer | ❌ FAILED: Trapped: Storage(ExceededLimit) breaking the footprint (tx `8236922d5c6a`) |
| delegate | ➖ NOT RUN: needs a signature from GDEAT5FMUVHJ3CPZHIWJKNDMIIJXTHWA3Z72F5TOUBKRDMTE2A4E22CH |

<details>
<summary>Ran (2 calls)</summary>

| Function | Execution |
|----------|-----------|
| mint | ✅ RAN: SUCCESS (tx `9a655ce0f3c7`) |
| get_votes | ✅ RAN: SUCCESS (tx `cfd493bca0dc`) |

</details>
```

That is the failure OpenZeppelin fixed in #994 (issue #991: a vote checkpoint's storage key depends on the ledger the call lands in). With #994 applied, the same fixture runs every call and exits `0`.

#### Executed cost next to the simulated cost

The execution table also shows the CPU instructions the network reported for the executed call, the difference from the simulated figure in the report, and the memory in bytes, which a simulation does not give. They come from the transaction's `core_metrics` events (`cpu_insn`, `mem_byte`); a figure the RPC does not return shows as `not reported`. A failed call stopped early, so its CPU is not compared. These figures are for information only: the comparison, the snapshot and the exit code use simulated values.

From a run on a throwaway testnet contract (2026-12-18, protocol 30); `both` and `transfer_from_other` were approved by a second account:

| Function | Simulated CPU | Executed CPU | vs Simulated CPU | Memory (bytes) |
|---|---|---|---|---|
| typed | 275352 | 275976 | +624 (+0.23%) | 1133236 |
| both | 1177257 | 1155545 | -21712 (-1.84%) | 1151106 |
| transfer_from_other | 996584 | 967500 | -29084 (-2.92%) | 52123 |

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

`budget-core --help` (or `-h`) prints a description, three examples that work, every flag in groups (inputs, thresholds, network, output, execution), the exit codes and the environment variables, in under 80 columns and without colour. It goes to stdout and exits `0`. After a usage error core prints the error to stderr and exits `2`; a misspelt flag names the closest real one, and all problems with the options are listed in one message. The text is generated from the flag definitions, and a test fails when a flag is missing from the groups or from this README. The flags not described elsewhere in this file: `--baseline` (optional; without it every function is compared as new), `--new`, `--fixture` (give only one of `--new` or `--fixture`), `--output-json`, `--output-report-json`, `--show-caps`, `--show-footprint`, `--rpc-timeout`, `--rpc-retries`, `--sort`, `--top`, `--commit-sha`, `--rpc-url`, `--version`, `--verbose` and `--quiet` (see below). `--quiet` leaves out the progress lines on stderr (reading the caps, simulating, `Measuring`/`Measured`, `No --baseline`, the config file found, submitting and waiting with `--execute`); warnings, errors, the `Failing:` summary and execution results are still printed. `--verbose` adds one line on stderr per RPC request, with the method, the RPC's host, the duration and the ledger it reported, for example `RPC simulateTransaction to soroban-testnet.stellar.org: 261ms, latest ledger 6368005`; it never prints the URL's path or query, a request or response body, or a key. With `--version`, `--verbose` instead adds the Go version, the platform and the commit. Giving both exits `2`. The report on stdout, the files written and the exit code are the same in all three modes. The ASCII mode can also be turned on with the `BUDGET_GATE_ASCII` environment variable (`1`, `true`, `yes` or `on`); the flag wins when given.

### Troubleshooting RPC errors

Every answer from the RPC is checked before core uses it. A message such as `getNetwork: unusable response from rpc.example.com: ...` quotes a short piece of what the server sent, names the method and the host, and never prints the rest of the URL (it may hold an API key). The run exits `2`. The three most likely causes:

1. **A proxy, gateway or rate limiter answers instead of the RPC.** The response is an HTML page, an empty body, or cut off in the middle. Check the status page of your provider, your plan's request limits, and whether a corporate proxy sits in the way.
2. **The URL is not a Soroban RPC endpoint.** The server answers `{}`, plain text such as `Unsupported path`, or a response to another request (a different `id`). Check the URL's path (some providers need one) and that it is the JSON-RPC endpoint, not a Horizon or website address.
3. **The server software does not match the network.** An old or non-standard RPC may answer with another `jsonrpc` version or leave out fields core needs (`transactionData`, `minResourceFee`, `latestLedger`). The report footer names the RPC server version when the server reports it, and on a failed run it is printed on stderr; compare it with a public endpoint such as `https://soroban-testnet.stellar.org`.

### Failed simulations

When a simulation fails for a reason core recognises, the error is followed by one `Hint:` line. The network's own text is always kept, and an unknown failure is printed without a guess. Hints cover a missing account, a contract that is not on this network, a value of the wrong type, a missing authorization and a contract panic. The network reports a panic and an argument the contract cannot decode in the same way, so that hint names both.

### Network caps

The caps are read from the network on every run, from `--rpc-url`, so they match that network and its current protocol version. Nothing is hardcoded. The report ends with the protocol version, the ledger they came from and a `Limits:` line with the five values. `--show-caps` prints just the network, protocol version, ledger and limits from the RPC and exits `0`; it works alone and rejects `--baseline`, `--new` and `--fixture`.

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

### Contract TTL warnings (`--ttl-warning-ledgers`)

After a fixture run core checks the live-until ledger of every contract instance and wasm the measured calls touch. When one has `--ttl-warning-ledgers` or fewer ledgers left (the default `120960`, about seven days at 5 seconds per ledger, testnet's minimum persistent TTL; `0` disables the check), it prints a warning on stderr with how many ledgers remain, roughly how long that is, and the `stellar contract extend` command for the instance or wasm hash. Expired entries also get the matching `stellar contract restore` command. The check never changes the report on stdout or the exit code, and a lookup that fails is a warning on stderr too, since the measurement itself succeeded.

### Example Output

Output of the example above on 2026-10-27 (exit code 0; the costs had not changed since the snapshot was taken):

```markdown
**Baseline:** commit not recorded, network testnet, measured 2026-10-26T23:21:33Z (2 functions)
**New snapshot:** commit not recorded, network testnet, measured 2026-10-26T23:21:33Z (2 functions)
**Core:** dev · protocol 29

**No changes · 2 unchanged** (2 functions)

<details>
<summary>Unchanged (10 rows)</summary>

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

</details>

% of Cap uses the network's per-transaction limits at protocol 29, ledger 6372492.
Limits: CPUInstructions 400000000, ReadBytes 200000, WriteBytes 132096, ReadEntries 400, WriteEntries 200.

Limits in force: --max-delta-pct 10%, --max-cpu-increase off, --max-read-bytes-increase off, --max-write-bytes-increase off, --max-read-entries-increase off, --max-write-entries-increase off, --cap-warning-pct 80%, --fail-on-cap-warning off.
```

The report starts with a header that names the baseline and the new snapshot: short commit, network, measured time in UTC and function count, plus the core and protocol versions. Missing metadata says `not recorded`. The header warns when the two networks differ or the snapshots were measured more than 7 days apart. The summary line counts functions, and rows that need attention (regression, cap warning, new, removed, not reported) come first in the main table. Rows with status `✅ OK` are folded into `<details>`; `--full-table` prints them in one table for places that do not render HTML. The notes under the table (network limits, a baseline from another network, repeated names) are never folded. A row turns `❌ REGRESSION` when a metric breaks its percentage or absolute limit, and the CLI then exits `1`. When a metric rises from a baseline of `0` there is no percentage to report, so `% Change` shows `from 0`; the row is still a regression whenever the rise exceeds `--max-delta-pct` or an absolute limit. Function names are escaped in the table (`|`, line breaks, HTML, `[`, `]` and backticks), so a name from a fixture cannot add rows, links or images to a PR comment. If the baseline was measured on a different network than the new snapshot (both snapshots' `network`), every function is compared as new, with a note under the table and a warning on stderr. All statuses, including `🆕 NEW` and `🗑️ REMOVED` functions, are listed in the [report reference](https://budgetgate.github.io/docs/core/api-reference#report).

Under the table, `Regression reasons:` names every limit a row broke, and `Cap warnings:` names the network limit that is close and how much room is left. A metric that breaks both limits shows both, for example `+375.00% > 10% (--max-delta-pct); +300 > 100 (--max-write-bytes-increase)`. The other forms are `+53.99% > 10% (--max-delta-pct)` for a percentage limit, `+500 > 100 (--max-cpu-increase)` for an absolute limit, and `rose from 0, above --max-delta-pct 10%` when the baseline was `0`. The same reasons are printed on stderr next to the exit code, so a CI log explains the failure without the report. A failed call with `--execute` is listed separately as `Failing: a fixture call failed when executed.` and is not mixed up with a cost limit. The report ends with `Limits in force:`, listing every threshold used for that run.

### Sorting and limiting the report

`--sort fixture|severity|change` sets the order of functions in the table (default `fixture`, unchanged). All rows of one function stay together, and ties keep fixture order. The order is stable and deterministic.

- `severity`: functions with the worst row first: regression, cap warning, new, removed, not reported, OK. A function with a cap warning counts by its cap warning even when it is also new; regression outranks cap warning.
- `change`: functions with the largest measured rise first. A rise from zero (`from 0`) sorts above every percentage, then measured changes sort by highest `% Change` down to the largest drop. Functions with no measured change (new, removed or not reported) follow in fixture order.

`--top <n>` keeps only the first `n` functions in that order and prints a line saying how many were left out. The exit code, regression check and cap-warning check always use every function. The `--execute` table follows the same order and the same `--top` limit. A negative `--top`, or an unknown `--sort` value, exits `2`. When a metric rises from a baseline of `0` there is no percentage to report, so `% Change` shows `from 0`; the row is still a regression whenever the rise exceeds `--max-delta-pct` or an absolute limit. Function names are escaped in the table (`|`, line breaks, HTML, `[`, `]` and backticks), so a name from a fixture cannot add rows, links or images to a PR comment. If the baseline was measured on a different network than the new snapshot (both snapshots' `network`), every function is compared as new, with a note under the table and a warning on stderr. All statuses, including `🆕 NEW` and `🗑️ REMOVED` functions, are listed in the [report reference](https://budgetgate.github.io/docs/core/api-reference#report).
### Standard input and pipes

`--baseline -`, `--new -` and `--fixture -` read from standard input instead of a file. Standard input can be used only once in a run; using `-` for two inputs exits `2`. A UTF-8 byte order mark is accepted (PowerShell can add one), input over 16 MiB is rejected, and empty input gives a clear error. When standard input is a terminal, core prints that it is waiting. Ctrl-C stops the read with exit `2`. Two real pipelines:

```bash
# Filter a fixture before measuring it
jq 'map(select(.name == "bump"))' fixture.json | ./budget-core --baseline snapshot.json --fixture -

# Measure and save the snapshot, passing a generated fixture straight in
go run ./cmd/genfixture | ./budget-core --baseline empty.json --fixture - --output-json baseline.json
```

`--output-json -` writes the snapshot JSON to standard output. The Markdown report goes to standard error in that mode, so the snapshot and the report never mix. In every other mode standard output carries only the Markdown report.

### Ledger footprint (`--show-footprint`)

With `--fixture`, `--show-footprint` adds a section after the report listing every ledger entry each measured call touches, in fixture order, separated into `read-only` and `read-write`. Entries are shown in readable form: contracts and their storage keys, contract code hashes, accounts and trustlines. A contract's storage key comes from the contract data, so it is escaped for Markdown like a function name; a long key keeps its start and adds a SHA-256 digest of the full key, so two keys that look alike at the start are still distinguishable. The values come from the simulation's `transactionData` footprint, so they describe the state the call was simulated against. The snapshot (`--output-json`) does not record the footprint and `--new` comparisons have none, so `--show-footprint` requires `--fixture` and exits `2` otherwise.

### Statuses and ASCII mode

Functions are matched with the baseline by name. When a function's `fixture_id` differs from the baseline's (both non-empty), core still compares it, but warns on stderr and adds a note under the table: the fixture's author marked it as another call, so a cost change may come from the call and not from the contract. Only editing `fixture_id` in the fixture changes it; a redeployed contract or other arguments do not. Check that the new call is the intended one, then update the baseline. More than five such functions get one summary line. The exit code does not change. See `SCHEMA.md`.

The status column can be `✅ OK`, `❌ REGRESSION`, `⚠️ WARNING` (a rise above the warning limits but still allowed), `📉 IMPROVED` (a fall of at least `--improvement-pct`, or at least a per-metric `--min-*-decrease`), `⚠️ CAP WARNING`, `🆕 NEW`, `🗑️ REMOVED`, or `➖ NOT REPORTED`. Problems combine with ` & ` on the same row, in that order of severity: an improvement never hides a cap warning, and a regression never hides one either.

When a function improves and none got worse, the report suggests a command that saves the new snapshot over the baseline, so the gain is protected. The hint is text only: core never changes a file here. stderr has a closing line with the number of improved functions, and another with the number of warning rows when there are any.

With `--ascii` (or `BUDGET_GATE_ASCII=1`, if the flag is not given), statuses use plain words (`OK`, `REGRESSION`, `WARNING`, `IMPROVED`, `CAP WARNING`, `NEW`, `REMOVED`, `NOT REPORTED`, `NOT MEASURED`, `RAN`, `FAILED`, `NOT RUN`), the removed-row dash is `-`, the truncation suffix is `...`, and the tables are padded so their columns line up when read as plain text. Non-ASCII text in a function name, network name or error message is written as `\uXXXX` (or `\UXXXXXXXX`), which keeps it ASCII and still distinguishable; all of stdout and stderr is ASCII in this mode when the input is ASCII. Emoji output is the default and is byte-for-byte unchanged without the flag or variable. In ASCII mode every row is in one table, as with `--full-table`, since plain text has no `<details>`; the summary line separates its counts with commas, and a function judged with `--thresholds` overrides is marked `*` instead of `†`.

### Catching slow growth (`--reference`)

A baseline that is refreshed on every merge lets a cost creep up in steps that each stay under `--max-delta-pct`. `--reference <snapshot>` adds a section, "Change since the reference", that compares the new snapshot with an older one, such as the snapshot of the last release. It names the reference's commit and measurement time, and lists the functions the reference does not have. The section is informational unless `--max-reference-delta-pct` is above `0`: then a metric that rose by more than that percentage since the reference exits `1`, with a `Failing:` line on stderr. A reference from another network is compared as new, with a note, following the rule for baselines. `--only` and `--skip` apply to the reference too.

```bash
./budget-core --baseline baseline.json --reference v0.3.0.json --max-reference-delta-pct 25 --fixture fixture.json
```

### Offline commands (`validate`, `merge`, `history`, `show`, `migrate`, `inspect`)

```bash
# Check that snapshot files are valid (offline, reports every problem).
budget-core validate snapshot.json [other.json...]

# Merge snapshots from parallel jobs into one (offline).
budget-core merge a.json b.json --output merged.json
budget-core merge a.json b.json --output merged.json --prefix

# Keep a local cost history (offline, atomic write).
budget-core history append --history history.json snapshot.json
budget-core history append --history history.json snapshot.json --limit 200

# Summarise a history file (offline).
budget-core history report history.json
budget-core history report history.json --since 2026-01-01
```

`validate` exits `2` when any file is invalid. `merge` exits `2` on conflicting inputs. `history append` refuses to overwrite an invalid history file. `history report` exits `2` when `--since` matches no snapshot or the range spans networks.

- `budget-core show <snapshot.json> [--sort name|metric]` prints a snapshot's metadata and one row per function with every metric. Unknown values say `not reported`; a stored cap share of `0` from an old snapshot says `not recorded`. `--sort` takes `name` (the default, alphabetical) or a metric (`cpu_instructions`, `memory_bytes`, `read_bytes`, `write_bytes`, `read_entries`, `write_entries`, `pct_of_network_cap`), highest first, with unknown values last. Function names are escaped as in the report.
- `budget-core migrate <snapshot.json|history.json> --output <file>` upgrades a schema `1.0` snapshot, or a history file with a `snapshots` array, to `2.0`. Missing entry counts stay `null` (unknown); nothing is estimated. It warns that old `cpu_instructions` include the RPC's simulation padding and are not comparable with `2.0` values. A snapshot already at `2.0` is copied unchanged, with a note. `--output -` writes to standard output.
- `budget-core inspect <fixture.json>` decodes a fixture into readable calls: each entry's name, source account, contract, function, arguments and number of auth entries. Addresses, integers, symbols, strings, bytes, booleans, vectors and maps are readable. It needs no network and never signs. An entry that cannot be decoded is reported, the rest are still shown, and the exit code is `2`.

### Accepting a regression for chosen functions (`accept`)

`budget-core accept --baseline b.json --new n.json --only transfer --output b.json` writes a baseline where only the functions named with `--only` (repeat it for several) take their values from the new snapshot; every other function keeps its baseline values. It prints the old and new CPU, read bytes and write bytes of each accepted function on stderr. Both snapshots must be from the same network and use the same supported `schema_version`; an unknown name exits `2` and lists the close ones. Since the result mixes two measurements, `generated_at` and, when the new snapshot has one, `commit_sha` are taken from the new snapshot. Nothing is measured, so no RPC is needed.

### Files core writes

`--output-json` and `--output-report-json` are written atomically: core writes a temporary file next to it, flushes it to disk and renames it over the target, so an interrupted run or a full disk leaves the old file whole, and no temporary file behind. Missing folders in the path are created. The file ends with a newline, keeps the permissions of the file it replaces (a new file gets `0644` less the umask, as before), and two runs writing the same path leave one complete file. A path that is a folder, a read-only file or a disk that fills up exits `2` with a message naming the path and the cause. The tests run on Windows in the `Windows tests` workflow. With `--output-json -`, the snapshot goes to standard output and the report goes to standard error.

`--output-report-json <path>` writes the diff as versioned JSON (`schema_version` `1.0`) for tools that would otherwise parse the Markdown table. It is a separate contract from the snapshot schema; see [Report Schema (Output)](./SCHEMA.md#report-schema-output). It can be used together with `--output-json`.

`--output-report-csv` (`<path>`) writes the diff as CSV (`function,metric,baseline,new,delta,change_pct,cap_pct,status`) using plain status words (`OK`, `REGRESSION`, `WARNING`, `IMPROVED`, `CAP WARNING`, `NEW`, `REMOVED`, `REMOVED (allowed)`, `REMOVED (failing)`, `NOT REPORTED`, `NOT MEASURED`).

`--output-junit` (`<path>`) writes a JUnit XML report (`<testsuites>` / `<testsuite>` / `<testcase>`) where regressions are `<failure>` elements and unreported metrics are `<skipped>`.

`--output-report-html` (`<path>`) writes a self-contained HTML report with inline CSS (light and dark mode) and escaped values.

`--layout` (`full|compact`, default `full`) switches between one row per metric (`full`) and one row per function (`compact`).

## Reference Tables

### Flags Reference

| Flag | Default | Effect |
|------|---------|--------|
| `--max-delta-pct` | `10` | Regression when a metric rises by more than this percentage. |
| `--max-cpu-increase` | `0` | Regression when CPU instructions rise by more than this many. |
| `--ceiling-cpu`, `--ceiling-read-bytes`, `--ceiling-write-bytes`, `--ceiling-read-entries`, `--ceiling-write-entries` | `0` | Regression when the new value exceeds this absolute ceiling, regardless of baseline (`0` disables). |
| `--max-read-bytes-increase` | `0` | Same for read bytes. |
| `--max-write-bytes-increase` | `0` | Same for write bytes. |
| `--max-read-entries-increase` | `0` | Same for read entries. |
| `--max-write-entries-increase` | `0` | Same for write entries. |
| `--min-cpu-increase`, `--min-read-bytes-increase`, `--min-write-bytes-increase`, `--min-read-entries-increase`, `--min-write-entries-increase` | `0` | Rise at or below this many is not a percentage regression (absolute limits still apply). |
| `--cap-warning-pct` | `80` | `⚠️ CAP WARNING` when a metric is above this percentage of the network's per-transaction cap. |
| `--cap-warning` | none | Override `--cap-warning-pct` for one metric as `Metric=percentage` (repeatable); `0` turns the warning off for that metric only. Valid metrics: `CPUInstructions`, `ReadBytes`, `WriteBytes`, `ReadEntries`, `WriteEntries`. An unknown metric exits `2` and lists the valid names. |
| `--fail-on-cap-warning` | off | Exit `1` when any metric has a cap warning. Without it, a warning never fails the run. Needs `--cap-warning-pct` above `0`. |
| `--explain` | off | Explain only the metrics that regressed or had a cap warning, with docs links. |
| `--budget` | none | Path to a per-function absolute budget JSON file (`SCHEMA.md`). |
| `--format` | `markdown` | Report output format: `markdown` or `text` (aligned terminal table). |
| `--template` | none | Path to a Go `text/template` file for custom report rendering (use `markdownEscape` for Markdown cells). |

### Exit Codes Reference

| Code | Meaning |
|------|---------|
| `0` | No regression. Also `-h`. |
| `1` | At least one metric regressed, a warning with `--fail-on-warning`, a cap warning with `--fail-on-cap-warning`, a function removed with `--fail-on-removed` (unless allowed), or a call failed on the network with `--execute`. |
| `2` | The run could not compare: bad or missing flags (including both `--new` and `--fixture`, a `--rpc-url` without an `http`/`https` scheme, `--inclusion-fee` outside 100 to 4294967295, `--inclusion-fee` and `--max-total-fee` without `--execute`, or an `--only`/`--skip` pattern that matches nothing, is malformed, or leaves no calls), an RPC response that does not answer the request, unreadable or invalid files, an unsupported `schema_version`, a fixture or `--new` snapshot that repeats a function name, an RPC failure, a call whose simulation would restore archived contract state (its cost would not be the call's own), a `--output-json` or `--output-report-json` file that could not be written, an interrupted run (Ctrl-C), or, with `--execute`, a missing or invalid key, a fixture transaction from another account, the public network, or a call that could not be submitted or was not applied in time. |

Every message behind exit code `2` that a normal run can print, with its cause and fix, is in [TROUBLESHOOTING.md](TROUBLESHOOTING.md).

stdout carries only the Markdown report, so it can be redirected or posted as-is, except with `--output-json -` where stdout carries the snapshot JSON and the report goes to stderr. Usage, progress and error messages go to stderr; on an error, stdout is empty, except when only writing `--output-json` or `--output-report-json` failed: the report is printed first, then the run exits `2`, and except with `--keep-going`, which reports the calls that worked.

## Contributing

- **Development & Testing:**
  ```bash
  gofmt -l .        # must print nothing
  go vet ./...
  go test ./...     # no network access needed
  go test -tags testnet -run TestLive ./...   # live against testnet (network needed)
  ```
- See [`CONTRIBUTING.md`](./CONTRIBUTING.md) before opening a pull request.
- **JSON Schema:** The tool expects snapshots to follow a specific JSON schema. See the [`SCHEMA.md`](./SCHEMA.md) file for the exact data structure required.
- **Architecture & History:** How core fits with the Action and the dashboard, how it measures, and why: [`ARCHITECTURE.md`](./ARCHITECTURE.md). Changes per release: [`CHANGELOG.md`](./CHANGELOG.md).

- **Integration:** This core binary is designed to be used independently or wrapped by our GitHub Action (`soroban-budget-action`) for seamless CI/CD integration. For other systems, [examples/ci/](./examples/ci) has configurations for GitLab CI, CircleCI and Jenkins (see [examples/README.md](./examples/README.md#other-ci-systems-gitlab-ci-circleci-jenkins)).
- **Community:** Questions and ideas: [GitHub Discussions](https://github.com/BudgetGate/soroban-budget-core/discussions). Contributions are welcome; see [`CONTRIBUTING.md`](./CONTRIBUTING.md) and the [open issues](https://github.com/BudgetGate/soroban-budget-core/issues).
- **Security:** Report vulnerabilities privately; see [`SECURITY.md`](./SECURITY.md).


## Setup calls change ledger state

`--setup` takes a fixture file and submits its calls in order, waiting for each, before any measurement starts. It requires `BUDGET_GATE_SECRET_KEY`, refuses the public network, exits `2` naming the call when setup fails, and keeps setup calls out of the snapshot. **The ledger state stays changed after the run** until you restore it or redeploy the contract.

## Contract wasm size and setup

`--show-wasm-size` (or its alias `--show-contract-size`) adds an informational report section listing each distinct contract invoked by the fixture once, with its live wasm code size and share of the network's live maximum contract size. Built-in asset contracts are shown as having no wasm, not as an error. `--fail-on-wasm-size` is the explicit opt-in that changes the exit code when a contract's wasm exceeds the live limit. Both flags require `--fixture`.

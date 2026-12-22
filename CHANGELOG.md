# Changelog

All notable changes to `soroban-budget-core`. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and releases are exact tags ([releases](https://github.com/BudgetGate/soroban-budget-core/releases)). Each release ships static binaries for Linux, macOS and Windows on x86-64 and arm64 (from v0.2.2) with one `SHA256SUMS`, and build provenance attestations (from v0.2.4).

## [Unreleased]

### Added
- Ready-to-use CI examples for GitLab CI, CircleCI and Jenkins in `examples/ci/`, with a shared install-and-compare script that verifies the release checksum (#197).
- `--thresholds <file>`: per-function threshold overrides, with strict validation and `†` markers in the report (#52).
- Fixture runs print per-entry progress and timing on stderr, including repeated simulations and the `--execute` phase (#56).
- `--sim-concurrency` (1 to 8, default 1): measure fixture entries concurrently while keeping snapshot and report order equal to fixture order (#72).
- Build-tagged live testnet integration tests (`go test -tags testnet -run TestLive ./...`, #71).
- `--ttl-warning-ledgers`: with `--fixture`, warns on stderr when a measured call touches a contract instance or wasm that expires within this many ledgers (default 120,960, about seven days at 5 s per ledger; 0 disables), with ledgers left, an approximate duration, and the `stellar contract extend` (and, when expired, `stellar contract restore`) commands. Lookup failures are warnings too and never change the exit code or stdout report.
- `--max-duration` limits the whole run. When time runs out, core exits `2`, names the call in progress and writes no snapshot (#159).
- Fixture reports show each call's disk-read entries (classic entries plus archived Soroban entries, CAP-0066) and their share of the network's `TxMaxDiskReadEntries` limit, read live, in an informational section after the limits. The snapshot schema is unchanged (#174).
- A `Hint:` line after common simulation failures: missing account, contract not found, wrong argument type, missing authorization, contract panic (#163).
- `--execute` signs for other accounts with the keys in `BUDGET_GATE_AUTH_KEYS` (#167).
- `--stale-baseline-pct` and `--fail-on-stale-baseline`: a note, and optionally exit `1`, when a function costs much less than its baseline (#181).
- `budget-core accept`: copy chosen functions from a new snapshot into the baseline (#179).
- `--reference` and `--max-reference-delta-pct`: compare with an older snapshot as well, to catch slow growth (#180).
- `--config <file>`: read options from a JSON file whose keys are flag names; `.budgetgate.json` in the current directory is used when present (#135).
- `--fixture` can be repeated and takes glob patterns, so several fixture files are measured in one run; a name in two files exits `2` and names both (#148).
- A fixture entry can describe its call in plain JSON (`contract`, `function`, typed `args`, `source`) instead of `xdr`; the fixture schema is `1.1`. `budget-core scaffold --contract C...` writes a fixture skeleton from a deployed contract's spec. `SOROBAN_RPC_HEADERS` sends custom HTTP headers to the RPC, never printed and dropped on a redirect to another host. A `Local network check` workflow measures counter v1 and v2 on a local quickstart network (#145, #146, #155, #156).
- `budget-core doctor` checks an RPC and a fixture's accounts and contracts; `--fallback-rpc-url` tries extra RPCs on the same network and restarts measurement on the one it switches to; `--rpc-rps` limits the request rate; a local quickstart network is recorded as `local` (#152, #154, #157, #158).
- `budget-core show` prints one snapshot as a table, `migrate` upgrades a `1.0` snapshot or history file to `2.0` with a warning that old CPU values include padding, and `inspect` decodes a fixture's calls; all three work offline (#138, #143, #144).
- Offline commands: `budget-core validate` checks snapshot files with the parser a run uses, `merge` joins snapshots from parallel jobs, and `history append` / `history report` keep and summarise a local history in the dashboard's format (#136, #137, #139, #140).
- Function names and messages in the report no longer become GitHub mentions or links: `@user`, `@org/team`, `#123`, `GH-123`, `www.` and `scheme://` text is broken up with `<span>` and shows as typed (#177).
- The execution table shows the executed CPU, its difference from the simulation, and the memory, from the transaction's `core_metrics` events (#168).
- `--show-footprint`: with `--fixture`, adds a section after the report listing the read-only and read-write ledger entries each measured call touches, in readable form, escaped for Markdown, with long keys shortened by a digest so they cannot collide.
- `--inclusion-fee` (stroops, default `100`, at most `4294967295`) and `--max-total-fee` for `--execute`; each executed call shows the fee charged next to the highest fee offered, and an account that cannot pay gets the balance that is needed in the message.
- The report footer names the RPC server version from `getVersionInfo` when the server reports it, and says when the server software is built for another protocol than the limits came from. A failed run prints the version on stderr.
- Benchmarks for `CompareSnapshots`, `FormatDiffs` and `ParseSnapshot`.
- When a simulation fails, stderr shows its diagnostic events in order, for example which contract failed and with what values (the last 20, each shortened to 300 characters) (#164).
- `--keep-going` measures the remaining calls after one that cannot be measured, shows the failed ones as `❗ NOT MEASURED`, lists every error and exits `2`. `--output-json` is not written and nothing is executed. It stops early when the RPC no longer answers (#165).
- `--show-results` adds a section with the value each measured call returned; error values are marked (#172).
- `--show-state-changes` adds a section with the ledger entries each call creates, updates and deletes, with their sizes before and after (#173).
- `--only` and `--skip` (repeatable names or simple `*`/`?`/`[...]` patterns) with `--fixture` measure only the selected calls; filtered calls are omitted from the report and never shown as removed, a line under the report gives measured and skipped counts, and `--output-json` is refused because the snapshot would be partial. A malformed or unmatched pattern, or a selection that leaves no calls, exits `2`.
- `--dry-run`: checks all inputs that need no simulation, reads network caps as a real run does, then prints the plan (call count, redacted RPC host, thresholds in force and output files) without simulating, submitting or writing any file; with `--execute` it reports a key that does not match a fixture transaction's source account. Exits `0` when the run could start and `2` otherwise.
- `--show-entry-types` adds a section that breaks each measured call's footprint entries down by storage and ledger key type (persistent, temporary, instance, code, account, trustline, other), with totals that equal its read and write entry counts (#132).

### Changed
- Every RPC response is checked once, for every method: an empty body, an HTML page, a cut-off response, a wrong `jsonrpc` version, an `id` that is not the request's, or neither `result` nor `error` exits `2` with a message naming the method and host. A simulation that lacks `transactionData`, `minResourceFee` or `latestLedger` is an error.
- `FormatDiffs` builds the report in a `strings.Builder` instead of copying it for every row; the output is byte for byte the same.

## [v0.2.8] - 2026-12-16

### Changed
- Built with Go 1.26.12 for GO-2026-7049, GO-2026-7051 and GO-2026-7052 in `net/http` (#103). Measurements and flags are the same as in v0.2.7.

## [v0.2.7] - 2026-12-04

### Fixed
- A call whose cost moves with the ledger (for example OpenZeppelin's `fungible-votes`) could fail measurement with exit code `2` when a ledger closed between core's two leeway simulations. Core now compares the two responses' `latestLedger` and repeats the pair, up to three times (#100).

## [v0.2.6] - 2026-12-02

### Added
- `--execute`: after measuring, submit each fixture call signed with the key in `BUDGET_GATE_SECRET_KEY` and exit `1` when one fails on the network. Catches calls that simulate cleanly but fail when applied. Refused on the public network (#98).

### Changed
- Built with Go 1.26.11 for GO-2026-6859 in `net/http` (#99).
- `go-stellar-sdk` v0.9.0.

### Fixed
- Function names are escaped in the Markdown report, so a fixture cannot add rows, links, HTML or a fake status to a PR comment (#93).
- A baseline measured on another network is compared as new, with a note, instead of being compared with this network's costs (#93).
- `NaN` and infinite thresholds exit `2`; `NaN` used to turn the check off silently (#93).
- RPC responses are read up to 16 MiB (#93).

## [v0.2.5] - 2026-11-06

### Added
- `--version` (#82).
- `--rpc-url` defaults to `SOROBAN_RPC_URL` when it is set; messages show only the URL's scheme and host, so an API key in it is never printed (#81).

### Changed
- `% Change` shows `from 0` for a rise from a zero baseline (#75).

## [v0.2.4] - 2026-11-06

### Fixed
- A fixture call whose simulation would restore archived contract state exits `2`; its figures included the restore and showed as a false regression (#79).
- `klauspost/compress` v1.20.2.

## [v0.2.3] - 2026-10-29

### Fixed
- A fixture or `--new` snapshot that repeats a function name exits `2`; a baseline that repeats one compares those functions as new with a warning (#45).

## [v0.2.2] - 2026-10-29

### Added
- Binaries for Linux, macOS and Windows on x86-64 and arm64, each smoke-tested on its own runner before publishing (#39).

## [v0.2.1] - 2026-10-29

### Security
- Built with Go 1.26.10, which fixes standard-library vulnerabilities reachable from core in v0.2.0 (#34).

## [v0.2.0] - 2026-10-27

First release: measures each fixture call with `simulateTransaction` (CPU instructions without the RPC's padding, read and write bytes, read and write footprint entries), compares against a baseline snapshot (schema `2.0`) with percentage and absolute thresholds, reads network limits live for `% of Cap` warnings, and prints a Markdown report. Exit codes `0` pass, `1` regression, `2` error. Linux x86-64 binary only.

[v0.2.8]: https://github.com/BudgetGate/soroban-budget-core/releases/tag/v0.2.8
[v0.2.7]: https://github.com/BudgetGate/soroban-budget-core/releases/tag/v0.2.7
[v0.2.6]: https://github.com/BudgetGate/soroban-budget-core/releases/tag/v0.2.6
[v0.2.5]: https://github.com/BudgetGate/soroban-budget-core/releases/tag/v0.2.5
[v0.2.4]: https://github.com/BudgetGate/soroban-budget-core/releases/tag/v0.2.4
[v0.2.3]: https://github.com/BudgetGate/soroban-budget-core/releases/tag/v0.2.3
[v0.2.2]: https://github.com/BudgetGate/soroban-budget-core/releases/tag/v0.2.2
[v0.2.1]: https://github.com/BudgetGate/soroban-budget-core/releases/tag/v0.2.1
[v0.2.0]: https://github.com/BudgetGate/soroban-budget-core/releases/tag/v0.2.0

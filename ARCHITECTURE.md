# Architecture

Budget Gate checks that a Soroban contract's resource cost has not gone up too much in a pull request. This repository is its engine. User documentation is at [budgetgate.github.io/docs](https://budgetgate.github.io/docs/).

## The system

```
 your repo's workflow                         Soroban RPC (testnet by default)
 ┌──────────────────────────┐                 ┌──────────────────────────┐
 │ build-fixture.sh          │  deploy, fund   │ simulateTransaction      │
 │  (Action example)         ├────────────────►│ getLedgerEntries         │
 │  writes fixture.json      │                 │ getNetwork               │
 └────────────┬─────────────┘                 │ sendTransaction (opt-in) │
              │ fixture.json                   │ getTransaction  (opt-in) │
              ▼                                └────────────▲─────────────┘
 ┌──────────────────────────┐   runs, reads exit code       │
 │ soroban-budget-action     ├──────────┐                    │
 │  baseline from cache,     │          ▼                    │
 │  PR comment, job summary, │   ┌──────────────────────┐    │
 │  history.json branch      │   │ soroban-budget-core   ├────┘
 └────────────┬─────────────┘   │  (this repo)          │
              │ history.json     │  snapshot + report    │
              ▼                  └──────────────────────┘
 ┌──────────────────────────┐
 │ soroban-budget-dashboard  │  charts the history in the browser, no backend
 └──────────────────────────┘
```

- **[soroban-budget-core](https://github.com/BudgetGate/soroban-budget-core)** (Go CLI): measures, compares and reports. Owns the snapshot format ([SCHEMA.md](./SCHEMA.md)). It knows nothing about GitHub and runs anywhere.
- **[soroban-budget-action](https://github.com/BudgetGate/soroban-budget-action)** (TypeScript): downloads a checksum-verified core release, keeps the baseline in the Actions cache, posts one PR comment, and optionally appends each default-branch snapshot to `history.json`.
- **[soroban-budget-dashboard](https://github.com/BudgetGate/soroban-budget-dashboard)** (React): reads `history.json` from a public raw URL and charts it.

Dependencies run one way: core → action and core → dashboard. The action and the dashboard never depend on each other, and core references neither.

## Data flow in core

1. **Inputs.** A baseline snapshot (`--baseline`) and either a fixture of unsigned transaction envelopes (`--fixture`) or an existing snapshot (`--new`).
2. **Network limits** (`caps.go`). One `getLedgerEntries` call for the per-transaction limits and one `getNetwork` call for the protocol version, on every run. Nothing is hardcoded.
3. **Measurement** (`rpc.go`). Each fixture call is simulated twice, with `instructionLeeway` 1,000,000 and 2,000,000. The RPC declares usage plus the larger of the leeway and its own pad, so the difference must be exactly 1,000,000, and the first value minus 1,000,000 is the simulation's real usage. If a ledger closed between the two simulations (their `latestLedger` differs), the pair is repeated, up to three times. Read and write bytes and footprint entry counts come from the decoded `transactionData`. A simulation that would restore archived state is refused. With `--keep-going` (`measure.go`) a call that fails does not stop the others. The same response supplies the optional return value and state change sections (`callinfo.go`) and the diagnostic events of a failure (`diagnostics.go`).
4. **Comparison** (`diff.go`). Every function and metric is compared against the baseline by name, with percentage and absolute thresholds, and against the network limits for cap warnings. Added and removed functions are reported, never failed.
5. **Execution** (`execute.go`, only with `--execute`). After every call is measured, each one is simulated again on the current state, signed with the key in `BUDGET_GATE_SECRET_KEY` (and, for other accounts' authorizations, `BUDGET_GATE_AUTH_KEYS`), submitted and waited for. A call that fails when applied fails the run.
6. **Output** (`main.go`). The Markdown report on stdout, the new snapshot with `--output-json`, and an exit code: `0` pass, `1` regression or failed call, `2` could not compare.

## Key decisions

- **Measure by simulation, against a real network.** Soroban enforces limits when a transaction runs, so static analysis cannot see them, and a local network can drift from the live protocol. Simulation is free and changes nothing.
- **Both sides of a comparison are simulated.** Simulated CPU is slightly above executed CPU (0.45%–1.14% in testnet checks), so comparisons never mix the two.
- **Footprint entry counts, not only bytes.** Since protocol 23, reading live contract storage is not charged as disk read bytes, so entry counts are the only signal for added storage access.
- **No made-up numbers.** Any RPC failure, unexpected padding or archived state exits `2` with an error rather than reporting a figure that might be wrong.
- **Execution is opt-in and separate from measurement.** Submitting changes ledger state and needs a key, so it never runs without `--execute`, never on the public network, and never before every call has been measured.
- **stdout is the report only.** Progress and errors go to stderr, so the report can be posted as-is.

## Historical and dated evidence

- **Simulation accuracy check:** Testnet checks performed during protocol 22 and 23 evaluations confirm that simulated CPU usage runs slightly above executed CPU (observed between 0.45% and 1.14% higher), ensuring that comparisons remain consistent and conservative when using simulation as the primary signal.
- **Release and platform history:** Static binaries for Linux, macOS, and Windows (x86-64 and arm64) have been compiled and verified since v0.1.0, ensuring standalone CLI portability without external dependencies or runtimes.

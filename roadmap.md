# soroban-budget-core roadmap

Progress tracker for this repo. The defect IDs (C2b, C3, …) and their evidence are in `CLAUDE.md` section 3; the order comes from `CLAUDE.md` section 4. Tick a box only when the change is merged to `main`, not when a PR is open.

Last updated: 2026-12-15

## Where I left off

- C31 (2026-12-15): `Audit` went red on `main` on GO-2026-7049, GO-2026-7051 and GO-2026-7052 (`net/http`, fixed in go1.26.12). `go.mod` is `go 1.26.12`; `govulncheck` clean, tests pass, counter re-measured on testnet with identical numbers. v0.2.6 and v0.2.7 still carry go1.26.11; v0.2.8 ships the fix (released 2026-12-16 from `35b95e7`).
- C30 (2026-12-02): the two leeway simulations could land on different ledgers, and a contract whose cost moves with the ledger (OpenZeppelin `fungible-votes`, a few hundred instructions) then failed the pad check with exit 2. The pair is now retried when `latestLedger` differs, up to 3 attempts. Counter re-measured, identical. **v0.2.6 released** 2026-12-02 from `1bac0a4` (release run 46832469121; Windows and Linux binaries checksum OK, attestations verified, a tampered copy rejected, `--version` v0.2.6, `govulncheck -mode=binary` clean, counter and `--execute` run on testnet).
- `--execute` (2026-12-02, PR on `feat/execute`, maintainer's decision; not released): after measuring, submits each fixture call with the key in `BUDGET_GATE_SECRET_KEY` and exits 1 when one fails on the network. Measurement is unchanged. Responses captured on testnet for the tests. Run for real: core's own fixture on testnet (both calls ran, exit 0); OpenZeppelin `stellar-contracts` in the fork `samlogy1/stellar-contracts` (temporary branches `execute-check-base` and `execute-check-994`): before #994, `transfer` failed with "trying to access contract data key outside of the footprint … DelegateCheckpoint … 4" in runs 46816500108 and 46816924940 (exit 1); with #994, runs 46816506064, all calls ran (exit 0). Calls that need another account's signature (`delegate --account alice`) are reported as not run. Not done: reading executed `mem_byte`/`cpu_insn` from the transactions (option 2 under "Memory investigated" below), and passing the key from the Action (needs an Action change).
- C29 (2026-12-02): `Audit` had been red on `main` since 2026-11-16 on GO-2026-6859 (`net/http`, fixed in go1.26.11). `go.mod` is `go 1.26.11`; `govulncheck` clean, tests pass, counter re-measured on testnet with identical snapshots. Binaries up to v0.2.5 still carry go1.26.10.
- Supply chain (2026-11-06, after v0.2.5, so no release is needed): `Dependency review` runs on every PR to `main`, `Audit` also runs `go mod verify` (#90), and CI's token is `contents: read` (#91), which cleared CodeQL's finding. README badges, links and a Community section in #84. `main` is `adf8220`.
- **v0.2.5 released** 2026-11-06 from `ab812ed` (counter check run 42223831974 first, release run 42223988436): `--version`, `SOROBAN_RPC_URL` with only the scheme and host of RPC URLs on stderr, `from 0` in `% Change`. Published Linux binary: checksum OK, attestation verified and a tampered copy rejected, `govulncheck -mode=binary` clean, `--version` prints `budget-core v0.2.5`, a token in `SOROBAN_RPC_URL` stayed out of stderr on testnet, counter v1 and v2 matched the committed snapshots. README #88, docs #67, Action examples (action #88) and test repo PR #21 (six functions 0.00%, protocol 30) use it.
- Memory investigated (2026-11-06, testnet, protocol 30, RPC 30.0.0): simulation responses have no memory field; executed transactions report it in `core_metrics` as `mem_byte`, and it repeated exactly (counter v1 1,134,567 bytes in four runs, v2 1,150,869 in three; +1.44%). Executed CPU was below simulated with the same stored state (v1 296,290 vs 301,254; v2 468,605 vs 484,969). Options, for the maintainer to choose:
  1. **Upstream (recommended):** stellar/stellar-rpc#477 "Return the memory consumed in simulation response" (open since 2025-07-22). A maintainer there says the value is already computed in `preflight.go` and only needs adding to the JSON. Once released, core reads it like CPU: no key, no submitted transactions, no state change. Needs a decision on contributing the PR there.
  2. **Execute mode in core:** sign and submit each fixture call after simulating and read `mem_byte`. Works today, but core would hold a secret key, change contract state (cost depends on state, see below), take a few seconds per call, and be practical on testnet only.
  3. **Native replay** (WeighIn's approach): a Rust helper replaying the transaction against captured state. Heaviest: a second language and per-protocol host versions.
- Cost depends on stored state (2026-11-06): a fresh counter's `bump` simulated at 291,573 before any real call and 301,254 after 1, 2, 5, 11 and 12 real calls; bytes and entries did not change. Real calls during the memory work moved the 2026-10-26 counters: 15 on v1 and 7 on v2, from the calls' return values (v1 returned 12 to 15 on the four calls that were watched, so 11 came earlier; v2 returned 5 to 7, so 4 came earlier). The earlier ones were sent by test scripts that were stopped after they had already submitted. Neither had been called before, so the morning's 291,573 was the true first-call figure; `COUNT` was first written at ledger 5,588,637, after that day's checks (ledgers 5,587,222 to 5,587,533), so the fixtures now point at fresh deployments (#83) and the counter README says not to call them. `Counter check` on `main` passed afterwards (run 42220849043).
- Landed with review fixes on 2026-11-06: #76 via #81 (`SOROBAN_RPC_URL`; stderr shows only an RPC URL's scheme and host), #77 via #82 (`--version`), #75 (`from 0` in `% Change`), #74 (gofmt and vet in CI). Docs #65. Released in v0.2.5; v0.2.4 has none of them.
- **v0.2.4 released** 2026-11-06 from `36aa63f` (counter check run 42203703451 first, release run 42203919685): C23 (archived state) and C24 (`klauspost/compress` v1.20.2). Published `budget-core-linux-amd64`: checksum OK, attestation verified and a tampered copy rejected, `govulncheck -mode=binary` clean, counter v1 and v2 identical to the committed snapshots on testnet.
- Archived state (C23, 2026-11-06, #79): `Counter check` went red on 2026-11-02 because counter v1 and v2 were archived at testnet's 7-day minimum TTL and the simulation's figures include the automatic restore. On real testnet, archived: v0.2.3's logic reported `bump` 291,573 → 474,777, +62.83%, exit 1; this build exits 2, empty stdout, no snapshot. Restored and extended (`stellar contract restore` needs `--id` and `--wasm-hash`): identical to the committed snapshots at protocol 30. `redeploy.sh` extends both by 1,500,000 ledgers; a real run into a scratch directory matched exactly.
- Release provenance (2026-10-30, workspace Phase 9 item 8, #49): `release.yml`'s `build` job attests the six binaries (`actions/attest-build-provenance@v4`). On this PR's run, `gh attestation verify` passed for the Linux x64, macOS arm64 and Windows arm64 binaries (SLSA v1, signed for `release.yml` in this repository) and failed for a tampered copy and for v0.2.3. README shows the command; v0.2.4 was the first release with attestations.
- Mainnet (2026-10-30, workspace Phase 9 item 7): v0.2.3 measured a read-only native XLM `balance` call on three public mainnet RPCs (sorobanrpc.com, gateway.fm, Ankr): 91,406 CPU and 2 read entries on each, caps read at protocol 29, `network: mainnet`; the two-leeway pad removal worked on every provider. Contract changes are still measured on testnet only (a mainnet deployment costs XLM). README updated.
- All six v0.2.3 binaries (Linux, macOS, Windows; x64 and arm64) measured six test-repo calls identically (test repo `Platforms` workflow, run 40970585826).
- Simulated vs executed CPU (2026-10-29, workspace Phase 9 item 1, #47): three testnet calls measured by v0.2.3 and then submitted used 0.45%–1.14% fewer instructions when executed (291,573 → 288,297; 411,511 → 409,658; 559,224 → 555,007; `core_metrics` `cpu_insn`); footprints matched exactly. `SCHEMA.md` and the `rpc.go` comments no longer call the figure "actual usage". No code change.
- `v0.2.3` released 2026-10-29 from `3a1e204` (maintainer's request): `Counter check` run 40942611564 first (identical snapshots); release run 40953871875 built and smoke-tested the six binaries; the published Windows x64 binary passes `sha256sum -c`, exits 2 on a fixture with a repeated name, and measures counter v1 → v2 as 291,573 → 449,005. README points at v0.2.3.
- C22 (2026-10-29, #45): duplicate function names. A fixture or `--new` snapshot that repeats a name exits 2; a baseline that repeats one warns on stderr and those functions show as new, so a cached baseline written before the check heals on the next default-branch run. `SCHEMA.md` (names unique, reading rule, no version bump: the format is unchanged) and README exit codes updated. 23 test functions, 145 passing. Run against testnet with the duplicate fixture from the multi-contract work (exit 2) and with v0.2.2's output from it as a baseline (`bump`, `relay` new, exit 0). Not released.
- Dependency hygiene (2026-10-29, audit item 3): Dependabot for Go modules and GitHub Actions, and a weekly `Audit` workflow running govulncheck (clean today). Core's dependencies were found by hand until now (C19).
- `v0.2.2` released 2026-10-29 from `94e7f16` (maintainer's request): counter check rerun on that commit first (identical snapshots); release run 40874792917 built six binaries, ran each on its own runner, and published them with `SHA256SUMS`. Checked on the published assets: all six pass `sha256sum -c`, file types match, go1.26.10 / v0.2.2, `govulncheck -mode=binary` clean on three, and the Linux binary measures the counter on testnet (CPU 291,573 → 449,005, exit 1). The Action ran all six on matching runners (test repo PR #8). README install steps cover all platforms; the documented Windows (PowerShell) and macOS commands ran on real runners. C20 closed.
- C21 (2026-10-29, #40): `testdata/counter/redeploy.sh` redeploys the counter contracts and rebuilds the fixtures and snapshots in one command (run for real into a scratch directory: new contracts, identical numbers); a weekly `Counter check` workflow measures the fixtures on testnet and diffs them with the committed snapshots, so a reset fails a run instead of surprising a user.
- C20 (2026-10-29, #39): the release workflow cross-builds six platforms (Linux, macOS, Windows; amd64 and arm64) and runs each on its own runner before publishing. Existing releases keep their single Linux binary; the next release (only when the maintainer asks) ships all six, and then the Action can download them (action A23).
- README wording (2026-10-29, maintainer delegated the call): step 3 said "testnet or mainnet RPC URL", but only testnet has been run; it now says so and names the three RPC methods core needs. Mainnet stays untested.
- `v0.2.1` released 2026-10-29 from `f1e878c` (run 40851244102). Checked on the published asset: `sha256sum -c SHA256SUMS` OK, `go version -m` go1.26.10 / v0.2.1, `govulncheck -mode=binary` no vulnerabilities (v0.2.0: 14), and the counter v2 fixture against v1 on testnet gives CPU 291,573 → 449,005, exit 1. README points at v0.2.1. Next: the Action's `binary-version` examples and docs move to `0.2.1`.
- C19 (2026-10-29): `govulncheck` (v1.9.0, built with Go 1.27.3, run with go1.25.14) found 10 reachable standard-library vulnerabilities, fixed only in Go 1.26.9/1.26.10, because `go 1.25` builds with an unsupported Go; the v0.2.0 release binary (go1.25.14) has them too. `go.mod` now says `go 1.26.10`, `klauspost/compress` is v1.18.7: govulncheck clean, gofmt/vet/tests pass, and the counter v1/v2 re-measure on testnet matches the committed snapshots (CPU 291,573 → 449,005, write bytes 80 → 380, entries 3 → 6 and 1 → 4, exit 1). Users get the fix only with a new release (`v0.2.1`, when the maintainer asks), then the Action's `binary-version` examples move to it.
- Current: `main` is `3c154ae` (#4–#29), v0.2.0 released. No open defects. C18 (no `SECURITY.md`; the other repos' copy named a nonexistent domain) is fixed by adding a policy that points to GitHub private vulnerability reporting; the maintainer has to enable that in the repo settings.
- Earlier: `main` was `51d7a48` (#4–#24) with C12 and the counter contract left. Rechecked 2026-10-27 on another machine: gofmt/vet/tests pass, live caps match `stellar network settings` (protocol 29), and the counter contract v1 → v2 rerun gave the same numbers as 2026-10-26.
- Phase 1 is done. `main` (`72f09f9` at the time) had #4–#10: native XDR decoding, actual CPU via two-leeway simulation, footprint entry counts, memory out of the comparison, HTTP timeout with context. Verified against the deployed counter contract (numbers in `CLAUDE.md` section 3).
- The docs site (budgetgate.github.io/docs/) now describes this `main`, including its known limitations. Changing user-facing behaviour needs a matching `BudgetGate/docs` PR.
- C10 done: snapshots are written as schema `2.0`; `1.0` and `2.0` are read; a missing or unknown version exits 2 with an error on stderr.
- C11 done: test data lives in `testdata/` (captured testnet responses, the fixture, a real snapshot); tests are table-driven; the README example prints a full report.
- C15 done: `.gitattributes` keeps text files LF, so `gofmt -l .` works on Windows.
- Phase 2 is done (the counter contract moved to `testdata/counter/` later, see below).
- C4 done: exit codes 0 pass, 1 regression, 2 error; `run()` is unit-tested per exit path. The Action's A8 is unblocked.
- C9 done: stdout carries only the Markdown report; usage, progress and errors go to stderr.
- C13 done: a `--output-json` file that cannot be written fails the run (exit 2, error on stderr); the report is still printed.
- C16 done: a non-200 RPC reply fails with `rpc returned HTTP <code>: <body snippet>` instead of a JSON decode error.
- C3 done: `--cap-warning-pct` and per-metric absolute-increase flags (`--max-cpu-increase`, …); negative thresholds exit 2.
- C5b done: added functions get `🆕 NEW` rows (values and cap usage), removed functions one `🗑️ REMOVED` row; neither fails the run.
- C5 done: caps are read live from the RPC on every run (`getLedgerEntries` + `getNetwork`), with no built-in fallback (lookup failure exits 2); entry counts have caps too; `--fail-on-cap-warning` makes a warning exit 1; `pct_of_network_cap` is populated. Testnet at protocol 29: CPU 400,000,000; disk read bytes 200,000; write bytes 132,096; write entries 200; footprint entries 400. The old hardcoded caps were 4×–50× off.
- Phase 3 is done.
- C5c done: fixture-built snapshots record `network` (from the RPC's passphrase), `generated_at` (UTC) and `commit_sha` (`--commit-sha`).
- C6 done: the broken `budget-core` binary, `PR_BODY.md` and `website/` are gone; `/budget-core` is ignored.
- C14 done: `DOCUMENTATION.md` removed (the docs site covers it), README claims checked against the code and linked to the docs site, `CONTRIBUTING.md` rewritten.
- Every defect in `CLAUDE.md` section 3 except C12 is fixed. Left: C12 (release, only when the maintainer asks) and committing the counter contract under `testdata/`.
- Release workflow added (`.github/workflows/release.yml`): a `v*` tag runs gofmt/vet/test, builds a static `budget-core-linux-amd64`, smoke-tests it with `--help`, writes `SHA256SUMS` and creates the GitHub release. No tag pushed yet. Found on the way: C17, `ci.yml` still on `node20` actions.
- C17 done: `ci.yml` uses `actions/checkout@v7` and `actions/setup-go@v7` (`node24`), so Core CI no longer warns about Node 20.
- Counter contract moved to `testdata/counter/`: sources, Rust workspace, the two testnet fixtures, and v1/v2 snapshots re-measured on 2026-10-27 with core from `main` (CPU 291,573 → 449,005, write bytes 80 → 380, entries 3/1 → 6/4, exit 1; unchanged). `TestCounterContractSnapshots` compares them offline. The contract still builds from there with `stellar contract build`. Left in this repo: only the first release (C12).
- C12 done: `v0.2.0` tagged on `61a7a09` (after the counter-contract check passed on that commit) and published by `release.yml` (run 40520602613, build and publish both green). Downloaded `budget-core-linux-amd64` passes `sha256sum -c SHA256SUMS` (`59559e4f…`), is a static x86-64 ELF, and gives the same counter-contract numbers and exit codes. The Action's `binary-version: 0.2.0` path downloaded and ran it in a local run (not yet in a real workflow). No open defects left in this repo.
- Rule learned the hard way: do not stack PRs on feature branches. Base every PR on `main`.

## Phase 1 — Real measurement

- [x] Decode `transactionData` XDR in Go, drop the Node script and committed `node_modules/` (#4)
- [x] Record `memory_bytes` as `null` instead of a fake 0; fail on `result.error` (#4)
- [x] C2b: report actual CPU instructions, not the RPC's padded estimate (#5, via #9)
- [x] C2c: footprint entry counts, storage-writing fixture, `cmd/genfixture` (#6, via #9)
- [x] Drop memory from the comparison until a real source exists (#7, via #9)
- [x] C8: `http.Client` with timeout and context for all HTTP (#8, via #9)
- [x] Verify against a deployed contract v1 → v2 with the merged code; numbers moved as expected (2026-10-26)

## Phase 2 — Schema and test data

- [x] C10: bump `schema_version` to `2.0`, document it in `SCHEMA.md`, reject snapshots with a missing or unknown version (exit 2)
- [x] C11: move captured RPC responses to `testdata/`, table-driven tests, move sample snapshots and fixtures out of the repo root, make the README example produce a non-empty report
- [x] C15: `.gitattributes` so Go files stay LF on Windows checkouts
- [x] Commit the v1/v2 counter contract used for verification under `testdata/` so the check can be rerun (it lived in the private workspace repo)

## Phase 3 — Thresholds, exit codes, output

- [x] C3: flags for the cap-warning threshold and per-metric absolute-increase thresholds
- [x] C4: exit codes 0 pass, 1 regression, 2 usage/runtime error; document in README
- [x] C5: read network caps from the network, record the protocol version, decide whether a cap breach fails the run (no, unless `--fail-on-cap-warning`), populate `pct_of_network_cap`
- [x] C9: report on stdout only; progress and errors on stderr
- [x] C13: fail with a clear error when `--output-json` cannot be written
- [x] C16: check the RPC's HTTP status and report it

## Phase 4 — Correct reports and a clean repo

- [x] C5b: report functions added to or removed from the baseline
- [x] C5c: real `network`, `commit_sha` and `generated_at` in snapshots
- [x] C6: remove the committed `budget-core` binary and add it to `.gitignore`; resolve `PR_BODY.md` and `website/` (both removed)
- [x] C14: README, `DOCUMENTATION.md` and `CONTRIBUTING.md` match the code, or point to the docs site (`DOCUMENTATION.md` removed)
- [x] Replace placeholder `baseline.json`/`new.json` with a real snapshot (`testdata/snapshot_testnet.json`, C11)

## Phase 5 — Release (only when the maintainer asks)

- [x] C12 (part 1): release workflow that builds `budget-core-linux-amd64` and `SHA256SUMS` on a `v*` tag and publishes them
- [x] C12 (part 2): push the first tag: `v0.2.0` on 2026-10-27, as the maintainer asked
- [x] C17: `ci.yml` action pins to `@v7` (`node24`)
- [x] C19: build on a supported Go without known vulnerabilities (`go 1.26.10`; `govulncheck` clean)
- [x] Release `v0.2.1` with C19 (2026-10-29, as the maintainer asked): counter check rerun on `f1e878c` first (identical snapshots, v2 exit 1); annotated tag on `f1e878c`; release run 40851244102 published `budget-core-linux-amd64` and `SHA256SUMS`
- [x] Release `v0.2.2` with C20 and C21 (2026-10-29, from `94e7f16`, run 40874792917)
- [x] Release `v0.2.3` with C22 (2026-10-29, from `3a1e204`, run 40953871875)
- [x] Release `v0.2.4` with C23 and C24 (2026-11-06, from `36aa63f`, run 42203919685)
- [x] Release `v0.2.5` with `--version`, `SOROBAN_RPC_URL` and `from 0` (2026-11-06, from `ab812ed`, run 42223988436)

## Maintainer actions (Claude must not do these)

- [x] Branch protection on `main` (set by the maintainer 2026-10-29, read back through the API): the `build-and-test` check is required, branches need not be up to date, 0 reviews (single maintainer), no force-push or deletion.
- [x] Repo topics and description (set by the maintainer 2026-10-29, read back through the API): `soroban`, `stellar`, `smart-contracts`, `resource-usage`, `ci`, `cli`, `go`; the description says early-stage and unaudited.
- [x] Delete stale branches (checked 2026-10-26; all deleted by 2026-10-28, the last one, `feature/ui-ux-docs-overhaul`, by the maintainer; `main` is the only branch):
  - Fully in `main`: `feat/drop-memory-from-report`, `fix/http-client-timeout`, `docs/claude-md-and-roadmap`, `feature/complete-missing-specs`.
  - One GitHub merge commit ahead of `main`, but both its parents are in `main`, so no unique content: `fix/native-xdr-decoding`, `fix/exact-cpu-instructions`, `feat/storage-fixtures-footprint`.
  - Has one unmerged commit (`3fedc4f`): `feature/ui-ux-docs-overhaul` adds `SECURITY.md` (the missing core copy; same text as action/dashboard), `pr_body_core.md`, and a 7.6 MB compiled binary `soroban-budget-core`. Do not merge it. Its `SECURITY.md` named a nonexistent domain, so C18 wrote a new one instead; the branch has nothing left worth keeping and can be deleted.
- [x] Enable private vulnerability reporting (Settings → Security). `SECURITY.md` points to it; enabled by the maintainer 2026-10-28 (API: `enabled: true`).

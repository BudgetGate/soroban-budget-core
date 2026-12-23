# Contributing to soroban-budget-core

## Local setup

1. Install Go 1.26.12 or later (`go.mod` requires it: it is the first release with fixes for every standard-library vulnerability `govulncheck` reports for core).
2. Clone the repository and run `go mod download`.
3. Check your environment with the one command CI runs:
   ```bash
   make check                  # or, without make (Windows): go run ./cmd/check
   ```
   It runs `gofmt`, `go vet`, `go build`, `go test` and the file checks of the malware scan (they need Python 3), in CI's order, and ends with a table of each check and its state. It keeps going after a failure, so one run shows every problem, and it exits `1` when any check failed (`2` when a tool is missing, which it tells you before running anything). A formatting failure lists the files and the fix, `gofmt -w .` (`make fmt`).

   Before each commit, `make check-fast` (`go run ./cmd/check -fast`) runs only `gofmt`, `go vet` and the file check, in a few seconds. `make check-network` (`go run ./cmd/check -network`) runs the two checks that need the network and are separate on purpose: `go mod verify` and `govulncheck` (the `Audit` workflow runs them too). `make check-all` runs everything.

   The tests need no network: they use responses captured from soroban-testnet, stored in `testdata/`.

   Whole runs (fixture to report) are tested against recordings in `testdata/recorded/`: `internal/recordedrpc` replays them over HTTP on 127.0.0.1, answers only requests that were recorded and fails the test on any other. It is imported by tests only, never by the program; `TestBinaryDoesNotLinkRecordedRPC` checks that. To add or refresh a recording, run `go run ./cmd/recordrpc` around a real run (see `testdata/README.md`). To see that a run needs no network, run it with a proxy that cannot answer, for example `HTTPS_PROXY=http://127.0.0.1:9 go test -run TestRecordedRun .`.

   To run the live check against testnet on demand, use the build-tagged integration tests:
   ```bash
   go test -tags testnet -run TestLive ./...
   ```
   They measure the committed counter fixtures on testnet and compare the result with `testdata/counter/snapshot_v1.json` and `snapshot_v2.json`. The default `go test ./...` skips them and stays offline. If a testnet reset or protocol change moves the numbers, recover with `testdata/counter/redeploy.sh` instead of editing the expectations.

## Coverage

CI measures statement coverage and prints it per file, with the change against the base branch, in the job summary. A total below the floor in `.github/coverage-floor.txt` fails the build. `cmd/genfixture` is reported on its own line and left out of the total, because it calls friendbot and soroban-testnet and so cannot run in the offline tests. To see the same numbers locally:

```bash
go test -coverprofile=cover.out -covermode=atomic ./...
python3 .github/scripts/check_coverage.py cover.out
go tool cover -html=cover.out        # which lines are not covered
```

No external service or token is involved, so this also works for forks. The floor is raised only by a deliberate edit of `.github/coverage-floor.txt`, with the date and the measured value in the comment next to it.

## Static analysis

CI runs two checks on every pull request, at pinned versions, and shows findings as annotations on the changed lines (also for pull requests from forks):

```bash
go run honnef.co/go/tools/cmd/staticcheck@2026.2.2 ./...
go run github.com/kisielk/errcheck@v1.30.0 -exclude .github/errcheck-excludes.txt ./...
```

Both run on the Go version in `go.mod`, and on `cmd/genfixture` like everything else. The rules are in the repository: `staticcheck.conf` turns every staticcheck check on (none is turned off), and `.github/errcheck-excludes.txt` lists the few calls whose error may be ignored, each with the reason. An unchecked error can hide a wrong measurement, so everything else must be handled. To silence one finding, fix the code, or put `//lint:ignore CHECK reason` on that line.

### Shell scripts

CI's `shell-scripts` job runs ShellCheck v0.12.0 on every `*.sh` file in the repository. Run it locally with that version (`shellcheck --version`):

```bash
git ls-files -z '*.sh' | xargs -0 shellcheck
```

Fix a finding without changing what the script does; disable one only on its line, with `# shellcheck disable=SCxxxx` and the reason. `testdata/counter/redeploy.sh` is tested by `redeploy_script_test.go`, which runs it with fake `stellar`, `go` and `budget-core` commands and needs only bash (it is skipped on Windows): `go test -run Redeploy .`. `install.sh` is run on Linux and macOS by the `Install script` workflow when it changes, and weekly.

Line endings are fixed to LF by `.gitattributes`, so `gofmt -l .` works on Windows too. If you cloned before that file existed, delete the Go files and run `git checkout -- .` to refresh them.

## Rules for changes

- **No made-up numbers.** If an RPC call fails, print the error to stderr and exit `2`. Never fall back to fixed or estimated values.
- **Capture before you parse.** Code that reads a new RPC response needs a real response captured with `curl` and saved under `testdata/`, with its provenance in `testdata/README.md`.
- **Measurement changes need a testnet run.** If you change how a cost is measured, run core against a real testnet contract, change the contract so the cost should move, and put the before and after numbers in the PR.
- **Table-driven tests** with testify.
- **Output streams:** stdout carries only the Markdown report. Progress and errors go to stderr.
- **Exit codes:** `0` pass, `1` regression, `2` any usage or runtime error. A new error path returns `2`.
- **Snapshot schema:** `SCHEMA.md` is the contract with the Action and the dashboard. Changing a field's name, type or meaning bumps `schema_version` and needs a note on the impact in the PR.
- **Never commit a binary.** `/budget-core` is ignored.

## Golden report files

`TestReportGolden` pins the complete Markdown report and footer byte-for-byte for each shape of the report: a regression table, cap warnings, `🆕 NEW`, `🗑️ REMOVED` and `➖ NOT REPORTED` rows, escaping of names with Markdown characters, a baseline from another network, the `--execute` table, and the README example. The expected output is in `testdata/golden_report_*.md`. A golden file is generated by running the code, never hand-typed, and is committed in the same pull request as the change it locks.

A normal `go test ./...` never writes a golden file; it fails on any byte difference. Regenerate all of them with one command:

```bash
UPDATE_GOLDEN=1 go test -run TestReportGolden .
```

A report-format change (for example a change to the columns, reasons, footer or limits line) must regenerate the golden files in the same pull request. A reviewer should read the golden diff line by line and check that every changed line matches the intended format change, including the README example, which is compared with `testdata/golden_report_readme.md`. A change that only edits a golden file without a matching code change, or the reverse, is a mistake.

## Benchmarks

`diff_bench_test.go` benchmarks `CompareSnapshots`, `FormatDiffs` and `ParseSnapshot` with 10, 100 and 1,000 invented functions. Run them, with memory figures, and compare two runs with `benchstat`:

```bash
go test -run '^$' -bench . -benchmem -count 10 . | tee new.txt
go install golang.org/x/perf/cmd/benchstat@latest
benchstat old.txt new.txt     # old.txt: the same command on the base commit
```

`TestReportBuildingIsLinear` fails when report building grows faster than linearly; it counts allocated bytes, not time, so it does not depend on the machine. `testdata/invented_snapshot_1000.json` is generated invented data (regenerate with `UPDATE_INVENTED=1 go test -run TestInventedSnapshotFile`).

## Releases (maintainers)

Pushing a version tag publishes a release. The steps, in order:

1. **Describe the release.** In a pull request, add a section `## [vX.Y.Z] - YYYY-MM-DD` to `CHANGELOG.md` (newest first, with entries, dated today) and the link `[vX.Y.Z]: https://github.com/BudgetGate/soroban-budget-core/releases/tag/vX.Y.Z` at the bottom. In the same pull request, update the install steps in `README.md` to the new version (`V=`, `$V =` and the `--version` example): CI runs `python3 .github/scripts/check_readme_version.py`, which fails when they name an older release than the newest entry in `CHANGELOG.md`. The install page of the docs site, in [BudgetGate/docs](https://github.com/BudgetGate/docs), repeats the version too: bump it in the same release, and the check can run against that copy with `--docs-file <path>`. Do not leave entries under `Unreleased`. Check it locally: `python3 .github/scripts/check_changelog.py --tag vX.Y.Z`. The same script runs on every pull request that changes the changelog (`Changelog` workflow).
2. **Merge it to `main`** and wait for the checks of the merge commit to finish green (`Core CI` must have run).
3. **Rerun the counter-contract check** on testnet for that commit.
4. **See the notes (dry run).** Nothing is published by these two commands. The release notes are the changelog section followed by the list GitHub generates:
   ```bash
   python3 .github/scripts/check_changelog.py --tag vX.Y.Z --notes -
   gh api repos/BudgetGate/soroban-budget-core/releases/generate-notes -f tag_name=vX.Y.Z -f target_commitish=main --jq .body
   ```
5. **Tag the commit on `main` and push the tag:**
   ```bash
   git tag vX.Y.Z <commit on main>
   git push origin vX.Y.Z
   ```
6. **Watch the `Release` run.** Its first job, `verify`, stops the release before anything is built when the changelog has no entry for the tag (or the entry is empty, or `Unreleased` still has entries), when the tagged commit is not on `main`, or when another workflow's run for that commit is not green. Then the workflow checks formatting, vets and tests the tagged commit, builds the static binaries for each platform (the Linux amd64 one is the asset the GitHub Action downloads from `releases/download/v<version>/`), runs each on its own platform, and publishes them with a `SHA256SUMS` file, build provenance attestations and the release notes of step 4. A pull request that changes the workflow runs the build without publishing.
7. **Check the published files:** `sha256sum -c SHA256SUMS`, `gh attestation verify <file> -R BudgetGate/soroban-budget-core`, and `<file> --version` reports the tag.

**A tag was pushed on the wrong commit.** If `verify` failed, nothing was published: delete the tag (`git push origin :refs/tags/vX.Y.Z` and `git tag -d vX.Y.Z`), fix what the message names (merge to `main`, add the changelog section, wait for green checks), and tag again. If a release was already published, delete it first (`gh release delete vX.Y.Z --cleanup-tag`), because people may have downloaded it: say so in the next release's notes, and prefer a new version number to reusing the old one.

## Malware scan

Every PR is scanned with ClamAV, dependencies included. `python3 .github/scripts/check_files.py` also rejects what a virus scanner can miss:

- hidden characters that make code read differently from what runs;
- programs, archives and other binary files. An image or font that belongs here must be listed in `.github/allowed-binaries.txt`;
- symbolic links, submodules, and editor or agent settings that can run commands when the folder is opened (`.vscode/`, `.cursor/`, `.claude/`, `.mcp.json`);
- a `replace` line in `go.mod`.

ClamAV also flags some harmless files for their shape. `.github/clamav-allowed.sfp` lists the ones a maintainer has checked, by SHA-256 and size. Today that is one deliberately malformed zip from the tests of `klauspost/compress`.

A passing scan is not proof that a change is safe, so reviewers still read every line, above all changes to `.github/`, scripts and lockfiles.

## Submitting a PR

- Base your branch on `main`.
- Link the issue it resolves (`Closes #<n>`), and keep the change to that issue.
- Say in the PR what you ran and what you saw.
- If you change flags, output, exit codes or the schema, open a matching PR in [BudgetGate/docs](https://github.com/BudgetGate/docs) and link the two.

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

## Releases (maintainers)

Pushing a version tag publishes a release:

```bash
git tag v0.2.0 <commit on main>
git push origin v0.2.0
```

Before tagging, update the install steps in `README.md` to the new version (`V=`, `$V =` and the `--version` example); CI runs `python3 .github/scripts/check_readme_version.py`, which fails when they name an older release than the newest entry in `CHANGELOG.md`. The install page of the docs site, in [BudgetGate/docs](https://github.com/BudgetGate/docs), repeats the version too: bump it in the same release, and the check can run against that copy with `--docs-file <path>`.

`.github/workflows/release.yml` then checks formatting, vets and tests the tagged commit, builds a static `budget-core-linux-amd64` (the asset the GitHub Action downloads from `releases/download/v<version>/`), and publishes it with a `SHA256SUMS` file and generated release notes. Before tagging, rerun the counter-contract check on testnet for the commit being released. A pull request that changes the workflow runs the same build without publishing.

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

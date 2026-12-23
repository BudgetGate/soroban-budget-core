# Examples

## Checking a change locally before you push

`examples/local-check.sh` measures your contract the way CI would, while the change is still on
your machine. It builds the contract, deploys it to testnet with a throwaway key, writes a fixture
for the calls you list, runs `budget-core` and prints its report. It exits with core's exit code:
`0` pass, `1` regression, `2` error.

It needs the [stellar CLI](https://developers.stellar.org/docs/tools/cli), `jq`, Rust with the
`wasm32v1-none` target, and `budget-core` on your `PATH` (or set `BUDGET_CORE`). Run it from the
contract's directory, the one where `stellar contract build` works:

```bash
CALLS='increment
add 5
transfer --to {ADDRESS} --amount 10' path/to/local-check.sh
```

Each line of `CALLS` is one call: the function, then its arguments as for
`stellar contract invoke`. The function name is the name in the report, so list each function
once. `{ADDRESS}` becomes the throwaway key's address. Set `CONSTRUCTOR_ARGS` when the contract
has a constructor, and `WASM` when the build writes more than one wasm file. The other settings
are described at the top of the script.

**The key.** Each run generates a new key in a temporary stellar config folder, funds it with
friendbot and deletes the folder at the end. The check never reads or changes the keys in your
own stellar configuration.

**The baseline.** When `baseline.json` (or the file in `BASELINE`) exists, the run is compared
with it. Otherwise the last passing local run is the baseline, kept in
`.budgetgate/local-baseline.json`; the first run reports every function as new. A run with a
regression does not replace that file. To accept the new costs, delete it and run again. Add
`.budgetgate/` to your `.gitignore`.

Example, measured on testnet on 2026-12-21 with this repository's counter contract
(`testdata/counter`, `CALLS=bump`): the first run reported `bump` as new at 291,573 CPU
instructions and exited `0`; after swapping in `lib_v2.rs` the next run reported
291,573 → 449,005 (+53.99%), 3 → 6 read entries and 1 → 4 write entries, and exited `1`.

### Running it before every push

Git runs `.git/hooks/pre-push` before it pushes, and stops the push when the hook exits with a
code other than `0`. Create the file (adjust the contract directory and calls):

```bash
#!/usr/bin/env bash
set -euo pipefail
cd contracts/my_contract
CALLS='increment' ../../scripts/local-check.sh  # the path where you saved the script
```

Then make it executable:

```bash
chmod +x .git/hooks/pre-push
```

A regression (exit `1`) or an error (exit `2`, for example when testnet is down) stops the push.

### Skipping it

To push once without the check, for example when you are offline:

```bash
git push --no-verify
```

To turn it off, delete `.git/hooks/pre-push`.

## A token built with OpenZeppelin's Stellar contracts

[`examples/token/`](token/README.md) is a worked example on a SEP-41 token built with OpenZeppelin's `stellar-tokens`: a deploy script, fixtures for mint, transfer, approve with a transfer by the spender, and burn, and a second version whose deliberate change core reports as a regression, with real testnet output.

## Other CI systems (GitLab CI, CircleCI, Jenkins)

`examples/ci/` has a working configuration for each system. All three call `examples/ci/budget-check.sh`, so the
logic is written once:

| File | System | Copy it to |
|---|---|---|
| `ci/gitlab-ci.yml` | GitLab CI | the `.gitlab-ci.yml` of your project (or `include:` it) |
| `ci/circleci-config.yml` | CircleCI | `.circleci/config.yml` |
| `ci/Jenkinsfile` | Jenkins (multibranch pipeline) | `Jenkinsfile` |

Copy `ci/budget-check.sh` into your repository too (the examples expect it at `examples/ci/`), and commit a
`fixture.json` (see [Quick start](../README.md#quick-start-measure-your-own-contract)). Each configuration:

- **Installs a verified binary.** `budget-check.sh install` downloads the release named by
  `BUDGET_CORE_VERSION` (pinned to `v0.2.8` in the examples) and its `SHA256SUMS`, and installs the binary only
  when the checksum matches; otherwise it exits `2` and installs nothing. It runs on Linux and macOS
  agents with `curl` and `sha256sum` (or `shasum`). The attestation check of the README needs the GitHub CLI and is not part of these examples.
- **Keeps a baseline from the default branch.** A passing run on the default branch stores its snapshot as the
  baseline; every other run compares with it. A run with a regression never replaces it. With no baseline yet,
  every function is reported as new and the run passes. GitLab keeps it as a job artifact fetched with the job
  token, CircleCI in the cache, Jenkins as an archived artifact fetched with the Copy Artifact plugin.
- **Shows the report in the job.** The Markdown report is printed in the job log and kept as `budget-report.md`.
- **Treats exit code `1` and `2` differently.** `1` is a regression and `2` is a run that could not compare
  (RPC down, bad fixture), which is not a regression. The script prints a different message for each and keeps
  core's exit code. In Jenkins a regression makes the build unstable and an error fails it; GitLab and CircleCI
  fail the job in both cases, and the GitLab file shows how to let regressions warn without blocking.
- **Keeps the RPC URL out of the file.** Core reads `SOROBAN_RPC_URL`; set it from the system's secret store:
  a masked CI/CD variable in GitLab, a project environment variable or context in CircleCI, a Secret text
  credential with the id `soroban-rpc-url` in Jenkins.

As the README warns, a merge request can change `.budgetgate.json` and loosen its own limits; none of these
examples reads a config file, so thresholds are the defaults unless you add flags.

**What was run.** `budget-check.sh` was run with a stand-in `budget-core` and a local copy of the release layout:
`install` with a matching and a tampered `SHA256SUMS` (the tampered one installs nothing and exits `2`), and `run`
with exit codes `0`, `1` and `2`, with and without a baseline. The YAML files and the `Jenkinsfile` were **not**
run on GitLab, CircleCI or Jenkins: there is no pipeline to link, so treat them as untested configurations and
check the first run in your own project.

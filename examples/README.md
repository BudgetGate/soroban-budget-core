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

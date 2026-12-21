#!/usr/bin/env bash
# local-check.sh: measure a Soroban contract's calls on testnet and compare them with a baseline
# before you push. It builds the contract, deploys it with a throwaway key, writes a fixture, runs
# budget-core, prints its report and exits with core's exit code: 0 pass, 1 regression, 2 error.
#
# Run it from the contract's directory (where `stellar contract build` works):
#
#   CALLS='increment
#   add 5' path/to/local-check.sh
#
# Settings, all from the environment:
#   CALLS             Required. One call per line: the function, then its arguments as for
#                     `stellar contract invoke` (for example `transfer --to {ADDRESS} --amount 10`).
#                     The function name is the name in the report, so each must be unique. Lines
#                     are split into words like a shell would, without running anything.
#   CONSTRUCTOR_ARGS  The constructor's arguments, if the contract has a constructor.
#   WASM              The wasm `stellar contract build` writes. Default: the only file matching
#                     target/wasm32v1-none/release/*.wasm.
#   BASELINE          The committed baseline. Default: baseline.json. When it does not exist, the
#                     last passing local run is the baseline: .budgetgate/local-baseline.json.
#   BUDGET_CORE       The budget-core binary. Default: budget-core on PATH.
#   NETWORK           The stellar CLI network. Default: testnet.
#
# {ADDRESS} in CALLS or CONSTRUCTOR_ARGS is replaced with the throwaway key's address. The key is
# generated in a temporary stellar config folder, funded by friendbot and deleted afterwards, so
# the check never reads or changes your own keys. Needs the stellar CLI, jq and Rust with the
# wasm32v1-none target.
set -euo pipefail
# Exit code 1 means a regression, so any other failure must not end with it.
trap 'echo "local-check: failed at line $LINENO" >&2; exit 2' ERR

network="${NETWORK:-testnet}"
core="${BUDGET_CORE:-budget-core}"
baseline="${BASELINE:-baseline.json}"
local_baseline=.budgetgate/local-baseline.json

fail() {
  echo "local-check: $*" >&2
  exit 2
}

[ -n "${CALLS:-}" ] || fail "set CALLS to the calls to measure, one per line (see the top of this script)."
for tool in stellar jq "$core"; do
  command -v "$tool" >/dev/null 2>&1 || fail "$tool is not installed or not on PATH."
done

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
# A separate config folder: the throwaway key never mixes with the user's own keys.
cli=(--config-dir "$work/stellar")
key=local-check

# words LINE: splits LINE into the array `parts`, honouring quotes, without evaluating anything.
# Fails on a line xargs cannot split (an unmatched quote), rather than dropping its last words.
words() {
  parts=()
  [ -n "$1" ] || return 0
  printf '%s\n' "$1" | xargs printf '%s\0' > "$work/words" 2>/dev/null || return 1
  local word
  while IFS= read -r -d '' word; do
    parts+=("$word")
  done < "$work/words"
}

stellar contract build >&2
if [ -z "${WASM:-}" ]; then
  shopt -s nullglob
  built=(target/wasm32v1-none/release/*.wasm)
  shopt -u nullglob
  [ "${#built[@]}" -eq 1 ] || fail "found ${#built[@]} files in target/wasm32v1-none/release/; set WASM to the contract's wasm."
  WASM="${built[0]}"
fi

stellar keys generate "$key" --network "$network" --fund "${cli[@]}" >&2 \
  || fail "could not create and fund a throwaway key on $network (is friendbot reachable?)."
address="$(stellar keys address "$key" "${cli[@]}")"

words "${CONSTRUCTOR_ARGS:-}" || fail "could not split CONSTRUCTOR_ARGS into words (an unmatched quote?)."
constructor=("${parts[@]+"${parts[@]//\{ADDRESS\}/$address}"}")
contract="$(stellar contract deploy --wasm "$WASM" --source "$key" --network "$network" "${cli[@]}" -- "${constructor[@]+"${constructor[@]}"}")" \
  || fail "could not deploy $WASM to $network."
echo "Deployed $WASM as $contract." >&2

fixture="$work/fixture.json"
echo '[]' > "$fixture"
while IFS= read -r line; do
  [ -n "${line//[[:space:]]/}" ] || continue
  words "$line" && [ "${#parts[@]}" -gt 0 ] || fail "could not split this line of CALLS into words (an unmatched quote?): $line"
  call=("${parts[@]//\{ADDRESS\}/$address}")
  name="${call[0]}"
  if jq -e --arg name "$name" 'any(.[]; .name == $name)' "$fixture" >/dev/null; then
    fail "the function $name is listed twice in CALLS; core matches the baseline by name."
  fi
  xdr="$(stellar contract invoke --id "$contract" --source "$key" --network "$network" "${cli[@]}" --build-only -- "${call[@]}")" \
    || fail "could not build the call: $line"
  jq --arg name "$name" --arg xdr "$xdr" '. + [{name: $name, fixture_id: $name, xdr: $xdr}]' "$fixture" > "$work/next.json"
  mv "$work/next.json" "$fixture"
done <<< "$CALLS"

compare_with="$baseline"
if [ ! -f "$compare_with" ]; then
  compare_with="$local_baseline"
  if [ ! -f "$compare_with" ]; then
    echo "No $baseline and no earlier local run: every function is new this time." >&2
    compare_with="$work/empty.json"
    echo '{"schema_version":"2.0","functions":[]}' > "$compare_with"
  fi
fi

status=0
"$core" --baseline "$compare_with" --fixture "$fixture" --output-json "$work/snapshot.json" || status=$?

# A passing run becomes the next local baseline, unless a baseline is committed. After a
# regression the old one stays; delete .budgetgate/local-baseline.json to accept the new costs.
if [ "$status" -eq 0 ] && [ ! -f "$baseline" ]; then
  mkdir -p "$(dirname "$local_baseline")"
  cp "$work/snapshot.json" "$local_baseline"
  echo "Saved this run as $local_baseline." >&2
fi
exit "$status"

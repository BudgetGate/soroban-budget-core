#!/usr/bin/env bash
# Redeploys the counter contract v1 and v2 to testnet and rebuilds the fixtures and snapshots,
# for when a testnet reset has removed the contracts or the fixtures' source account.
#
# Usage: testdata/counter/redeploy.sh [output-dir]
# Writes fixture_v1.json, fixture_v2.json, snapshot_v1.json and snapshot_v2.json to output-dir
# (default: this directory, replacing the committed files) only when every step succeeded and v2
# regressed against v1; until then everything is written to a temporary folder. Needs the stellar
# CLI, the wasm32v1-none Rust target and Go. Afterwards, update the contract IDs and the result table
# in README.md, and copy fixture_v1.json to budgetgate-action-test's budget/fixture.json.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
out="$(mkdir -p "${1:-$here}" && cd "${1:-$here}" && pwd)"
key=budgetgate-verify
network=testnet
ttl=1500000

cd "$here"

# After a reset the account is gone, so fund it again; a funded account makes friendbot fail, which is fine.
if grep -qx "$key" <<<"$(stellar keys ls)"; then
  stellar keys fund "$key" --network "$network" || echo "Funding $key failed; continuing, it may already be funded." >&2
else
  stellar keys generate "$key" --network "$network" --fund
fi

work="$(mktemp -d)"
trap 'cp contracts/counter/src/lib_v1.rs contracts/counter/src/lib.rs; rm -rf "$work"' EXIT

# Testnet RPC calls sometimes time out; try each network step up to three times.
retry() {
  local attempt
  for attempt in 1 2 3; do
    "$@" && return 0
    echo "Attempt $attempt of '$1 $2 $3' failed." >&2
    [ "$attempt" -lt 3 ] && sleep 15
  done
  return 1
}

deploy() {
  local version="$1"
  cp "contracts/counter/src/lib_$version.rs" contracts/counter/src/lib.rs
  stellar contract build >&2
  local id xdr
  id="$(retry stellar contract deploy --wasm target/wasm32v1-none/release/counter.wasm --source "$key" --network "$network")"
  # A new contract lives for testnet's minimum TTL, about 7 days. An archived contract cannot be
  # measured, so keep this one for about 86 days.
  retry stellar contract extend --id "$id" --ledgers-to-extend "$ttl" --source "$key" --network "$network" >&2
  retry stellar contract extend --wasm target/wasm32v1-none/release/counter.wasm --ledgers-to-extend "$ttl" --source "$key" --network "$network" >&2
  xdr="$(retry stellar contract invoke --id "$id" --source "$key" --network "$network" --build-only -- bump)"
  printf '[{"name":"bump","fixture_id":"counter_bump","xdr":"%s"}]\n' "$xdr" > "$work/fixture_$version.json"
  echo "$version contract: $id"
}

deploy v1
deploy v2

(cd "$here/../.." && go build -o "$work/budget-core" .)
echo '{"schema_version":"2.0","functions":[]}' > "$work/empty.json"

"$work/budget-core" --baseline "$work/empty.json" --fixture "$work/fixture_v1.json" --output-json "$work/snapshot_v1.json"

status=0
"$work/budget-core" --baseline "$work/snapshot_v1.json" --fixture "$work/fixture_v2.json" --output-json "$work/snapshot_v2.json" || status=$?
if [ "$status" -ne 1 ]; then
  echo "Expected core to exit 1 (regression) on v2 against v1, got $status. Nothing in $out was changed." >&2
  exit 1
fi
cp "$work/fixture_v1.json" "$work/fixture_v2.json" "$work/snapshot_v1.json" "$work/snapshot_v2.json" "$out/"
echo "Wrote fixtures and snapshots to $out." >&2

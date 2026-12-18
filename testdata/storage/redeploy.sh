#!/usr/bin/env bash
# Redeploys the storage contract v1 and v2 to testnet and rebuilds fixtures and snapshots.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
out="$(mkdir -p "${1:-$here}" && cd "${1:-$here}" && pwd)"
key=budgetgate-verify
network=testnet
ttl=1500000

cd "$here"

if stellar keys ls | grep -qx "$key"; then
  stellar keys fund "$key" --network "$network" || echo "Funding $key failed; continuing." >&2
else
  stellar keys generate "$key" --network "$network" --fund
fi

trap 'cp contracts/storage/src/lib_v1.rs contracts/storage/src/lib.rs' EXIT

retry() {
  local attempt
  for attempt in 1 2 3;
  do
    "$@" && return 0
    echo "Attempt $attempt failed." >&2
    [ "$attempt" -lt 3 ] && sleep 15
  done
  return 1
}

deploy() {
  local version="$1"
  cp "contracts/storage/src/lib_$version.rs" contracts/storage/src/lib.rs
  stellar contract build >&2
  local id xdr target_id
  target_id="$(retry stellar contract deploy --wasm target/wasm32v1-none/release/storage.wasm --source "$key" --network "$network")"
  id="$(retry stellar contract deploy --wasm target/wasm32v1-none/release/storage.wasm --source "$key" --network "$network")"
  retry stellar contract extend --id "$id" --ledgers-to-extend "$ttl" --source "$key" --network "$network" >&2
  retry stellar contract extend --id "$target_id" --ledgers-to-extend "$ttl" --source "$key" --network "$network" >&2
  xdr="$(retry stellar contract invoke --id "$id" --source "$key" --network "$network" --build-only -- run --target "$target_id")"
  printf '[{"name":"run","fixture_id":"storage_run","xdr":"%s"}]\n' "$xdr" > "$out/fixture_$version.json"
  echo "$version contract: $id"
}

deploy v1
deploy v2

core="$(mktemp -d)"
(cd "$here/../.." && go build -o "$core/budget-core" .)
echo '{"schema_version":"2.0","functions":[]}' > "$core/empty.json"

"$core/budget-core" --baseline "$core/empty.json" --fixture "$out/fixture_v1.json" --output-json "$out/snapshot_v1.json"

status=0
"$core/budget-core" --baseline "$out/snapshot_v1.json" --fixture "$out/fixture_v2.json" --output-json "$out/snapshot_v2.json" || status=$?
rm -r "$core"
if [ "$status" -ne 1 ]; then
  echo "Expected core to exit 1 on v2 against v1, got $status." >&2
  exit 1
fi
echo "Wrote fixtures and snapshots to $out."

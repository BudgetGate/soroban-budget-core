#!/usr/bin/env bash
# Deploys the example token (v1 and v2) to testnet and writes the fixtures and snapshots.
#
# Usage: examples/token/deploy.sh [output-dir]
# Writes fixture_v1.json, fixture_v2.json, snapshot_v1.json, snapshot_v2.json and contracts.txt to
# output-dir (default: this directory) only when every step succeeded and v2 regressed against v1.
#
# Needs the stellar CLI, the wasm32v1-none Rust target and Go. It uses two throwaway keys in a
# temporary stellar config folder (funded by friendbot, deleted at the end); it never reads or
# changes the keys in your own stellar configuration.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
out="$(mkdir -p "${1:-$here}" && cd "${1:-$here}" && pwd)"
network=testnet
ttl=1500000
work="$(mktemp -d)"
cfg="$work/stellar"
mkdir -p "$cfg"
st() { stellar --config-dir "$cfg" "$@"; }

cd "$here"
# Keep the work folder when a step fails, so the fixtures built so far can be looked at.
ok=0
cleanup() {
  cp contracts/token/src/lib_v1.rs contracts/token/src/lib.rs
  if [ "$ok" -eq 1 ]; then rm -rf "$work"; else echo "Failed; the work folder is kept: $work" >&2; fi
}
trap cleanup EXIT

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

retry st keys generate owner --network "$network" --fund >&2
retry st keys generate spender --network "$network" --fund >&2
owner="$(st keys address owner)"
spender="$(st keys address spender)"

deploy() {
  local version="$1" id live
  cp "contracts/token/src/lib_$version.rs" contracts/token/src/lib.rs
  stellar contract build >&2
  id="$(retry st contract deploy --wasm target/wasm32v1-none/release/token.wasm --source owner --network "$network" -- --owner "$owner")"
  # A new contract lives for testnet's minimum TTL, about 7 days; keep this one for about 86 days.
  retry st contract extend --id "$id" --ledgers-to-extend "$ttl" --source owner --network "$network" >&2
  retry st contract extend --wasm target/wasm32v1-none/release/token.wasm --ledgers-to-extend "$ttl" --source owner --network "$network" >&2

  # State the fixtures run against: the owner holds 1,000, the spender holds 100 and may spend 500
  # of the owner's tokens for the next 1,000,000 ledgers. These are the only real calls; after
  # them the fixtures are only simulated, never submitted.
  live="$(( $(retry st ledger latest --network "$network" 2>/dev/null | sed -n 's/^Sequence: //p') + 1000000 ))"
  retry st contract invoke --id "$id" --source owner --network "$network" -- mint --to "$owner" --amount 10000000000 >&2
  retry st contract invoke --id "$id" --source owner --network "$network" -- mint --to "$spender" --amount 1000000000 >&2
  retry st contract invoke --id "$id" --source owner --network "$network" -- approve --owner "$owner" --spender "$spender" --amount 5000000000 --live_until_ledger "$live" >&2

  local mint transfer approve transfer_from burn
  mint="$(retry st contract invoke --id "$id" --source owner --network "$network" --build-only -- mint --to "$owner" --amount 10000000)"
  transfer="$(retry st contract invoke --id "$id" --source owner --network "$network" --build-only -- transfer --from "$owner" --to "$spender" --amount 10000000)"
  approve="$(retry st contract invoke --id "$id" --source owner --network "$network" --build-only -- approve --owner "$owner" --spender "$spender" --amount 5000000000 --live_until_ledger "$live")"
  transfer_from="$(retry st contract invoke --id "$id" --source spender --network "$network" --build-only -- transfer_from --spender "$spender" --from "$owner" --to "$spender" --amount 10000000)"
  burn="$(retry st contract invoke --id "$id" --source owner --network "$network" --build-only -- burn --from "$owner" --amount 10000000)"
  printf '[{"name":"mint","fixture_id":"token_mint","xdr":"%s"},{"name":"transfer","fixture_id":"token_transfer","xdr":"%s"},{"name":"approve","fixture_id":"token_approve","xdr":"%s"},{"name":"transfer_from","fixture_id":"token_transfer_from","xdr":"%s"},{"name":"burn","fixture_id":"token_burn","xdr":"%s"}]\n' \
    "$mint" "$transfer" "$approve" "$transfer_from" "$burn" > "$work/fixture_$version.json"
  echo "$version contract: $id" | tee -a "$work/contracts.txt" >&2
}

deploy v1
deploy v2

# On Windows (Git Bash) a binary needs the .exe suffix to run.
exe=""
case "$(uname -s)" in MINGW*|MSYS*|CYGWIN*) exe=".exe" ;; esac
core="$work/budget-core$exe"
(cd "$here/../.." && go build -o "$core" .)
echo '{"schema_version":"2.0","functions":[]}' > "$work/empty.json"

"$core" --baseline "$work/empty.json" --fixture "$work/fixture_v1.json" --output-json "$work/snapshot_v1.json"

# Exit 126 means the binary could not be started (a virus scanner can hold a fresh .exe); try again.
status=0
for attempt in 1 2 3; do
  status=0
  "$core" --baseline "$work/snapshot_v1.json" --fixture "$work/fixture_v2.json" --output-json "$work/snapshot_v2.json" || status=$?
  [ "$status" -ne 126 ] && break
  sleep 5
done
if [ "$status" -ne 1 ]; then
  echo "Expected core to exit 1 (regression) on v2 against v1, got $status. Nothing in $out was changed." >&2
  exit 1
fi
cp "$work/fixture_v1.json" "$work/fixture_v2.json" "$work/snapshot_v1.json" "$work/snapshot_v2.json" "$work/contracts.txt" "$out/"
echo "Wrote fixtures, snapshots and contracts.txt to $out." >&2
ok=1

#!/usr/bin/env bash
set -euo pipefail

# Local check script for soroban-budget-core
# Builds the counter contract, deploys it using a throwaway key, measures it,
# and compares it with the committed baseline.

# Ensure budget-core is built
go build -o budget-core .

# Create a temp directory for throwaway artifacts
TEMP_DIR=$(mktemp -d)
trap 'rm -rf "$TEMP_DIR"' EXIT

KEY_NAME="budgetgate-local-throwaway-$(date +%s)"

# Generate a throwaway key
stellar keys generate "$KEY_NAME" --fund --network testnet --silent || true

# Build counter contract
cd testdata/counter
cargo build --target wasm32-unknown-unknown --release
WASM_PATH="target/wasm32-unknown-unknown/release/counter.wasm"
cd ../..

# Deploy contract with throwaway key
CONTRACT_ID=$(stellar contract deploy \
  --wasm "testdata/counter/$WASM_PATH" \
  --source "$KEY_NAME" \
  --network testnet \
  --output json | jq -r .contractId)

# Generate fixture dynamically for the newly deployed contract
# For local check, we invoke bump
FIXTURE_PATH="$TEMP_DIR/fixture.json"
INVOKE_XDR=$(stellar contract invoke \
  --id "$CONTRACT_ID" \
  --source "$KEY_NAME" \
  --network testnet \
  --build-only \
  -- bump)

echo "{\"schema_version\":\"2.0\",\"functions\":[{\"name\":\"bump\",\"transaction\":\"$INVOKE_XDR\"}]}" > "$FIXTURE_PATH"

EMPTY_BASELINE="$TEMP_DIR/empty.json"
echo '{"schema_version":"2.0","functions":[]}' > "$EMPTY_BASELINE"

NEW_SNAPSHOT="$TEMP_DIR/snapshot.json"

# Measure resources
./budget-core --baseline "$EMPTY_BASELINE" --fixture "$FIXTURE_PATH" --output-json "$NEW_SNAPSHOT"

# Compare with baseline (testdata/counter/snapshot_v1.json as local baseline reference)
set +e
./budget-core --baseline testdata/counter/snapshot_v1.json --new "$NEW_SNAPSHOT"
EXIT_CODE=$?
set -e

exit $EXIT_CODE

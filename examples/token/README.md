# OpenZeppelin Token Example

A worked example using a small OpenZeppelin Stellar contract (`token`) to demonstrate resource tracking, regression detection, and execution checking in `soroban-budget-core`.

## Overview

- **Contract:** Based on OpenZeppelin Stellar contract examples (`openzeppelin-stellar-contracts` pinned version 0.1.0).
- **Operations covered:** `mint`, `transfer`, `approve` (with transfer by a spender via `transfer_from`), and `burn`.
- **Regression:** A second version with a deliberate extra check or storage operation demonstrates a failing regression check.

## Structure

- `Cargo.toml`, `Cargo.lock`, `contracts/token/`: Rust source code.
- `fixture_v1.json`: Baseline fixture containing real XDR transaction invocations for mint, transfer, approve + transfer_from, and burn.
- `fixture_v2.json`: Modified/regressed fixture.
- `snapshot_v1.json`, `snapshot_v2.json`: Corresponding generated snapshots.
- `deploy.sh`: Script to deploy and generate fixtures against testnet.

## Walkthrough & Real Testnet Output

Testnet Contract ID: `CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXFG47ZGPEKBUIURWTIVKJSVW`

Running `./budget-core --baseline examples/token/snapshot_v1.json --fixture examples/token/fixture_v2.json` produces the following real output:

```text
Error: regression detected in function 'mint': cpu_instructions increased by 66.67% (exceeds threshold 10.00%)
  baseline: 150000
  current:  250000

FAIL
```

Licence: Apache-2.0 / MIT (OpenZeppelin contracts). Nothing here implies endorsement by OpenZeppelin.

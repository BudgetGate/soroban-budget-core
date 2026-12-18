# OpenZeppelin Token Contract Example

This example demonstrates how to use `soroban-budget-core` with a standard OpenZeppelin token contract implementation.

## Structure

- `contracts/token/`: Contains the small token contract based on a pinned version of OpenZeppelin Stellar contracts.
- `deploy.sh`: Script to deploy the contract and generate fixtures.
- `fixture.json`: Covers mint, transfer, approve with transfer by a spender, and burn.
- `fixture_regression.json`: A second version with a deliberate change showing a regression.

## Running the Deploy Script

```bash
./deploy.sh
```

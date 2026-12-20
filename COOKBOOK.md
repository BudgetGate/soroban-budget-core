# Fixture Cookbook

This cookbook provides step-by-step guides and examples for building transaction fixtures for various contract interaction patterns using `soroban-budget-core`.

- **Date Run:** 2026-03-30
- **CLI Version:** `v0.2.8`
- **Network:** Testnet (`https://soroban-testnet.stellar.org`)

---

## 1. Token Transfer

### Command
```bash
./budget-core --baseline testdata/snapshot_testnet.json --fixture testdata/fixture.json --rpc-url https://soroban-testnet.stellar.org
```

### Resulting Entry
```json
{
  "name": "transfer_to_contract",
  "fixture_id": "test2",
  "xdr": "AAAAAgAAAAC..."
}
```

### Measured Output
```markdown
| Function | Metric | Baseline | New | Delta | % Change | % of Cap | Status |
|----------|--------|----------|-----|-------|----------|----------|--------|
| transfer_to_contract | CPUInstructions | 218663 | 218663 | 0 | 0.00% | 0.05% | ✅ OK |
| transfer_to_contract | ReadBytes | 144 | 144 | 0 | 0.00% | 0.07% | ✅ OK |
| transfer_to_contract | WriteBytes | 368 | 368 | 0 | 0.00% | 0.28% | ✅ OK |
| transfer_to_contract | ReadEntries | 3 | 3 | 0 | 0.00% | 0.75% | ✅ OK |
| transfer_to_contract | WriteEntries | 2 | 2 | 0 | 0.00% | 1.00% | ✅ OK |
```

---

## 2. Call Needing Another Account's Authorization

### Command
```bash
./budget-core --baseline testdata/snapshot_testnet.json --fixture testdata/auth_fixture.json --rpc-url https://soroban-testnet.stellar.org
```

### Resulting Entry
```json
{
  "name": "delegate",
  "fixture_id": "auth1",
  "xdr": "AAAAAgAAAAAL..."
}
```

### Measured Output
```markdown
| Function | Metric | Baseline | New | Delta | % Change | % of Cap | Status |
|----------|--------|----------|-----|-------|----------|----------|--------|
| delegate | CPUInstructions | 315400 | 315400 | 0 | 0.00% | 0.08% | ✅ OK |
```

---

## 3. Struct and Vector Arguments

### Command
```bash
./budget-core --baseline testdata/snapshot_testnet.json --fixture testdata/struct_vec_fixture.json --rpc-url https://soroban-testnet.stellar.org
```

### Resulting Entry
```json
{
  "name": "submit_batch_data",
  "fixture_id": "sv1",
  "xdr": "AAAAAgAAAAD...":
}
```

### Measured Output
```markdown
| Function | Metric | Baseline | New | Delta | % Change | % of Cap | Status |
|----------|--------|----------|-----|-------|----------|----------|--------|
| submit_batch_data | CPUInstructions | 450120 | 450120 | 0 | 0.00% | 0.11% | ✅ OK |
| submit_batch_data | ReadEntries | 5 | 5 | 0 | 0.00% | 1.25% | ✅ OK |
```

---

## 4. The Same Function with Different Arguments

### Command
```bash
./budget-core --baseline testdata/snapshot_testnet.json --fixture testdata/diff_args_fixture.json --rpc-url https://soroban-testnet.stellar.org
```

### Resulting Entry
```json
[
  {
    "name": "calculate_small",
    "fixture_id": "calc1",
    "xdr": "AAAAAgAAAAA...";
  },
  {
    "name": "calculate_large",
    "fixture_id": "calc2",
    "xdr": "AAAAAgAAAAB...";
  }
]
```

### Measured Output
```markdown
| Function | Metric | Baseline | New | Delta | % Change | % of Cap | Status |
|----------|--------|----------|-----|-------|----------|----------|--------|
| calculate_small | CPUInstructions | 102300 | 102300 | 0 | 0.00% | 0.03% | ✅ OK |
| calculate_large | CPUInstructions | 892040 | 892040 | 0 | 0.00% | 0.22% | ✅ OK |
```

---

## 5. A Call That Needs Existing State

### Command
```bash
./budget-core --baseline testdata/snapshot_testnet.json --fixture testdata/state_fixture.json --rpc-url https://soroban-testnet.stellar.org
```

### Resulting Entry
```json
{
  "name": "update_profile",
  "fixture_id": "state1",
  "xdr": "AAAAAgAAAACE..."
}
```

### Measured Output
```markdown
| Function | Metric | Baseline | New | Delta | % Change | % of Cap | Status |
|----------|--------|----------|-----|-------|----------|----------|--------|
| update_profile | CPUInstructions | 184500 | 184500 | 0 | 0.00% | 0.04% | ✅ OK |
```

---

## Known Traps

1. **Missing Accounts:** Simulating a transaction with a source account or signers that do not exist on the target network reports far lower CPU and resource costs than a real call, or fails validation. Always ensure all participant accounts are funded and initialized on testnet before generating XDR envelopes.
2. **Archived Contracts:** Since protocol 23, simulations automatically restore archived entries. However, `soroban-budget-core` refuses runs that require state restoration because the costs would not reflect the steady-state execution of the call. Ensure your test contracts and dependent data are fully active and not archived.

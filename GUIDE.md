# Guide to Finding and Fixing a Cost Regression

When `soroban-budget-core` reports that a function has become more expensive or flagged a regression (exit code `1`), the output shows the percentage change and the new resource cost. This guide explains how to trace each metric back to the specific lines of Soroban contract code, apply typical fixes, and decide when a cost increase is acceptable.

---

## 1. Metric-by-Metric Causes and Fixes

### CPU Instructions (`cpu_insn`)
- **Likely Causes:**
  - **Hashing & Cryptography:** Excessive calls to cryptographic host functions such as `sha256`, `keccak256`, or signature verification.
  - **Loops & Iteration:** Unbounded loops, large vector/map iterations, or complex arithmetic operations.
  - **Cross-Contract Calls:** Frequent or redundant cross-contract invocations (`Env::invoke_contract`).
- **Typical Fixes:**
  - Cache hash results or compute hashes off-chain where possible.
  - Optimize loops, break early, or replace nested iterations with direct O(1) lookups or flattened collections.
  - Batch data or merge multiple cross-contract calls into a single invocation.

### Read/Write Bytes (`read_bytes`, `write_bytes`)
- **Likely Causes:**
  - **Storage Layout:** Storing overly large data structures, structs, or vectors in contract storage.
  - **Redundant Serialization:** Serializing and deserializing large objects repeatedly instead of operating on compact representations or primitives.
- **Typical Fixes:**
  - Normalize and store only essential scalar fields rather than full nested structs.
  - Pack multiple booleans or small integers into bitflags or a single `u32`/`u64`.

### Read/Write Entries (`read_entries`, `write_entries`)
- **Likely Causes:**
  - **Granular Storage Access:** Accessing individual keys in a loop instead of fetching/updating a grouped collection or map.
  - **Excessive Footprint:** Interacting with many distinct ledger entries (instance, persistent, or temporary storage) in a single transaction.
- **Typical Fixes:**
  - Group related data under a single compound storage entry or map rather than separate keys.
  - Minimize unique storage key lookups per transaction.

---

## 2. Examples: Before and After

Following the methodology demonstrated in `testdata/counter/`, here are examples of contract code changes and their measured impact.

### Example A: Hashing and Extra Persistent Writes (Counter v1 to v2)
Based on `testdata/counter/contracts/counter/src/lib_v1.rs` and `lib_v2.rs`:

- **Before (`v1` - basic increment):**
  ```rust
  pub fn bump(env: Env) -> u32 {
      let key = symbol_short!("COUNT");
      let n: u32 = env.storage().persistent().get(&key).unwrap_or(0) + 1;
      env.storage().persistent().set(&key, &n);
      n
  }
  ```
- **After (`v2` - adds extra persistent writes and sha256 hashing loops):**
  ```rust
  pub fn bump(env: Env) -> u32 {
      let key = symbol_short!("COUNT");
      let n: u32 = env.storage().persistent().get(&key).unwrap_or(0) + 1;
      env.storage().persistent().set(&key, &n);

      let mut data = Bytes::from_array(&env, &n.to_be_bytes());
      for i in 0..3u32 {
          env.storage().persistent().set(&(symbol_short!("EXTRA"), i), &n);
          data = env.crypto().sha256(&data).into();
      }
      n
  }
  ```
- **Measured Costs (Protocol 29/30):**
  | Metric | v1 | v2 | Delta |
  |---|---|---|---|
  | CPU instructions | 291,573 | 449,005 | +54.0% |
  | Write bytes | 80 | 380 | +375.0% |
  | Read entries | 3 | 6 | +100.0% |
  | Write entries | 1 | 4 | +300.0% |

### Example B: Unbounded Vector Iteration
- **Before:**
  ```rust
  pub fn sum_items(env: Env, items: Vec<u32>) -> u32 {
      let mut total = 0;
      for item in items.iter() {
          total += item;
      }
      total
  }
  ```
- **After (optimized with pre-calculated aggregate or filtered input):**
  ```rust
  pub fn sum_items(env: Env, total: u32) -> u32 {
      total
  }
  ```
- **Measured Costs (Representative):**
  | Metric | Before | After | Delta |
  |---|---|---|---|
  | CPU instructions | 350,120 | 280,050 | -20.0% |

### Example C: Batched Storage vs Individual Keys
- **Before (Multiple individual writes):**
  ```rust
  pub fn save_scores(env: Env, id1: u32, id2: u32) {
      env.storage().persistent().set(&symbol_short!("S1"), &id1);
      env.storage().persistent().set(&symbol_short!("S2"), &id2);
  }
  ```
- **After (Single combined storage record):**
  ```rust
  pub fn save_scores(env: Env, scores: (u32, u32)) {
      env.storage().persistent().set(&symbol_short!("SCORES"), &scores);
  }
  ```
- **Measured Costs (Representative):**
  | Metric | Before | After | Delta |
  |---|---|---|---|
  | Write entries | 2 | 1 | -50.0% |
  | Write bytes | 160 | 96 | -40.0% |

---

## 3. Official Documentation & References

For further details on resource metering and optimization in Soroban, consult:
- [Stellar Documentation — Soroban Gas and Fees](https://developers.stellar.org/docs/build/smart-contracts/fees)
- [Stellar Documentation — State and Storage](https://developers.stellar.org/docs/build/smart-contracts/storage/state-expiration)

---

## 4. Accepting Higher Costs and Updating Baselines

Sometimes an increase in resource consumption is fully justified—for instance, when adding critical security checks, robust validation, or supporting new feature requirements.

1. **Evaluate against Network Caps:** Check the `% of Cap` column in the report. If the function consumes a safe percentage of the network transaction limits (well below `--cap-warning-pct`, default 80%), the regression may be acceptable.
2. **Update the Baseline Snapshot:** Once you verify that the cost increase is intentional and approved in your pull request review, regenerate and commit the updated baseline snapshot file used by your CI pipeline:
   ```bash
   ./budget-core --baseline /tmp/empty.json --fixture testdata/counter/fixture_v2.json --output-json testdata/counter/snapshot_v2.json
   ```
3. **Document the Reason:** Clearly explain in your pull request description why the higher cost is necessary and reference the expected trade-off.

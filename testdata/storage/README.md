# Storage contract: comprehensive measurement check

A test Soroban contract suite used to cover every storage type (instance, temporary, persistent), events, and cross-contract calls.

| File | What it is |
|---|---|
| `contracts/storage/src/lib_v1.rs` | V1 implementation exercising instance, temporary, persistent storage, an emitted event, and a cross-contract call. |
| `contracts/storage/src/lib_v2.rs` | V2 implementation with additional writes and host calls to verify resource regression detection. |
| `contracts/storage/src/lib.rs` | The version that gets built. |
| `Cargo.toml`, `Cargo.lock`, `contracts/storage/Cargo.toml` | Rust workspace. |
| `fixture_v1.json`, `fixture_v2.json` | Fixtures built with `stellar contract invoke --build-only`. |
| `snapshot_v1.json`, `snapshot_v2.json` | Snapshots written by core. |

**Do not call these contracts for real.** The snapshots measure the initial state, and calling them for real changes their stored state, modifying subsequent resource costs.

# Example: a token built with OpenZeppelin's Stellar contracts

A worked example of core on the kind of contract most people write: a SEP-41 fungible token. The
counter in `testdata/counter` is a toy; this one is `stellar-tokens` from
[OpenZeppelin Stellar Contracts](https://github.com/OpenZeppelin/stellar-contracts), pinned to
`=0.8.0` in `Cargo.toml` (with `Cargo.lock` committed).

The example shows three things: how to write a fixture for a token (mint, transfer, approve with a
transfer by the spender, burn), what core reports for it, and what core reports when a change makes
one function dearer.

**Licence and endorsement.** `stellar-tokens` is MIT licensed (copyright OpenZeppelin); the licence
applies to the library, which this example depends on and does not copy. The code in
`contracts/token/` is this repository's own, under its licence. It is an independent example: it is
not affiliated with, reviewed or endorsed by OpenZeppelin, and it is not audited. Do not deploy it
to a real network.

## Files

| File | What it is |
|---|---|
| `contracts/token/src/lib_v1.rs` | The token: OpenZeppelin's `Base` fungible token and `FungibleBurnable`, plus a constructor and an owner-only `mint`. |
| `contracts/token/src/lib_v2.rs` | v1 with one deliberate change: `transfer` also records each side's last transfer ledger in persistent storage (two extra writes). |
| `contracts/token/src/lib.rs` | The version that gets built; a copy of v1. `deploy.sh` copies v1 or v2 over it and puts v1 back. |
| `Cargo.toml`, `Cargo.lock`, `contracts/token/Cargo.toml` | Rust workspace (`soroban-sdk` 28, `stellar-tokens` `=0.8.0`). |
| `deploy.sh` | Deploys both versions to testnet, builds the fixtures, runs core and writes the files below. |
| `fixture_v1.json`, `fixture_v2.json` | One call each to `mint`, `transfer`, `approve`, `transfer_from` and `burn`, built with `stellar contract invoke --build-only` against the deployed contracts. Unsigned. |
| `snapshot_v1.json`, `snapshot_v2.json` | Snapshots core wrote from the fixtures. `TestExampleTokenSnapshots` compares them offline. |
| `contracts.txt` | The contract IDs of the run that produced the files above. |

## What the fixture covers

The state the fixtures run against is set up once by `deploy.sh`, with real transactions: the owner
is minted 1,000 tokens (10,000,000,000 at 7 decimals) and the spender 100, and the owner approves
the spender for 500 for the next 1,000,000 ledgers. After that, every call in the fixture is only
simulated, never submitted:

| Function | Call | Signed by |
|---|---|---|
| `mint` | owner mints 1 token to itself | owner |
| `transfer` | owner sends 1 token to the spender | owner |
| `approve` | owner sets the spender's allowance to 500 tokens | owner |
| `transfer_from` | the spender moves 1 token of the owner's, within the allowance, to itself | spender |
| `burn` | owner burns 1 token | owner |

Each function appears once, because core matches by name. The two accounts are throwaway keys that
`deploy.sh` generates in a temporary stellar configuration folder and funds with friendbot; the
script never reads or changes the keys in your own stellar configuration.

**Do not call these contracts for real.** A real transfer changes balances and entries, and the
next measurement then reads different state. The contracts here belong to this example and were
not called after setup.

## Result

Measured with core on testnet (protocol 30) on 2026-12-22, by `deploy.sh`. v1 is
`CDRZ53LRAZIS7ZVS75NLXILNEWIOPCCWIQWPDWSMGHKFIMTN2HXNBU3Z` and v2 is
`CAKR6EGMVP42G4R42IMCUQC5D3HGXZP4GPK7H42LZJBOSHR5JYLRI7D4` (TTL extended by 1,500,000
ledgers, about 86 days). CPU instructions, then write bytes, read entries and write entries:

| Function | v1 | v2 |
|---|---|---|
| `mint` | 573,339 · 148 · 3 · 1 | 573,190 · 148 · 3 · 1 |
| `transfer` | 666,030 · 296 · 4 · 2 | 755,162 · 568 · 6 · 4 |
| `approve` | 608,522 · 304 · 3 · 1 | 608,373 · 304 · 3 · 1 |
| `transfer_from` | 839,672 · 600 · 5 · 3 | 839,523 · 600 · 5 · 3 |
| `burn` | 566,142 · 148 · 3 · 1 | 565,993 · 148 · 3 · 1 |

Read bytes are 0 in every row. The 149 instructions that every unchanged function shows less in v2
are a difference between the two wasm files, not a regression (it is -0.03% at most).

## Walk-through

Run from the repository root. The first run has no baseline, so every function is new and the run
exits `0`:

```bash
go build -o budget-core .
echo '{"schema_version":"2.0","functions":[]}' > /tmp/empty.json
./budget-core --baseline /tmp/empty.json --fixture examples/token/fixture_v1.json --output-json /tmp/token_v1.json
```

```
**Baseline:** no functions yet (first run)
**New snapshot:** commit not recorded, network testnet, measured 2026-12-22T22:46:04Z (5 functions)
**Core:** dev+314fcef-dirty · protocol 30

**5 new** (5 functions)

| Function | Metric | Baseline | New | Delta | % Change | % of Cap | Status |
|----------|--------|----------|-----|-------|----------|----------|--------|
| mint | CPUInstructions | n/a | 573339 | n/a | n/a | 0.14% | 🆕 NEW |
...
```

Then measure v2 against that snapshot. It exits `1`, because `transfer` got dearer:

```bash
./budget-core --baseline /tmp/token_v1.json --fixture examples/token/fixture_v2.json
```

```
**1 regressed · 4 unchanged** (5 functions)

| Function | Metric | Baseline | New | Delta | % Change | % of Cap | Status |
|----------|--------|----------|-----|-------|----------|----------|--------|
| transfer | CPUInstructions | 666030 | 755162 | 89132 | 13.38% | 0.19% | ❌ REGRESSION |
| transfer | WriteBytes | 296 | 568 | 272 | 91.89% | 0.43% | ❌ REGRESSION |
| transfer | ReadEntries | 4 | 6 | 2 | 50.00% | 1.50% | ❌ REGRESSION |
| transfer | WriteEntries | 2 | 4 | 2 | 100.00% | 2.00% | ❌ REGRESSION |

Regression reasons:
- transfer CPUInstructions: +13.38% > 10% (--max-delta-pct)
- transfer WriteBytes: +91.89% > 10% (--max-delta-pct)
- transfer ReadEntries: +50.00% > 10% (--max-delta-pct)
- transfer WriteEntries: +100.00% > 10% (--max-delta-pct)
```

(The other 21 rows are folded into an "Unchanged" section of the full report, and the report ends with
the network limits.) Only `transfer` is flagged: `mint`, `approve`, `transfer_from` and `burn` did
not change, and the extra storage writes show as two more entries read and two more written on every
transfer.

The same check works offline with the committed snapshots, which is what the test does:

```bash
go test -run TestExampleToken .
```

## Rerun it

Needs the `stellar` CLI, the `wasm32v1-none` Rust target, Go, and bash. From the repository root:

```bash
examples/token/deploy.sh                 # replaces the fixtures, snapshots and contracts.txt here
examples/token/deploy.sh /tmp/token      # or write them elsewhere to look first
```

It creates two throwaway keys and funds them, builds and deploys v1 and v2, sets up the balances
and the allowance, writes both fixtures, regenerates both snapshots with core and checks that core
exits `1` on v2. Each testnet step is tried up to three times. Afterwards, update the contract IDs
and the table above if the numbers moved. To build by hand:

```bash
cd examples/token
cp contracts/token/src/lib_v2.rs contracts/token/src/lib.rs   # or lib_v1.rs
stellar contract build
```

`target/` is ignored. Testnet is reset from time to time, which removes the contracts and the
fixtures' source accounts; run `deploy.sh` again then. Contracts are also archived when their TTL
runs out; core then exits `2` instead of reporting a cost that includes the restore.

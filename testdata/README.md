# testdata

Files used by the tests and by the README examples. All numbers come from soroban-testnet; none are made up.

| File | What it is | How it was made |
|---|---|---|
| `fixture.json` | Fixture with two calls on the testnet native-asset contract: `balance_check` (read-only) and `transfer_to_contract` (writes storage). | `go run ./cmd/genfixture > testdata/fixture.json` |
| `simulate_balance_check.json` | Full `simulateTransaction` response for `balance_check`, captured 2026-10-26 at ledger 5405465. Default leeway, so `transactionData` declares 141,406 instructions (91,406 actual + the 50,000 testnet pad). | `curl` POST to `https://soroban-testnet.stellar.org`, pretty-printed |
| `simulate_transfer_to_contract.json` | Same for `transfer_to_contract`: 268,663 declared instructions (218,663 actual), 368 write bytes, 3 read entries, 2 write entries. | as above |
| `simulate_archived_counter.json` | `simulateTransaction` response for counter v1 after its instance and wasm were archived, captured 2026-11-06 at ledger 5587084 (protocol 30) with `instructionLeeway` 1,000,000. `transactionData` declares 1,474,777 instructions (474,777 used), 708 read bytes, 788 write bytes and `archived_soroban_entries` `[1, 2]`. | `curl` POST as above, with `"resourceConfig":{"instructionLeeway":1000000}` |
| `getledgerentries_config.json` | `getLedgerEntries` response for the three config settings that hold per-transaction limits (`CONTRACT_COMPUTE_V0`, `CONTRACT_LEDGER_COST_V0`, `CONTRACT_LEDGER_COST_EXT_V0`), captured 2026-10-27 at ledger 5406471. Protocol 29 limits: 400,000,000 instructions, 200,000 disk read bytes, 132,096 write bytes, 200 write entries, 400 footprint entries. | `curl` POST, `"params":{"keys":["AAAACAAAAAE=","AAAACAAAAAI=","AAAACAAAAA8="]}` |
| `getledgerentries_account.json`, `simulate_execute_transfer.json`, `sendtransaction_pending.json`, `gettransaction_not_found.json`, `gettransaction_success.json` | One real execution (`--execute`), captured 2026-12-02 on soroban-testnet at protocol 30 from a friendbot account created at ledger 6,032,956: the account entry (sequence 6032956<<32), the default simulation of a 1 XLM `transfer` to the native-asset contract (264,269 declared instructions, `minResourceFee` 11085, one source-account auth entry), `sendTransaction` `PENDING`, the first `getTransaction` (`NOT_FOUND`) and the applied one (`SUCCESS`, ledger 6,032,957). | A one-off Go program (not kept): friendbot funding, then a JSON-RPC POST per call, each response pretty-printed |
| `gettransaction_failed.json` | `getTransaction` `FAILED` for the same call submitted with its declared instructions cut to 1,000: result `RESOURCE_LIMIT_EXCEEDED`, and an `error` diagnostic event `Budget(ExceededLimit)` "operation instructions exceeds amount specified" 7840 1000. | as above |
| `sendtransaction_error.json` | `sendTransaction` `ERROR` for the call with a sequence number 5 too high: `errorResultXdr` is `txBadSeq`. | as above |
| `getnetwork.json` | `getNetwork` response (`protocolVersion` 29). | `curl` POST, `"method":"getNetwork"` |
| `getversioninfo_testnet.json`, `getversioninfo_ankr-testnet.json`, `getversioninfo_gatewayfm-mainnet.json`, `getversioninfo_nodies.txt` | `getVersionInfo` answers captured 2026-12-17 from soroban-testnet.stellar.org, rpc.ankr.com/stellar_testnet_soroban and soroban-rpc.mainnet.stellar.gateway.fm (mainnet): all three report version `30.0.1-6b6ec60c...`, protocol 30. stellar-soroban-public.nodies.app does not serve the method at its root path and answers the plain text `Unsupported path: /`, which core treats as "no version", not an error. | `curl` POST, `"method":"getVersionInfo"`, JSON pretty-printed |
| `invented_snapshot_1000.json` | **Invented, not measured.** 900 functions named `invented_fn_NNNN` with `network` and `commit_sha` set to `invented`, generated from a formula by `inventedSnapshots` in `diff_bench_test.go`, for the benchmarks and the report-size figure. | `UPDATE_INVENTED=1 go test -run TestInventedSnapshotFile` |
| `snapshot_testnet.json` | Snapshot written by core (schema `2.0`) from `fixture.json`. `network` comes from the RPC and `generated_at` is the time of the run. `commit_sha` is empty because the fixture calls testnet's native-asset contract, which has no commit in any repo. | `budget-core --baseline <empty 2.0 snapshot> --fixture testdata/fixture.json --output-json testdata/snapshot_testnet.json` |
| `counter/` | The counter contract used to check that measurement moves (v1 and v2 sources, Rust workspace), fixtures for the two deployed versions, and the snapshots core measured from them. | See `counter/README.md` |
| `golden_report_*.md` | Complete expected stdout of `run()` for the report-shape cases in `TestReportGolden`: counter v1→v2, cap warnings with new/removed/not-reported/escaped names, another-network baseline, the `--execute` table, and the README example. | `UPDATE_GOLDEN=1 go test -run TestReportGolden .` (never hand edit) |
| `golden_input_*.json`, `golden_fixture_execute.json` | Input snapshots and the fixture for `TestReportGolden`. The cost values are copied from the real counter snapshots; function names and network fields are chosen to cover escaping, missing entry counts and network mismatch. The execute fixture is the transfer envelope built with the fixed test key. | Written once from the real snapshots and `transferEnvelope` |

Testnet is reset periodically. After a reset the fixture's source account no longer exists and simulation fails: regenerate `fixture.json`, then recapture the two responses and the snapshot. The resource numbers above should not change, because the native-asset contract is the same on every reset; if they do, the tests will say so.

Capture command (replace `<xdr>` with an entry's `xdr` from `fixture.json`):

```bash
curl -sS -X POST https://soroban-testnet.stellar.org \
  -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":1,"method":"simulateTransaction","params":{"transaction":"<xdr>"}}'
```

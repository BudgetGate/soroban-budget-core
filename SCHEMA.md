# Baseline Snapshot Schema (v2.1)

This schema represents the JSON contract output by `soroban-budget-core`. It is consumed by both the GitHub Action and the Dashboard.

The machine-readable schema is [`schema/snapshot.schema.json`](./schema/snapshot.schema.json) (JSON Schema draft 2020-12), with the stable address `https://raw.githubusercontent.com/BudgetGate/soroban-budget-core/main/schema/snapshot.schema.json`. It covers schema versions `1.0`, `2.0` and `2.1`. This prose in `SCHEMA.md` is authoritative for field meaning and version rules; the JSON Schema is the machine-readable form and must stay in sync with it. Rules JSON Schema cannot express (unique function names, and the `id`/`ledger` checks core applies when reading) are enforced by core and its tests.

```json
{
  "schema_version": "2.1",
  "network": "testnet",
  "generated_at": "2026-08-06T12:00:00Z",
  "commit_sha": "abc1234",
  "protocol_version": 29,
  "caps_ledger": 5406471,
  "network_limits": {
    "cpu_instructions": 400000000,
    "read_bytes": 200000,
    "write_bytes": 132096,
    "read_entries": 400,
    "write_entries": 200
  },
  "functions": [
    {
      "name": "mint",
      "fixture_id": "test1",
      "cpu_instructions": 1000,
      "memory_bytes": null,
      "read_bytes": 200,
      "write_bytes": 100,
      "read_entries": 3,
      "write_entries": 2,
      "pct_of_network_cap": 0.05
    }
  ]
}
```

### Fields
- `schema_version`: Required. The version of this schema the snapshot follows (see [Versions](#versions)).
- `network`: The network the snapshot was measured on, from the RPC's `getNetwork` passphrase: `testnet`, `mainnet`, `futurenet` or `local` (a local quickstart network, whose passphrase is `Standalone Network ; February 2017`), or the passphrase itself for any other network. Snapshots written earlier that hold the raw local passphrase compare equal to `local`.
- `generated_at`: When the snapshot was measured, RFC 3339 in UTC (e.g. `2026-10-26T23:21:33Z`).
- `commit_sha`: The commit of the contract code that was measured, as passed with `--commit-sha`. Empty when not given. With `--commit-sha auto` it is the working directory's full Git commit, followed by `-dirty` when tracked files had uncommitted changes, for example `35b95e73a8e11d1ff9e9cbfc9112bd778fd02a53-dirty`. A reader that shortens the commit should keep the suffix, as core's report header does; the dashboard currently shows only the first seven characters, so a dirty snapshot looks like its clean commit there. The format is unchanged, so `schema_version` stays `2.0`.

Snapshots written before core filled these fields have `network` `"testnet"` (hardcoded), `generated_at` `""` and `commit_sha` `"dynamic"`.
- `protocol_version`: Schema `2.1`. The protocol version the network reported (`getNetwork`) when the snapshot was measured. Required and above `0` in a `2.1` snapshot; absent in `1.0` and `2.0`.
- `caps_ledger`: Schema `2.1`. The ledger the network limits were read at (the `latestLedger` of the `getLedgerEntries` response; `getNetwork` returns no ledger). Required and above `0` in a `2.1` snapshot; absent in `1.0` and `2.0`.
- `network_limits`: Schema `2.1`. The per-transaction limits `functions[].pct_of_network_cap` was computed under, keyed by the snapshot's own metric fields: `cpu_instructions` (`txMaxInstructions`), `read_bytes` (`txMaxDiskReadBytes`), `write_bytes` (`txMaxWriteBytes`), `read_entries` (`txMaxFootprintEntries`) and `write_entries` (`txMaxWriteLedgerEntries`). Core's internal names are `CPUInstructions`, `ReadBytes`, `WriteBytes`, `ReadEntries` and `WriteEntries`. All five are required and above `0` in a `2.1` snapshot. They record the limits at measurement time, so history stays interpretable after a protocol upgrade changes them.
- `functions`: An array of profiling results for specific invoked functions.
- `functions[].name`: The name a function is compared by: a function in the new snapshot is compared with the baseline function of the same name. Unique within a snapshot (see [Reading](#versions)).
- `functions[].cpu_instructions`: The instructions the RPC's simulation used, with its declaration pad removed. Executing the same call uses slightly fewer: on testnet (protocol 29, 2026-10-29) three calls simulated at 291,573, 411,511 and 559,224 used 288,297, 409,658 and 555,007 when submitted (0.45%–1.14% less, from the executed transactions' `core_metrics` `cpu_insn`). Both sides of a comparison are simulated, so comparisons are unaffected; the value is not what a transaction declares or pays for.
- Measured figures never include restoring archived state. Since protocol 23 a simulation restores archived entries automatically and its figures include that work (on testnet, protocol 30: counter v1 474,777 CPU and 788 write bytes archived, 291,573 and 80 live), so a fixture run that would restore entries exits `2` and writes no snapshot.
- `functions[].memory_bytes`: May be `null` when the RPC did not report memory usage (current `simulateTransaction` responses do not). Consumers must treat `null` as "unknown", not as `0`. `soroban-budget-core` does not currently compare or report this field.
- `functions[].read_bytes`: The RPC's `diskReadBytes`. Since protocol 23 this covers only classic and archived entries; reads of live contract storage are **not** included.
- `functions[].read_entries` / `functions[].write_entries`: Number of ledger entries in the transaction footprint (all entries / read-write entries). These are the signal for added contract-storage access. They are `null` (or absent) in snapshots written before they were introduced, and comparisons against such a baseline show them as not reported.
- `functions[].pct_of_network_cap`: The highest percentage of any metric's per-transaction network limit that the function uses (CPU of `txMaxInstructions`, read bytes of `txMaxDiskReadBytes`, write bytes of `txMaxWriteBytes`, read entries of `txMaxFootprintEntries`, write entries of `txMaxWriteLedgerEntries`), with the limits read from the network when the snapshot was measured. `0` in snapshots written before core read network caps, and in snapshots not built from a fixture. Informational: comparisons use the live caps, not this field.

## Versions

| Version | Changes |
|---|---|
| `2.1` | Added `protocol_version`, `caps_ledger` and `network_limits` (see Fields). Additive: every `2.0` field is unchanged, so a `2.1` snapshot compares like a `2.0` one. |
| `2.0` | `memory_bytes` may be `null`. Added `read_entries` and `write_entries`. `cpu_instructions` is what the simulation used, not the RPC's padded estimate (an executed call uses slightly less; see `functions[].cpu_instructions`). |
| `1.0` | First version. `memory_bytes` was always a number; no entry counts. |

Core writes `2.1` when it measures a fixture. A snapshot read with `--new` and written with `--output-json` (no `--fixture`) keeps the `schema_version` it was read with: a `2.0` file copied stays `2.0`, and nothing re-tags it or adds metadata that was never measured. Snapshots written by core before schema versions were introduced say `1.0` even when they already contain `2.0` fields.

**Version rule.** Adding optional fields is a minor bump (`2.0` to `2.1`); a changed name, type or meaning is a major bump.

`budget-core migrate <file> --output <file>` upgrades a `1.0` snapshot, or a history file (`{"snapshots": [...]}`), to `2.0`. It stops at `2.0` because a migration reads no network and so cannot supply the `2.1` metadata; it does not invent it. Entry counts that `1.0` did not record stay `null` (unknown), and nothing is estimated. `cpu_instructions` from `1.0` include the RPC's simulation padding, so the command warns that they are not comparable with `2.0` values and keeps them as recorded. A snapshot that is already `2.0` is copied unchanged, with a note.

**Reading.** `soroban-budget-core` reads `1.0`, `2.0` and `2.1` snapshots, as a baseline or with `--new`. A snapshot that says `2.1` but lacks `protocol_version`, `caps_ledger` or any `network_limits` entry above `0` is rejected the same way, with an error naming the missing field; `1.0` and `2.0` snapshots never need them. A `1.0` snapshot compares cleanly: memory is not compared, and missing entry counts are reported as unavailable. A snapshot with a missing or any other `schema_version` is rejected with an error on stderr and exit code `2`. A new snapshot (`--new`) that has two functions with the same `name` is rejected the same way. A baseline that has one (core did not check names before; a fixture that called one function twice under its name wrote such a baseline) is read with a warning on stderr, and the functions with that name are compared as new, since either entry would be a guess; the next snapshot saved as the baseline no longer has the duplicate. When the baseline and the new snapshot both name their `network` and the two differ, costs are not comparable: a warning goes to stderr, a note goes under the report, and every function is compared as new (exit `0` unless a cap warning fails the run), so a caller that saves the new snapshot as the next baseline recovers on its next run. A snapshot with an empty `generated_at` predates real metadata, so its `network` is treated as unknown and never causes this.

**Consumers** (the Action, the dashboard, other tools) must check `schema_version` before using a snapshot and fail with a clear message on a version they do not support. Do not guess at an unknown version's fields.

**Changing the schema.** Any change to a field's name, type or meaning bumps `schema_version`, updates this file, and states the impact on the Action and the dashboard in the PR description.

## Thresholds File (Input)

The optional `--thresholds <file>` JSON file gives per-function threshold overrides. It is an input, not a measurement, so it does not change the snapshot schema or `schema_version`.

```json
{
  "functions": {
    "transfer": { "max_delta_pct": 5 },
    "batch_mint": { "max_delta_pct": 25, "max_cpu_increase": 2000000 }
  }
}
```

### Fields
- `functions`: An object keyed by function name, the same `name` the snapshot compares by. A function not listed uses the command-line flags. A listed function replaces only the keys it sets; each omitted key falls back to the command-line flag. A value of `0` disables that check for the function, like a `0` flag.
- Each function object may contain these keys, mirroring the flags:
  - `max_delta_pct` (number, `>= 0`): regression when a metric rises by more than this percentage.
  - `cap_warning_pct` (number, `>= 0`): cap warning when a metric exceeds this percentage of its network cap.
  - `max_cpu_increase`, `max_read_bytes_increase`, `max_write_bytes_increase`, `max_read_entries_increase`, `max_write_entries_increase` (integer, `>= 0`): regression when that metric rises by more than this amount.

The file is validated strictly. An unreadable or invalid JSON file, an unknown key at either level (for example `max_delta`), a wrong JSON type, a negative value, or a non-finite number exits `2` with a message on stderr. A function name that is in neither the baseline nor the new snapshot produces a warning on stderr and is otherwise ignored, since a function can be added or removed. Rows judged with an override are marked `†` in the report, with a line under the table saying so.

## Fixture Schema (Input)

The fixture JSON file contains an array of inputs for simulation. Its machine-readable schema is [`schema/fixture.schema.json`](./schema/fixture.schema.json) (JSON Schema draft 2020-12, version `1.0`), with the stable address `https://raw.githubusercontent.com/BudgetGate/soroban-budget-core/main/schema/fixture.schema.json`. The field descriptions below are the schema's descriptions, so there is one source for them.

```json
[
  {
    "name": "mint",
    "fixture_id": "test1",
    "xdr": "AAAAAgAAAABdummyXDR..."
  }
]
```

### Fields
- `name`: The logical name of the function or test, written to the snapshot as `functions[].name`. Must be unique within the fixture, since the baseline is matched by it. It must not be empty; a fixture with an empty or repeated `name` is rejected with exit code `2` before anything is simulated. To measure one function with different arguments, give each call its own name.
- `fixture_id`: A unique identifier for this fixture item. It must be a non-empty string, unique within the file; a missing, empty or repeated `fixture_id` is rejected with exit code `2`. When a removed function and a new function share a non-empty `fixture_id` that is unique in both snapshots, `CompareSnapshots` reports the pair as a likely rename (informational only; exit code is unchanged).
  - A snapshot records each function's `fixture_id` exactly as its fixture entry gives it. Nothing about the call changes it: a new contract ID, other arguments, another source account or a rebuilt `xdr` keep the same `fixture_id`, and only editing the field changes it (`budget-core scaffold` writes `scaffold_<function>`). So when a function is in both snapshots and the two non-empty `fixture_id` values differ, the fixture's author has marked it as another call, and a cost change may come from the call and not from the contract. `budget-core` still compares it by name, and the comparison and the exit code do not change. Core prints a `Warning:` line on stderr for each such function (one summary line when there are more than five), and the report gets a note that lists them. Check that the new call is the intended one, then update the baseline. No warning is given when either value is empty, or when the snapshots come from different networks (every function is then compared as new). The format is unchanged, so `schema_version` stays `2.0`.

## Budget File (Input)

The optional `--budget <file>` JSON file sets absolute per-function ceilings (and an optional `default` ceiling) for each metric:

```json
{
  "schema_version": "1.0",
  "default": { "cpu_instructions": 500000 },
  "functions": {
    "mint": { "cpu_instructions": 300000, "write_bytes": 1024 }
  }
}
```

- `schema_version`: Required (`"1.0"`).
- `default` / `functions.<name>`: Optional metric ceilings (`cpu_instructions`, `read_bytes`, `write_bytes`, `read_entries`, `write_entries`, all `>= 0`). Unknown keys or negative values exit `2` naming the key. Any function over its budget exits `1` and displays its budget in the report. A budget entry for a function absent from the new snapshot prints a warning on stderr.
- `xdr`: The base64-encoded XDR of the transaction envelope. An envelope the RPC cannot decode fails that call's simulation (exit code `2`). Names, `fixture_id` values and the JSON itself are checked before any network call, and trailing content after the JSON array (including a second JSON value) is rejected. Give either `xdr` or the plain-JSON call fields below, never both; an entry with both, or with neither, is rejected with exit code `2` and a message naming the entry.
- `contract`, `function`, `args`, `source`: Optional plain-JSON call form, described under [Plain-JSON calls](#plain-json-calls).
- `execute` (optional): Whether `--execute` submits this call. True (the default) submits it; false skips submission and the report shows NOT RUN. Without `--execute` the field has no effect. `true` (the default) or `false`, as a JSON boolean. With `--execute`, an entry with `"execute": false` is still measured and written to the snapshot, but its call is not submitted; the execution table shows it as `NOT RUN` with the reason (`the fixture entry sets "execute": false`). Use it for a call that cannot run twice, or that would change the state later calls depend on. Without `--execute` the field has no effect. Any other value (a string, a number, `null`) is rejected with exit code `2` and a message naming the entry, whether or not `--execute` is set. If every entry opts out, core warns on stderr that nothing was executed. The snapshot does not record the field. The command line can narrow the same set from the other side: `--execute-only <name>` (repeatable) submits only the named calls.

### Rules JSON Schema cannot express
- **Unique names.** JSON Schema cannot require that a property value is unique across array items. `budget-core` rejects a repeated `name` with exit code `2`, and `go run ./cmd/validate-fixture` checks the same rule and names the repeated entry.
- **Unique `fixture_id`.** The same limit applies: the schema cannot require it, but `budget-core` rejects a missing, empty or repeated `fixture_id` with exit code `2` before any network call.
- **Either `xdr` or a plain-JSON call.** The schema lists `xdr`, `contract`, `function`, `args` and `source` as optional, since its validator has no `oneOf`. `budget-core` requires exactly one form per entry: `xdr`, or `contract`, `function` and `source` (with optional `args`).

### Unknown fields
Unknown fields are ignored by core (Go's JSON decoder leaves them out of `FixtureEntry`) and allowed by the schema (it does not set `additionalProperties: false`). Both accept the same fixtures, so a tool can add metadata such as a comment or source path without breaking validation. A future version that needs to reject unknown fields would be a breaking change and would publish a new schema version.

### Validating a fixture
```bash
go run ./cmd/validate-fixture testdata/fixture.json
```
The command validates one or more fixture files against `schema/fixture.schema.json`, checks the unique-name rule, and prints the entry and field that are wrong. It exits `0` when every fixture is valid, `1` when one is invalid, and `2` when a file or the schema cannot be read. The broken fixtures under `testdata/broken/` show the mistakes both the schema and core reject; a Go test checks that they agree.

To connect the schema in VS Code, add this to `.vscode/settings.json`:

```json
{
  "json.schemas": [
    { "fileMatch": ["*fixture*.json"], "url": "./schema/fixture.schema.json" }

### Schema versioning and address
The schema at `schema/fixture.schema.json` has `"$id": "https://raw.githubusercontent.com/BudgetGate/soroban-budget-core/main/schema/fixture.schema.json"` and `"x-schema-version": "1.1"` (`1.1` made `xdr` optional and added the plain-JSON call fields; every `1.0` fixture is still valid). A change that stays compatible (clarifying a description, for example) updates this file in place. A breaking change (a new required field, a changed type or meaning, or rejecting unknown fields) is published as a new versioned file such as `schema/fixture-2.0.schema.json`, with its own `$id` and `x-schema-version`; the old versioned file stays available, and the unversioned `fixture.schema.json` address starts serving the current version. `SCHEMA.md` and the docs page on fixtures are updated with it.

### Plain-JSON calls

Instead of `xdr`, an entry may describe a call with `contract`, `function`, `args` and `source`:

```json
[
  {
    "name": "transfer",
    "fixture_id": "transfer_1",
    "contract": "CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC",
    "function": "transfer",
    "source": "GAUCRY35HXVR46RCJVZ6TEDTWAKIAYEXBC25POJ4MPEPEBELU2RDCQJJ",
    "args": [
      { "address": "GAUCRY35HXVR46RCJVZ6TEDTWAKIAYEXBC25POJ4MPEPEBELU2RDCQJJ" },
      { "i128": "10000000" },
      { "symbol": "memo" }
    ]
  }
]
```

- `contract` (required): A `C...` contract address.
- `function` (required): The contract function name, as a symbol.
- `source` (required): A `G...` account address used as the transaction source. It must exist on the network. Core does not sign this transaction to measure it; it only builds the envelope and simulates it. (With `--execute`, the key in `BUDGET_GATE_SECRET_KEY` must still be the transaction's source account, as with XDR fixtures.)
- `args` (optional): An array of typed arguments, in order. An absent or `null` value means no arguments. Each argument is a JSON object with exactly one key naming its type, so nothing is guessed from a JSON number:

| Type key | Value | Example |
|---|---|---|
| `address` | String, `G...` account or `C...` contract | `{"address": "G..."}` |
| `bool` | JSON boolean | `{"bool": true}` |
| `i32`, `i64`, `u32`, `u64` | Decimal string or JSON integer, range checked | `{"u32": 7}` |
| `i128`, `u128`, `i256`, `u256` | Decimal string, range checked (strings keep precision) | `{"i128": "-10000000"}` |
| `symbol` | String | `{"symbol": "transfer"}` |
| `string` | String | `{"string": "hello"}` |
| `bytes` | Hex string, optional `0x` prefix | `{"bytes": "deadbeef"}` |
| `void` | Ignored | `{"void": null}` |
| `vec` | Array of typed arguments | `{"vec": [{"u32": 1}, {"u32": 2}]}` |
| `map` | Array of `{"key": ..., "value": ...}` typed arguments | `{"map": [{"key": {"symbol": "k"}, "value": {"i128": "1"}}]}` |

Any other type key (for example `{"f64": "1.5"}`) is rejected with exit code `2` and a message naming the fixture entry and the argument position. Malformed values, an argument object without exactly one key, and out-of-range integers are rejected the same way before any simulation. `i32`, `i64`, `u32`, `u64`, `i128`, `u128`, `i256` and `u256` accept only decimal digits (with a leading `-` for signed types).

For an entry in plain-JSON form, core builds a transaction envelope from the fields, records the authorization entries the call needs by simulating with `authMode: "record"`, attaches them, and then measures and executes it through the same path as an XDR fixture. Existing `xdr` entries are unchanged and keep their own authorization.

`budget-core scaffold --contract <C...>` writes a fixture skeleton in this format, with one entry per public function from the contract's `contractspecv0` wasm section. Each argument uses its type as the key with a `REPLACE:` placeholder value naming the argument, and `source` is a `REPLACE:` placeholder as well. Constructors (`__constructor`) are skipped because they cannot be called directly. Built-in Stellar Asset Contracts have no custom spec and produce a message that says so.

## Report Schema (Output)

`--output-report-json <path>` writes the diff results as versioned JSON, for tools that would otherwise parse the Markdown table. This is a separate contract from the snapshot schema and has its own `schema_version`.

```json
{
  "schema_version": "1.0",
  "network": "testnet",
  "protocol_version": 29,
  "caps_ledger": 5406471,
  "generated_at": "2026-12-18T12:00:00Z",
  "rows": [
    {
      "function": "bump",
      "metric": "CPUInstructions",
      "baseline": 291573,
      "new": 449005,
      "delta": 157432,
      "delta_pct": 53.99,
      "cap_pct": 0.11225125,
      "regression": true,
      "cap_warning": false,
      "unavailable": false,
      "added": false,
      "removed": false
    }
  ]
}
```

### Fields
- `schema_version`: Required. The version of this report format (see [Report Versions](#report-versions)).
- `network`: The network of the new snapshot, from its `network` field. May be `""` when the snapshot has no network metadata.
- `protocol_version`: The protocol version the network caps were read at. `0` when caps were not read (for example an offline `--new` run with `--cap-warning-pct 0`).
- `caps_ledger`: The latest ledger when the caps were read. `0` when caps were not read.
- `generated_at`: When the report was written, RFC 3339 in UTC.
- `rows`: One object per comparison row, in the same order as the Markdown table.
- `rows[].function`: The function name.
- `rows[].metric`: The metric name (`CPUInstructions`, `ReadBytes`, `WriteBytes`, `ReadEntries`, `WriteEntries`), or `""` for a removed function.
- `rows[].baseline`, `rows[].new`, `rows[].delta`: The baseline value, new value and their difference. `null` on added, removed or unavailable rows, where there is no comparison. `null` means "not known", never `0`.
- `rows[].delta_pct`: The percentage change. `null` when `baseline` is `0` and the value rose (the Markdown table shows `from 0`), and on added, removed or unavailable rows.
- `rows[].cap_pct`: The new value as a percentage of its network cap. `null` when the cap was not read (`protocol_version` is then `0`).
- `rows[].regression`, `rows[].cap_warning`, `rows[].unavailable`, `rows[].added`, `rows[].removed`: Booleans matching the row's status in the Markdown table.

`--execute` results are not part of this version of the format. A run with `--execute` can exit `1` because a call failed on the network even when no row has `regression: true`.

### Report Versions

| Version | Changes |
|---|---|
| `1.0` | First version. |

**Reading.** Consumers must check `schema_version` and reject any version they do not support with a clear error. Do not guess at an unknown version's fields.

**Changing the report schema.** Any change to a field's name, type or meaning bumps `schema_version`, updates this file, and states the impact on the Action and the dashboard in the PR description. The snapshot schema (`2.0`) is independent of this one.

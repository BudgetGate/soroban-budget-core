**Baseline:** no functions yet (first run)
**New snapshot:** commit not recorded, network testnet, measured <now> (1 function)
**Core:** dev · protocol 29

**1 new** (1 function)

| Function | Metric | Baseline | New | Delta | % Change | % of Cap | Status |
|----------|--------|----------|-----|-------|----------|----------|--------|
| transfer | CPUInstructions | n/a | 218663 | n/a | n/a | 0.05% | 🆕 NEW |
| transfer | ReadBytes | n/a | 144 | n/a | n/a | 0.07% | 🆕 NEW |
| transfer | WriteBytes | n/a | 368 | n/a | n/a | 0.28% | 🆕 NEW |
| transfer | ReadEntries | n/a | 0 | n/a | n/a | 0.00% | 🆕 NEW |
| transfer | WriteEntries | n/a | 0 | n/a | n/a | 0.00% | 🆕 NEW |

### Transaction size (simulated)

Size of the transaction envelope with the simulation's resource data and auth attached, against the network's tx_max_size_bytes limit (132,096 bytes at protocol 29, ledger 6372492). Signatures added at submission are not included.

| Function | Bytes | % of Limit | Status |
|----------|-------|------------|--------|
| transfer | 276 | 0.21% | ✅ OK |

### Events and return value size (simulated)

XDR size of successful contract events plus the top-level return value, against the network's tx_max_contract_events_size_bytes limit (16,384 bytes at protocol 29, ledger 6372492). Diagnostic events and events from failed calls do not count.

| Function | Bytes | % of Limit | Status |
|----------|-------|------------|--------|
| transfer | 0 | 0.00% | ✅ OK |

% of Cap uses the network's per-transaction limits at protocol 29, ledger 6372492.
Limits: CPUInstructions 400000000, ReadBytes 200000, WriteBytes 132096, ReadEntries 400, WriteEntries 200.
RPC server version 30.0.1-6b6ec60c8bde5a93984b6290065d3882d384b25d.
The RPC server software is built for protocol 30, but the network limits above are from protocol 29.

Disk-read entries (informational; classic and archived Soroban entries, simulated):

| Function | Disk-read entries | Limit | % of Limit |
|----------|-------------------|-------|------------|
| transfer | 0 | 200 | 0.00% |

Executed on testnet after measuring, in the report order:

**No failures · 1 ran** (1 call)

<details>
<summary>Ran (1 call)</summary>

| Function | Execution | Executed CPU | vs Simulated CPU | Memory (bytes) |
|----------|-----------|--------------|------------------|----------------|
| transfer | ✅ RAN: SUCCESS (tx [`af658c97db23`](https://stellar.expert/explorer/testnet/tx/af658c97db2372f88b678c204a0cb8e13a404317da01a823b8e0b20f24e620fb)), fee charged 6276 stroops (0.0006276 XLM) of up to 11185 stroops (0.0011185 XLM) offered | 203183 | -15480 (-7.08%) | 51585 |

</details>

Limits in force: --max-delta-pct 10%, --max-cpu-increase off, --max-read-bytes-increase off, --max-write-bytes-increase off, --max-read-entries-increase off, --max-write-entries-increase off, --cap-warning-pct 80%, --fail-on-cap-warning off.

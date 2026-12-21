**Baseline:** commit not recorded, network mainnet, measured 2026-11-09T00:00:00Z (1 function)
**New snapshot:** commit not recorded, network testnet, measured 2026-10-27T14:07:44Z (1 function)
**Core:** dev · protocol 29
⚠️ **Network mismatch:** the baseline was measured on mainnet and the new snapshot on testnet.
⚠️ **Time gap:** the two snapshots were measured 12 days apart.

**1 new** (1 function)

| Function | Metric | Baseline | New | Delta | % Change | % of Cap | Status |
|----------|--------|----------|-----|-------|----------|----------|--------|
| bump | CPUInstructions | n/a | 449005 | n/a | n/a | 0.11% | 🆕 NEW |
| bump | ReadBytes | n/a | 0 | n/a | n/a | 0.00% | 🆕 NEW |
| bump | WriteBytes | n/a | 380 | n/a | n/a | 0.29% | 🆕 NEW |
| bump | ReadEntries | n/a | 6 | n/a | n/a | 1.50% | 🆕 NEW |
| bump | WriteEntries | n/a | 4 | n/a | n/a | 2.00% | 🆕 NEW |

The baseline was measured on mainnet, not testnet, so every function is compared as new.

% of Cap uses the network's per-transaction limits at protocol 29, ledger 6372492.
Limits: CPUInstructions 400000000, ReadBytes 200000, WriteBytes 132096, ReadEntries 400, WriteEntries 200.

Limits in force: --max-delta-pct 10%, --max-cpu-increase off, --max-read-bytes-increase off, --max-write-bytes-increase off, --max-read-entries-increase off, --max-write-entries-increase off, --cap-warning-pct 80%, --fail-on-cap-warning off.

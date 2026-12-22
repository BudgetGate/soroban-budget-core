**Baseline:** commit not recorded, network testnet, measured 2026-10-27T14:07:42Z (1 function)
**New snapshot:** commit not recorded, network testnet, measured 2026-10-27T14:07:44Z (1 function)
**Core:** dev · protocol 29

**1 regressed** (1 function)

| Function | Metric | Baseline | New | Delta | % Change | % of Cap | Status |
|----------|--------|----------|-----|-------|----------|----------|--------|
| bump | CPUInstructions | 291573 | 449005 | 157432 | 53.99% | 0.11% | ❌ REGRESSION |
| bump | WriteBytes | 80 | 380 | 300 | 375.00% | 0.29% | ❌ REGRESSION |
| bump | ReadEntries | 3 | 6 | 3 | 100.00% | 1.50% | ❌ REGRESSION |
| bump | WriteEntries | 1 | 4 | 3 | 300.00% | 2.00% | ❌ REGRESSION |

<details>
<summary>Unchanged (1 row)</summary>

| Function | Metric | Baseline | New | Delta | % Change | % of Cap | Status |
|----------|--------|----------|-----|-------|----------|----------|--------|
| bump | ReadBytes | 0 | 0 | 0 | 0.00% | 0.00% | ✅ OK |

</details>

Regression reasons:
- bump CPUInstructions: +53.99% > 10% (--max-delta-pct)
- bump WriteBytes: +375.00% > 10% (--max-delta-pct)
- bump ReadEntries: +100.00% > 10% (--max-delta-pct)
- bump WriteEntries: +300.00% > 10% (--max-delta-pct)

% of Cap uses the network's per-transaction limits at protocol 29, ledger 6372492.
Limits: CPUInstructions 400000000, ReadBytes 200000, WriteBytes 132096, ReadEntries 400, WriteEntries 200.

Limits in force: --max-delta-pct 10%, --max-cpu-increase off, --max-read-bytes-increase off, --max-write-bytes-increase off, --max-read-entries-increase off, --max-write-entries-increase off, --cap-warning-pct 80%, --fail-on-cap-warning off.

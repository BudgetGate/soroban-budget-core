**Baseline:** commit not recorded, network testnet, measured 2026-10-27T14:07:42Z (3 functions)
**New snapshot:** commit not recorded, network testnet, measured 2026-10-27T14:07:44Z (3 functions)
**Core:** dev · protocol 29

**1 regressed · 1 cap warning · 1 new · 1 removed** (4 functions)

| Function | Metric | Baseline | New | Delta | % Change | % of Cap | Status |
|----------|--------|----------|-----|-------|----------|----------|--------|
| bump | CPUInstructions | 291573 | 449005 | 157432 | 53.99% | 0.11% | ❌ REGRESSION & ⚠️ CAP WARNING |
| bump | WriteBytes | 80 | 380 | 300 | 375.00% | 0.29% | ❌ REGRESSION & ⚠️ CAP WARNING |
| bump | ReadEntries | 3 | 6 | 3 | 100.00% | 1.50% | ❌ REGRESSION & ⚠️ CAP WARNING |
| bump | WriteEntries | 1 | 4 | 3 | 300.00% | 2.00% | ❌ REGRESSION & ⚠️ CAP WARNING |
| legacy | CPUInstructions | 291573 | 291573 | 0 | 0.00% | 0.07% | ⚠️ CAP WARNING |
| legacy | WriteBytes | 80 | 80 | 0 | 0.00% | 0.06% | ⚠️ CAP WARNING |
| legacy | ReadEntries | n/a | n/a | n/a | n/a | n/a | ➖ NOT REPORTED |
| legacy | WriteEntries | n/a | n/a | n/a | n/a | n/a | ➖ NOT REPORTED |
| new \| \[x\] &lt;y&gt; \`z\` &amp; | CPUInstructions | n/a | 449005 | n/a | n/a | 0.11% | 🆕 NEW & ⚠️ CAP WARNING |
| new \| \[x\] &lt;y&gt; \`z\` &amp; | ReadBytes | n/a | 0 | n/a | n/a | 0.00% | 🆕 NEW |
| new \| \[x\] &lt;y&gt; \`z\` &amp; | WriteBytes | n/a | 380 | n/a | n/a | 0.29% | 🆕 NEW & ⚠️ CAP WARNING |
| new \| \[x\] &lt;y&gt; \`z\` &amp; | ReadEntries | n/a | 6 | n/a | n/a | 1.50% | 🆕 NEW & ⚠️ CAP WARNING |
| new \| \[x\] &lt;y&gt; \`z\` &amp; | WriteEntries | n/a | 4 | n/a | n/a | 2.00% | 🆕 NEW & ⚠️ CAP WARNING |
| old_helper | — | n/a | n/a | n/a | n/a | n/a | 🗑️ REMOVED |

<details>
<summary>Unchanged (2 rows)</summary>

| Function | Metric | Baseline | New | Delta | % Change | % of Cap | Status |
|----------|--------|----------|-----|-------|----------|----------|--------|
| bump | ReadBytes | 0 | 0 | 0 | 0.00% | 0.00% | ✅ OK |
| legacy | ReadBytes | 0 | 0 | 0 | 0.00% | 0.00% | ✅ OK |

</details>

Regression reasons:
- bump CPUInstructions: +53.99% > 10% (--max-delta-pct)
- bump WriteBytes: +375.00% > 10% (--max-delta-pct); +300 > 100 (--max-write-bytes-increase)
- bump ReadEntries: +100.00% > 10% (--max-delta-pct)
- bump WriteEntries: +300.00% > 10% (--max-delta-pct)

Cap warnings:
- bump CPUInstructions: 449,005 of 400,000,000 (0.11%), 399,550,995 left before the network limit (--cap-warning-pct 0.01%)
- bump WriteBytes: 380 of 132,096 (0.29%), 131,716 left before the network limit (--cap-warning-pct 0.01%)
- bump ReadEntries: 6 of 400 (1.50%), 394 left before the network limit (--cap-warning-pct 0.01%)
- bump WriteEntries: 4 of 200 (2.00%), 196 left before the network limit (--cap-warning-pct 0.01%)
- legacy CPUInstructions: 291,573 of 400,000,000 (0.07%), 399,708,427 left before the network limit (--cap-warning-pct 0.01%)
- legacy WriteBytes: 80 of 132,096 (0.06%), 132,016 left before the network limit (--cap-warning-pct 0.01%)
- new \| \[x\] &lt;y&gt; \`z\` &amp; CPUInstructions: 449,005 of 400,000,000 (0.11%), 399,550,995 left before the network limit (--cap-warning-pct 0.01%)
- new \| \[x\] &lt;y&gt; \`z\` &amp; WriteBytes: 380 of 132,096 (0.29%), 131,716 left before the network limit (--cap-warning-pct 0.01%)
- new \| \[x\] &lt;y&gt; \`z\` &amp; ReadEntries: 6 of 400 (1.50%), 394 left before the network limit (--cap-warning-pct 0.01%)
- new \| \[x\] &lt;y&gt; \`z\` &amp; WriteEntries: 4 of 200 (2.00%), 196 left before the network limit (--cap-warning-pct 0.01%)

% of Cap uses the network's per-transaction limits at protocol 29, ledger 6372492.
Limits: CPUInstructions 400000000, ReadBytes 200000, WriteBytes 132096, ReadEntries 400, WriteEntries 200.

Limits in force: --max-delta-pct 10%, --max-cpu-increase off, --max-read-bytes-increase off, --max-write-bytes-increase 100, --max-read-entries-increase off, --max-write-entries-increase off, --cap-warning-pct 0.01%, --fail-on-cap-warning off.

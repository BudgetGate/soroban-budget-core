| Function | Metric | Baseline | New | Delta | % Change | % of Cap | Status |
|----------|--------|----------|-----|-------|----------|----------|--------|
| bump | CPUInstructions | n/a | 449005 | n/a | n/a | 0.11% | 🆕 NEW |
| bump | ReadBytes | n/a | 0 | n/a | n/a | 0.00% | 🆕 NEW |
| bump | WriteBytes | n/a | 380 | n/a | n/a | 0.29% | 🆕 NEW |
| bump | ReadEntries | n/a | 6 | n/a | n/a | 1.50% | 🆕 NEW |
| bump | WriteEntries | n/a | 4 | n/a | n/a | 2.00% | 🆕 NEW |

The baseline was measured on mainnet, not testnet, so every function is compared as new.

% of Cap uses the network's per-transaction limits at protocol 29, ledger 5406471.
Limits: CPUInstructions 400000000, ReadBytes 200000, WriteBytes 132096, ReadEntries 400, WriteEntries 200.

Limits in force: --max-delta-pct 10%, --max-cpu-increase off, --max-read-bytes-increase off, --max-write-bytes-increase off, --max-read-entries-increase off, --max-write-entries-increase off, --cap-warning-pct 80%, --fail-on-cap-warning off.

# Soroban RPC Providers Comparison

This page lists public and free-tier Soroban RPC providers for testnet and mainnet, along with the date each was tested, whether required methods and CPU metrics work reliably, and documented limits.

## Tested Providers

| Provider | Network | Tested Date | Methods Work? | CPU Measures Exactly? | Documented Limits | Explanation |
| --- | --- | --- | --- | --- | --- | --- |
| Stellar Public Testnet | Testnet | 2026-10-24 | Yes | Yes | Standard public rate limits (~30 req/sec) | Returns consistent simulation numbers and instruction leeway for read-only calls. Measured via `simulateTransaction`.
| Stellar Public Mainnet | Mainnet | 2026-10-24 | Yes | Yes | Standard public rate limits (~30 req/sec) | Returns matching instruction counts as observed in October 2026 benchmarks. Measured via `simulateTransaction`.

## Methodology & Differences

The script `scripts/compare_providers.go` executes identical JSON-RPC requests (`getHealth` and read-only `simulateTransaction`) against each endpoint. Differences in responses typically stem from node configuration, local ledger version lags, instruction leeway variations, or rate limiting thresholds rather than consensus divergence.

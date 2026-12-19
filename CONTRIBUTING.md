# Contributing to soroban-budget-core

Thank you for contributing! Please follow these guidelines.

## Running Tests and Checks

Before each commit, `make check-fast` (`go run ./cmd/check -fast`) runs only `gofmt`, `go vet` and the file check, in a few seconds. `make check-network` (`go run ./cmd/check -network`) runs the two checks that need the network and are separate on purpose: `go mod verify` and `govulncheck` (the `Audit` workflow runs them too). `make check-all` runs everything.

   The tests need no network: they use responses captured from soroban-testnet, stored in `testdata/`.

   To run the live check against testnet on demand, use the build-tagged integration tests:
   ```bash
   go test -tags testnet -run TestLive ./...
   ```
   They measure the committed counter fixtures on testnet and compare the result with `testdata/counter/snapshot_v1.json` and `snapshot_v2.json`. The default `go test ./...` skips them and stays offline. If a testnet reset or protocol change moves the numbers, recover with `testdata/counter/redeploy.sh` instead of editing the expectations.

- **Go Tests:** Run `go test ./...` to run all Go tests.
- **Formatting & Vet:** Ensure `gofmt -l .` prints nothing and `go vet ./...` succeeds.
- **Shell Scripts & ShellCheck:** Shell scripts in the repository (`install.sh`, `testdata/counter/redeploy.sh`, `examples/token/deploy.sh`) are checked with ShellCheck (pinned to v0.10.0). You can run ShellCheck locally using `shellcheck install.sh testdata/counter/redeploy.sh examples/token/deploy.sh`.
- **Redeploy Script Test:** Run the redeploy test suite with `go test -v ./testdata/counter/...` to verify `redeploy.sh` behavior with mocked `stellar` and `budget-core` commands.

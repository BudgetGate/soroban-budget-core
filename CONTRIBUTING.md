# Contributing to soroban-budget-core

Thank you for contributing! Please follow these guidelines.

## Running Tests and Checks

- **Go Tests:** Run `go test ./...` to run all Go tests.
- **Formatting & Vet:** Ensure `gofmt -l .` prints nothing and `go vet ./...` succeeds.
- **Shell Scripts & ShellCheck:** Shell scripts in the repository (`install.sh`, `testdata/counter/redeploy.sh`, `examples/token/deploy.sh`) are checked with ShellCheck (pinned to v0.10.0). You can run ShellCheck locally using `shellcheck install.sh testdata/counter/redeploy.sh examples/token/deploy.sh`.
- **Redeploy Script Test:** Run the redeploy test suite with `go test -v ./testdata/counter/...` to verify `redeploy.sh` behavior with mocked `stellar` and `budget-core` commands.

# Triage guide for maintainers

How to reproduce a report from what the issue forms collect. Read the report before you run anything from it, and never run a binary or script that someone attached.

## Bug report

1. **Version and system**: install that exact release (README, "Download a release") or build the commit, on the same OS if the problem looks platform-specific (paths, line endings, rename behaviour on Windows).
2. **Network**: testnet and futurenet need nothing. For "local network", start the quickstart container. "Public network" reports are only expected for read-only runs; `--execute` is refused there.
3. **Full command**: run it with your own key if it uses `--execute`. If the command is missing a fixture, ask for it before guessing.
4. **Exit code and stderr**: `0` is a pass, `1` a regression, `2` a usage or runtime error. A different code is the bug; a different message is usually a documentation or wording problem.
5. If keys appear in the report, ask for it to be edited and remove them from the history of the issue yourself.

## Wrong measurement

1. Run core with the version and network given, on the fixture entry in the report. Run it twice; a number that moves between runs points at a cost that depends on the ledger, which the leeway pair already handles (v0.2.7).
2. Take the expected cost from the source the reporter named (a transaction on the explorer, or `stellar contract invoke --cost`) and compare the same metric.
3. If they disagree, capture the real RPC responses with `curl` and save them under `testdata/` (see CONTRIBUTING.md, "Capture before you parse"), then write the failing test first.

## Feature request

Check the problem against ARCHITECTURE.md ("Key decisions") and the roadmap. Move open-ended ideas to Discussions. Ask whether the workaround in "What you do today" really fails before accepting a change to the schema.

## Documentation

Open the page named in the form, find the quoted text, and check it against the current release's behavior by running the command it describes.

## Security

Anything that looks like a vulnerability goes to private reporting (SECURITY.md). Do not discuss it in a public issue.

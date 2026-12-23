# Troubleshooting

Each message below is what `budget-core` prints on stderr, with its cause and the fix. All of them
end the run with exit code `2` (the run could not compare), except where an entry says otherwise.
Search this page for the start of the message you see.

`<...>` marks a part that changes from run to run: a file name, a value, or text that comes from
the operating system, Go or the RPC. The operating system's part differs between platforms: a
missing file is `The system cannot find the file specified.` on Windows and
`no such file or directory` on Linux and macOS.

Every entry was reproduced with core built from `main` on 2026-12-21, against testnet
(protocol 30, RPC 30.0.1) where it needs a network. The commands are in the entries.
`TestTroubleshootingMessagesExist` fails when a heading's text no longer appears in core's code.

Not reproduced, and not listed: messages that need the RPC to misbehave in a way that cannot be
caused on purpose (a rate limit, a response over 16 MiB, a malformed simulation result), messages
of `--execute` runs (they submit transactions), and the messages of the subcommands (`scaffold`,
`validate`, `merge`, `history`, `show`, `migrate`, `inspect`, `accept`, `doctor`), which print
their own usage.

## Options

### `Unknown option --<option>.`

The option does not exist in this version of core. When it is close to a real one, the message
adds `Did you mean --<option>?`.

Fix: check the spelling with `budget-core --help`. An option from the documentation of a newer
release needs that release: compare with `budget-core --version`.

Reproduced: `budget-core --nosuchflag`.

### `Must provide either --new or --fixture.`

Core needs something to compare: a snapshot file (`--new`) or a fixture to measure (`--fixture`).

Fix: add `--fixture fixture.json` to measure, or `--new snapshot.json` to compare a snapshot you
already have.

Reproduced: `budget-core` with no options.

### `Provide only one of --new or --fixture.`

Both were given, so core cannot tell which one is the new measurement.

Fix: keep one of them.

Reproduced: `budget-core --new good.json --fixture fixture.json`.

### `Thresholds must be finite numbers (use 0 to disable a check).`

A threshold such as `--max-delta-pct` was `NaN` or infinite, which would silently turn the check
off.

Fix: give a number, or `0` to turn that check off.

Reproduced: `budget-core --new good.json --max-delta-pct NaN`.

### `Thresholds must not be negative.`

A threshold was below zero.

Fix: give `0` or more. `0` turns the check off.

Reproduced: `budget-core --new good.json --max-delta-pct -5`.

### `Error: --commit-sha auto needs a Git working tree, and <folder> is not in one; pass the commit with --commit-sha <sha> instead.`

`--commit-sha auto` reads the commit from Git in the working directory, and the directory is not in a repository. Without commits the message ends in `the repository has no commit yet`, and without Git it says Git `was not found on PATH`.

Fix: run core from inside the contract's repository, or pass the commit yourself, for example `--commit-sha "$(git -C path/to/repo rev-parse HEAD)"`.

Reproduced: `budget-core --fixture fixture.json --commit-sha auto` in a folder outside any repository.

### `--rpc-url must be an absolute http(s) URL.`

The RPC URL has no scheme, or a scheme other than `http` or `https`.

Fix: give the full URL, for example `--rpc-url https://soroban-testnet.stellar.org`.

Reproduced: `budget-core --baseline good.json --new good.json --rpc-url ftp://x`.

### `Use only one of --quiet and --verbose.`

`--quiet` leaves progress lines out and `--verbose` adds detail, so they cannot be used together.

Fix: keep one of them.

Reproduced: `budget-core --new good.json --quiet --verbose`.

### `Error: <message from Go's flag package>.`

Go could not read an option's value, for example `Error: invalid value "ten" for flag
-max-delta-pct: parse error.` for a word where a number is expected, or `Error: flag needs an
argument: -execute-only.` when the option is last and its value is missing.

Fix: give the option a value of the type `budget-core --help` shows.

Reproduced: `budget-core --new good.json --max-delta-pct ten`; `budget-core --fixture fixture.json --execute-only`.

### `The run took longer than --max-duration <duration> and was stopped: <progress>. No snapshot was written.`

The whole run has a time limit, and it was reached. The message says how far the run got.

Fix: raise `--max-duration`, or find out which call or RPC request is slow from the progress
lines above it (`--rpc-timeout` limits each request).

Reproduced: `budget-core --fixture fixture.json --max-duration 1ms`.

## Input files

### `Error opening baseline: open <file>: <OS message>`

The baseline file does not exist or cannot be read.

Fix: check the path. On a project's first run there is no baseline yet: leave out `--baseline`,
and every function is reported as new.

Reproduced: `budget-core --baseline missing.json --new good.json`.

### `Error: --baseline <url> uses plain http; only https URLs are read, so the baseline cannot be changed on the way.`

A baseline URL must use https.

Fix: use the `https://` address of the same file.

Reproduced: `budget-core --baseline http://example.invalid/baseline.json --new good.json`.

### `Error downloading baseline from <scheme and host>: <reason>`

A baseline given as an `https://` URL could not be downloaded: `HTTP 404` (or another status) when the server does not serve the file, a network error, a timeout (`--rpc-timeout`), a response over 16 MiB, or a redirect to a URL that is not https. Only the scheme and host are shown, since the rest of the URL may hold a token. The run stops; it never compares against an empty baseline instead.

Fix: open the URL in a browser or with `curl -fsSL` to check it serves the snapshot; for a private file, the URL must include whatever the server needs.

Reproduced: `--baseline https://raw.githubusercontent.com/BudgetGate/soroban-budget-core/main/no/such.json` (`HTTP 404`).

### `Error reading baseline <file>: <JSON error>`

The baseline is not valid JSON, for example `unexpected EOF` for a file that was cut off.

Fix: open the file and fix or replace it. `budget-core validate <file>` lists every problem in a
snapshot.

Reproduced: a baseline containing only `{`.

### `Error reading baseline <file>: unsupported snapshot schema_version: "<version>" (this build reads 1.0, 2.0 and 2.1)`

The baseline was written by a newer core, or by another tool, with a schema this build does not
know. Core does not guess at an unknown format.

Fix: use a core release that reads that schema, or write the baseline again with this one. A
`1.0` snapshot can be upgraded with `budget-core migrate`.

Reproduced: a baseline with `"schema_version": "9.9"`.

### `Error opening new snapshot: open <file>: <OS message>`

The file given with `--new` does not exist or cannot be read.

Fix: check the path, or measure with `--fixture` instead.

Reproduced: `budget-core --baseline good.json --new missing.json`.

### `Error reading new snapshot <file>: <JSON error>`

The `--new` file is not valid JSON.

Fix: as for the baseline: `budget-core validate <file>`.

Reproduced: a `--new` file containing only `{`.

### `New snapshot has more than one function named <names>; each name must be unique, since the baseline is matched by name.`

Two functions in the new snapshot have the same name, so core cannot tell which one to compare
with the baseline.

Fix: rename one of them in the fixture that produced the snapshot.

Reproduced: a `--new` file with two functions named `f`.

### `New snapshot has a function with an empty name; each function must be named.`

A function in the new snapshot has `"name": ""`.

Fix: give it a name in the fixture that produced it.

Reproduced: a `--new` file with a function named `""`.

### `Error opening fixture: open <file>: <OS message>.`

The fixture file does not exist or cannot be read. (This message currently ends with two
periods.)

Fix: check the path given with `--fixture`.

Reproduced: `budget-core --fixture missing.json`.

### `Error decoding fixture JSON: <JSON error>.`

The fixture is not valid JSON.

Fix: open the file and fix it. `budget-core inspect <fixture>` shows the calls of a fixture that
can be read.

Reproduced: a fixture containing only `{`.

### `Fixture entry "<name>" has an empty fixture_id; each entry needs a unique fixture_id.`

An entry has no `fixture_id`. Core uses it to recognise a renamed function.

Fix: add a `fixture_id` to every entry, different for each one, for example the function's name.

Reproduced: a fixture entry with a `name` and an `xdr` but no `fixture_id`.

### `Fixture has more than one entry named "<name>"; each name must be unique, since the baseline is matched by name.`

Two entries have the same name.

Fix: give each entry its own name, for example `transfer_small` and `transfer_large`.

Reproduced: a fixture with two entries named `a`.

### `fixture entry <number>: "xdr" is required`

An entry has no `xdr`, the transaction to simulate. Entries are counted from `0`.

Fix: build the transaction with `stellar contract invoke ... --build-only` and put its output in
`xdr`.

Reproduced: a fixture entry with a `name` and a `fixture_id` and no `xdr`.

### `Error reading thresholds file: open thresholds file: open <file>: <OS message>`

The file given with `--thresholds` does not exist or cannot be read.

Fix: check the path. The file's format is in `SCHEMA.md` under "Thresholds File (Input)".

Reproduced: `budget-core --new good.json --thresholds missing.json`.

## The RPC

### `Error reading network caps from <rpc>: no RPC answered: <rpc>: getLedgerEntries: rpc post failed: <network error>`

Core reads the network's limits from the RPC on every run, and the request did not get an answer:
the host is down, the port is wrong, or the network is unreachable. Core never falls back to
built-in limits.

Fix: check the URL in `--rpc-url` or `SOROBAN_RPC_URL`, and that the machine can reach it. The
default is `https://soroban-testnet.stellar.org`.

Reproduced: `budget-core --baseline good.json --new good.json --rpc-url http://127.0.0.1:9`.

### `Error reading network caps from <rpc>: no RPC answered: <rpc>: getLedgerEntries: rpc returned HTTP <status>: <response>`

The server answered, but not as a Soroban RPC: `404` for a wrong path, `405` for a web site that
is not an RPC. Core shows the start of the response.

Fix: use the RPC's URL as its provider documents it, usually without a path.

Reproduced: `--rpc-url https://soroban-testnet.stellar.org/no-such-path` (`404 page not found`);
`--rpc-url https://example.com` (`405` and an HTML page).

### `Error: --expect-network "<expected>" does not match the RPC's network "<network>".`

`--expect-network` guards against measuring on the wrong network, and the RPC reports another
one.

Fix: point `--rpc-url` at the network you meant, or change `--expect-network`.

Reproduced: `budget-core --baseline good.json --new good.json --expect-network mainnet` against
testnet.

### `Failed to measure resources for <name>: simulation failed: <RPC error>`

The RPC could not simulate the call. The RPC's own message follows, and core adds a `Hint:` line
and the simulation's diagnostic events when it recognises the cause. Two causes seen:

- `Could not unmarshal transaction`: the entry's `xdr` is not a transaction. Rebuild it with
  `stellar contract invoke ... --build-only`.
- `HostError: Error(Storage, MissingValue)` with the hint `the contract was not found on this
  network`: the contract is not deployed on the network the RPC serves, for example after a
  testnet reset or with the RPC of another network. Deploy it again and rebuild the fixture, or
  point `--rpc-url` at the right network.

Reproduced: an entry with `"xdr": "not base64!"`; a testnet call simulated with
`--rpc-url https://rpc-futurenet.stellar.org`.

## Not errors

### `Warning: the new snapshot has no functions; nothing was compared.`

Exit code `0`. The fixture or the `--new` snapshot has no functions, so there was nothing to
compare.

Fix: add the calls you want to measure to the fixture.

Reproduced: `budget-core --fixture empty.json`, where `empty.json` is `[]`.

### `No --baseline: comparing against an empty baseline.`

Information only. Without `--baseline` every function is reported as new, which is expected on a
project's first run.

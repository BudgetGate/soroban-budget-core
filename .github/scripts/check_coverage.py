"""Reports statement coverage per file from Go cover profiles and fails below a floor.

Usage: python3 .github/scripts/check_coverage.py cover.out [--base base-cover.out] [--floor-file FILE]

The CI job writes the report to the job summary. Only the standard library is used, so it needs
no external service or token and works for pull requests from forks. Packages under EXCLUDED are
reported on their own line and left out of the total and the floor.
"""

import argparse
import os
import sys

MODULE = "github.com/budgetgate/soroban-budget-core/"

# cmd/genfixture calls friendbot and soroban-testnet to regenerate testdata/fixture.json, so it
# cannot run in the offline tests; counting its statements would only lower the total.
EXCLUDED = {"cmd/genfixture/": "calls friendbot and soroban-testnet, so it has no offline tests"}


def read_profile(path):
    """Returns {file: (statements, covered)} merged over duplicate blocks."""
    blocks = {}
    with open(path, encoding="utf-8") as f:
        header = f.readline()
        if not header.startswith("mode:"):
            raise SystemExit(f"{path}: not a Go cover profile")
        for line in f:
            line = line.strip()
            if not line:
                continue
            where, stmts, count = line.rsplit(" ", 2)
            name = where.rsplit(":", 1)[0]
            if name.lower().startswith(MODULE):
                name = name[len(MODULE):]
            key = (name, where.rsplit(":", 1)[1])
            seen = blocks.get(key, (0, 0))
            blocks[key] = (int(stmts), max(seen[1], int(count)))
    files = {}
    for (name, _), (stmts, count) in blocks.items():
        total, covered = files.get(name, (0, 0))
        files[name] = (total + stmts, covered + (stmts if count > 0 else 0))
    return files


def split(files):
    counted = {n: v for n, v in files.items() if not any(n.startswith(p) for p in EXCLUDED)}
    return counted, {n: v for n, v in files.items() if n not in counted}


def pct(covered, total):
    return 100.0 * covered / total if total else 100.0


def totals(files):
    return sum(v[0] for v in files.values()), sum(v[1] for v in files.values())


def read_floor(path):
    with open(path, encoding="utf-8") as f:
        for line in f:
            line = line.strip()
            if line and not line.startswith("#"):
                return float(line)
    raise SystemExit(f"{path}: no floor found")


def report(files, base, floor):
    counted, excluded = split(files)
    total, covered = totals(counted)
    out = ["## Test coverage", "", "| File | Statements | Covered | Coverage |" + (" Change |" if base else ""),
           "|---|---:|---:|---:|" + ("---:|" if base else "")]
    base_counted = split(base)[0] if base else {}
    for name in sorted(counted):
        s, c = counted[name]
        row = f"| `{name}` | {s} | {c} | {pct(c, s):.1f}% |"
        if base:
            if name in base_counted:
                bs, bc = base_counted[name]
                row += f" {pct(c, s) - pct(bc, bs):+.1f} |"
            else:
                row += " new |"
        out.append(row)
    now = pct(covered, total)
    line = f"| **Total** | **{total}** | **{covered}** | **{now:.1f}%** |"
    if base:
        bt, bc = totals(base_counted)
        line += f" **{now - pct(bc, bt):+.1f}** |"
    out.append(line)
    out.append("")
    if base:
        bt, bc = totals(base_counted)
        out.append(f"Base branch: {pct(bc, bt):.1f}% ({bc} of {bt} statements). Change in this pull request: {now - pct(bc, bt):+.1f} points.")
    for prefix, why in EXCLUDED.items():
        s, c = totals({n: v for n, v in excluded.items() if n.startswith(prefix)})
        out.append(f"`{prefix}` is counted separately and left out of the total: it {why} ({pct(c, s):.1f}% of {s} statements).")
    out.append(f"Floor: {floor:.1f}% (`.github/coverage-floor.txt`).")
    return "\n".join(out) + "\n", now


def main(argv):
    p = argparse.ArgumentParser()
    p.add_argument("profile")
    p.add_argument("--base")
    p.add_argument("--floor-file", default=".github/coverage-floor.txt")
    args = p.parse_args(argv)

    floor = read_floor(args.floor_file)
    base = read_profile(args.base) if args.base and os.path.exists(args.base) else None
    text, now = report(read_profile(args.profile), base, floor)
    print(text)
    summary = os.environ.get("GITHUB_STEP_SUMMARY")
    if summary:
        with open(summary, "a", encoding="utf-8") as f:
            f.write(text)
    if now < floor:
        print(f"::error title=Coverage below the floor::Total coverage {now:.1f}% is below the floor of {floor:.1f}%. Add tests; the floor is only raised by editing {args.floor_file}.")
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))

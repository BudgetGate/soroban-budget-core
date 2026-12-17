"""Fails when the README's install steps name an older release than the newest CHANGELOG entry.

Run from the repository root: python3 .github/scripts/check_readme_version.py [--docs-file FILE]
The Core CI workflow runs it on every pull request. It only reads files.

The version appears by hand in the Linux and macOS steps (`V=v0.2.8`), the Windows steps
(`$V = 'v0.2.8'`) and the `--version` example (`budget-core v0.2.8`). Sentences about which
release added something name their own version and are not touched. Pass --docs-file to check a
copy of the docs site's install page the same way.
"""

import argparse
import re
import sys

CHANGELOG_RELEASE = re.compile(r"^## \[v(\d+)\.(\d+)\.(\d+)\]", re.MULTILINE)
VERSION = r"v(\d+)\.(\d+)\.(\d+)"
# Each pattern is one place the README (or the docs page) repeats the latest release.
PLACES = {
    "Linux and macOS steps": re.compile(r"\bV=" + VERSION + r"\b"),
    "Windows steps": re.compile(r"\$V = '" + VERSION + "'"),
    "--version example": re.compile(r"`budget-core " + VERSION + "`"),
}


def newest_release(changelog):
    """The first versioned heading; the topmost entry is the newest ([Unreleased] has no version)."""
    m = CHANGELOG_RELEASE.search(changelog)
    if not m:
        raise ValueError("CHANGELOG.md has no '## [vX.Y.Z]' entry")
    return tuple(int(g) for g in m.groups())


def check(changelog, text, name="README.md", places=PLACES):
    """Returns a list of problems; empty when every place names the newest release."""
    newest = newest_release(changelog)
    problems = []
    for place, pattern in places.items():
        found = [tuple(int(g) for g in m.groups()) for m in pattern.finditer(text)]
        if not found:
            problems.append(f"{name}: no version found in the {place}, so it cannot be checked")
        for version in found:
            if version < newest:
                problems.append(
                    f"{name}: the {place} say v{'.'.join(map(str, version))}, older than v{'.'.join(map(str, newest))} "
                    "in CHANGELOG.md; update the install steps"
                )
    return problems


def main(argv):
    p = argparse.ArgumentParser()
    p.add_argument("--readme", default="README.md")
    p.add_argument("--changelog", default="CHANGELOG.md")
    p.add_argument("--docs-file")
    args = p.parse_args(argv)

    with open(args.changelog, encoding="utf-8") as f:
        changelog = f.read()
    with open(args.readme, encoding="utf-8") as f:
        problems = check(changelog, f.read(), args.readme)
    if args.docs_file:
        with open(args.docs_file, encoding="utf-8") as f:
            problems += check(changelog, f.read(), args.docs_file)
    for problem in problems:
        print(f"::error::{problem}")
    return 1 if problems else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))

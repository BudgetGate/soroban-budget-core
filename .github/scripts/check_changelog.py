"""Checks CHANGELOG.md, and extracts the notes of one release from it.

    python3 .github/scripts/check_changelog.py                  check the whole file
    python3 .github/scripts/check_changelog.py --tag v0.2.7     also require a section for that tag
    python3 .github/scripts/check_changelog.py --tag v0.2.7 --notes -
                                                                print that section (the release notes);
                                                                a file name writes it there instead

The release workflow runs it with --tag before anything is built, and a pull request that changes
CHANGELOG.md runs it without. It only reads files. Exit code 0 when everything is right, 1 when
something is wrong, 2 for wrong options.
"""

import argparse
import datetime
import re
import sys
from pathlib import Path

REPO_URL = "https://github.com/BudgetGate/soroban-budget-core"
VERSION = re.compile(r"^v(\d+)\.(\d+)\.(\d+)$")
HEADING = re.compile(r"^## \[(?P<version>[^\]]+)\](?: - (?P<date>\S+))?\s*$")
LINK = re.compile(r"^\[(?P<version>[^\]]+)\]: (?P<url>\S+)\s*$")


def parse(text):
    """Returns (sections, links). A section is a dict with version, date, line and body (a list
    of lines); links maps a version to (url, line)."""
    sections, links = [], {}
    for number, line in enumerate(text.splitlines(), start=1):
        heading = HEADING.match(line)
        link = LINK.match(line)
        if heading:
            sections.append({"version": heading["version"], "date": heading["date"], "line": number, "body": []})
        elif link:
            links[link["version"]] = (link["url"], number)
            if sections:
                sections[-1]["closed"] = True
        elif line.startswith("## "):
            sections.append({"version": None, "date": None, "line": number, "body": [], "heading": line})
        elif sections and not sections[-1].get("closed"):
            sections[-1]["body"].append(line)
    return sections, links


def has_content(section):
    return any(line.strip() for line in section["body"])


def notes_of(section):
    return "\n".join(section["body"]).strip() + "\n"


def check(text, tag=None, today=None):
    """Returns (errors, notes). errors is a list of messages; notes is the text of the section for
    tag, or None."""
    today = today or datetime.date.today()
    sections, links = parse(text)
    errors = []

    if tag is not None and not VERSION.match(tag):
        errors.append(f"The tag {tag!r} is not a version like v1.2.3.")

    seen = set()
    previous = None  # (version tuple, date, version name) of the section above
    for section in sections:
        name = section["version"]
        where = f"CHANGELOG.md:{section['line']}"
        if name is None:
            errors.append(f"{where}: the heading {section['heading']!r} is not '## [vX.Y.Z] - YYYY-MM-DD'.")
            continue
        if name in seen:
            errors.append(f"{where}: the version {name} appears twice.")
        seen.add(name)

        if name == "Unreleased":
            if has_content(section) and tag is not None:
                errors.append(
                    f"{where}: the Unreleased section has entries. Move them into a section for {tag} "
                    "(## [vX.Y.Z] - YYYY-MM-DD) before tagging."
                )
            continue

        match = VERSION.match(name)
        if not match:
            errors.append(f"{where}: {name!r} is not a version like v1.2.3.")
            continue
        number = tuple(int(part) for part in match.groups())

        date = None
        if not section["date"]:
            errors.append(f"{where}: {name} has no date. Write '## [{name}] - YYYY-MM-DD'.")
        else:
            try:
                date = datetime.date.fromisoformat(section["date"])
            except ValueError:
                errors.append(f"{where}: the date {section['date']!r} of {name} is not YYYY-MM-DD.")
            else:
                if date > today:
                    errors.append(f"{where}: the date {section['date']} of {name} is in the future.")

        if not has_content(section):
            errors.append(f"{where}: the section for {name} is empty. Describe what changed, or do not release it.")

        if previous:
            if number >= previous[0]:
                errors.append(f"{where}: {name} must come after {previous[2]}: versions go from newest to oldest.")
            elif date and previous[1] and date > previous[1]:
                errors.append(f"{where}: {name} is dated {date}, later than {previous[2]} ({previous[1]}) which is a newer version.")
        previous = (number, date, name)

        expected = f"{REPO_URL}/releases/tag/{name}"
        if name not in links:
            errors.append(f"CHANGELOG.md: the link '[{name}]: {expected}' is missing at the bottom.")
        elif links[name][0] != expected:
            errors.append(f"CHANGELOG.md:{links[name][1]}: the link for {name} is {links[name][0]}, expected {expected}.")

    for name, (_, number) in links.items():
        if name not in seen:
            errors.append(f"CHANGELOG.md:{number}: the link for {name} has no section above.")

    notes = None
    if tag is not None:
        found = [s for s in sections if s["version"] == tag]
        if not found:
            errors.append(
                f"CHANGELOG.md has no section for {tag}. Add '## [{tag}] - YYYY-MM-DD' with what changed, "
                "and the link at the bottom, in a pull request merged to main before tagging."
            )
        else:
            notes = notes_of(found[0]) if has_content(found[0]) else None
    return errors, notes


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--file", default="CHANGELOG.md", help="the changelog (default CHANGELOG.md)")
    parser.add_argument("--tag", help="a release tag such as v0.2.7; its section must exist and have entries")
    parser.add_argument("--notes", help="with --tag: where to write the section's text ('-' for stdout)")
    args = parser.parse_args(argv)
    if args.notes and not args.tag:
        parser.error("--notes needs --tag")

    try:
        text = Path(args.file).read_text(encoding="utf-8")
    except OSError as err:
        print(f"Cannot read {args.file}: {err}", file=sys.stderr)
        return 1
    errors, notes = check(text, args.tag)
    if errors:
        for message in errors:
            print(message, file=sys.stderr)
        print(f"\n{len(errors)} problem(s) in {args.file}.", file=sys.stderr)
        return 1
    if args.notes and notes is not None:
        if args.notes == "-":
            sys.stdout.write(notes)
        else:
            Path(args.notes).write_text(notes, encoding="utf-8")
    if args.tag:
        print(f"{args.file} has an entry for {args.tag}.", file=sys.stderr)
    else:
        print(f"{args.file} is in order.", file=sys.stderr)
    return 0


if __name__ == "__main__":
    sys.exit(main())

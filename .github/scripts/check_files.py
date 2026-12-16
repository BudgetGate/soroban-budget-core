"""Fails when a tracked file could hide malware that a virus scanner's signatures would miss.

Run from the repository root: python3 .github/scripts/check_files.py
The Malware scan workflow runs it on every pull request. It only reads files.
"""

import json
import re
import subprocess
import sys
import unicodedata
from pathlib import Path

ALLOWED_BINARIES = ".github/allowed-binaries.txt"
REGISTRY = "https://registry.npmjs.org/"

# The only binary types that can be allowed. Executables, archives and wasm never are.
MEDIA = (b"\x89PNG\r\n\x1a\n", b"\xff\xd8\xff", b"GIF8", b"\x00\x00\x01\x00", b"wOF2")

# Editors and coding agents can run commands from these as soon as the folder is opened.
AUTORUN = re.compile(r"(^|/)(\.vscode|\.cursor|\.claude)/|(^|/)\.mcp\.json$", re.IGNORECASE)


def is_hidden(char):
    """Characters that make code read differently from what runs, or carry an invisible payload."""
    code = ord(char)
    return (
        0x202A <= code <= 0x202E  # text direction overrides ("Trojan Source")
        or 0x2066 <= code <= 0x2069
        or code in (0x200B, 0x200E, 0x200F, 0xFEFF)
        or 0x2060 <= code <= 0x2064
        or 0xFE00 <= code <= 0xFE0E  # variation selectors; FE0F is part of normal emoji
        or 0xE0000 <= code <= 0xE0FFF
        or unicodedata.category(char) == "Co"  # private use
    )


def check_content(path, data, allowed):
    try:
        text = None if b"\0" in data else data.decode("utf-8")
    except UnicodeDecodeError:
        text = None
    if text is None:
        if not data.startswith(MEDIA):
            return [f"{path}: binary file that is not an image or font; commit the source instead"]
        if path not in allowed:
            return [f"{path}: new binary file; if it belongs here, add it to {ALLOWED_BINARIES}"]
        return []
    problems = []
    for number, line in enumerate(text.removeprefix("\ufeff").split("\n"), 1):
        found = sorted({f"U+{ord(c):04X}" for c in line if is_hidden(c)})
        if found or "\ufe0f\ufe0f" in line:
            problems.append(f"{path}:{number}: hidden characters {' '.join(found) or 'U+FE0F repeated'}")
    return problems


def check_lockfile(path, text):
    """Every npm package must come from the npm registry, under its own name, with a checksum."""
    problems = []
    for key, package in json.loads(text).get("packages", {}).items():
        if not key or package.get("inBundle"):
            continue
        name = package.get("name") or key.rpartition("node_modules/")[2]
        if not package.get("resolved", "").startswith(f"{REGISTRY}{name}/-/"):
            problems.append(f"{path}: {key} does not come from {REGISTRY}{name}")
        if not package.get("integrity", "").startswith("sha512-"):
            problems.append(f"{path}: {key} has no sha512 checksum")
    return problems


def check_npmrc(text):
    """Install scripts stay off, and nothing else (such as another registry) is set."""
    lines = [line.strip() for line in text.splitlines()]
    if [line for line in lines if line and line[0] not in "#;"] != ["ignore-scripts=true"]:
        return [".npmrc: must contain only ignore-scripts=true"]
    return []


def check_tree(files):
    """files: {path: (git mode, content)}"""
    allowed = set()
    if ALLOWED_BINARIES in files:
        allowed = set(files[ALLOWED_BINARIES][1].decode("utf-8").split())
    problems = []
    for path, (mode, data) in files.items():
        if mode not in ("100644", "100755"):
            problems.append(f"{path}: symbolic links and submodules are not allowed")
            continue
        if AUTORUN.search(path):
            problems.append(f"{path}: can run commands when the folder is opened")
        problems += check_content(path, data, allowed)
        name = path.rpartition("/")[2]
        if name in ("package-lock.json", "npm-shrinkwrap.json"):
            problems += check_lockfile(path, data.decode("utf-8"))
        if name == "go.mod" and re.search(rb"^\s*replace\b", data, re.MULTILINE):
            problems.append(f"{path}: replace can swap a module for another one")
        if name == ".npmrc" and path != ".npmrc":
            problems.append(f"{path}: only the .npmrc in the root is allowed")
    if "package.json" in files:
        problems += check_npmrc(files.get(".npmrc", ("", b""))[1].decode("utf-8"))
    return problems


def tracked_files():
    listing = subprocess.run(["git", "ls-files", "-s", "-z"], check=True, capture_output=True).stdout
    files = {}
    for entry in listing.decode("utf-8").split("\0"):
        if entry:
            meta, path = entry.split("\t", 1)
            mode = meta.split()[0]
            files[path] = (mode, Path(path).read_bytes() if mode.startswith("100") else b"")
    return files


def main():
    files = tracked_files()
    problems = check_tree(files)
    for problem in problems:
        # ascii() keeps a file name from writing workflow commands or hidden characters to the log.
        print("::error::" + ascii(problem)[1:-1])
    print(f"{len(files)} files checked, {len(problems)} problems")
    return 1 if problems else 0


if __name__ == "__main__":
    sys.exit(main())

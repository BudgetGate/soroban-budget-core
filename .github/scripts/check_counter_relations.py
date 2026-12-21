#!/usr/bin/env python3
"""Assert the cost relations between the counter contract v1 and v2 snapshots.

The local-network workflow uses this instead of exact numbers: a protocol upgrade or a change in
network limits can move every cost, but v2 does more work than v1 by design. v2 adds three extra
persistent writes and three sha256 host calls, so it must use more CPU, write more bytes and have
exactly three more write entries than v1.

Usage: check_counter_relations.py <snapshot_v1.json> <snapshot_v2.json>
Exit codes: 0 relations hold, 1 a relation does not hold, 2 bad input or usage.
"""

import json
import sys

REQUIRED_FIELDS = ("cpu_instructions", "write_bytes", "write_entries", "read_entries")


def load_function(path):
    with open(path, encoding="utf-8") as f:
        data = json.load(f)
    functions = data.get("functions")
    if not isinstance(functions, list) or len(functions) != 1:
        raise ValueError(f"{path}: expected exactly one function in the snapshot")
    func = functions[0]
    if not isinstance(func, dict):
        raise ValueError(f"{path}: function entry is not an object")
    for field in REQUIRED_FIELDS:
        value = func.get(field)
        if isinstance(value, bool) or not isinstance(value, int):
            raise ValueError(f"{path}: function field {field!r} is missing or not an integer")
    return func


def check(v1, v2):
    problems = []
    if v2["cpu_instructions"] <= v1["cpu_instructions"]:
        problems.append(
            f"CPU instructions: v2 ({v2['cpu_instructions']}) must be greater than v1 ({v1['cpu_instructions']})"
        )
    if v2["write_entries"] != v1["write_entries"] + 3:
        problems.append(
            f"write entries: v2 ({v2['write_entries']}) must be v1 ({v1['write_entries']}) + 3"
        )
    if v2["write_bytes"] <= v1["write_bytes"]:
        problems.append(
            f"write bytes: v2 ({v2['write_bytes']}) must be greater than v1 ({v1['write_bytes']})"
        )
    if v1["write_entries"] < 1:
        problems.append(f"write entries: v1 ({v1['write_entries']}) must be at least 1")
    return problems


def main(argv):
    if len(argv) != 3:
        print(f"usage: {argv[0]} <snapshot_v1.json> <snapshot_v2.json>", file=sys.stderr)
        return 2
    try:
        v1 = load_function(argv[1])
        v2 = load_function(argv[2])
    except (OSError, ValueError) as err:
        print(f"error: {err}", file=sys.stderr)
        return 2
    problems = check(v1, v2)
    if problems:
        for problem in problems:
            print(f"::error::counter relation failed: {problem}")
        return 1
    print(f"v1: CPU {v1['cpu_instructions']}, write bytes {v1['write_bytes']}, write entries {v1['write_entries']}")
    print(f"v2: CPU {v2['cpu_instructions']}, write bytes {v2['write_bytes']}, write entries {v2['write_entries']}")
    print("counter relations hold: v2 uses more CPU and exactly three more write entries than v1.")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))

#!/usr/bin/env python3
"""Tests for check_counter_relations.py."""

import json
import os
import subprocess
import sys
import tempfile
import unittest

SCRIPT = os.path.join(os.path.dirname(os.path.abspath(__file__)), "check_counter_relations.py")


def snapshot(**fields):
    func = {
        "name": "bump",
        "cpu_instructions": 1000,
        "write_bytes": 80,
        "write_entries": 1,
        "read_entries": 3,
    }
    func.update(fields)
    return {"schema_version": "2.0", "functions": [func]}


class CheckCounterRelationsTest(unittest.TestCase):
    def run_script(self, v1, v2):
        with tempfile.TemporaryDirectory() as tmp:
            p1 = os.path.join(tmp, "v1.json")
            p2 = os.path.join(tmp, "v2.json")
            with open(p1, "w", encoding="utf-8") as f:
                json.dump(v1, f)
            with open(p2, "w", encoding="utf-8") as f:
                json.dump(v2, f)
            return subprocess.run(
                [sys.executable, SCRIPT, p1, p2],
                capture_output=True,
                text=True,
                check=False,
            )

    def test_relations_hold(self):
        result = self.run_script(snapshot(), snapshot(cpu_instructions=2000, write_bytes=380, write_entries=4, read_entries=6))
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("counter relations hold", result.stdout)

    def test_cpu_not_greater_fails(self):
        result = self.run_script(snapshot(), snapshot(cpu_instructions=1000, write_bytes=380, write_entries=4))
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        self.assertIn("CPU instructions", result.stdout)

    def test_write_entries_not_three_more_fails(self):
        result = self.run_script(snapshot(), snapshot(cpu_instructions=2000, write_bytes=380, write_entries=3))
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        self.assertIn("write entries", result.stdout)

    def test_write_bytes_not_greater_fails(self):
        result = self.run_script(snapshot(), snapshot(cpu_instructions=2000, write_bytes=80, write_entries=4))
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        self.assertIn("write bytes", result.stdout)

    def test_missing_field_is_bad_input(self):
        bad = snapshot()
        del bad["functions"][0]["write_entries"]
        result = self.run_script(snapshot(), bad)
        self.assertEqual(result.returncode, 2, result.stdout + result.stderr)
        self.assertIn("write_entries", result.stderr)

    def test_wrong_number_of_functions_is_bad_input(self):
        result = self.run_script({"schema_version": "2.0", "functions": []}, snapshot())
        self.assertEqual(result.returncode, 2, result.stdout + result.stderr)

    def test_usage_error(self):
        result = subprocess.run([sys.executable, SCRIPT], capture_output=True, text=True, check=False)
        self.assertEqual(result.returncode, 2)
        self.assertIn("usage:", result.stderr)


if __name__ == "__main__":
    unittest.main()

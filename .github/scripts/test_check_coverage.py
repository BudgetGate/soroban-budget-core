import os
import sys
import tempfile
import unittest

sys.path.insert(0, os.path.dirname(__file__))
import check_coverage as cc  # noqa: E402

M = cc.MODULE
PROFILE = f"""mode: atomic
{M}a.go:1.1,2.2 4 1
{M}a.go:3.1,4.2 6 0
{M}b.go:1.1,2.2 10 3
{M}cmd/genfixture/main.go:1.1,2.2 50 0
"""


def write(text):
    f = tempfile.NamedTemporaryFile("w", suffix=".out", delete=False, encoding="utf-8")
    f.write(text)
    f.close()
    return f.name


class CoverageTests(unittest.TestCase):
    def test_reads_statements_and_covered_per_file(self):
        files = cc.read_profile(write(PROFILE))
        self.assertEqual(files["a.go"], (10, 4))
        self.assertEqual(files["b.go"], (10, 10))

    def test_duplicate_blocks_are_merged_not_double_counted(self):
        files = cc.read_profile(write(f"mode: atomic\n{M}a.go:1.1,2.2 4 0\n{M}a.go:1.1,2.2 4 2\n"))
        self.assertEqual(files["a.go"], (4, 4))

    def test_genfixture_is_left_out_of_the_total_but_reported(self):
        counted, excluded = cc.split(cc.read_profile(write(PROFILE)))
        self.assertEqual(sorted(counted), ["a.go", "b.go"])
        self.assertEqual(sorted(excluded), ["cmd/genfixture/main.go"])
        text, total = cc.report(cc.read_profile(write(PROFILE)), None, 70.0)
        self.assertAlmostEqual(total, 70.0)
        self.assertIn("`cmd/genfixture/` is counted separately", text)

    def test_below_the_floor_fails_and_at_the_floor_passes(self):
        profile = write(PROFILE)
        floor = write("# comment\n70.1\n")
        self.assertEqual(cc.main([profile, "--floor-file", floor]), 1)
        floor = write("# comment\n70.0\n")
        self.assertEqual(cc.main([profile, "--floor-file", floor]), 0)

    def test_base_profile_adds_the_change_column(self):
        files = cc.read_profile(write(PROFILE))
        base = cc.read_profile(write(f"mode: atomic\n{M}a.go:1.1,2.2 10 10\n"))
        text, _ = cc.report(files, base, 0.0)
        self.assertIn("| Change |", text)
        self.assertIn("new |", text)  # b.go is not in the base
        self.assertIn("Change in this pull request", text)

    def test_floor_file_without_a_number_is_an_error(self):
        with self.assertRaises(SystemExit):
            cc.read_floor(write("# only a comment\n"))

    def test_not_a_cover_profile_is_an_error(self):
        with self.assertRaises(SystemExit):
            cc.read_profile(write("hello\n"))


if __name__ == "__main__":
    unittest.main()

"""Run with: python3 -m unittest discover .github/scripts"""

import unittest

from check_readme_version import check, newest_release

CHANGELOG = """# Changelog

## [Unreleased]

## [v0.2.8] - 2026-12-16

## [v0.2.7] - 2026-12-04
"""

README = """
V=v0.2.8; ASSET=budget-core-linux-amd64
$V = 'v0.2.8'; $A = 'budget-core-windows-amd64.exe'
for example `budget-core v0.2.8`. Releases from v0.2.4 also carry attestations.
"""


class CheckReadmeVersion(unittest.TestCase):
    def test_newest_release_skips_unreleased(self):
        self.assertEqual(newest_release(CHANGELOG), (0, 2, 8))

    def test_newest_release_needs_an_entry(self):
        with self.assertRaises(ValueError):
            newest_release("# Changelog\n")

    def test_current_readme_passes(self):
        self.assertEqual(check(CHANGELOG, README), [])

    def test_historical_statements_are_left_alone(self):
        self.assertEqual(check(CHANGELOG, README + "Added in v0.2.1, fixed in v0.2.3.\n"), [])

    def test_each_old_place_fails(self):
        cases = {
            "Linux and macOS steps": README.replace("V=v0.2.8", "V=v0.2.5"),
            "Windows steps": README.replace("'v0.2.8'", "'v0.2.5'"),
            "--version example": README.replace("`budget-core v0.2.8`", "`budget-core v0.2.5`"),
        }
        for place, text in cases.items():
            with self.subTest(place):
                problems = check(CHANGELOG, text)
                self.assertEqual(len(problems), 1)
                self.assertIn(place, problems[0])
                self.assertIn("v0.2.5, older than v0.2.8", problems[0])

    def test_new_release_in_changelog_fails_until_readme_follows(self):
        problems = check("## [v0.3.0] - 2027-01-01\n" + CHANGELOG, README)
        self.assertEqual(len(problems), 3)

    def test_a_place_that_disappeared_fails(self):
        problems = check(CHANGELOG, "V=v0.2.8\n$V = 'v0.2.8'\n")
        self.assertEqual(len(problems), 1)
        self.assertIn("--version example", problems[0])

    def test_docs_page_is_checked_by_name(self):
        problems = check(CHANGELOG, README.replace("v0.2.8", "v0.2.5"), "docs.md")
        self.assertTrue(all(p.startswith("docs.md:") for p in problems))
        self.assertEqual(len(problems), 3)


if __name__ == "__main__":
    unittest.main()

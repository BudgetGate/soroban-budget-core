import datetime
import io
import sys
import tempfile
import unittest
from contextlib import redirect_stderr, redirect_stdout
from pathlib import Path

sys.path.insert(0, str(Path(__file__).parent))
import check_changelog as cc  # noqa: E402

URL = cc.REPO_URL + "/releases/tag/"
TODAY = datetime.date(2026, 12, 20)


def changelog(sections, links=None):
    """sections: list of (version, date, body). links default to one per versioned section."""
    out = ["# Changelog", "", "Intro."]
    for version, date, body in sections:
        out += ["", f"## [{version}]" + (f" - {date}" if date else ""), ""]
        out += body.splitlines()
    out.append("")
    if links is None:
        links = [(v, URL + v) for v, _, _ in sections if v != "Unreleased"]
    out += [f"[{v}]: {u}" for v, u in links]
    return "\n".join(out) + "\n"


GOOD = [
    ("v0.2.8", "2026-12-16", "### Changed\n- Built with Go 1.26.12."),
    ("v0.2.7", "2026-12-04", "### Fixed\n- A fix."),
]


class CheckTest(unittest.TestCase):
    def test_present_section(self):
        errors, notes = cc.check(changelog(GOOD), "v0.2.7", TODAY)
        self.assertEqual(errors, [])
        self.assertEqual(notes, "### Fixed\n- A fix.\n")

    def test_missing_section(self):
        errors, notes = cc.check(changelog(GOOD), "v0.2.9", TODAY)
        self.assertEqual(len(errors), 1)
        self.assertIn("no section for v0.2.9", errors[0])
        self.assertIsNone(notes)

    def test_empty_section(self):
        errors, _ = cc.check(changelog([("v0.2.9", "2026-12-18", "\n  \n")] + GOOD), "v0.2.9", TODAY)
        self.assertTrue(any("v0.2.9 is empty" in e or "section for v0.2.9 is empty" in e for e in errors), errors)

    def test_tag_not_a_version(self):
        errors, _ = cc.check(changelog(GOOD), "release-1", TODAY)
        self.assertTrue(any("not a version" in e for e in errors))

    def test_unreleased_with_content_blocks_a_tag_only(self):
        text = changelog([("Unreleased", None, "- Something new.")] + GOOD, links=[(v, URL + v) for v, _, _ in GOOD])
        errors, _ = cc.check(text, "v0.2.8", TODAY)
        self.assertTrue(any("Unreleased section has entries" in e for e in errors), errors)
        errors, _ = cc.check(text, None, TODAY)
        self.assertEqual(errors, [])

    def test_empty_unreleased_is_fine(self):
        text = changelog([("Unreleased", None, "")] + GOOD, links=[(v, URL + v) for v, _, _ in GOOD])
        self.assertEqual(cc.check(text, "v0.2.8", TODAY)[0], [])

    def test_missing_and_wrong_links(self):
        text = changelog(GOOD, links=[("v0.2.8", URL + "v0.2.8")])
        self.assertTrue(any("link '[v0.2.7]" in e for e in cc.check(text, None, TODAY)[0]))
        text = changelog(GOOD, links=[("v0.2.8", URL + "v0.2.8"), ("v0.2.7", URL + "v0.2.6")])
        self.assertTrue(any("expected" in e for e in cc.check(text, None, TODAY)[0]))
        text = changelog(GOOD, links=[(v, URL + v) for v, _, _ in GOOD] + [("v9.9.9", URL + "v9.9.9")])
        self.assertTrue(any("v9.9.9 has no section" in e or "link for v9.9.9 has no section" in e for e in cc.check(text, None, TODAY)[0]))

    def test_dates(self):
        self.assertTrue(any("not YYYY-MM-DD" in e for e in cc.check(changelog([("v0.2.8", "2026-13-40", "- x")]), None, TODAY)[0]))
        self.assertTrue(any("has no date" in e for e in cc.check(changelog([("v0.2.8", None, "- x")]), None, TODAY)[0]))
        self.assertTrue(any("in the future" in e for e in cc.check(changelog([("v0.2.8", "2027-01-01", "- x")]), None, TODAY)[0]))

    def test_order_and_date_order(self):
        swapped = changelog([GOOD[1], GOOD[0]])
        self.assertTrue(any("newest to oldest" in e for e in cc.check(swapped, None, TODAY)[0]))
        newer_but_older_date = changelog([("v0.2.8", "2026-11-01", "- x"), ("v0.2.7", "2026-12-04", "- y")])
        self.assertTrue(any("later than" in e for e in cc.check(newer_but_older_date, None, TODAY)[0]))
        same_day = changelog([("v0.2.5", "2026-11-06", "- x"), ("v0.2.4", "2026-11-06", "- y")])
        self.assertEqual(cc.check(same_day, None, TODAY)[0], [])

    def test_duplicate_and_bad_headings(self):
        dup = changelog([GOOD[0], GOOD[0]])
        self.assertTrue(any("twice" in e for e in cc.check(dup, None, TODAY)[0]))
        bad = changelog(GOOD) + "\n## Oops\n"
        self.assertTrue(any("is not '## [vX.Y.Z]" in e for e in cc.check(bad, None, TODAY)[0]))

    def test_the_real_changelog_is_in_order(self):
        path = Path(__file__).resolve().parents[2] / "CHANGELOG.md"
        errors, _ = cc.check(path.read_text(encoding="utf-8"), None)
        self.assertEqual(errors, [])


class CommandLineTest(unittest.TestCase):
    def run_main(self, text, *args):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "CHANGELOG.md"
            path.write_text(text, encoding="utf-8")
            out, err = io.StringIO(), io.StringIO()
            with redirect_stdout(out), redirect_stderr(err):
                code = cc.main(["--file", str(path), *args])
            return code, out.getvalue(), err.getvalue(), Path(tmp)

    def test_notes_to_stdout(self):
        code, out, _, _ = self.run_main(changelog(GOOD), "--tag", "v0.2.8", "--notes", "-")
        self.assertEqual((code, out), (0, "### Changed\n- Built with Go 1.26.12.\n"))

    def test_notes_to_a_file(self):
        with tempfile.TemporaryDirectory() as tmp:
            target = Path(tmp) / "notes.md"
            code, out, _, _ = self.run_main(changelog(GOOD), "--tag", "v0.2.7", "--notes", str(target))
            self.assertEqual((code, out), (0, ""))
            self.assertEqual(target.read_text(encoding="utf-8"), "### Fixed\n- A fix.\n")

    def test_missing_section_fails(self):
        code, out, err, _ = self.run_main(changelog(GOOD), "--tag", "v1.0.0", "--notes", "-")
        self.assertEqual(code, 1)
        self.assertEqual(out, "")
        self.assertIn("no section for v1.0.0", err)

    def test_whole_file_check(self):
        code, _, err, _ = self.run_main(changelog(GOOD))
        self.assertEqual(code, 0)
        self.assertIn("is in order", err)


if __name__ == "__main__":
    unittest.main()

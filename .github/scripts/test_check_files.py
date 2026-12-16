"""Run with: python3 -m unittest discover .github/scripts"""

import json
import unittest

from check_files import ALLOWED_BINARIES, check_tree

PNG = b"\x89PNG\r\n\x1a\n\0"
NPMRC = {".npmrc": b"# comment\nignore-scripts=true\n", "package.json": b"{}"}


def lock(key="node_modules/a", **package):
    entry = {"resolved": "https://registry.npmjs.org/a/-/a-1.0.0.tgz", "integrity": "sha512-x", **package}
    return {"package-lock.json": json.dumps({"packages": {"": {}, key: entry}}).encode()}


def problems(files, mode="100644"):
    return check_tree({path: (mode, data) for path, data in files.items()})


class CheckTree(unittest.TestCase):
    def test_accepts(self):
        cases = {
            "source with emoji": {"a.go": "// ⚠️ ok 👩‍💻\n".encode()},
            "listed image": {"logo.png": PNG, ALLOWED_BINARIES: b"logo.png\n"},
            "lockfile": lock(),
            "nested package": lock("node_modules/b/node_modules/a"),
            "npm settings": NPMRC,
            "go.mod": {"go.mod": b"module x\n\nrequire y v1.0.0\n"},
        }
        for name, files in cases.items():
            with self.subTest(name):
                self.assertEqual(problems(files), [])

    def test_rejects(self):
        cases = {
            "direction override": {"a.ts": "x = 1 \u202e// no\n".encode()},
            "zero-width space": {"a.ts": "a\u200bb".encode()},
            "invisible payload": {"a.ts": "x\U000e0101".encode()},
            "repeated selectors": {"a.ts": "x\ufe0f\ufe0f".encode()},
            "unlisted image": {"logo.png": PNG},
            "Linux program": {"tool": b"\x7fELF\0", ALLOWED_BINARIES: b"tool"},
            "Windows program named as an image": {"a.png": b"MZ\0", ALLOWED_BINARIES: b"a.png"},
            "editor task": {".vscode/tasks.json": b"{}"},
            "agent settings": {"sub/.claude/settings.json": b"{}"},
            "other host": lock(resolved="https://evil.example/a/-/a-1.0.0.tgz"),
            "other package": lock(resolved="https://registry.npmjs.org/evil/-/evil-1.0.0.tgz"),
            "no checksum": lock(integrity=""),
            "go replace": {"go.mod": b"module x\n\nreplace y => ../y\n"},
            "install scripts on": {"package.json": b"{}"},
            "other registry": {**NPMRC, ".npmrc": b"ignore-scripts=true\nregistry=https://evil.example\n"},
        }
        for name, files in cases.items():
            with self.subTest(name):
                self.assertEqual(len(problems(files)), 1, problems(files))

    def test_rejects_links_and_submodules(self):
        for mode in ("120000", "160000"):
            self.assertEqual(len(problems({"a": b""}, mode)), 1)


if __name__ == "__main__":
    unittest.main()

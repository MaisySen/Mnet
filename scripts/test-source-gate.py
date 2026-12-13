import importlib.util
import os
import pathlib
import subprocess
import sys
import tempfile
import unittest

spec = importlib.util.spec_from_file_location(
    "source_gate", pathlib.Path(__file__).with_name("check-source.py")
)
gate = importlib.util.module_from_spec(spec)
spec.loader.exec_module(gate)


class SourceGateTests(unittest.TestCase):
    def test_plain_text(self):
        self.assertEqual(gate.scan(b"ordinary source and secrets.NAME references"), [])

    def test_private_key_marker(self):
        data = b"-----BEGIN " + b"PRIVATE KEY-----"
        self.assertEqual(gate.scan(data)[0], ("private key", 1))

    def test_generated_credentials(self):
        for prefix, length, label in [
            (b"ghp_", 36, "GitHub credential"),
            (b"mnet_", 32, "Mnet node credential"),
            (b"AIza", 35, "Google API credential"),
            (b"AKIA", 16, "AWS access key"),
        ]:
            with self.subTest(label=label):
                self.assertEqual(gate.scan(b"first line\n" + prefix + b"X" * length)[0], (label, 2))

    def test_unicode_dash(self):
        for code in (0x2013, 0x2014):
            self.assertEqual(gate.scan(("first\n" + chr(code)).encode()), [("forbidden dash", 2)])

    def test_other_github_token_kinds(self):
        # Actions, OAuth, user-to-server and refresh tokens share one shape.
        for kind in (b"o", b"u", b"s", b"r"):
            with self.subTest(kind=kind):
                data = b"token\n" + b"gh" + kind + b"_" + b"X" * 36
                self.assertEqual(gate.scan(data), [("GitHub credential", 2)])

    def test_wrapped_private_key_markers(self):
        for wrapper in (b"ENCRYPTED PRIVATE KEY", b"PGP PRIVATE KEY BLOCK"):
            with self.subTest(wrapper=wrapper):
                self.assertEqual(gate.scan(b"-----BEGIN " + wrapper + b"-----"), [("private key", 1)])

    def test_google_oauth_client_secret(self):
        data = b"a\nb\n" + b"GOCSPX" + b"-" + b"x" * 28
        self.assertEqual(gate.scan(data), [("Google OAuth client secret", 3)])

    def test_signing_store_file_names(self):
        for name in ("android/release.jks", "debug.keystore", "ios/dist.p12", "AuthKey_ABC.p8", "x.mobileprovision", "cert.PFX"):
            with self.subTest(name=name):
                self.assertEqual(gate.path_finding(pathlib.PurePosixPath(name)), "signing key or provisioning file")
        for name in ("docs/keystore.md", "scripts/check-source.py", "android/app/src/main/res/xml/backup_rules.xml"):
            with self.subTest(name=name):
                self.assertIsNone(gate.path_finding(pathlib.PurePosixPath(name)))


class SourceGateCommandTests(unittest.TestCase):
    """The command as CI runs it, against throwaway repositories."""

    SCRIPT = pathlib.Path(__file__).with_name("check-source.py")

    def directory(self):
        holder = tempfile.TemporaryDirectory()
        self.addCleanup(holder.cleanup)
        return pathlib.Path(holder.name)

    def repository(self, files):
        root = self.directory()
        subprocess.run(["git", "init", "-q", str(root)], check=True)
        for name, data in files.items():
            path = root / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(data)
        if files:
            subprocess.run(["git", "-C", str(root), "add", "--", *files], check=True)
        return root

    def gate(self, cwd):
        environment = {key: value for key, value in os.environ.items() if not key.startswith("GIT_")}
        return subprocess.run([sys.executable, str(self.SCRIPT)], cwd=cwd, env=environment,
                              capture_output=True, text=True)

    def test_clean_repository_reports_how_much_it_read(self):
        result = self.gate(self.repository({"a.txt": b"plain\n", "dir/b.txt": b"plain\n"}))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("2 tracked files", result.stdout)

    def test_finding_fails_without_printing_the_value(self):
        secret = "ghp_" + "Q" * 36
        root = self.repository({"a.txt": b"plain\n", "dir/b.txt": ("one\n" + secret + "\n").encode()})
        result = self.gate(root)
        self.assertEqual(result.returncode, 1)
        self.assertIn("FAIL dir/b.txt:2: GitHub credential", result.stderr)
        self.assertNotIn(secret, result.stdout + result.stderr)
        self.assertNotIn("clean", result.stdout)

    def test_subdirectory_run_still_reads_the_whole_repository(self):
        secret = "ghp_" + "Q" * 36
        root = self.repository({"top.txt": secret.encode(), "dir/b.txt": b"plain\n"})
        result = self.gate(root / "dir")
        self.assertEqual(result.returncode, 1, "a run from a subdirectory skipped the rest of the repository")
        self.assertIn("FAIL top.txt:1: GitHub credential", result.stderr)

    def test_nothing_read_is_not_clean(self):
        result = self.gate(self.repository({}))
        self.assertNotEqual(result.returncode, 0, "an empty file listing was reported clean")
        self.assertNotIn("clean", result.stdout)

    def test_tracked_signing_store_fails(self):
        result = self.gate(self.repository({"android/release.jks": b"\0\1binary", "a.txt": b"plain\n"}))
        self.assertEqual(result.returncode, 1)
        self.assertIn("FAIL android/release.jks: signing key or provisioning file", result.stderr)

    def test_outside_a_repository_fails(self):
        result = self.gate(self.directory())
        self.assertNotEqual(result.returncode, 0)
        self.assertNotIn("clean", result.stdout)


if __name__ == "__main__":
    unittest.main()

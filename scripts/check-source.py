#!/usr/bin/env python3
"""Fail closed on high-signal tracked-source leaks without printing values."""
import pathlib
import re
import subprocess
import sys

RULES = {
    "private key": rb"-----BEGIN (?:(?:RSA |EC |OPENSSH |DSA |ENCRYPTED )?PRIVATE KEY|PGP PRIVATE KEY BLOCK)-----",
    "GitHub credential": rb"(?:gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{40,})",
    "Google API credential": rb"AIza[A-Za-z0-9_-]{35}",
    "Google OAuth client secret": rb"GOCSPX-[A-Za-z0-9_-]{28}",
    "AWS access key": rb"AKIA[A-Z0-9]{16}",
    "Mnet node credential": rb"mnet_[A-Za-z0-9_-]{32}(?![A-Za-z0-9_])",
}
# Binary signing stores hold a key no text pattern can see. No tracked file
# may have one of these names, whatever it contains.
KEY_STORE_SUFFIXES = {".jks", ".keystore", ".p12", ".pfx", ".p8", ".mobileprovision"}


def path_finding(path):
    if path.suffix.lower() in KEY_STORE_SUFFIXES:
        return "signing key or provisioning file"
    return None


def scan(data):
    findings = []
    for label, pattern in RULES.items():
        for match in re.finditer(pattern, data):
            findings.append((label, data[:match.start()].count(b"\n") + 1))
    if b"\0" not in data[:8000]:
        text = data.decode("utf-8", "replace")
        for number, line in enumerate(text.splitlines(), 1):
            if "\u2013" in line or "\u2014" in line:
                findings.append(("forbidden dash", number))
    return findings


def main():
    # Always the whole repository: git ls-files lists only the current
    # directory's subtree, so a run from a subdirectory would skip the rest.
    top = subprocess.run(["git", "rev-parse", "--show-toplevel"], check=True, capture_output=True, text=True)
    root = pathlib.Path(top.stdout.rstrip("\n"))
    result = subprocess.run(["git", "-C", str(root), "ls-files", "-z"], check=True, capture_output=True)
    failed = False
    read = 0
    for raw in result.stdout.split(b"\0"):
        if not raw:
            continue
        name = pathlib.PurePosixPath(raw.decode())
        label = path_finding(name)
        if label:
            print(f"FAIL {name}: {label}", file=sys.stderr)
            failed = True
        path = root / name
        if path.is_symlink() or not path.is_file():
            continue
        read += 1
        for label, line in scan(path.read_bytes()):
            # Only location/type are emitted; never print the credential.
            print(f"FAIL {name}:{line}: {label}", file=sys.stderr)
            failed = True
    if read == 0:
        # An empty listing means nothing was checked, not that it is clean.
        print("FAIL no tracked file was read", file=sys.stderr)
        return 1
    if failed:
        return 1
    print(f"clean: {read} tracked files, credential patterns and dash style")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

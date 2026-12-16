#!/usr/bin/env python3
"""Check Git objects before publication. Never print matched values or private paths."""
import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import sys

ZERO = "0" * 40
MAX_BYTES = 8 * 1024 * 1024
NOREPLY = re.compile(rb"(?:[\w.+-]+@users\.noreply\.github\.com|noreply@github\.com)", re.I)
RULES = {
    "provider credential": rb"(?<!\w)(?:sk-(?:(?:proj|live|svcacct|ant-api\d+|or-v1)-)?[\w-]{24,}|gh[pousr]_\w{30,}|github_pat_\w{40,}|AIza[\w-]{35}|xox[baprs]-[\w-]{20,}|(?:AKIA|ASIA)[A-Z0-9]{16}|\d{8,12}:[\w-]{34,}|ya29\.[\w-]{25,})",
    "credential assignment": rb"""(?i)\b(?:api[_-]?key|access[_-]?token|refresh[_-]?token|client[_-]?secret|password|bot[_-]?token)["']?\s*[:=]\s*["']?[A-Za-z0-9+/_=-]{28,}""",
    "database credentials": rb"(?i)\b(?:postgres(?:ql)?|mysql|redis)://[^:/\s]+:[^@\s/]+@(?!localhost[:/]|127\.0\.0\.1[:/]|postgres[:/])[\w.-]+",
    "private key": rb"-----BEGIN (?:[A-Z0-9]+ )?PRIVATE KEY-----",
    "session": rb"(?i)\b(?:pcas_session=[\w-]{32,}|Bearer\s+[a-z\d._~+/-]{32,}|eyJ[\w-]{12,}\.eyJ[\w-]{8,}\.[\w-]{8,})",
    "personal mailbox": rb"(?i)(?<![\w.+-])[\w.+-]+@(?:gmail|googlemail|outlook|hotmail|yahoo|icloud|protonmail|163|qq)\.com\b",
    "phone or identity number": rb"(?<![\w.])(?:1[3-9]\d[ -]?\d{4}[ -]?\d{4}|[1-9]\d{5}(?:19|20)\d{6}\d{3}[\dXx])(?!\w)",
    "transaction number": r"(?:订单|运单|会员|物流|快递|学号|护照|银行卡)(?:编号|号码|号)?[：: #A-Za-z-]{0,10}\d{8,20}".encode(),
    "social handle": rb"(?<![\w.])@[A-Za-z_]\w{2,}\d{5,}\b",
    "personal directory": rb"(?:/Users/|[A-Za-z]:\\Users\\|/home/(?!runner/))[\w.-]+/",
}
PATTERNS = [(label, re.compile(pattern)) for label, pattern in RULES.items()]
PRIVATE_EXT = {".db", ".sqlite", ".sqlite3", ".dump", ".sqlitedb", ".hnsw", ".pem",
               ".p12", ".key", ".pfx", ".log", ".har", ".bak", ".zip", ".tar",
               ".tgz", ".gz", ".xz", ".bz2", ".7z", ".rar", ".pdf"}
PRIVATE_DIRS = {"test-results", "playwright-report", "pcas-v2-private", "node_modules"}
PRIVATE_FILES = {".env", ".privacy-blocklist.local", "id_rsa", "id_ed25519", "auth.json",
                 "agent-tokens.json", "credentials.json", "gitleaks-report.json"}


def git(*args):
    return subprocess.run(["git", "--no-replace-objects", *args], check=True,
                          stdout=subprocess.PIPE, stderr=subprocess.PIPE).stdout


def local_terms():
    common = Path(os.fsdecode(git("rev-parse", "--path-format=absolute", "--git-common-dir").strip()))
    candidates = [common / "privacy" / "terms", common.parent / ".privacy-blocklist.local",
                  Path(".privacy-blocklist.local")]
    if os.environ.get("PCAS_PRIVACY_BLOCKLIST"):
        candidates.append(Path(os.environ["PCAS_PRIVACY_BLOCKLIST"]))
    terms = set()
    for path in set(candidates):
        if path.is_symlink():
            raise ValueError("unsafe term file")
        if path.exists():
            for line in path.read_bytes().splitlines():
                if line.strip() and not line.lstrip().startswith(b"#"):
                    terms.add(line.strip().lower())
    return terms


def check_text(data, label):
    for kind, pattern in PATTERNS:
        match = pattern.search(data)
        if match:
            number = data.count(b"\n", 0, match.start()) + 1
            raise ValueError(f"{label} line {number}: {kind}")
    if terms:
        lower = data.lower()
        if any(term in lower for term in terms):
            raise ValueError(f"{label}: private term")


def identity(line):
    match = re.search(rb"<([^<>]+)> \d+ [+-]\d{4}$", line)
    if not match or not NOREPLY.fullmatch(match[1]):
        raise ValueError("use your GitHub noreply address for author, committer and tagger")
    check_text(line, "identity")


def check_file(path, oid):
    check_text(path, "file name")
    filename = Path(os.fsdecode(path).lower())
    name = filename.name
    if (name in PRIVATE_FILES or name.startswith(".env.") and name != ".env.example"
            or filename.suffix in PRIVATE_EXT or PRIVATE_DIRS.intersection(filename.parts)
            or filename.as_posix() == "config/models.json" or name.endswith((".db-wal", ".db-shm"))):
        raise ValueError("private file, log, database or archive")
    if oid in checked:
        return
    if int(git("cat-file", "-s", oid)) > MAX_BYTES:
        raise ValueError("file over 8 MiB requires private review")
    data = git("cat-file", "blob", oid)
    if b"\0" in data or data.startswith(b"version https://git-lfs.github.com/spec/"):
        raise ValueError("binary or LFS content requires private review")
    data.decode("utf-8")
    check_text(data, "file")
    checked.add(oid)


def changes(*args):
    raw = git(*args, "--raw", "-z", "--no-abbrev", "--no-renames",
              "--diff-filter=ACMRTUXB", "--no-ext-diff", "--ignore-submodules=none", "--")
    fields = raw.split(b"\0")
    if len(fields) % 2 != 1 or fields[-1]:
        raise ValueError("unreadable diff")
    for header, path in zip(fields[::2], fields[1::2]):
        _, mode, _, oid, _ = header.split()
        if mode not in (b"100644", b"100755"):
            raise ValueError("non-regular file requires private review")
        try:
            check_file(path, oid.decode())
        except ValueError as err:
            # An object ID locates the file without publishing its name.
            raise ValueError(f"object {oid[:12].decode()}: {err}") from err


def metadata(kind, oid):
    raw = git("cat-file", kind, oid)
    header, _, message = raw.partition(b"\n\n")
    for line in header.splitlines():
        if line.startswith((b"author ", b"committer ", b"tagger ")):
            identity(line)
        if line.startswith(b"tag "):
            check_text(line, "tag")
    check_text(message, kind)


def revisions(old, new, remote):
    if not all(re.fullmatch("[0-9a-f]{40}", oid) for oid in (new, old)):
        raise ValueError("invalid revision")
    if new == ZERO:
        return
    if git("rev-parse", "--is-shallow-repository").strip() != b"false":
        raise ValueError("full Git history required")
    while git("cat-file", "-t", new).strip() == b"tag":
        metadata("tag", new)
        new = git("cat-file", "tag", new).splitlines()[0].split()[1].decode()
    git("rev-parse", "--verify", new + "^{commit}")
    if old != ZERO:
        exclude = ["^" + old + "^{commit}"]
    elif remote:
        # Only exclude refs known at this destination, never other forks.
        remotes = git("remote").decode().splitlines()
        exclude = ["--not", "--remotes=" + remote] if remote in remotes else []
    else:
        exclude = []
    for line in git("rev-list", "--reverse", "--parents", new, *exclude).decode().splitlines():
        sha, *parents = line.split()
        try:
            metadata("commit", sha)
            # Each side branch is visited separately. Include merge conflict resolutions.
            changes("diff-tree", "--root", "--no-commit-id", "-r", *parents[:1], sha)
        except ValueError as err:
            raise ValueError(f"commit {sha[:12]}: {err}") from err


def main():
    parser = argparse.ArgumentParser()
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--staged", action="store_true")
    mode.add_argument("--commit-msg", type=Path)
    mode.add_argument("--push", metavar="REMOTE")
    mode.add_argument("--range", nargs=2, metavar=("BASE", "HEAD"))
    mode.add_argument("--event", type=Path)
    args = parser.parse_args()
    if args.staged or args.commit_msg:
        for key in ("GIT_AUTHOR_IDENT", "GIT_COMMITTER_IDENT"):
            identity(git("var", key).rstrip())
        if args.staged:
            changes("diff", "--cached")
        else:
            check_text(args.commit_msg.read_bytes(), "commit message")
    elif args.push:
        for line in sys.stdin.buffer:
            src, new, dst, old = line.split()
            if new.decode() != ZERO:
                check_text(src + b"\n" + dst, "ref")
                revisions(old.decode(), new.decode(), args.push)
    elif args.event:
        event = json.loads(args.event.read_bytes())
        if "pull_request" in event:
            pr = event["pull_request"]
            for value in (pr["title"], pr["body"] or "", pr["head"]["ref"]):
                check_text(value.encode(), "pull request")
            revisions(pr["base"]["sha"], pr["head"]["sha"], None)
        else:
            check_text(event["ref"].encode(), "ref")
            old = event["before"]
            if old == ZERO:
                default = event["repository"]["default_branch"]
                old = git("rev-parse", "--verify", "refs/remotes/origin/" + default).decode().strip()
            revisions(old, event["after"], None)
    else:
        revisions(*args.range, None)


if __name__ == "__main__":
    checked = set()
    try:
        terms = local_terms()
        main()
    except (OSError, subprocess.CalledProcessError, UnicodeError, KeyError, json.JSONDecodeError):
        sys.exit("Privacy check could not read all input. Check Git history, files and configuration.")
    except ValueError as error:
        sys.exit(f"Privacy check blocked publication: {error}")

"""Integration checks use only disposable repositories and generated examples."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parent.parent
GUARD = ROOT / "scripts/privacy_guard.py"
SAFE = "example@users.noreply.github.com"
PRIVATE = "sample" + "@" + "gmail.com"
ZERO = "0" * 40


class PublicationChecks(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.repo = Path(temp.name)
        self.env = {k: v for k, v in os.environ.items()
                    if not k.startswith(("GIT_", "PCAS_"))}
        self.env.update(GIT_CONFIG_GLOBAL=os.devnull, GIT_CONFIG_NOSYSTEM="1")
        self.git("init", "-q", "-b", "main")
        self.git("config", "user.name", "Example")
        self.git("config", "user.email", SAFE)
        self.put("note", "example@example.org")
        self.base = self.commit()

    def command(self, *args, blocked=False, stdin=""):
        result = subprocess.run(args, cwd=self.repo, env=self.env, text=True,
                                input=stdin, capture_output=True)
        self.assertEqual(result.returncode != 0, blocked, result.stderr)
        self.assertNotIn(PRIVATE, result.stderr + result.stdout)
        return result.stdout.strip()

    def git(self, *args, **kwargs):
        return self.command("git", *args, **kwargs)

    def put(self, name, value):
        (self.repo / name).write_text(value)
        self.git("add", "-f", name)

    def commit(self, message="test: use synthetic data"):
        self.git("commit", "-qm", message)
        return self.git("rev-parse", "HEAD")

    def guard(self, *args, **kwargs):
        self.command(sys.executable, "-I", GUARD, *args, **kwargs)

    def test_index_wins_over_unstaged_edits_and_blocks_private_files(self):
        self.put("note", "++ " + PRIVATE)
        (self.repo / "note").write_text("safe")
        self.guard("--staged", blocked=True)
        self.put("note", "example@example.org")
        (self.repo / "note").write_text(PRIVATE)
        self.guard("--staged")
        for filename, value in [(".env.local", "x"), ("x.zip", "x"),
                                ("trace", "a\0b"), ("note", "sk-" + "a" * 44),
                                ("note", "订单号 " + "9" * 11), (PRIVATE, "ok")]:
            with self.subTest(filename=filename):
                self.put(filename, value)
                self.guard("--staged", blocked=True)
                self.git("restore", "--staged", filename)

    def test_push_scans_every_commit_even_when_last_commit_removes_value(self):
        self.put("note", PRIVATE)
        self.commit()
        self.put("note", "safe")
        head = self.commit()
        self.git("remote", "add", "origin", ".")
        self.git("update-ref", "refs/remotes/origin/main", self.base)
        for old in (ZERO, self.base):
            self.guard("--push=origin", stdin=f"refs/heads/topic {head} refs/heads/topic {old}\n", blocked=True)
        self.guard("--push=origin", stdin=f"(delete) {ZERO} refs/heads/topic {head}\n")

    def test_messages_tags_merge_resolutions_and_nonpublic_identities(self):
        self.put("safe", "synthetic")
        good = self.commit()
        self.guard("--range", self.base, good)
        self.git("tag", "-a", "demo", "-m", PRIVATE)
        self.guard("--range", good, self.git("rev-parse", "demo"), blocked=True)
        self.git("switch", "-qc", "topic", self.base)
        self.put("second", "other")
        self.commit()
        self.git("merge", "--no-commit", "main")
        self.put("resolution", PRIVATE)
        self.guard("--range", good, self.commit(), blocked=True)
        self.git("switch", "-q", "main")
        self.put("note", "safe")
        self.guard("--range", good, self.commit(PRIVATE), blocked=True)
        self.git("config", "user.email", "hidden@example.org")
        self.guard("--staged", blocked=True)
        self.put("note", "changed")
        self.guard("--range", self.git("rev-parse", "HEAD"),
                   self.commit(), blocked=True)

    def test_installed_hooks_work_in_another_worktree_and_keep_terms_private(self):
        for path in [".githooks", "scripts"]:
            (self.repo / path).mkdir()
        for path in [*ROOT.glob(".githooks/*"), GUARD, ROOT / "scripts/install-git-hooks.sh"]:
            shutil.copy(path, self.repo / path.relative_to(ROOT))
        self.command("bash", "scripts/install-git-hooks.sh")
        (self.repo / ".git/privacy/terms").write_text("unique-private-example\n")
        self.git("worktree", "add", "-qb", "other", "other")
        self.repo = self.repo / "other"
        self.put("note", "UNIQUE-PRIVATE-EXAMPLE")
        self.git("commit", "-qm", "test: staged", blocked=True)
        self.put("note", "ok")
        self.git("commit", "-qm", PRIVATE, blocked=True)
        self.commit()

    def test_author_override_and_push_event_do_not_depend_on_checkout(self):
        self.env["GIT_AUTHOR_EMAIL"] = "private@example.org"
        self.guard("--staged", blocked=True)
        self.env.pop("GIT_AUTHOR_EMAIL")
        self.put("note", "access_token=" + "A" * 40)
        head = self.commit()
        self.git("switch", "--detach", self.base)
        event = self.repo / "event.json"
        event.write_text(json.dumps({"ref": "refs/heads/test",
                                    "before": self.base, "after": head}))
        self.guard("--event", event, blocked=True)

    def test_pr_text_and_ci_output(self):
        event = self.repo / "event.json"
        event.write_text(json.dumps({"pull_request": {"title": "ok", "body": PRIVATE,
                         "head": {"ref": "safe", "sha": self.base}, "base": {"sha": self.base}}}))
        self.guard("--event", event, blocked=True)
        command = [sys.executable, ROOT / "scripts/ci_test.py", sys.executable, "-c"]
        timing = "--- PASS: TestExample (0.10s)"
        self.assertEqual(self.command(*command, f"print({PRIVATE!r}); print({timing!r})"), timing)
        self.command(*command, f"raise SystemExit({PRIVATE!r})", blocked=True)


if __name__ == "__main__":
    unittest.main()

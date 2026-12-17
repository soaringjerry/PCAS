"""Publish only test identifiers and timings. Keep raw test output off Actions logs."""
import re
import subprocess
import sys

# scripts/test-durations.sh consumes these top-level Go test timings.
timing = re.compile(rb"--- (?:PASS|FAIL|SKIP): Test[A-Za-z0-9_]+ \([0-9.]+s\)")
package = re.compile(rb"(?:ok|FAIL)\s+github\.com/soaringjerry/PCAS/[\w./-]+(?:\s+[0-9.]+s)?")
browser = re.compile(rb"\s*\d+ (?:passed|failed|skipped|flaky|did not run)(?: \([0-9.sm ]+\))?")
browser_fail = re.compile(rb"^\s+\d+\)\s+(?:\[[^\]]+\]\s+\xe2\x80\xba\s+)?tests/[A-Za-z0-9_./-]+\.spec\.ts:\d+:\d+")

if __name__ == "__main__":
    with subprocess.Popen(sys.argv[1:], stdout=subprocess.PIPE, stderr=subprocess.STDOUT) as proc:
        for line in proc.stdout:
            clean = line.rstrip()
            if any(rule.fullmatch(clean) for rule in (timing, package, browser)):
                print(clean.decode(), flush=True)
            elif match := browser_fail.match(clean):
                print(match.group(0).decode(), flush=True)
    if proc.returncode:
        sys.exit("Test command failed. Run the same command locally for private diagnostics.")

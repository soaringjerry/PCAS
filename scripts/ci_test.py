"""Publish only test identifiers and timings. Keep raw test output off Actions logs."""
import re
import subprocess
import sys

# scripts/test-durations.sh consumes these top-level Go test timings.
timing = re.compile(rb"--- (?:PASS|FAIL|SKIP): Test[A-Za-z0-9_]+ \([0-9.]+s\)")
package = re.compile(rb"(?:ok|FAIL)\s+github\.com/soaringjerry/PCAS/[\w./-]+(?:\s+[0-9.]+s)?")
browser = re.compile(rb"\s*\d+ (?:passed|failed|skipped|flaky|did not run)(?: \([0-9.sm ]+\))?")

if __name__ == "__main__":
    with subprocess.Popen(sys.argv[1:], stdout=subprocess.PIPE, stderr=subprocess.STDOUT) as proc:
        for line in proc.stdout:
            if any(rule.fullmatch(line.rstrip()) for rule in (timing, package, browser)):
                print(line.decode().rstrip(), flush=True)
    if proc.returncode:
        sys.exit("Test command failed. Run the same command locally for private diagnostics.")

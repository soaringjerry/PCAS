#!/usr/bin/env bash
# Install a reviewed copy so checking out another branch cannot replace the hooks.
set -euo pipefail
root=$(git rev-parse --show-toplevel)
common=$(git rev-parse --path-format=absolute --git-common-dir)
dest="$common/privacy/hooks"
existing=$(git config --get core.hooksPath || true)
if [[ -n "$existing" && "$existing" != "$dest" ]]; then
  echo "Another hook directory is configured. Integrate the privacy checks there." >&2
  exit 1
fi
if [[ -z "$existing" ]] && find "$common/hooks" -type f -executable ! -name '*.sample' -print -quit | grep -q .; then
  echo "Existing Git hooks detected. Integrate the privacy checks there." >&2
  exit 1
fi
umask 077
mkdir -p "$dest"
install -m 700 "$root/scripts/privacy_guard.py" "$dest/"
for hook in pre-commit commit-msg pre-push; do
  install -m 700 "$root/.githooks/$hook" "$dest/"
done
git config --local core.hooksPath "$dest"
echo "Installed privacy checks for this repository and its linked worktrees."

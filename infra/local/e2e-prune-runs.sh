#!/usr/bin/env sh
# Keeps at most KEEP-1 earlier e2e run folders under ARTIFACTS, so that with the run about to start
# no more than KEEP exist (runner stacks/e2e.md → artifact rotation). `make e2e-run` creates the run
# folder on the host before the runner starts (for the control loop and the stack's logs), so a run
# whose stack never became healthy still leaves a folder: the runner's own rotation (scripts/run.sh)
# would never see it. Run folders are matched with a glob, never find -regex.
#
# Usage: e2e-prune-runs.sh <artifacts-dir> <keep>
set -eu
ARTIFACTS="${1:?artifacts dir}"
KEEP="${2:-2}"
[ -d "$ARTIFACTS" ] || exit 0
runs=$(find "$ARTIFACTS" -mindepth 1 -maxdepth 1 -type d \
  -name '[0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9]T[0-9][0-9][0-9][0-9][0-9][0-9]Z' | sort)
count=$(printf '%s\n' "$runs" | grep -c . || true)
excess=$((count - KEEP + 1))
[ "$excess" -gt 0 ] || exit 0
printf '%s\n' "$runs" | head -n "$excess" | while IFS= read -r run; do
  case "$run" in
    "$ARTIFACTS"/[0-9]*T[0-9]*Z) echo "e2e: pruning $run"; rm -rf -- "$run" ;;
  esac
done

#!/usr/bin/env bash
# Runs the suite into artifacts/<E2E_RUN_ID>, then rotates run folders and rebuilds the shared
# allure-results (a derived view holding the latest run only). Exits with the suite's exit code.
set -u
: "${E2E_RUN_ID:?E2E_RUN_ID is set by make e2e-run}"
BASE="${E2E_ARTIFACTS_DIR:-/app/artifacts}"
RUN="$BASE/$E2E_RUN_ID"
KEEP="${E2E_ARTIFACTS_RETENTION_COUNT:-2}"

mkdir -p "$RUN"/reports "$RUN"/videos "$RUN"/screenshots "$RUN"/logs/api "$RUN"/allure-results \
  "$BASE/allure-results" "$BASE/allure-report"

# The app is reached on localhost inside this container, a secure context for the browser (WebCrypto).
node scripts/forward.mjs &
sleep 1

echo "e2e: waiting for the app to be ready"
for _ in $(seq 1 90); do
  curl -fsS -o /dev/null "${BASE_URL}/api/v1/ready" && break
  sleep 2
done

./node_modules/.bin/playwright test
code=$?

# Rotation: a glob, never find -regex (GNU find's default dialect makes \{8\} literal).
mapfile -t runs < <(find "$BASE" -maxdepth 1 -type d -name '[0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9]T[0-9][0-9][0-9][0-9][0-9][0-9]Z' | sort)
excess=$(( ${#runs[@]} - KEEP ))
for (( i = 0; i < excess; i++ )); do echo "e2e: pruning ${runs[$i]}"; rm -rf "${runs[$i]}"; done

# Shared results: clear the contents (never the bind-mounted directory itself), copy the latest run.
find "$BASE/allure-results" -mindepth 1 -maxdepth 1 -exec rm -rf {} +
cp -r "$RUN/allure-results/." "$BASE/allure-results/"

case "${E2E_ARTIFACTS_TARGET_TYPE:-LOCAL_FOLDER}" in
  S3|AZURE_BLOB) echo "e2e: run folder ready for upload to ${E2E_ARTIFACTS_TARGET}/${E2E_RUN_ID}/" ;;
esac
exit $code

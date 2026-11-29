# Minimal Allure report server, built from an allowed base image (the community
# allure-docker-service image is blocked by org policy). Uses Allure's own engine via the
# `allure-commandline` npm package — we package it, we don't reimplement reporting.
#
# It watches a mounted allure-results directory, regenerates the report when the results change
# (preserving a bounded history/trend), and serves the generated report with a plain static file
# server — report only, no API and no Swagger (see .agents/context/stacks/e2e.md). Lives in the dev
# stack (a long-lived tool), NOT in the ephemeral e2e instance.

FROM node:20-bookworm-slim

# Allure CLI needs a JRE; python3 serves the generated report; node runs the history pruning.
RUN apt-get update \
 && apt-get install -y --no-install-recommends default-jre-headless python3 \
 && rm -rf /var/lib/apt/lists/*

# Pin the Allure CLI version (bump deliberately, like any other tool).
RUN npm install -g allure-commandline@2.30.0

COPY entrypoint.sh /usr/local/bin/entrypoint.sh
RUN chmod +x /usr/local/bin/entrypoint.sh

# Internal serving port (mapped to ${ALLURE_HOST_PORT} on the host by docker-compose).
EXPOSE 5050

# This image deliberately stays root: /results and /report are bind mounts owned by the invoking
# user on the host, and the entrypoint's first act is `mkdir /results/history` for the trends loop.
# Under rootless podman a non-root container uid cannot write them, with or without
# `--userns=keep-id`; only keep-id plus the HOST uid can, which ties compose to podman (Docker
# rejects keep-id). Dev-stack tooling, never deployed, serving a generated report with no API.
# nosemgrep: dockerfile.security.missing-user-entrypoint.missing-user-entrypoint -- stays root on purpose: rootless podman bind mounts are unwritable to a non-root uid (see above); dev-only, never deployed.
ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]

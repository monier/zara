# Containerised e2e runner. The image tag and @playwright/test are pinned to the same exact version
# (runner stacks/e2e.md → Playwright version lockstep); bump both together.
FROM mcr.microsoft.com/playwright:v1.65.0-noble
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY . .
RUN chmod a+x scripts/run.sh
# Container-side artifacts root: the bind mount of the host target. Never E2E_ARTIFACTS_TARGET.
ENV E2E_ARTIFACTS_DIR=/app/artifacts
ENTRYPOINT ["./scripts/run.sh"]

# Context: Git workflow — Zara

The runner's `standards/git-workflow.md` applies, with these repository choices:

- Default branch `main`, remote `origin`.
- First development (the ten foundation drafts): work directly on `main`, validated by the
  developer; one commit per draft, pushed to `origin/main` once `make check` and `make e2e-run`
  are green. No pull request — nothing to merge.
- After that phase: branch per change as `<type>/<desc>` (no ticket system yet — ask before
  inventing one), Conventional-Commit messages via `generate-commit-message`, pull requests via
  `draft-pull-request`.
- Never commit `.env`, `plans/` or `temp/` (all git-ignored).

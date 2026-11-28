# Telegram notifications project guidance

This repository is a standalone outbound Telegram notification API. It does not use AI Flow for execution. Jira issues use template V3 and AI Flow Workflow v2.

- Follow [the Workspaces engineering principles](https://github.com/jooservices/ai-flow-v2/blob/develop/standards/engineering-principles.md) for code quality, tests and Git delivery.
- Start from a JOOTN Jira ticket; use one ticket worktree and one pull request per coherent change.
- Run `make precheck` before commit and `make verify` with an isolated PostgreSQL 18 database before PR. Do not use a production database for tests.
- Keep credentials in environment variables or an approved secret store. Never commit `.env` files, bot tokens or database credentials.
- Use [the MVP decision record](docs/decisions/0001-mvp-scope.md) and [API contract](api/openapi.yaml) as product boundaries. Telegram delivery and registration are outside JOOTN-3.

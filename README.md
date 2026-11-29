# Telegram notifications

A shared outbound Telegram notification service for JOOservices producer projects. The current increment exposes health checks, a secure bot and destination registry, producer grants, durable idempotent text submission, receipt lookup, bounded Telegram delivery with shared pacing, operator delivery history, and scheduled retention cleanup. The worker is invoked one batch at a time; continuous scheduling remains a later increment.

- [Business Requirements](https://jooservices.atlassian.net/wiki/pages/viewpage.action?pageId=22578074)
- [MVP decision record](docs/decisions/0001-mvp-scope.md)
- [API contract](api/openapi.yaml)
- [Local development](docs/development.md)
- [Operating and recovery runbook](docs/operations.md)
- [Confluence project home](https://jooservices.atlassian.net/wiki/pages/viewpage.action?pageId=22709320)
- [Jira delivery](https://jooservices.atlassian.net/jira/software/projects/JOOTN)

With Go 1.27.4 and an isolated PostgreSQL database available, configure the required environment, run `make migrate`, then `make build` and `./bin/telegram-notifications-api`. The one-shot worker is `./bin/telegram-notifications-worker`; the daily cleanup command is `./bin/telegram-notifications-retention`. See the [development guide](docs/development.md) for keys, grants, delivery states, retention and checks.

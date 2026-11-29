# Telegram notifications

A shared outbound Telegram notification service for JOOservices producer projects. The current increment exposes health checks, an operator registry for bots and destinations, producer grants, audit, durable idempotent text submission, receipt lookup, and a bounded Telegram worker with shared bot and destination pacing. The worker is invoked one batch at a time; continuous scheduling remains a later increment.

- [Business Requirements](https://jooservices.atlassian.net/wiki/pages/viewpage.action?pageId=22578074)
- [MVP decision record](docs/decisions/0001-mvp-scope.md)
- [API contract](api/openapi.yaml)
- [Local development](docs/development.md)
- [Confluence project home](https://jooservices.atlassian.net/wiki/pages/viewpage.action?pageId=22709320)
- [Jira delivery](https://jooservices.atlassian.net/jira/software/projects/JOOTN)

With Go 1.27.4 and an isolated PostgreSQL database available, configure the required environment, run `make migrate`, then `make build` and `./bin/telegram-notifications-api`. The one-shot worker is `./bin/telegram-notifications-worker`. See the [development guide](docs/development.md) for keys, grants, delivery states, recovery and checks.

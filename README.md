# Telegram notifications

A shared outbound Telegram notification service for JOOservices producer projects. The current increment exposes health checks, a secure bot and destination registry, producer grants, durable idempotent text submission, receipt lookup, bounded Telegram delivery with shared pacing, operator delivery history, a supervised worker loop, and scheduled retention cleanup. Each worker invocation processes one bounded batch; the packaged loop and systemd template invoke it repeatedly.

- [Business Requirements](https://jooservices.atlassian.net/wiki/pages/viewpage.action?pageId=22578074)
- [MVP decision record](docs/decisions/0001-mvp-scope.md)
- [API contract](api/openapi.yaml)
- [Local development](docs/development.md)
- [Operating and recovery runbook](docs/operations.md)
- [Confluence project home](https://jooservices.atlassian.net/wiki/pages/viewpage.action?pageId=22709320)
- [Jira delivery](https://jooservices.atlassian.net/jira/software/projects/JOOTN)

With Go 1.27.4 and an isolated PostgreSQL database available, configure the required environment, run `make build`, `make migrate`, then `./bin/telegram-notifications-api`. The packaged `./bin/telegram-notifications-migrate` works without a source checkout; the [API systemd unit](deploy/systemd/telegram-notifications-api.service) supervises the API on a service host. The one-shot worker is `./bin/telegram-notifications-worker`; `./bin/run-worker-loop.sh ./bin/telegram-notifications-worker` supervises repeated local invocations. The daily cleanup command is `./bin/telegram-notifications-retention`. See the [development guide](docs/development.md) for keys, grants, delivery states, retention and checks.

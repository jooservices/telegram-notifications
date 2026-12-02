# Telegram notifications

A shared outbound Telegram notification service for JOOservices producer projects. It includes a signed-in operator console (served by the API itself) for producer keys, bots, channels, grants and rate limits. The current increment exposes health checks, a secure bot and destination registry, producer grants, durable idempotent text submission, receipt lookup, bounded Telegram delivery with shared pacing, operator delivery history, a supervised worker loop, and scheduled retention cleanup. Each worker invocation processes one bounded batch; the packaged loop and systemd template invoke it repeatedly.

- [Business Requirements](https://jooservices.atlassian.net/wiki/pages/viewpage.action?pageId=22578074)
- [MVP decision record](docs/decisions/0001-mvp-scope.md)
- [API contract](api/openapi.yaml)
- [Local development and console](docs/development.md)
- [Operating and recovery runbook](docs/operations.md)
- [Isolated Docker pilot evidence](docs/pilot-jootn-16.md)
- [Confluence project home](https://jooservices.atlassian.net/wiki/pages/viewpage.action?pageId=22709320)
- [Jira delivery](https://jooservices.atlassian.net/jira/software/projects/JOOTN)

With Go 1.27.4 and an isolated PostgreSQL database available, configure the required environment, run `make build`, `make migrate`, then `./bin/telegram-notifications-api`. The packaged `./bin/telegram-notifications-migrate` works without a source checkout; the [API systemd unit](deploy/systemd/telegram-notifications-api.service) supervises the API on a service host. The one-shot MTProto worker is `./bin/telegram-notifications-worker`; it also requires an app ID/hash and a private persistent session directory. `./bin/run-worker-loop.sh ./bin/telegram-notifications-worker` supervises repeated local invocations. The daily cleanup command is `./bin/telegram-notifications-retention`. See the [development guide](docs/development.md) for keys, grants, delivery states, retention and checks.

For an Ubuntu 24.04 container, run `make build` and `docker build -f deploy/docker/Dockerfile -t telegram-notifications:local .`. The image contains the API, migrator, worker and retention commands; it needs an external PostgreSQL database. Run the migration once, then run the API and worker loop as separate containers with the same protected runtime configuration; mount a persistent private session volume for the worker. See [Docker deployment](docs/operations.md#ubuntu-docker-deployment).

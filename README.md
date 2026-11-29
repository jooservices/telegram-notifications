# Telegram notifications

A shared outbound Telegram notification service for JOOservices producer projects. The current increment exposes health checks, an operator registry for bots and destinations, producer grants, audit, and an initial durable text submission API. Delivery rate control and Telegram sending follow in later increments.

- [Business Requirements](https://jooservices.atlassian.net/wiki/pages/viewpage.action?pageId=22578074)
- [MVP decision record](docs/decisions/0001-mvp-scope.md)
- [API contract](api/openapi.yaml)
- [Local development](docs/development.md)
- [Confluence project home](https://jooservices.atlassian.net/wiki/pages/viewpage.action?pageId=22709320)
- [Jira delivery](https://jooservices.atlassian.net/jira/software/projects/JOOTN)

With Go 1.27.4 and an isolated PostgreSQL database available, configure the required environment, run `make migrate`, then `make build` and `./bin/telegram-notifications-api`. See the [development guide](docs/development.md) for keys, grants, migration and checks. Idempotency, receipt lookup and Telegram delivery follow in later JOOTN tickets.

# Telegram notifications

A shared outbound Telegram notification service for JOOservices producer projects. The first release will accept text requests through a versioned API, queue them durably and control the delivery rate. This foundation currently exposes liveness and PostgreSQL readiness only.

- [Business Requirements](https://jooservices.atlassian.net/wiki/pages/viewpage.action?pageId=22578074)
- [MVP decision record](docs/decisions/0001-mvp-scope.md)
- [API contract](api/openapi.yaml)
- [Local development](docs/development.md)
- [Confluence project home](https://jooservices.atlassian.net/wiki/pages/viewpage.action?pageId=22709320)
- [Jira delivery](https://jooservices.atlassian.net/jira/software/projects/JOOTN)

With Go 1.27.4 and an isolated PostgreSQL database available, set `DATABASE_URL` to the local connection URL, then run `make build` and `./bin/telegram-notifications-api`. See the [development guide](docs/development.md) for the environment contract and checks. Registration and Telegram sending follow in later JOOTN tickets.

# Local development

The service uses Go 1.27.4 and PostgreSQL 18.7. Use a separate local development database and role. Set `DATABASE_URL` to a PostgreSQL URL with `sslmode` appropriate to the local database. Keep the URL out of shell history, logs and the repository.

Environment variables:

| Name | Required | Purpose |
| --- | --- | --- |
| `DATABASE_URL` | Yes | PostgreSQL connection URL for registry persistence and readiness. |
| `OPERATOR_API_KEY` | Yes | Operator bearer key, at least 32 characters. Generate independently for each environment. |
| `REGISTRY_ENCRYPTION_KEY` | Yes | Base64 encoded, 32-byte AES-GCM key for bot tokens. Back up securely; losing it makes registered tokens unreadable. |
| `HTTP_ADDR` | No | Listen address; defaults to `127.0.0.1:8080`. |
| `READY_TIMEOUT` | No | Per-request dependency timeout; defaults to `2s`, max `10s`. |
| `JOOTN_TEST_DATABASE_URL` | For integration tests | URL of an isolated test database. |
| `SMOKE_PORT` | For smoke override | Local HTTP port, default `18080`. |

From a clean checkout, run `go mod download`, configure the three required variables from your local secret store, then run `make migrate`, `make build` and `./bin/telegram-notifications-api`. For a fresh local environment, generate `OPERATOR_API_KEY` with `openssl rand -hex 32` and `REGISTRY_ENCRYPTION_KEY` with `openssl rand -base64 32`; store their outputs securely. The migration is idempotent. The process starts even if PostgreSQL is unavailable; `/health/live` returns 200 while `/health/ready` returns 503. With a reachable, migrated PostgreSQL instance, both return 200. The [OpenAPI contract](../api/openapi.yaml) defines response bodies.

Run `make precheck` for format, vet and unit checks. Set `JOOTN_TEST_DATABASE_URL` to an isolated test database and both operator keys, then run `make verify` for migration, integration, smoke and coverage checks used in CI. These checks migrate and use only `JOOTN_TEST_DATABASE_URL`, even when `DATABASE_URL` points elsewhere. Tests use a local Telegram mock, never a live bot token.

## Operator registry

The operator API requires `Authorization: Bearer <OPERATOR_API_KEY>` on every `/v1/operator/` route. Keep the API on loopback during development and place TLS and operator access controls in front of it in any shared environment. Register a bot with `POST /v1/operator/bots` and JSON `{"token":"<bot token>"}`; the response returns a stable bot ID, Telegram ID, username, status and version, never the token. Register a destination with `POST /v1/operator/destinations` and JSON `{"bot_id":"<registered bot ID>","chat_id":"<numeric chat ID or @channel>"}`; read either resource by its ID with `GET`.

Registration validates the token with Telegram `getMe`. Destination registration checks `getChat` and, for groups and channels, the bot's membership or channel posting right with `getChatMember`. Ordinary group members also need the chat's default text permission; restricted members need current membership and explicit text permission. Failed validation leaves no active registration. `POST /v1/operator/bots/{id}/disable` blocks new use. `POST /v1/operator/bots/{id}/rotate` with a replacement token disables the bot and its destinations before validation, then activates the new token only if its version is still current. A failed rotation leaves the bot disabled. Revalidate each destination after rotation using `POST /v1/operator/destinations/{id}/validate`; an invalid or late validation cannot reactivate a changed bot. `POST /v1/operator/destinations/{id}/disable` disables a destination. The stored token is AES-GCM encrypted; the encryption key is never stored in PostgreSQL.

The registry is operator-only in this increment. Producer grants, notification submission and Telegram sending are later tickets. Token rotation does not imply Telegram message delivery or availability.

## Check health during a dependency outage

Start the API using a disposable local PostgreSQL instance, then call `curl -i http://127.0.0.1:8080/health/live` and `curl -i http://127.0.0.1:8080/health/ready`. Both return HTTP 200 with `{"status":"live"}` and `{"status":"ready"}` respectively while PostgreSQL is reachable. Stop that **disposable** PostgreSQL instance and repeat both calls: liveness stays HTTP 200; readiness becomes HTTP 503 with `{"status":"unavailable"}`. Restart PostgreSQL and readiness returns HTTP 200 without restarting the API. All health responses use `Cache-Control: no-store` and never include connection details.

The integration suite also simulates a lost PostgreSQL network connection, verifies the 503 response and liveness independence, then verifies readiness recovery. Run it with `JOOTN_TEST_DATABASE_URL` pointing only at an isolated test database: `make test-integration`.

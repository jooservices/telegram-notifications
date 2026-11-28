# Local development

The foundation uses Go 1.27.4 and PostgreSQL 18.7. Use a separate local development database and role; no production endpoint is needed. Set `DATABASE_URL` to a PostgreSQL URL with `sslmode` appropriate to the local database. Keep the URL out of shell history, logs and the repository.

Environment variables:

| Name | Required | Purpose |
| --- | --- | --- |
| `DATABASE_URL` | Yes | PostgreSQL connection URL for the API's readiness probe. |
| `HTTP_ADDR` | No | Listen address; defaults to `127.0.0.1:8080`. |
| `READY_TIMEOUT` | No | Per-request dependency timeout; defaults to `2s`, max `10s`. |
| `JOOTN_TEST_DATABASE_URL` | For integration tests | URL of an isolated test database. |
| `SMOKE_PORT` | For smoke override | Local HTTP port, default `18080`. |

From a clean checkout, run `go mod download`, `make build`, then `DATABASE_URL=<local-db-url> ./bin/telegram-notifications-api`. The process starts even if PostgreSQL is unavailable; `/health/live` returns 200 while `/health/ready` returns 503. With a reachable PostgreSQL instance, both return 200. The [OpenAPI contract](../api/openapi.yaml) defines response bodies.

Run `make precheck` for format, vet and unit checks. With isolated PostgreSQL URLs exported as `DATABASE_URL` and `JOOTN_TEST_DATABASE_URL`, run `make verify` for the same build, integration and smoke checks used in CI. No bot token is needed for this ticket.

## Check health during a dependency outage

Start the API using a disposable local PostgreSQL instance, then call `curl -i http://127.0.0.1:8080/health/live` and `curl -i http://127.0.0.1:8080/health/ready`. Both return HTTP 200 with `{"status":"live"}` and `{"status":"ready"}` respectively while PostgreSQL is reachable. Stop that **disposable** PostgreSQL instance and repeat both calls: liveness stays HTTP 200; readiness becomes HTTP 503 with `{"status":"unavailable"}`. Restart PostgreSQL and readiness returns HTTP 200 without restarting the API. All health responses use `Cache-Control: no-store` and never include connection details.

The integration suite also simulates a lost PostgreSQL network connection, verifies the 503 response and liveness independence, then verifies readiness recovery. Run it with `JOOTN_TEST_DATABASE_URL` pointing only at an isolated test database: `make test-integration`.

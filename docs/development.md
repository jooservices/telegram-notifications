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
| `MAX_PENDING_NOTIFICATIONS` | No | Maximum accepted or processing outbox rows; defaults to 10000, allowed range 1–1000000. |
| `BOT_MIN_INTERVAL` | No | Minimum spacing between sends by one bot across all worker replicas; defaults to `1s`, allowed range `100ms`–`1m`. |
| `DESTINATION_MIN_INTERVAL` | No | Minimum spacing between sends to one destination across all worker replicas; defaults to `2s`, allowed range `100ms`–`1m`. |
| `MAX_SEND_ATTEMPTS` | No | Maximum actual Telegram send attempts for repeated HTTP 429; defaults to 5, allowed range 1–20. |
| `WORKER_POLL_SECONDS` | No, worker loop only | Seconds between one-shot worker exits and the next invocation; defaults to 1, allowed integer range 1–60. |
| `SMOKE_PORT` | For smoke override | Local HTTP port, default `18080`. |

From a clean checkout, run `go mod download`, configure the three required variables from your local secret store, then run `make build`, `make migrate` and `./bin/telegram-notifications-api`. The build includes `bin/telegram-notifications-migrate` for source-free installation. For a fresh local environment, generate `OPERATOR_API_KEY` with `openssl rand -hex 32` and `REGISTRY_ENCRYPTION_KEY` with `openssl rand -base64 32`; store their outputs securely. The migration is idempotent. The process starts even if PostgreSQL is unavailable; `/health/live` returns 200 while `/health/ready` returns 503. With a reachable, migrated PostgreSQL instance, both return 200. The [OpenAPI contract](../api/openapi.yaml) defines response bodies.

Run `make precheck` for format, vet and unit checks. Set `JOOTN_TEST_DATABASE_URL` to an isolated test database and both operator keys, then run `make verify` for migration, integration, smoke and coverage checks used in CI. These checks migrate and use only `JOOTN_TEST_DATABASE_URL`, even when `DATABASE_URL` points elsewhere. Tests use a local Telegram mock, never a live bot token.

## Operator registry

The operator API requires `Authorization: Bearer <OPERATOR_API_KEY>` on every `/v1/operator/` route. Keep the API on loopback during development and place TLS and operator access controls in front of it in any shared environment. Register a bot with `POST /v1/operator/bots` and JSON `{"token":"<bot token>"}`; the response returns a stable bot ID, Telegram ID, username, status and version, never the token. Register a destination with `POST /v1/operator/destinations` and JSON `{"bot_id":"<registered bot ID>","chat_id":"<numeric chat ID or @channel>"}`; read either resource by its ID with `GET`.

Registration validates the token with Telegram `getMe`. Destination registration checks `getChat` and, for groups and channels, the bot's membership or channel posting right with `getChatMember`. Ordinary group members also need the chat's default text permission; restricted members need current membership and explicit text permission. Failed validation leaves no active registration. `POST /v1/operator/bots/{id}/disable` blocks new use. `POST /v1/operator/bots/{id}/rotate` with a replacement token disables the bot and its destinations before validation, then activates the new token only if its version is still current. A failed rotation leaves the bot disabled. Revalidate each destination after rotation using `POST /v1/operator/destinations/{id}/validate`; an invalid or late validation cannot reactivate a changed bot. `POST /v1/operator/destinations/{id}/disable` disables a destination. The stored token is AES-GCM encrypted; the encryption key is never stored in PostgreSQL.

Registry changes are operator-only. Token rotation does not imply Telegram message delivery or availability.

## Producer access and submission

Use the operator bearer key to `POST /v1/operator/producers` with `{"name":"speedtest"}`. The response includes a generated producer API key **once**; store it in the producer's secret store. `GET /v1/operator/producers/{id}` never returns the key. The database holds only its SHA-256 hash. Names are lowercase, 3–64 characters, and may contain digits, underscores and hyphens after the first letter.

After registering a destination, `POST /v1/operator/grants` with its `destination_id` and the producer's `producer_id`. Read a grant with `GET /v1/operator/grants/{id}`. `POST /v1/operator/grants/{id}/revoke` stops new submissions to that destination immediately. `POST /v1/operator/producers/{id}/disable` stops all new submissions by that producer. Repeating a revoke or disable is safe. Granting the same pair again reactivates its grant and creates a new audit event. `GET /v1/operator/audit?limit=50` returns recent operator and delivery audit entries with a safe actor, target, action and timestamp; limit is 1–100.

An operator can set a shorter retention period for a sensitive producer with `PUT /v1/operator/producers/{id}/retention` and JSON `{"text_days":7,"metadata_days":30}`. The default is 30 days of notification text and 90 days of delivery metadata and audit. Text may be set to 1–30 days; metadata to the text period through 90 days. Changes are audited without storing credentials.

A producer uses `Authorization: Bearer <producer API key>` and a unique `Idempotency-Key` header (8–128 letters, digits, `.`, `_`, `:`, `-`) to `POST /v1/producer/notifications` with `{"destination_id":"<UUID>","text":"Hello"}`. A `202` response contains a durable outbox ID, `accepted` status and `accepted_at`. It does **not** mean Telegram delivery. `GET /v1/producer/notifications/{id}` returns the same receipt to that producer, including after a service restart. Another producer gets `404` for the receipt.

The idempotency key is scoped to its producer. While receipt metadata is retained, retrying the same destination and text with the same key returns the original receipt, even when the grant was subsequently revoked. Reusing the key with a different destination or text returns `409`. After metadata retention expires, the original key is no longer reserved: sending it again can create a new notification. Producers must retain their own durable event identity and avoid replaying expired requests. Unknown or disabled producers receive `401`; producers without a current grant or with an inactive bot/destination receive `403`. Invalid input returns `400` or `422`. When accepted or processing work reaches `MAX_PENDING_NOTIFICATIONS`, a new request returns `503` with `Retry-After: 5`; replay of an accepted request still returns its receipt. Rejected requests create no outbox row. A transaction-scoped PostgreSQL lock serializes idempotency and capacity admission; row locks order grant/bot/destination changes with new acceptance. A grant revocation leaves already accepted notifications in the outbox.

## Worker loop and recovery

After migration, run `./bin/telegram-notifications-worker` with the same configuration as the API to claim and attempt **at most one** due notification. It sends outbound text with Telegram Bot API `sendMessage` and exits. `./bin/run-worker-loop.sh ./bin/telegram-notifications-worker` repeatedly invokes that binary, waiting `WORKER_POLL_SECONDS` between exits; it defaults to one second and rejects invalid intervals before starting work. A worker error exits the loop nonzero so the [systemd worker template](../deploy/systemd/telegram-notifications-worker@.service) can restart after five seconds. PostgreSQL coordinates bot and destination pacing across all worker replicas; a claimed notification is returned to `accepted` with a due time before any send if its slot is not ready. A later invocation can process it when due. Install one or more template instances only after checking the environment file and database identity. The [operations runbook](operations.md) covers installation and shutdown.

A claim has a database lease and fencing token. A second worker cannot own its active claim. If a worker stops before dispatch starts, the item is reclaimed after the lease expires. Once dispatch has started, a lost result or expired lease becomes `uncertain`; the service does not automatically retry because Bot API has no idempotency key. An acknowledged Telegram message becomes `delivered`; an unreadable local credential or explicit Telegram 4xx rejection other than 429 becomes `failed`. Telegram HTTP 429 is treated as a confirmed non-send: the service respects `retry_after`, delays the shared slots, and retries on a later invocation up to `MAX_SEND_ATTEMPTS`. Exhaustion becomes `failed` with safe reason `rate_limit_exhausted`; other definite rejection uses `delivery_rejected`. `GET /v1/producer/notifications/{id}` shows `accepted`, `processing`, `delivered`, `failed`, or `uncertain`, with a reason for failed work. Attempt count and state transitions are retained in PostgreSQL and notification audit events. A late worker result cannot overwrite a newer claim or terminal status.

`GET /v1/operator/notifications/{id}` returns the producer and destination IDs, current status, send attempt count, ordered audit events, safe failure reason and Telegram message ID when delivery was acknowledged. It does not return notification text, bot token, producer key or ciphertext. The producer receipt remains scoped to its own API key. An uncertain outcome has no proven Telegram message ID.

## Retention cleanup

After migration, run `./bin/telegram-notifications-retention` once with `DATABASE_URL` set to the service database. It logs only counts of text, audit and metadata records removed. The cleanup is transactional and safe to repeat. It clears text from terminal or uncertain notifications after that producer's text period, then removes the receipt metadata and its audit after the metadata period. Accepted and processing work is never deleted by the producer policy. General audit entries older than 90 days are removed. After metadata expiry, receipt and trace lookup return `404`; the producer should treat a new event as a new submission with a new idempotency key.

Install `deploy/systemd/telegram-notifications-retention.service` and `.timer` on the service host with the application binary and protected environment file at the documented paths. Enable the timer with `systemctl enable --now telegram-notifications-retention.timer`; it runs daily at 03:00 UTC with a small randomized delay and catches up after downtime. Use `systemctl list-timers telegram-notifications-retention.timer` and `journalctl -u telegram-notifications-retention.service` to verify execution and the redacted cleanup counts. This repository provides the schedule; installing it is part of environment rollout.

## Check health during a dependency outage

Start the API using a disposable local PostgreSQL instance, then call `curl -i http://127.0.0.1:8080/health/live` and `curl -i http://127.0.0.1:8080/health/ready`. Both return HTTP 200 with `{"status":"live"}` and `{"status":"ready"}` respectively while PostgreSQL is reachable. Stop that **disposable** PostgreSQL instance and repeat both calls: liveness stays HTTP 200; readiness becomes HTTP 503 with `{"status":"unavailable"}`. Restart PostgreSQL and readiness returns HTTP 200 without restarting the API. All health responses use `Cache-Control: no-store` and never include connection details.

The integration suite also simulates a lost PostgreSQL network connection, verifies the 503 response and liveness independence, then verifies readiness recovery. Run it with `JOOTN_TEST_DATABASE_URL` pointing only at an isolated test database: `make test-integration`.

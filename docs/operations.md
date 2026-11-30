# Operating and recovery runbook

This runbook covers the current outbound text API, supervised one-shot worker loop, and retention job. Use a dedicated test bot and destination when rehearsing it. `accepted` means stored, not sent. The service currently exposes health endpoints and operator audit; it does **not** expose a metrics endpoint. [JOOTN-18](https://jooservices.atlassian.net/browse/JOOTN-18) governs timeout deduplication before an unknown send can be retried automatically.

## Prepare an environment

1. Install the three binaries from `make build` on the service host. Create a dedicated service account, a PostgreSQL database/role, and a protected environment file readable only by that account. Set `DATABASE_URL`, `OPERATOR_API_KEY` (at least 32 characters), and `REGISTRY_ENCRYPTION_KEY` (base64-encoded 32 bytes). Keep all three out of commands, logs, tickets, and the repository. Back up the encryption key securely; restoring the database without it makes existing bot tokens unreadable. See [development configuration](development.md) for optional pacing and capacity settings.
2. Run `telegram-notifications-api` only after the schema migration. In a source checkout, use `make migrate` with the environment loaded securely; an installation package must run the equivalent `go run ./cmd/migrate` from source or include a separately built migration binary. Check `GET /health/live` and `GET /health/ready`; both should return 200 after migration. A 503 readiness response means the database or schema is unavailable. It does not require restarting the API after the database recovers.
3. Put the API behind TLS and restrict operator routes. Keep producer and operator API keys in their respective secret stores. Register and validate a bot and destination, then create a producer and explicit destination grant using the [OpenAPI contract](../api/openapi.yaml). The producer key is returned once. Record the bot, destination, producer, and grant IDs in the environment inventory; never record their secrets there.
4. Install `bin/run-worker-loop.sh` and `bin/telegram-notifications-worker` together, plus the [worker systemd template](../deploy/systemd/telegram-notifications-worker@.service), after checking its binary paths and protected environment file. Run `systemctl daemon-reload`, then enable one instance with `systemctl enable --now telegram-notifications-worker@1.service`. Use `systemctl status telegram-notifications-worker@1.service` and `journalctl -u telegram-notifications-worker@1.service` to check it. One binary invocation claims at most one due item and exits, including when no item is due; the loop waits one second by default before invoking it again. Set `WORKER_POLL_SECONDS` to an integer from 1–60 if needed. For more throughput, enable distinct instances such as `@2`, after checking queue age and bot/destination pacing. Shared PostgreSQL slots coordinate them. A successful worker exit alone does not prove delivery. The unit restarts on errors with a five-second delay and stops the whole process group on shutdown; record enabled instances in the environment inventory.
5. Install the supplied [retention service](../deploy/systemd/telegram-notifications-retention.service) and [timer](../deploy/systemd/telegram-notifications-retention.timer) after adapting the documented binary and environment paths to the host. `systemctl enable --now telegram-notifications-retention.timer` schedules cleanup daily at 03:00 UTC plus up to 10 minutes of random delay and catches up after downtime. Check `systemctl list-timers telegram-notifications-retention.timer` and `journalctl -u telegram-notifications-retention.service` for the latest result. Never enable or run this job against a database until its environment identity has been verified.

## Observe delivery

Use `GET /v1/producer/notifications/{id}` with the producing project's key for its own receipt. Use `GET /v1/operator/notifications/{id}` with the operator key for the current status, send attempt count, Telegram message ID when acknowledged, and ordered safe audit events. `GET /v1/operator/audit?limit=50` shows recent operator and delivery actions. These APIs deliberately omit notification text and credentials. [Status and error responses](../api/openapi.yaml) are the contract.

For a read-only queue snapshot, run the following from a trusted database session with a read-only role. It returns counts and age only, never text or keys:

```sql
SELECT status, count(*) AS total,
       max(now() - accepted_at) AS oldest_age
FROM notification_outbox
GROUP BY status
ORDER BY status;
```

Watch readiness, accepted queue age, `uncertain` count, `failed` count, and the last retention-job result. The current service has no Prometheus endpoint or built-in alert rules; implement environment monitoring from these signals without querying plaintext content. A growing accepted queue with a healthy database usually points to a missing/slow worker schedule, pacing, or repeated Telegram 429s. Check the operator trace and worker logs before changing any setting.

## Recover from common incidents

| Symptom | Check | Action and safe boundary |
| --- | --- | --- |
| `/health/ready` is 503; liveness is 200 | Database connectivity and migration state using the configured **environment's** database. | Restore that database or run its pending migration, then recheck readiness. Do not restart the API just to clear a transient database outage. Stop new producer traffic at the gateway if the dependency cannot be restored promptly. |
| Producer submit returns 503 with `Retry-After: 5` | Accepted/processing count and `MAX_PENDING_NOTIFICATIONS`. | Restore worker scheduling or resolve the downstream fault, then retry with the **same** idempotency key and payload while receipt metadata is retained. Do not increase capacity without checking disk, database, and worker throughput. |
| Receipt remains `accepted` | `next_attempt_at`, queue age, worker schedule, bot/destination pacing, and recent 429 audit. | Restore repeated worker invocations. A 429 is a definite non-send; the worker respects `retry_after` and retries up to `MAX_SEND_ATTEMPTS`. Do not manually bypass the shared slots. |
| Receipt remains `processing` | Worker process and lease expiry. | Restart the scheduled worker. A lease that expires **before dispatch** is reclaimable; a send that started but lost its response becomes `uncertain`. The store fences late workers. Do not edit lease fields manually. |
| Receipt is `uncertain` | Operator trace, provider-side evidence if available, and the producer's durable event ID. | Treat delivery as unknown. **Do not resubmit** or manually flip the row to `accepted`: Bot API cannot deduplicate a send whose result was lost. Escalate for case-by-case reconciliation, recording the receipt ID and decision without plaintext or credentials. JOOTN-18 must prove MTProto behavior before automatic retry is enabled. |
| Receipt is `failed` | `failure_reason`, bot/destination status, rights, credential validity, and recent audit. | Fix the cause. `rate_limit_exhausted` means the bounded 429 budget was spent; `delivery_rejected` means a definite Telegram rejection. A failed receipt is terminal; a genuinely new notification requires a new event and idempotency key. |
| Retention job failed | `journalctl -u telegram-notifications-retention.service`, database readiness, and timer state. | Restore the database and rerun the one-shot binary once after checking environment identity; the cleanup is transactional and repeatable. Confirm the logged `text`, `audit`, and `metadata` counts, then verify the timer's next run. |

## Rotate or disable a bot

1. Record the bot ID and affected destination IDs from the operator registry. Use `POST /v1/operator/bots/{id}/rotate` with the replacement token in a protected request channel. Never place the token in a URL, shell argument, example transcript, or ticket. Rotation disables the bot and destinations before validating the new token; failure leaves it disabled.
2. Verify the bot status using `GET /v1/operator/bots/{id}`. Revalidate **each** affected destination with `POST /v1/operator/destinations/{id}/validate`, and verify its active status and posting rights. New submissions to an inactive destination are rejected; already accepted work remains in the outbox.
3. Submit one distinct test event with a new idempotency key from an authorized test producer. Follow its receipt to `delivered` and compare its Telegram message ID and destination with the test chat. Record only IDs, timestamps, status, and safe audit. If the outcome is `uncertain`, use the uncertain procedure above.

To stop new submissions without changing credentials, use the operator `disable` route for the bot, destination, or producer, or revoke its grant. These controls do not cancel previously accepted work; assess pending receipts separately before an incident change.

## Retention and evidence boundaries

The [approved decision](decisions/0001-mvp-scope.md) is 30 days for terminal notification text and 90 days for delivery metadata and audit. An operator may shorten a producer's periods with `PUT /v1/operator/producers/{id}/retention`; accepted and processing work is preserved. The daily cleanup removes terminal/uncertain text first and later removes metadata and matching audit. General audit expires after 90 days. After metadata expiry the receipt and trace return 404 and its old idempotency key can be reused, so producers must retain their own event identity and avoid replaying expired events. A retention change is audited. Never copy plaintext or credentials into an incident record.

## Rehearsal and release evidence

On an isolated environment with a dedicated test bot and destination, run the following before pilot traffic: confirm both health endpoints; register/validate the test bot and destination; grant a test producer; submit one text with a unique idempotency key; invoke the worker until the receipt is terminal; compare the operator trace's Telegram message ID to the one visible in the test chat; repeat the same key/payload and confirm the same receipt; verify 429 handling using the integration mock; run the retention binary against the isolated database and inspect its safe counts. Record the exact build SHA, environment identity, receipt ID, observed status, test chat evidence, and rollback decision. The automated integration and smoke suites cover the mock scenarios; a live Telegram acceptance is tracked in [JOOTN-16](https://jooservices.atlassian.net/browse/JOOTN-16). This runbook must be rehearsed again when the pilot environment exists.

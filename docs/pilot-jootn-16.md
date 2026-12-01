# JOOTN-16: isolated Docker pilot

This record covers one live producer-to-service check on 2026-12-01 UTC. Telegram notifications remained an independent API and worker; Speedtest was a test client, not a service dependency. The owner authorized the existing AI Flow bot and private chat for this pilot. No AI Flow workflow or production service configuration was changed.

## Environment

- Telegram notifications source: `develop` commit `6766f45`; Ubuntu 24.04 API and worker containers, PostgreSQL 18.7 database dedicated to the pilot.
- Speedtest producer: adapter commit `13231b4`, merged in [Speedtest PR #42](https://github.com/jooservices/speedtest/pull/42) as `d2c53cb`; a separate Ubuntu 24.04 center container and separate PostgreSQL database.
- Docker bridge and database were isolated from existing applications. The API was bound to host loopback; Speedtest used a loopback service URL in the shared pilot network namespace. This local-mode topology is for the pilot, not a public deployment.
- Bot, destination, producer and grant were registered through the service operator API. Credentials were supplied at runtime from the protected Workspace environment and were not included in this record.

## Observations

| Scenario | Producer evidence | Service evidence | Recipient observation |
| --- | --- | --- | --- |
| Normal send | `POST /api/v1/notifications/test/telegram` returned 202; delivery `910afe25-c620-4299-92e7-ced48da9cf37` pinned the service route and reached `sent`. | Receipt `68b55d01-27d4-4eec-904a-05cae573482f` reached `delivered` after one send attempt; Telegram message ID 5115. | Owner confirmed one Speedtest test message at 12:22 in the chat display. |
| API outage and recovery | While the service API was paused, another POST returned local 202; delivery `dcbcbdfe-3be1-45a4-90c7-1d847c03c5f2` stayed `pending` with a safe service-unavailable error. After API recovery it retried and reached `sent`. | Receipt `d6dd5b39-5665-4f2e-a75c-07f1e9d8fbc9` reached `delivered` after one Telegram send attempt; message ID 5116. | Owner confirmed one second Speedtest test message at 12:26 in the chat display. |

The service image ran as UID 10001 with a CA bundle and all four packaged commands. `make verify` passed against a separate `jootn16_verify` database, including integration, smoke and 923/923 Go statement coverage. The [Jira evidence comment](https://jooservices.atlassian.net/browse/JOOTN-16?focusedCommentId=27381) records the observed result. The private chat screenshot remains with the owner; it was not copied to the repository or Jira.

This pilot demonstrates the two observed deliveries and recoverable producer work during one API outage. It does not establish a universal exactly-once guarantee or a production release. [JOOTN-18](https://jooservices.atlassian.net/browse/JOOTN-18) owns the separate MTProto retry proof.

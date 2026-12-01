# MTProto duplicate-send evaluation (JOOTN-18)

Status at JOOTN-18 close: **observed in two controlled cases**. The owner authorized the existing AI Flow bot and private chat for this POC. The [isolated harness](../../poc/mtproto/README.md) reused one durable `random_id` per marker; no Telegram notifications service code or AI Flow configuration changed in JOOTN-18. Bot token, chat ID and application hash remain outside this record. The table below is the JOOTN-18 snapshot; the subsequent JOOTN-12 implementation is described after it.

| Topic | HTTP Bot API | MTProto |
| --- | --- | --- |
| Send identity | `sendMessage` has no caller-supplied idempotency parameter. A lost response cannot be safely retried with a duplicate-free claim. | `messages.sendMessage` requires `random_id`. Telegram documents server-side duplicate handling for the same account and peer, including a possible `RANDOM_ID_DUPLICATE` while the first request is in flight. |
| Successful result | Returns a Message with its ID. | Returns Updates; `updateMessageID` maps the client `random_id` to the generated message ID. Update gap recovery must be included in any production reconciliation design. |
| Credentials | Bot token. | Bot token **plus** application `api_id` and `api_hash`; the latter must remain secret. |
| Operational state | Stateless HTTP calls from the service perspective. | A persisted authenticated session and update state, reconnect, peer resolution, DC migration, flood-wait handling, and per-bot session ownership are additional responsibilities. |
| Current service | Implemented with cautious `uncertain` terminal state and no automatic retry after an ambiguous send. | POC only; not imported by the service. |

## Controlled live evidence

The harness used gotd v0.166.1 and Go 1.27.4. The owner independently inspected the receiving chat and confirmed exactly one visible message for each unique marker. This recipient observation is recorded as a statement in JOOTN-18; the private screenshot was not uploaded to Jira or this repository.

| Case | Client-side result | Server response mapping | Recipient observation |
| --- | --- | --- | --- |
| `JOOTN-18 proof d758e9781c97` | First successful response discarded by `--drop-result`; a restarted process retried, then two processes retried concurrently with the same persisted `random_id` | Four attempts, all responses mapped to message ID `5113` | One visible message |
| `JOOTN-18 timeout 5d0fb01f2a0d` | The first call was canceled after 50 ms and recorded `unknown`; a restarted process retried with the same persisted `random_id` | Retry mapped to message ID `5114`; the canceled call had no response mapping | One visible message |

The timeout case cannot prove that its first request reached Telegram. The response-loss case proves the application can lose an acknowledged result and retry across restart and concurrent workers without a second observed message. These two cases support using MTProto with a durable `random_id` for the MVP's duplicate-safe retry path; they are not a universal exactly-once guarantee for every peer, network failure or Telegram server state.

Decision after the POC: implement an MTProto transport with a persisted `random_id` and truthful bounded reconciliation in JOOTN-12 before enabling automatic retry from `uncertain`. Evaluate a separate durable update consumer against the one-shot worker design; retain terminal `uncertain` if repeated same-ID requests never yield an acknowledgement. Keep legacy Bot API uncertainty terminal. Do not claim strict duplicate prevention from the POC alone.

## JOOTN-12 implementation and proof

The worker now requires MTProto application credentials and a private persistent session directory; it fails startup when these settings are absent. A notification's `random_id` and peer are stored in PostgreSQL before dispatch. An ambiguous MTProto result keeps the receipt `uncertain` and retries the same bot account, peer, and random ID within the configured attempt limit. Token rotation cannot change the Telegram bot ID; destination revalidation cannot alter an already claimed notification's pinned peer. A lease token fences late results. Rows that were already ambiguous under the legacy Bot API remain terminal and are never replayed through MTProto. Operators must stop old Bot API workers before starting the new binary. The [runbook](../operations.md) describes that upgrade sequence.

On the authorized private chat, the production-style gateway resolved a numeric chat ID with the bot's zero access hash and returned message ID 5117. A separate isolated database-to-gateway test deliberately discarded the first acknowledged result, restarted the store after lease expiry, and retried the same outbox row. Telegram returned message ID 5118 on both attempts; the owner confirmed the marker `JOOTN-12 outbox retry 143e4259d381248e` was visible once, and the receipt became `delivered` (Jira JOOTN-12 comment 27385). Integration tests additionally cover concurrent claim fencing, stale results, exhaustion, and legacy Bot API isolation. This is controlled evidence for a private chat; channel and supergroup delivery still require environment-specific acceptance before production use.

The worker converges receipts through a repeated request with the same `random_id`, rather than a separate durable Telegram update consumer. If no acknowledgement arrives within the attempt budget, `uncertain` remains terminal for operator reconciliation. This bounded behavior does not assert a universal exactly-once guarantee.

Sources: [Bot API `sendMessage`](https://core.telegram.org/bots/api#sendmessage), [MTProto `messages.sendMessage`](https://core.telegram.org/method/messages.sendMessage), [Telegram update and `random_id` semantics](https://core.telegram.org/api/updates), [bot authorization](https://core.telegram.org/method/auth.importBotAuthorization), [gotd client](https://github.com/gotd/td).

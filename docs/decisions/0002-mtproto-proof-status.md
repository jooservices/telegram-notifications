# MTProto duplicate-send evaluation (JOOTN-18)

Status: **observed in two controlled cases**. The owner authorized the existing AI Flow bot and private chat for this POC. The [isolated harness](../../poc/mtproto/README.md) reused one durable `random_id` per marker; no Telegram notifications service code or AI Flow configuration changed. Bot token, chat ID and application hash remain outside this record.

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

Decision: implement the MTProto transport and durable update reconciliation in JOOTN-12 before enabling automatic retry from `uncertain`. Keep the existing Bot API behavior—`uncertain` with no automatic retry—as the fallback until that implementation and its own tests pass. Do not claim strict duplicate prevention from the current Bot API worker or from this POC alone.

Sources: [Bot API `sendMessage`](https://core.telegram.org/bots/api#sendmessage), [MTProto `messages.sendMessage`](https://core.telegram.org/method/messages.sendMessage), [Telegram update and `random_id` semantics](https://core.telegram.org/api/updates), [bot authorization](https://core.telegram.org/method/auth.importBotAuthorization), [gotd client](https://github.com/gotd/td).

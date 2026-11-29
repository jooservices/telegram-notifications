# MTProto duplicate-send evaluation (JOOTN-18)

Status: **unproven**. This record distinguishes documented protocol behavior from live evidence. No dedicated test bot, destination, MTProto app ID/hash, or independent recipient observation was found in this project's local configuration or GitHub secret names at the time of this work. No production credential was used. The [isolated harness](../../poc/mtproto/README.md) and local persistence tests prepare a live proof but do not satisfy JOOTN-18 AC1 or AC2.

| Topic | HTTP Bot API | MTProto |
| --- | --- | --- |
| Send identity | `sendMessage` has no caller-supplied idempotency parameter. A lost response cannot be safely retried with a duplicate-free claim. | `messages.sendMessage` requires `random_id`. Telegram documents server-side duplicate handling for the same account and peer, including a possible `RANDOM_ID_DUPLICATE` while the first request is in flight. |
| Successful result | Returns a Message with its ID. | Returns Updates; `updateMessageID` maps the client `random_id` to the generated message ID. Update gap recovery must be included in any production reconciliation design. |
| Credentials | Bot token. | Bot token **plus** application `api_id` and `api_hash`; the latter must remain secret. |
| Operational state | Stateless HTTP calls from the service perspective. | A persisted authenticated session and update state, reconnect, peer resolution, DC migration, flood-wait handling, and per-bot session ownership are additional responsibilities. |
| Current service | Implemented with cautious `uncertain` terminal state and no automatic retry after an ambiguous send. | POC only; not imported by the service. |

The MTProto protocol documentation is promising, but library behavior, bot permissions, message counts, and retry convergence still require the controlled live tests in JOOTN-18. The safe MVP decision remains: retain `uncertain`, do not automatically retry an ambiguous Bot API send, and do not claim strict duplicate prevention. The selection of MTProto for production is pending live evidence. This record is an interim assessment, not approval of a transport change.

Sources: [Bot API `sendMessage`](https://core.telegram.org/bots/api#sendmessage), [MTProto `messages.sendMessage`](https://core.telegram.org/method/messages.sendMessage), [Telegram update and `random_id` semantics](https://core.telegram.org/api/updates), [bot authorization](https://core.telegram.org/method/auth.importBotAuthorization), [gotd client](https://github.com/gotd/td).

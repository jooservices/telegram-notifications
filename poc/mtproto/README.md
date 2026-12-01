# JOOTN-18 MTProto duplicate-send proof harness

This is a **live test harness**, isolated from the service runtime. It does not establish a Telegram delivery guarantee by itself. Use a bot, MTProto app ID/hash, and `@username` destination explicitly approved for this test. The owner authorized the existing AI Flow bot and private chat for the controlled JOOTN-18 run; do not use any other existing bot or chat without its own approval. The harness stores one `random_id` and the SHA-256 of its target text in a private `proof.json`; it never stores the bot token, app hash, or text. It records safe attempt outcomes and any response-mapped Telegram message ID in `attempts.jsonl`. Keep the private gotd session directories under the same protected test workspace. Delete the entire workspace after evidence has been captured and reviewed.

The operator supplies `POC_APP_ID`, `POC_APP_HASH`, `POC_BOT_TOKEN`, `POC_TARGET` and `POC_TEXT` from an approved test secret store without echoing them. Use a unique, non-sensitive marker in the text so an independent recipient account can count messages. `POC_TARGET` must be an `@username`; the bot must have posting rights. The app ID/hash identify the MTProto application, while the bot token authenticates the bot. A different `--session-dir` is required for each concurrent process; gotd does not allow two processes to share a session directory.

Build from this nested module with `cd poc/mtproto && go build -o bin/mtproto-proof .`. The commands below assume that binary is available as `bin/mtproto-proof` in a private test workspace:

```sh
bin/mtproto-proof --phase init --state-dir ./proof
bin/mtproto-proof --phase send --live --state-dir ./proof --session-dir ./session-a --cancel-after 50ms
bin/mtproto-proof --phase send --live --state-dir ./proof --session-dir ./session-a
```

The first send's short deadline is a **fault injection**, not evidence that Telegram received the request. If it returns `unknown`, the second send reuses the persisted `random_id`. Run a separate acknowledged send with `--drop-result` to simulate an application losing an already received response; this models a different failure boundary and is insufficient alone for AC1. Compare the independent recipient's message count and IDs with a before snapshot. A `duplicate_inflight` result is not a failed send and does not prove a delivered message.

For restart, stop the process between attempts and invoke `send` again using the same state and a fresh private session directory. For concurrent retry, launch two `send` invocations against the same state with **different** session directories, then inspect both safe attempt records and the independent recipient's messages. Do not create a second `proof.json` for retries. The harness refuses a changed target or text, and creation uses exclusive file creation so parallel initializers cannot create two identities.

Record in the JOOTN-18 evidence: exact commit SHA and gotd version; isolated test environment identity; redacted test bot and destination IDs; random ID; before/after recipient message count and Telegram message IDs; timestamps; response-loss, restart and racing attempt outcomes; whether the same ID ever produced a second message. Capture the recipient side independently. `attempts.jsonl` alone cannot prove Telegram's message count. A passing fake or unit test is not a live pass.

If no approved credentials or independent recipient observation are available, leave JOOTN-18 incomplete. Do not migrate the service transport or enable retry from `uncertain` until a live run proves AC1 and AC2 and the transport decision is accepted.

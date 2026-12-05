CREATE TABLE IF NOT EXISTS telegram_bots (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    telegram_id bigint NOT NULL UNIQUE,
    username text NOT NULL,
    token_ciphertext bytea NOT NULL,
    status text NOT NULL CHECK (status IN ('active', 'disabled')),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS telegram_destinations (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    bot_id uuid NOT NULL REFERENCES telegram_bots(id),
    chat_id text NOT NULL,
    chat_type text NOT NULL CHECK (chat_type IN ('private', 'group', 'supergroup', 'channel')),
    status text NOT NULL CHECK (status IN ('active', 'disabled')),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (bot_id, chat_id)
);

CREATE INDEX IF NOT EXISTS telegram_destinations_bot_id_idx ON telegram_destinations (bot_id);

CREATE TABLE IF NOT EXISTS notification_producers (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name text NOT NULL UNIQUE,
    key_hash bytea NOT NULL UNIQUE,
    status text NOT NULL CHECK (status IN ('active', 'disabled')),
    created_at timestamptz NOT NULL DEFAULT now(),
    text_retention_days integer NOT NULL DEFAULT 30,
    metadata_retention_days integer NOT NULL DEFAULT 90
);

ALTER TABLE notification_producers ADD COLUMN IF NOT EXISTS text_retention_days integer NOT NULL DEFAULT 30;
ALTER TABLE notification_producers ADD COLUMN IF NOT EXISTS metadata_retention_days integer NOT NULL DEFAULT 90;
ALTER TABLE notification_producers DROP CONSTRAINT IF EXISTS notification_producers_retention_check;
ALTER TABLE notification_producers ADD CONSTRAINT notification_producers_retention_check
    CHECK (text_retention_days BETWEEN 1 AND 30 AND metadata_retention_days BETWEEN text_retention_days AND 90);

CREATE TABLE IF NOT EXISTS notification_grants (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    producer_id uuid NOT NULL REFERENCES notification_producers(id),
    destination_id uuid NOT NULL REFERENCES telegram_destinations(id),
    status text NOT NULL CHECK (status IN ('active', 'revoked')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (producer_id, destination_id)
);

CREATE TABLE IF NOT EXISTS notification_audit (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    actor text NOT NULL,
    target_type text NOT NULL,
    target_id uuid NOT NULL,
    action text NOT NULL,
    occurred_at timestamptz NOT NULL DEFAULT now(),
    send_attempt_number integer,
    telegram_message_id bigint
);

ALTER TABLE notification_audit ADD COLUMN IF NOT EXISTS send_attempt_number integer;
ALTER TABLE notification_audit ADD COLUMN IF NOT EXISTS telegram_message_id bigint;

CREATE TABLE IF NOT EXISTS notification_outbox (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    producer_id uuid NOT NULL REFERENCES notification_producers(id),
    destination_id uuid NOT NULL REFERENCES telegram_destinations(id),
    text text,
    status text NOT NULL DEFAULT 'accepted' CHECK (status IN ('accepted', 'processing', 'delivered', 'failed', 'uncertain')),
    accepted_at timestamptz NOT NULL DEFAULT now(),
    idempotency_key text,
    payload_hash bytea,
    lease_token uuid,
    lease_until timestamptz,
    dispatch_started_at timestamptz,
    attempt_count integer NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    send_attempt_count integer NOT NULL DEFAULT 0 CHECK (send_attempt_count >= 0),
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    completed_at timestamptz,
    failure_reason text,
    telegram_message_id bigint
);

ALTER TABLE notification_outbox ADD COLUMN IF NOT EXISTS idempotency_key text;
ALTER TABLE notification_outbox ADD COLUMN IF NOT EXISTS payload_hash bytea;
ALTER TABLE notification_outbox ADD COLUMN IF NOT EXISTS lease_token uuid;
ALTER TABLE notification_outbox ADD COLUMN IF NOT EXISTS lease_until timestamptz;
ALTER TABLE notification_outbox ADD COLUMN IF NOT EXISTS dispatch_started_at timestamptz;
ALTER TABLE notification_outbox ADD COLUMN IF NOT EXISTS attempt_count integer NOT NULL DEFAULT 0;
ALTER TABLE notification_outbox ADD COLUMN IF NOT EXISTS send_attempt_count integer NOT NULL DEFAULT 0;
ALTER TABLE notification_outbox ADD COLUMN IF NOT EXISTS next_attempt_at timestamptz NOT NULL DEFAULT now();
ALTER TABLE notification_outbox ADD COLUMN IF NOT EXISTS completed_at timestamptz;
ALTER TABLE notification_outbox ADD COLUMN IF NOT EXISTS failure_reason text;
ALTER TABLE notification_outbox ADD COLUMN IF NOT EXISTS telegram_message_id bigint;
-- Existing Bot API rows keep NULL. An already ambiguous legacy send must never
-- be replayed using a newly generated MTProto identity.
ALTER TABLE notification_outbox ADD COLUMN IF NOT EXISTS telegram_random_id bigint;
ALTER TABLE notification_outbox ADD COLUMN IF NOT EXISTS telegram_transport text NOT NULL DEFAULT 'bot_api';
ALTER TABLE notification_outbox ADD COLUMN IF NOT EXISTS delivery_uncertain boolean NOT NULL DEFAULT false;
ALTER TABLE notification_outbox ADD COLUMN IF NOT EXISTS dispatch_chat_id text;
ALTER TABLE notification_outbox ADD COLUMN IF NOT EXISTS dispatch_chat_type text;
ALTER TABLE notification_outbox DROP CONSTRAINT IF EXISTS notification_outbox_telegram_transport_check;
ALTER TABLE notification_outbox ADD CONSTRAINT notification_outbox_telegram_transport_check
    CHECK (telegram_transport IN ('bot_api', 'mtproto'));
ALTER TABLE notification_outbox ALTER COLUMN telegram_random_id SET DEFAULT
    (('x' || substr(replace(gen_random_uuid()::text, '-', ''), 1, 16))::bit(64)::bigint);
CREATE UNIQUE INDEX IF NOT EXISTS notification_outbox_random_id_idx
    ON notification_outbox (telegram_random_id) WHERE telegram_random_id IS NOT NULL;
ALTER TABLE notification_outbox ALTER COLUMN text DROP NOT NULL;
ALTER TABLE notification_outbox DROP CONSTRAINT IF EXISTS notification_outbox_text_check;
ALTER TABLE notification_outbox ADD CONSTRAINT notification_outbox_text_check
    CHECK ((text IS NULL AND status IN ('delivered', 'failed', 'uncertain'))
        OR (text IS NOT NULL AND length(text) BETWEEN 1 AND 4096));
ALTER TABLE notification_outbox DROP CONSTRAINT IF EXISTS notification_outbox_status_check;
ALTER TABLE notification_outbox ADD CONSTRAINT notification_outbox_status_check
    CHECK (status IN ('accepted', 'processing', 'delivered', 'failed', 'uncertain'));
CREATE UNIQUE INDEX IF NOT EXISTS notification_outbox_idempotency_idx
    ON notification_outbox (producer_id, idempotency_key) WHERE idempotency_key IS NOT NULL;
CREATE INDEX IF NOT EXISTS notification_outbox_pending_idx
    ON notification_outbox (status) WHERE status = 'accepted';
CREATE INDEX IF NOT EXISTS notification_outbox_claim_idx
    ON notification_outbox (accepted_at, id) WHERE status IN ('accepted', 'processing');
CREATE INDEX IF NOT EXISTS notification_outbox_due_idx
    ON notification_outbox (next_attempt_at, accepted_at, id) WHERE status = 'accepted';

CREATE TABLE IF NOT EXISTS notification_rate_limits (
    scope text NOT NULL CHECK (scope IN ('bot', 'destination')),
    entity_id uuid NOT NULL,
    next_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (scope, entity_id)
);

CREATE INDEX IF NOT EXISTS notification_outbox_accepted_at_idx ON notification_outbox (accepted_at);
CREATE INDEX IF NOT EXISTS notification_outbox_completed_at_idx ON notification_outbox (completed_at) WHERE completed_at IS NOT NULL;
CREATE INDEX IF NOT EXISTS notification_audit_target_idx ON notification_audit (target_type, target_id, occurred_at DESC);
CREATE INDEX IF NOT EXISTS notification_audit_occurred_at_idx ON notification_audit (occurred_at);

-- Channel display name (optional, operator-facing only).
ALTER TABLE telegram_destinations ADD COLUMN IF NOT EXISTS label text;
ALTER TABLE telegram_destinations DROP CONSTRAINT IF EXISTS telegram_destinations_label_check;
ALTER TABLE telegram_destinations ADD CONSTRAINT telegram_destinations_label_check
    CHECK (label IS NULL OR length(label) BETWEEN 1 AND 64);

-- Producer API keys: several active keys per producer allow rotation with overlap.
CREATE TABLE IF NOT EXISTS producer_keys (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    producer_id uuid NOT NULL REFERENCES notification_producers(id),
    key_hash bytea NOT NULL UNIQUE,
    status text NOT NULL CHECK (status IN ('active', 'revoked')),
    created_at timestamptz NOT NULL DEFAULT now(),
    last_used_at timestamptz,
    revoked_at timestamptz
);
CREATE INDEX IF NOT EXISTS producer_keys_producer_idx ON producer_keys (producer_id);
ALTER TABLE notification_producers ALTER COLUMN key_hash DROP NOT NULL;
INSERT INTO producer_keys (producer_id, key_hash, status)
    SELECT id, key_hash, 'active' FROM notification_producers WHERE key_hash IS NOT NULL
    ON CONFLICT (key_hash) DO NOTHING;

-- Per-producer admission limits (token bucket plus optional daily quota). Rows are absent until an operator customises a producer.
CREATE TABLE IF NOT EXISTS producer_limit_defaults (
    id boolean PRIMARY KEY DEFAULT true CHECK (id),
    rate_per_minute integer NOT NULL CHECK (rate_per_minute BETWEEN 0 AND 100000),
    burst integer NOT NULL CHECK (burst BETWEEN 1 AND 100000),
    daily_quota integer CHECK (daily_quota IS NULL OR daily_quota BETWEEN 1 AND 100000000),
    updated_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO producer_limit_defaults (id, rate_per_minute, burst, daily_quota) VALUES (true, 60, 20, 10000)
    ON CONFLICT (id) DO NOTHING;

CREATE TABLE IF NOT EXISTS producer_limits (
    producer_id uuid PRIMARY KEY REFERENCES notification_producers(id),
    rate_per_minute integer NOT NULL CHECK (rate_per_minute BETWEEN 0 AND 100000),
    burst integer NOT NULL CHECK (burst BETWEEN 1 AND 100000),
    daily_quota integer CHECK (daily_quota IS NULL OR daily_quota BETWEEN 1 AND 100000000),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS producer_rate_state (
    producer_id uuid PRIMARY KEY REFERENCES notification_producers(id),
    tokens double precision NOT NULL,
    refilled_at timestamptz NOT NULL,
    usage_day date NOT NULL,
    usage_count integer NOT NULL DEFAULT 0 CHECK (usage_count >= 0)
);

-- Operator console accounts and sessions.
CREATE TABLE IF NOT EXISTS console_users (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    username text NOT NULL UNIQUE CHECK (username ~ '^[a-z][a-z0-9_.-]{2,63}$'),
    password_hash text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- One row per failed sign-in, for any username, so unknown names are throttled too.
CREATE TABLE IF NOT EXISTS console_login_failures (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    username text NOT NULL,
    at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS console_login_failures_username_idx ON console_login_failures (username, at DESC);
CREATE INDEX IF NOT EXISTS console_login_failures_at_idx ON console_login_failures (at DESC);

CREATE TABLE IF NOT EXISTS console_sessions (
    token_hash bytea PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES console_users(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS console_sessions_user_idx ON console_sessions (user_id);
CREATE INDEX IF NOT EXISTS console_sessions_expires_idx ON console_sessions (expires_at);

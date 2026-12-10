package postgres

import (
	"context"
	"embed"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jooservices/telegram-notifications/internal/registry"
)

//go:embed schema.sql schema_down.sql
var migrations embed.FS

// Store uses explicit, parameterized SQL because this small registry has no generated query layer yet.
type Store struct{ pool *pgxpool.Pool }

var _ registry.Store = (*Store)(nil)

func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

func (s *Store) Ping(ctx context.Context) error {
	var ready bool
	if err := s.pool.QueryRow(ctx, `SELECT to_regclass('telegram_bots') IS NOT NULL
		AND to_regclass('telegram_destinations') IS NOT NULL
		AND to_regclass('notification_producers') IS NOT NULL
		AND to_regclass('notification_grants') IS NOT NULL
		AND to_regclass('notification_audit') IS NOT NULL
		AND to_regclass('notification_outbox') IS NOT NULL
		AND to_regclass('notification_rate_limits') IS NOT NULL
		AND to_regclass('producer_keys') IS NOT NULL
		AND to_regclass('producer_limit_defaults') IS NOT NULL
		AND to_regclass('producer_limits') IS NOT NULL
		AND to_regclass('producer_rate_state') IS NOT NULL
		AND to_regclass('console_users') IS NOT NULL
		AND to_regclass('console_sessions') IS NOT NULL
		AND to_regclass('console_login_failures') IS NOT NULL`).Scan(&ready); err != nil {
		return err
	}
	if !ready {
		return errors.New("registry schema is not installed")
	}
	return nil
}

func (s *Store) Migrate(ctx context.Context) error {
	schema, _ := migrations.ReadFile("schema.sql") // Embedded at compile time.
	_, err := s.pool.Exec(ctx, string(schema))
	return err
}

func (s *Store) CreateBot(ctx context.Context, identity registry.BotIdentity, sealed []byte) (registry.Bot, error) {
	var bot registry.Bot
	err := s.pool.QueryRow(ctx, `INSERT INTO telegram_bots (telegram_id, username, token_ciphertext, status)
		VALUES ($1, $2, $3, 'active') RETURNING id::text, telegram_id, username, status, version`,
		identity.TelegramID, identity.Username, sealed).Scan(&bot.ID, &bot.TelegramID, &bot.Username, &bot.Status, &bot.Version)
	return bot, classify(err)
}

func (s *Store) GetBot(ctx context.Context, id string) (registry.Bot, error) {
	var bot registry.Bot
	err := s.pool.QueryRow(ctx, `SELECT id::text, telegram_id, username, status, version FROM telegram_bots WHERE id = $1`, id).
		Scan(&bot.ID, &bot.TelegramID, &bot.Username, &bot.Status, &bot.Version)
	return bot, classify(err)
}

func (s *Store) ActiveBot(ctx context.Context, id string) (registry.BotSecret, error) {
	var bot registry.BotSecret
	err := s.pool.QueryRow(ctx, `SELECT id::text, telegram_id, username, status, version, token_ciphertext
		FROM telegram_bots WHERE id = $1`, id).
		Scan(&bot.ID, &bot.TelegramID, &bot.Username, &bot.Status, &bot.Version, &bot.Ciphertext)
	if err != nil {
		return registry.BotSecret{}, classify(err)
	}
	if bot.Status != "active" {
		return registry.BotSecret{}, registry.ErrInactive
	}
	return bot, nil
}

func (s *Store) BeginRotation(ctx context.Context, id string) (int64, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var version int64
	err = tx.QueryRow(ctx, `UPDATE telegram_bots SET status = 'disabled', version = version + 1,
		updated_at = now() WHERE id = $1 RETURNING version`, id).Scan(&version)
	if err != nil {
		return 0, classify(err)
	}
	if _, err = tx.Exec(ctx, `UPDATE telegram_destinations SET status = 'disabled', version = version + 1, updated_at = now()
		WHERE bot_id = $1`, id); err != nil {
		return 0, err
	}
	return version, tx.Commit(ctx)
}

func (s *Store) ActivateRotation(ctx context.Context, id string, version int64, identity registry.BotIdentity, sealed []byte) (registry.Bot, error) {
	var bot registry.Bot
	err := s.pool.QueryRow(ctx, `UPDATE telegram_bots SET username = $4,
		token_ciphertext = $5, status = 'active', updated_at = now()
		WHERE id = $1 AND version = $2 AND status = 'disabled' AND telegram_id = $3
		RETURNING id::text, telegram_id, username, status, version`,
		id, version, identity.TelegramID, identity.Username, sealed).
		Scan(&bot.ID, &bot.TelegramID, &bot.Username, &bot.Status, &bot.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return registry.Bot{}, registry.ErrChanged
	}
	return bot, classify(err)
}

func (s *Store) DisableBot(ctx context.Context, id string) (registry.Bot, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return registry.Bot{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var bot registry.Bot
	err = tx.QueryRow(ctx, `UPDATE telegram_bots SET status = 'disabled', version = version + 1,
		updated_at = now() WHERE id = $1 RETURNING id::text, telegram_id, username, status, version`, id).
		Scan(&bot.ID, &bot.TelegramID, &bot.Username, &bot.Status, &bot.Version)
	if err != nil {
		return registry.Bot{}, classify(err)
	}
	if _, err = tx.Exec(ctx, `UPDATE telegram_destinations SET status = 'disabled', version = version + 1, updated_at = now()
		WHERE bot_id = $1`, id); err != nil {
		return registry.Bot{}, err
	}
	return bot, tx.Commit(ctx)
}

func (s *Store) CreateDestination(ctx context.Context, botID string, version int64, chat registry.ChatIdentity) (registry.Destination, error) {
	var destination registry.Destination
	err := s.pool.QueryRow(ctx, `INSERT INTO telegram_destinations (bot_id, chat_id, chat_type, status, label)
		SELECT id, $3, $4, 'active', nullif($5, '') FROM telegram_bots WHERE id = $1 AND version = $2 AND status = 'active' FOR SHARE
		RETURNING id::text, bot_id::text, chat_id, chat_type, status, version, coalesce(label, '')`, botID, version, chat.ChatID, chat.Type, chat.Name).
		Scan(&destination.ID, &destination.BotID, &destination.ChatID, &destination.Type, &destination.Status, &destination.Version, &destination.Name)
	if errors.Is(err, pgx.ErrNoRows) {
		return registry.Destination{}, registry.ErrChanged
	}
	return destination, classify(err)
}

func (s *Store) GetDestination(ctx context.Context, id string) (registry.Destination, error) {
	var destination registry.Destination
	err := s.pool.QueryRow(ctx, `SELECT id::text, bot_id::text, chat_id, chat_type, status, version, coalesce(label, '')
		FROM telegram_destinations WHERE id = $1`, id).
		Scan(&destination.ID, &destination.BotID, &destination.ChatID, &destination.Type, &destination.Status, &destination.Version, &destination.Name)
	return destination, classify(err)
}

func (s *Store) BeginDestinationValidation(ctx context.Context, id string) (registry.Destination, error) {
	var destination registry.Destination
	err := s.pool.QueryRow(ctx, `UPDATE telegram_destinations SET status = 'disabled',
		version = version + 1, updated_at = now() WHERE id = $1
		RETURNING id::text, bot_id::text, chat_id, chat_type, status, version, coalesce(label, '')`, id).
		Scan(&destination.ID, &destination.BotID, &destination.ChatID, &destination.Type, &destination.Status, &destination.Version, &destination.Name)
	return destination, classify(err)
}

func (s *Store) ActivateDestination(ctx context.Context, id string, destinationVersion, botVersion int64, chat registry.ChatIdentity) (registry.Destination, error) {
	var destination registry.Destination
	err := s.pool.QueryRow(ctx, `UPDATE telegram_destinations AS d SET chat_id = $4, chat_type = $5,
		status = 'active', updated_at = now() FROM telegram_bots AS b
		WHERE d.id = $1 AND d.version = $2 AND d.bot_id = b.id AND b.version = $3 AND b.status = 'active'
		RETURNING d.id::text, d.bot_id::text, d.chat_id, d.chat_type, d.status, d.version, coalesce(d.label, '')`, id, destinationVersion, botVersion, chat.ChatID, chat.Type).
		Scan(&destination.ID, &destination.BotID, &destination.ChatID, &destination.Type, &destination.Status, &destination.Version, &destination.Name)
	if errors.Is(err, pgx.ErrNoRows) {
		return registry.Destination{}, registry.ErrChanged
	}
	return destination, classify(err)
}

func (s *Store) DisableDestination(ctx context.Context, id string) (registry.Destination, error) {
	var destination registry.Destination
	err := s.pool.QueryRow(ctx, `UPDATE telegram_destinations SET status = 'disabled', version = version + 1, updated_at = now()
		WHERE id = $1 RETURNING id::text, bot_id::text, chat_id, chat_type, status, version, coalesce(label, '')`, id).
		Scan(&destination.ID, &destination.BotID, &destination.ChatID, &destination.Type, &destination.Status, &destination.Version, &destination.Name)
	return destination, classify(err)
}

func classify(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return registry.ErrNotFound
	}
	var postgresError *pgconn.PgError
	if errors.As(err, &postgresError) && postgresError.Code == "23505" {
		return registry.ErrDuplicate
	}
	return err
}

func (s *Store) ListBots(ctx context.Context) ([]registry.Bot, error) {
	rows, err := s.pool.Query(ctx, `SELECT id::text, telegram_id, username, status, version
		FROM telegram_bots ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	bots := make([]registry.Bot, 0)
	for rows.Next() {
		var bot registry.Bot
		if err := rows.Scan(&bot.ID, &bot.TelegramID, &bot.Username, &bot.Status, &bot.Version); err != nil {
			return nil, err
		}
		bots = append(bots, bot)
	}
	return bots, rows.Err()
}

func (s *Store) ListDestinations(ctx context.Context) ([]registry.Destination, error) {
	rows, err := s.pool.Query(ctx, `SELECT d.id::text, d.bot_id::text, d.chat_id, d.chat_type, d.status, d.version,
		coalesce(d.label, ''), b.username FROM telegram_destinations d JOIN telegram_bots b ON b.id = d.bot_id
		ORDER BY coalesce(d.label, d.chat_id), d.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	destinations := make([]registry.Destination, 0)
	for rows.Next() {
		var d registry.Destination
		if err := rows.Scan(&d.ID, &d.BotID, &d.ChatID, &d.Type, &d.Status, &d.Version, &d.Name, &d.BotUsername); err != nil {
			return nil, err
		}
		destinations = append(destinations, d)
	}
	return destinations, rows.Err()
}

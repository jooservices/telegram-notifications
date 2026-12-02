package postgres

import (
	"context"

	"github.com/jooservices/telegram-notifications/internal/producer"
)

const listLimit = 500

func (s *Store) ListProducers(ctx context.Context) ([]producer.ProducerSummary, error) {
	rows, err := s.pool.Query(ctx, `SELECT p.id::text,p.name,p.status,p.created_at,
		count(k.id) FILTER (WHERE k.status='active'),max(k.last_used_at),p.text_retention_days,p.metadata_retention_days
		FROM notification_producers p LEFT JOIN producer_keys k ON k.producer_id=p.id
		GROUP BY p.id ORDER BY p.name LIMIT $1`, listLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]producer.ProducerSummary, 0)
	for rows.Next() {
		var item producer.ProducerSummary
		if err := rows.Scan(&item.ID, &item.Name, &item.Status, &item.CreatedAt, &item.ActiveKeys, &item.LastKeyUse, &item.TextDays, &item.MetadataDays); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) ListGrants(ctx context.Context) ([]producer.GrantView, error) {
	rows, err := s.pool.Query(ctx, `SELECT g.id::text,g.producer_id::text,g.destination_id::text,g.status,
		p.name,d.chat_id,coalesce(d.label,''),b.username
		FROM notification_grants g JOIN notification_producers p ON p.id=g.producer_id
		JOIN telegram_destinations d ON d.id=g.destination_id JOIN telegram_bots b ON b.id=d.bot_id
		ORDER BY g.updated_at DESC,g.id LIMIT $1`, listLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]producer.GrantView, 0)
	for rows.Next() {
		var item producer.GrantView
		if err := rows.Scan(&item.ID, &item.ProducerID, &item.DestinationID, &item.Status,
			&item.ProducerName, &item.ChatID, &item.DestinationName, &item.BotUsername); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) AuditByAction(ctx context.Context, limit int, action string) ([]producer.Audit, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,actor,target_type,target_id::text,action,occurred_at
		FROM notification_audit WHERE $2='' OR action=$2 ORDER BY id DESC LIMIT $1`, limit, action)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	records := make([]producer.Audit, 0)
	for rows.Next() {
		var record producer.Audit
		if err := rows.Scan(&record.ID, &record.Actor, &record.TargetType, &record.TargetID, &record.Action, &record.OccurredAt); err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, rows.Err()
}

package producer

import (
	"context"
	"time"
)

// ProducerSummary is a list row: safe fields plus key usage.
type ProducerSummary struct {
	Producer
	CreatedAt    time.Time  `json:"created_at"`
	ActiveKeys   int        `json:"active_keys"`
	LastKeyUse   *time.Time `json:"last_key_use,omitempty"`
	TextDays     int        `json:"text_days"`
	MetadataDays int        `json:"metadata_days"`
}

// GrantView is a grant with the names an operator recognises.
type GrantView struct {
	Grant
	ProducerName    string `json:"producer_name"`
	ChatID          string `json:"chat_id"`
	DestinationName string `json:"destination_name,omitempty"`
	BotUsername     string `json:"bot_username"`
}

// ViewStore reads list views. Each returns every record, in a stable order, with safe fields only.
type ViewStore interface {
	ListProducers(ctx context.Context) ([]ProducerSummary, error)
	ListGrants(ctx context.Context) ([]GrantView, error)
	AuditByAction(ctx context.Context, limit int, action string) ([]Audit, error)
}

func (s *Service) Producers(ctx context.Context) ([]ProducerSummary, error) {
	return s.store.ListProducers(ctx)
}

func (s *Service) Grants(ctx context.Context) ([]GrantView, error) {
	return s.store.ListGrants(ctx)
}

// AuditFiltered returns recent audit entries, optionally limited to one action.
func (s *Service) AuditFiltered(ctx context.Context, limit int, action string) ([]Audit, error) {
	if limit < 1 || limit > 100 || len(action) > 64 {
		return nil, ErrInvalid
	}
	return s.store.AuditByAction(ctx, limit, action)
}

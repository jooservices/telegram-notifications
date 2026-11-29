package producer

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	ErrInvalid         = errors.New("invalid producer request")
	ErrNotFound        = errors.New("producer resource not found")
	ErrDuplicate       = errors.New("producer resource already exists")
	ErrUnauthenticated = errors.New("producer authorization required")
	ErrForbidden       = errors.New("producer is not granted this destination")
	ErrIdempotency     = errors.New("idempotency key already used for another payload")
	ErrCapacity        = errors.New("notification queue is at capacity")
)

var producerName = regexp.MustCompile(`^[a-z][a-z0-9_-]{2,63}$`)
var idempotencyKeyPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{8,128}$`)

type Producer struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

type RetentionPolicy struct {
	ProducerID   string `json:"producer_id"`
	TextDays     int    `json:"text_days"`
	MetadataDays int    `json:"metadata_days"`
}

type IssuedProducer struct {
	Producer
	APIKey string `json:"api_key"`
}

type Grant struct {
	ID            string `json:"id"`
	ProducerID    string `json:"producer_id"`
	DestinationID string `json:"destination_id"`
	Status        string `json:"status"`
}

type Audit struct {
	ID         int64     `json:"id"`
	Actor      string    `json:"actor"`
	TargetType string    `json:"target_type"`
	TargetID   string    `json:"target_id"`
	Action     string    `json:"action"`
	OccurredAt time.Time `json:"occurred_at"`
}

type Receipt struct {
	ID         string    `json:"id"`
	Status     string    `json:"status"`
	AcceptedAt time.Time `json:"accepted_at"`
	Reason     string    `json:"reason,omitempty"`
}

// DeliveryEvent contains only safe delivery evidence, never message text or credentials.
type DeliveryEvent struct {
	Action            string    `json:"action"`
	OccurredAt        time.Time `json:"occurred_at"`
	SendAttemptNumber *int      `json:"send_attempt_number,omitempty"`
	TelegramMessageID *int64    `json:"telegram_message_id,omitempty"`
}

type NotificationTrace struct {
	ID                string          `json:"id"`
	ProducerID        string          `json:"producer_id"`
	DestinationID     string          `json:"destination_id"`
	Status            string          `json:"status"`
	AcceptedAt        time.Time       `json:"accepted_at"`
	CompletedAt       *time.Time      `json:"completed_at,omitempty"`
	SendAttempts      int             `json:"send_attempts"`
	TelegramMessageID *int64          `json:"telegram_message_id,omitempty"`
	Reason            string          `json:"reason,omitempty"`
	Events            []DeliveryEvent `json:"events"`
}

type Submission struct {
	KeyHash        [32]byte
	DestinationID  string
	Text           string
	IdempotencyKey string
	PayloadHash    [32]byte
	Capacity       int
}

type Store interface {
	CreateProducer(context.Context, string, [32]byte, string) (Producer, error)
	GetProducer(context.Context, string) (Producer, error)
	DisableProducer(context.Context, string, string) (Producer, error)
	Grant(context.Context, string, string, string) (Grant, error)
	GetGrant(context.Context, string) (Grant, error)
	Revoke(context.Context, string, string) (Grant, error)
	Audit(context.Context, int) ([]Audit, error)
	Submit(context.Context, Submission) (Receipt, error)
	Receipt(context.Context, [32]byte, string) (Receipt, error)
	Trace(context.Context, string) (NotificationTrace, error)
	SetRetention(context.Context, string, int, int, string) (RetentionPolicy, error)
}

type Service struct {
	store    Store
	actor    string
	random   io.Reader
	capacity int
}

func New(store Store, operatorKey string, capacity int) *Service {
	fingerprint := sha256.Sum256([]byte(operatorKey))
	return &Service{store: store, actor: "operator:" + base64.RawURLEncoding.EncodeToString(fingerprint[:8]), random: rand.Reader, capacity: capacity}
}

func (s *Service) Trace(ctx context.Context, id string) (NotificationTrace, error) {
	return s.store.Trace(ctx, id)
}

func (s *Service) SetRetention(ctx context.Context, id string, textDays, metadataDays int) (RetentionPolicy, error) {
	if textDays < 1 || textDays > 30 || metadataDays < textDays || metadataDays > 90 {
		return RetentionPolicy{}, ErrInvalid
	}
	return s.store.SetRetention(ctx, id, textDays, metadataDays, s.actor)
}

func (s *Service) Register(ctx context.Context, name string) (IssuedProducer, error) {
	if !producerName.MatchString(name) {
		return IssuedProducer{}, ErrInvalid
	}
	secret := make([]byte, 32)
	if _, err := io.ReadFull(s.random, secret); err != nil {
		return IssuedProducer{}, err
	}
	key := base64.RawURLEncoding.EncodeToString(secret)
	producer, err := s.store.CreateProducer(ctx, name, sha256.Sum256([]byte(key)), s.actor)
	if err != nil {
		return IssuedProducer{}, err
	}
	return IssuedProducer{Producer: producer, APIKey: key}, nil
}

func (s *Service) Producer(ctx context.Context, id string) (Producer, error) {
	return s.store.GetProducer(ctx, id)
}

func (s *Service) Disable(ctx context.Context, id string) (Producer, error) {
	return s.store.DisableProducer(ctx, id, s.actor)
}

func (s *Service) Grant(ctx context.Context, producerID, destinationID string) (Grant, error) {
	return s.store.Grant(ctx, producerID, destinationID, s.actor)
}

func (s *Service) GrantRecord(ctx context.Context, id string) (Grant, error) {
	return s.store.GetGrant(ctx, id)
}

func (s *Service) Revoke(ctx context.Context, id string) (Grant, error) {
	return s.store.Revoke(ctx, id, s.actor)
}

func (s *Service) Audit(ctx context.Context, limit int) ([]Audit, error) {
	if limit < 1 || limit > 100 {
		return nil, ErrInvalid
	}
	return s.store.Audit(ctx, limit)
}

func (s *Service) Submit(ctx context.Context, key, destinationID, message, idempotencyKey string) (Receipt, error) {
	if key == "" {
		return Receipt{}, ErrUnauthenticated
	}
	if !idempotencyKeyPattern.MatchString(idempotencyKey) || utf8.RuneCountInString(message) < 1 || utf8.RuneCountInString(message) > 4096 || strings.TrimSpace(message) == "" {
		return Receipt{}, ErrInvalid
	}
	return s.store.Submit(ctx, Submission{
		KeyHash: sha256.Sum256([]byte(key)), DestinationID: destinationID, Text: message,
		IdempotencyKey: idempotencyKey, PayloadHash: sha256.Sum256([]byte(strings.ToLower(destinationID) + "\x00" + message)), Capacity: s.capacity,
	})
}

func (s *Service) Receipt(ctx context.Context, key, id string) (Receipt, error) {
	if key == "" {
		return Receipt{}, ErrUnauthenticated
	}
	return s.store.Receipt(ctx, sha256.Sum256([]byte(key)), id)
}

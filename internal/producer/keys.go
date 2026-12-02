package producer

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"time"
)

// Key is the safe, non-secret record of one producer API key.
type Key struct {
	ID         string     `json:"id"`
	ProducerID string     `json:"producer_id"`
	Status     string     `json:"status"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

// IssuedKey carries the raw key exactly once, in the response that created it.
type IssuedKey struct {
	Key
	APIKey string `json:"api_key"`
}

// KeyStore persists key hashes and lifecycle metadata. It never sees or returns a raw key.
type KeyStore interface {
	IssueKey(ctx context.Context, producerID string, hash [32]byte, actor string) (Key, error)
	ListKeys(ctx context.Context, producerID string) ([]Key, error)
	RevokeKey(ctx context.Context, producerID, keyID, actor string) (Key, error)
}

func newSecret(random io.Reader) (string, [32]byte, error) {
	secret := make([]byte, 32)
	if _, err := io.ReadFull(random, secret); err != nil {
		return "", [32]byte{}, err
	}
	key := base64.RawURLEncoding.EncodeToString(secret)
	return key, sha256.Sum256([]byte(key)), nil
}

// IssueKey adds another active key; existing keys keep working so a producer can rotate with overlap.
func (s *Service) IssueKey(ctx context.Context, producerID string) (IssuedKey, error) {
	key, hash, err := newSecret(s.random)
	if err != nil {
		return IssuedKey{}, err
	}
	record, err := s.store.IssueKey(ctx, producerID, hash, s.actorOf(ctx))
	if err != nil {
		return IssuedKey{}, err
	}
	return IssuedKey{Key: record, APIKey: key}, nil
}

func (s *Service) Keys(ctx context.Context, producerID string) ([]Key, error) {
	return s.store.ListKeys(ctx, producerID)
}

// RevokeKey rejects one key on its next use; repeating it is safe.
func (s *Service) RevokeKey(ctx context.Context, producerID, keyID string) (Key, error) {
	return s.store.RevokeKey(ctx, producerID, keyID, s.actorOf(ctx))
}

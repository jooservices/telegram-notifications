package producer

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
)

type fakeStore struct {
	createdHash [32]byte
	actor       string
	createErr   error
	submitHash  [32]byte
	submitErr   error
}

func (f *fakeStore) CreateProducer(_ context.Context, _ string, hash [32]byte, actor string) (Producer, error) {
	f.createdHash = hash
	f.actor = actor
	return Producer{ID: "producer-id", Status: "active"}, f.createErr
}
func (f *fakeStore) GetProducer(context.Context, string) (Producer, error) {
	return Producer{ID: "producer-id"}, nil
}
func (f *fakeStore) DisableProducer(_ context.Context, _ string, actor string) (Producer, error) {
	f.actor = actor
	return Producer{Status: "disabled"}, nil
}
func (f *fakeStore) Grant(_ context.Context, _, _, actor string) (Grant, error) {
	f.actor = actor
	return Grant{Status: "active"}, nil
}
func (f *fakeStore) GetGrant(context.Context, string) (Grant, error) {
	return Grant{Status: "active"}, nil
}
func (f *fakeStore) Revoke(_ context.Context, _, actor string) (Grant, error) {
	f.actor = actor
	return Grant{Status: "revoked"}, nil
}
func (f *fakeStore) Audit(context.Context, int) ([]Audit, error) {
	return []Audit{{Action: "granted"}}, nil
}
func (f *fakeStore) Submit(_ context.Context, hash [32]byte, _, _ string) (Receipt, error) {
	f.submitHash = hash
	return Receipt{Status: "accepted"}, f.submitErr
}

type failedReader struct{}

func (failedReader) Read([]byte) (int, error) { return 0, errors.New("entropy unavailable") }

func TestProducerServiceIssuesKeyOnceAndDelegatesSafely(t *testing.T) {
	store := &fakeStore{}
	service := New(store, "operator-test-key")
	if _, err := service.Register(context.Background(), "A"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid name: %v", err)
	}
	issued, err := service.Register(context.Background(), "speedtest")
	if err != nil || issued.ID == "" || len(issued.APIKey) < 32 || store.createdHash != sha256.Sum256([]byte(issued.APIKey)) || !strings.HasPrefix(store.actor, "operator:") {
		t.Fatalf("unsafe producer issuance: %+v %v", issued, err)
	}
	store.createErr = ErrDuplicate
	if _, err := service.Register(context.Background(), "another"); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate not surfaced: %v", err)
	}
	service.random = failedReader{}
	if _, err := service.Register(context.Background(), "another"); err == nil || strings.Contains(err.Error(), issued.APIKey) {
		t.Fatalf("entropy failure not safe: %v", err)
	}
	if value, _ := service.Producer(context.Background(), "id"); value.ID == "" {
		t.Fatal("producer read failed")
	}
	if value, _ := service.Disable(context.Background(), "id"); value.Status != "disabled" {
		t.Fatal("producer disable failed")
	}
	if value, _ := service.Grant(context.Background(), "producer", "dest"); value.Status != "active" {
		t.Fatal("grant failed")
	}
	if value, _ := service.GrantRecord(context.Background(), "grant"); value.Status != "active" {
		t.Fatal("grant read failed")
	}
	if value, _ := service.Revoke(context.Background(), "grant"); value.Status != "revoked" {
		t.Fatal("revoke failed")
	}
	if _, err := service.Audit(context.Background(), 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid audit limit: %v", err)
	}
	if value, err := service.Audit(context.Background(), 10); err != nil || len(value) != 1 {
		t.Fatalf("audit failed: %v", err)
	}
	if _, err := service.Submit(context.Background(), "", "dest", "hello"); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("missing key: %v", err)
	}
	for _, message := range []string{"", " ", strings.Repeat("x", 4097)} {
		if _, err := service.Submit(context.Background(), "key", "dest", message); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid text accepted: %v", err)
		}
	}
	store.submitErr = ErrForbidden
	if _, err := service.Submit(context.Background(), issued.APIKey, "dest", "hello"); !errors.Is(err, ErrForbidden) || store.submitHash != sha256.Sum256([]byte(issued.APIKey)) {
		t.Fatalf("submission guard failed: %v", err)
	}
	store.submitErr = nil
	if _, err := service.Submit(context.Background(), issued.APIKey, "dest", strings.Repeat("🙂", 4096)); err != nil {
		t.Fatalf("valid 4096-character text rejected: %v", err)
	}
}

package producer

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
)

type fakeStore struct {
	Store
	createdHash [32]byte
	actor       string
	createErr   error
	submitHash  [32]byte
	submitErr   error
	submission  Submission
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
func (f *fakeStore) AuditByAction(context.Context, int, string) ([]Audit, error) {
	return []Audit{{Action: "granted"}}, nil
}
func (f *fakeStore) Submit(_ context.Context, request Submission) (Receipt, error) {
	f.submitHash = request.KeyHash
	f.submission = request
	return Receipt{Status: "accepted"}, f.submitErr
}
func (f *fakeStore) Receipt(context.Context, [32]byte, string) (Receipt, error) {
	return Receipt{ID: "receipt-id", Status: "accepted"}, nil
}
func (f *fakeStore) Trace(context.Context, string) (NotificationTrace, error) {
	return NotificationTrace{ID: "receipt-id", Status: "accepted"}, nil
}
func (f *fakeStore) SetRetention(_ context.Context, id string, textDays, metadataDays int, _ string) (RetentionPolicy, error) {
	return RetentionPolicy{ProducerID: id, TextDays: textDays, MetadataDays: metadataDays}, nil
}

type failedReader struct{}

func (failedReader) Read([]byte) (int, error) { return 0, errors.New("entropy unavailable") }

func TestProducerServiceIssuesKeyOnceAndDelegatesSafely(t *testing.T) {
	store := &fakeStore{}
	service := New(store, "operator-test-key", 100)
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
	if value, _ := service.Trace(context.Background(), "receipt-id"); value.ID != "receipt-id" {
		t.Fatal("operator trace delegation failed")
	}
	for _, policy := range []struct{ text, metadata int }{{0, 90}, {31, 90}, {30, 29}, {30, 91}} {
		if _, err := service.SetRetention(context.Background(), "id", policy.text, policy.metadata); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid retention accepted: %+v", policy)
		}
	}
	if policy, err := service.SetRetention(context.Background(), "id", 7, 30); err != nil || policy.TextDays != 7 || policy.MetadataDays != 30 {
		t.Fatalf("retention delegation: %+v %v", policy, err)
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
	if _, err := service.AuditFiltered(context.Background(), 0, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid audit limit: %v", err)
	}
	if value, err := service.AuditFiltered(context.Background(), 10, ""); err != nil || len(value) != 1 {
		t.Fatalf("audit failed: %v", err)
	}
	if _, err := service.Submit(context.Background(), "", "dest", "hello", "request-001"); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("missing key: %v", err)
	}
	for _, message := range []string{"", " ", strings.Repeat("x", 4097)} {
		if _, err := service.Submit(context.Background(), "key", "dest", message, "request-001"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid text accepted: %v", err)
		}
	}
	store.submitErr = ErrForbidden
	if _, err := service.Submit(context.Background(), issued.APIKey, "dest", "hello", "request-001"); !errors.Is(err, ErrForbidden) || store.submitHash != sha256.Sum256([]byte(issued.APIKey)) || store.submission.Capacity != 100 {
		t.Fatalf("submission guard failed: %v", err)
	}
	store.submitErr = nil
	if _, err := service.Submit(context.Background(), issued.APIKey, "dest", strings.Repeat("🙂", 4096), "request-002"); err != nil {
		t.Fatalf("valid 4096-character text rejected: %v", err)
	}
	if _, err := service.Receipt(context.Background(), "", "receipt-id"); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("missing receipt credential: %v", err)
	}
	if receipt, err := service.Receipt(context.Background(), issued.APIKey, "receipt-id"); err != nil || receipt.ID != "receipt-id" {
		t.Fatalf("receipt lookup failed: %+v %v", receipt, err)
	}
}

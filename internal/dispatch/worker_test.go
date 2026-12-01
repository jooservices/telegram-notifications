package dispatch

import (
	"context"
	"errors"
	"testing"
	"time"
)

type fakeStore struct {
	claims      []Claim
	claimErr    error
	startedErr  error
	completeErr error
	reserveErr  error
	ready       bool
	retryErr    error
	retries     int
	ambiguous   int
	started     int
	completed   []string
	messageIDs  []int64
}

func (s *fakeStore) Claim(_ context.Context, _ int, _ time.Duration) ([]Claim, error) {
	return s.claims, s.claimErr
}
func (s *fakeStore) MarkDispatchStarted(_ context.Context, _ Claim) error {
	s.started++
	return s.startedErr
}
func (s *fakeStore) Reserve(_ context.Context, _ Claim, _, _ time.Duration) (bool, error) {
	if s.reserveErr != nil {
		return false, s.reserveErr
	}
	return s.ready, nil
}
func (s *fakeStore) RetryAfter(_ context.Context, _ Claim, _ time.Duration, _ int) error {
	s.retries++
	return s.retryErr
}
func (s *fakeStore) Ambiguous(_ context.Context, _ Claim, _ time.Duration, _ int) error {
	s.ambiguous++
	return s.retryErr
}
func (s *fakeStore) Complete(_ context.Context, _ Claim, status string, messageID int64) error {
	s.completed = append(s.completed, status)
	s.messageIDs = append(s.messageIDs, messageID)
	return s.completeErr
}

type fakeGateway struct {
	err  error
	sent int
}

func (g *fakeGateway) Send(_ context.Context, _ Claim) (int64, error) {
	g.sent++
	if g.err != nil {
		return 0, g.err
	}
	return 42, nil
}

func TestWorkerBoundsAndResults(t *testing.T) {
	store := &fakeStore{claims: []Claim{{ID: "one"}, {ID: "two"}}, ready: true}
	gateway := &fakeGateway{}
	worker := New(store, gateway, time.Second, 2, Policy{MaxSendAttempts: 5})
	count, err := worker.RunOnce(context.Background())
	if err != nil || count != 2 || gateway.sent != 2 || store.started != 2 || len(store.completed) != 2 || store.completed[0] != "delivered" || store.messageIDs[0] != 42 {
		t.Fatalf("worker did not send bounded batch: %d %v %+v %+v", count, err, store, gateway)
	}
	gateway.err = errors.New("response lost")
	store.claims = []Claim{{ID: "three"}}
	count, err = worker.RunOnce(context.Background())
	if err != nil || count != 1 || store.completed[2] != "uncertain" {
		t.Fatalf("unknown send outcome was retried or marked delivered: %d %v %+v", count, err, store.completed)
	}
	gateway.err = ErrDefiniteFailure
	store.claims = []Claim{{ID: "four"}}
	count, err = worker.RunOnce(context.Background())
	if err != nil || count != 1 || store.completed[3] != "failed" {
		t.Fatalf("definite rejection was mislabeled: %d %v %+v", count, err, store.completed)
	}
}

func TestWorkerPropagatesStoreErrorsWithoutSending(t *testing.T) {
	problem := errors.New("database unavailable")
	store := &fakeStore{claimErr: problem, ready: true}
	gateway := &fakeGateway{}
	worker := New(store, gateway, time.Second, 1, Policy{MaxSendAttempts: 5})
	if count, err := worker.RunOnce(context.Background()); count != 0 || !errors.Is(err, problem) || gateway.sent != 0 {
		t.Fatalf("claim failure: %d %v", count, err)
	}
	store.claimErr = nil
	store.claims = []Claim{{ID: "one"}}
	store.startedErr = problem
	if count, err := worker.RunOnce(context.Background()); count != 0 || !errors.Is(err, problem) || gateway.sent != 0 {
		t.Fatalf("start failure sent work: %d %v", count, err)
	}
	store.startedErr = nil
	store.completeErr = problem
	if count, err := worker.RunOnce(context.Background()); count != 1 || !errors.Is(err, problem) || gateway.sent != 1 {
		t.Fatalf("completion failure hidden: %d %v", count, err)
	}
	store.completeErr = nil
	store.claims = nil
	if count, err := worker.RunOnce(context.Background()); count != 0 || err != nil {
		t.Fatalf("empty queue: %d %v", count, err)
	}
}

func TestWorkerDefersPacedClaimAndSchedulesRateLimit(t *testing.T) {
	if message := (RateLimitError{Delay: time.Second}).Error(); message == "" {
		t.Fatal("rate limit error lacks a safe message")
	}
	problem := errors.New("database unavailable")
	store := &fakeStore{claims: []Claim{{ID: "one"}}}
	gateway := &fakeGateway{}
	worker := New(store, gateway, time.Second, 1, Policy{MaxSendAttempts: 2})
	if count, err := worker.RunOnce(context.Background()); count != 0 || err != nil || gateway.sent != 0 {
		t.Fatalf("paced work sent: %d %v", count, err)
	}
	store.reserveErr = problem
	if count, err := worker.RunOnce(context.Background()); count != 0 || !errors.Is(err, problem) {
		t.Fatalf("reserve failure hidden: %d %v", count, err)
	}
	store.reserveErr = nil
	store.ready = true
	gateway.err = RateLimitError{Delay: time.Second}
	if count, err := worker.RunOnce(context.Background()); count != 1 || err != nil || store.retries != 1 || len(store.completed) != 0 {
		t.Fatalf("429 was not scheduled: %d %v", count, err)
	}
	store.retryErr = problem
	if count, err := worker.RunOnce(context.Background()); count != 1 || !errors.Is(err, problem) {
		t.Fatalf("retry persistence failure hidden: %d %v", count, err)
	}
}

func TestWorkerSchedulesOnlyAmbiguousMTProtoResult(t *testing.T) {
	store := &fakeStore{claims: []Claim{{ID: "one", RandomID: 123}}, ready: true}
	gateway := &fakeGateway{err: errors.New("connection lost")}
	worker := New(store, gateway, time.Second, 1, Policy{MaxSendAttempts: 3, RetryAmbiguous: true})
	if count, err := worker.RunOnce(context.Background()); count != 1 || err != nil || store.ambiguous != 1 || len(store.completed) != 0 {
		t.Fatalf("ambiguous result was not scheduled: count=%d err=%v store=%+v", count, err, store)
	}
	gateway.err = ErrDefiniteFailure
	if count, err := worker.RunOnce(context.Background()); count != 1 || err != nil || store.ambiguous != 1 || len(store.completed) != 1 || store.completed[0] != "failed" {
		t.Fatalf("definite failure was retried: count=%d err=%v store=%+v", count, err, store)
	}
	problem := errors.New("database unavailable")
	gateway.err = errors.New("connection lost")
	store.retryErr = problem
	if count, err := worker.RunOnce(context.Background()); count != 1 || !errors.Is(err, problem) {
		t.Fatalf("ambiguous state persistence failure hidden: count=%d err=%v", count, err)
	}
}

func TestDefiniteRejectionOfRetryCannotEraseEarlierUncertainty(t *testing.T) {
	store := &fakeStore{claims: []Claim{{ID: "one", RandomID: 123, WasUncertain: true}}, ready: true}
	gateway := &fakeGateway{err: ErrDefiniteFailure}
	worker := New(store, gateway, time.Second, 1, Policy{MaxSendAttempts: 3, RetryAmbiguous: true})
	if count, err := worker.RunOnce(context.Background()); count != 1 || err != nil || len(store.completed) != 1 || store.completed[0] != "uncertain" {
		t.Fatalf("rejected retry falsely failed earlier uncertain send: count=%d err=%v results=%v", count, err, store.completed)
	}
}

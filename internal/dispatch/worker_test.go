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
	started     int
	completed   []string
}

func (s *fakeStore) Claim(_ context.Context, _ int, _ time.Duration) ([]Claim, error) {
	return s.claims, s.claimErr
}
func (s *fakeStore) MarkDispatchStarted(_ context.Context, _ Claim) error {
	s.started++
	return s.startedErr
}
func (s *fakeStore) Complete(_ context.Context, _ Claim, status string) error {
	s.completed = append(s.completed, status)
	return s.completeErr
}

type fakeGateway struct {
	err  error
	sent int
}

func (g *fakeGateway) Send(_ context.Context, _ Claim) error {
	g.sent++
	return g.err
}

func TestWorkerBoundsAndResults(t *testing.T) {
	store := &fakeStore{claims: []Claim{{ID: "one"}, {ID: "two"}}}
	gateway := &fakeGateway{}
	worker := New(store, gateway, time.Second, 2)
	count, err := worker.RunOnce(context.Background())
	if err != nil || count != 2 || gateway.sent != 2 || store.started != 2 || len(store.completed) != 2 || store.completed[0] != "delivered" {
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
	store := &fakeStore{claimErr: problem}
	gateway := &fakeGateway{}
	worker := New(store, gateway, time.Second, 1)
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
	if count, err := worker.RunOnce(context.Background()); count != 0 || !errors.Is(err, problem) || gateway.sent != 1 {
		t.Fatalf("completion failure hidden: %d %v", count, err)
	}
	store.completeErr = nil
	store.claims = nil
	if count, err := worker.RunOnce(context.Background()); count != 0 || err != nil {
		t.Fatalf("empty queue: %d %v", count, err)
	}
}

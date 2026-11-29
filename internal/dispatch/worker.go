package dispatch

import (
	"context"
	"errors"
	"time"
)

var ErrStaleClaim = errors.New("notification claim is no longer active")
var ErrDefiniteFailure = errors.New("notification delivery definitely failed")

// Claim is one owned attempt. Token is a fencing value, never a Telegram credential.
type Claim struct {
	ID            string
	Token         string
	Text          string
	DestinationID string
	ChatID        string
	BotSecret     []byte
	Attempt       int
	LeaseUntil    time.Time
}

type Store interface {
	Claim(context.Context, int, time.Duration) ([]Claim, error)
	MarkDispatchStarted(context.Context, Claim) error
	Complete(context.Context, Claim, string) error
}

// Gateway performs one send attempt. An error may mean Telegram accepted it;
// the worker therefore records an uncertain result and never retries it here.
type Gateway interface {
	Send(context.Context, Claim) error
}

type Worker struct {
	store   Store
	gateway Gateway
	lease   time.Duration
	batch   int
}

func New(store Store, gateway Gateway, lease time.Duration, batch int) *Worker {
	return &Worker{store: store, gateway: gateway, lease: lease, batch: batch}
}

// RunOnce processes one bounded batch. It does not hide a failed database write.
func (w *Worker) RunOnce(ctx context.Context) (int, error) {
	claims, err := w.store.Claim(ctx, w.batch, w.lease)
	if err != nil {
		return 0, err
	}
	for index, claim := range claims {
		if err := w.store.MarkDispatchStarted(ctx, claim); err != nil {
			return index, err
		}
		status := "delivered"
		if err := w.gateway.Send(ctx, claim); err != nil {
			status = "uncertain"
			if errors.Is(err, ErrDefiniteFailure) {
				status = "failed"
			}
		}
		if err := w.store.Complete(ctx, claim, status); err != nil {
			return index, err
		}
	}
	return len(claims), nil
}

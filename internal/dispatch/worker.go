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
	BotID         string
	ChatID        string
	ChatType      string
	BotSecret     []byte
	RandomID      int64
	WasUncertain  bool
	Attempt       int
	LeaseUntil    time.Time
}

type Store interface {
	Claim(context.Context, int, time.Duration) ([]Claim, error)
	Reserve(context.Context, Claim, time.Duration, time.Duration) (bool, error)
	MarkDispatchStarted(context.Context, Claim) error
	RetryAfter(context.Context, Claim, time.Duration, int) error
	Ambiguous(context.Context, Claim, time.Duration, int) error
	Complete(context.Context, Claim, string, int64) error
}

type RateLimitError struct{ Delay time.Duration }

func (e RateLimitError) Error() string { return "telegram rate limited the send" }

// Gateway performs one send attempt. An error may mean Telegram accepted it;
// the worker therefore records an uncertain result and never retries it here.
type Gateway interface {
	Send(context.Context, Claim) (int64, error)
}

type Worker struct {
	store   Store
	gateway Gateway
	lease   time.Duration
	batch   int
	policy  Policy
}

type Policy struct {
	BotInterval         time.Duration
	DestinationInterval time.Duration
	MaxSendAttempts     int
	RetryAmbiguous      bool
}

func New(store Store, gateway Gateway, lease time.Duration, batch int, policy Policy) *Worker {
	return &Worker{store: store, gateway: gateway, lease: lease, batch: batch, policy: policy}
}

// RunOnce processes one bounded batch. It does not hide a failed database write.
func (w *Worker) RunOnce(ctx context.Context) (int, error) {
	claims, err := w.store.Claim(ctx, w.batch, w.lease)
	if err != nil {
		return 0, err
	}
	attempted := 0
	for _, claim := range claims {
		ready, err := w.store.Reserve(ctx, claim, w.policy.BotInterval, w.policy.DestinationInterval)
		if err != nil {
			return attempted, err
		}
		if !ready {
			continue
		}
		if err := w.store.MarkDispatchStarted(ctx, claim); err != nil {
			return attempted, err
		}
		attempted++
		status := "delivered"
		messageID, sendErr := w.gateway.Send(ctx, claim)
		if sendErr != nil {
			var limited RateLimitError
			if errors.As(sendErr, &limited) {
				if err := w.store.RetryAfter(ctx, claim, limited.Delay, w.policy.MaxSendAttempts); err != nil {
					return attempted, err
				}
				continue
			}
			if !errors.Is(sendErr, ErrDefiniteFailure) && w.policy.RetryAmbiguous {
				if err := w.store.Ambiguous(ctx, claim, time.Second, w.policy.MaxSendAttempts); err != nil {
					return attempted, err
				}
				continue
			}
			status = "uncertain"
			if errors.Is(sendErr, ErrDefiniteFailure) && !claim.WasUncertain {
				status = "failed"
			}
			messageID = 0
		}
		if err := w.store.Complete(ctx, claim, status, messageID); err != nil {
			return attempted, err
		}
	}
	return attempted, nil
}

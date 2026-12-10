package producer

import (
	"context"
	"errors"
	"fmt"
	"math"
)

// RateLimited reports an exhausted producer allowance; RetryAfterSeconds is always at least one.
type RateLimited struct{ RetryAfterSeconds int }

func (e *RateLimited) Error() string { return "producer rate limit exceeded" }

// ErrRateLimited matches any *RateLimited with errors.Is.
var ErrRateLimited = errors.New("producer rate limit exceeded")

func (e *RateLimited) Is(target error) bool { return target == ErrRateLimited }

// Limits is the admission policy of one producer. DailyQuota nil means no daily cap; a rate of 0 pauses the producer.
type Limits struct {
	RatePerMinute int  `json:"rate_per_minute"`
	Burst         int  `json:"burst"`
	DailyQuota    *int `json:"daily_quota"`
}

// ProducerLimits is a producer's effective policy and what it used today.
type ProducerLimits struct {
	ProducerID string `json:"producer_id"`
	Name       string `json:"name"`
	Limits
	Custom    bool `json:"custom"`
	UsedToday int  `json:"used_today"`
}

// Validate rejects policies outside the ranges the database also enforces.
func (l Limits) Validate() error {
	if l.RatePerMinute < 0 || l.RatePerMinute > 100000 || l.Burst < 1 || l.Burst > 100000 {
		return fmt.Errorf("%w: rate must be 0-100000 and burst 1-100000", ErrInvalid)
	}
	if l.DailyQuota != nil && (*l.DailyQuota < 1 || *l.DailyQuota > 100000000) {
		return fmt.Errorf("%w: daily quota must be 1-100000000", ErrInvalid)
	}
	return nil
}

// LimitStore persists policies and the shared counters used by every API replica.
type LimitStore interface {
	ProducerLimits(ctx context.Context, producerID string) (ProducerLimits, error)
	ListProducerLimits(ctx context.Context) ([]ProducerLimits, error)
	SetProducerLimits(ctx context.Context, producerID string, limits Limits, actor string) (ProducerLimits, error)
	Defaults(ctx context.Context) (Limits, error)
	SetDefaults(ctx context.Context, limits Limits, actor string) (Limits, error)
}

func (s *Service) Limits(ctx context.Context, producerID string) (ProducerLimits, error) {
	return s.store.ProducerLimits(ctx, producerID)
}

func (s *Service) AllLimits(ctx context.Context) ([]ProducerLimits, error) {
	return s.store.ListProducerLimits(ctx)
}

func (s *Service) SetLimits(ctx context.Context, producerID string, limits Limits) (ProducerLimits, error) {
	if err := limits.Validate(); err != nil {
		return ProducerLimits{}, err
	}
	return s.store.SetProducerLimits(ctx, producerID, limits, s.actorOf(ctx))
}

func (s *Service) LimitDefaults(ctx context.Context) (Limits, error) { return s.store.Defaults(ctx) }

func (s *Service) SetLimitDefaults(ctx context.Context, limits Limits) (Limits, error) {
	if err := limits.Validate(); err != nil {
		return Limits{}, err
	}
	return s.store.SetDefaults(ctx, limits, s.actorOf(ctx))
}

// BucketState is what the store reads, under a row lock, before one admission decision.
type BucketState struct {
	Tokens            float64
	ElapsedSeconds    float64
	UsedToday         int
	SecondsToMidnight float64
}

// Admit decides whether one new submission may be accepted. It returns the state to store and a zero
// retry value, or the unchanged state and the whole seconds the producer must wait. Only the daily
// quota and the token bucket are consulted; authentication, grants and queue capacity are checked earlier.
func Admit(limits Limits, state BucketState) (BucketState, int) {
	elapsed := math.Max(0, state.ElapsedSeconds) // a slower transaction can read a clock earlier than the last write
	tokens := math.Min(float64(limits.Burst), state.Tokens+elapsed*float64(limits.RatePerMinute)/60)
	state.Tokens = tokens
	if limits.RatePerMinute == 0 {
		return state, 60 // paused: stored tokens must not let a stopped producer keep sending
	}
	if limits.DailyQuota != nil && state.UsedToday >= *limits.DailyQuota {
		return state, atLeastOne(math.Ceil(state.SecondsToMidnight))
	}
	if tokens < 1 {
		return state, atLeastOne(math.Ceil((1 - tokens) * 60 / float64(limits.RatePerMinute)))
	}
	state.Tokens = tokens - 1
	state.UsedToday++
	return state, 0
}

func atLeastOne(seconds float64) int {
	if seconds < 1 {
		return 1
	}
	return int(seconds)
}

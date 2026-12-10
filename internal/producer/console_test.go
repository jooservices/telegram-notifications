package producer

import (
	"context"
	"crypto/sha256"
	"errors"
	"testing"
)

type consoleFake struct {
	Store
	actor    string
	issued   [32]byte
	issueErr error
	listed   string
	limits   Limits
	filter   string
}

func (f *consoleFake) IssueKey(_ context.Context, producerID string, hash [32]byte, actor string) (Key, error) {
	f.issued, f.actor = hash, actor
	return Key{ID: "key-1", ProducerID: producerID, Status: "active"}, f.issueErr
}
func (f *consoleFake) ListKeys(_ context.Context, producerID string) ([]Key, error) {
	f.listed = producerID
	return []Key{{ID: "key-1"}}, nil
}
func (f *consoleFake) RevokeKey(_ context.Context, _, keyID, actor string) (Key, error) {
	f.actor = actor
	return Key{ID: keyID, Status: "revoked"}, nil
}
func (f *consoleFake) ListProducers(context.Context) ([]ProducerSummary, error) {
	return []ProducerSummary{{Producer: Producer{Name: "speedtest"}}}, nil
}
func (f *consoleFake) ListGrants(context.Context) ([]GrantView, error) {
	return []GrantView{{ProducerName: "speedtest"}}, nil
}
func (f *consoleFake) AuditByAction(_ context.Context, _ int, action string) ([]Audit, error) {
	f.filter = action
	return []Audit{{Action: action}}, nil
}
func (f *consoleFake) ProducerLimits(_ context.Context, id string) (ProducerLimits, error) {
	return ProducerLimits{ProducerID: id, Limits: f.limits}, nil
}
func (f *consoleFake) ListProducerLimits(context.Context) ([]ProducerLimits, error) {
	return []ProducerLimits{{Name: "speedtest"}}, nil
}
func (f *consoleFake) SetProducerLimits(_ context.Context, id string, limits Limits, actor string) (ProducerLimits, error) {
	f.actor, f.limits = actor, limits
	return ProducerLimits{ProducerID: id, Limits: limits, Custom: true}, nil
}
func (f *consoleFake) Defaults(context.Context) (Limits, error) { return f.limits, nil }
func (f *consoleFake) SetDefaults(_ context.Context, limits Limits, actor string) (Limits, error) {
	f.actor, f.limits = actor, limits
	return limits, nil
}

func TestIssueKeyReturnsRawKeyOnceAndStoresOnlyItsHash(t *testing.T) {
	store := &consoleFake{}
	service := New(store, "operator-test-key", 100)
	issued, err := service.IssueKey(context.Background(), "producer-id")
	if err != nil || len(issued.APIKey) < 40 || store.issued != sha256.Sum256([]byte(issued.APIKey)) || issued.Status != "active" {
		t.Fatalf("issue: %+v %v", issued, err)
	}
	second, _ := service.IssueKey(context.Background(), "producer-id")
	if second.APIKey == issued.APIKey {
		t.Fatal("two issued keys are equal")
	}
	store.issueErr = ErrInactive
	if _, err := service.IssueKey(context.Background(), "producer-id"); !errors.Is(err, ErrInactive) {
		t.Fatalf("store error hidden: %v", err)
	}
	service.random = failedReader{}
	if _, err := service.IssueKey(context.Background(), "producer-id"); err == nil {
		t.Fatal("entropy failure ignored")
	}
}

func TestActorComesFromTheRequestContext(t *testing.T) {
	store := &consoleFake{}
	service := New(store, "operator-test-key", 100)
	if _, err := service.RevokeKey(context.Background(), "p", "k"); err != nil || store.actor[:9] != "operator:" {
		t.Fatalf("default actor %q: %v", store.actor, err)
	}
	if _, err := service.RevokeKey(WithActor(context.Background(), "user:admin"), "p", "k"); err != nil || store.actor != "user:admin" {
		t.Fatalf("context actor %q: %v", store.actor, err)
	}
	if _, err := service.RevokeKey(WithActor(context.Background(), ""), "p", "k"); err != nil || store.actor[:9] != "operator:" {
		t.Fatalf("empty context actor must fall back: %q", store.actor)
	}
}

func TestListViewsDelegateAndValidateAudit(t *testing.T) {
	store := &consoleFake{}
	service := New(store, "operator-test-key", 100)
	ctx := context.Background()
	if keys, _ := service.Keys(ctx, "p"); len(keys) != 1 || store.listed != "p" {
		t.Fatal("keys not listed")
	}
	if items, _ := service.Producers(ctx); len(items) != 1 {
		t.Fatal("producers not listed")
	}
	if items, _ := service.Grants(ctx); len(items) != 1 {
		t.Fatal("grants not listed")
	}
	if _, err := service.AuditFiltered(ctx, 0, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("limit 0: %v", err)
	}
	if _, err := service.AuditFiltered(ctx, 101, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("limit 101: %v", err)
	}
	long := make([]byte, 65)
	if _, err := service.AuditFiltered(ctx, 10, string(long)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("long action: %v", err)
	}
	if items, err := service.AuditFiltered(ctx, 10, "issued"); err != nil || len(items) != 1 || store.filter != "issued" {
		t.Fatalf("filtered audit: %v %v", items, err)
	}
}

func TestLimitsAreValidatedBeforeStoring(t *testing.T) {
	store := &consoleFake{}
	service := New(store, "operator-test-key", 100)
	ctx := WithActor(context.Background(), "user:admin")
	quota := 5
	zero, huge := 0, 100000001
	for _, bad := range []Limits{{RatePerMinute: -1, Burst: 1}, {RatePerMinute: 100001, Burst: 1}, {RatePerMinute: 1, Burst: 0}, {RatePerMinute: 1, Burst: 100001}, {RatePerMinute: 1, Burst: 1, DailyQuota: &zero}, {RatePerMinute: 1, Burst: 1, DailyQuota: &huge}} {
		if _, err := service.SetLimits(ctx, "p", bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid limits accepted: %+v", bad)
		}
		if _, err := service.SetLimitDefaults(ctx, bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid defaults accepted: %+v", bad)
		}
	}
	good := Limits{RatePerMinute: 0, Burst: 1, DailyQuota: &quota}
	if got, err := service.SetLimits(ctx, "p", good); err != nil || !got.Custom || store.actor != "user:admin" {
		t.Fatalf("set limits: %+v %v", got, err)
	}
	if got, err := service.SetLimitDefaults(ctx, good); err != nil || got.Burst != 1 {
		t.Fatalf("set defaults: %+v %v", got, err)
	}
	if got, _ := service.Limits(ctx, "p"); got.ProducerID != "p" {
		t.Fatal("limits not read")
	}
	if got, _ := service.AllLimits(ctx); len(got) != 1 {
		t.Fatal("limits not listed")
	}
	if got, _ := service.LimitDefaults(ctx); got.Burst != 1 {
		t.Fatal("defaults not read")
	}
}

func TestAdmitTokenBucketAndQuota(t *testing.T) {
	quota := 2
	cases := []struct {
		name   string
		limits Limits
		state  BucketState
		retry  int
		tokens float64
		used   int
	}{
		{"spends one token", Limits{RatePerMinute: 60, Burst: 5}, BucketState{Tokens: 3}, 0, 2, 1},
		{"refills with elapsed time but never above burst", Limits{RatePerMinute: 60, Burst: 5}, BucketState{Tokens: 4.5, ElapsedSeconds: 600}, 0, 4, 1},
		{"empty bucket waits for one token", Limits{RatePerMinute: 60, Burst: 5}, BucketState{Tokens: 0.5}, 1, 0.5, 0},
		{"slow rate rounds the wait up", Limits{RatePerMinute: 6, Burst: 1}, BucketState{Tokens: 0}, 10, 0, 0},
		{"paused producer waits a minute", Limits{RatePerMinute: 0, Burst: 1}, BucketState{Tokens: 0}, 60, 0, 0},
		{"paused producer is refused even with stored tokens", Limits{RatePerMinute: 0, Burst: 3}, BucketState{Tokens: 3}, 60, 3, 0},
		{"paused producer is refused before the daily quota is read", Limits{RatePerMinute: 0, Burst: 3, DailyQuota: &quota}, BucketState{Tokens: 3, UsedToday: 9, SecondsToMidnight: 5}, 60, 3, 9},
		{"quota exhausted waits until midnight", Limits{RatePerMinute: 6000, Burst: 100, DailyQuota: &quota}, BucketState{Tokens: 50, UsedToday: 2, SecondsToMidnight: 90.2}, 91, 50, 2},
		{"quota wait is at least a second", Limits{RatePerMinute: 6000, Burst: 100, DailyQuota: &quota}, BucketState{Tokens: 50, UsedToday: 2, SecondsToMidnight: 0}, 1, 50, 2},
		{"a clock that went backwards refills nothing", Limits{RatePerMinute: 60, Burst: 5}, BucketState{Tokens: 2, ElapsedSeconds: -30}, 0, 1, 1},
		{"under quota is admitted", Limits{RatePerMinute: 6000, Burst: 100, DailyQuota: &quota}, BucketState{Tokens: 50, UsedToday: 1}, 0, 49, 2},
	}
	for _, c := range cases {
		next, retry := Admit(c.limits, c.state)
		if retry != c.retry || next.Tokens != c.tokens || next.UsedToday != c.used {
			t.Errorf("%s: retry=%d tokens=%v used=%d", c.name, retry, next.Tokens, next.UsedToday)
		}
	}
	if err := (&RateLimited{RetryAfterSeconds: 3}); !errors.Is(err, ErrRateLimited) || err.Error() == "" {
		t.Fatal("RateLimited must match ErrRateLimited")
	}
}

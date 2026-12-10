package registry

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type fakeStore struct {
	Store
	secret      BotSecret
	createCount int
	activeError error
	beginError  error
	getError    error
}

func (s *fakeStore) CreateBot(_ context.Context, identity BotIdentity, _ []byte) (Bot, error) {
	s.createCount++
	return Bot{ID: "bot-id", TelegramID: identity.TelegramID, Status: "active"}, nil
}

func (s *fakeStore) ActiveBot(_ context.Context, _ string) (BotSecret, error) {
	return s.secret, s.activeError
}
func (s *fakeStore) CreateDestination(_ context.Context, _ string, _ int64, chat ChatIdentity) (Destination, error) {
	return Destination{ID: "destination-id", ChatID: chat.ChatID}, nil
}
func (s *fakeStore) BeginRotation(_ context.Context, _ string) (int64, error) {
	return 2, s.beginError
}
func (s *fakeStore) ActivateRotation(_ context.Context, _ string, _ int64, identity BotIdentity, _ []byte) (Bot, error) {
	return Bot{ID: "bot-id", TelegramID: identity.TelegramID, Status: "active"}, nil
}
func (s *fakeStore) BeginDestinationValidation(_ context.Context, _ string) (Destination, error) {
	return Destination{ID: "destination-id", BotID: "bot-id", ChatID: "-100123"}, s.getError
}
func (s *fakeStore) ActivateDestination(_ context.Context, _ string, _, _ int64, chat ChatIdentity) (Destination, error) {
	return Destination{ID: "destination-id", ChatID: chat.ChatID, Status: "active"}, nil
}

type faultBox struct{ err error }

func (b faultBox) Seal(string) ([]byte, error) { return nil, b.err }
func (b faultBox) Open([]byte) (string, error) { return "", b.err }

type fakeTelegram struct{ validationError error }

func (f fakeTelegram) ValidateBot(_ context.Context, _ string) (BotIdentity, error) {
	return BotIdentity{TelegramID: 123, Username: "notifier"}, f.validationError
}
func (f fakeTelegram) ValidateDestination(_ context.Context, _, _ string, _ int64) (ChatIdentity, error) {
	return ChatIdentity{ChatID: "-100123", Type: "channel"}, f.validationError
}

func TestRegistryRejectsInvalidInputsWithoutStoringTokens(t *testing.T) {
	box := NewAESBox(testKey())
	store := &fakeStore{}
	service := New(store, fakeTelegram{}, box)
	for _, token := range []string{"", string(make([]byte, 257))} {
		if _, err := service.RegisterBot(context.Background(), token); !errors.Is(err, ErrInvalidBot) {
			t.Fatalf("invalid token accepted: %v", err)
		}
	}
	if store.createCount != 0 {
		t.Fatal("invalid credential was stored")
	}
	if _, err := service.RegisterDestination(context.Background(), "bot-id", "bad chat", ""); !errors.Is(err, ErrInvalidDestination) {
		t.Fatalf("invalid chat accepted: %v", err)
	}
	if _, err := service.RegisterBot(context.Background(), "valid-token"); err != nil || store.createCount != 1 {
		t.Fatalf("valid bot not stored: %v", err)
	}
}

func TestRegistryKeepsValidationErrorsSafe(t *testing.T) {
	box := NewAESBox(testKey())
	store := &fakeStore{}
	service := New(store, fakeTelegram{validationError: errors.New("secret-token rejected")}, box)
	if _, err := service.RegisterBot(context.Background(), "secret-token"); !errors.Is(err, ErrInvalidBot) || store.createCount != 0 {
		t.Fatalf("unsafe invalid token handling: %v", err)
	}
	if _, err := service.RotateBot(context.Background(), "bot-id", "secret-token"); !errors.Is(err, ErrInvalidBot) {
		t.Fatalf("unsafe rotation error: %v", err)
	}
	store.secret = BotSecret{Bot: Bot{Status: "active", TelegramID: 123, Version: 1}}
	store.secret.Ciphertext, _ = box.Seal("secret-token")
	if _, err := service.RegisterDestination(context.Background(), "bot-id", "-100123", ""); !errors.Is(err, ErrInvalidDestination) {
		t.Fatalf("unsafe destination error: %v", err)
	}
	unavailable := New(store, fakeTelegram{validationError: ErrValidationUnavailable}, box)
	if _, err := unavailable.RegisterBot(context.Background(), "secret-token"); !errors.Is(err, ErrValidationUnavailable) {
		t.Fatalf("temporary outage misclassified: %v", err)
	}
	if _, err := unavailable.RotateBot(context.Background(), "bot-id", "secret-token"); !errors.Is(err, ErrValidationUnavailable) {
		t.Fatalf("rotation outage misclassified: %v", err)
	}
	if _, err := unavailable.RegisterDestination(context.Background(), "bot-id", "-100123", ""); !errors.Is(err, ErrValidationUnavailable) {
		t.Fatalf("destination outage misclassified: %v", err)
	}
}

func TestRegistryStopsOnStorageAndEncryptionFailures(t *testing.T) {
	ctx := context.Background()
	box := NewAESBox(testKey())
	store := &fakeStore{}
	failure := errors.New("credential storage unavailable")
	if _, err := New(store, fakeTelegram{}, faultBox{failure}).RegisterBot(ctx, "valid-token"); !errors.Is(err, failure) {
		t.Fatalf("sealing failure lost: %v", err)
	}
	if _, err := New(store, fakeTelegram{}, box).RotateBot(ctx, "bot-id", ""); !errors.Is(err, ErrInvalidBot) {
		t.Fatalf("empty rotation accepted: %v", err)
	}
	store.beginError = ErrNotFound
	if _, err := New(store, fakeTelegram{}, box).RotateBot(ctx, "bot-id", "valid-token"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing rotation target accepted: %v", err)
	}
	store.beginError = nil
	if _, err := New(store, fakeTelegram{}, faultBox{failure}).RotateBot(ctx, "bot-id", "valid-token"); !errors.Is(err, failure) {
		t.Fatalf("rotation sealing failure lost: %v", err)
	}
	store.activeError = ErrInactive
	if _, err := New(store, fakeTelegram{}, box).RegisterDestination(ctx, "bot-id", "-100123", ""); !errors.Is(err, ErrInactive) {
		t.Fatalf("inactive bot accepted: %v", err)
	}
	store.activeError = nil
	store.secret = BotSecret{Bot: Bot{ID: "bot-id", TelegramID: 123, Version: 1}, Ciphertext: []byte("invalid")}
	if _, err := New(store, fakeTelegram{}, box).RegisterDestination(ctx, "bot-id", "-100123", ""); err == nil {
		t.Fatal("invalid stored credential accepted")
	}
	store.getError = ErrNotFound
	if _, err := New(store, fakeTelegram{}, box).RevalidateDestination(ctx, "destination-id"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing destination accepted: %v", err)
	}
	store.getError = nil
	store.activeError = ErrInactive
	if _, err := New(store, fakeTelegram{}, box).RevalidateDestination(ctx, "destination-id"); !errors.Is(err, ErrInactive) {
		t.Fatalf("revalidation used inactive bot: %v", err)
	}
	store.activeError = nil
	if _, err := New(store, fakeTelegram{}, box).RevalidateDestination(ctx, "destination-id"); err == nil {
		t.Fatal("revalidation accepted corrupt stored credential")
	}
	store.secret.Ciphertext, _ = box.Seal("valid-token")
	for _, tc := range []struct {
		telegramError error
		want          error
	}{
		{errors.New("secret remote detail"), ErrInvalidDestination},
		{ErrValidationUnavailable, ErrValidationUnavailable},
	} {
		_, err := New(store, fakeTelegram{tc.telegramError}, box).RevalidateDestination(ctx, "destination-id")
		if !errors.Is(err, tc.want) {
			t.Fatalf("revalidation failure misclassified: %v", err)
		}
	}
	if destination, err := New(store, fakeTelegram{}, box).RevalidateDestination(ctx, "destination-id"); err != nil || destination.Status != "active" {
		t.Fatalf("valid destination not reactivated: %+v %v", destination, err)
	}
}

func TestDestinationNamesAreValidated(t *testing.T) {
	store := &fakeStore{secret: BotSecret{Bot: Bot{ID: "bot-id", Version: 1}}}
	box := faultBox{}
	service := New(store, fakeTelegram{}, box)
	for _, bad := range []string{strings.Repeat("x", 65), "line\nbreak", "tab\there"} {
		if _, err := service.RegisterDestination(context.Background(), "bot-id", "-100123", bad); !errors.Is(err, ErrInvalidDestination) {
			t.Fatalf("name %q accepted: %v", bad, err)
		}
	}
	if !validName("") || !validName("ops alerts ✓") || !validName(strings.Repeat("é", 64)) {
		t.Fatal("valid names were refused")
	}
}

func TestRegistryShowsACuratedReasonButNothingElse(t *testing.T) {
	box := NewAESBox(testKey())
	store := &fakeStore{}
	store.secret = BotSecret{Bot: Bot{Status: "active", TelegramID: 123, Version: 1}}
	store.secret.Ciphertext, _ = box.Seal("secret-token")
	for name, tc := range map[string]struct {
		kind   error
		call   func(*Service) error
		reason string
	}{
		"register bot": {ErrInvalidBot, func(s *Service) error { _, err := s.RegisterBot(context.Background(), "t"); return err }, "token is revoked"},
		"rotate bot":   {ErrInvalidBot, func(s *Service) error { _, err := s.RotateBot(context.Background(), "bot-id", "t"); return err }, "token is revoked"},
		"register chat": {ErrInvalidDestination, func(s *Service) error {
			_, err := s.RegisterDestination(context.Background(), "bot-id", "-100123", "")
			return err
		}, "bot cannot post"},
		"revalidate chat": {ErrInvalidDestination, func(s *Service) error {
			_, err := s.RevalidateDestination(context.Background(), "destination-id")
			return err
		}, "bot cannot post"},
	} {
		curated := New(store, fakeTelegram{validationError: &Rejection{Kind: tc.kind, Reason: tc.reason}}, box)
		if err := tc.call(curated); !errors.Is(err, tc.kind) || !strings.Contains(err.Error(), tc.reason) {
			t.Errorf("%s: the curated reason was lost: %v", name, err)
		}
		hidden := New(store, fakeTelegram{validationError: errors.New("secret-token rejected")}, box)
		if err := tc.call(hidden); !errors.Is(err, tc.kind) || strings.Contains(err.Error(), "secret-token") {
			t.Errorf("%s: an uncurated error must stay hidden: %v", name, err)
		}
	}
}

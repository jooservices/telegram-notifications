package registry

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	ErrInvalidBot            = errors.New("invalid bot credential")
	ErrInvalidDestination    = errors.New("invalid destination")
	ErrNotFound              = errors.New("registered identity not found")
	ErrInactive              = errors.New("registered identity is inactive")
	ErrChanged               = errors.New("registered identity changed during validation")
	ErrDuplicate             = errors.New("identity is already registered")
	ErrValidationUnavailable = errors.New("Telegram validation is unavailable")
)

var chatIDPattern = regexp.MustCompile(`^(?:-?[0-9]{1,20}|@[A-Za-z][A-Za-z0-9_]{4,31})$`)

// Bot and Destination are safe operator-facing records. They never contain credentials.
type Bot struct {
	ID         string `json:"id"`
	TelegramID int64  `json:"telegram_id"`
	Username   string `json:"username"`
	Status     string `json:"status"`
	Version    int64  `json:"version"`
}

type Destination struct {
	ID      string `json:"id"`
	BotID   string `json:"bot_id"`
	ChatID  string `json:"chat_id"`
	Type    string `json:"type"`
	Status  string `json:"status"`
	Version int64  `json:"version"`
	Name    string `json:"name,omitempty"`
	// BotUsername is filled by list reads only.
	BotUsername string `json:"bot_username,omitempty"`
}

type BotIdentity struct {
	TelegramID int64
	Username   string
}

type ChatIdentity struct {
	ChatID string
	Type   string
	// Name is the optional operator-facing label stored when the destination is created.
	Name string
}

// Rejection is a curated, secret-free reason why Telegram refused a bot or a chat. It matches its Kind with
// errors.Is, and it is the only validation error text that reaches the operator: any other validation error is
// reduced to the generic sentinel.
type Rejection struct {
	Kind   error
	Reason string
}

func (r *Rejection) Error() string { return r.Kind.Error() + ": " + r.Reason }
func (r *Rejection) Unwrap() error { return r.Kind }

// rejected returns the Rejection inside err, or the bare sentinel when the failure carries no curated reason.
func rejected(sentinel, err error) error {
	var reason *Rejection
	if errors.As(err, &reason) {
		return reason
	}
	return sentinel
}

type BotSecret struct {
	Bot
	Ciphertext []byte
}

// Telegram owns only the external validation contract used by the registry.
type Telegram interface {
	ValidateBot(context.Context, string) (BotIdentity, error)
	ValidateDestination(context.Context, string, string, int64) (ChatIdentity, error)
}

type SecretBox interface {
	Seal(string) ([]byte, error)
	Open([]byte) (string, error)
}

// Store performs version-checked state changes so late validation cannot reactivate stale credentials.
type Store interface {
	CreateBot(context.Context, BotIdentity, []byte) (Bot, error)
	GetBot(context.Context, string) (Bot, error)
	ActiveBot(context.Context, string) (BotSecret, error)
	BeginRotation(context.Context, string) (int64, error)
	ActivateRotation(context.Context, string, int64, BotIdentity, []byte) (Bot, error)
	DisableBot(context.Context, string) (Bot, error)
	CreateDestination(context.Context, string, int64, ChatIdentity) (Destination, error)
	BeginDestinationValidation(context.Context, string) (Destination, error)
	ActivateDestination(context.Context, string, int64, int64, ChatIdentity) (Destination, error)
	GetDestination(context.Context, string) (Destination, error)
	DisableDestination(context.Context, string) (Destination, error)
	ListBots(context.Context) ([]Bot, error)
	ListDestinations(context.Context) ([]Destination, error)
}

type Service struct {
	store    Store
	telegram Telegram
	box      SecretBox
}

func New(store Store, telegram Telegram, box SecretBox) *Service {
	return &Service{store: store, telegram: telegram, box: box}
}

func (s *Service) RegisterBot(ctx context.Context, token string) (Bot, error) {
	if token == "" || len(token) > 256 {
		return Bot{}, ErrInvalidBot
	}
	identity, err := s.telegram.ValidateBot(ctx, token)
	if err != nil {
		if errors.Is(err, ErrValidationUnavailable) {
			return Bot{}, err
		}
		return Bot{}, rejected(ErrInvalidBot, err)
	}
	sealed, err := s.box.Seal(token)
	if err != nil {
		return Bot{}, err
	}
	return s.store.CreateBot(ctx, identity, sealed)
}

func (s *Service) Bot(ctx context.Context, id string) (Bot, error) {
	return s.store.GetBot(ctx, id)
}

func (s *Service) DisableBot(ctx context.Context, id string) (Bot, error) {
	return s.store.DisableBot(ctx, id)
}

func (s *Service) RotateBot(ctx context.Context, id, token string) (Bot, error) {
	if token == "" || len(token) > 256 {
		return Bot{}, ErrInvalidBot
	}
	version, err := s.store.BeginRotation(ctx, id)
	if err != nil {
		return Bot{}, err
	}
	identity, err := s.telegram.ValidateBot(ctx, token)
	if err != nil {
		if errors.Is(err, ErrValidationUnavailable) {
			return Bot{}, err
		}
		return Bot{}, rejected(ErrInvalidBot, err)
	}
	sealed, err := s.box.Seal(token)
	if err != nil {
		return Bot{}, err
	}
	return s.store.ActivateRotation(ctx, id, version, identity, sealed)
}

func (s *Service) RegisterDestination(ctx context.Context, botID, chatID, name string) (Destination, error) {
	name = strings.TrimSpace(name)
	if !chatIDPattern.MatchString(chatID) || !validName(name) {
		return Destination{}, ErrInvalidDestination
	}
	bot, err := s.store.ActiveBot(ctx, botID)
	if err != nil {
		return Destination{}, err
	}
	token, err := s.box.Open(bot.Ciphertext)
	if err != nil {
		return Destination{}, err
	}
	chat, err := s.telegram.ValidateDestination(ctx, token, chatID, bot.TelegramID)
	if err != nil {
		if errors.Is(err, ErrValidationUnavailable) {
			return Destination{}, err
		}
		return Destination{}, rejected(ErrInvalidDestination, err)
	}
	chat.Name = name
	return s.store.CreateDestination(ctx, botID, bot.Version, chat)
}

// validName accepts an empty name or 1-64 printable characters.
func validName(name string) bool {
	if utf8.RuneCountInString(name) > 64 {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func (s *Service) Bots(ctx context.Context) ([]Bot, error) { return s.store.ListBots(ctx) }

func (s *Service) Destinations(ctx context.Context) ([]Destination, error) {
	return s.store.ListDestinations(ctx)
}

func (s *Service) Destination(ctx context.Context, id string) (Destination, error) {
	return s.store.GetDestination(ctx, id)
}

func (s *Service) DisableDestination(ctx context.Context, id string) (Destination, error) {
	return s.store.DisableDestination(ctx, id)
}

func (s *Service) RevalidateDestination(ctx context.Context, id string) (Destination, error) {
	destination, err := s.store.BeginDestinationValidation(ctx, id)
	if err != nil {
		return Destination{}, err
	}
	bot, err := s.store.ActiveBot(ctx, destination.BotID)
	if err != nil {
		return Destination{}, err
	}
	token, err := s.box.Open(bot.Ciphertext)
	if err != nil {
		return Destination{}, err
	}
	chat, err := s.telegram.ValidateDestination(ctx, token, destination.ChatID, bot.TelegramID)
	if err != nil {
		if errors.Is(err, ErrValidationUnavailable) {
			return Destination{}, err
		}
		return Destination{}, rejected(ErrInvalidDestination, err)
	}
	return s.store.ActivateDestination(ctx, id, destination.Version, bot.Version, chat)
}

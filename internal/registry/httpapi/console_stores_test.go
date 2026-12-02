package httpapi

import (
	"context"
	"time"

	"github.com/jooservices/telegram-notifications/internal/console"
)

// unauthenticatedStore knows no session, so every cookie is forged.
type unauthenticatedStore struct{ console.Store }

func (unauthenticatedStore) SessionUser(context.Context, [32]byte, time.Duration) (console.User, error) {
	return console.User{}, console.ErrNotFound
}

// sessionStore accepts any session as the user "admin".
type sessionStore struct {
	console.Store
	deleteErr error
}

func (*sessionStore) SessionUser(context.Context, [32]byte, time.Duration) (console.User, error) {
	return console.User{ID: "id", Username: "admin"}, nil
}
func (s *sessionStore) DeleteSession(context.Context, [32]byte) error { return s.deleteErr }

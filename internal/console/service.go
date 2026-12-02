package console

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	ErrInvalidCredentials = errors.New("invalid username or password")
	ErrUnauthenticated    = errors.New("sign-in required")
	ErrWeakPassword       = errors.New("password must be 12 to 256 characters")
	ErrInvalidUsername    = errors.New("username must be 3-64 lowercase letters, digits, dot, dash or underscore")
	ErrNotFound           = errors.New("user not found")
	ErrDuplicate          = errors.New("user already exists")
)

// LockedError means too many failed attempts; the account refuses every password until the wait ends.
type LockedError struct{ RetryAfterSeconds int }

func (e *LockedError) Error() string { return "account temporarily locked" }

const (
	// SessionTTL is the sliding lifetime of a session: every use extends it.
	SessionTTL = 12 * time.Hour
	// MaxFailures and LockSeconds define the lock; the store applies them in one atomic statement.
	MaxFailures = 5
	LockSeconds = 60
)

var usernamePattern = regexp.MustCompile(`^[a-z][a-z0-9_.-]{2,63}$`)

// User is the signed-in operator; it never carries a password hash.
type User struct {
	ID       string `json:"-"`
	Username string `json:"username"`
}

// Account is the stored credential record used only during sign-in and password change.
type Account struct {
	User
	PasswordHash string
	// LockedFor is the remaining lock in whole seconds, zero when the account is open.
	LockedFor int
}

// Store persists accounts and sessions. Time decisions (lock end, expiry) are made by the database clock.
type Store interface {
	AccountByName(ctx context.Context, username string) (Account, error)
	CountUsers(ctx context.Context) (int, error)
	CreateUser(ctx context.Context, username, passwordHash string) (User, error)
	RecordFailure(ctx context.Context, userID string) error
	ClearFailures(ctx context.Context, userID string) error
	CreateSession(ctx context.Context, userID string, tokenHash [32]byte, ttl time.Duration) error
	SessionUser(ctx context.Context, tokenHash [32]byte, ttl time.Duration) (User, error)
	DeleteSession(ctx context.Context, tokenHash [32]byte) error
	SetPassword(ctx context.Context, userID, passwordHash string, keep [32]byte) error
}

// Service owns sign-in, sessions and password rules.
type Service struct {
	store      Store
	random     io.Reader
	iterations int
	dummyHash  string
}

// New builds a Service; iterations is DefaultIterations in production and small only in tests.
func New(store Store, iterations int) *Service {
	dummy, _ := hashPassword(rand.Reader, "unused-password-for-timing", iterations)
	return &Service{store: store, random: rand.Reader, iterations: iterations, dummyHash: dummy}
}

func hashToken(token string) [32]byte { return sha256.Sum256([]byte(token)) }

// Login checks the password and starts a session. The same error is returned for an unknown user and a wrong password.
func (s *Service) Login(ctx context.Context, username, password string) (string, User, error) {
	username = strings.ToLower(strings.TrimSpace(username))
	account, err := s.store.AccountByName(ctx, username)
	if errors.Is(err, ErrNotFound) {
		verifyPassword(s.dummyHash, password) // keep timing similar to a real check
		return "", User{}, ErrInvalidCredentials
	}
	if err != nil {
		return "", User{}, err
	}
	if account.LockedFor > 0 {
		return "", User{}, &LockedError{RetryAfterSeconds: account.LockedFor}
	}
	if !verifyPassword(account.PasswordHash, password) {
		if err := s.store.RecordFailure(ctx, account.ID); err != nil {
			return "", User{}, err
		}
		return "", User{}, ErrInvalidCredentials
	}
	if err := s.store.ClearFailures(ctx, account.ID); err != nil {
		return "", User{}, err
	}
	raw := make([]byte, 32)
	if _, err := io.ReadFull(s.random, raw); err != nil {
		return "", User{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	if err := s.store.CreateSession(ctx, account.ID, hashToken(token), SessionTTL); err != nil {
		return "", User{}, err
	}
	return token, account.User, nil
}

// Authenticate resolves a session token and extends its life.
func (s *Service) Authenticate(ctx context.Context, token string) (User, error) {
	if token == "" {
		return User{}, ErrUnauthenticated
	}
	user, err := s.store.SessionUser(ctx, hashToken(token), SessionTTL)
	if errors.Is(err, ErrNotFound) {
		return User{}, ErrUnauthenticated
	}
	return user, err
}

func (s *Service) Logout(ctx context.Context, token string) error {
	return s.store.DeleteSession(ctx, hashToken(token))
}

// ChangePassword verifies the current password, stores the new one and ends every other session of the user.
func (s *Service) ChangePassword(ctx context.Context, user User, token, current, next string) error {
	if n := utf8.RuneCountInString(next); n < 12 || n > 256 {
		return ErrWeakPassword
	}
	account, err := s.store.AccountByName(ctx, user.Username)
	if err != nil {
		return err
	}
	if !verifyPassword(account.PasswordHash, current) {
		return ErrInvalidCredentials
	}
	hash, err := hashPassword(s.random, next, s.iterations)
	if err != nil {
		return err
	}
	return s.store.SetPassword(ctx, user.ID, hash, hashToken(token))
}

// EnsureInitialUser creates the first account when none exists; it reports whether it created one.
func (s *Service) EnsureInitialUser(ctx context.Context, username, password string) (bool, error) {
	count, err := s.store.CountUsers(ctx)
	if err != nil || count > 0 {
		return false, err
	}
	username = strings.ToLower(strings.TrimSpace(username))
	if !usernamePattern.MatchString(username) {
		return false, ErrInvalidUsername
	}
	if n := utf8.RuneCountInString(password); n < 12 || n > 256 {
		return false, ErrWeakPassword
	}
	hash, err := hashPassword(s.random, password, s.iterations)
	if err != nil {
		return false, err
	}
	if _, err := s.store.CreateUser(ctx, username, hash); err != nil {
		if errors.Is(err, ErrDuplicate) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

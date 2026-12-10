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
)

// LockedError means too many failed attempts; the account refuses every password until the wait ends.
type LockedError struct{ RetryAfterSeconds int }

func (e *LockedError) Error() string { return "account temporarily locked" }

const (
	// SessionTTL is the sliding lifetime of a session: every use extends it.
	SessionTTL = 12 * time.Hour
	// MaxFailures failures of one username inside LockSeconds lock that username; GlobalFailures inside the same
	// window lock every sign-in, so changing the username cannot dodge the limit or burn unbounded CPU.
	MaxFailures    = 5
	GlobalFailures = 200
	LockSeconds    = 60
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
}

// Store persists accounts and sessions. Time decisions (lock end, expiry) are made by the database clock.
type Store interface {
	AccountByName(ctx context.Context, username string) (Account, error)
	HasUsers(ctx context.Context) (bool, error)
	// CreateFirstUser inserts the account only while the table is empty, serialised across replicas.
	CreateFirstUser(ctx context.Context, username, passwordHash string) (created bool, err error)
	// Throttle returns the whole seconds a sign-in for username must wait, or zero.
	Throttle(ctx context.Context, username string) (int, error)
	RecordFailure(ctx context.Context, username string) error
	ClearFailures(ctx context.Context, username string) error
	// CreateSession stores the session only while the user's password hash is still passwordHash, else ErrNotFound.
	CreateSession(ctx context.Context, userID, passwordHash string, tokenHash [32]byte, ttl time.Duration) error
	SessionUser(ctx context.Context, tokenHash [32]byte, ttl time.Duration) (User, error)
	DeleteSession(ctx context.Context, tokenHash [32]byte) error
	// SetPassword replaces oldHash by newHash and ends the other sessions; ErrNotFound when oldHash is no longer current.
	SetPassword(ctx context.Context, userID, oldHash, newHash string, keep [32]byte) error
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
	username = normalizeUsername(username)
	wait, err := s.store.Throttle(ctx, username)
	if err != nil {
		return "", User{}, err
	}
	if wait > 0 {
		return "", User{}, &LockedError{RetryAfterSeconds: wait}
	}
	account, err := s.store.AccountByName(ctx, username)
	if errors.Is(err, ErrNotFound) {
		verifyPassword(s.dummyHash, password) // keep timing similar to a real check
		return "", User{}, s.failed(ctx, username)
	}
	if err != nil {
		return "", User{}, err
	}
	if !verifyPassword(account.PasswordHash, password) {
		return "", User{}, s.failed(ctx, username)
	}
	if err := s.store.ClearFailures(ctx, username); err != nil {
		return "", User{}, err
	}
	raw := make([]byte, 32)
	if _, err := io.ReadFull(s.random, raw); err != nil {
		return "", User{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	if err := s.store.CreateSession(ctx, account.ID, account.PasswordHash, hashToken(token), SessionTTL); err != nil {
		if errors.Is(err, ErrNotFound) { // the password changed while this sign-in was in flight
			return "", User{}, ErrInvalidCredentials
		}
		return "", User{}, err
	}
	return token, account.User, nil
}

// failed counts one failure for username and returns the error every bad sign-in gets.
func (s *Service) failed(ctx context.Context, username string) error {
	if err := s.store.RecordFailure(ctx, username); err != nil {
		return err
	}
	return ErrInvalidCredentials
}

// normalizeUsername lower-cases, drops what PostgreSQL text cannot hold (invalid UTF-8, NUL) and cuts at 64
// characters, never inside one, so the throttle key is always storable.
func normalizeUsername(username string) string {
	username = strings.ToLower(strings.TrimSpace(strings.ReplaceAll(strings.ToValidUTF8(username, ""), "\x00", "")))
	if runes := []rune(username); len(runes) > 64 {
		return string(runes[:64])
	}
	return username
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
	if err := s.store.SetPassword(ctx, user.ID, account.PasswordHash, hash, hashToken(token)); err != nil {
		if errors.Is(err, ErrNotFound) { // another change replaced the password this one was checked against
			return ErrInvalidCredentials
		}
		return err
	}
	return nil
}

// EnsureInitialUser creates the first account when none exists; it reports whether it created one. Inputs are only
// checked while the table is empty, so a stale bootstrap variable never stops a service that already has users.
func (s *Service) EnsureInitialUser(ctx context.Context, username, password string) (bool, error) {
	has, err := s.store.HasUsers(ctx)
	if err != nil || has {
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
	return s.store.CreateFirstUser(ctx, username, hash)
}

package console

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

type fakeStore struct {
	accounts   map[string]Account
	users      int
	sessions   map[[32]byte]User
	failures   int
	cleared    bool
	passwords  map[string]string
	keptHash   [32]byte
	createErr  error
	countErr   error
	lookupErr  error
	failureErr error
	clearErr   error
	sessionErr error
	setErr     error
}

func newFake() *fakeStore {
	return &fakeStore{accounts: map[string]Account{}, sessions: map[[32]byte]User{}, passwords: map[string]string{}}
}

func (f *fakeStore) AccountByName(_ context.Context, username string) (Account, error) {
	if f.lookupErr != nil {
		return Account{}, f.lookupErr
	}
	account, ok := f.accounts[username]
	if !ok {
		return Account{}, ErrNotFound
	}
	return account, nil
}
func (f *fakeStore) CountUsers(context.Context) (int, error) { return f.users, f.countErr }
func (f *fakeStore) CreateUser(_ context.Context, username, hash string) (User, error) {
	if f.createErr != nil {
		return User{}, f.createErr
	}
	f.users++
	f.accounts[username] = Account{User: User{ID: "id-" + username, Username: username}, PasswordHash: hash}
	return User{ID: "id-" + username, Username: username}, nil
}
func (f *fakeStore) RecordFailure(context.Context, string) error { f.failures++; return f.failureErr }
func (f *fakeStore) ClearFailures(context.Context, string) error { f.cleared = true; return f.clearErr }
func (f *fakeStore) CreateSession(_ context.Context, userID string, hash [32]byte, _ time.Duration) error {
	f.sessions[hash] = User{ID: userID, Username: strings.TrimPrefix(userID, "id-")}
	return f.sessionErr
}
func (f *fakeStore) SessionUser(_ context.Context, hash [32]byte, _ time.Duration) (User, error) {
	user, ok := f.sessions[hash]
	if !ok {
		return User{}, ErrNotFound
	}
	return user, nil
}
func (f *fakeStore) DeleteSession(_ context.Context, hash [32]byte) error {
	delete(f.sessions, hash)
	return nil
}
func (f *fakeStore) SetPassword(_ context.Context, userID, hash string, keep [32]byte) error {
	f.passwords[userID] = hash
	f.keptHash = keep
	return f.setErr
}

func failedOrReal() io.Reader { return rand.Reader }

type failedReader struct{}

func (failedReader) Read([]byte) (int, error) { return 0, errors.New("entropy unavailable") }

func seeded(t *testing.T) (*Service, *fakeStore) {
	t.Helper()
	store := newFake()
	service := New(store, 10)
	if created, err := service.EnsureInitialUser(context.Background(), "Admin", "a long enough password"); err != nil || !created {
		t.Fatalf("seed: %v %v", created, err)
	}
	return service, store
}

func TestPasswordHashesAreSaltedAndVerify(t *testing.T) {
	first, err := hashPassword(failedOrReal(), "secret value", 10)
	if err != nil {
		t.Fatal(err)
	}
	second, _ := hashPassword(failedOrReal(), "secret value", 10)
	if first == second || strings.Contains(first, "secret value") || !strings.HasPrefix(first, "pbkdf2-sha256$10$") {
		t.Fatalf("hash is not salted or leaks the password: %q", first)
	}
	if !verifyPassword(first, "secret value") || verifyPassword(first, "other") {
		t.Fatal("verification wrong")
	}
	for _, bad := range []string{"", "plain", "pbkdf2-sha256$x$AA$AA", "pbkdf2-sha256$0$AA$AA", "pbkdf2-sha256$10$!!$AA", "pbkdf2-sha256$10$AA$!!", "other$10$AA$AA", "pbkdf2-sha256$10$AA$"} {
		if verifyPassword(bad, "secret value") {
			t.Fatalf("malformed hash %q verified", bad)
		}
	}
	if _, err := hashPassword(failedReader{}, "x", 10); err == nil {
		t.Fatal("entropy failure ignored")
	}
	if _, err := hashPassword(failedOrReal(), "x", 0); err == nil {
		t.Fatal("zero iterations accepted")
	}
	original := deriveKey
	deriveKey = func(string, []byte, int, int) ([]byte, error) { return nil, errors.New("refused") }
	defer func() { deriveKey = original }()
	if _, err := hashPassword(failedOrReal(), "x", 10); err == nil {
		t.Fatal("derivation failure ignored")
	}
	if verifyPassword(first, "secret value") {
		t.Fatal("verified despite a derivation failure")
	}
}

func TestLoginOutcomes(t *testing.T) {
	service, store := seeded(t)
	ctx := context.Background()
	if _, _, err := service.Login(ctx, "nobody", "x"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("unknown user: %v", err)
	}
	if _, _, err := service.Login(ctx, "admin", "wrong"); !errors.Is(err, ErrInvalidCredentials) || store.failures != 1 {
		t.Fatalf("wrong password: %v failures=%d", err, store.failures)
	}
	token, user, err := service.Login(ctx, " ADMIN ", "a long enough password")
	if err != nil || user.Username != "admin" || len(token) < 40 || !store.cleared {
		t.Fatalf("login: %v %+v", err, user)
	}
	if got, err := service.Authenticate(ctx, token); err != nil || got.Username != "admin" {
		t.Fatalf("authenticate: %v %+v", err, got)
	}
	account := store.accounts["admin"]
	account.LockedFor = 42
	store.accounts["admin"] = account
	var locked *LockedError
	if _, _, err := service.Login(ctx, "admin", "a long enough password"); !errors.As(err, &locked) || locked.RetryAfterSeconds != 42 || locked.Error() == "" {
		t.Fatalf("lock not enforced: %v", err)
	}
}

func TestLoginStoreAndEntropyFailures(t *testing.T) {
	service, store := seeded(t)
	ctx := context.Background()
	store.lookupErr = errors.New("db down")
	if _, _, err := service.Login(ctx, "admin", "x"); err == nil || errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("lookup failure: %v", err)
	}
	store.lookupErr = nil
	store.failureErr = errors.New("db down")
	if _, _, err := service.Login(ctx, "admin", "wrong"); err == nil || errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("failure count error hidden: %v", err)
	}
	store.failureErr = nil
	store.clearErr = errors.New("db down")
	if _, _, err := service.Login(ctx, "admin", "a long enough password"); err == nil {
		t.Fatal("clear failure ignored")
	}
	store.clearErr = nil
	service.random = failedReader{}
	if _, _, err := service.Login(ctx, "admin", "a long enough password"); err == nil {
		t.Fatal("entropy failure ignored")
	}
	service.random = failedOrReal()
	store.sessionErr = errors.New("db down")
	if _, _, err := service.Login(ctx, "admin", "a long enough password"); err == nil {
		t.Fatal("session failure ignored")
	}
}

func TestAuthenticateAndLogout(t *testing.T) {
	service, _ := seeded(t)
	ctx := context.Background()
	if _, err := service.Authenticate(ctx, ""); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("empty token: %v", err)
	}
	if _, err := service.Authenticate(ctx, "forged"); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("forged token: %v", err)
	}
	token, _, _ := service.Login(ctx, "admin", "a long enough password")
	if err := service.Logout(ctx, token); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Authenticate(ctx, token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("session survived logout: %v", err)
	}
}

func TestChangePassword(t *testing.T) {
	service, store := seeded(t)
	ctx := context.Background()
	user := User{ID: "id-admin", Username: "admin"}
	for _, weak := range []string{"short", strings.Repeat("x", 257)} {
		if err := service.ChangePassword(ctx, user, "t", "a long enough password", weak); !errors.Is(err, ErrWeakPassword) {
			t.Fatalf("weak password accepted: %v", err)
		}
	}
	if err := service.ChangePassword(ctx, user, "t", "wrong", "another long password"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong current: %v", err)
	}
	if err := service.ChangePassword(ctx, User{ID: "x", Username: "ghost"}, "t", "a", "another long password"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown user: %v", err)
	}
	if err := service.ChangePassword(ctx, user, "t", "a long enough password", "another long password"); err != nil {
		t.Fatal(err)
	}
	if store.keptHash != hashToken("t") || !verifyPassword(store.passwords["id-admin"], "another long password") {
		t.Fatal("password or kept session not stored")
	}
	service.random = failedReader{}
	store.accounts["admin"] = Account{User: user, PasswordHash: store.passwords["id-admin"]}
	if err := service.ChangePassword(ctx, user, "t", "another long password", "third long password"); err == nil {
		t.Fatal("entropy failure ignored")
	}
}

func TestEnsureInitialUser(t *testing.T) {
	ctx := context.Background()
	store := newFake()
	service := New(store, 10)
	store.countErr = errors.New("db down")
	if _, err := service.EnsureInitialUser(ctx, "admin", "a long enough password"); err == nil {
		t.Fatal("count failure ignored")
	}
	store.countErr = nil
	if _, err := service.EnsureInitialUser(ctx, "Bad Name", "a long enough password"); !errors.Is(err, ErrInvalidUsername) {
		t.Fatalf("bad username: %v", err)
	}
	for _, weak := range []string{"short", strings.Repeat("x", 257)} {
		if _, err := service.EnsureInitialUser(ctx, "admin", weak); !errors.Is(err, ErrWeakPassword) {
			t.Fatalf("weak initial password: %v", err)
		}
	}
	service.random = failedReader{}
	if _, err := service.EnsureInitialUser(ctx, "admin", "a long enough password"); err == nil {
		t.Fatal("entropy failure ignored")
	}
	service.random = failedOrReal()
	store.createErr = ErrDuplicate
	if created, err := service.EnsureInitialUser(ctx, "admin", "a long enough password"); err != nil || created {
		t.Fatalf("race with another replica: %v %v", created, err)
	}
	store.createErr = errors.New("db down")
	if _, err := service.EnsureInitialUser(ctx, "admin", "a long enough password"); err == nil {
		t.Fatal("create failure ignored")
	}
	store.createErr = nil
	if created, err := service.EnsureInitialUser(ctx, "admin", "a long enough password"); err != nil || !created {
		t.Fatalf("seed: %v %v", created, err)
	}
	if created, err := service.EnsureInitialUser(ctx, "other", "a long enough password"); err != nil || created {
		t.Fatalf("second seed: %v %v", created, err)
	}
}

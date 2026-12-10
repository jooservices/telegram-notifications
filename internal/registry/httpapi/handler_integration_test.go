//go:build integration

package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jooservices/telegram-notifications/internal/console"
	consoledb "github.com/jooservices/telegram-notifications/internal/console/postgres"
	"github.com/jooservices/telegram-notifications/internal/producer"
	producerdb "github.com/jooservices/telegram-notifications/internal/producer/postgres"
	"github.com/jooservices/telegram-notifications/internal/registry"
	registrydb "github.com/jooservices/telegram-notifications/internal/registry/postgres"
	"github.com/jooservices/telegram-notifications/internal/registry/telegram"
	"github.com/jooservices/telegram-notifications/internal/summary"
)

type registryFixture struct {
	accounts *console.Service
	server   *httptest.Server
	pool     *pgxpool.Pool
	api      *httptest.Server
	key      string
	userID   int64
}

func newRegistryFixture(t *testing.T, telegramHandler http.Handler) registryFixture {
	return newRegistryFixtureCapacity(t, telegramHandler, 10000)
}

func newRegistryFixtureCapacity(t *testing.T, telegramHandler http.Handler, capacity int) registryFixture {
	t.Helper()
	dsn := os.Getenv("JOOTN_TEST_DATABASE_URL")
	if dsn == "" {
		t.Fatal("JOOTN_TEST_DATABASE_URL is required")
	}
	admin, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	schema := fmt.Sprintf("jootn_http_%d", time.Now().UnixNano())
	quoted := pgx.Identifier{schema}.Sanitize()
	if _, err := admin.Exec(context.Background(), "CREATE SCHEMA "+quoted); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.Exec(context.Background(), "DROP SCHEMA "+quoted+" CASCADE") })
	settings, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	settings.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(context.Background(), settings)
	if err != nil {
		t.Fatal("isolated PostgreSQL pool:", err)
	}
	t.Cleanup(pool.Close)
	store := registrydb.New(pool)
	if err := store.Migrate(context.Background()); err != nil {
		t.Fatal("migrate isolated registry:", err)
	}
	telegramServer := httptest.NewServer(telegramHandler)
	t.Cleanup(telegramServer.Close)
	var encryptionKey [32]byte
	copy(encryptionKey[:], "0123456789abcdef0123456789abcdef")
	box := registry.NewAESBox(encryptionKey)
	mux := http.NewServeMux()
	key := "test-only-operator-key-with-32-characters"
	accounts := console.New(consoledb.New(pool), 1000)
	Register(mux, registry.New(store, telegram.New(telegramServer.URL), box), producer.New(producerdb.New(pool), key, capacity), key,
		WithConsole(accounts), WithDashboard(summary.New(pool, capacity)))
	api := httptest.NewServer(mux)
	t.Cleanup(api.Close)
	return registryFixture{accounts: accounts, server: telegramServer, pool: pool, api: api, key: key, userID: time.Now().UnixNano()}
}

func (f registryFixture) request(t *testing.T, method, path, body string, authorized bool) (int, string) {
	t.Helper()
	key := ""
	if authorized {
		key = f.key
	}
	return f.requestWithKey(t, method, path, body, key)
}

func (f registryFixture) requestWithKey(t *testing.T, method, path, body, key string) (int, string) {
	return f.requestWithIdempotency(t, method, path, body, key, fmt.Sprintf("fixture-%d", time.Now().UnixNano()))
}

func (f registryFixture) requestWithIdempotency(t *testing.T, method, path, body, key, idempotencyKey string) (int, string) {
	t.Helper()
	request, err := http.NewRequest(method, f.api.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		request.Header.Set("Authorization", "Bearer "+key)
	}
	if method == http.MethodPost && path == "/v1/producer/notifications" {
		request.Header.Set("Idempotency-Key", idempotencyKey)
	}
	response, err := f.api.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, string(data)
}

func (f registryFixture) createBot(t *testing.T, token string) registry.Bot {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"token": token})
	status, response := f.request(t, http.MethodPost, "/v1/operator/bots", string(body), true)
	if status != http.StatusCreated || strings.Contains(response, token) {
		t.Fatalf("register bot: status=%d body=%q", status, response)
	}
	var bot registry.Bot
	if err := json.Unmarshal([]byte(response), &bot); err != nil {
		t.Fatal(err)
	}
	return bot
}

func TestRegisterAndReadBotDestination_AC1(t *testing.T) {
	var botID atomic.Int64
	botID.Store(time.Now().UnixNano())
	fixture := newRegistryFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			_, _ = fmt.Fprintf(w, `{"ok":true,"result":{"id":%d,"is_bot":true,"username":"notifier"}}`, botID.Load())
		case strings.HasSuffix(r.URL.Path, "/getChat"):
			_, _ = io.WriteString(w, `{"ok":true,"result":{"id":-100123,"type":"channel"}}`)
		case strings.HasSuffix(r.URL.Path, "/getChatMember"):
			_, _ = io.WriteString(w, `{"ok":true,"result":{"status":"administrator","can_post_messages":true}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	if status, _ := fixture.request(t, http.MethodPost, "/v1/operator/bots", `{"token":"secret-token"}`, false); status != http.StatusUnauthorized {
		t.Fatalf("unauthorized bot registration = %d", status)
	}
	bot := fixture.createBot(t, "secret-token")
	if bot.ID == "" || bot.Status != "active" {
		t.Fatalf("registered bot: %+v", bot)
	}
	if status, body := fixture.request(t, http.MethodGet, "/v1/operator/bots/"+bot.ID, "", true); status != http.StatusOK || !strings.Contains(body, bot.ID) || strings.Contains(body, "secret-token") {
		t.Fatalf("read bot: status=%d body=%q", status, body)
	}
	var stored []byte
	if err := fixture.pool.QueryRow(context.Background(), `SELECT token_ciphertext FROM telegram_bots WHERE id = $1`, bot.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(stored, []byte("secret-token")) {
		t.Fatal("database contains plaintext bot token")
	}
	status, body := fixture.request(t, http.MethodPost, "/v1/operator/destinations", fmt.Sprintf(`{"bot_id":%q,"chat_id":"-100123"}`, bot.ID), true)
	if status != http.StatusCreated {
		t.Fatalf("register destination: status=%d body=%q", status, body)
	}
	var destination registry.Destination
	if err := json.Unmarshal([]byte(body), &destination); err != nil {
		t.Fatal(err)
	}
	if destination.ID == "" || destination.Status != "active" || destination.BotID != bot.ID {
		t.Fatalf("destination: %+v", destination)
	}
	if status, body = fixture.request(t, http.MethodGet, "/v1/operator/destinations/"+destination.ID, "", true); status != http.StatusOK || !strings.Contains(body, destination.ID) {
		t.Fatalf("read destination: status=%d body=%q", status, body)
	}
	if status, body = fixture.request(t, http.MethodPost, "/v1/operator/destinations/"+destination.ID+"/disable", "", true); status != http.StatusOK || !strings.Contains(body, `"status":"disabled"`) {
		t.Fatalf("disable destination: status=%d body=%q", status, body)
	}
	if status, body = fixture.request(t, http.MethodPost, "/v1/operator/destinations/"+destination.ID+"/validate", "", true); status != http.StatusOK || !strings.Contains(body, `"status":"active"`) {
		t.Fatalf("revalidate destination: status=%d body=%q", status, body)
	}
	if status, body = fixture.request(t, http.MethodPost, "/v1/operator/bots/"+bot.ID+"/rotate", `{"token":"new-secret-token"}`, true); status != http.StatusOK || strings.Contains(body, "new-secret-token") {
		t.Fatalf("rotate bot: status=%d body=%q", status, body)
	}
	if status, body = fixture.request(t, http.MethodGet, "/v1/operator/destinations/"+destination.ID, "", true); status != http.StatusOK || !strings.Contains(body, `"status":"disabled"`) {
		t.Fatalf("destination remained active after rotation: status=%d body=%q", status, body)
	}
	if status, body = fixture.request(t, http.MethodPost, "/v1/operator/destinations/"+destination.ID+"/validate", "", true); status != http.StatusOK || !strings.Contains(body, `"status":"active"`) {
		t.Fatalf("revalidate after rotation: status=%d body=%q", status, body)
	}
}

func TestInvalidTokenIsSafeAndNeverActivated_AC2(t *testing.T) {
	fixture := newRegistryFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"ok":false,"description":"invalid token"}`)
	}))
	status, body := fixture.request(t, http.MethodPost, "/v1/operator/bots", `{"token":"invalid-secret-token"}`, true)
	if status != http.StatusUnprocessableEntity || strings.Contains(body, "invalid-secret-token") {
		t.Fatalf("unsafe invalid token response: status=%d body=%q", status, body)
	}
	var count int
	if err := fixture.pool.QueryRow(context.Background(), `SELECT count(*) FROM telegram_bots WHERE username = 'invalid'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatal("invalid bot was activated")
	}
}

func TestLateRotationCannotReactivateDisabledBot_AC3(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	telegramID := time.Now().UnixNano()
	fixture := newRegistryFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "late-token") {
			close(started)
			<-release
		}
		_, _ = fmt.Fprintf(w, `{"ok":true,"result":{"id":%d,"is_bot":true,"username":"notifier"}}`, telegramID)
	}))
	t.Cleanup(unblock)
	bot := fixture.createBot(t, "first-token")
	result := make(chan int, 1)
	go func() {
		status, _ := fixture.request(t, http.MethodPost, "/v1/operator/bots/"+bot.ID+"/rotate", `{"token":"late-token"}`, true)
		result <- status
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("rotation did not reach Telegram validation")
	}
	if status, body := fixture.request(t, http.MethodPost, "/v1/operator/bots/"+bot.ID+"/disable", "", true); status != http.StatusOK || !strings.Contains(body, `"status":"disabled"`) {
		t.Fatalf("disable bot: status=%d body=%q", status, body)
	}
	unblock()
	if status := <-result; status != http.StatusConflict {
		t.Fatalf("late rotation status = %d", status)
	}
	if status, body := fixture.request(t, http.MethodGet, "/v1/operator/bots/"+bot.ID, "", true); status != http.StatusOK || !strings.Contains(body, `"status":"disabled"`) {
		t.Fatalf("bot reactivated: status=%d body=%q", status, body)
	}
}

func TestLateDestinationValidationCannotUndoDisable_AC3(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	var block atomic.Bool
	telegramID := time.Now().UnixNano()
	fixture := newRegistryFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			_, _ = fmt.Fprintf(w, `{"ok":true,"result":{"id":%d,"is_bot":true,"username":"notifier"}}`, telegramID)
		case strings.HasSuffix(r.URL.Path, "/getChat"):
			if block.Load() {
				close(started)
				<-release
			}
			_, _ = io.WriteString(w, `{"ok":true,"result":{"id":-100123,"type":"channel"}}`)
		case strings.HasSuffix(r.URL.Path, "/getChatMember"):
			_, _ = io.WriteString(w, `{"ok":true,"result":{"status":"administrator","can_post_messages":true}}`)
		}
	}))
	t.Cleanup(unblock)
	bot := fixture.createBot(t, "first-token")
	status, body := fixture.request(t, http.MethodPost, "/v1/operator/destinations", fmt.Sprintf(`{"bot_id":%q,"chat_id":"-100123"}`, bot.ID), true)
	if status != http.StatusCreated {
		t.Fatalf("register destination: %d %s", status, body)
	}
	var destination registry.Destination
	if err := json.Unmarshal([]byte(body), &destination); err != nil {
		t.Fatal(err)
	}
	block.Store(true)
	result := make(chan int, 1)
	go func() {
		status, _ := fixture.request(t, http.MethodPost, "/v1/operator/destinations/"+destination.ID+"/validate", "", true)
		result <- status
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("destination revalidation did not reach Telegram")
	}
	if status, body = fixture.request(t, http.MethodPost, "/v1/operator/destinations/"+destination.ID+"/disable", "", true); status != http.StatusOK || !strings.Contains(body, `"status":"disabled"`) {
		t.Fatalf("disable destination: %d %s", status, body)
	}
	unblock()
	if status := <-result; status != http.StatusConflict {
		t.Fatalf("late destination validation status = %d", status)
	}
	if status, body = fixture.request(t, http.MethodGet, "/v1/operator/destinations/"+destination.ID, "", true); status != http.StatusOK || !strings.Contains(body, `"status":"disabled"`) {
		t.Fatalf("destination reactivated: %d %s", status, body)
	}
}

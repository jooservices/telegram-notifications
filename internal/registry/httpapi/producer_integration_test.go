//go:build integration

package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jooservices/telegram-notifications/internal/producer"
	"github.com/jooservices/telegram-notifications/internal/registry"
)

func producerFixture(t *testing.T) (registryFixture, registry.Destination) {
	return producerFixtureCapacity(t, 10000)
}

func producerFixtureCapacity(t *testing.T, capacity int) (registryFixture, registry.Destination) {
	t.Helper()
	fixture := newRegistryFixtureCapacity(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			_, _ = fmt.Fprintf(w, `{"ok":true,"result":{"id":%d,"is_bot":true,"username":"notifier"}}`, time.Now().UnixNano())
		case strings.HasSuffix(r.URL.Path, "/getChat"):
			_, _ = fmt.Fprint(w, `{"ok":true,"result":{"id":-100123,"type":"channel"}}`)
		case strings.HasSuffix(r.URL.Path, "/getChatMember"):
			_, _ = fmt.Fprint(w, `{"ok":true,"result":{"status":"administrator","can_post_messages":true}}`)
		}
	}), capacity)
	bot := fixture.createBot(t, "token")
	status, body := fixture.request(t, http.MethodPost, "/v1/operator/destinations", fmt.Sprintf(`{"bot_id":%q,"chat_id":"-100123"}`, bot.ID), true)
	if status != http.StatusCreated {
		t.Fatalf("destination status=%d body=%s", status, body)
	}
	var destination registry.Destination
	if err := json.Unmarshal([]byte(body), &destination); err != nil {
		t.Fatal(err)
	}
	return fixture, destination
}

func createProducer(t *testing.T, fixture registryFixture, name string) producer.IssuedProducer {
	t.Helper()
	status, body := fixture.request(t, http.MethodPost, "/v1/operator/producers", fmt.Sprintf(`{"name":%q}`, name), true)
	if status != http.StatusCreated {
		t.Fatalf("producer status=%d body=%s", status, body)
	}
	var record producer.IssuedProducer
	if err := json.Unmarshal([]byte(body), &record); err != nil {
		t.Fatal(err)
	}
	if record.ID == "" || len(record.APIKey) < 32 {
		t.Fatal("producer has no stable ID or key")
	}
	return record
}

func TestProducerGrantIsolationRevocationAndAudit_AC1_AC2_AC3(t *testing.T) {
	fixture, destination := producerFixture(t)
	first := createProducer(t, fixture, fmt.Sprintf("speedtest_%d", time.Now().UnixNano()))
	second := createProducer(t, fixture, fmt.Sprintf("javmeta_%d", time.Now().UnixNano()))
	status, body := fixture.request(t, http.MethodGet, "/v1/operator/producers/"+first.ID, "", true)
	if status != http.StatusOK || strings.Contains(body, first.APIKey) {
		t.Fatalf("producer read leaked key: %d %s", status, body)
	}
	var stored []byte
	if err := fixture.pool.QueryRow(context.Background(), `SELECT key_hash FROM notification_producers WHERE id=$1`, first.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(stored), first.APIKey) {
		t.Fatal("plaintext producer key stored")
	}
	status, body = fixture.request(t, http.MethodPost, "/v1/operator/grants", fmt.Sprintf(`{"producer_id":%q,"destination_id":%q}`, first.ID, destination.ID), true)
	if status != http.StatusCreated {
		t.Fatalf("grant status=%d body=%s", status, body)
	}
	var grant producer.Grant
	if err := json.Unmarshal([]byte(body), &grant); err != nil {
		t.Fatal(err)
	}
	if grant.ID == "" || grant.Status != "active" {
		t.Fatalf("invalid grant: %+v", grant)
	}
	if status, body = fixture.request(t, http.MethodGet, "/v1/operator/grants/"+grant.ID, "", true); status != http.StatusOK || !strings.Contains(body, grant.ID) {
		t.Fatalf("grant read: %d %s", status, body)
	}
	request := fmt.Sprintf(`{"destination_id":%q,"text":"hello"}`, destination.ID)
	if status, _ = fixture.request(t, http.MethodPost, "/v1/producer/notifications", request, false); status != http.StatusUnauthorized {
		t.Fatalf("missing producer credential submit=%d", status)
	}
	if status, body = fixture.requestWithKey(t, http.MethodPost, "/v1/producer/notifications", request, first.APIKey); status != http.StatusAccepted || !strings.Contains(body, `"status":"accepted"`) {
		t.Fatalf("granted producer submit: %d %s", status, body)
	}
	largeRequest := fmt.Sprintf(`{"destination_id":%q,"text":%q}`, destination.ID, strings.Repeat("🙂", 4096))
	if status, body = fixture.requestWithKey(t, http.MethodPost, "/v1/producer/notifications", largeRequest, first.APIKey); status != http.StatusAccepted {
		t.Fatalf("valid 4096-character submission: %d %s", status, body)
	}
	if status, _ = fixture.requestWithKey(t, http.MethodPost, "/v1/producer/notifications", request, second.APIKey); status != http.StatusForbidden {
		t.Fatalf("ungranted producer submit=%d", status)
	}
	if status, _ = fixture.requestWithKey(t, http.MethodPost, "/v1/producer/notifications", request, "unknown-key"); status != http.StatusUnauthorized {
		t.Fatalf("unknown producer submit=%d", status)
	}
	if status, body = fixture.request(t, http.MethodPost, "/v1/operator/grants/"+grant.ID+"/revoke", "", true); status != http.StatusOK || !strings.Contains(body, `"status":"revoked"`) {
		t.Fatalf("revoke: %d %s", status, body)
	}
	if status, _ = fixture.requestWithKey(t, http.MethodPost, "/v1/producer/notifications", request, first.APIKey); status != http.StatusForbidden {
		t.Fatalf("revoked producer submit=%d", status)
	}
	var count int
	if err := fixture.pool.QueryRow(context.Background(), `SELECT count(*) FROM notification_outbox WHERE producer_id=$1`, first.ID).Scan(&count); err != nil || count != 2 {
		t.Fatalf("unauthorized work queued: count=%d error=%v", count, err)
	}
	status, body = fixture.request(t, http.MethodGet, "/v1/operator/audit?limit=20", "", true)
	if status != http.StatusOK {
		t.Fatalf("audit status=%d body=%s", status, body)
	}
	var entries []producer.Audit
	if err := json.Unmarshal([]byte(body), &entries); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, entry := range entries {
		if entry.TargetID == grant.ID && entry.Action == "revoked" && strings.HasPrefix(entry.Actor, "operator:") && !entry.OccurredAt.IsZero() {
			found = true
		}
	}
	if !found {
		t.Fatalf("grant revocation audit missing: %+v", entries)
	}
	if status, body = fixture.request(t, http.MethodPost, "/v1/operator/producers/"+first.ID+"/disable", "", true); status != http.StatusOK || !strings.Contains(body, `"status":"disabled"`) {
		t.Fatalf("disable producer: %d %s", status, body)
	}
	if status, _ = fixture.requestWithKey(t, http.MethodPost, "/v1/producer/notifications", request, first.APIKey); status != http.StatusUnauthorized {
		t.Fatalf("disabled producer submit=%d", status)
	}
}

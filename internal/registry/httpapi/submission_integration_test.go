//go:build integration

package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jooservices/telegram-notifications/internal/dispatch"
	dispatchdb "github.com/jooservices/telegram-notifications/internal/dispatch/postgres"
	"github.com/jooservices/telegram-notifications/internal/producer"
	producerdb "github.com/jooservices/telegram-notifications/internal/producer/postgres"
	"github.com/jooservices/telegram-notifications/internal/retention"
)

type receiptGateway struct{}

func (receiptGateway) Send(context.Context, dispatch.Claim) (int64, error) { return 42, nil }

func TestProducerReceiptShowsWorkerDelivery_AC1(t *testing.T) {
	fixture, destination := producerFixtureCapacity(t, 1)
	identity := createProducer(t, fixture, fmt.Sprintf("delivery_%d", time.Now().UnixNano()))
	grantProducer(t, fixture, identity.ID, destination.ID)
	request := fmt.Sprintf(`{"destination_id":%q,"text":"hello"}`, destination.ID)
	status, body := fixture.requestWithIdempotency(t, http.MethodPost, "/v1/producer/notifications", request, identity.APIKey, "delivery-key-001")
	if status != http.StatusAccepted {
		t.Fatalf("submission: %d %s", status, body)
	}
	var receipt producer.Receipt
	if err := json.Unmarshal([]byte(body), &receipt); err != nil {
		t.Fatal(err)
	}
	worker := dispatch.New(dispatchdb.New(fixture.pool), receiptGateway{}, 30*time.Second, 1, dispatch.Policy{MaxSendAttempts: 5})
	if count, err := worker.RunOnce(context.Background()); err != nil || count != 1 {
		t.Fatalf("worker: count=%d error=%v", count, err)
	}
	status, body = fixture.requestWithKey(t, http.MethodGet, "/v1/producer/notifications/"+receipt.ID, "", identity.APIKey)
	if status != http.StatusOK || !strings.Contains(body, `"status":"delivered"`) {
		t.Fatalf("delivery receipt invisible: %d %s", status, body)
	}
}

func TestProducerReceiptShowsSafeRateLimitExhaustionReason(t *testing.T) {
	fixture, destination := producerFixtureCapacity(t, 1)
	identity := createProducer(t, fixture, fmt.Sprintf("exhaustion_%d", time.Now().UnixNano()))
	grantProducer(t, fixture, identity.ID, destination.ID)
	request := fmt.Sprintf(`{"destination_id":%q,"text":"hello"}`, destination.ID)
	status, body := fixture.requestWithIdempotency(t, http.MethodPost, "/v1/producer/notifications", request, identity.APIKey, "retry-receipt-001")
	if status != http.StatusAccepted {
		t.Fatalf("submission: %d %s", status, body)
	}
	var receipt producer.Receipt
	if err := json.Unmarshal([]byte(body), &receipt); err != nil {
		t.Fatal(err)
	}
	store := dispatchdb.New(fixture.pool)
	claims, err := store.Claim(context.Background(), 1, 30*time.Second)
	if err != nil || len(claims) != 1 {
		t.Fatalf("claim: %+v %v", claims, err)
	}
	if err := store.MarkDispatchStarted(context.Background(), claims[0]); err != nil {
		t.Fatal(err)
	}
	if err := store.RetryAfter(context.Background(), claims[0], time.Second, 1); err != nil {
		t.Fatal(err)
	}
	status, body = fixture.requestWithKey(t, http.MethodGet, "/v1/producer/notifications/"+receipt.ID, "", identity.APIKey)
	if status != http.StatusOK || !strings.Contains(body, `"status":"failed"`) || !strings.Contains(body, `"reason":"rate_limit_exhausted"`) {
		t.Fatalf("exhaustion receipt invisible: %d %s", status, body)
	}
	status, body = fixture.requestWithIdempotency(t, http.MethodPost, "/v1/producer/notifications", request, identity.APIKey, "retry-receipt-001")
	if status != http.StatusAccepted || !strings.Contains(body, `"reason":"rate_limit_exhausted"`) {
		t.Fatalf("replay lost exhaustion receipt: %d %s", status, body)
	}
}

func TestOperatorTraceShowsMessageAndAttemptHistoryWithoutSecrets_AC2(t *testing.T) {
	fixture, destination := producerFixtureCapacity(t, 5)
	identity := createProducer(t, fixture, fmt.Sprintf("trace_%d", time.Now().UnixNano()))
	grantProducer(t, fixture, identity.ID, destination.ID)
	request := fmt.Sprintf(`{"destination_id":%q,"text":"sensitive payload"}`, destination.ID)
	status, body := fixture.requestWithIdempotency(t, http.MethodPost, "/v1/producer/notifications", request, identity.APIKey, "trace-receipt-001")
	if status != http.StatusAccepted {
		t.Fatalf("submission: %d %s", status, body)
	}
	var receipt producer.Receipt
	if err := json.Unmarshal([]byte(body), &receipt); err != nil {
		t.Fatal(err)
	}
	worker := dispatch.New(dispatchdb.New(fixture.pool), receiptGateway{}, 30*time.Second, 1, dispatch.Policy{MaxSendAttempts: 5})
	if count, err := worker.RunOnce(context.Background()); err != nil || count != 1 {
		t.Fatalf("delivery: %d %v", count, err)
	}
	path := "/v1/operator/notifications/" + receipt.ID
	if status, _ := fixture.request(t, http.MethodGet, path, "", false); status != http.StatusUnauthorized {
		t.Fatalf("unauthorized trace read: %d", status)
	}
	status, body = fixture.request(t, http.MethodGet, path, "", true)
	if status != http.StatusOK || strings.Contains(body, "sensitive payload") || strings.Contains(body, identity.APIKey) || strings.Contains(body, "token_ciphertext") {
		t.Fatalf("unsafe operator trace: %d %s", status, body)
	}
	var trace producer.NotificationTrace
	if err := json.Unmarshal([]byte(body), &trace); err != nil || trace.ID != receipt.ID || trace.ProducerID != identity.ID || trace.DestinationID != destination.ID || trace.Status != "delivered" || trace.TelegramMessageID == nil || *trace.TelegramMessageID != 42 || trace.SendAttempts != 1 || trace.CompletedAt == nil {
		t.Fatalf("incomplete operator trace: %+v %v", trace, err)
	}
	var started, delivered bool
	for _, event := range trace.Events {
		if event.Action == "dispatch_started" && event.SendAttemptNumber != nil && *event.SendAttemptNumber == 1 {
			started = true
		}
		if event.Action == "delivered" && event.TelegramMessageID != nil && *event.TelegramMessageID == 42 {
			delivered = true
		}
	}
	if !started || !delivered {
		t.Fatalf("send attempt evidence missing: %+v", trace.Events)
	}
	if status, _ := fixture.request(t, http.MethodGet, "/v1/operator/notifications/invalid", "", true); status != http.StatusBadRequest {
		t.Fatalf("invalid trace ID: %d", status)
	}
	if status, _ := fixture.request(t, http.MethodGet, "/v1/operator/notifications/00000000-0000-0000-0000-000000000000", "", true); status != http.StatusNotFound {
		t.Fatalf("missing trace: %d", status)
	}
}

func TestRetentionBoundsReceiptAndIdempotencyLifetime_AC3(t *testing.T) {
	fixture, destination := producerFixtureCapacity(t, 5)
	identity := createProducer(t, fixture, fmt.Sprintf("expiry_%d", time.Now().UnixNano()))
	grantProducer(t, fixture, identity.ID, destination.ID)
	request := fmt.Sprintf(`{"destination_id":%q,"text":"private text"}`, destination.ID)
	const replayID = "retention-receipt-001"
	status, body := fixture.requestWithIdempotency(t, http.MethodPost, "/v1/producer/notifications", request, identity.APIKey, replayID)
	if status != http.StatusAccepted {
		t.Fatalf("submission: %d %s", status, body)
	}
	var original producer.Receipt
	if err := json.Unmarshal([]byte(body), &original); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := fixture.pool.Exec(ctx, `UPDATE notification_outbox SET status='delivered',completed_at=now()-interval '31 days',telegram_message_id=42 WHERE id=$1`, original.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := retention.New(fixture.pool).Run(ctx); err != nil {
		t.Fatal(err)
	}
	var text *string
	if err := fixture.pool.QueryRow(ctx, `SELECT text FROM notification_outbox WHERE id=$1`, original.ID).Scan(&text); err != nil || text != nil {
		t.Fatalf("expired text retained: %v %v", text, err)
	}
	status, body = fixture.requestWithIdempotency(t, http.MethodPost, "/v1/producer/notifications", request, identity.APIKey, replayID)
	var replay producer.Receipt
	if err := json.Unmarshal([]byte(body), &replay); status != http.StatusAccepted || err != nil || replay.ID != original.ID {
		t.Fatalf("replay before metadata expiry changed identity: %d %+v %v", status, replay, err)
	}
	if _, err := fixture.pool.Exec(ctx, `UPDATE notification_outbox SET completed_at=now()-interval '91 days' WHERE id=$1`, original.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := retention.New(fixture.pool).Run(ctx); err != nil {
		t.Fatal(err)
	}
	if status, _ := fixture.requestWithKey(t, http.MethodGet, "/v1/producer/notifications/"+original.ID, "", identity.APIKey); status != http.StatusNotFound {
		t.Fatalf("expired receipt still visible: %d", status)
	}
	status, body = fixture.requestWithIdempotency(t, http.MethodPost, "/v1/producer/notifications", request, identity.APIKey, replayID)
	var fresh producer.Receipt
	if err := json.Unmarshal([]byte(body), &fresh); status != http.StatusAccepted || err != nil || fresh.ID == original.ID || fresh.Status != "accepted" {
		t.Fatalf("expired idempotency identity persisted: %d %+v %v", status, fresh, err)
	}
}

func grantProducer(t *testing.T, fixture registryFixture, producerID, destinationID string) {
	t.Helper()
	status, body := fixture.request(t, http.MethodPost, "/v1/operator/grants", fmt.Sprintf(`{"producer_id":%q,"destination_id":%q}`, producerID, destinationID), true)
	if status != http.StatusCreated {
		t.Fatalf("grant failed: %d %s", status, body)
	}
}

func TestDurableReceiptCapacityAndIdempotency_AC1_AC2_AC3(t *testing.T) {
	fixture, destination := producerFixtureCapacity(t, 1)
	first := createProducer(t, fixture, fmt.Sprintf("submit_%d", time.Now().UnixNano()))
	second := createProducer(t, fixture, fmt.Sprintf("other_%d", time.Now().UnixNano()))
	grantProducer(t, fixture, first.ID, destination.ID)
	request := fmt.Sprintf(`{"destination_id":%q,"text":"hello"}`, destination.ID)
	status, body := fixture.requestWithIdempotency(t, http.MethodPost, "/v1/producer/notifications", request, first.APIKey, "request-key-001")
	if status != http.StatusAccepted {
		t.Fatalf("acceptance failed: %d %s", status, body)
	}
	var accepted producer.Receipt
	if err := json.Unmarshal([]byte(body), &accepted); err != nil || accepted.ID == "" || accepted.Status != "accepted" || accepted.AcceptedAt.IsZero() {
		t.Fatalf("bad accepted receipt: %+v %v", accepted, err)
	}
	var persisted int
	if err := fixture.pool.QueryRow(context.Background(), `SELECT count(*) FROM notification_outbox WHERE id=$1 AND producer_id=$2`, accepted.ID, first.ID).Scan(&persisted); err != nil || persisted != 1 {
		t.Fatalf("202 before durable persistence: count=%d error=%v", persisted, err)
	}
	status, body = fixture.requestWithIdempotency(t, http.MethodPost, "/v1/producer/notifications", request, first.APIKey, "request-key-001")
	var replay producer.Receipt
	if err := json.Unmarshal([]byte(body), &replay); status != http.StatusAccepted || err != nil || replay.ID != accepted.ID || !replay.AcceptedAt.Equal(accepted.AcceptedAt) {
		t.Fatalf("idempotent replay changed receipt: %d %+v %v", status, replay, err)
	}
	changed := fmt.Sprintf(`{"destination_id":%q,"text":"changed"}`, destination.ID)
	if status, _ = fixture.requestWithIdempotency(t, http.MethodPost, "/v1/producer/notifications", changed, first.APIKey, "request-key-001"); status != http.StatusConflict {
		t.Fatalf("changed payload reused key: %d", status)
	}
	if status, _ = fixture.requestWithIdempotency(t, http.MethodPost, "/v1/producer/notifications", request, first.APIKey, "request-key-002"); status != http.StatusServiceUnavailable {
		t.Fatalf("full outbox accepted new request: %d", status)
	}
	fullRequest, err := http.NewRequest(http.MethodPost, fixture.api.URL+"/v1/producer/notifications", strings.NewReader(request))
	if err != nil {
		t.Fatal(err)
	}
	fullRequest.Header.Set("Authorization", "Bearer "+first.APIKey)
	fullRequest.Header.Set("Content-Type", "application/json")
	fullRequest.Header.Set("Idempotency-Key", "request-key-003")
	fullResponse, err := fixture.api.Client().Do(fullRequest)
	if err != nil {
		t.Fatal(err)
	}
	_ = fullResponse.Body.Close()
	if fullResponse.StatusCode != http.StatusServiceUnavailable || fullResponse.Header.Get("Retry-After") != "5" {
		t.Fatalf("capacity response missing retry contract: %d %q", fullResponse.StatusCode, fullResponse.Header.Get("Retry-After"))
	}
	var grantID string
	if err := fixture.pool.QueryRow(context.Background(), `SELECT id::text FROM notification_grants WHERE producer_id=$1 AND destination_id=$2`, first.ID, destination.ID).Scan(&grantID); err != nil {
		t.Fatal(err)
	}
	if status, _ = fixture.request(t, http.MethodPost, "/v1/operator/grants/"+grantID+"/revoke", "", true); status != http.StatusOK {
		t.Fatalf("revoke failed: %d", status)
	}
	if status, body = fixture.requestWithIdempotency(t, http.MethodPost, "/v1/producer/notifications", request, first.APIKey, "request-key-001"); status != http.StatusAccepted || !strings.Contains(body, accepted.ID) {
		t.Fatalf("replay after revoke lost accepted receipt: %d %s", status, body)
	}
	if status, _ = fixture.requestWithIdempotency(t, http.MethodPost, "/v1/producer/notifications", request, first.APIKey, "request-key-004"); status != http.StatusForbidden {
		t.Fatalf("new request after revoke accepted: %d", status)
	}
	if status, _ = fixture.requestWithIdempotency(t, http.MethodPost, "/v1/producer/notifications", request, "unknown-key", "request-key-003"); status != http.StatusUnauthorized {
		t.Fatalf("unknown producer accepted: %d", status)
	}
	if status, _ = fixture.requestWithIdempotency(t, http.MethodPost, "/v1/producer/notifications", request, second.APIKey, "request-key-004"); status != http.StatusForbidden {
		t.Fatalf("ungranted producer accepted: %d", status)
	}
	if status, _ = fixture.requestWithIdempotency(t, http.MethodPost, "/v1/producer/notifications", fmt.Sprintf(`{"destination_id":%q,"text":"hello"}`, "00000000-0000-0000-0000-000000000000"), first.APIKey, "request-key-005"); status != http.StatusForbidden {
		t.Fatalf("invalid destination accepted: %d", status)
	}
	if status, _ = fixture.requestWithIdempotency(t, http.MethodPost, "/v1/producer/notifications", fmt.Sprintf(`{"destination_id":%q,"text":""}`, destination.ID), first.APIKey, "request-key-006"); status != http.StatusUnprocessableEntity {
		t.Fatalf("invalid text accepted: %d", status)
	}
	if status, _ = fixture.requestWithIdempotency(t, http.MethodPost, "/v1/producer/notifications", request, first.APIKey, ""); status != http.StatusUnprocessableEntity {
		t.Fatalf("missing idempotency key accepted: %d", status)
	}
	if status, _ = fixture.requestWithKey(t, http.MethodGet, "/v1/producer/notifications/"+accepted.ID, "", second.APIKey); status != http.StatusNotFound {
		t.Fatalf("other producer read receipt: %d", status)
	}
	var count int
	if err := fixture.pool.QueryRow(context.Background(), `SELECT count(*) FROM notification_outbox`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("rejections created work: count=%d error=%v", count, err)
	}

	// Rebuild the HTTP handler and database pool as a process restart would.
	fixture.api.Close()
	restartedPool, err := pgxpool.NewWithConfig(context.Background(), fixture.pool.Config())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restartedPool.Close)
	mux := http.NewServeMux()
	Register(mux, nil, producer.New(producerdb.New(restartedPool), fixture.key, 1), fixture.key)
	restarted := httptest.NewServer(mux)
	t.Cleanup(restarted.Close)
	req, err := http.NewRequest(http.MethodGet, restarted.URL+"/v1/producer/notifications/"+accepted.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+first.APIKey)
	response, err := restarted.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	var afterRestart producer.Receipt
	if err := json.Unmarshal(data, &afterRestart); response.StatusCode != http.StatusOK || err != nil || afterRestart.ID != accepted.ID || afterRestart.Status != "accepted" {
		t.Fatalf("receipt lost after restart: %d %+v %v", response.StatusCode, afterRestart, err)
	}
}

func TestConcurrentSameIdempotencyKeyCreatesOneReceipt_AC3(t *testing.T) {
	fixture, destination := producerFixtureCapacity(t, 1)
	identity := createProducer(t, fixture, fmt.Sprintf("concurrent_%d", time.Now().UnixNano()))
	grantProducer(t, fixture, identity.ID, destination.ID)
	body := fmt.Sprintf(`{"destination_id":%q,"text":"one"}`, destination.ID)
	type result struct {
		status int
		id     string
		err    error
	}
	results := make(chan result, 8)
	var group sync.WaitGroup
	for range 8 {
		group.Add(1)
		go func() {
			defer group.Done()
			request, err := http.NewRequest(http.MethodPost, fixture.api.URL+"/v1/producer/notifications", strings.NewReader(body))
			if err != nil {
				results <- result{err: err}
				return
			}
			request.Header.Set("Authorization", "Bearer "+identity.APIKey)
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Idempotency-Key", "concurrent-key-001")
			response, err := fixture.api.Client().Do(request)
			if err != nil {
				results <- result{err: err}
				return
			}
			defer func() { _ = response.Body.Close() }()
			var receipt producer.Receipt
			err = json.NewDecoder(response.Body).Decode(&receipt)
			results <- result{status: response.StatusCode, id: receipt.ID, err: err}
		}()
	}
	group.Wait()
	close(results)
	firstID := ""
	for value := range results {
		if value.err != nil || value.status != http.StatusAccepted || value.id == "" {
			t.Fatalf("concurrent replay failed: %+v", value)
		}
		if firstID == "" {
			firstID = value.id
		} else if firstID != value.id {
			t.Fatalf("duplicate receipts: %s vs %s", firstID, value.id)
		}
	}
	var count int
	if err := fixture.pool.QueryRow(context.Background(), `SELECT count(*) FROM notification_outbox`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("concurrent replay queued %d rows: %v", count, err)
	}
}

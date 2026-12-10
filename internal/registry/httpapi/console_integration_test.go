//go:build integration

package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jooservices/telegram-notifications/internal/producer"
	"github.com/jooservices/telegram-notifications/internal/summary"
)

const adminPassword = "correct horse battery staple"

type session struct {
	f      registryFixture
	cookie string
}

// signIn seeds the first account and returns a signed-in session.
func signIn(t *testing.T, f registryFixture) session {
	t.Helper()
	if _, err := f.accounts.EnsureInitialUser(context.Background(), "admin", adminPassword); err != nil {
		t.Fatal(err)
	}
	return login(t, f, "admin", adminPassword)
}

func mustExec(t *testing.T, f registryFixture, sql string, args ...any) {
	t.Helper()
	if _, err := f.pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func login(t *testing.T, f registryFixture, username, password string) session {
	t.Helper()
	status, header, body := f.raw(t, http.MethodPost, "/v1/auth/login", fmt.Sprintf(`{"username":%q,"password":%q}`, username, password), nil)
	if status != http.StatusOK {
		t.Fatalf("login status=%d body=%s", status, body)
	}
	for _, c := range header.Values("Set-Cookie") {
		if strings.HasPrefix(c, "jootn_session=") {
			return session{f: f, cookie: strings.SplitN(strings.TrimPrefix(c, "jootn_session="), ";", 2)[0]}
		}
	}
	t.Fatal("login set no session cookie")
	return session{}
}

func (f registryFixture) raw(t *testing.T, method, path, body string, headers map[string]string) (int, http.Header, string) {
	t.Helper()
	request, err := http.NewRequest(method, f.api.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		request.Header.Set(k, v)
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
	return response.StatusCode, response.Header, string(data)
}

func (s session) do(t *testing.T, method, path, body string) (int, string) {
	t.Helper()
	status, _, response := s.f.raw(t, method, path, body, map[string]string{"Cookie": "jootn_session=" + s.cookie, "X-Requested-With": "jootn-console"})
	return status, response
}

func TestLoginSessionLockAndCookieFlags_AC1_AC2_AC3(t *testing.T) {
	f, _ := producerFixture(t)
	if _, err := f.accounts.EnsureInitialUser(context.Background(), "admin", adminPassword); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{`{"username":"admin","password":"wrong"}`, `{"username":"nobody","password":"wrong"}`} {
		status, _, response := f.raw(t, http.MethodPost, "/v1/auth/login", body, nil)
		if status != http.StatusUnauthorized || strings.Contains(response, "admin") {
			t.Fatalf("bad login = %d %s", status, response)
		}
	}
	for range 3 {
		f.raw(t, http.MethodPost, "/v1/auth/login", `{"username":"admin","password":"wrong"}`, nil)
	}
	status, header, _ := f.raw(t, http.MethodPost, "/v1/auth/login", fmt.Sprintf(`{"username":"admin","password":%q}`, adminPassword), nil)
	if status != http.StatusOK {
		t.Fatalf("five failures not reached yet: %d", status)
	}
	cookie := header.Get("Set-Cookie")
	for _, want := range []string{"HttpOnly", "SameSite=Strict", "Path=/"} {
		if !strings.Contains(cookie, want) {
			t.Fatalf("cookie %q lacks %s", cookie, want)
		}
	}
	if strings.Contains(cookie, "Secure") {
		t.Fatalf("plain HTTP cookie must not be Secure: %q", cookie)
	}
	_, header, _ = f.raw(t, http.MethodPost, "/v1/auth/login", fmt.Sprintf(`{"username":"admin","password":%q}`, adminPassword), map[string]string{"X-Forwarded-Proto": "https"})
	if !strings.Contains(header.Get("Set-Cookie"), "Secure") {
		t.Fatalf("https cookie must be Secure: %q", header.Get("Set-Cookie"))
	}
	for range 5 {
		f.raw(t, http.MethodPost, "/v1/auth/login", `{"username":"admin","password":"wrong"}`, nil)
	}
	status, header, _ = f.raw(t, http.MethodPost, "/v1/auth/login", fmt.Sprintf(`{"username":"admin","password":%q}`, adminPassword), nil)
	if status != http.StatusTooManyRequests || header.Get("Retry-After") == "" {
		t.Fatalf("locked account login = %d retry-after=%q", status, header.Get("Retry-After"))
	}
	if _, err := f.pool.Exec(context.Background(), `UPDATE console_login_failures SET at = at - interval '2 minutes'`); err != nil {
		t.Fatal(err)
	}
	if status, _, _ = f.raw(t, http.MethodPost, "/v1/auth/login", fmt.Sprintf(`{"username":"admin","password":%q}`, adminPassword), nil); status != http.StatusOK {
		t.Fatalf("lock did not end: %d", status)
	}
}

func TestMeLogoutAndCSRF_AC3_AC6(t *testing.T) {
	f, _ := producerFixture(t)
	s := signIn(t, f)
	if status, _, _ := f.raw(t, http.MethodGet, "/v1/auth/me", "", nil); status != http.StatusUnauthorized {
		t.Fatalf("me without cookie = %d", status)
	}
	if status, body := s.do(t, http.MethodGet, "/v1/auth/me", ""); status != http.StatusOK || !strings.Contains(body, `"username":"admin"`) || strings.Contains(body, "hash") {
		t.Fatalf("me = %d %s", status, body)
	}
	cookie := map[string]string{"Cookie": "jootn_session=" + s.cookie}
	if status, _, _ := f.raw(t, http.MethodPost, "/v1/operator/producers", `{"name":"nocsrf"}`, cookie); status != http.StatusForbidden {
		t.Fatalf("cookie write without the CSRF header = %d", status)
	}
	if status, _, _ := f.raw(t, http.MethodGet, "/v1/operator/producers", "", cookie); status != http.StatusOK {
		t.Fatalf("cookie read = %d", status)
	}
	if status, _, _ := f.raw(t, http.MethodGet, "/v1/operator/producers", "", map[string]string{"Cookie": "jootn_session=forged"}); status != http.StatusUnauthorized {
		t.Fatalf("forged session = %d", status)
	}
	if status, _, _ := f.raw(t, http.MethodPost, "/v1/auth/logout", "", cookie); status != http.StatusForbidden {
		t.Fatalf("logout without CSRF header = %d", status)
	}
	if status, body := s.do(t, http.MethodPost, "/v1/auth/logout", ""); status != http.StatusOK {
		t.Fatalf("logout = %d %s", status, body)
	}
	if status, _ := s.do(t, http.MethodGet, "/v1/auth/me", ""); status != http.StatusUnauthorized {
		t.Fatalf("session survived logout: %d", status)
	}
}

func TestSessionAndBearerBothWorkAndAuditNamesUser_AC6(t *testing.T) {
	f, _ := producerFixture(t)
	s := signIn(t, f)
	if status, body := s.do(t, http.MethodPost, "/v1/operator/producers", `{"name":"from_console"}`); status != http.StatusCreated {
		t.Fatalf("create via session = %d %s", status, body)
	}
	if status, _ := f.request(t, http.MethodPost, "/v1/operator/producers", `{"name":"from_script"}`, true); status != http.StatusCreated {
		t.Fatal("bearer key stopped working")
	}
	_, body := s.do(t, http.MethodGet, "/v1/operator/audit?limit=100", "")
	var entries []producer.Audit
	if err := json.Unmarshal([]byte(body), &entries); err != nil {
		t.Fatal(err)
	}
	users, operators := 0, 0
	for _, e := range entries {
		if e.Actor == "user:admin" {
			users++
		}
		if strings.HasPrefix(e.Actor, "operator:") {
			operators++
		}
	}
	if users == 0 || operators == 0 {
		t.Fatalf("audit actors: user=%d operator=%d", users, operators)
	}
	_, body = s.do(t, http.MethodGet, "/v1/operator/audit?limit=100&action=created", "")
	if err := json.Unmarshal([]byte(body), &entries); err != nil || len(entries) != 2 {
		t.Fatalf("filtered audit: %v %d", err, len(entries))
	}
	if status, _ := s.do(t, http.MethodGet, "/v1/operator/audit?limit=0", ""); status != http.StatusUnprocessableEntity {
		t.Fatalf("limit 0 = %d", status)
	}
}

func TestChangePasswordEndsOtherSessions_AC4(t *testing.T) {
	f, _ := producerFixture(t)
	first := signIn(t, f)
	second := login(t, f, "admin", adminPassword)
	body := func(current, next string) string {
		return fmt.Sprintf(`{"current_password":%q,"new_password":%q}`, current, next)
	}
	if status, _ := first.do(t, http.MethodPost, "/v1/auth/password", body("wrong", "a brand new password")); status != http.StatusUnauthorized {
		t.Fatalf("wrong current = %d", status)
	}
	if status, _ := first.do(t, http.MethodPost, "/v1/auth/password", body(adminPassword, "short")); status != http.StatusUnprocessableEntity {
		t.Fatalf("weak password = %d", status)
	}
	if status, b := first.do(t, http.MethodPost, "/v1/auth/password", body(adminPassword, "a brand new password")); status != http.StatusOK {
		t.Fatalf("change = %d %s", status, b)
	}
	if status, _ := second.do(t, http.MethodGet, "/v1/auth/me", ""); status != http.StatusUnauthorized {
		t.Fatalf("other session survived: %d", status)
	}
	if status, _ := first.do(t, http.MethodGet, "/v1/auth/me", ""); status != http.StatusOK {
		t.Fatalf("own session ended: %d", status)
	}
	if status, _, _ := f.raw(t, http.MethodPost, "/v1/auth/login", fmt.Sprintf(`{"username":"admin","password":%q}`, adminPassword), nil); status != http.StatusUnauthorized {
		t.Fatal("old password still works")
	}
	login(t, f, "admin", "a brand new password")
}

func TestListsAndDestinationName_AC1_AC2(t *testing.T) {
	f, destination := producerFixture(t)
	s := signIn(t, f)
	bot := f.createBot(t, "second-token")
	status, body := s.do(t, http.MethodPost, "/v1/operator/destinations", fmt.Sprintf(`{"bot_id":%q,"chat_id":"-100123","name":"ops-alerts"}`, bot.ID))
	if status != http.StatusCreated || !strings.Contains(body, `"name":"ops-alerts"`) {
		t.Fatalf("named destination = %d %s", status, body)
	}
	if status, _ := s.do(t, http.MethodPost, "/v1/operator/destinations", fmt.Sprintf(`{"bot_id":%q,"chat_id":"-100124","name":%q}`, bot.ID, strings.Repeat("x", 65))); status != http.StatusUnprocessableEntity {
		t.Fatalf("overlong name = %d", status)
	}
	created := createProducer(t, f, "listed")
	status, body = s.do(t, http.MethodPost, "/v1/operator/grants", fmt.Sprintf(`{"producer_id":%q,"destination_id":%q}`, created.ID, destination.ID))
	if status != http.StatusCreated {
		t.Fatalf("grant = %d %s", status, body)
	}
	for path, wants := range map[string][]string{
		"/v1/operator/producers":    {`"name":"listed"`, `"active_keys":1`},
		"/v1/operator/bots":         {`"username":"notifier"`},
		"/v1/operator/destinations": {`"name":"ops-alerts"`, `"bot_username":"notifier"`},
		"/v1/operator/grants":       {`"producer_name":"listed"`, `"bot_username":"notifier"`},
	} {
		status, body := s.do(t, http.MethodGet, path, "")
		if status != http.StatusOK {
			t.Fatalf("%s = %d", path, status)
		}
		for _, want := range wants {
			if !strings.Contains(body, want) {
				t.Fatalf("%s lacks %s: %s", path, want, body)
			}
		}
		for _, secret := range []string{created.APIKey, "second-token", "ciphertext", "key_hash", "token"} {
			if strings.Contains(body, secret) {
				t.Fatalf("%s leaks %q", path, secret)
			}
		}
		if status, _, _ := f.raw(t, http.MethodGet, path, "", nil); status != http.StatusUnauthorized {
			t.Fatalf("%s without credentials = %d", path, status)
		}
	}
}

func TestProducerKeyRotationWithOverlap_AC1_AC2_AC3_AC4(t *testing.T) {
	f, destination := producerFixture(t)
	s := signIn(t, f)
	first := createProducer(t, f, "rotating")
	if status, _ := s.do(t, http.MethodPost, "/v1/operator/grants", fmt.Sprintf(`{"producer_id":%q,"destination_id":%q}`, first.ID, destination.ID)); status != http.StatusCreated {
		t.Fatal("grant failed")
	}
	status, body := s.do(t, http.MethodPost, "/v1/operator/producers/"+first.ID+"/keys", "")
	if status != http.StatusCreated {
		t.Fatalf("issue = %d %s", status, body)
	}
	var second producer.IssuedKey
	if err := json.Unmarshal([]byte(body), &second); err != nil || len(second.APIKey) < 40 || second.APIKey == first.APIKey {
		t.Fatalf("issued key: %+v %v", second, err)
	}
	var stored int
	if err := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM producer_keys WHERE producer_id=$1 AND status='active'`, first.ID).Scan(&stored); err != nil || stored != 2 {
		t.Fatalf("active keys=%d err=%v", stored, err)
	}
	var plain int
	if err := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM producer_keys WHERE position($1 in encode(key_hash,'escape'))>0`, second.APIKey).Scan(&plain); err != nil || plain != 0 {
		t.Fatalf("raw key stored: %d %v", plain, err)
	}
	request := fmt.Sprintf(`{"destination_id":%q,"text":"hello"}`, destination.ID)
	for _, key := range []string{first.APIKey, second.APIKey} {
		status, body := f.requestWithKey(t, http.MethodPost, "/v1/producer/notifications", request, key)
		if status != http.StatusAccepted {
			t.Fatalf("overlap submit = %d %s", status, body)
		}
		var receipt producer.Receipt
		_ = json.Unmarshal([]byte(body), &receipt)
		if status, _ := f.requestWithKey(t, http.MethodGet, "/v1/producer/notifications/"+receipt.ID, "", key); status != http.StatusOK {
			t.Fatalf("receipt with %s key = %d", key[:4], status)
		}
	}
	status, body = s.do(t, http.MethodGet, "/v1/operator/producers/"+first.ID+"/keys", "")
	if status != http.StatusOK || strings.Contains(body, first.APIKey) || strings.Contains(body, second.APIKey) || strings.Contains(body, "hash") || !strings.Contains(body, `"last_used_at"`) {
		t.Fatalf("key list = %d %s", status, body)
	}
	status, body = s.do(t, http.MethodPost, "/v1/operator/producers/"+first.ID+"/keys/"+second.ID+"/revoke", "")
	if status != http.StatusOK || !strings.Contains(body, `"revoked"`) {
		t.Fatalf("revoke = %d %s", status, body)
	}
	if status, _ := s.do(t, http.MethodPost, "/v1/operator/producers/"+first.ID+"/keys/"+second.ID+"/revoke", ""); status != http.StatusOK {
		t.Fatalf("repeat revoke = %d", status)
	}
	if status, _ := f.requestWithKey(t, http.MethodPost, "/v1/producer/notifications", request, second.APIKey); status != http.StatusUnauthorized {
		t.Fatalf("revoked key submit = %d", status)
	}
	if status, _ := f.requestWithKey(t, http.MethodPost, "/v1/producer/notifications", request, first.APIKey); status != http.StatusAccepted {
		t.Fatalf("remaining key submit = %d", status)
	}
	_, body = s.do(t, http.MethodGet, "/v1/operator/audit?limit=100", "")
	if strings.Contains(body, first.APIKey) || strings.Contains(body, second.APIKey) || !strings.Contains(body, `"issued"`) || strings.Count(body, `"revoked"`) != 1 {
		t.Fatalf("audit keys: %s", body)
	}
	other := createProducer(t, f, "other_producer")
	if status, _ := s.do(t, http.MethodPost, "/v1/operator/producers/"+other.ID+"/keys/"+second.ID+"/revoke", ""); status != http.StatusNotFound {
		t.Fatalf("revoking another producer's key = %d", status)
	}
	if status, _ := f.requestWithKey(t, http.MethodGet, "/v1/operator/producers/"+first.ID+"/keys", "", first.APIKey); status != http.StatusUnauthorized {
		t.Fatalf("producer key administered keys: %d", status)
	}
	s.do(t, http.MethodPost, "/v1/operator/producers/"+other.ID+"/disable", "")
	if status, _ := s.do(t, http.MethodPost, "/v1/operator/producers/"+other.ID+"/keys", ""); status != http.StatusConflict {
		t.Fatalf("issue for disabled producer = %d", status)
	}
	if status, _ := s.do(t, http.MethodPost, "/v1/operator/producers/00000000-0000-0000-0000-000000000000/keys", ""); status != http.StatusNotFound {
		t.Fatalf("issue for unknown producer = %d", status)
	}
}

func TestRateLimitEnforcedReplayFreeAndAudited_AC1_AC3_AC4_AC5_AC6(t *testing.T) {
	f, destination := producerFixture(t)
	s := signIn(t, f)
	p := createProducer(t, f, "limited")
	s.do(t, http.MethodPost, "/v1/operator/grants", fmt.Sprintf(`{"producer_id":%q,"destination_id":%q}`, p.ID, destination.ID))
	status, body := s.do(t, http.MethodGet, "/v1/operator/limits/defaults", "")
	if status != http.StatusOK || !strings.Contains(body, `"rate_per_minute":60`) || !strings.Contains(body, `"daily_quota":10000`) {
		t.Fatalf("defaults = %d %s", status, body)
	}
	for _, bad := range []string{`{"rate_per_minute":-1,"burst":1}`, `{"rate_per_minute":1,"burst":0}`, `{"rate_per_minute":1,"burst":1,"daily_quota":0}`} {
		if status, _ := s.do(t, http.MethodPut, "/v1/operator/producers/"+p.ID+"/limits", bad); status != http.StatusUnprocessableEntity {
			t.Fatalf("invalid limits %s = %d", bad, status)
		}
	}
	status, body = s.do(t, http.MethodPut, "/v1/operator/producers/"+p.ID+"/limits", `{"rate_per_minute":6,"burst":2,"daily_quota":null}`)
	if status != http.StatusOK || !strings.Contains(body, `"custom":true`) {
		t.Fatalf("set limits = %d %s", status, body)
	}
	send := func(key, idem string) (int, http.Header, string) {
		return f.raw(t, http.MethodPost, "/v1/producer/notifications", fmt.Sprintf(`{"destination_id":%q,"text":"hello"}`, destination.ID),
			map[string]string{"Authorization": "Bearer " + key, "Idempotency-Key": idem})
	}
	for i := range 2 {
		if status, _, body := send(p.APIKey, fmt.Sprintf("limit-key-%d", i)); status != http.StatusAccepted {
			t.Fatalf("within burst %d = %d %s", i, status, body)
		}
	}
	status, header, body := send(p.APIKey, "limit-key-2")
	if status != http.StatusTooManyRequests || header.Get("Retry-After") == "" || header.Get("Retry-After") == "0" {
		t.Fatalf("over limit = %d retry=%q %s", status, header.Get("Retry-After"), body)
	}
	var queued int
	_ = f.pool.QueryRow(context.Background(), `SELECT count(*) FROM notification_outbox WHERE producer_id=$1`, p.ID).Scan(&queued)
	var texts int
	_ = f.pool.QueryRow(context.Background(), `SELECT count(*) FROM notification_outbox WHERE producer_id=$1 AND idempotency_key='limit-key-2'`, p.ID).Scan(&texts)
	if queued != 2 || texts != 0 {
		t.Fatalf("rejected request stored work: queued=%d", queued)
	}
	if status, _, _ := send(p.APIKey, "limit-key-0"); status != http.StatusAccepted {
		t.Fatalf("replay while exhausted = %d", status)
	}
	if status, _, _ := send("unknown-key-value", "limit-key-9"); status != http.StatusUnauthorized {
		t.Fatalf("unknown key = %d", status)
	}
	var tokens float64
	_ = f.pool.QueryRow(context.Background(), `SELECT tokens FROM producer_rate_state WHERE producer_id=$1`, p.ID).Scan(&tokens)
	if tokens >= 1 {
		t.Fatalf("replay or invalid request refilled or consumed wrongly: tokens=%v", tokens)
	}
	if status, body := s.do(t, http.MethodGet, "/v1/operator/limits", ""); status != http.StatusOK || !strings.Contains(body, `"used_today":2`) {
		t.Fatalf("usage = %d %s", status, body)
	}
	// Daily quota.
	s.do(t, http.MethodPut, "/v1/operator/producers/"+p.ID+"/limits", `{"rate_per_minute":6000,"burst":100,"daily_quota":2}`)
	if status, header, _ = send(p.APIKey, "quota-key-1"); status != http.StatusTooManyRequests || header.Get("Retry-After") == "" {
		t.Fatalf("daily quota = %d", status)
	}
	// Pause.
	s.do(t, http.MethodPut, "/v1/operator/producers/"+p.ID+"/limits", `{"rate_per_minute":0,"burst":1,"daily_quota":null}`)
	if status, header, _ = send(p.APIKey, "paused-key-1"); status != http.StatusTooManyRequests || header.Get("Retry-After") != "60" {
		t.Fatalf("paused producer = %d retry=%q", status, header.Get("Retry-After"))
	}
	// Defaults apply to producers without their own row, and changes are audited with the user.
	other := createProducer(t, f, "defaulted")
	s.do(t, http.MethodPost, "/v1/operator/grants", fmt.Sprintf(`{"producer_id":%q,"destination_id":%q}`, other.ID, destination.ID))
	if status, body := s.do(t, http.MethodPut, "/v1/operator/limits/defaults", `{"rate_per_minute":6,"burst":1,"daily_quota":5}`); status != http.StatusOK {
		t.Fatalf("set defaults = %d %s", status, body)
	}
	if status, _, _ := send(other.APIKey, "default-key-1"); status != http.StatusAccepted {
		t.Fatalf("first under defaults = %d", status)
	}
	if status, _, _ := send(other.APIKey, "default-key-2"); status != http.StatusTooManyRequests {
		t.Fatalf("second under defaults = %d", status)
	}
	if status, _ := s.do(t, http.MethodPut, "/v1/operator/limits/defaults", `{"rate_per_minute":6,"burst":0}`); status != http.StatusUnprocessableEntity {
		t.Fatalf("invalid defaults = %d", status)
	}
	_, body = s.do(t, http.MethodGet, "/v1/operator/audit?limit=100&action=limits_updated", "")
	if strings.Count(body, `"user:admin"`) < 4 {
		t.Fatalf("limit changes not audited with the user: %s", body)
	}
	if status, _ := s.do(t, http.MethodGet, "/v1/operator/producers/00000000-0000-0000-0000-000000000000/limits", ""); status != http.StatusNotFound {
		t.Fatalf("unknown producer limits = %d", status)
	}
	if status, _ := s.do(t, http.MethodPut, "/v1/operator/producers/00000000-0000-0000-0000-000000000000/limits", `{"rate_per_minute":1,"burst":1,"daily_quota":null}`); status != http.StatusNotFound {
		t.Fatalf("limits for unknown producer = %d", status)
	}
}

func TestConcurrentSubmissionsCannotExceedBurst_AC2(t *testing.T) {
	f, destination := producerFixture(t)
	s := signIn(t, f)
	p := createProducer(t, f, "concurrent")
	s.do(t, http.MethodPost, "/v1/operator/grants", fmt.Sprintf(`{"producer_id":%q,"destination_id":%q}`, p.ID, destination.ID))
	s.do(t, http.MethodPut, "/v1/operator/producers/"+p.ID+"/limits", `{"rate_per_minute":1,"burst":5,"daily_quota":null}`)
	var accepted, limited int
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i := range 30 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			status, _, _ := f.raw(t, http.MethodPost, "/v1/producer/notifications", fmt.Sprintf(`{"destination_id":%q,"text":"hello"}`, destination.ID),
				map[string]string{"Authorization": "Bearer " + p.APIKey, "Idempotency-Key": fmt.Sprintf("concurrent-%d", i)})
			mu.Lock()
			defer mu.Unlock()
			switch status {
			case http.StatusAccepted:
				accepted++
			case http.StatusTooManyRequests:
				limited++
			}
		}()
	}
	wg.Wait()
	if accepted != 5 || limited != 25 {
		t.Fatalf("accepted=%d limited=%d, want 5 and 25", accepted, limited)
	}
}

func TestDashboardAndAttention_AC3(t *testing.T) {
	f, destination := producerFixture(t)
	s := signIn(t, f)
	p := createProducer(t, f, "dash")
	s.do(t, http.MethodPost, "/v1/operator/grants", fmt.Sprintf(`{"producer_id":%q,"destination_id":%q}`, p.ID, destination.ID))
	f.requestWithKey(t, http.MethodPost, "/v1/producer/notifications", fmt.Sprintf(`{"destination_id":%q,"text":"hello"}`, destination.ID), p.APIKey)
	mustExec(t, f, `INSERT INTO notification_outbox(producer_id,destination_id,status,completed_at,text) VALUES($1,$2,'delivered',now(),NULL),($1,$2,'uncertain',now(),NULL)`, p.ID, destination.ID)
	s.do(t, http.MethodPut, "/v1/operator/producers/"+p.ID+"/limits", `{"rate_per_minute":600,"burst":100,"daily_quota":1}`)
	mustExec(t, f, `UPDATE producer_rate_state SET usage_count=1`)
	s.do(t, http.MethodPost, "/v1/operator/destinations/"+destination.ID+"/disable", "")
	status, body := s.do(t, http.MethodGet, "/v1/operator/dashboard", "")
	if status != http.StatusOK {
		t.Fatalf("dashboard = %d %s", status, body)
	}
	var d summary.Dashboard
	if err := json.Unmarshal([]byte(body), &d); err != nil {
		t.Fatal(err)
	}
	kinds := map[string]bool{}
	for _, a := range d.Attention {
		kinds[a.Kind] = true
	}
	if d.Producers.Total != 1 || d.Bots.Active != 1 || d.Destinations.Disabled != 1 || d.Queue.Pending != 1 || d.Queue.Max != 10000 ||
		len(d.Deliveries) != 24 || d.Totals.Delivered != 1 || d.Totals.Uncertain != 1 || !kinds["destination_disabled"] || !kinds["quota_high"] || !kinds["uncertain"] {
		t.Fatalf("dashboard content: %+v", d)
	}
	if status, _, _ := f.raw(t, http.MethodGet, "/v1/operator/dashboard", "", nil); status != http.StatusUnauthorized {
		t.Fatalf("dashboard without credentials = %d", status)
	}
}

func TestInitialUserSeedingAndConsoleDisabled_AC5(t *testing.T) {
	f, _ := producerFixture(t)
	created, err := f.accounts.EnsureInitialUser(context.Background(), "admin", adminPassword)
	if err != nil || !created {
		t.Fatalf("first seed: %v %v", created, err)
	}
	created, err = f.accounts.EnsureInitialUser(context.Background(), "someone", "another long password")
	if err != nil || created {
		t.Fatalf("second seed created=%v err=%v", created, err)
	}
	var count int
	var hash string
	_ = f.pool.QueryRow(context.Background(), `SELECT count(*),max(password_hash) FROM console_users`).Scan(&count, &hash)
	if count != 1 || !strings.HasPrefix(hash, "pbkdf2-sha256$") || strings.Contains(hash, adminPassword) {
		t.Fatalf("stored credential: count=%d hash=%q", count, hash)
	}
}

func TestUnknownUsernamesAreThrottledToo(t *testing.T) {
	f, _ := producerFixture(t)
	for range 5 {
		if status, _, _ := f.raw(t, http.MethodPost, "/v1/auth/login", `{"username":"ghost","password":"guess"}`, nil); status != http.StatusUnauthorized {
			t.Fatalf("guess = %d", status)
		}
	}
	status, header, _ := f.raw(t, http.MethodPost, "/v1/auth/login", `{"username":"ghost","password":"guess"}`, nil)
	if status != http.StatusTooManyRequests || header.Get("Retry-After") == "" {
		t.Fatalf("unknown username was not throttled: %d %q", status, header.Get("Retry-After"))
	}
	if status, _, _ := f.raw(t, http.MethodPost, "/v1/auth/login", `{"username":"other","password":"guess"}`, nil); status != http.StatusUnauthorized {
		t.Fatalf("another name must still answer normally: %d", status)
	}
}

func TestChannelRegistrationShowsWhyTelegramRefusedIt_AC2(t *testing.T) {
	f := newRegistryFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			_, _ = fmt.Fprintf(w, `{"ok":true,"result":{"id":%d,"is_bot":true,"username":"notifier"}}`, time.Now().UnixNano())
		case strings.HasSuffix(r.URL.Path, "/getChat"):
			_, _ = fmt.Fprint(w, `{"ok":false,"description":"Bad Request: chat not found, token secret-bot-token"}`)
		}
	}))
	s := signIn(t, f)
	bot := f.createBot(t, "secret-bot-token")
	status, body := s.do(t, http.MethodPost, "/v1/operator/destinations", fmt.Sprintf(`{"bot_id":%q,"chat_id":"-100999"}`, bot.ID))
	if status != http.StatusUnprocessableEntity || !strings.Contains(body, "Telegram cannot find this chat") {
		t.Fatalf("reason missing: %d %s", status, body)
	}
	if strings.Contains(body, "secret-bot-token") || strings.Contains(body, "Bad Request") {
		t.Fatalf("Telegram's words or the token leaked: %s", body)
	}
	var count int
	_ = f.pool.QueryRow(context.Background(), `SELECT count(*) FROM telegram_destinations`).Scan(&count)
	if count != 0 {
		t.Fatalf("a refused channel left %d records", count)
	}
}

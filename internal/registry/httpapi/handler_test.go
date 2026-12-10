package httpapi

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jooservices/telegram-notifications/internal/console"
	"github.com/jooservices/telegram-notifications/internal/producer"
	"github.com/jooservices/telegram-notifications/internal/registry"
)

func TestOperatorRoutesRejectBadCredentialsAndRequests(t *testing.T) {
	mux := http.NewServeMux()
	Register(mux, registry.New(nil, nil, nil), nil, "test-only-operator-key-with-32-characters")
	for _, tc := range []struct {
		method, path, body, contentType, authorization string
		status                                         int
	}{
		{"GET", "/v1/operator/bots/00000000-0000-0000-0000-000000000000", "", "", "Bearer wrong", 401},
		{"POST", "/v1/operator/bots", `{}`, "text/plain", "Bearer test-only-operator-key-with-32-characters", 415},
		{"POST", "/v1/operator/bots", `{`, "application/json", "Bearer test-only-operator-key-with-32-characters", 400},
		{"POST", "/v1/operator/bots", `{"token":"x","other":1}`, "application/json", "Bearer test-only-operator-key-with-32-characters", 400},
		{"POST", "/v1/operator/bots", `{} {}`, "application/json", "Bearer test-only-operator-key-with-32-characters", 400},
		{"POST", "/v1/operator/bots/invalid/rotate", `{}`, "application/json", "Bearer test-only-operator-key-with-32-characters", 400},
		{"POST", "/v1/operator/bots/00000000-0000-0000-0000-000000000000/rotate", `{`, "application/json", "Bearer test-only-operator-key-with-32-characters", 400},
		{"POST", "/v1/operator/bots/invalid/disable", "", "", "Bearer test-only-operator-key-with-32-characters", 400},
		{"GET", "/v1/operator/bots/invalid", "", "", "Bearer test-only-operator-key-with-32-characters", 400},
		{"POST", "/v1/operator/destinations", `{`, "application/json", "Bearer test-only-operator-key-with-32-characters", 400},
		{"POST", "/v1/operator/destinations", `{"bot_id":"invalid","chat_id":"1"}`, "application/json", "Bearer test-only-operator-key-with-32-characters", 400},
		{"GET", "/v1/operator/destinations/invalid", "", "", "Bearer test-only-operator-key-with-32-characters", 400},
		{"POST", "/v1/operator/destinations/invalid/disable", "", "", "Bearer test-only-operator-key-with-32-characters", 400},
		{"POST", "/v1/operator/destinations/invalid/validate", "", "", "Bearer test-only-operator-key-with-32-characters", 400},
	} {
		request := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		if tc.contentType != "" {
			request.Header.Set("Content-Type", tc.contentType)
		}
		request.Header.Set("Authorization", tc.authorization)
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, request)
		if response.Code != tc.status {
			t.Errorf("%s %s returned %d, want %d", tc.method, tc.path, response.Code, tc.status)
		}
	}
}

func TestOperatorErrorMappingNeverLeaksInternalDetails(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
	}{
		{registry.ErrInvalidBot, 422},
		{registry.ErrInvalidDestination, 422},
		{registry.ErrNotFound, 404},
		{registry.ErrInactive, 409},
		{registry.ErrChanged, 409},
		{registry.ErrDuplicate, 409},
		{registry.ErrValidationUnavailable, 503},
		{producer.ErrInvalid, 422},
		{producer.ErrUnauthenticated, 401},
		{producer.ErrForbidden, 403},
		{producer.ErrNotFound, 404},
		{producer.ErrDuplicate, 409},
		{errors.New("database secret detail"), 500},
	} {
		response := httptest.NewRecorder()
		respondFailure(response, tc.err)
		if response.Code != tc.status || strings.Contains(response.Body.String(), "database secret detail") {
			t.Errorf("unsafe error mapping: status=%d body=%q", response.Code, response.Body.String())
		}
	}
}

func TestProducerRoutesRejectMalformedRequestsBeforeStore(t *testing.T) {
	mux := http.NewServeMux()
	Register(mux, registry.New(nil, nil, nil), nil, "test-only-operator-key-with-32-characters")
	for _, tc := range []struct {
		method, path, body, key string
		status                  int
	}{
		{"POST", "/v1/operator/producers", "{", "test-only-operator-key-with-32-characters", 400},
		{"GET", "/v1/operator/producers/invalid", "", "test-only-operator-key-with-32-characters", 400},
		{"POST", "/v1/operator/producers/invalid/disable", "", "test-only-operator-key-with-32-characters", 400},
		{"POST", "/v1/operator/grants", "{", "test-only-operator-key-with-32-characters", 400},
		{"POST", "/v1/operator/grants", `{"producer_id":"invalid","destination_id":"invalid"}`, "test-only-operator-key-with-32-characters", 400},
		{"GET", "/v1/operator/grants/invalid", "", "test-only-operator-key-with-32-characters", 400},
		{"POST", "/v1/operator/grants/invalid/revoke", "", "test-only-operator-key-with-32-characters", 400},
		{"GET", "/v1/operator/audit?limit=not-a-number", "", "test-only-operator-key-with-32-characters", 400},
		{"POST", "/v1/producer/notifications", "{", "producer-key", 400},
		{"POST", "/v1/producer/notifications", `{"destination_id":"invalid","text":"hello"}`, "producer-key", 400},
		{"GET", "/v1/producer/notifications/invalid", "", "producer-key", 400},
	} {
		request := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		if tc.body != "" {
			request.Header.Set("Content-Type", "application/json")
		}
		request.Header.Set("Authorization", "Bearer "+tc.key)
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, request)
		if response.Code != tc.status {
			t.Errorf("%s %s: got %d want %d", tc.method, tc.path, response.Code, tc.status)
		}
	}
}

func TestOperatorAcceptsJSONCharsetWithoutLooseParsing(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/v1/operator/bots", strings.NewReader(`{"token":"value"}`))
	request.Header.Set("Content-Type", "application/json; charset=utf-8")
	var input struct {
		Token string `json:"token"`
	}
	if !decode(httptest.NewRecorder(), request, &input) || input.Token != "value" {
		t.Fatal("valid JSON with charset was rejected")
	}
}

func TestOperatorAcceptsMixedCaseUUID(t *testing.T) {
	if !idPattern.MatchString("AAAAAAAA-aaaa-4AAA-8aaa-AAAAAAAAAAAA") || idPattern.MatchString("not-a-uuid") {
		t.Fatal("operator UUID validation rejected a valid mixed-case UUID or accepted an invalid one")
	}
}

const operatorBearer = "Bearer test-only-operator-key-with-32-characters"
const nilID = "00000000-0000-0000-0000-000000000000"

func call(mux *http.ServeMux, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		request.Header.Set(k, v)
	}
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, request)
	return recorder
}

func TestConsoleRoutesWithoutAConsoleAreRefused(t *testing.T) {
	mux := http.NewServeMux()
	Register(mux, registry.New(nil, nil, nil), nil, "test-only-operator-key-with-32-characters")
	if r := call(mux, "POST", "/v1/auth/login", `{"username":"a","password":"b"}`, nil); r.Code != http.StatusNotFound {
		t.Fatalf("login without console = %d", r.Code)
	}
	for _, tc := range []struct{ method, path string }{{"GET", "/v1/auth/me"}, {"POST", "/v1/auth/logout"}, {"POST", "/v1/auth/password"}} {
		if r := call(mux, tc.method, tc.path, "", nil); r.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s without console = %d", tc.method, tc.path, r.Code)
		}
	}
	if r := call(mux, "GET", "/v1/operator/dashboard", "", map[string]string{"Authorization": operatorBearer}); r.Code != http.StatusNotFound {
		t.Fatalf("dashboard without a reader = %d", r.Code)
	}
	if r := call(mux, "GET", "/v1/operator/bots", "", map[string]string{"Cookie": "jootn_session=x"}); r.Code != http.StatusUnauthorized {
		t.Fatalf("cookie without console = %d", r.Code)
	}
}

func TestKeyLimitAndAuthRoutesRejectMalformedInput(t *testing.T) {
	mux := http.NewServeMux()
	Register(mux, registry.New(nil, nil, nil), nil, "test-only-operator-key-with-32-characters")
	auth := map[string]string{"Authorization": operatorBearer}
	for _, tc := range []struct{ method, path, body string }{
		{"POST", "/v1/operator/producers/invalid/keys", ""},
		{"GET", "/v1/operator/producers/invalid/keys", ""},
		{"POST", "/v1/operator/producers/invalid/keys/" + nilID + "/revoke", ""},
		{"POST", "/v1/operator/producers/" + nilID + "/keys/invalid/revoke", ""},
		{"GET", "/v1/operator/producers/invalid/limits", ""},
		{"PUT", "/v1/operator/producers/invalid/limits", `{"rate_per_minute":1,"burst":1}`},
		{"PUT", "/v1/operator/producers/" + nilID + "/limits", `{`},
		{"PUT", "/v1/operator/producers/" + nilID + "/limits", `{"rate_per_minute":1,"burst":1,"extra":true}`},
		{"PUT", "/v1/operator/limits/defaults", `{`},
	} {
		if r := call(mux, tc.method, tc.path, tc.body, auth); r.Code != http.StatusBadRequest {
			t.Fatalf("%s %s = %d %s", tc.method, tc.path, r.Code, r.Body.String())
		}
	}
}

func TestAuthRoutesRejectBadBodiesAndUnauthenticatedCalls(t *testing.T) {
	mux := http.NewServeMux()
	accounts := console.New(unauthenticatedStore{}, 10)
	Register(mux, registry.New(nil, nil, nil), nil, "test-only-operator-key-with-32-characters", WithConsole(accounts))
	if r := call(mux, "POST", "/v1/auth/login", `{`, nil); r.Code != http.StatusBadRequest {
		t.Fatalf("malformed login = %d", r.Code)
	}
	cookie := map[string]string{"Cookie": "jootn_session=forged", "X-Requested-With": "jootn-console"}
	for _, tc := range []struct{ method, path string }{{"POST", "/v1/auth/logout"}, {"POST", "/v1/auth/password"}, {"GET", "/v1/auth/me"}} {
		if r := call(mux, tc.method, tc.path, `{}`, cookie); r.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s with a forged session = %d", tc.method, tc.path, r.Code)
		}
	}
}

func TestSignedInUserSeesStoreFailuresAndBadBodies(t *testing.T) {
	mux := http.NewServeMux()
	store := &sessionStore{}
	Register(mux, registry.New(nil, nil, nil), nil, "test-only-operator-key-with-32-characters", WithConsole(console.New(store, 10)))
	cookie := map[string]string{"Cookie": "jootn_session=any", "X-Requested-With": "jootn-console"}
	if r := call(mux, "POST", "/v1/auth/password", `{`, cookie); r.Code != http.StatusBadRequest {
		t.Fatalf("malformed password body = %d", r.Code)
	}
	store.deleteErr = errors.New("db down")
	if r := call(mux, "POST", "/v1/auth/logout", "", cookie); r.Code != http.StatusInternalServerError {
		t.Fatalf("logout store failure = %d", r.Code)
	}
}

func TestLimitsBodiesMustBeComplete(t *testing.T) {
	mux := http.NewServeMux()
	Register(mux, registry.New(nil, nil, nil), nil, "test-only-operator-key-with-32-characters")
	auth := map[string]string{"Authorization": operatorBearer}
	for path, method := range map[string]string{"/v1/operator/producers/" + nilID + "/limits": "PUT", "/v1/operator/limits/defaults": "PUT"} {
		for _, body := range []string{`{}`, `{"burst":1,"daily_quota":null}`, `{"rate_per_minute":1,"daily_quota":null}`, `{"rate_per_minute":1,"burst":1}`} {
			if r := call(mux, method, path, body, auth); r.Code != http.StatusUnprocessableEntity {
				t.Errorf("%s %s with %s = %d %s", method, path, body, r.Code, r.Body.String())
			}
		}
		if r := call(mux, method, path, `{"rate_per_minute":1,"burst":1,"daily_quota":"many"}`, auth); r.Code != http.StatusBadRequest {
			t.Errorf("%s %s with a text quota = %d", method, path, r.Code)
		}
	}
}

package httpapi

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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

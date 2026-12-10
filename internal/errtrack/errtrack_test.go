package errtrack

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/getsentry/sentry-go"
	"github.com/jackc/pgx/v5/pgconn"
)

type recorder struct {
	mu     sync.Mutex
	events []*sentry.Event
}

func (r *recorder) Configure(sentry.ClientOptions) {}
func (r *recorder) SendEvent(e *sentry.Event) {
	r.mu.Lock()
	r.events = append(r.events, e)
	r.mu.Unlock()
}
func (r *recorder) Flush(time.Duration) bool              { return true }
func (r *recorder) FlushWithContext(context.Context) bool { return true }
func (r *recorder) Close()                                {}
func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.events)
}
func (r *recorder) last() *sentry.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.events[len(r.events)-1]
}

func start(t *testing.T, component string) *recorder {
	t.Helper()
	rec := &recorder{}
	if _, err := Init(Options{DSN: "https://public@sentry.example.test/1", Environment: "test", Release: "abc123", Component: component, SampleRate: 1, Transport: rec}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { enabled = false })
	return rec
}

func TestFromEnv(t *testing.T) {
	for _, key := range []string{"TELEGRAM_NOTIFICATIONS_SENTRY_DSN", "SENTRY_ENVIRONMENT", "SENTRY_SAMPLE_RATE", "REQUIRE_SENTRY"} {
		t.Setenv(key, "")
	}
	o, err := FromEnv("api")
	if err != nil || o.DSN != "" || o.Environment != "production" || o.SampleRate != 1 || o.Require || o.Component != "api" || o.Release == "" {
		t.Fatalf("defaults: %+v %v", o, err)
	}
	t.Setenv("TELEGRAM_NOTIFICATIONS_SENTRY_DSN", " https://k@s.example/2 ")
	t.Setenv("SENTRY_ENVIRONMENT", "staging")
	t.Setenv("SENTRY_SAMPLE_RATE", "0.25")
	t.Setenv("REQUIRE_SENTRY", "TRUE")
	o, err = FromEnv("worker")
	if err != nil || o.DSN != "https://k@s.example/2" || o.Environment != "staging" || o.SampleRate != 0.25 || !o.Require {
		t.Fatalf("overrides: %+v %v", o, err)
	}
	t.Setenv("REQUIRE_SENTRY", "false")
	if o, _ := FromEnv("x"); o.Require {
		t.Fatal("false must not require")
	}
	for _, bad := range []string{"abc", "-1", "1.5"} {
		t.Setenv("SENTRY_SAMPLE_RATE", bad)
		if _, err := FromEnv("x"); err == nil || !strings.Contains(err.Error(), "SENTRY_SAMPLE_RATE") {
			t.Fatalf("sample rate %q accepted: %v", bad, err)
		}
	}
	t.Setenv("SENTRY_SAMPLE_RATE", "")
	t.Setenv("REQUIRE_SENTRY", "maybe")
	if _, err := FromEnv("x"); err == nil || !strings.Contains(err.Error(), "REQUIRE_SENTRY") {
		t.Fatalf("require flag accepted: %v", err)
	}
}

func TestReleaseIsTheShortRevisionOrDev(t *testing.T) {
	original := buildInfo
	t.Cleanup(func() { buildInfo = original })
	buildInfo = func() (*debug.BuildInfo, bool) {
		return &debug.BuildInfo{Settings: []debug.BuildSetting{{Key: "vcs.revision", Value: "0123456789abcdef0123"}}}, true
	}
	if got := release(); got != "0123456789ab" {
		t.Fatalf("release = %q", got)
	}
	buildInfo = func() (*debug.BuildInfo, bool) {
		return &debug.BuildInfo{Settings: []debug.BuildSetting{{Key: "vcs.revision", Value: "short"}}}, true
	}
	if got := release(); got != "dev" {
		t.Fatalf("a malformed revision must give dev, got %q", got)
	}
	buildInfo = func() (*debug.BuildInfo, bool) { return nil, false }
	if got := release(); got != "dev" {
		t.Fatalf("no build info must give dev, got %q", got)
	}
}

func TestStartAppliesTheProductionRule(t *testing.T) {
	t.Cleanup(func() { enabled = false })
	for _, key := range []string{"TELEGRAM_NOTIFICATIONS_SENTRY_DSN", "SENTRY_ENVIRONMENT", "SENTRY_SAMPLE_RATE", "REQUIRE_SENTRY"} {
		t.Setenv(key, "")
	}
	if flush, err := Start("api"); err != nil || Enabled() {
		t.Fatalf("no DSN, not required: enabled=%v err=%v", Enabled(), err)
	} else {
		flush()
	}
	t.Setenv("REQUIRE_SENTRY", "true")
	if _, err := Start("api"); err == nil || !strings.Contains(err.Error(), "REQUIRE_SENTRY") {
		t.Fatalf("a required DSN that is missing must stop the command: %v", err)
	}
	t.Setenv("TELEGRAM_NOTIFICATIONS_SENTRY_DSN", "not a dsn")
	if _, err := Start("api"); err == nil || Enabled() {
		t.Fatalf("a required DSN that is unusable must stop the command: %v", err)
	}
	t.Setenv("REQUIRE_SENTRY", "false")
	if flush, err := Start("api"); err != nil || Enabled() {
		t.Fatalf("an unusable DSN must not stop a command that does not require it: %v", err)
	} else {
		flush()
	}
	t.Setenv("SENTRY_SAMPLE_RATE", "9")
	if _, err := Start("api"); err == nil {
		t.Fatal("a bad sample rate must be reported")
	}
	t.Setenv("SENTRY_SAMPLE_RATE", "")
	t.Setenv("TELEGRAM_NOTIFICATIONS_SENTRY_DSN", "https://public@127.0.0.1:1/1")
	flush, err := Start("api")
	if err != nil || !Enabled() {
		t.Fatalf("a valid DSN must enable reporting: %v", err)
	}
	flush()
}

func TestNothingStartedMeansNothingToFlush(t *testing.T) {
	noFlush()
}

func TestDisabledWithoutDSNIsANoOp(t *testing.T) {
	flush, err := Init(Options{})
	if err != nil || Enabled() {
		t.Fatalf("Init without DSN: enabled=%v err=%v", Enabled(), err)
	}
	flush()
	CaptureError(errors.New("x"), nil)
	CaptureMessage("m", []string{"f"}, nil)
	CapturePanic("boom", nil)
	rec := httptest.NewRecorder()
	Handler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("handled even when disabled") })).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != 500 {
		t.Fatalf("a panic must still answer 500: %d", rec.Code)
	}
}

func TestErrorsPanicsAndMessagesAreSentWithComponentAndRelease_AC1(t *testing.T) {
	rec := start(t, "worker")
	CaptureError(errors.New("claim failed"), map[string]string{"step": "claim"})
	CaptureError(nil, nil)
	CapturePanic("boom", nil)
	CapturePanic(errors.New("typed panic"), nil)
	CapturePanic(nil, nil)
	CaptureMessage("odd state", []string{"odd"}, nil)
	if got := rec.count(); got != 4 {
		t.Fatalf("events = %d, want 4", got)
	}
	e := rec.last()
	if e.Tags["component"] != "worker" || e.Release != "abc123" || e.Environment != "test" {
		t.Fatalf("event metadata: tags=%v release=%q env=%q", e.Tags, e.Release, e.Environment)
	}
}

func TestEventsCarryNoSecretOrMessageText_AC2(t *testing.T) {
	rec := start(t, "api")
	secrets := []string{"123456789:AAEhBP0av28vPCLtSfreSsdaCl-lyfPtjD0xx", "Bearer sk-live-abc", "dGhpcy1pcy1hLXNlY3JldC1wcm9kdWNlci1rZXktMTIzNDU2Nzg5MA", "hunter2hunter2", "postgres://svc:pa55word@10.0.0.1/db"}
	CaptureError(errors.New("send failed for token "+secrets[0]+" with "+secrets[1]+" key "+secrets[2]+" password="+secrets[3]+" at "+secrets[4]), map[string]string{"note": "Bearer " + secrets[2]})
	event := rec.last()
	event.Request = &sentry.Request{Cookies: "jootn_session=abc", Headers: map[string]string{"Authorization": "Bearer x"}, Data: "text of a notification"}
	event.User = sentry.User{Email: "a@b.c"}
	event.Breadcrumbs = []*sentry.Breadcrumb{{Message: "text of a notification"}}
	event.Contexts = map[string]sentry.Context{"x": {"text": "text of a notification"}}
	event.ServerName = "host"
	Scrub(event)
	dump := event.Message + event.ServerName + event.Tags["note"]
	for _, ex := range event.Exception {
		dump += ex.Value
	}
	for _, secret := range secrets {
		if strings.Contains(dump, secret) || strings.Contains(dump, strings.TrimPrefix(secret, "Bearer ")) && strings.HasPrefix(secret, "Bearer") {
			t.Fatalf("secret %q survived scrubbing: %s", secret, dump)
		}
	}
	if event.Request != nil || event.User.Email != "" || event.Breadcrumbs != nil || event.Contexts != nil || event.ServerName != "" {
		t.Fatalf("request data survived: %+v", event)
	}
}

func TestHandlerReportsOnlyUnexpectedFailures_AC1_AC5(t *testing.T) {
	rec := start(t, "api")
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/ok", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("fine")) })
	for status, name := range map[int]string{401: "unauthorized", 422: "invalid", 429: "limited", 503: "queue full", 404: "missing", 202: "accepted"} {
		status := status
		mux.HandleFunc("GET /v1/status/"+name, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) })
	}
	mux.HandleFunc("GET /v1/broken", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) })
	mux.HandleFunc("GET /v1/panic", func(http.ResponseWriter, *http.Request) { panic("handler exploded for user data 42") })
	mux.HandleFunc("GET /v1/panic-late", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		panic("after output")
	})
	mux.HandleFunc("GET /v1/abort", func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })
	handler := Handler(mux)
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", path+"?secret=1", nil))
		return w
	}
	for _, path := range []string{"/v1/ok", "/v1/status/unauthorized", "/v1/status/invalid", "/v1/status/limited", "/v1/status/queue full", "/v1/status/missing", "/v1/status/accepted", "/nowhere"} {
		get(strings.ReplaceAll(path, " ", "%20"))
	}
	if rec.count() != 0 {
		t.Fatalf("expected outcomes were reported: %d events", rec.count())
	}
	if w := get("/v1/broken"); w.Code != 500 || rec.count() != 1 {
		t.Fatalf("a 500 must be reported once: code=%d events=%d", w.Code, rec.count())
	}
	if rec.last().Tags["route"] != "GET /v1/broken" || strings.Contains(rec.last().Message, "secret") {
		t.Fatalf("an event names the route pattern only: %+v", rec.last().Tags)
	}
	if w := get("/v1/panic"); w.Code != 500 || !strings.Contains(w.Body.String(), "internal error") || rec.count() != 2 {
		t.Fatalf("a panic must answer 500 and be reported: %d %q events=%d", w.Code, w.Body.String(), rec.count())
	}
	if w := get("/v1/panic-late"); w.Code != 202 || rec.count() != 3 {
		t.Fatalf("a panic after output is reported and cannot rewrite the answer: %d events=%d", w.Code, rec.count())
	}
	func() {
		defer func() {
			if recover() != http.ErrAbortHandler {
				t.Fatal("an aborted handler must keep aborting")
			}
		}()
		get("/v1/abort")
	}()
	if rec.count() != 3 {
		t.Fatal("an aborted connection is not an error")
	}
	if w := get("/nowhere"); w.Code != 404 {
		t.Fatalf("unmatched route: %d", w.Code)
	}
}

func TestSentryBeingDownNeverDelaysShutdownBeyondTheBound_AC4(t *testing.T) {
	stuck := make(chan struct{})
	defer close(stuck)
	originalWait, originalTimeout := waitForEvents, flushTimeout
	waitForEvents = func(time.Duration) { <-stuck }
	flushTimeout = 100 * time.Millisecond
	t.Cleanup(func() { waitForEvents, flushTimeout = originalWait, originalTimeout; enabled = false })
	flush, err := Init(Options{DSN: "https://public@sentry.example.test/1", Component: "api", SampleRate: 1, Transport: &recorder{}})
	if err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	flush()
	if took := time.Since(began); took > time.Second {
		t.Fatalf("flush blocked for %s although the transport never returns", took)
	}
}

func TestFlushReturnsAsSoonAsTheTransportIsDone(t *testing.T) {
	rec := &recorder{}
	flush, err := Init(Options{DSN: "https://public@sentry.example.test/1", Component: "api", SampleRate: 1, Transport: rec})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { enabled = false })
	began := time.Now()
	flush()
	if time.Since(began) > time.Second {
		t.Fatal("flush waited although nothing was pending")
	}
}

func TestWriteHeaderIsRecordedOnce(t *testing.T) {
	w := &statusWriter{ResponseWriter: httptest.NewRecorder(), status: 200}
	w.WriteHeader(201)
	w.WriteHeader(500)
	if w.status != 201 {
		t.Fatalf("status = %d, the first one wins", w.status)
	}
}

func serialized(e *sentry.Event) string {
	var out strings.Builder
	out.WriteString(e.Message)
	for _, ex := range e.Exception {
		out.WriteString(ex.Type + " " + ex.Value + " ")
	}
	for k, v := range e.Tags {
		out.WriteString(k + "=" + v + " ")
	}
	return out.String()
}

func TestNotificationTextCannotReachSentryThroughAPanicOrADatabaseError_AC2(t *testing.T) {
	rec := start(t, "api")
	const sentinel = "the owner's private message 8841"
	CapturePanic(sentinel, nil)
	CapturePanic(struct{ Text string }{sentinel}, nil)
	CapturePanic(errors.New("wrapped: "+sentinel), nil)
	CapturePanic(fmt.Errorf("sending %q failed", sentinel), nil)
	CaptureError(fmt.Errorf("storing: %w", &pgconn.PgError{Code: "23514", ConstraintName: "notification_outbox_text_check", TableName: "notification_outbox", Detail: "Failing row contains (" + sentinel + ")", Message: "check constraint"}), nil)
	if rec.count() != 5 {
		t.Fatalf("events = %d", rec.count())
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	for _, e := range rec.events {
		if strings.Contains(serialized(e), "8841") || strings.Contains(serialized(e), "private") {
			t.Fatalf("notification text reached an event: %s", serialized(e))
		}
	}
	if got := serialized(rec.events[4]); !strings.Contains(got, "postgres error 23514") || !strings.Contains(got, "notification_outbox_text_check") {
		t.Fatalf("the database error lost its code or constraint: %s", got)
	}
	if got := serialized(rec.events[0]); !strings.Contains(got, "type string") {
		t.Fatalf("a panic value is reported by its type: %s", got)
	}
}

func TestARuntimeErrorPanicKeepsItsMessage(t *testing.T) {
	rec := start(t, "api")
	var empty []int
	func() {
		defer func() { CapturePanic(recover(), nil) }()
		_ = empty[3]
	}()
	if got := serialized(rec.last()); !strings.Contains(got, "index out of range") {
		t.Fatalf("a runtime error is composed by the runtime and is reported as it is: %s", got)
	}
}

func TestAPanicGetsOneFlushWindowNotTwo(t *testing.T) {
	stuck := make(chan struct{})
	defer close(stuck)
	originalWait, originalTimeout := waitForEvents, flushTimeout
	waitForEvents = func(time.Duration) { <-stuck }
	flushTimeout = 150 * time.Millisecond
	t.Cleanup(func() { waitForEvents, flushTimeout = originalWait, originalTimeout; enabled = false })
	flushAtExit, err := Init(Options{DSN: "https://public@sentry.example.test/1", Component: "api", SampleRate: 1, Transport: &recorder{}})
	if err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	func() {
		defer func() { _ = recover() }()
		defer flushAtExit() // the command's own deferred flush, run while the panic unwinds
		defer Recover()
		panic("boom")
	}()
	if took := time.Since(began); took > 250*time.Millisecond {
		t.Fatalf("a panic waited %s: two flush windows of 150ms ran one after the other", took)
	}
}

func TestRecoverReportsFlushesAndPanicsAgain(t *testing.T) {
	rec := start(t, "retention")
	func() {
		defer func() {
			if recover() != "boom" {
				t.Fatal("the original panic value must come out again")
			}
		}()
		defer Recover()
		panic("boom")
	}()
	if rec.count() != 1 {
		t.Fatalf("events = %d", rec.count())
	}
	Recover() // no panic in flight: nothing happens
	if rec.count() != 1 {
		t.Fatal("Recover reported without a panic")
	}
}

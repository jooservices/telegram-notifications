// Package errtrack sends unexpected errors and panics to Sentry. It is off unless a DSN is configured, scrubs
// everything that could carry a secret or message text before an event leaves the process, and never makes the
// service depend on Sentry being reachable: every call is a no-op when disabled and every wait is bounded.
// It is adapted from the Speedtest package of the same name.
package errtrack

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"regexp"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/getsentry/sentry-go"
	"github.com/jackc/pgx/v5/pgconn"
)

// Options configures error tracking.
type Options struct {
	DSN         string
	Environment string
	Release     string
	// Component is api, worker or retention; it is a tag on every event.
	Component  string
	SampleRate float64
	// Require makes a missing or unusable DSN an error: production must never run without error reporting.
	Require bool
	// Transport replaces the network transport (tests).
	Transport sentry.Transport
}

// FromEnv reads TELEGRAM_NOTIFICATIONS_SENTRY_DSN, SENTRY_ENVIRONMENT (default production), SENTRY_SAMPLE_RATE
// (0 to 1, default 1) and REQUIRE_SENTRY (true or false, default false).
func FromEnv(component string) (Options, error) {
	o := Options{
		DSN:         strings.TrimSpace(os.Getenv("TELEGRAM_NOTIFICATIONS_SENTRY_DSN")),
		Environment: "production",
		Release:     release(),
		Component:   component,
		SampleRate:  1,
	}
	if environment := strings.TrimSpace(os.Getenv("SENTRY_ENVIRONMENT")); environment != "" {
		o.Environment = environment
	}
	if raw := strings.TrimSpace(os.Getenv("SENTRY_SAMPLE_RATE")); raw != "" {
		rate, err := strconv.ParseFloat(raw, 64)
		if err != nil || rate < 0 || rate > 1 {
			return o, errors.New("SENTRY_SAMPLE_RATE must be a number from 0 to 1")
		}
		o.SampleRate = rate
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("REQUIRE_SENTRY"))) {
	case "", "false":
	case "true":
		o.Require = true
	default:
		return o, errors.New("REQUIRE_SENTRY must be true or false")
	}
	return o, nil
}

// buildInfo is a variable so a test can supply a version-controlled build, which a test binary is not.
var buildInfo = debug.ReadBuildInfo

// release is the short source revision the binary was built from, or "dev" when the build carries none.
func release() string {
	info, ok := buildInfo()
	if ok {
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" && len(setting.Value) >= 12 {
				return setting.Value[:12]
			}
		}
	}
	return "dev"
}

// noFlush is what a command gets when nothing was started, so shutdown code can always call it.
var noFlush = func() {}

var (
	enabled      bool
	flushTimeout = 2 * time.Second
)

// Start configures error tracking for one command from the environment. The returned function waits, at most two
// seconds, for pending events; call it last on shutdown. Without a DSN it does nothing, unless REQUIRE_SENTRY is
// true, which makes a missing or unusable DSN an error that must stop the command.
func Start(component string) (func(), error) {
	options, err := FromEnv(component)
	if err != nil {
		return noFlush, err
	}
	flush, err := Init(options)
	if err != nil {
		if options.Require {
			return noFlush, err
		}
		log.Print(err)
	}
	return flush, nil
}

// Init starts error tracking with explicit options.
func Init(o Options) (func(), error) {
	enabled = false
	flushed = sync.Once{}
	if o.DSN == "" {
		if o.Require {
			return noFlush, errors.New("REQUIRE_SENTRY is true but TELEGRAM_NOTIFICATIONS_SENTRY_DSN is not set")
		}
		return noFlush, nil
	}
	err := sentry.Init(sentry.ClientOptions{
		Dsn:              o.DSN,
		Environment:      o.Environment,
		Release:          o.Release,
		SampleRate:       o.SampleRate,
		AttachStacktrace: true,
		Transport:        o.Transport,
		BeforeSend:       func(event *sentry.Event, _ *sentry.EventHint) *sentry.Event { return Scrub(event) },
	})
	if err != nil {
		return noFlush, fmt.Errorf("error tracking is off: invalid Sentry DSN: %w", err)
	}
	sentry.ConfigureScope(func(scope *sentry.Scope) { scope.SetTag("component", o.Component) })
	enabled = true
	return flush, nil
}

// waitForEvents is a variable so a test can simulate a transport that never returns, which the library's own
// timeout would otherwise hide.
var waitForEvents = func(timeout time.Duration) { sentry.Flush(timeout) }

// flushed makes the flush happen once per Init: a panic is flushed by Recover and again by the command's own deferred
// flush while it unwinds, and two bounded waits in a row would double the delay a stuck transport can cause.
var flushed sync.Once

// flush waits for pending events but never longer than flushTimeout, whatever the transport does.
func flush() { flushed.Do(waitBounded) }

func waitBounded() {
	done := make(chan struct{})
	go func() {
		waitForEvents(flushTimeout)
		close(done)
	}()
	select {
	case <-done:
		return
	case <-time.After(flushTimeout):
		return
	}
}

// Enabled reports whether events are being sent.
func Enabled() bool { return enabled }

// CaptureError reports an unexpected error with low-cardinality tags (never values taken from a request).
// A PostgreSQL error is reduced to its code and constraint: its detail can quote the row that failed, and a row
// of the outbox holds notification text.
func CaptureError(err error, tags map[string]string) {
	if !enabled || err == nil {
		return
	}
	var database *pgconn.PgError
	if errors.As(err, &database) {
		err = fmt.Errorf("postgres error %s constraint=%q table=%q", database.Code, database.ConstraintName, database.TableName)
	}
	sentry.WithScope(func(scope *sentry.Scope) {
		for k, v := range tags {
			scope.SetTag(k, v)
		}
		sentry.CaptureException(err)
	})
}

// CaptureMessage reports a problem that is not a Go error, grouped by the given fingerprint.
func CaptureMessage(message string, fingerprint []string, tags map[string]string) {
	if !enabled {
		return
	}
	sentry.WithScope(func(scope *sentry.Scope) {
		for k, v := range tags {
			scope.SetTag(k, v)
		}
		scope.SetFingerprint(fingerprint)
		sentry.CaptureMessage(message)
	})
}

// CapturePanic reports a recovered panic. Only a runtime error (an index out of range, a nil dereference), whose text
// the Go runtime composes from numbers and type names, is reported as it is. Every other panic value is reported by
// its type only, an error included, because the program can build such a value from whatever it was handling,
// including notification text, and no pattern can tell that apart from a harmless message. The stack trace attached
// to the event still shows where it happened.
func CapturePanic(recovered any, tags map[string]string) {
	if !enabled || recovered == nil {
		return
	}
	err, ok := recovered.(runtime.Error)
	if !ok {
		CaptureError(fmt.Errorf("panic with a value of type %T", recovered), tags)
		return
	}
	CaptureError(err, tags)
}

// Recover is for `defer errtrack.Recover()` at the top of a command: it reports the panic, waits for the event to be
// sent and panics again, so the program still stops loudly and the supervisor still sees the failure.
func Recover() {
	if recovered := recover(); recovered != nil {
		CapturePanic(recovered, nil)
		flush()
		panic(recovered)
	}
}

// statusWriter remembers the status code, and whether anything was written, so the middleware can tell an unexpected
// server error from the expected ones and answer a panic that happened before any output.
type statusWriter struct {
	http.ResponseWriter
	status  int
	written bool
}

func (w *statusWriter) WriteHeader(status int) {
	if !w.written {
		w.status, w.written = status, true
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Write(data []byte) (int, error) {
	if !w.written {
		w.status, w.written = http.StatusOK, true
	}
	return w.ResponseWriter.Write(data)
}

// Handler reports panics and unexpected server errors of next. Only status 500 is unexpected: 4xx, a 429 and the 503
// answers for a full queue or an unreachable Telegram are expected outcomes and are never reported. An event carries
// the route pattern, never the path, query, headers, cookies or body.
func Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wrapped := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		defer func() {
			if recovered := recover(); recovered != nil {
				if recovered == http.ErrAbortHandler {
					panic(recovered)
				}
				CapturePanic(recovered, routeTags(r))
				if !wrapped.written {
					wrapped.Header().Set("Content-Type", "application/json")
					wrapped.WriteHeader(http.StatusInternalServerError)
					_, _ = wrapped.Write([]byte(`{"error":"internal error"}`))
				}
				return
			}
			if wrapped.status == http.StatusInternalServerError {
				tags := routeTags(r)
				CaptureMessage("unexpected server error", []string{"http-500", tags["route"]}, tags)
			}
		}()
		next.ServeHTTP(wrapped, r)
	})
}

func routeTags(r *http.Request) map[string]string {
	route := r.Pattern
	if route == "" {
		route = "unmatched"
	}
	return map[string]string{"route": route}
}

var (
	secretAssignment = regexp.MustCompile(`(?i)\b(token|secret|password|passphrase|authorization|api[_-]?key|dsn|cookie)\b\s*[=:]\s*\S+`)
	bearerValue      = regexp.MustCompile(`(?i)\bbearer\s+\S+`)
	botToken         = regexp.MustCompile(`\b\d{6,12}:[A-Za-z0-9_-]{30,}`)
	longSecret       = regexp.MustCompile(`\b[A-Za-z0-9_-]{40,}\b`)
	databaseURL      = regexp.MustCompile(`(?i)\bpostgres(?:ql)?://\S+`)
)

func redact(text string) string {
	text = databaseURL.ReplaceAllString(text, "[redacted-database-url]")
	text = bearerValue.ReplaceAllString(text, "Bearer [redacted]")
	text = secretAssignment.ReplaceAllString(text, "$1=[redacted]")
	text = botToken.ReplaceAllString(text, "[redacted-bot-token]")
	return longSecret.ReplaceAllString(text, "[redacted-secret]")
}

// Scrub removes request data, cookies, headers, user identity, breadcrumbs and extra data, and redacts anything in
// messages, exception values and tags that looks like a credential. It runs on every event just before it is sent.
func Scrub(event *sentry.Event) *sentry.Event {
	event.Request = nil
	event.User = sentry.User{}
	event.Breadcrumbs = nil
	event.Contexts = nil
	event.Message = redact(event.Message)
	for i := range event.Exception {
		event.Exception[i].Value = redact(event.Exception[i].Value)
	}
	for k, v := range event.Tags {
		event.Tags[k] = redact(v)
	}
	event.ServerName = ""
	return event
}

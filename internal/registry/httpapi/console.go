package httpapi

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/jooservices/telegram-notifications/internal/console"
	"github.com/jooservices/telegram-notifications/internal/producer"
	"github.com/jooservices/telegram-notifications/internal/summary"
)

const (
	sessionCookie = "jootn_session"
	// csrfHeader must accompany every state-changing request made with the session cookie.
	csrfHeader = "X-Requested-With"
	csrfValue  = "jootn-console"
)

// Dashboard is the read model behind the operator dashboard.
type Dashboard interface {
	Dashboard(context.Context) (summary.Dashboard, error)
}

// Option adds optional collaborators to Register.
type Option func(*handler)

// WithConsole enables account sign-in and session authentication for operator routes.
func WithConsole(service *console.Service) Option { return func(h *handler) { h.console = service } }

// WithDashboard enables GET /v1/operator/dashboard.
func WithDashboard(dashboard Dashboard) Option { return func(h *handler) { h.dashboard = dashboard } }

func sessionToken(r *http.Request) string {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return ""
	}
	return cookie.Value
}

func unsafeMethod(method string) bool {
	return method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions
}

// sessionUser resolves the signed-in user; it also enforces the CSRF header on state-changing requests.
func (h *handler) sessionUser(r *http.Request) (console.User, error) {
	if h.console == nil {
		return console.User{}, console.ErrUnauthenticated
	}
	user, err := h.console.Authenticate(r.Context(), sessionToken(r))
	if err != nil {
		return console.User{}, err
	}
	if unsafeMethod(r.Method) && r.Header.Get(csrfHeader) != csrfValue {
		return console.User{}, errCSRF
	}
	return user, nil
}

// setSessionCookie sends a browser-session cookie: the server alone decides when a session ends, because it slides
// the expiry on every use, which a fixed cookie lifetime would contradict. A negative maxAge deletes the cookie.
func setSessionCookie(w http.ResponseWriter, r *http.Request, token string, maxAge int) {
	secure := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: token, Path: "/", HttpOnly: true, Secure: secure,
		SameSite: http.SameSiteStrictMode, MaxAge: maxAge})
}

func (h *handler) login(w http.ResponseWriter, r *http.Request) {
	if h.console == nil {
		respondError(w, http.StatusNotFound, "console sign-in is not enabled")
		return
	}
	var input struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !decode(w, r, &input) {
		return
	}
	token, user, err := h.console.Login(r.Context(), input.Username, input.Password)
	if err != nil {
		respondFailure(w, err)
		return
	}
	setSessionCookie(w, r, token, 0)
	respond(w, http.StatusOK, user, nil)
}

func (h *handler) logout(w http.ResponseWriter, r *http.Request) {
	if _, err := h.sessionUser(r); err != nil {
		respondFailure(w, err)
		return
	}
	if err := h.console.Logout(r.Context(), sessionToken(r)); err != nil {
		respondFailure(w, err)
		return
	}
	setSessionCookie(w, r, "", -1)
	respond(w, http.StatusOK, map[string]string{"status": "signed_out"}, nil)
}

func (h *handler) me(w http.ResponseWriter, r *http.Request) {
	user, err := h.sessionUser(r)
	respond(w, http.StatusOK, user, err)
}

func (h *handler) changePassword(w http.ResponseWriter, r *http.Request) {
	user, err := h.sessionUser(r)
	if err != nil {
		respondFailure(w, err)
		return
	}
	var input struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if !decode(w, r, &input) {
		return
	}
	err = h.console.ChangePassword(r.Context(), user, sessionToken(r), input.CurrentPassword, input.NewPassword)
	respond(w, http.StatusOK, map[string]string{"status": "password_changed"}, err)
}

func (h *handler) dashboardView(w http.ResponseWriter, r *http.Request) {
	if h.dashboard == nil {
		respondError(w, http.StatusNotFound, "dashboard is not enabled")
		return
	}
	value, err := h.dashboard.Dashboard(r.Context())
	respond(w, http.StatusOK, value, err)
}

// authenticateWith adds the actor for audit entries when the caller used a session.
func withActor(r *http.Request, user console.User) *http.Request {
	return r.WithContext(producer.WithActor(r.Context(), "user:"+user.Username))
}

func retryAfter(seconds int) string { return strconv.Itoa(seconds) }

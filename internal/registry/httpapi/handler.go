package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jooservices/telegram-notifications/internal/console"
	"github.com/jooservices/telegram-notifications/internal/producer"
	"github.com/jooservices/telegram-notifications/internal/registry"
)

var idPattern = regexp.MustCompile(`(?i)^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

type handler struct {
	service   *registry.Service
	producers *producer.Service
	keyHash   [32]byte
	console   *console.Service
	dashboard Dashboard
}

var errCSRF = errors.New("state-changing console requests need the X-Requested-With header")

// Register protects all operator routes with a configured bearer credential.
func Register(mux *http.ServeMux, service *registry.Service, producers *producer.Service, operatorKey string, options ...Option) {
	h := &handler{service: service, producers: producers, keyHash: sha256.Sum256([]byte(operatorKey))}
	for _, option := range options {
		option(h)
	}
	routes := http.NewServeMux()
	routes.HandleFunc("POST /v1/operator/bots", h.registerBot)
	routes.HandleFunc("GET /v1/operator/bots/{id}", h.getBot)
	routes.HandleFunc("POST /v1/operator/bots/{id}/disable", h.disableBot)
	routes.HandleFunc("POST /v1/operator/bots/{id}/rotate", h.rotateBot)
	routes.HandleFunc("POST /v1/operator/destinations", h.registerDestination)
	routes.HandleFunc("GET /v1/operator/destinations/{id}", h.getDestination)
	routes.HandleFunc("POST /v1/operator/destinations/{id}/disable", h.disableDestination)
	routes.HandleFunc("POST /v1/operator/destinations/{id}/validate", h.revalidateDestination)
	routes.HandleFunc("POST /v1/operator/producers", h.registerProducer)
	routes.HandleFunc("GET /v1/operator/producers/{id}", h.getProducer)
	routes.HandleFunc("POST /v1/operator/producers/{id}/disable", h.disableProducer)
	routes.HandleFunc("PUT /v1/operator/producers/{id}/retention", h.setProducerRetention)
	routes.HandleFunc("POST /v1/operator/grants", h.grant)
	routes.HandleFunc("GET /v1/operator/grants/{id}", h.getGrant)
	routes.HandleFunc("POST /v1/operator/grants/{id}/revoke", h.revokeGrant)
	routes.HandleFunc("GET /v1/operator/producers", h.listProducers)
	routes.HandleFunc("GET /v1/operator/bots", h.listBots)
	routes.HandleFunc("GET /v1/operator/destinations", h.listDestinations)
	routes.HandleFunc("GET /v1/operator/grants", h.listGrants)
	routes.HandleFunc("POST /v1/operator/producers/{id}/keys", h.issueKey)
	routes.HandleFunc("GET /v1/operator/producers/{id}/keys", h.listKeys)
	routes.HandleFunc("POST /v1/operator/producers/{id}/keys/{keyId}/revoke", h.revokeKey)
	routes.HandleFunc("GET /v1/operator/producers/{id}/limits", h.getLimits)
	routes.HandleFunc("PUT /v1/operator/producers/{id}/limits", h.setLimits)
	routes.HandleFunc("GET /v1/operator/limits", h.listLimits)
	routes.HandleFunc("GET /v1/operator/limits/defaults", h.getLimitDefaults)
	routes.HandleFunc("PUT /v1/operator/limits/defaults", h.setLimitDefaults)
	routes.HandleFunc("GET /v1/operator/dashboard", h.dashboardView)
	routes.HandleFunc("GET /v1/operator/audit", h.audit)
	routes.HandleFunc("GET /v1/operator/notifications/{id}", h.traceNotification)
	mux.Handle("/v1/operator/", h.authenticate(routes))
	mux.HandleFunc("POST /v1/auth/login", h.login)
	mux.HandleFunc("POST /v1/auth/logout", h.logout)
	mux.HandleFunc("GET /v1/auth/me", h.me)
	mux.HandleFunc("POST /v1/auth/password", h.changePassword)
	mux.HandleFunc("POST /v1/producer/notifications", h.submitNotification)
	mux.HandleFunc("GET /v1/producer/notifications/{id}", h.getNotificationReceipt)
}

func (h *handler) registerProducer(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &input) {
		return
	}
	value, err := h.producers.Register(r.Context(), input.Name)
	respond(w, http.StatusCreated, value, err)
}

func (h *handler) getProducer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validID(w, id) {
		return
	}
	value, err := h.producers.Producer(r.Context(), id)
	respond(w, http.StatusOK, value, err)
}

func (h *handler) disableProducer(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validID(w, id) {
		return
	}
	value, err := h.producers.Disable(r.Context(), id)
	respond(w, http.StatusOK, value, err)
}

func (h *handler) setProducerRetention(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validID(w, id) {
		return
	}
	var input struct {
		TextDays     int `json:"text_days"`
		MetadataDays int `json:"metadata_days"`
	}
	if !decode(w, r, &input) {
		return
	}
	value, err := h.producers.SetRetention(r.Context(), id, input.TextDays, input.MetadataDays)
	respond(w, http.StatusOK, value, err)
}

func (h *handler) grant(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ProducerID    string `json:"producer_id"`
		DestinationID string `json:"destination_id"`
	}
	if !decode(w, r, &input) || !validID(w, input.ProducerID) || !validID(w, input.DestinationID) {
		return
	}
	value, err := h.producers.Grant(r.Context(), input.ProducerID, input.DestinationID)
	respond(w, http.StatusCreated, value, err)
}

func (h *handler) getGrant(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validID(w, id) {
		return
	}
	value, err := h.producers.GrantRecord(r.Context(), id)
	respond(w, http.StatusOK, value, err)
}

func (h *handler) revokeGrant(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validID(w, id) {
		return
	}
	value, err := h.producers.Revoke(r.Context(), id)
	respond(w, http.StatusOK, value, err)
}

func (h *handler) audit(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			respondError(w, http.StatusBadRequest, "invalid audit limit")
			return
		}
		limit = parsed
	}
	value, err := h.producers.AuditFiltered(r.Context(), limit, r.URL.Query().Get("action"))
	respond(w, http.StatusOK, value, err)
}

func (h *handler) submitNotification(w http.ResponseWriter, r *http.Request) {
	var input struct {
		DestinationID string `json:"destination_id"`
		Text          string `json:"text"`
	}
	if !decode(w, r, &input) || !validID(w, input.DestinationID) {
		return
	}
	key := producerKey(r)
	value, err := h.producers.Submit(r.Context(), key, input.DestinationID, input.Text, r.Header.Get("Idempotency-Key"))
	respond(w, http.StatusAccepted, value, err)
}

func (h *handler) getNotificationReceipt(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validID(w, id) {
		return
	}
	value, err := h.producers.Receipt(r.Context(), producerKey(r), id)
	respond(w, http.StatusOK, value, err)
}

func (h *handler) traceNotification(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validID(w, id) {
		return
	}
	value, err := h.producers.Trace(r.Context(), id)
	respond(w, http.StatusOK, value, err)
}

func producerKey(r *http.Request) string {
	value := r.Header.Get("Authorization")
	if !strings.HasPrefix(value, "Bearer ") {
		return ""
	}
	return strings.TrimPrefix(value, "Bearer ")
}

func (h *handler) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if value := r.Header.Get("Authorization"); strings.HasPrefix(value, "Bearer ") {
			presented := sha256.Sum256([]byte(strings.TrimPrefix(value, "Bearer ")))
			if subtle.ConstantTimeCompare(presented[:], h.keyHash[:]) != 1 {
				respondError(w, http.StatusUnauthorized, "operator authorization required")
				return
			}
		} else {
			user, err := h.sessionUser(r)
			if errors.Is(err, errCSRF) {
				respondError(w, http.StatusForbidden, err.Error())
				return
			}
			if err != nil {
				respondError(w, http.StatusUnauthorized, "operator authorization required")
				return
			}
			r = withActor(r, user)
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (h *handler) registerBot(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Token string `json:"token"`
	}
	if !decode(w, r, &input) {
		return
	}
	bot, err := h.service.RegisterBot(r.Context(), input.Token)
	respond(w, http.StatusCreated, bot, err)
}

func (h *handler) getBot(w http.ResponseWriter, r *http.Request) {
	if !validID(w, r.PathValue("id")) {
		return
	}
	bot, err := h.service.Bot(r.Context(), r.PathValue("id"))
	respond(w, http.StatusOK, bot, err)
}

func (h *handler) disableBot(w http.ResponseWriter, r *http.Request) {
	if !validID(w, r.PathValue("id")) {
		return
	}
	bot, err := h.service.DisableBot(r.Context(), r.PathValue("id"))
	respond(w, http.StatusOK, bot, err)
}

func (h *handler) rotateBot(w http.ResponseWriter, r *http.Request) {
	if !validID(w, r.PathValue("id")) {
		return
	}
	var input struct {
		Token string `json:"token"`
	}
	if !decode(w, r, &input) {
		return
	}
	bot, err := h.service.RotateBot(r.Context(), r.PathValue("id"), input.Token)
	respond(w, http.StatusOK, bot, err)
}

func (h *handler) registerDestination(w http.ResponseWriter, r *http.Request) {
	var input struct {
		BotID  string `json:"bot_id"`
		ChatID string `json:"chat_id"`
		Name   string `json:"name"`
	}
	if !decode(w, r, &input) {
		return
	}
	if !validID(w, input.BotID) {
		return
	}
	destination, err := h.service.RegisterDestination(r.Context(), input.BotID, input.ChatID, input.Name)
	respond(w, http.StatusCreated, destination, err)
}

func (h *handler) getDestination(w http.ResponseWriter, r *http.Request) {
	if !validID(w, r.PathValue("id")) {
		return
	}
	destination, err := h.service.Destination(r.Context(), r.PathValue("id"))
	respond(w, http.StatusOK, destination, err)
}

func (h *handler) disableDestination(w http.ResponseWriter, r *http.Request) {
	if !validID(w, r.PathValue("id")) {
		return
	}
	destination, err := h.service.DisableDestination(r.Context(), r.PathValue("id"))
	respond(w, http.StatusOK, destination, err)
}

func (h *handler) revalidateDestination(w http.ResponseWriter, r *http.Request) {
	if !validID(w, r.PathValue("id")) {
		return
	}
	destination, err := h.service.RevalidateDestination(r.Context(), r.PathValue("id"))
	respond(w, http.StatusOK, destination, err)
}

func validID(w http.ResponseWriter, id string) bool {
	if !idPattern.MatchString(id) {
		respondError(w, http.StatusBadRequest, "invalid identity ID")
		return false
	}
	return true
}

func decode(w http.ResponseWriter, r *http.Request, target any) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		respondError(w, http.StatusUnsupportedMediaType, "application/json required")
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		respondError(w, http.StatusBadRequest, "invalid JSON request")
		return false
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		respondError(w, http.StatusBadRequest, "invalid JSON request")
		return false
	}
	return true
}

func respond(w http.ResponseWriter, status int, value any, err error) {
	if err != nil {
		respondFailure(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func respondFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, producer.ErrInvalid):
		respondError(w, http.StatusUnprocessableEntity, err.Error())
	case errors.Is(err, producer.ErrUnauthenticated):
		respondError(w, http.StatusUnauthorized, err.Error())
	case errors.Is(err, producer.ErrForbidden):
		respondError(w, http.StatusForbidden, err.Error())
	case errors.Is(err, producer.ErrNotFound):
		respondError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, producer.ErrDuplicate):
		respondError(w, http.StatusConflict, err.Error())
	case errors.Is(err, producer.ErrIdempotency):
		respondError(w, http.StatusConflict, err.Error())
	case errors.Is(err, producer.ErrRateLimited):
		var limited *producer.RateLimited
		errors.As(err, &limited)
		w.Header().Set("Retry-After", retryAfter(limited.RetryAfterSeconds))
		respondError(w, http.StatusTooManyRequests, err.Error())
	case errors.Is(err, producer.ErrInactive):
		respondError(w, http.StatusConflict, err.Error())
	case errors.Is(err, console.ErrInvalidCredentials), errors.Is(err, console.ErrUnauthenticated):
		respondError(w, http.StatusUnauthorized, err.Error())
	case errors.Is(err, console.ErrWeakPassword):
		respondError(w, http.StatusUnprocessableEntity, err.Error())
	case errors.Is(err, errCSRF):
		respondError(w, http.StatusForbidden, err.Error())
	case errors.As(err, new(*console.LockedError)):
		var locked *console.LockedError
		errors.As(err, &locked)
		w.Header().Set("Retry-After", retryAfter(locked.RetryAfterSeconds))
		respondError(w, http.StatusTooManyRequests, err.Error())
	case errors.Is(err, producer.ErrCapacity):
		w.Header().Set("Retry-After", "5")
		respondError(w, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, registry.ErrInvalidBot), errors.Is(err, registry.ErrInvalidDestination):
		respondError(w, http.StatusUnprocessableEntity, err.Error())
	case errors.Is(err, registry.ErrNotFound):
		respondError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, registry.ErrInactive), errors.Is(err, registry.ErrChanged), errors.Is(err, registry.ErrDuplicate):
		respondError(w, http.StatusConflict, err.Error())
	case errors.Is(err, registry.ErrValidationUnavailable):
		respondError(w, http.StatusServiceUnavailable, err.Error())
	default:
		respondError(w, http.StatusInternalServerError, "registry request failed")
	}
}

func respondError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}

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
	"strings"
	"time"

	"github.com/jooservices/telegram-notifications/internal/registry"
)

var idPattern = regexp.MustCompile(`(?i)^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

type handler struct {
	service *registry.Service
	keyHash [32]byte
}

// Register protects all operator routes with a configured bearer credential.
func Register(mux *http.ServeMux, service *registry.Service, operatorKey string) {
	h := &handler{service: service, keyHash: sha256.Sum256([]byte(operatorKey))}
	routes := http.NewServeMux()
	routes.HandleFunc("POST /v1/operator/bots", h.registerBot)
	routes.HandleFunc("GET /v1/operator/bots/{id}", h.getBot)
	routes.HandleFunc("POST /v1/operator/bots/{id}/disable", h.disableBot)
	routes.HandleFunc("POST /v1/operator/bots/{id}/rotate", h.rotateBot)
	routes.HandleFunc("POST /v1/operator/destinations", h.registerDestination)
	routes.HandleFunc("GET /v1/operator/destinations/{id}", h.getDestination)
	routes.HandleFunc("POST /v1/operator/destinations/{id}/disable", h.disableDestination)
	routes.HandleFunc("POST /v1/operator/destinations/{id}/validate", h.revalidateDestination)
	mux.Handle("/v1/operator/", h.authenticate(routes))
}

func (h *handler) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		value := r.Header.Get("Authorization")
		if !strings.HasPrefix(value, "Bearer ") {
			respondError(w, http.StatusUnauthorized, "operator authorization required")
			return
		}
		presented := sha256.Sum256([]byte(strings.TrimPrefix(value, "Bearer ")))
		if subtle.ConstantTimeCompare(presented[:], h.keyHash[:]) != 1 {
			respondError(w, http.StatusUnauthorized, "operator authorization required")
			return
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
	}
	if !decode(w, r, &input) {
		return
	}
	if !validID(w, input.BotID) {
		return
	}
	destination, err := h.service.RegisterDestination(r.Context(), input.BotID, input.ChatID)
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
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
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

package httpapi

import (
	"net/http"

	"github.com/jooservices/telegram-notifications/internal/producer"
)

func (h *handler) listProducers(w http.ResponseWriter, r *http.Request) {
	value, err := h.producers.Producers(r.Context())
	respond(w, http.StatusOK, value, err)
}

func (h *handler) listBots(w http.ResponseWriter, r *http.Request) {
	value, err := h.service.Bots(r.Context())
	respond(w, http.StatusOK, value, err)
}

func (h *handler) listDestinations(w http.ResponseWriter, r *http.Request) {
	value, err := h.service.Destinations(r.Context())
	respond(w, http.StatusOK, value, err)
}

func (h *handler) listGrants(w http.ResponseWriter, r *http.Request) {
	value, err := h.producers.Grants(r.Context())
	respond(w, http.StatusOK, value, err)
}

func (h *handler) issueKey(w http.ResponseWriter, r *http.Request) {
	if !validID(w, r.PathValue("id")) {
		return
	}
	value, err := h.producers.IssueKey(r.Context(), r.PathValue("id"))
	respond(w, http.StatusCreated, value, err)
}

func (h *handler) listKeys(w http.ResponseWriter, r *http.Request) {
	if !validID(w, r.PathValue("id")) {
		return
	}
	value, err := h.producers.Keys(r.Context(), r.PathValue("id"))
	respond(w, http.StatusOK, value, err)
}

func (h *handler) revokeKey(w http.ResponseWriter, r *http.Request) {
	if !validID(w, r.PathValue("id")) || !validID(w, r.PathValue("keyId")) {
		return
	}
	value, err := h.producers.RevokeKey(r.Context(), r.PathValue("id"), r.PathValue("keyId"))
	respond(w, http.StatusOK, value, err)
}

func (h *handler) getLimits(w http.ResponseWriter, r *http.Request) {
	if !validID(w, r.PathValue("id")) {
		return
	}
	value, err := h.producers.Limits(r.Context(), r.PathValue("id"))
	respond(w, http.StatusOK, value, err)
}

func (h *handler) setLimits(w http.ResponseWriter, r *http.Request) {
	if !validID(w, r.PathValue("id")) {
		return
	}
	var input producer.Limits
	if !decode(w, r, &input) {
		return
	}
	value, err := h.producers.SetLimits(r.Context(), r.PathValue("id"), input)
	respond(w, http.StatusOK, value, err)
}

func (h *handler) listLimits(w http.ResponseWriter, r *http.Request) {
	value, err := h.producers.AllLimits(r.Context())
	respond(w, http.StatusOK, value, err)
}

func (h *handler) getLimitDefaults(w http.ResponseWriter, r *http.Request) {
	value, err := h.producers.LimitDefaults(r.Context())
	respond(w, http.StatusOK, value, err)
}

func (h *handler) setLimitDefaults(w http.ResponseWriter, r *http.Request) {
	var input producer.Limits
	if !decode(w, r, &input) {
		return
	}
	value, err := h.producers.SetLimitDefaults(r.Context(), input)
	respond(w, http.StatusOK, value, err)
}

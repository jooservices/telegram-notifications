package httpapi

import (
	"encoding/json"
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
	input, ok := decodeLimits(w, r)
	if !ok {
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
	input, ok := decodeLimits(w, r)
	if !ok {
		return
	}
	value, err := h.producers.SetLimitDefaults(r.Context(), input)
	respond(w, http.StatusOK, value, err)
}

// quotaField remembers whether daily_quota was sent at all, because null means "no daily cap" and absence is a mistake.
type quotaField struct {
	set   bool
	value *int
}

func (q *quotaField) UnmarshalJSON(data []byte) error {
	q.set = true
	if string(data) == "null" {
		return nil
	}
	var value int
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	q.value = &value
	return nil
}

// decodeLimits requires all three fields, so a partial body can never pause a producer or drop its quota by default.
func decodeLimits(w http.ResponseWriter, r *http.Request) (producer.Limits, bool) {
	var input struct {
		Rate  *int       `json:"rate_per_minute"`
		Burst *int       `json:"burst"`
		Quota quotaField `json:"daily_quota"`
	}
	if !decode(w, r, &input) {
		return producer.Limits{}, false
	}
	if input.Rate == nil || input.Burst == nil || !input.Quota.set {
		respondError(w, http.StatusUnprocessableEntity, "rate_per_minute, burst and daily_quota (or null) are all required")
		return producer.Limits{}, false
	}
	return producer.Limits{RatePerMinute: *input.Rate, Burst: *input.Burst, DailyQuota: input.Quota.value}, true
}

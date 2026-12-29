package registration

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

type Handler struct {
	Service Service
	limits  *requestLimiter
}

func NewHandler(service Service) Handler {
	return Handler{Service: service, limits: &requestLimiter{entries: make(map[string][]time.Time)}}
}

func (h Handler) Register(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Phone    string `json:"phone"`
		FullName string `json:"full_name"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil || !singleJSONValue(decoder) {
		writeJSONError(w, http.StatusBadRequest, "invalid user registration request")
		return
	}
	if !h.withinLimits(r, "phone:"+strings.TrimSpace(request.Phone), 3) {
		writeJSONError(w, http.StatusTooManyRequests, "too many code requests; try again later")
		return
	}
	user, err := h.Service.Register(r.Context(), request.Phone, request.FullName)
	if err != nil {
		status, message := registrationError(err)
		writeJSONError(w, status, message)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(user)
}

func (h Handler) Verify(w http.ResponseWriter, r *http.Request) {
	var request struct {
		OTP string `json:"otp"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil || !singleJSONValue(decoder) || len(request.OTP) != 6 || !digits(request.OTP) {
		writeJSONError(w, http.StatusBadRequest, "invalid verification request")
		return
	}
	userID := r.PathValue("id")
	if !h.withinLimits(r, "user:"+userID, 10) {
		writeJSONError(w, http.StatusTooManyRequests, "too many verification attempts; try again later")
		return
	}
	result, err := h.Service.Verify(r.Context(), userID, request.OTP)
	if err != nil {
		status, message := registrationError(err)
		if result.UserID != "" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(result)
			return
		}
		writeJSONError(w, status, message)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}

func (h Handler) withinLimits(r *http.Request, identity string, identityLimit int) bool {
	if h.limits == nil {
		return true
	}
	return h.limits.allow(identity, identityLimit, 15*time.Minute) &&
		h.limits.allow("ip:"+requestIP(r), 10, 15*time.Minute) &&
		h.limits.allow("device:"+r.UserAgent(), 10, 15*time.Minute)
}

func requestIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return host
	}
	return r.RemoteAddr
}

type requestLimiter struct {
	mu      sync.Mutex
	entries map[string][]time.Time
}

func (l *requestLimiter) allow(key string, limit int, window time.Duration) bool {
	now := time.Now()
	cutoff := now.Add(-window)
	l.mu.Lock()
	defer l.mu.Unlock()
	previous := l.entries[key]
	active := previous[:0]
	for _, at := range previous {
		if at.After(cutoff) {
			active = append(active, at)
		}
	}
	if len(active) >= limit {
		l.entries[key] = active
		return false
	}
	l.entries[key] = append(active, now)
	if len(l.entries) > 10000 {
		for staleKey, entries := range l.entries {
			kept := entries[:0]
			for _, at := range entries {
				if at.After(cutoff) {
					kept = append(kept, at)
				}
			}
			if len(kept) == 0 {
				delete(l.entries, staleKey)
			} else {
				l.entries[staleKey] = kept
			}
		}
	}
	return true
}

func registrationError(err error) (int, string) {
	switch {
	case errors.Is(err, ErrInvalidRegistration):
		return http.StatusBadRequest, err.Error()
	case errors.Is(err, ErrInvalidOTP):
		return http.StatusUnprocessableEntity, ErrInvalidOTP.Error()
	case errors.Is(err, ErrNeedsReview):
		return http.StatusConflict, ErrNeedsReview.Error()
	case errors.Is(err, ErrUserNotFound):
		return http.StatusNotFound, ErrUserNotFound.Error()
	case errors.Is(err, ErrUnavailable):
		return http.StatusServiceUnavailable, ErrUnavailable.Error()
	case errors.Is(err, ErrNoProviderRecord):
		return http.StatusUnprocessableEntity, ErrInvalidOTP.Error()
	default:
		return http.StatusInternalServerError, "registration could not be processed"
	}
}

func singleJSONValue(decoder *json.Decoder) bool {
	var extra any
	return errors.Is(decoder.Decode(&extra), io.EOF)
}

func writeJSONError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}

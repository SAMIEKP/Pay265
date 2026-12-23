package registration

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

type Handler struct {
	Service Service
}

func NewHandler(service Service) Handler {
	return Handler{Service: service}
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
	result, err := h.Service.Verify(r.Context(), r.PathValue("id"), request.OTP)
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

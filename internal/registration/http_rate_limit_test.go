package registration

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRegisterEndpointRateLimitsOTPRequestsPerPhone(t *testing.T) {
	handler := NewHandler(Service{})
	for attempt := 1; attempt <= 4; attempt++ {
		req := httptest.NewRequest(http.MethodPost, "/users", strings.NewReader(`{"phone":"+265991234567","full_name":"Fictional Test User"}`))
		req.RemoteAddr = "192.0.2.20:12345"
		req.Header.Set("User-Agent", "registration-limit-test")
		response := httptest.NewRecorder()
		handler.Register(response, req)
		want := http.StatusServiceUnavailable
		if attempt == 4 {
			want = http.StatusTooManyRequests
		}
		if response.Code != want {
			t.Fatalf("registration request %d status = %d, want %d", attempt, response.Code, want)
		}
	}
}

func TestVerifyEndpointRateLimitsPerUser(t *testing.T) {
	handler := NewHandler(Service{})
	for attempt := 1; attempt <= 11; attempt++ {
		req := httptest.NewRequest(http.MethodPost, "/users/test-user/verify", strings.NewReader(`{"otp":"123456"}`))
		req.SetPathValue("id", "test-user")
		req.RemoteAddr = "192.0.2.21:12345"
		req.Header.Set("User-Agent", "registration-verify-limit-test")
		response := httptest.NewRecorder()
		handler.Verify(response, req)
		want := http.StatusServiceUnavailable
		if attempt == 11 {
			want = http.StatusTooManyRequests
		}
		if response.Code != want {
			t.Fatalf("verification request %d status = %d, want %d", attempt, response.Code, want)
		}
	}
}

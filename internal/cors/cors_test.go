package cors

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestPreflightAllowsConfiguredOriginAndHeaders(t *testing.T) {
	nextCalled := false
	handler := Middleware([]string{"http://localhost:5173"}, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		nextCalled = true
	}))

	req := httptest.NewRequest(http.MethodOptions, "/payments", nil)
	req.Header.Set("Origin", "http://localhost:5173")
	req.Header.Set("Access-Control-Request-Method", http.MethodPost)
	req.Header.Set("Access-Control-Request-Headers", "authorization,content-type,idempotency-key,x-ussd-pin,x-ussd-device")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)

	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusNoContent)
	}
	if got := response.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:5173" {
		t.Errorf("Access-Control-Allow-Origin = %q", got)
	}
	if got := response.Header().Get("Access-Control-Allow-Methods"); got != "GET, POST, PATCH, OPTIONS" {
		t.Errorf("Access-Control-Allow-Methods = %q", got)
	}
	if got := response.Header().Get("Access-Control-Allow-Headers"); got != "Authorization, Content-Type, Idempotency-Key, X-USSD-PIN, X-USSD-Device" {
		t.Errorf("Access-Control-Allow-Headers = %q", got)
	}
	if got := response.Header().Get("Vary"); got != "Origin" {
		t.Errorf("Vary = %q, want Origin", got)
	}
	if nextCalled {
		t.Error("preflight request reached the API handler")
	}
}

func TestAllowedOriginsDefaultsAndSplits(t *testing.T) {
	if got := AllowedOrigins(""); !reflect.DeepEqual(got, []string{"http://localhost:5173"}) {
		t.Fatalf("AllowedOrigins empty = %#v", got)
	}
	got := AllowedOrigins(" https://app.example, http://localhost:5173 ")
	want := []string{"https://app.example", "http://localhost:5173"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("AllowedOrigins = %#v, want %#v", got, want)
	}
}

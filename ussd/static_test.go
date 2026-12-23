package ussd

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSimulatorAssetsAreServedSeparately(t *testing.T) {
	for path, want := range map[string]string{"/": "USSD simulator", "/css/styles.css": "--forest", "/js/api.js": "Idempotency-Key"} {
		req := httptest.NewRequest("GET", path, nil)
		res := httptest.NewRecorder()
		StaticHandler().ServeHTTP(res, req)
		if res.Code != 200 || !strings.Contains(res.Body.String(), want) {
			t.Fatalf("GET %s returned %d without %q", path, res.Code, want)
		}
	}
}

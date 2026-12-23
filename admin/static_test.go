package admin

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDashboardAssetsAreServedSeparately(t *testing.T) {
	for path, want := range map[string]string{"/": "Pay265", "/css/styles.css": "--navy", "/js/api.js": "X-Admin-OTP"} {
		req := httptest.NewRequest("GET", path, nil)
		res := httptest.NewRecorder()
		Handler().ServeHTTP(res, req)
		if res.Code != 200 || !strings.Contains(res.Body.String(), want) {
			t.Fatalf("GET %s returned %d without %q", path, res.Code, want)
		}
	}
}

package admin

import (
	"net/http"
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

func TestDedicatedAdminPagesAreServed(t *testing.T) {
	pages := map[string]string{
		"/transactions.html": "Transactions",
		"/merchants.html":    "Merchants",
		"/ledger.html":       "Ledger health",
	}
	for path, want := range pages {
		req := httptest.NewRequest("GET", path, nil)
		res := httptest.NewRecorder()
		Handler().ServeHTTP(res, req)
		if res.Code != 200 || !strings.Contains(res.Body.String(), want) {
			t.Fatalf("GET %s returned %d without %q", path, res.Code, want)
		}
		body := res.Body.String()
		for _, href := range []string{
			`href="/admin/"`,
			`href="/admin/transactions.html"`,
			`href="/admin/merchants.html"`,
			`href="/admin/ledger.html"`,
		} {
			if !strings.Contains(body, href) {
				t.Fatalf("GET %s sidebar missing %q", path, href)
			}
		}
		if !strings.Contains(body, `aria-current="page"`) {
			t.Fatalf("GET %s sidebar missing active aria-current", path)
		}
	}
}

func TestMobileTableHintsAndActiveNavBehavior(t *testing.T) {
	pages := map[string]string{
		"/transactions.html": "transactions-scroll-hint",
		"/merchants.html":    "merchants-scroll-hint",
	}
	for path, hintID := range pages {
		req := httptest.NewRequest("GET", path, nil)
		res := httptest.NewRecorder()
		Handler().ServeHTTP(res, req)
		body := res.Body.String()
		if res.Code != 200 || !strings.Contains(body, hintID) ||
			!strings.Contains(body, `aria-describedby="`+hintID+`"`) {
			t.Fatalf("GET %s missing accessible mobile table hint", path)
		}
	}

	req := httptest.NewRequest("GET", "/", nil)
	res := httptest.NewRecorder()
	Handler().ServeHTTP(res, req)
	overviewBody := res.Body.String()
	for _, hintID := range []string{
		"overview-transactions-scroll-hint",
		"overview-merchants-scroll-hint",
	} {
		if res.Code != 200 || !strings.Contains(overviewBody, hintID) ||
			!strings.Contains(overviewBody, `aria-describedby="`+hintID+`"`) {
			t.Fatalf("overview missing accessible mobile table hint %q", hintID)
		}
	}

	req = httptest.NewRequest("GET", "/js/ui.js", nil)
	res = httptest.NewRecorder()
	Handler().ServeHTTP(res, req)
	if res.Code != 200 || !strings.Contains(res.Body.String(), "keepActiveNavVisible") ||
		!strings.Contains(res.Body.String(), `matchMedia("(max-width: 820px)")`) {
		t.Fatal("active mobile navigation behavior not served")
	}
}

func TestAdminRoutesMatchGoStaticHandler(t *testing.T) {
	adminHandler := http.StripPrefix("/admin/", Handler())
	routes := map[string]string{
		"/admin/":                  "Overview",
		"/admin/transactions.html": "Transactions",
		"/admin/merchants.html":    "Merchants",
		"/admin/ledger.html":       "Ledger health",
	}
	for route, want := range routes {
		req := httptest.NewRequest("GET", route, nil)
		res := httptest.NewRecorder()
		adminHandler.ServeHTTP(res, req)
		if res.Code != 200 || !strings.Contains(res.Body.String(), want) {
			t.Fatalf("GET %s returned %d without %q", route, res.Code, want)
		}
	}
}

func TestSidebarLinksAllDedicatedPages(t *testing.T) {
	req := httptest.NewRequest("GET", "/", nil)
	res := httptest.NewRecorder()
	Handler().ServeHTTP(res, req)
	body := res.Body.String()
	for _, href := range []string{
		`href="/admin/"`,
		`href="/admin/transactions.html"`,
		`href="/admin/merchants.html"`,
		`href="/admin/ledger.html"`,
	} {
		if !strings.Contains(body, href) {
			t.Fatalf("overview sidebar missing %q", href)
		}
	}
}

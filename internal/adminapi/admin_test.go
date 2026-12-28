package adminapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"pay265/internal/testdb"
)

const (
	adminToken = "valid-token"
	adminOTP   = "123456"
	adminActor = "admin-1"
)

type adminRoute struct {
	method string
	path   string
	body   string
	action string
	target string
	query  string
	update bool
}

func allAdminRoutes() []adminRoute {
	return []adminRoute{
		{method: "GET", path: "/api/admin/transactions", action: "transactions.list", target: "transfers", query: "SELECT t.id"},
		{method: "GET", path: "/api/admin/summary", action: "summary.read", target: "dashboard", query: "FROM transfers"},
		{method: "GET", path: "/api/admin/merchants", action: "merchants.list", target: "merchants", query: "SELECT merchant_code,display_name,status,account_id"},
		{method: "PATCH", path: "/api/admin/merchants/MERCHANT-1/status", body: `{"status":"suspended"}`, action: "merchants.status", target: "MERCHANT-1", query: "UPDATE merchants SET status", update: true},
		{method: "GET", path: "/api/admin/balances", action: "balances.list", target: "accounts", query: "SELECT a.id,a.account_type"},
		{method: "GET", path: "/api/admin/ledger/check", action: "ledger.check", target: "ledger", query: "SELECT COALESCE"},
		{method: "GET", path: "/api/admin/disputes", action: "disputes.list", target: "disputes", query: "SELECT id,transfer_id,opened_by_account_id"},
		{method: "GET", path: "/api/admin/audit", action: "audit.list", target: "admin_audit_log", query: "SELECT id,actor,action,target,outcome,created_at FROM admin_audit_log"},
		{method: "GET", path: "/api/admin/ussd/problems", action: "ussd.problems.list", target: "ussd_problems", query: "SELECT p.id,p.account_id"},
		{method: "PATCH", path: "/api/admin/disputes/61000000-0000-4000-8000-000000000001", body: `{"status":"resolved","resolution":"reviewed"}`, action: "disputes.decide", target: "61000000-0000-4000-8000-000000000001", query: "UPDATE disputes SET status", update: true},
	}
}

func TestEveryAdminEndpointRejectsUnauthenticatedAndNonAdminRequests(t *testing.T) {
	for _, route := range allAdminRoutes() {
		for _, caller := range []struct {
			name  string
			setUp func(*http.Request)
		}{
			{name: "unauthenticated"},
			{name: "non-admin", setUp: func(req *http.Request) {
				req.Header.Set("Authorization", "Bearer "+adminToken)
				req.Header.Set("X-Admin-OTP", "wrong-otp")
			}},
		} {
			t.Run(route.method+" "+route.path+"/"+caller.name, func(t *testing.T) {
				db, mock, err := sqlmock.New()
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				mock.ExpectExec("INSERT INTO admin_audit_log").
					WithArgs("demo-admin", "admin.auth_denied", route.method+" "+route.path).
					WillReturnResult(sqlmock.NewResult(0, 1))

				req := httptest.NewRequest(route.method, route.path, strings.NewReader(route.body))
				if caller.setUp != nil {
					caller.setUp(req)
				}
				response := httptest.NewRecorder()
				NewHandler(db, adminToken, adminOTP, "demo-admin").ServeHTTP(response, req)
				if response.Code != 401 {
					t.Fatalf("status %d, want unauthorized", response.Code)
				}
				if err := mock.ExpectationsWereMet(); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestEveryAdminActionWritesAnAuditEntry(t *testing.T) {
	for _, route := range allAdminRoutes() {
		t.Run(route.method+" "+route.path, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			mock.ExpectBegin()
			if route.update {
				mock.ExpectExec(route.query).WillReturnResult(sqlmock.NewResult(0, 1))
			} else if route.action == "summary.read" {
				mock.ExpectQuery("FROM transfers").WillReturnRows(sqlmock.NewRows([]string{"count", "volume"}).AddRow(int64(0), int64(0)))
				mock.ExpectQuery("FROM merchants").WillReturnRows(sqlmock.NewRows([]string{"active", "suspended"}).AddRow(int64(0), int64(0)))
				mock.ExpectQuery("FROM disputes").WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(int64(0)))
				mock.ExpectQuery("FROM merchant_refund_debts").WillReturnRows(sqlmock.NewRows([]string{"debt"}).AddRow(int64(0)))
				mock.ExpectQuery("LEFT JOIN ledger_entries le").WillReturnRows(sqlmock.NewRows([]string{"unbalanced"}).AddRow(int64(0)))
			} else if route.action == "ledger.check" {
				mock.ExpectQuery(route.query).WillReturnRows(sqlmock.NewRows([]string{"debits", "credits", "invalid"}).AddRow(int64(0), int64(0), int64(0)))
			} else {
				mock.ExpectQuery(route.query).WillReturnRows(sqlmock.NewRows([]string{"unused"}))
			}
			mock.ExpectExec("INSERT INTO admin_audit_log").
				WithArgs(adminActor, route.action, route.target, "success").
				WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectCommit()

			req := httptest.NewRequest(route.method, route.path, strings.NewReader(route.body))
			req.Header.Set("Authorization", "Bearer "+adminToken)
			req.Header.Set("X-Admin-OTP", adminOTP)
			response := httptest.NewRecorder()
			NewHandler(db, adminToken, adminOTP, adminActor).ServeHTTP(response, req)
			if response.Code != 200 {
				t.Fatalf("status %d, want success: %s; expectations: %v", response.Code, response.Body.String(), mock.ExpectationsWereMet())
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestAuditEntriesCannotBeChangedOrDeleted(t *testing.T) {
	db := testdb.Database(t)
	var id int64
	if err := db.QueryRowContext(context.Background(), `INSERT INTO admin_audit_log(actor,action,target,outcome) VALUES($1,$2,$3,$4) RETURNING id`, adminActor, "ledger.check", "ledger", "success").Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(context.Background(), `UPDATE admin_audit_log SET action = 'changed' WHERE id = $1`, id); err != nil {
		t.Fatalf("update immutable audit entry: %v", err)
	}
	if _, err := db.ExecContext(context.Background(), `DELETE FROM admin_audit_log WHERE id = $1`, id); err != nil {
		t.Fatalf("delete immutable audit entry: %v", err)
	}
	var actor, action, target, outcome string
	var createdAt time.Time
	if err := db.QueryRowContext(context.Background(), `SELECT actor,action,target,outcome,created_at FROM admin_audit_log WHERE id = $1`, id).
		Scan(&actor, &action, &target, &outcome, &createdAt); err != nil {
		t.Fatalf("read audit entry after attempted changes: %v", err)
	}
	if actor != adminActor || action != "ledger.check" || target != "ledger" || outcome != "success" || createdAt.IsZero() {
		t.Fatalf("audit entry changed: actor=%q action=%q target=%q outcome=%q created_at=%v", actor, action, target, outcome, createdAt)
	}
}

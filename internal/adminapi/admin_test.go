package adminapi

import (
	"net/http/httptest"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestNonAdminIsRefusedAndLogged(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectExec("INSERT INTO admin_audit_log").WithArgs("demo-admin", "admin.auth_denied", "GET /api/admin/ledger/check").WillReturnResult(sqlmock.NewResult(0, 1))
	req := httptest.NewRequest("GET", "/api/admin/ledger/check", nil)
	req.Header.Set("Authorization", "Bearer valid-token")
	response := httptest.NewRecorder()
	NewHandler(db, "valid-token", "123456", "demo-admin").ServeHTTP(response, req)
	if response.Code != 401 {
		t.Fatalf("status %d, want unauthorized", response.Code)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestAdminLedgerCheckIsAudited(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT COALESCE").WillReturnRows(sqlmock.NewRows([]string{"debits", "credits", "invalid"}).AddRow(int64(100), int64(100), int64(0)))
	mock.ExpectExec("INSERT INTO admin_audit_log").WithArgs("admin-1", "ledger.check", "ledger", "success").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	req := httptest.NewRequest("GET", "/api/admin/ledger/check", nil)
	req.Header.Set("Authorization", "Bearer valid-token")
	req.Header.Set("X-Admin-OTP", "123456")
	response := httptest.NewRecorder()
	NewHandler(db, "valid-token", "123456", "admin-1").ServeHTTP(response, req)
	if response.Code != 200 {
		t.Fatalf("status %d: %s", response.Code, response.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

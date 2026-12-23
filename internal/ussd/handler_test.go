package ussd

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestBalanceReturnsAvailableTambala(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectQuery("SELECT COALESCE").WithArgs("10000000-0000-4000-8000-000000000001").WillReturnRows(sqlmock.NewRows([]string{"available_tambala"}).AddRow(int64(2250)))
	req := httptest.NewRequest("GET", "/api/ussd/accounts/10000000-0000-4000-8000-000000000001/balance", nil)
	res := httptest.NewRecorder()
	NewHandler(db).ServeHTTP(res, req)
	if res.Code != 200 || !strings.Contains(res.Body.String(), `"available_tambala":2250`) {
		t.Fatalf("response %d: %s", res.Code, res.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestProblemReportIsStored(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectExec("INSERT INTO ussd_problems").WithArgs(sqlmock.AnyArg(), "10000000-0000-4000-8000-000000000001", "payment", "Payment did not arrive").WillReturnResult(sqlmock.NewResult(0, 1))
	req := httptest.NewRequest("POST", "/api/ussd/problems", strings.NewReader(`{"account_id":"10000000-0000-4000-8000-000000000001","category":"payment","description":" Payment did not arrive "}`))
	res := httptest.NewRecorder()
	NewHandler(db).ServeHTTP(res, req)
	if res.Code != 201 || !strings.Contains(res.Body.String(), `"status":"open"`) {
		t.Fatalf("response %d: %s", res.Code, res.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

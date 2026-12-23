package merchants

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"pay265/internal/qr"
)

func newMerchantMock(t *testing.T) (*sql.DB, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, mock
}

func TestCreatePendingMerchantAndFetchQR(t *testing.T) {
	db, mock := newMerchantMock(t)
	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO accounts").
		WithArgs(sqlmock.AnyArg(), "Mwayi Market").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO merchants").
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), "Mwayi Market", "Blantyre").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	service := Service{DB: db}
	merchant, err := service.Create(context.Background(), CreateRequest{Name: " Mwayi Market ", City: " Blantyre "})
	if err != nil {
		t.Fatalf("Create returned error: %v", err)
	}
	if merchant.Status != Pending || merchant.Code == "" {
		t.Fatalf("unexpected created merchant: %+v", merchant)
	}

	mock.ExpectQuery("SELECT merchant_code, display_name, city, status").
		WithArgs(merchant.Code).
		WillReturnRows(sqlmock.NewRows([]string{"merchant_code", "display_name", "city", "status"}).AddRow(merchant.Code, merchant.Name, merchant.City, merchant.Status))
	qrResponse, err := service.QR(context.Background(), merchant.Code)
	if err != nil {
		t.Fatalf("QR returned error: %v", err)
	}
	parsed, err := qr.Parse(qrResponse.Payload)
	if err != nil {
		t.Fatalf("generated QR did not parse: %v", err)
	}
	if parsed.Type != qr.Merchant || parsed.RecipientID != merchant.Code || parsed.Name != merchant.Name || parsed.City != merchant.City {
		t.Fatalf("QR payload does not match merchant: %+v, merchant %+v", parsed, merchant)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestCreateMerchantHTTPResponse(t *testing.T) {
	db, mock := newMerchantMock(t)
	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO accounts").
		WithArgs(sqlmock.AnyArg(), "Kasupe Cafe").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO merchants").
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), sqlmock.AnyArg(), "Kasupe Cafe", "Lilongwe").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	body, err := json.Marshal(CreateRequest{Name: "Kasupe Cafe", City: "Lilongwe"})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest("POST", "/merchants", bytes.NewReader(body))
	response := httptest.NewRecorder()
	NewCreateHandler(db).ServeHTTP(response, request)
	if response.Code != 201 {
		t.Fatalf("got HTTP %d, want 201: %s", response.Code, response.Body.String())
	}
	var merchant Merchant
	if err := json.Unmarshal(response.Body.Bytes(), &merchant); err != nil {
		t.Fatal(err)
	}
	if merchant.Status != Pending || merchant.Name != "Kasupe Cafe" {
		t.Fatalf("unexpected response: %+v", merchant)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestQRRejectsSuspendedMerchant(t *testing.T) {
	db, mock := newMerchantMock(t)
	mock.ExpectQuery("SELECT merchant_code, display_name, city, status").
		WithArgs("M265000000001").
		WillReturnRows(sqlmock.NewRows([]string{"merchant_code", "display_name", "city", "status"}).AddRow("M265000000001", "Mwayi Market", "Blantyre", "suspended"))

	request := httptest.NewRequest("GET", "/merchants/M265000000001/qr", nil)
	request.SetPathValue("code", "M265000000001")
	response := httptest.NewRecorder()
	NewQRHandler(db).ServeHTTP(response, request)
	if response.Code != 409 {
		t.Fatalf("got HTTP %d, want 409", response.Code)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestCreateRejectsInvalidQRName(t *testing.T) {
	db, mock := newMerchantMock(t)
	_, err := (Service{DB: db}).Create(context.Background(), CreateRequest{Name: "A name that is much too long for a QR", City: "Blantyre"})
	if err == nil {
		t.Fatal("Create unexpectedly accepted an oversized name")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

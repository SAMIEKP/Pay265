package payments

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"pay265/internal/providers"
)

const (
	fromID     = "00000000-0000-4000-8000-000000000001"
	toID       = "00000000-0000-4000-8000-000000000002"
	merchantID = "20000000-0000-4000-8000-000000000001"
)

func newPaymentMock(t *testing.T) (*sql.DB, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherFunc(func(expected, actual string) error {
		want := strings.Join(strings.Fields(expected), " ")
		got := strings.Join(strings.Fields(actual), " ")
		if !strings.Contains(got, want) {
			return errors.New("SQL did not contain expected fragment")
		}
		return nil
	})))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, mock
}

func expectP2PPost(mock sqlmock.Sqlmock, key string, request Request) {
	hash, err := hashRequest(request)
	if err != nil {
		panic(err)
	}
	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO idempotency_keys").
		WithArgs(key, hash[:]).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("SELECT id FROM accounts WHERE id = $1 AND account_type = 'user'").
		WithArgs(toID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(toID))
	mock.ExpectQuery("SELECT id FROM accounts WHERE id = $1 AND account_type = 'user'").
		WithArgs(fromID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(fromID))
	mock.ExpectQuery("SELECT id, status FROM accounts").
		WithArgs(fromID, toID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "status"}).AddRow(fromID, "active").AddRow(toID, "active"))
	mock.ExpectQuery("FROM ledger_entries WHERE account_id = $1").
		WithArgs(fromID).
		WillReturnRows(sqlmock.NewRows([]string{"balance"}).AddRow(int64(1000)))
	mock.ExpectExec("INSERT INTO transfers").
		WithArgs(sqlmock.AnyArg(), fromID, toID, request.AmountTambala).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO ledger_entries").
		WithArgs(sqlmock.AnyArg(), fromID, toID, request.AmountTambala).
		WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectExec("UPDATE idempotency_keys SET transfer_id").
		WithArgs(key, sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
}

func TestHandlerRetryReturnsSamePaymentWithoutSecondTransfer(t *testing.T) {
	db, mock := newPaymentMock(t)
	request := Request{Type: "p2p", FromAccountID: fromID, RecipientAccountID: toID, AmountTambala: 250}
	const key = "retry-payment-001"
	expectP2PPost(mock, key, request)

	handler := NewHandler(db)
	var bodies [][]byte
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	firstRequest := httptest.NewRequest("POST", "/payments", bytes.NewReader(body))
	firstRequest.Header.Set("Idempotency-Key", key)
	firstResponse := httptest.NewRecorder()
	handler.ServeHTTP(firstResponse, firstRequest)
	if firstResponse.Code != 201 {
		t.Fatalf("first request returned HTTP %d, want 201: %s", firstResponse.Code, firstResponse.Body.String())
	}
	var firstResult Response
	if err := json.Unmarshal(firstResponse.Body.Bytes(), &firstResult); err != nil {
		t.Fatal(err)
	}
	bodies = append(bodies, bytes.TrimSpace(firstResponse.Body.Bytes()))

	hash, err := hashRequest(request)
	if err != nil {
		t.Fatal(err)
	}
	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO idempotency_keys").
		WithArgs(key, hash[:]).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery("SELECT request_hash, transfer_id FROM idempotency_keys WHERE key = $1").
		WithArgs(key).
		WillReturnRows(sqlmock.NewRows([]string{"request_hash", "transfer_id"}).AddRow(hash[:], firstResult.TransferID))
	mock.ExpectCommit()
	secondRequest := httptest.NewRequest("POST", "/payments", bytes.NewReader(body))
	secondRequest.Header.Set("Idempotency-Key", key)
	secondResponse := httptest.NewRecorder()
	handler.ServeHTTP(secondResponse, secondRequest)
	if secondResponse.Code != 200 {
		t.Fatalf("retry returned HTTP %d, want 200: %s", secondResponse.Code, secondResponse.Body.String())
	}
	bodies = append(bodies, bytes.TrimSpace(secondResponse.Body.Bytes()))
	if !bytes.Equal(bodies[0], bodies[1]) {
		t.Fatalf("retry response changed: first %s, retry %s", bodies[0], bodies[1])
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHandlerRejectsBadAmount(t *testing.T) {
	db, mock := newPaymentMock(t)
	request := Request{Type: "p2p", FromAccountID: fromID, RecipientAccountID: toID, AmountTambala: 0}
	body, _ := json.Marshal(request)
	req := httptest.NewRequest("POST", "/payments", bytes.NewReader(body))
	req.Header.Set("Idempotency-Key", "bad-amount-key")
	response := httptest.NewRecorder()
	NewHandler(db).ServeHTTP(response, req)
	if response.Code != 400 {
		t.Fatalf("got HTTP %d, want 400: %s", response.Code, response.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestMerchantPaymentPostsToActiveMerchant(t *testing.T) {
	db, mock := newPaymentMock(t)
	request := Request{Type: "merchant", FromAccountID: fromID, MerchantCode: "DEMO-M265-001", AmountTambala: 500}
	hash, err := hashRequest(request)
	if err != nil {
		t.Fatal(err)
	}
	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO idempotency_keys").
		WithArgs("merchant-key", hash[:]).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("FROM merchants m JOIN accounts a").
		WithArgs(request.MerchantCode).
		WillReturnRows(sqlmock.NewRows([]string{"account_id", "merchant_status", "account_status"}).AddRow(merchantID, "active", "active"))
	mock.ExpectQuery("SELECT id FROM accounts WHERE id = $1 AND account_type = 'user'").
		WithArgs(fromID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(fromID))
	mock.ExpectQuery("SELECT id, status FROM accounts").
		WithArgs(fromID, merchantID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "status"}).AddRow(fromID, "active").AddRow(merchantID, "active"))
	mock.ExpectQuery("FROM ledger_entries WHERE account_id = $1").
		WithArgs(fromID).
		WillReturnRows(sqlmock.NewRows([]string{"balance"}).AddRow(int64(1000)))
	mock.ExpectExec("INSERT INTO transfers").
		WithArgs(sqlmock.AnyArg(), fromID, merchantID, int64(500)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO ledger_entries").
		WithArgs(sqlmock.AnyArg(), fromID, merchantID, int64(500)).
		WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectExec("UPDATE idempotency_keys SET transfer_id").
		WithArgs("merchant-key", sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	result, replay, err := (Service{DB: db}).Create(context.Background(), "merchant-key", request)
	if err != nil || replay {
		t.Fatalf("merchant payment failed or replayed: replay=%t, error=%v", replay, err)
	}
	if result.Type != "merchant" || result.AmountTambala != 500 || result.TransferID == "" {
		t.Fatalf("unexpected merchant payment result: %+v", result)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestSuspendedMerchantPaymentIsRejected(t *testing.T) {
	db, mock := newPaymentMock(t)
	request := Request{Type: "merchant", FromAccountID: fromID, MerchantCode: "DEMO-M265-001", AmountTambala: 500}
	hash, err := hashRequest(request)
	if err != nil {
		t.Fatal(err)
	}
	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO idempotency_keys").
		WithArgs("suspended-merchant-key", hash[:]).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("FROM merchants m JOIN accounts a").
		WithArgs(request.MerchantCode).
		WillReturnRows(sqlmock.NewRows([]string{"account_id", "merchant_status", "account_status"}).AddRow(merchantID, "suspended", "active"))
	mock.ExpectRollback()

	body, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/payments", bytes.NewReader(body))
	req.Header.Set("Idempotency-Key", "suspended-merchant-key")
	response := httptest.NewRecorder()
	NewHandler(db).ServeHTTP(response, req)
	if response.Code != 422 {
		t.Fatalf("got HTTP %d, want 422: %s", response.Code, response.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHandlerRejectsInactiveAccount(t *testing.T) {
	db, mock := newPaymentMock(t)
	request := Request{Type: "p2p", FromAccountID: fromID, RecipientAccountID: toID, AmountTambala: 250}
	hash, err := hashRequest(request)
	if err != nil {
		t.Fatal(err)
	}
	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO idempotency_keys").
		WithArgs("inactive-key", hash[:]).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("SELECT id FROM accounts WHERE id = $1 AND account_type = 'user'").
		WithArgs(toID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(toID))
	mock.ExpectQuery("SELECT id FROM accounts WHERE id = $1 AND account_type = 'user'").
		WithArgs(fromID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(fromID))
	mock.ExpectQuery("SELECT id, status FROM accounts").
		WithArgs(fromID, toID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "status"}).AddRow(fromID, "active").AddRow(toID, "inactive"))
	mock.ExpectRollback()

	body, _ := json.Marshal(request)
	req := httptest.NewRequest("POST", "/payments", bytes.NewReader(body))
	req.Header.Set("Idempotency-Key", "inactive-key")
	response := httptest.NewRecorder()
	NewHandler(db).ServeHTTP(response, req)
	if response.Code != 422 {
		t.Fatalf("got HTTP %d, want 422: %s", response.Code, response.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestIdempotencyKeyRejectsDifferentRequest(t *testing.T) {
	db, mock := newPaymentMock(t)
	request := Request{Type: "p2p", FromAccountID: fromID, RecipientAccountID: toID, AmountTambala: 250}
	hash, err := hashRequest(request)
	if err != nil {
		t.Fatal(err)
	}
	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO idempotency_keys").
		WithArgs("conflict-key", sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery("SELECT request_hash, transfer_id FROM idempotency_keys WHERE key = $1").
		WithArgs("conflict-key").
		WillReturnRows(sqlmock.NewRows([]string{"request_hash", "transfer_id"}).AddRow(hash[:], "f0000000-0000-4000-8000-000000000001"))
	mock.ExpectRollback()

	changed := request
	changed.AmountTambala++
	_, _, err = (Service{DB: db}).Create(context.Background(), "conflict-key", changed)
	if !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("got %v, want ErrIdempotencyConflict", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestProviderTimeoutStaysPendingAndRetrySettlesOnce(t *testing.T) {
	db, mock := newPaymentMock(t)
	provider := providers.NewAirtelMock(providers.Options{TimeoutAfterCharge: 1})
	request := Request{Type: "p2p", FromAccountID: fromID, RecipientAccountID: toID, AmountTambala: 300, Provider: providers.Airtel}
	const key = "provider-timeout-retry"
	hash, err := hashRequest(request)
	if err != nil {
		t.Fatal(err)
	}
	service := Service{DB: db, Providers: map[string]providers.Provider{providers.Airtel: provider}}

	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO idempotency_keys").
		WithArgs(key, hash[:]).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("SELECT id FROM accounts WHERE id = $1 AND account_type = 'user'").
		WithArgs(toID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(toID))
	mock.ExpectQuery("SELECT id FROM accounts WHERE id = $1 AND account_type = 'user'").
		WithArgs(fromID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(fromID))
	mock.ExpectQuery("SELECT id, status FROM accounts").
		WithArgs(fromID, toID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "status"}).AddRow(fromID, "active").AddRow(toID, "active"))
	mock.ExpectQuery("FROM ledger_entries WHERE account_id = $1").
		WithArgs(fromID).
		WillReturnRows(sqlmock.NewRows([]string{"balance"}).AddRow(int64(1000)))
	mock.ExpectExec("INSERT INTO provider_payments").
		WithArgs(sqlmock.AnyArg(), key, providers.Airtel, fromID, toID, int64(300)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	requestBody, _ := json.Marshal(request)
	firstRequest := httptest.NewRequest("POST", "/payments", bytes.NewReader(requestBody))
	firstRequest.Header.Set("Idempotency-Key", key)
	firstResponse := httptest.NewRecorder()
	Handler{Service: service}.ServeHTTP(firstResponse, firstRequest)
	var pending Response
	if err := json.Unmarshal(firstResponse.Body.Bytes(), &pending); err != nil {
		t.Fatal(err)
	}
	if firstResponse.Code != 202 || pending.Status != "pending" || pending.PaymentID == "" {
		t.Fatalf("first response HTTP %d, payload %+v; want pending", firstResponse.Code, pending)
	}
	if provider.SuccessfulCharges() != 1 {
		t.Fatalf("timeout-after-charge simulated %d charges, want one", provider.SuccessfulCharges())
	}

	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO idempotency_keys").
		WithArgs(key, hash[:]).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery("SELECT request_hash, transfer_id FROM idempotency_keys WHERE key = $1").
		WithArgs(key).
		WillReturnRows(sqlmock.NewRows([]string{"request_hash", "transfer_id"}).AddRow(hash[:], nil))
	mock.ExpectQuery("FROM provider_payments WHERE idempotency_key = $1").
		WithArgs(key).
		WillReturnRows(sqlmock.NewRows([]string{"id", "provider", "from_account_id", "to_account_id", "amount_tambala", "status", "transfer_id"}).
			AddRow(pending.PaymentID, providers.Airtel, fromID, toID, int64(300), "pending", nil))
	mock.ExpectCommit()

	mock.ExpectBegin()
	mock.ExpectQuery("FROM provider_payments WHERE id = $1 FOR UPDATE").
		WithArgs(pending.PaymentID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "provider", "from_account_id", "to_account_id", "amount_tambala", "status", "transfer_id"}).
			AddRow(pending.PaymentID, providers.Airtel, fromID, toID, int64(300), "pending", nil))
	mock.ExpectExec("UPDATE provider_payments SET status = 'settling'").
		WithArgs(pending.PaymentID).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("SELECT id, status FROM accounts").
		WithArgs(fromID, toID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "status"}).AddRow(fromID, "active").AddRow(toID, "active"))
	mock.ExpectQuery("FROM ledger_entries WHERE account_id = $1").
		WithArgs(fromID).
		WillReturnRows(sqlmock.NewRows([]string{"balance"}).AddRow(int64(1000)))
	mock.ExpectExec("INSERT INTO transfers").
		WithArgs(sqlmock.AnyArg(), fromID, toID, int64(300)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO ledger_entries").
		WithArgs(sqlmock.AnyArg(), fromID, toID, int64(300)).
		WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectExec("UPDATE provider_payments SET status = 'settled'").
		WithArgs(pending.PaymentID, sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("UPDATE idempotency_keys SET transfer_id").
		WithArgs(pending.PaymentID, sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	retryRequest := httptest.NewRequest("POST", "/payments", bytes.NewReader(requestBody))
	retryRequest.Header.Set("Idempotency-Key", key)
	retryResponse := httptest.NewRecorder()
	Handler{Service: service}.ServeHTTP(retryResponse, retryRequest)
	var settled Response
	if err := json.Unmarshal(retryResponse.Body.Bytes(), &settled); err != nil {
		t.Fatal(err)
	}
	if retryResponse.Code != 200 || settled.Status != "settled" || settled.TransferID == "" || settled.PaymentID != pending.PaymentID {
		t.Fatalf("retry response HTTP %d, payload %+v; want settled", retryResponse.Code, settled)
	}
	if provider.SuccessfulCharges() != 1 {
		t.Fatalf("retry performed %d external charges, want one", provider.SuccessfulCharges())
	}

	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO idempotency_keys").
		WithArgs(key, hash[:]).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery("SELECT request_hash, transfer_id FROM idempotency_keys WHERE key = $1").
		WithArgs(key).
		WillReturnRows(sqlmock.NewRows([]string{"request_hash", "transfer_id"}).AddRow(hash[:], settled.TransferID))
	mock.ExpectQuery("FROM provider_payments WHERE idempotency_key = $1").
		WithArgs(key).
		WillReturnRows(sqlmock.NewRows([]string{"id", "provider", "from_account_id", "to_account_id", "amount_tambala", "status", "transfer_id"}).
			AddRow(settled.PaymentID, providers.Airtel, fromID, toID, int64(300), "settled", settled.TransferID))
	mock.ExpectCommit()
	third, replay, err := service.Create(context.Background(), key, request)
	if err != nil || !replay || third.TransferID != settled.TransferID || third.PaymentID != settled.PaymentID {
		t.Fatalf("third result %+v replay=%t error=%v; want original settlement", third, replay, err)
	}
	if provider.SuccessfulCharges() != 1 {
		t.Fatalf("replay performed %d external charges, want one", provider.SuccessfulCharges())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

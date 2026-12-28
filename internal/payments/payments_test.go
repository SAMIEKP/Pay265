package payments

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"pay265/internal/ledger"
	"pay265/internal/pins"
	"pay265/internal/providers"
	"pay265/internal/refunds"
	"pay265/internal/testdb"
)

const (
	fromID     = "00000000-0000-4000-8000-000000000001"
	toID       = "00000000-0000-4000-8000-000000000002"
	merchantID = "20000000-0000-4000-8000-000000000001"
	secondToID = "00000000-0000-4000-8000-000000000003"
	fundingID  = "00000000-0000-4000-8000-000000000004"
	sourceID   = "00000000-0000-4000-8000-000000000005"
	floatID    = "00000000-0000-4000-8000-000000000006"
)

func TestMerchantRefundDebtIsCollectedFromNextIncomingPayment(t *testing.T) {
	db := testdb.Database(t)
	for _, account := range []struct {
		id   string
		kind string
	}{
		{sourceID, "user"},
		{fromID, "user"},
		{toID, "user"},
		{merchantID, "merchant"},
		{floatID, "platform_float"},
	} {
		if _, err := db.Exec(`INSERT INTO accounts (id, account_type, display_name) VALUES ($1, $2, $3)`, account.id, account.kind, account.id); err != nil {
			t.Fatalf("insert account %s: %v", account.id, err)
		}
	}
	if _, err := db.Exec(`
		INSERT INTO merchants (id, account_id, merchant_code, display_name, status)
		VALUES ($1, $1, 'DEBT-RECOVERY-DEMO', 'Debt Recovery Demo', 'active')`, merchantID); err != nil {
		t.Fatalf("insert test merchant: %v", err)
	}
	for _, transfer := range []struct {
		id     string
		to     string
		amount int64
	}{
		{id: fundingID, to: fromID, amount: 3000},
		{id: "00000000-0000-4000-8000-000000000007", to: floatID, amount: 1000},
	} {
		if _, err := db.Exec(`
			INSERT INTO transfers (id, from_account_id, to_account_id, amount_tambala)
			VALUES ($1, $2, $3, $4)`, transfer.id, sourceID, transfer.to, transfer.amount); err != nil {
			t.Fatalf("insert funding transfer %s: %v", transfer.id, err)
		}
		if _, err := db.Exec(`
			INSERT INTO ledger_entries (transfer_id, account_id, entry_type, amount_tambala)
			VALUES ($1, $2, 'debit', $3), ($1, $4, 'credit', $3)`,
			transfer.id, sourceID, transfer.amount, transfer.to); err != nil {
			t.Fatalf("insert funding ledger entries %s: %v", transfer.id, err)
		}
	}

	service := Service{DB: db}
	original, _, err := service.Create(context.Background(), "merchant-original-payment", Request{
		Type: "merchant", FromAccountID: fromID, MerchantCode: "DEBT-RECOVERY-DEMO", AmountTambala: 1000,
	})
	if err != nil {
		t.Fatalf("create original merchant payment: %v", err)
	}
	if _, err := ledger.PostTransfer(context.Background(), db, merchantID, toID, 1000); err != nil {
		t.Fatalf("drain merchant balance before refund: %v", err)
	}

	refund, err := refunds.Refund(context.Background(), db, "merchant-shortfall-refund", original.TransferID, merchantID, 1000)
	if err != nil {
		t.Fatalf("refund original payment: %v", err)
	}
	if refund.MerchantAmountTambala != 0 || refund.PlatformAmountTambala != 1000 {
		t.Fatalf("refund did not use platform float for merchant shortfall: %+v", refund)
	}
	var debtAfterRefund int64
	if err := db.QueryRow(`SELECT outstanding_tambala FROM merchant_refund_debts WHERE refund_id = $1`, refund.RefundID).Scan(&debtAfterRefund); err != nil {
		t.Fatalf("read refund debt: %v", err)
	}
	if debtAfterRefund != 1000 {
		t.Fatalf("merchant debt after refund = %d, want 1000", debtAfterRefund)
	}
	var floatRefundTransfers int
	if err := db.QueryRow(`
		SELECT COUNT(*) FROM transfers WHERE from_account_id = $1 AND to_account_id = $2 AND amount_tambala = 1000`,
		floatID, fromID).Scan(&floatRefundTransfers); err != nil {
		t.Fatalf("count platform-funded refund transfers: %v", err)
	}
	if floatRefundTransfers != 1 {
		t.Fatalf("platform-funded refund transfers = %d, want 1", floatRefundTransfers)
	}
	assertMerchantDebtLedger(t, db)

	nextPayment, _, err := service.Create(context.Background(), "merchant-next-incoming-payment", Request{
		Type: "merchant", FromAccountID: fromID, MerchantCode: "DEBT-RECOVERY-DEMO", AmountTambala: 1200,
	})
	if err != nil {
		t.Fatalf("create next merchant payment: %v", err)
	}
	if nextPayment.AmountTambala != 1200 {
		t.Fatalf("next payment amount = %d, want 1200", nextPayment.AmountTambala)
	}

	var outstanding, merchantBalance, platformBalance int64
	if err := db.QueryRow(`SELECT outstanding_tambala FROM merchant_refund_debts WHERE refund_id = $1`, refund.RefundID).Scan(&outstanding); err != nil {
		t.Fatalf("read remaining merchant debt: %v", err)
	}
	if err := db.QueryRow(`
		SELECT COALESCE(SUM(CASE WHEN entry_type = 'credit' THEN amount_tambala ELSE -amount_tambala END), 0)
		FROM ledger_entries WHERE account_id = $1`, merchantID).Scan(&merchantBalance); err != nil {
		t.Fatalf("read merchant balance: %v", err)
	}
	if err := db.QueryRow(`
		SELECT COALESCE(SUM(CASE WHEN entry_type = 'credit' THEN amount_tambala ELSE -amount_tambala END), 0)
		FROM ledger_entries WHERE account_id = $1`, floatID).Scan(&platformBalance); err != nil {
		t.Fatalf("read platform float balance: %v", err)
	}
	if outstanding != 0 || merchantBalance != 200 || platformBalance != 1000 {
		t.Fatalf("after debt collection: outstanding=%d merchant_balance=%d platform_balance=%d; want 0, 200, 1000", outstanding, merchantBalance, platformBalance)
	}
	var debtTransferCount int
	if err := db.QueryRow(`
		SELECT COUNT(*) FROM transfers WHERE from_account_id = $1 AND to_account_id = $2 AND amount_tambala = 1000`,
		merchantID, floatID).Scan(&debtTransferCount); err != nil {
		t.Fatalf("count merchant debt collection transfers: %v", err)
	}
	if debtTransferCount != 1 {
		t.Fatalf("merchant debt collection transfers = %d, want 1", debtTransferCount)
	}
	assertMerchantDebtLedger(t, db)
}

func assertMerchantDebtLedger(t *testing.T, db *sql.DB) {
	t.Helper()
	check, err := ledger.CheckLedger(context.Background(), db)
	if err != nil {
		t.Fatalf("ledger check after refund debt operation: %v (check=%+v)", err, check)
	}
	if !check.Balanced() {
		t.Fatalf("ledger is unbalanced after refund debt operation: %+v", check)
	}
}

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

func TestHandlerRejectsInvalidPaymentsWithClearStatusAndError(t *testing.T) {
	tests := []struct {
		name       string
		request    Request
		setup      func(*testing.T, *sql.DB)
		wantStatus int
		wantError  string
	}{
		{
			name:       "zero amount",
			request:    Request{Type: "p2p", FromAccountID: fromID, RecipientAccountID: toID, AmountTambala: 0},
			wantStatus: http.StatusBadRequest,
			wantError:  "invalid payment: sender and positive amount_tambala are required",
		},
		{
			name:       "negative amount",
			request:    Request{Type: "p2p", FromAccountID: fromID, RecipientAccountID: toID, AmountTambala: -1},
			wantStatus: http.StatusBadRequest,
			wantError:  "invalid payment: sender and positive amount_tambala are required",
		},
		{
			name:       "unknown recipient",
			request:    Request{Type: "p2p", FromAccountID: fromID, RecipientAccountID: secondToID, AmountTambala: 100},
			wantStatus: http.StatusNotFound,
			wantError:  ledger.ErrAccountNotFound.Error(),
		},
		{
			name:    "inactive recipient",
			request: Request{Type: "p2p", FromAccountID: fromID, RecipientAccountID: toID, AmountTambala: 100},
			setup: func(t *testing.T, db *sql.DB) {
				if _, err := db.Exec(`UPDATE accounts SET status = 'inactive' WHERE id = $1`, toID); err != nil {
					t.Fatalf("deactivate recipient account: %v", err)
				}
			},
			wantStatus: http.StatusUnprocessableEntity,
			wantError:  ledger.ErrAccountInactive.Error(),
		},
		{
			name: "suspended merchant",
			request: Request{
				Type: "merchant", FromAccountID: fromID, MerchantCode: "SUSPENDED-DEMO", AmountTambala: 100,
			},
			setup: func(t *testing.T, db *sql.DB) {
				if _, err := db.Exec(`
					INSERT INTO merchants (id, account_id, merchant_code, display_name, status)
					VALUES ($1, $2, 'SUSPENDED-DEMO', 'Suspended demo merchant', 'suspended')`,
					merchantID, merchantID); err != nil {
					t.Fatalf("insert suspended merchant: %v", err)
				}
			},
			wantStatus: http.StatusUnprocessableEntity,
			wantError:  ledger.ErrAccountInactive.Error(),
		},
		{
			name:       "insufficient balance",
			request:    Request{Type: "p2p", FromAccountID: fromID, RecipientAccountID: toID, AmountTambala: 501},
			wantStatus: http.StatusUnprocessableEntity,
			wantError:  ledger.ErrInsufficientBalance.Error(),
		},
		{
			name:       "wrong payment type",
			request:    Request{Type: "cash", FromAccountID: fromID, RecipientAccountID: toID, AmountTambala: 100},
			wantStatus: http.StatusBadRequest,
			wantError:  "invalid payment: type must be merchant or p2p",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			db := testdb.Database(t)
			for _, account := range []struct {
				id   string
				kind string
			}{
				{sourceID, "user"},
				{fromID, "user"},
				{toID, "user"},
				{merchantID, "merchant"},
			} {
				if _, err := db.Exec(`INSERT INTO accounts (id, account_type, display_name) VALUES ($1, $2, $3)`, account.id, account.kind, account.id); err != nil {
					t.Fatalf("insert account %s: %v", account.id, err)
				}
			}
			if _, err := db.Exec(`
				INSERT INTO transfers (id, from_account_id, to_account_id, amount_tambala)
				VALUES ($1, $2, $3, 500)`, fundingID, sourceID, fromID); err != nil {
				t.Fatalf("insert wallet funding transfer: %v", err)
			}
			if _, err := db.Exec(`
				INSERT INTO ledger_entries (transfer_id, account_id, entry_type, amount_tambala)
				VALUES ($1, $2, 'debit', 500), ($1, $3, 'credit', 500)`, fundingID, sourceID, fromID); err != nil {
				t.Fatalf("insert wallet funding entries: %v", err)
			}
			if test.setup != nil {
				test.setup(t, db)
			}

			body, err := json.Marshal(test.request)
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPost, "/payments", bytes.NewReader(body))
			req.Header.Set("Idempotency-Key", "invalid-"+strings.ReplaceAll(test.name, " ", "-"))
			response := httptest.NewRecorder()
			NewHandler(db).ServeHTTP(response, req)

			if response.Code != test.wantStatus {
				t.Fatalf("got HTTP %d, want %d: %s", response.Code, test.wantStatus, response.Body.String())
			}
			var errorResponse struct {
				Error string `json:"error"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &errorResponse); err != nil {
				t.Fatalf("decode error response: %v", err)
			}
			if errorResponse.Error != test.wantError {
				t.Fatalf("error = %q, want %q", errorResponse.Error, test.wantError)
			}
		})
	}
}

func TestConcurrentPaymentsCannotOverspendWallet(t *testing.T) {
	db := testdb.Database(t)
	for _, id := range []string{sourceID, fromID, toID, secondToID} {
		if _, err := db.Exec(`INSERT INTO accounts (id, account_type, display_name) VALUES ($1, 'user', $2)`, id, id); err != nil {
			t.Fatalf("insert account %s: %v", id, err)
		}
	}
	if _, err := db.Exec(`INSERT INTO transfers (id, from_account_id, to_account_id, amount_tambala) VALUES ($1, $2, $3, 100)`, fundingID, sourceID, fromID); err != nil {
		t.Fatalf("insert wallet funding transfer: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO ledger_entries (transfer_id, account_id, entry_type, amount_tambala) VALUES ($1, $2, 'debit', 100), ($1, $3, 'credit', 100)`, fundingID, sourceID, fromID); err != nil {
		t.Fatalf("insert wallet funding entries: %v", err)
	}

	type outcome struct {
		response Response
		err      error
	}
	start := make(chan struct{})
	results := make(chan outcome, 2)
	requests := []struct {
		key       string
		recipient string
	}{
		{key: "concurrent-payment-1", recipient: toID},
		{key: "concurrent-payment-2", recipient: secondToID},
	}
	var ready sync.WaitGroup
	ready.Add(len(requests))
	for _, payment := range requests {
		payment := payment
		go func() {
			ready.Done()
			<-start
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			response, _, err := (Service{DB: db}).Create(ctx, payment.key, Request{
				Type: "p2p", FromAccountID: fromID, RecipientAccountID: payment.recipient, AmountTambala: 100,
			})
			results <- outcome{response: response, err: err}
		}()
	}
	ready.Wait()
	close(start)

	successes, insufficientFunds := 0, 0
	for range requests {
		result := <-results
		switch {
		case result.err == nil:
			successes++
			if result.response.TransferID == "" || result.response.AmountTambala != 100 {
				t.Errorf("successful payment returned unexpected response: %+v", result.response)
			}
		case errors.Is(result.err, ledger.ErrInsufficientBalance):
			insufficientFunds++
		default:
			t.Fatalf("payment failed unexpectedly: %v", result.err)
		}
	}
	if successes != 1 || insufficientFunds != 1 {
		t.Fatalf("got %d successful payments and %d insufficient-funds failures; want one of each", successes, insufficientFunds)
	}

	var balance int64
	if err := db.QueryRow(`
		SELECT COALESCE(SUM(CASE WHEN entry_type = 'credit' THEN amount_tambala ELSE -amount_tambala END), 0)
		FROM ledger_entries WHERE account_id = $1`, fromID).Scan(&balance); err != nil {
		t.Fatalf("read wallet balance: %v", err)
	}
	if balance < 0 {
		t.Fatalf("wallet balance is negative: %d tambala", balance)
	}
	if balance != 0 {
		t.Fatalf("wallet balance = %d tambala, want 0 after one payment", balance)
	}

	var paymentTransfers, paymentEntries, idempotencyRows int
	if err := db.QueryRow(`SELECT COUNT(*) FROM transfers WHERE from_account_id = $1`, fromID).Scan(&paymentTransfers); err != nil {
		t.Fatalf("count wallet payment transfers: %v", err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM ledger_entries le JOIN transfers t ON t.id = le.transfer_id WHERE t.from_account_id = $1`, fromID).Scan(&paymentEntries); err != nil {
		t.Fatalf("count wallet payment entries: %v", err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM idempotency_keys WHERE key IN ($1, $2)`, requests[0].key, requests[1].key).Scan(&idempotencyRows); err != nil {
		t.Fatalf("count payment idempotency keys: %v", err)
	}
	if paymentTransfers != 1 || paymentEntries != 2 || idempotencyRows != 1 {
		t.Fatalf("unexpected persisted payment state: transfers=%d entries=%d idempotency_keys=%d", paymentTransfers, paymentEntries, idempotencyRows)
	}

	check, err := ledger.CheckLedger(context.Background(), db)
	if err != nil {
		t.Fatalf("ledger is not balanced after concurrent payments: check=%+v error=%v", check, err)
	}
}

func TestHandlerIdempotencyReplayCreatesOneLedgerTransfer(t *testing.T) {
	db := testdb.Database(t)
	for _, id := range []string{sourceID, fromID, toID} {
		if _, err := db.Exec(`INSERT INTO accounts (id, account_type, display_name) VALUES ($1, 'user', $2)`, id, id); err != nil {
			t.Fatalf("insert account %s: %v", id, err)
		}
	}
	if _, err := db.Exec(`INSERT INTO transfers (id, from_account_id, to_account_id, amount_tambala) VALUES ($1, $2, $3, 500)`, fundingID, sourceID, fromID); err != nil {
		t.Fatalf("insert wallet funding transfer: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO ledger_entries (transfer_id, account_id, entry_type, amount_tambala) VALUES ($1, $2, 'debit', 500), ($1, $3, 'credit', 500)`, fundingID, sourceID, fromID); err != nil {
		t.Fatalf("insert wallet funding entries: %v", err)
	}

	request := Request{Type: "p2p", FromAccountID: fromID, RecipientAccountID: toID, AmountTambala: 200}
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	handler := NewHandler(db)
	const key = "same-key-replay-test"
	send := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/payments", bytes.NewReader(body))
		req.Header.Set("Idempotency-Key", key)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response
	}

	firstResponse := send()
	if firstResponse.Code != 201 {
		t.Fatalf("first request returned HTTP %d, want 201: %s", firstResponse.Code, firstResponse.Body.String())
	}
	retryResponse := send()
	if retryResponse.Code != 200 {
		t.Fatalf("retry returned HTTP %d, want 200: %s", retryResponse.Code, retryResponse.Body.String())
	}
	if !bytes.Equal(firstResponse.Body.Bytes(), retryResponse.Body.Bytes()) {
		t.Fatalf("retry response differs: first %s, retry %s", firstResponse.Body.Bytes(), retryResponse.Body.Bytes())
	}

	var payments, paymentEntries, idempotencyKeys int
	if err := db.QueryRow(`SELECT COUNT(*) FROM transfers WHERE from_account_id = $1 AND to_account_id = $2`, fromID, toID).Scan(&payments); err != nil {
		t.Fatalf("count payment transfers: %v", err)
	}
	if err := db.QueryRow(`
		SELECT COUNT(*) FROM ledger_entries le JOIN transfers t ON t.id = le.transfer_id
		WHERE t.from_account_id = $1 AND t.to_account_id = $2`, fromID, toID).Scan(&paymentEntries); err != nil {
		t.Fatalf("count payment ledger entries: %v", err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM idempotency_keys WHERE key = $1`, key).Scan(&idempotencyKeys); err != nil {
		t.Fatalf("count idempotency keys: %v", err)
	}
	if payments != 1 || paymentEntries != 2 || idempotencyKeys != 1 {
		t.Fatalf("unexpected replay state: transfers=%d ledger_entries=%d idempotency_keys=%d; want 1, 2, 1", payments, paymentEntries, idempotencyKeys)
	}
}

func TestHandlerRejectsDifferentBodyForUsedIdempotencyKey(t *testing.T) {
	db := testdb.Database(t)
	for _, id := range []string{sourceID, fromID, toID} {
		if _, err := db.Exec(`INSERT INTO accounts (id, account_type, display_name) VALUES ($1, 'user', $2)`, id, id); err != nil {
			t.Fatalf("insert account %s: %v", id, err)
		}
	}
	if _, err := db.Exec(`INSERT INTO transfers (id, from_account_id, to_account_id, amount_tambala) VALUES ($1, $2, $3, 500)`, fundingID, sourceID, fromID); err != nil {
		t.Fatalf("insert wallet funding transfer: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO ledger_entries (transfer_id, account_id, entry_type, amount_tambala) VALUES ($1, $2, 'debit', 500), ($1, $3, 'credit', 500)`, fundingID, sourceID, fromID); err != nil {
		t.Fatalf("insert wallet funding entries: %v", err)
	}

	handler := NewHandler(db)
	const key = "different-body-same-key"
	send := func(request Request) *httptest.ResponseRecorder {
		body, err := json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("POST", "/payments", bytes.NewReader(body))
		req.Header.Set("Idempotency-Key", key)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response
	}

	firstResponse := send(Request{Type: "p2p", FromAccountID: fromID, RecipientAccountID: toID, AmountTambala: 200})
	if firstResponse.Code != 201 {
		t.Fatalf("first request returned HTTP %d, want 201: %s", firstResponse.Code, firstResponse.Body.String())
	}
	conflictingResponse := send(Request{Type: "p2p", FromAccountID: fromID, RecipientAccountID: toID, AmountTambala: 201})
	if conflictingResponse.Code != 409 {
		t.Fatalf("request with reused key and different body returned HTTP %d, want 409: %s", conflictingResponse.Code, conflictingResponse.Body.String())
	}
	if !strings.Contains(conflictingResponse.Body.String(), ErrIdempotencyConflict.Error()) {
		t.Fatalf("conflicting request response = %s, want idempotency conflict", conflictingResponse.Body.String())
	}

	var payments, paymentEntries, idempotencyKeys int
	if err := db.QueryRow(`SELECT COUNT(*) FROM transfers WHERE from_account_id = $1 AND to_account_id = $2`, fromID, toID).Scan(&payments); err != nil {
		t.Fatalf("count payment transfers: %v", err)
	}
	if err := db.QueryRow(`
		SELECT COUNT(*) FROM ledger_entries le JOIN transfers t ON t.id = le.transfer_id
		WHERE t.from_account_id = $1 AND t.to_account_id = $2`, fromID, toID).Scan(&paymentEntries); err != nil {
		t.Fatalf("count payment ledger entries: %v", err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM idempotency_keys WHERE key = $1`, key).Scan(&idempotencyKeys); err != nil {
		t.Fatalf("count payment idempotency keys: %v", err)
	}
	if payments != 1 || paymentEntries != 2 || idempotencyKeys != 1 {
		t.Fatalf("conflicting request changed payment state: transfers=%d ledger_entries=%d idempotency_keys=%d; want 1, 2, 1", payments, paymentEntries, idempotencyKeys)
	}
}

func TestConcurrentRequestsWithSameIdempotencyKeyCreateOnePayment(t *testing.T) {
	db := testdb.Database(t)
	for _, id := range []string{sourceID, fromID, toID} {
		if _, err := db.Exec(`INSERT INTO accounts (id, account_type, display_name) VALUES ($1, 'user', $2)`, id, id); err != nil {
			t.Fatalf("insert account %s: %v", id, err)
		}
	}
	if _, err := db.Exec(`INSERT INTO transfers (id, from_account_id, to_account_id, amount_tambala) VALUES ($1, $2, $3, 500)`, fundingID, sourceID, fromID); err != nil {
		t.Fatalf("insert wallet funding transfer: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO ledger_entries (transfer_id, account_id, entry_type, amount_tambala) VALUES ($1, $2, 'debit', 500), ($1, $3, 'credit', 500)`, fundingID, sourceID, fromID); err != nil {
		t.Fatalf("insert wallet funding entries: %v", err)
	}

	request := Request{Type: "p2p", FromAccountID: fromID, RecipientAccountID: toID, AmountTambala: 200}
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	handler := NewHandler(db)
	const (
		key            = "parallel-same-key-payment"
		requestCount   = 20
		requestTimeout = 15 * time.Second
	)
	type outcome struct {
		status int
		body   []byte
	}
	start := make(chan struct{})
	results := make(chan outcome, requestCount)
	var ready sync.WaitGroup
	ready.Add(requestCount)
	for i := 0; i < requestCount; i++ {
		go func() {
			ready.Done()
			<-start
			req := httptest.NewRequest("POST", "/payments", bytes.NewReader(body))
			ctx, cancel := context.WithTimeout(req.Context(), requestTimeout)
			defer cancel()
			req.Header.Set("Idempotency-Key", key)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, req.WithContext(ctx))
			results <- outcome{status: response.Code, body: append([]byte(nil), response.Body.Bytes()...)}
		}()
	}
	ready.Wait()
	close(start)

	outcomes := make([]outcome, 0, requestCount)
	var createdResponse []byte
	created, replayed, conflicts := 0, 0, 0
	for i := 0; i < requestCount; i++ {
		result := <-results
		outcomes = append(outcomes, result)
		switch result.status {
		case 201:
			created++
			createdResponse = result.body
		case 200:
			replayed++
		case 409:
			conflicts++
		default:
			t.Fatalf("concurrent request returned HTTP %d: %s", result.status, result.body)
		}
	}
	if created != 1 || replayed+conflicts != requestCount-1 {
		t.Fatalf("got %d created, %d replayed, and %d conflicts; want one created and %d replay/conflict responses", created, replayed, conflicts, requestCount-1)
	}
	for _, result := range outcomes {
		if result.status == 200 && !bytes.Equal(result.body, createdResponse) {
			t.Errorf("replay response differs: created %s, replay %s", createdResponse, result.body)
		}
	}

	var paymentTransfers, paymentEntries, idempotencyRows int
	if err := db.QueryRow(`SELECT COUNT(*) FROM transfers WHERE from_account_id = $1 AND to_account_id = $2`, fromID, toID).Scan(&paymentTransfers); err != nil {
		t.Fatalf("count payment transfers: %v", err)
	}
	if err := db.QueryRow(`
		SELECT COUNT(*) FROM ledger_entries le JOIN transfers t ON t.id = le.transfer_id
		WHERE t.from_account_id = $1 AND t.to_account_id = $2`, fromID, toID).Scan(&paymentEntries); err != nil {
		t.Fatalf("count payment ledger entries: %v", err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM idempotency_keys WHERE key = $1`, key).Scan(&idempotencyRows); err != nil {
		t.Fatalf("count payment idempotency keys: %v", err)
	}
	if paymentTransfers != 1 || paymentEntries != 2 || idempotencyRows != 1 {
		t.Fatalf("unexpected concurrent payment state: transfers=%d ledger_entries=%d idempotency_keys=%d; want 1, 2, 1", paymentTransfers, paymentEntries, idempotencyRows)
	}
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
	mock.ExpectQuery("SELECT account_type FROM accounts WHERE id = $1").
		WithArgs(merchantID).
		WillReturnRows(sqlmock.NewRows([]string{"account_type"}).AddRow("merchant"))
	mock.ExpectQuery("FROM merchant_refund_debts").
		WithArgs(merchantID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "platform_float_account_id", "outstanding_tambala"}))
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

func TestInvalidPINAndPasswordInputNeverAppearInResponsesOrLogs(t *testing.T) {
	db, mock := newPaymentMock(t)
	pinHash, err := pins.Hash("1234")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	pinService := &pins.Service{DB: db, Now: func() time.Time { return now }}
	handler := Handler{Service: Service{DB: db, PINs: pinService}}
	request := Request{Type: "p2p", FromAccountID: fromID, RecipientAccountID: toID, AmountTambala: 100}
	requestBody, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO ussd_pin_attempts").
		WithArgs(fromID, "device-12345678").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("SELECT failed_attempts,window_started_at,locked_until").
		WithArgs(fromID, "device-12345678").
		WillReturnRows(sqlmock.NewRows([]string{"failed_attempts", "window_started_at", "locked_until"}).AddRow(0, now, nil))
	mock.ExpectQuery("SELECT pin_hash FROM accounts").
		WithArgs(fromID).
		WillReturnRows(sqlmock.NewRows([]string{"pin_hash"}).AddRow(pinHash))
	mock.ExpectExec("UPDATE ussd_pin_attempts SET failed_attempts").
		WithArgs(fromID, "device-12345678", 1, now, nil).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	var logs bytes.Buffer
	previousLogWriter := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(previousLogWriter) })

	const wrongPIN = "9999"
	pinRequest := httptest.NewRequest(http.MethodPost, "/payments", bytes.NewReader(requestBody))
	pinRequest.Header.Set("Idempotency-Key", "pin-secret-check")
	pinRequest.Header.Set("X-USSD-PIN", wrongPIN)
	pinRequest.Header.Set("X-USSD-Device", "device-12345678")
	pinResponse := httptest.NewRecorder()
	handler.ServeHTTP(pinResponse, pinRequest)
	if pinResponse.Code != http.StatusUnauthorized {
		t.Fatalf("wrong PIN returned HTTP %d: %s", pinResponse.Code, pinResponse.Body.String())
	}

	const password = "password-secret-marker"
	passwordBody := strings.TrimSuffix(string(requestBody), "}") + `,"password":"` + password + `"}`
	passwordRequest := httptest.NewRequest(http.MethodPost, "/payments", strings.NewReader(passwordBody))
	passwordRequest.Header.Set("Idempotency-Key", "password-secret-check")
	passwordResponse := httptest.NewRecorder()
	handler.ServeHTTP(passwordResponse, passwordRequest)
	if passwordResponse.Code != http.StatusBadRequest {
		t.Fatalf("unsupported password field returned HTTP %d", passwordResponse.Code)
	}

	for _, secret := range []string{wrongPIN, password} {
		if strings.Contains(pinResponse.Body.String(), secret) || strings.Contains(passwordResponse.Body.String(), secret) || strings.Contains(logs.String(), secret) {
			t.Fatalf("sensitive value was exposed in API output or logs: %q", secret)
		}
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
	mock.ExpectExec("UPDATE provider_payments SET status = 'paid'").
		WithArgs(pending.PaymentID).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("SELECT status FROM provider_payments WHERE id = $1").
		WithArgs(pending.PaymentID).
		WillReturnRows(sqlmock.NewRows([]string{"status"}).AddRow("paid"))
	mock.ExpectCommit()

	retryRequest := httptest.NewRequest("POST", "/payments", bytes.NewReader(requestBody))
	retryRequest.Header.Set("Idempotency-Key", key)
	retryResponse := httptest.NewRecorder()
	Handler{Service: service}.ServeHTTP(retryResponse, retryRequest)
	var paid Response
	if err := json.Unmarshal(retryResponse.Body.Bytes(), &paid); err != nil {
		t.Fatal(err)
	}
	if retryResponse.Code != 202 || paid.Status != "paid" || paid.TransferID != "" || paid.PaymentID != pending.PaymentID {
		t.Fatalf("retry response HTTP %d, payload %+v; want paid but not settled", retryResponse.Code, paid)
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
		WillReturnRows(sqlmock.NewRows([]string{"request_hash", "transfer_id"}).AddRow(hash[:], nil))
	mock.ExpectQuery("FROM provider_payments WHERE idempotency_key = $1").
		WithArgs(key).
		WillReturnRows(sqlmock.NewRows([]string{"id", "provider", "from_account_id", "to_account_id", "amount_tambala", "status", "transfer_id"}).
			AddRow(paid.PaymentID, providers.Airtel, fromID, toID, int64(300), "paid", nil))
	mock.ExpectCommit()
	third, thirdReplay, err := service.Create(context.Background(), key, request)
	if err != nil || !thirdReplay || third.Status != "paid" || third.PaymentID != paid.PaymentID {
		t.Fatalf("third result %+v replay=%t error=%v; want original paid state", third, thirdReplay, err)
	}
	if provider.SuccessfulCharges() != 1 {
		t.Fatalf("replay performed %d external charges, want one", provider.SuccessfulCharges())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

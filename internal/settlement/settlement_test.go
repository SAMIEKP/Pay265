package settlement

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

const (
	fromID = "00000000-0000-4000-8000-000000000001"
	toID   = "00000000-0000-4000-8000-000000000002"
	payID  = "61000000-0000-4000-8000-000000000001"
	key    = "settlement-test-key"
)

func TestRunSettlesPaidPaymentOnce(t *testing.T) {
	db, mock := settlementMock(t)
	expectNoExpiredReversals(mock)
	mock.ExpectBegin()
	mock.ExpectQuery("FROM provider_payments WHERE status = 'paid'").
		WillReturnRows(sqlmock.NewRows([]string{"id", "idempotency_key", "from_account_id", "to_account_id", "amount_tambala"}).
			AddRow(payID, key, fromID, toID, int64(450)))
	mock.ExpectExec("UPDATE provider_payments SET status = 'settling'").
		WithArgs(payID).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("SELECT id, status FROM accounts").
		WithArgs(fromID, toID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "status"}).AddRow(fromID, "active").AddRow(toID, "active"))
	mock.ExpectQuery("FROM ledger_entries WHERE account_id = $1").
		WithArgs(fromID).
		WillReturnRows(sqlmock.NewRows([]string{"balance"}).AddRow(int64(1000)))
	mock.ExpectExec("INSERT INTO transfers").
		WithArgs(sqlmock.AnyArg(), fromID, toID, int64(450)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO ledger_entries").
		WithArgs(sqlmock.AnyArg(), fromID, toID, int64(450)).
		WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectQuery("SELECT account_type FROM accounts WHERE id = $1").
		WithArgs(toID).
		WillReturnRows(sqlmock.NewRows([]string{"account_type"}).AddRow("user"))
	mock.ExpectExec("UPDATE provider_payments SET status = 'settled'").
		WithArgs(payID, sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("UPDATE idempotency_keys SET transfer_id").
		WithArgs(key, sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	// No other paid rows remain in this run.
	expectNoPaidRows(mock)
	result, err := Run(context.Background(), db)
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if result.SettledPayments != 1 || result.TotalTambala != 450 {
		t.Fatalf("unexpected result: %+v", result)
	}

	// A later morning run must not post another transfer.
	expectNoExpiredReversals(mock)
	expectNoPaidRows(mock)
	second, err := Run(context.Background(), db)
	if err != nil || second.SettledPayments != 0 {
		t.Fatalf("second Run returned %+v, error %v", second, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func expectNoExpiredReversals(mock sqlmock.Sqlmock) {
	mock.ExpectBegin()
	mock.ExpectQuery("FROM reversal_requests").
		WillReturnRows(sqlmock.NewRows([]string{"id", "sender_account_id", "recipient_account_id", "amount_tambala"}))
	mock.ExpectCommit()
}

func expectNoPaidRows(mock sqlmock.Sqlmock) {
	mock.ExpectBegin()
	mock.ExpectQuery("FROM provider_payments WHERE status = 'paid'").
		WillReturnRows(sqlmock.NewRows([]string{"id", "idempotency_key", "from_account_id", "to_account_id", "amount_tambala"}))
	mock.ExpectCommit()
}

func settlementMock(t *testing.T) (*sql.DB, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherFunc(func(expected, actual string) error {
		if !strings.Contains(strings.Join(strings.Fields(actual), " "), strings.Join(strings.Fields(expected), " ")) {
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

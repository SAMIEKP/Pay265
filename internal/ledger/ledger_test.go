package ledger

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
)

func newMockDB(t *testing.T) (*sql.DB, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherFunc(func(expected, actual string) error {
		if strings.Join(strings.Fields(expected), " ") != strings.Join(strings.Fields(actual), " ") {
			return errors.New("SQL did not match")
		}
		return nil
	})))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, mock
}

func expectAccountsLocked(mock sqlmock.Sqlmock) {
	mock.ExpectQuery(`SELECT id, status FROM accounts
		WHERE id IN ($1, $2)
		ORDER BY id
		FOR UPDATE`).
		WithArgs(fromID, toID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "status"}).AddRow(fromID, "active").AddRow(toID, "active"))
}

func expectBalance(mock sqlmock.Sqlmock, balance int64) {
	mock.ExpectQuery(`SELECT COALESCE(SUM(CASE WHEN entry_type = 'credit' THEN amount_tambala ELSE -amount_tambala END), 0)
		- COALESCE((SELECT SUM(amount_tambala) FROM provider_payments WHERE from_account_id = $1 AND status IN ('pending', 'paid')), 0)
		- COALESCE((SELECT SUM(amount_tambala) FROM reversal_requests WHERE recipient_account_id = $1 AND status = 'pending'), 0)
		FROM ledger_entries WHERE account_id = $1`).
		WithArgs(fromID).
		WillReturnRows(sqlmock.NewRows([]string{"balance"}).AddRow(balance))
}

func TestPostTransferBalanced(t *testing.T) {
	db, mock := newMockDB(t)
	mock.ExpectBegin()
	expectAccountsLocked(mock)
	expectBalance(mock, 1000)
	mock.ExpectExec(`INSERT INTO transfers (id, from_account_id, to_account_id, amount_tambala)
		VALUES ($1, $2, $3, $4)`).
		WithArgs(sqlmock.AnyArg(), fromID, toID, int64(250)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`INSERT INTO ledger_entries (transfer_id, account_id, entry_type, amount_tambala)
		VALUES ($1, $2, 'debit', $4), ($1, $3, 'credit', $4)`).
		WithArgs(sqlmock.AnyArg(), fromID, toID, int64(250)).
		WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectCommit()

	transferID, err := PostTransfer(context.Background(), db, fromID, toID, 250)
	if err != nil {
		t.Fatalf("PostTransfer returned error: %v", err)
	}
	if transferID == "" {
		t.Fatal("PostTransfer returned an empty transfer id")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestPostTransferInsufficientBalance(t *testing.T) {
	db, mock := newMockDB(t)
	mock.ExpectBegin()
	expectAccountsLocked(mock)
	expectBalance(mock, 99)
	mock.ExpectRollback()

	_, err := PostTransfer(context.Background(), db, fromID, toID, 100)
	if !errors.Is(err, ErrInsufficientBalance) {
		t.Fatalf("expected ErrInsufficientBalance, got %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestPostTransferRollsBackWhenLedgerInsertFails(t *testing.T) {
	db, mock := newMockDB(t)
	mock.ExpectBegin()
	expectAccountsLocked(mock)
	expectBalance(mock, 1000)
	mock.ExpectExec(`INSERT INTO transfers (id, from_account_id, to_account_id, amount_tambala)
		VALUES ($1, $2, $3, $4)`).
		WithArgs(sqlmock.AnyArg(), fromID, toID, int64(250)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`INSERT INTO ledger_entries (transfer_id, account_id, entry_type, amount_tambala)
		VALUES ($1, $2, 'debit', $4), ($1, $3, 'credit', $4)`).
		WithArgs(sqlmock.AnyArg(), fromID, toID, int64(250)).
		WillReturnError(errors.New("simulated insert failure"))
	mock.ExpectRollback()

	_, err := PostTransfer(context.Background(), db, fromID, toID, 250)
	if err == nil || !strings.Contains(err.Error(), "simulated insert failure") {
		t.Fatalf("expected simulated insert failure, got %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestCheckLedgerReportsEqualDebitsAndCredits(t *testing.T) {
	db, mock := newMockDB(t)
	mock.ExpectQuery(`SELECT
			COALESCE(SUM(amount_tambala) FILTER (WHERE entry_type = 'debit'), 0),
			COALESCE(SUM(amount_tambala) FILTER (WHERE entry_type = 'credit'), 0),
			(SELECT COUNT(*) FROM (
				SELECT t.id
				FROM transfers t
				LEFT JOIN ledger_entries le ON le.transfer_id = t.id
				GROUP BY t.id, t.amount_tambala
				HAVING COUNT(*) FILTER (WHERE le.entry_type = 'debit') <> 1
					OR COUNT(*) FILTER (WHERE le.entry_type = 'credit') <> 1
					OR COUNT(*) FILTER (WHERE le.entry_type = 'debit' AND le.account_id <> t.from_account_id) <> 0
					OR COUNT(*) FILTER (WHERE le.entry_type = 'credit' AND le.account_id <> t.to_account_id) <> 0
					OR COALESCE(SUM(le.amount_tambala) FILTER (WHERE le.entry_type = 'debit'), 0) <> t.amount_tambala
					OR COALESCE(SUM(le.amount_tambala) FILTER (WHERE le.entry_type = 'credit'), 0) <> t.amount_tambala
			) bad_transfers)
		FROM ledger_entries`).
		WillReturnRows(sqlmock.NewRows([]string{"debits", "credits", "bad_transfers"}).AddRow(int64(250), int64(250), int64(0)))

	check, err := CheckLedger(context.Background(), db)
	if err != nil {
		t.Fatalf("CheckLedger returned error: %v", err)
	}
	if check.DebitTambala != 250 || check.CreditTambala != 250 || !check.Balanced() {
		t.Fatalf("unexpected ledger check: %+v", check)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

package seed

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func expectSeedRun(mock sqlmock.Sqlmock, reset bool) {
	mock.ExpectBegin()
	if reset {
		mock.ExpectExec("TRUNCATE accounts RESTART IDENTITY CASCADE").
			WillReturnResult(sqlmock.NewResult(0, 0))
	}
	for _, item := range accounts {
		var pinHash any
		if item.typeName == "user" {
			pinHash = sqlmock.AnyArg()
		}
		mock.ExpectExec("INSERT INTO accounts").
			WithArgs(item.id, item.typeName, item.displayName, pinHash).
			WillReturnResult(sqlmock.NewResult(0, 1))
	}
	for _, item := range openingBalances {
		mock.ExpectExec("INSERT INTO transfers").WithArgs(item.transferID, item.fromID, item.toID, item.amount).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectExec("INSERT INTO ledger_entries").WithArgs(item.transferID, item.fromID, item.toID, item.amount).WillReturnResult(sqlmock.NewResult(0, 2))
	}
	for _, item := range users {
		mock.ExpectExec("INSERT INTO users").
			WithArgs(item.id, item.accountID, item.fullName, item.phone).
			WillReturnResult(sqlmock.NewResult(0, 1))
	}
	for _, item := range merchants {
		mock.ExpectExec("INSERT INTO merchants").
			WithArgs(item.id, item.accountID, item.code, item.displayName).
			WillReturnResult(sqlmock.NewResult(0, 1))
	}
	for _, item := range wallets {
		mock.ExpectExec("INSERT INTO provider_wallets").
			WithArgs(item.id, item.accountID, item.provider, item.reference).
			WillReturnResult(sqlmock.NewResult(0, 1))
	}
	mock.ExpectCommit()
}

func TestSeedCanRepeatAndReset(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	expectSeedRun(mock, false)
	expectSeedRun(mock, false)
	expectSeedRun(mock, true)
	for _, reset := range []bool{false, false, true} {
		if err := Seed(context.Background(), db, reset); err != nil {
			t.Fatalf("Seed(reset=%t) returned error: %v", reset, err)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

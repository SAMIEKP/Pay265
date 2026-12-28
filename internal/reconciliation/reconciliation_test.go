package reconciliation

import (
	"context"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestReconcileMatchesProviderReport(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	mock.ExpectQuery("SELECT provider, amount_tambala, status, transfer_id FROM provider_payments").
		WithArgs("pay-1").WillReturnRows(sqlmock.NewRows([]string{"provider", "amount_tambala", "status", "transfer_id"}).AddRow("airtel", int64(500), "settled", "transfer-1"))
	mock.ExpectQuery("FROM ledger_entries WHERE transfer_id = \\$1").
		WithArgs("transfer-1").WillReturnRows(sqlmock.NewRows([]string{"debits", "credits"}).AddRow(int64(500), int64(500)))
	mock.ExpectQuery("SELECT id FROM provider_payments WHERE status = 'settled'").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("pay-1"))

	result, err := Reconcile(context.Background(), db, strings.NewReader("payment_id,provider,amount_tambala\npay-1,airtel,500\n"))
	if err != nil {
		t.Fatal(err)
	}
	if result.Matched != 1 || len(result.Mismatches) != 0 {
		t.Fatalf("reconciliation result %+v; want one match and no mismatches", result)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestReconcileDetectsAlteredProviderAmount(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectQuery("SELECT provider, amount_tambala, status, transfer_id FROM provider_payments").
		WithArgs("pay-1").WillReturnRows(sqlmock.NewRows([]string{"provider", "amount_tambala", "status", "transfer_id"}).AddRow("airtel", int64(500), "settled", "transfer-1"))
	mock.ExpectQuery("FROM ledger_entries WHERE transfer_id = \\$1").
		WithArgs("transfer-1").WillReturnRows(sqlmock.NewRows([]string{"debits", "credits"}).AddRow(int64(500), int64(500)))
	mock.ExpectQuery("SELECT id FROM provider_payments WHERE status = 'settled'").
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow("pay-1"))
	result, err := Reconcile(context.Background(), db, strings.NewReader("payment_id,provider,amount_tambala\npay-1,airtel,550\n"))
	if err != nil {
		t.Fatal(err)
	}
	if result.Matched != 0 || len(result.Mismatches) != 1 || len(result.Mismatches[0].Reasons) != 1 || result.Mismatches[0].Reasons[0] != "amount_mismatch" {
		t.Fatalf("reconciliation result %+v; want altered amount mismatch", result)
	}
	if result.Mismatches[0].ReportAmountTambala == nil || *result.Mismatches[0].ReportAmountTambala != 550 {
		t.Fatalf("report amount not captured: %+v", result.Mismatches[0])
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestReconcileFlagsPaidPaymentWithoutLedgerTransfer(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectQuery("SELECT provider, amount_tambala, status, transfer_id FROM provider_payments").
		WithArgs("pay-2").WillReturnRows(sqlmock.NewRows([]string{"provider", "amount_tambala", "status", "transfer_id"}).AddRow("bank", int64(750), "paid", nil))
	mock.ExpectQuery("SELECT id FROM provider_payments WHERE status = 'settled'").WillReturnRows(sqlmock.NewRows([]string{"id"}))
	result, err := Reconcile(context.Background(), db, strings.NewReader("payment_id,provider,amount_tambala\npay-2,bank,750\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Mismatches) != 1 || result.Mismatches[0].Reasons[0] != "ledger_not_settled" {
		t.Fatalf("result %+v; want ledger_not_settled", result)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

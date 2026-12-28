package e2e_test

import (
	"bytes"
	"context"
	"database/sql"
	"testing"

	"pay265/internal/ledger"
	"pay265/internal/merchants"
	"pay265/internal/payments"
	"pay265/internal/providers"
	"pay265/internal/qr"
	"pay265/internal/reconciliation"
	"pay265/internal/refunds"
	"pay265/internal/seed"
	"pay265/internal/settlement"
	"pay265/internal/testdb"
)

const demoPayerID = "10000000-0000-4000-8000-000000000001"

func TestFullDemoStory(t *testing.T) {
	ctx := context.Background()
	db := testdb.Database(t)
	if err := seed.Seed(ctx, db, true); err != nil {
		t.Fatalf("seed demo data: %v", err)
	}
	var seededName string
	if err := db.QueryRowContext(ctx, `SELECT display_name FROM accounts WHERE id = $1`, demoPayerID).Scan(&seededName); err != nil {
		t.Fatalf("read seeded payer: %v", err)
	}
	if seededName != "Fictional User A" {
		t.Fatalf("seeded payer name = %q, want fictional demo user", seededName)
	}

	merchantService := merchants.Service{DB: db}
	merchant, err := merchantService.Create(ctx, merchants.CreateRequest{Name: "Demo Shop", City: "Lilongwe"})
	if err != nil {
		t.Fatalf("create merchant: %v", err)
	}
	if merchant.Status != merchants.Pending || merchant.Code == "" {
		t.Fatalf("new merchant state = %+v, want pending merchant with code", merchant)
	}
	if _, err := db.ExecContext(ctx, `UPDATE merchants SET status = 'active' WHERE merchant_code = $1`, merchant.Code); err != nil {
		t.Fatalf("activate demo merchant: %v", err)
	}
	merchantQR, err := merchantService.QR(ctx, merchant.Code)
	if err != nil {
		t.Fatalf("create merchant QR: %v", err)
	}
	qrData, err := qr.Parse(merchantQR.Payload)
	if err != nil {
		t.Fatalf("parse merchant QR: %v", err)
	}
	if qrData.Type != qr.Merchant || qrData.RecipientID != merchant.Code || qrData.Name != merchant.Name || qrData.City != merchant.City || merchantQR.Status != "active" {
		t.Fatalf("QR data %+v and merchant response %+v do not match", qrData, merchantQR)
	}

	airtel := providers.NewAirtelMock(providers.Options{})
	mpamba := providers.NewMpambaMock(providers.Options{Failures: 1})
	service := payments.Service{DB: db, Providers: map[string]providers.Provider{
		providers.Airtel: airtel,
		providers.Mpamba: mpamba,
	}}
	firstRequest := payments.Request{
		Type: "merchant", FromAccountID: demoPayerID, MerchantCode: qrData.RecipientID,
		Provider: providers.Airtel, AmountTambala: 10000,
	}
	first, replay, err := service.Create(ctx, "e2e-first-payment", firstRequest)
	if err != nil || replay || first.Status != "paid" || first.PaymentID == "" || first.TransferID != "" {
		t.Fatalf("first payment = %+v replay=%t error=%v; want paid provider payment awaiting settlement", first, replay, err)
	}
	firstSettlement, err := settlement.Run(ctx, db)
	if err != nil {
		t.Fatalf("settle first payment: %v", err)
	}
	if firstSettlement.SettledPayments != 1 || firstSettlement.TotalTambala != firstRequest.AmountTambala {
		t.Fatalf("first settlement = %+v, want one payment for %d tambala", firstSettlement, firstRequest.AmountTambala)
	}
	firstTransferID := assertProviderPaymentState(t, ctx, db, first.PaymentID, "settled", firstRequest.AmountTambala)

	secondRequest := payments.Request{
		Type: "merchant", FromAccountID: demoPayerID, MerchantCode: qrData.RecipientID,
		Provider: providers.Mpamba, AmountTambala: 5000,
	}
	second, replay, err := service.Create(ctx, "e2e-retry-payment", secondRequest)
	if err != nil || replay || second.Status != "pending" || second.PaymentID == "" {
		t.Fatalf("failed provider attempt = %+v replay=%t error=%v; want pending payment", second, replay, err)
	}
	assertProviderPaymentState(t, ctx, db, second.PaymentID, "pending", secondRequest.AmountTambala)
	if mpamba.SuccessfulCharges() != 0 || mpamba.Attempts() != 1 {
		t.Fatalf("provider state after failure: charges=%d attempts=%d; want zero charges after one attempt", mpamba.SuccessfulCharges(), mpamba.Attempts())
	}

	retried, replay, err := service.Create(ctx, "e2e-retry-payment", secondRequest)
	if err != nil || !replay || retried.PaymentID != second.PaymentID || retried.Status != "paid" {
		t.Fatalf("provider retry = %+v replay=%t error=%v; want same payment paid once", retried, replay, err)
	}
	if mpamba.SuccessfulCharges() != 1 || mpamba.Attempts() != 2 {
		t.Fatalf("provider state after retry: charges=%d attempts=%d; want one charge over two attempts", mpamba.SuccessfulCharges(), mpamba.Attempts())
	}
	secondSettlement, err := settlement.Run(ctx, db)
	if err != nil {
		t.Fatalf("settle retried payment: %v", err)
	}
	if secondSettlement.SettledPayments != 1 || secondSettlement.TotalTambala != secondRequest.AmountTambala {
		t.Fatalf("retry settlement = %+v, want one payment for %d tambala", secondSettlement, secondRequest.AmountTambala)
	}
	assertProviderPaymentState(t, ctx, db, second.PaymentID, "settled", secondRequest.AmountTambala)

	var merchantAccountID string
	if err := db.QueryRowContext(ctx, `SELECT account_id FROM merchants WHERE merchant_code = $1`, merchant.Code).Scan(&merchantAccountID); err != nil {
		t.Fatalf("read merchant account: %v", err)
	}
	refund, err := refunds.Refund(ctx, db, "e2e-refund", firstTransferID, merchantAccountID, 2500)
	if err != nil {
		t.Fatalf("refund first payment: %v", err)
	}
	if refund.AmountTambala != 2500 || refund.MerchantAmountTambala != 2500 || refund.PlatformAmountTambala != 0 || len(refund.TransferIDs) != 1 {
		t.Fatalf("refund result = %+v, want 2500 tambala from merchant funds", refund)
	}

	var report bytes.Buffer
	if err := reconciliation.WriteProviderReport(ctx, db, &report); err != nil {
		t.Fatalf("write provider report: %v", err)
	}
	reconciled, err := reconciliation.Reconcile(ctx, db, bytes.NewReader(report.Bytes()))
	if err != nil {
		t.Fatalf("reconcile provider report: %v", err)
	}
	if reconciled.Matched != 2 || len(reconciled.Mismatches) != 0 {
		t.Fatalf("reconciliation result = %+v, want two matches and no mismatches", reconciled)
	}

	check, err := ledger.CheckLedger(ctx, db)
	if err != nil {
		t.Fatalf("ledger check: %v (check=%+v)", err, check)
	}
	if !check.Balanced() || check.UnbalancedTransfers != 0 {
		t.Fatalf("ledger check = %+v, want balanced ledger", check)
	}
}

func assertProviderPaymentState(t *testing.T, ctx context.Context, db *sql.DB, paymentID, wantStatus string, wantAmount int64) string {
	t.Helper()
	var status string
	var amount int64
	var transferID sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT status, amount_tambala, transfer_id FROM provider_payments WHERE id = $1`, paymentID).
		Scan(&status, &amount, &transferID); err != nil {
		t.Fatalf("read provider payment %s: %v", paymentID, err)
	}
	if status != wantStatus || amount != wantAmount {
		t.Fatalf("provider payment %s status=%q amount=%d; want status=%q amount=%d", paymentID, status, amount, wantStatus, wantAmount)
	}
	if wantStatus == "settled" && !transferID.Valid {
		t.Fatalf("settled provider payment %s has no transfer ID", paymentID)
	}
	if wantStatus != "settled" && transferID.Valid {
		t.Fatalf("unsettled provider payment %s unexpectedly has transfer %s", paymentID, transferID.String)
	}
	return transferID.String
}

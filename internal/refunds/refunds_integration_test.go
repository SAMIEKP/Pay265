package refunds

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"pay265/internal/ledger"
	"pay265/internal/testdb"
)

const (
	refundSourceID   = "61000000-0000-4000-8000-000000000001"
	refundPayerID    = "61000000-0000-4000-8000-000000000002"
	refundMerchantID = "61000000-0000-4000-8000-000000000003"
	refundFundingID  = "61000000-0000-4000-8000-000000000004"
	refundPaymentID  = "61000000-0000-4000-8000-000000000005"
	failedPaymentID  = "61000000-0000-4000-8000-000000000006"
)

const (
	reversalSourceID   = "62000000-0000-4000-8000-000000000001"
	reversalSenderID   = "62000000-0000-4000-8000-000000000002"
	reversalReceiverID = "62000000-0000-4000-8000-000000000003"
	reversalThirdID    = "62000000-0000-4000-8000-000000000004"
	reversalFundingID  = "62000000-0000-4000-8000-000000000005"
	reversalPaymentID  = "62000000-0000-4000-8000-000000000006"
)

func TestP2PReversalDecisionsHoldFundsAndBalanceLedger(t *testing.T) {
	tests := []struct {
		name          string
		role          string
		approve       bool
		expire        bool
		wantStatus    string
		wantSender    int64
		wantRecipient int64
	}{
		{
			name: "recipient approves",
			role: "recipient", approve: true, wantStatus: "approved",
			wantSender: 700, wantRecipient: 300,
		},
		{
			name: "recipient rejects",
			role: "recipient", approve: false, wantStatus: "rejected",
			wantSender: 300, wantRecipient: 700,
		},
		{
			name:   "no reply expires after time limit",
			expire: true, wantStatus: "expired",
			wantSender: 700, wantRecipient: 300,
		},
		{
			name: "admin approves",
			role: "admin", approve: true, wantStatus: "approved",
			wantSender: 700, wantRecipient: 300,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			db := testdb.Database(t)
			ctx := context.Background()
			seedP2PReversal(t, db)

			request, err := RequestReversal(ctx, db, "reversal-"+test.name, reversalPaymentID, reversalReceiverID, 400)
			if err != nil {
				t.Fatalf("request reversal: %v", err)
			}
			if request.Status != "pending" {
				t.Fatalf("new reversal status = %q, want pending", request.Status)
			}
			assertRefundLedger(t, ctx, db)
			assertReversalFundsHeld(t, ctx, db, 400)

			if test.expire {
				var pendingStatus string
				if err := db.QueryRow(`SELECT status FROM reversal_requests WHERE id = $1`, request.ID).Scan(&pendingStatus); err != nil {
					t.Fatalf("read reversal before deadline: %v", err)
				}
				if pendingStatus != "pending" {
					t.Fatalf("reversal status before deadline = %q, want pending", pendingStatus)
				}
				expired, err := ExpireReversals(ctx, db)
				if err != nil {
					t.Fatalf("expire reversals before deadline: %v", err)
				}
				if expired != 0 {
					t.Fatalf("expired %d reversals before deadline, want 0", expired)
				}
				assertRefundLedger(t, ctx, db)
				assertReversalFundsHeld(t, ctx, db, 400)

				if _, err := db.Exec(`UPDATE reversal_requests SET created_at = now() - interval '73 hours' WHERE id = $1`, request.ID); err != nil {
					t.Fatalf("advance reversal past deadline: %v", err)
				}
				expired, err = ExpireReversals(ctx, db)
				if err != nil {
					t.Fatalf("expire reversal after deadline: %v", err)
				}
				if expired != 1 {
					t.Fatalf("expired %d reversals after deadline, want 1", expired)
				}
				assertRefundLedger(t, ctx, db)
			} else {
				actor := reversalReceiverID
				if test.role == "admin" {
					actor = "demo-admin-account"
				}
				result, err := DecideReversal(ctx, db, request.ID, actor, test.role, test.approve)
				if err != nil {
					t.Fatalf("decide reversal: %v", err)
				}
				if result.Status != test.wantStatus {
					t.Fatalf("decision status = %q, want %q", result.Status, test.wantStatus)
				}
				if test.approve && result.TransferID == "" {
					t.Fatal("approved reversal did not return its transfer ID")
				}
				if !test.approve && result.TransferID != "" {
					t.Fatalf("rejected reversal unexpectedly returned transfer ID %q", result.TransferID)
				}
				assertRefundLedger(t, ctx, db)
			}

			var status string
			var storedTransferID sql.NullString
			if err := db.QueryRow(`SELECT status, transfer_id FROM reversal_requests WHERE id = $1`, request.ID).Scan(&status, &storedTransferID); err != nil {
				t.Fatalf("read final reversal: %v", err)
			}
			if status != test.wantStatus {
				t.Fatalf("stored reversal status = %q, want %q", status, test.wantStatus)
			}
			if test.wantStatus == "approved" || test.wantStatus == "expired" {
				if !storedTransferID.Valid {
					t.Fatal("completed reversal has no stored transfer ID")
				}
			} else if storedTransferID.Valid {
				t.Fatalf("rejected reversal has unexpected transfer ID %q", storedTransferID.String)
			}

			senderBalance := reversalAccountBalance(t, db, reversalSenderID)
			recipientBalance := reversalAccountBalance(t, db, reversalReceiverID)
			if senderBalance != test.wantSender || recipientBalance != test.wantRecipient {
				t.Fatalf("final balances: sender=%d recipient=%d; want sender=%d recipient=%d",
					senderBalance, recipientBalance, test.wantSender, test.wantRecipient)
			}
			assertRefundLedger(t, ctx, db)
		})
	}
}

func seedP2PReversal(t *testing.T, db *sql.DB) {
	t.Helper()
	for _, id := range []string{reversalSourceID, reversalSenderID, reversalReceiverID, reversalThirdID} {
		if _, err := db.Exec(`INSERT INTO accounts (id, account_type, display_name) VALUES ($1, 'user', $2)`, id, id); err != nil {
			t.Fatalf("insert reversal account %s: %v", id, err)
		}
	}
	if _, err := db.Exec(`
		INSERT INTO transfers (id, from_account_id, to_account_id, amount_tambala)
		VALUES ($1, $2, $3, 1000), ($4, $3, $5, 700)`,
		reversalFundingID, reversalSourceID, reversalSenderID, reversalPaymentID, reversalReceiverID); err != nil {
		t.Fatalf("insert reversal funding and payment transfers: %v", err)
	}
	if _, err := db.Exec(`
		INSERT INTO ledger_entries (transfer_id, account_id, entry_type, amount_tambala)
		VALUES
			($1, $2, 'debit', 1000), ($1, $3, 'credit', 1000),
			($4, $3, 'debit', 700), ($4, $5, 'credit', 700)`,
		reversalFundingID, reversalSourceID, reversalSenderID, reversalPaymentID, reversalReceiverID); err != nil {
		t.Fatalf("insert reversal funding and payment ledger entries: %v", err)
	}
}

func assertReversalFundsHeld(t *testing.T, ctx context.Context, db *sql.DB, reversalAmount int64) {
	t.Helper()
	availableSpend := int64(700) - reversalAmount
	if _, err := ledger.PostTransfer(ctx, db, reversalReceiverID, reversalThirdID, availableSpend+1); !errors.Is(err, ledger.ErrInsufficientBalance) {
		t.Fatalf("spending held reversal funds returned %v, want ErrInsufficientBalance", err)
	}
	assertRefundLedger(t, ctx, db)
}

func reversalAccountBalance(t *testing.T, db *sql.DB, accountID string) int64 {
	t.Helper()
	var balance int64
	if err := db.QueryRow(`
		SELECT COALESCE(SUM(CASE WHEN entry_type = 'credit' THEN amount_tambala ELSE -amount_tambala END), 0)
		FROM ledger_entries WHERE account_id = $1`, accountID).Scan(&balance); err != nil {
		t.Fatalf("read reversal account %s balance: %v", accountID, err)
	}
	return balance
}

func TestRefundsMaintainLedgerAndEnforceOriginalAmount(t *testing.T) {
	tests := []struct {
		name string
		run  func(*testing.T, context.Context, testRefundFixture)
	}{
		{
			name: "full refund",
			run: func(t *testing.T, ctx context.Context, fixture testRefundFixture) {
				result, err := Refund(ctx, fixture.db, "full-refund", refundPaymentID, refundMerchantID, 1000)
				if err != nil {
					t.Fatalf("full refund: %v", err)
				}
				if result.AmountTambala != 1000 || result.MerchantAmountTambala != 1000 || result.PlatformAmountTambala != 0 {
					t.Fatalf("unexpected full refund result: %+v", result)
				}
				assertRefundLedger(t, ctx, fixture.db)
			},
		},
		{
			name: "partial refund",
			run: func(t *testing.T, ctx context.Context, fixture testRefundFixture) {
				result, err := Refund(ctx, fixture.db, "partial-refund", refundPaymentID, refundMerchantID, 400)
				if err != nil {
					t.Fatalf("partial refund: %v", err)
				}
				if result.AmountTambala != 400 || result.MerchantAmountTambala != 400 || result.PlatformAmountTambala != 0 {
					t.Fatalf("unexpected partial refund result: %+v", result)
				}
				assertRefundLedger(t, ctx, fixture.db)
			},
		},
		{
			name: "several partial refunds add up to original payment",
			run: func(t *testing.T, ctx context.Context, fixture testRefundFixture) {
				for i, amount := range []int64{300, 300, 400} {
					result, err := Refund(ctx, fixture.db, []string{"partial-1", "partial-2", "partial-3"}[i], refundPaymentID, refundMerchantID, amount)
					if err != nil {
						t.Fatalf("partial refund %d: %v", i+1, err)
					}
					if result.AmountTambala != amount {
						t.Fatalf("partial refund %d amount = %d, want %d", i+1, result.AmountTambala, amount)
					}
					assertRefundLedger(t, ctx, fixture.db)
				}
				var refunded int64
				if err := fixture.db.QueryRow(`SELECT SUM(amount_tambala) FROM refunds WHERE original_transfer_id = $1`, refundPaymentID).Scan(&refunded); err != nil {
					t.Fatalf("sum partial refunds: %v", err)
				}
				if refunded != 1000 {
					t.Fatalf("partial refunds total = %d, want 1000", refunded)
				}
				if _, err := Refund(ctx, fixture.db, "over-total", refundPaymentID, refundMerchantID, 1); !errors.Is(err, ErrRefundLimit) {
					t.Fatalf("refund beyond accumulated total returned %v, want ErrRefundLimit", err)
				}
				assertRefundLedger(t, ctx, fixture.db)
			},
		},
		{
			name: "over-refund fails",
			run: func(t *testing.T, ctx context.Context, fixture testRefundFixture) {
				result, err := Refund(ctx, fixture.db, "within-limit", refundPaymentID, refundMerchantID, 600)
				if err != nil {
					t.Fatalf("initial partial refund: %v", err)
				}
				if result.AmountTambala != 600 {
					t.Fatalf("initial refund amount = %d, want 600", result.AmountTambala)
				}
				assertRefundLedger(t, ctx, fixture.db)

				if _, err := Refund(ctx, fixture.db, "over-limit", refundPaymentID, refundMerchantID, 401); !errors.Is(err, ErrRefundLimit) {
					t.Fatalf("over-refund returned %v, want ErrRefundLimit", err)
				}
				assertRefundLedger(t, ctx, fixture.db)
				assertRefundCount(t, fixture.db, 1)
			},
		},
		{
			name: "double refund is idempotent",
			run: func(t *testing.T, ctx context.Context, fixture testRefundFixture) {
				first, err := Refund(ctx, fixture.db, "double-refund", refundPaymentID, refundMerchantID, 1000)
				if err != nil {
					t.Fatalf("first refund: %v", err)
				}
				assertRefundLedger(t, ctx, fixture.db)

				replay, err := Refund(ctx, fixture.db, "double-refund", refundPaymentID, refundMerchantID, 1000)
				if err != nil {
					t.Fatalf("retry refund: %v", err)
				}
				assertRefundLedger(t, ctx, fixture.db)
				if replay.RefundID != first.RefundID || len(replay.TransferIDs) != len(first.TransferIDs) || replay.TransferIDs[0] != first.TransferIDs[0] {
					t.Fatalf("retry returned a different refund: first=%+v retry=%+v", first, replay)
				}
				if _, err := Refund(ctx, fixture.db, "second-full-refund", refundPaymentID, refundMerchantID, 1000); !errors.Is(err, ErrRefundLimit) {
					t.Fatalf("second full refund returned %v, want ErrRefundLimit", err)
				}
				assertRefundLedger(t, ctx, fixture.db)
				assertRefundCount(t, fixture.db, 1)
			},
		},
		{
			name: "failed payment cannot be refunded",
			run: func(t *testing.T, ctx context.Context, fixture testRefundFixture) {
				if _, err := Refund(ctx, fixture.db, "refund-failed-payment", failedPaymentID, refundMerchantID, 1000); err == nil {
					t.Fatal("refund of payment without a successful transfer unexpectedly succeeded")
				}
				assertRefundLedger(t, ctx, fixture.db)
				assertRefundCount(t, fixture.db, 0)
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fixture := newTestRefundFixture(t)
			test.run(t, context.Background(), fixture)
		})
	}
}

type testRefundFixture struct {
	db *sql.DB
}

func newTestRefundFixture(t *testing.T) testRefundFixture {
	t.Helper()
	db := testdb.Database(t)
	for _, account := range []struct {
		id   string
		kind string
	}{
		{refundSourceID, "user"},
		{refundPayerID, "user"},
		{refundMerchantID, "merchant"},
	} {
		if _, err := db.Exec(`INSERT INTO accounts (id, account_type, display_name) VALUES ($1, $2, $3)`, account.id, account.kind, account.id); err != nil {
			t.Fatalf("insert refund test account %s: %v", account.id, err)
		}
	}
	if _, err := db.Exec(`
		INSERT INTO transfers (id, from_account_id, to_account_id, amount_tambala)
		VALUES ($1, $2, $3, 1000), ($4, $3, $5, 1000)`,
		refundFundingID, refundSourceID, refundPayerID, refundPaymentID, refundMerchantID); err != nil {
		t.Fatalf("insert refund test transfers: %v", err)
	}
	if _, err := db.Exec(`
		INSERT INTO ledger_entries (transfer_id, account_id, entry_type, amount_tambala)
		VALUES
			($1, $2, 'debit', 1000),
			($1, $3, 'credit', 1000),
			($4, $3, 'debit', 1000),
			($4, $5, 'credit', 1000)`,
		refundFundingID, refundSourceID, refundPayerID, refundPaymentID, refundMerchantID); err != nil {
		t.Fatalf("insert refund test ledger entries: %v", err)
	}
	return testRefundFixture{db: db}
}

func assertRefundLedger(t *testing.T, ctx context.Context, db *sql.DB) {
	t.Helper()
	check, err := ledger.CheckLedger(ctx, db)
	if err != nil {
		t.Fatalf("ledger check returned error: %v (check=%+v)", err, check)
	}
	if !check.Balanced() {
		t.Fatalf("ledger is unbalanced after refund operation: %+v", check)
	}
}

func assertRefundCount(t *testing.T, db *sql.DB, want int) {
	t.Helper()
	var got int
	if err := db.QueryRow(`SELECT COUNT(*) FROM refunds`).Scan(&got); err != nil {
		t.Fatalf("count refunds: %v", err)
	}
	if got != want {
		t.Fatalf("refund count = %d, want %d", got, want)
	}
}

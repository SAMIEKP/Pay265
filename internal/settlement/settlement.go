package settlement

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"pay265/internal/ledger"
	"pay265/internal/refunds"
)

type Result struct {
	SettledPayments  int   `json:"settled_payments"`
	TotalTambala     int64 `json:"total_tambala"`
	ExpiredReversals int   `json:"expired_reversals"`
}

// Run settles all provider payments that have been paid by their provider.
// Each payment is committed independently so a failure leaves the remaining
// paid records available for the next scheduled run.
func Run(ctx context.Context, db *sql.DB) (Result, error) {
	var result Result
	expired, err := refunds.ExpireReversals(ctx, db)
	if err != nil {
		return result, fmt.Errorf("expire unanswered reversals: %w", err)
	}
	result.ExpiredReversals = expired
	for {
		settled, amount, found, err := settleNext(ctx, db)
		if err != nil {
			return result, err
		}
		if !found {
			return result, nil
		}
		if settled {
			result.SettledPayments++
			result.TotalTambala += amount
		}
	}
}

func settleNext(ctx context.Context, db *sql.DB) (bool, int64, bool, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, 0, false, fmt.Errorf("begin settlement: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var id, key, fromAccountID, toAccountID string
	var amount int64
	err = tx.QueryRowContext(ctx, `
		SELECT id, idempotency_key, from_account_id, to_account_id, amount_tambala
		FROM provider_payments
		WHERE status = 'paid'
		ORDER BY created_at, id
		LIMIT 1
		FOR UPDATE SKIP LOCKED`).
		Scan(&id, &key, &fromAccountID, &toAccountID, &amount)
	if errors.Is(err, sql.ErrNoRows) {
		if err := tx.Commit(); err != nil {
			return false, 0, false, fmt.Errorf("commit empty settlement run: %w", err)
		}
		return false, 0, false, nil
	}
	if err != nil {
		return false, 0, false, fmt.Errorf("select paid provider payment: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE provider_payments SET status = 'settling' WHERE id = $1 AND status = 'paid'`, id); err != nil {
		return false, 0, false, fmt.Errorf("reserve paid payment for settlement: %w", err)
	}
	transferID, err := ledger.PostTransferTx(ctx, tx, fromAccountID, toAccountID, amount)
	if err != nil {
		return false, 0, false, err
	}
	if err := refunds.CollectMerchantRefundDebtTx(ctx, tx, toAccountID, amount); err != nil {
		return false, 0, false, err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE provider_payments SET status = 'settled', transfer_id = $2, updated_at = now()
		WHERE id = $1 AND status = 'settling'`, id, transferID); err != nil {
		return false, 0, false, fmt.Errorf("mark provider payment settled: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE idempotency_keys SET transfer_id = $2 WHERE key = $1`, key, transferID); err != nil {
		return false, 0, false, fmt.Errorf("save settled payment result: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, 0, false, fmt.Errorf("commit provider settlement: %w", err)
	}
	return true, amount, true, nil
}

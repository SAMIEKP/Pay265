package refunds

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"pay265/internal/ledger"
)

var (
	ErrInvalidRequest = errors.New("invalid refund or reversal request")
	ErrNotAuthorized  = errors.New("actor cannot decide this reversal")
	ErrRefundLimit    = errors.New("refund exceeds the remaining original payment")
)

const reversalTimeout = 72 * time.Hour

type RefundResult struct {
	RefundID              string   `json:"refund_id"`
	AmountTambala         int64    `json:"amount_tambala"`
	MerchantAmountTambala int64    `json:"merchant_amount_tambala"`
	PlatformAmountTambala int64    `json:"platform_amount_tambala"`
	TransferIDs           []string `json:"transfer_ids"`
}

// Refund reverses a merchant payment. The merchant pays what it can and the
// platform float advances the remainder, which is recorded as merchant debt.
func Refund(ctx context.Context, db *sql.DB, key, originalTransferID, merchantAccountID string, amount int64) (RefundResult, error) {
	if strings.TrimSpace(key) == "" || originalTransferID == "" || merchantAccountID == "" || amount <= 0 {
		return RefundResult{}, ErrInvalidRequest
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return RefundResult{}, fmt.Errorf("begin refund: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var result RefundResult
	var existingAmount int64
	var existingOriginal, existingMerchant string
	err = tx.QueryRowContext(ctx, `SELECT id, amount_tambala, original_transfer_id, merchant_account_id FROM refunds WHERE idempotency_key = $1`, key).Scan(&result.RefundID, &existingAmount, &existingOriginal, &existingMerchant)
	if err == nil {
		if existingAmount != amount || existingOriginal != originalTransferID || existingMerchant != merchantAccountID {
			return RefundResult{}, ErrInvalidRequest
		}
		rows, err := tx.QueryContext(ctx, `SELECT transfer_id, amount_tambala FROM refund_transfers WHERE refund_id = $1 ORDER BY source_account_id`, result.RefundID)
		if err != nil {
			return RefundResult{}, fmt.Errorf("read refund transfers: %w", err)
		}
		for rows.Next() {
			var transferID string
			var part int64
			if err := rows.Scan(&transferID, &part); err != nil {
				rows.Close()
				return RefundResult{}, err
			}
			result.TransferIDs = append(result.TransferIDs, transferID)
		}
		if err := rows.Close(); err != nil {
			return RefundResult{}, err
		}
		if err := tx.QueryRowContext(ctx, `SELECT merchant_amount_tambala, platform_amount_tambala FROM refunds WHERE id = $1`, result.RefundID).Scan(&result.MerchantAmountTambala, &result.PlatformAmountTambala); err != nil {
			return RefundResult{}, err
		}
		if err := tx.Commit(); err != nil {
			return RefundResult{}, err
		}
		result.AmountTambala = amount
		return result, nil
	}
	if err != sql.ErrNoRows {
		return RefundResult{}, fmt.Errorf("read existing refund: %w", err)
	}
	var payer, merchant string
	var originalAmount int64
	if err := tx.QueryRowContext(ctx, `SELECT from_account_id, to_account_id, amount_tambala FROM transfers WHERE id = $1 FOR UPDATE`, originalTransferID).Scan(&payer, &merchant, &originalAmount); err != nil {
		return RefundResult{}, fmt.Errorf("read original payment: %w", err)
	}
	if merchant != merchantAccountID {
		return RefundResult{}, ErrInvalidRequest
	}
	var accountType string
	if err := tx.QueryRowContext(ctx, `SELECT account_type FROM accounts WHERE id = $1`, merchant).Scan(&accountType); err != nil {
		return RefundResult{}, fmt.Errorf("read merchant account: %w", err)
	}
	if accountType != "merchant" {
		return RefundResult{}, ErrInvalidRequest
	}
	var refunded int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount_tambala), 0) FROM refunds WHERE original_transfer_id = $1`, originalTransferID).Scan(&refunded); err != nil {
		return RefundResult{}, fmt.Errorf("sum prior refunds: %w", err)
	}
	if amount > originalAmount-refunded {
		return RefundResult{}, ErrRefundLimit
	}
	var balance int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(CASE WHEN entry_type = 'credit' THEN amount_tambala ELSE -amount_tambala END), 0)
		- COALESCE((SELECT SUM(amount_tambala) FROM provider_payments WHERE from_account_id = $1 AND status IN ('pending','paid')), 0)
		- COALESCE((SELECT SUM(amount_tambala) FROM reversal_requests WHERE recipient_account_id = $1 AND status = 'pending'), 0)
		FROM ledger_entries WHERE account_id = $1`, merchant).Scan(&balance); err != nil {
		return RefundResult{}, fmt.Errorf("read merchant balance: %w", err)
	}
	merchantPart, platformPart := splitRefund(amount, balance)
	result = RefundResult{RefundID: newID(), AmountTambala: amount, MerchantAmountTambala: merchantPart, PlatformAmountTambala: platformPart, TransferIDs: []string{}}
	if merchantPart == 0 && platformPart == 0 {
		return RefundResult{}, ErrInvalidRequest
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO refunds (id, idempotency_key, original_transfer_id, payer_account_id, merchant_account_id, amount_tambala, merchant_amount_tambala, platform_amount_tambala) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, result.RefundID, key, originalTransferID, payer, merchant, amount, merchantPart, platformPart); err != nil {
		return RefundResult{}, fmt.Errorf("insert refund: %w", err)
	}
	if merchantPart > 0 {
		transferID, err := ledger.PostTransferTx(ctx, tx, merchant, payer, merchantPart)
		if err != nil {
			return RefundResult{}, err
		}
		result.TransferIDs = append(result.TransferIDs, transferID)
		if _, err := tx.ExecContext(ctx, `INSERT INTO refund_transfers (refund_id, transfer_id, source_account_id, amount_tambala) VALUES ($1,$2,$3,$4)`, result.RefundID, transferID, merchant, merchantPart); err != nil {
			return RefundResult{}, err
		}
	}
	if platformPart > 0 {
		var floatID string
		if err := tx.QueryRowContext(ctx, `SELECT id FROM accounts WHERE account_type = 'platform_float' AND status = 'active' ORDER BY id LIMIT 1`).Scan(&floatID); err != nil {
			return RefundResult{}, fmt.Errorf("find platform float: %w", err)
		}
		transferID, err := ledger.PostTransferTx(ctx, tx, floatID, payer, platformPart)
		if err != nil {
			return RefundResult{}, err
		}
		result.TransferIDs = append(result.TransferIDs, transferID)
		if _, err := tx.ExecContext(ctx, `INSERT INTO refund_transfers (refund_id, transfer_id, source_account_id, amount_tambala) VALUES ($1,$2,$3,$4)`, result.RefundID, transferID, floatID, platformPart); err != nil {
			return RefundResult{}, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO merchant_refund_debts (id, refund_id, merchant_account_id, platform_float_account_id, amount_tambala, outstanding_tambala) VALUES ($1,$2,$3,$4,$5,$5)`, newID(), result.RefundID, merchant, floatID, platformPart); err != nil {
			return RefundResult{}, fmt.Errorf("record merchant refund debt: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return RefundResult{}, fmt.Errorf("commit refund: %w", err)
	}
	return result, nil
}

// CollectMerchantRefundDebtTx applies a merchant's incoming payment to its
// oldest outstanding refund debts, up to the amount of that incoming payment.
func CollectMerchantRefundDebtTx(ctx context.Context, tx *sql.Tx, merchantAccountID string, incomingAmount int64) error {
	if merchantAccountID == "" || incomingAmount <= 0 {
		return ErrInvalidRequest
	}
	var accountType string
	if err := tx.QueryRowContext(ctx, `SELECT account_type FROM accounts WHERE id = $1`, merchantAccountID).Scan(&accountType); err != nil {
		return fmt.Errorf("read incoming payment recipient: %w", err)
	}
	if accountType != "merchant" {
		return nil
	}

	rows, err := tx.QueryContext(ctx, `
		SELECT id, platform_float_account_id, outstanding_tambala
		FROM merchant_refund_debts
		WHERE merchant_account_id = $1 AND outstanding_tambala > 0
		ORDER BY created_at, id
		FOR UPDATE`, merchantAccountID)
	if err != nil {
		return fmt.Errorf("read outstanding merchant refund debts: %w", err)
	}
	type debt struct {
		id          string
		floatID     string
		outstanding int64
	}
	var debts []debt
	for rows.Next() {
		var item debt
		if err := rows.Scan(&item.id, &item.floatID, &item.outstanding); err != nil {
			_ = rows.Close()
			return fmt.Errorf("read merchant refund debt: %w", err)
		}
		debts = append(debts, item)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("iterate merchant refund debts: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("close merchant refund debts: %w", err)
	}

	remainingIncoming := incomingAmount
	for _, item := range debts {
		collection := min(item.outstanding, remainingIncoming)
		if collection == 0 {
			break
		}
		if _, err := ledger.PostTransferTx(ctx, tx, merchantAccountID, item.floatID, collection); err != nil {
			return fmt.Errorf("collect merchant refund debt: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE merchant_refund_debts
			SET outstanding_tambala = outstanding_tambala - $2
			WHERE id = $1`, item.id, collection); err != nil {
			return fmt.Errorf("reduce merchant refund debt: %w", err)
		}
		remainingIncoming -= collection
	}
	return nil
}

type Reversal struct {
	ID         string `json:"id"`
	Status     string `json:"status"`
	TransferID string `json:"transfer_id,omitempty"`
}

// RequestReversal holds the recipient's available funds until a decision.
func RequestReversal(ctx context.Context, db *sql.DB, key, originalTransferID, recipientAccountID string, amount int64) (Reversal, error) {
	if strings.TrimSpace(key) == "" || originalTransferID == "" || recipientAccountID == "" || amount <= 0 {
		return Reversal{}, ErrInvalidRequest
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Reversal{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var result Reversal
	var existingOriginal, existingRecipient string
	var existingAmount int64
	err = tx.QueryRowContext(ctx, `SELECT id,status,original_transfer_id,recipient_account_id,amount_tambala FROM reversal_requests WHERE idempotency_key=$1`, key).Scan(&result.ID, &result.Status, &existingOriginal, &existingRecipient, &existingAmount)
	if err == nil {
		if existingOriginal != originalTransferID || existingRecipient != recipientAccountID || existingAmount != amount {
			return Reversal{}, ErrInvalidRequest
		}
		if err := tx.Commit(); err != nil {
			return Reversal{}, err
		}
		return result, nil
	}
	if err != sql.ErrNoRows {
		return Reversal{}, err
	}
	var sender, recipient string
	var originalAmount int64
	if err := tx.QueryRowContext(ctx, `SELECT t.from_account_id,t.to_account_id,t.amount_tambala FROM transfers t JOIN accounts sender ON sender.id=t.from_account_id JOIN accounts recipient ON recipient.id=t.to_account_id WHERE t.id=$1 AND sender.account_type='user' AND recipient.account_type='user' FOR UPDATE OF t`, originalTransferID).Scan(&sender, &recipient, &originalAmount); err != nil {
		return Reversal{}, err
	}
	if recipient != recipientAccountID {
		return Reversal{}, ErrInvalidRequest
	}
	var prior int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount_tambala),0) FROM reversal_requests WHERE original_transfer_id=$1 AND status IN ('pending','approved')`, originalTransferID).Scan(&prior); err != nil {
		return Reversal{}, err
	}
	if amount > originalAmount-prior {
		return Reversal{}, ErrRefundLimit
	}
	if err := ledger.CheckTransferFundsTx(ctx, tx, recipient, sender, amount); err != nil {
		return Reversal{}, err
	}
	result = Reversal{ID: newID(), Status: "pending"}
	if _, err := tx.ExecContext(ctx, `INSERT INTO reversal_requests(id,idempotency_key,original_transfer_id,sender_account_id,recipient_account_id,amount_tambala,status) VALUES($1,$2,$3,$4,$5,$6,'pending')`, result.ID, key, originalTransferID, sender, recipient, amount); err != nil {
		return Reversal{}, err
	}
	if err := tx.Commit(); err != nil {
		return Reversal{}, err
	}
	return result, nil
}

// DecideReversal approves a recipient decision or an authenticated admin
// decision. The caller must supply a trusted role from its auth layer.
func DecideReversal(ctx context.Context, db *sql.DB, reversalID, actorAccountID, actorRole string, approve bool) (Reversal, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Reversal{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var sender, recipient, status string
	var amount int64
	var createdAt time.Time
	if err := tx.QueryRowContext(ctx, `SELECT sender_account_id,recipient_account_id,status,amount_tambala,created_at FROM reversal_requests WHERE id=$1 FOR UPDATE`, reversalID).Scan(&sender, &recipient, &status, &amount, &createdAt); err != nil {
		return Reversal{}, err
	}
	if status != "pending" {
		return Reversal{ID: reversalID, Status: status}, ErrInvalidRequest
	}
	if !time.Now().Before(createdAt.Add(reversalTimeout)) {
		result, err := expireReversalTx(ctx, tx, reversalID, sender, recipient, amount)
		if err != nil {
			return Reversal{}, err
		}
		if err := tx.Commit(); err != nil {
			return Reversal{}, err
		}
		return result, nil
	}
	if actorRole == "recipient" {
		if actorAccountID != recipient {
			return Reversal{}, ErrNotAuthorized
		}
	} else if actorRole != "admin" {
		return Reversal{}, ErrNotAuthorized
	}
	result := Reversal{ID: reversalID, Status: "rejected"}
	if approve {
		result.Status = "approved"
	}
	if _, err := tx.ExecContext(ctx, `UPDATE reversal_requests SET status=$2,decided_by=$3,decided_at=now() WHERE id=$1 AND status='pending'`, reversalID, result.Status, actorRole+":"+actorAccountID); err != nil {
		return Reversal{}, err
	}
	if approve {
		transferID, err := ledger.PostTransferTx(ctx, tx, recipient, sender, amount)
		if err != nil {
			return Reversal{}, err
		}
		result.TransferID = transferID
		if _, err := tx.ExecContext(ctx, `UPDATE reversal_requests SET transfer_id=$2 WHERE id=$1`, reversalID, transferID); err != nil {
			return Reversal{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Reversal{}, err
	}
	return result, nil
}

// ExpireReversals automatically returns held funds to the original sender
// after the recipient has not responded for 72 hours.
func ExpireReversals(ctx context.Context, db *sql.DB) (int, error) {
	expired := 0
	for {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return expired, fmt.Errorf("begin reversal expiry: %w", err)
		}
		var reversalID, sender, recipient string
		var amount int64
		err = tx.QueryRowContext(ctx, `
			SELECT id, sender_account_id, recipient_account_id, amount_tambala
			FROM reversal_requests
			WHERE status = 'pending' AND created_at <= $1
			ORDER BY created_at, id
			LIMIT 1
			FOR UPDATE SKIP LOCKED`, time.Now().Add(-reversalTimeout)).
			Scan(&reversalID, &sender, &recipient, &amount)
		if errors.Is(err, sql.ErrNoRows) {
			if err := tx.Commit(); err != nil {
				_ = tx.Rollback()
				return expired, fmt.Errorf("commit empty reversal expiry: %w", err)
			}
			return expired, nil
		}
		if err != nil {
			_ = tx.Rollback()
			return expired, fmt.Errorf("select expired reversal: %w", err)
		}
		if _, err := expireReversalTx(ctx, tx, reversalID, sender, recipient, amount); err != nil {
			_ = tx.Rollback()
			return expired, err
		}
		if err := tx.Commit(); err != nil {
			_ = tx.Rollback()
			return expired, fmt.Errorf("commit expired reversal: %w", err)
		}
		expired++
	}
}

func expireReversalTx(ctx context.Context, tx *sql.Tx, reversalID, sender, recipient string, amount int64) (Reversal, error) {
	if _, err := tx.ExecContext(ctx, `
		UPDATE reversal_requests
		SET status='expired', decided_by='system:timeout', decided_at=now()
		WHERE id=$1 AND status='pending'`, reversalID); err != nil {
		return Reversal{}, fmt.Errorf("mark reversal expired: %w", err)
	}
	transferID, err := ledger.PostTransferTx(ctx, tx, recipient, sender, amount)
	if err != nil {
		return Reversal{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE reversal_requests SET transfer_id=$2 WHERE id=$1`, reversalID, transferID); err != nil {
		return Reversal{}, fmt.Errorf("record expired reversal transfer: %w", err)
	}
	return Reversal{ID: reversalID, Status: "expired", TransferID: transferID}, nil
}

func newID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic("secure random unavailable")
	}
	encoded := hex.EncodeToString(b)
	return encoded[:8] + "-" + encoded[8:12] + "-4" + encoded[13:16] + "-8" + encoded[17:20] + "-" + encoded[20:32]
}

func splitRefund(amount, merchantBalance int64) (merchantPart, platformPart int64) {
	if merchantBalance < 0 {
		merchantBalance = 0
	}
	merchantPart = min(amount, merchantBalance)
	return merchantPart, amount - merchantPart
}

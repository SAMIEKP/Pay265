package reconciliation

import (
	"context"
	"database/sql"
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
	"strings"
)

type Entry struct {
	PaymentID     string
	Provider      string
	AmountTambala int64
}

type Mismatch struct {
	PaymentID            string   `json:"payment_id"`
	Reasons              []string `json:"reasons"`
	ReportAmountTambala  *int64   `json:"report_amount_tambala,omitempty"`
	LedgerDebitsTambala  int64    `json:"ledger_debits_tambala,omitempty"`
	LedgerCreditsTambala int64    `json:"ledger_credits_tambala,omitempty"`
}

type Result struct {
	Matched    int        `json:"matched"`
	Mismatches []Mismatch `json:"mismatches"`
}

// WriteProviderReport writes the fake provider's accepted-payment report.
func WriteProviderReport(ctx context.Context, db *sql.DB, out io.Writer) error {
	rows, err := db.QueryContext(ctx, `SELECT id, provider, amount_tambala FROM provider_payments WHERE status IN ('paid', 'settled') ORDER BY id`)
	if err != nil {
		return fmt.Errorf("query provider payments: %w", err)
	}
	defer rows.Close()
	w := csv.NewWriter(out)
	if err := w.Write([]string{"payment_id", "provider", "amount_tambala"}); err != nil {
		return err
	}
	for rows.Next() {
		var id, provider string
		var amount int64
		if err := rows.Scan(&id, &provider, &amount); err != nil {
			return fmt.Errorf("read provider payment: %w", err)
		}
		if err := w.Write([]string{id, provider, strconv.FormatInt(amount, 10)}); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate provider payments: %w", err)
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return fmt.Errorf("write provider report: %w", err)
	}
	return nil
}

// Reconcile compares a provider CSV report with payment state and ledger totals.
func Reconcile(ctx context.Context, db *sql.DB, in io.Reader) (Result, error) {
	reader := csv.NewReader(in)
	header, err := reader.Read()
	if err != nil {
		return Result{}, fmt.Errorf("read report header: %w", err)
	}
	wantHeader := []string{"payment_id", "provider", "amount_tambala"}
	if len(header) != len(wantHeader) {
		return Result{}, fmt.Errorf("invalid provider report header")
	}
	for i := range header {
		if strings.TrimSpace(header[i]) != wantHeader[i] {
			return Result{}, fmt.Errorf("invalid provider report header")
		}
	}
	result := Result{Mismatches: []Mismatch{}}
	seen := make(map[string]bool)
	for {
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return result, fmt.Errorf("read provider report: %w", err)
		}
		if len(record) != 3 {
			return result, fmt.Errorf("invalid provider report row")
		}
		id, provider := strings.TrimSpace(record[0]), strings.TrimSpace(record[1])
		amount, err := strconv.ParseInt(strings.TrimSpace(record[2]), 10, 64)
		if id == "" || provider == "" || err != nil || amount <= 0 {
			return result, fmt.Errorf("invalid provider report payment row")
		}
		if seen[id] {
			result.Mismatches = append(result.Mismatches, Mismatch{PaymentID: id, Reasons: []string{"duplicate_report_entry"}})
			continue
		}
		seen[id] = true
		mismatch, exists, err := compare(ctx, db, id, provider, amount)
		if err != nil {
			return result, err
		}
		if !exists {
			result.Mismatches = append(result.Mismatches, Mismatch{PaymentID: id, Reasons: []string{"unknown_payment"}})
			continue
		}
		if len(mismatch.Reasons) > 0 {
			result.Mismatches = append(result.Mismatches, mismatch)
		} else {
			result.Matched++
		}
	}
	rows, err := db.QueryContext(ctx, `SELECT id FROM provider_payments WHERE status = 'settled' ORDER BY id`)
	if err != nil {
		return result, fmt.Errorf("query settled payments: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return result, err
		}
		if !seen[id] {
			result.Mismatches = append(result.Mismatches, Mismatch{PaymentID: id, Reasons: []string{"missing_report_entry"}})
		}
	}
	if err := rows.Err(); err != nil {
		return result, fmt.Errorf("iterate settled payments: %w", err)
	}
	return result, nil
}

func compare(ctx context.Context, db *sql.DB, id, provider string, amount int64) (Mismatch, bool, error) {
	m := Mismatch{PaymentID: id, Reasons: []string{}}
	var storedProvider, status string
	var storedAmount int64
	var transferID sql.NullString
	err := db.QueryRowContext(ctx, `SELECT provider, amount_tambala, status, transfer_id FROM provider_payments WHERE id = $1`, id).Scan(&storedProvider, &storedAmount, &status, &transferID)
	if err == sql.ErrNoRows {
		return m, false, nil
	}
	if err != nil {
		return m, false, fmt.Errorf("read payment %s: %w", id, err)
	}
	if provider != storedProvider {
		m.Reasons = append(m.Reasons, "provider_mismatch")
	}
	if amount != storedAmount {
		m.Reasons = append(m.Reasons, "amount_mismatch")
		m.ReportAmountTambala = &amount
	}
	if status != "settled" || !transferID.Valid {
		m.Reasons = append(m.Reasons, "ledger_not_settled")
		return m, true, nil
	}
	var debits, credits int64
	err = db.QueryRowContext(ctx, `SELECT COALESCE(SUM(CASE WHEN entry_type = 'debit' THEN amount_tambala ELSE 0 END), 0), COALESCE(SUM(CASE WHEN entry_type = 'credit' THEN amount_tambala ELSE 0 END), 0) FROM ledger_entries WHERE transfer_id = $1`, transferID.String).Scan(&debits, &credits)
	if err != nil {
		return m, false, fmt.Errorf("read ledger transfer for payment %s: %w", id, err)
	}
	m.LedgerDebitsTambala, m.LedgerCreditsTambala = debits, credits
	if debits != storedAmount || credits != storedAmount {
		m.Reasons = append(m.Reasons, "ledger_amount_mismatch")
	}
	return m, true, nil
}

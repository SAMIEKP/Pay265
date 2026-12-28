package ledger_test

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"pay265/internal/ledger"
	"pay265/internal/testdb"
)

const (
	fromID     = "00000000-0000-4000-8000-000000000001"
	toID       = "00000000-0000-4000-8000-000000000002"
	sourceID   = "00000000-0000-4000-8000-000000000003"
	fundingID  = "00000000-0000-4000-8000-000000000004"
	platformID = "00000000-0000-4000-8000-000000000005"
)

func seedAccounts(t *testing.T, db *sql.DB, ids ...string) {
	t.Helper()
	for _, id := range ids {
		if _, err := db.Exec(`INSERT INTO accounts (id, account_type, display_name) VALUES ($1, 'user', $2)`, id, id); err != nil {
			t.Fatalf("insert account %s: %v", id, err)
		}
	}
}

func seedFunding(t *testing.T, db *sql.DB, amount int64) {
	t.Helper()
	seedAccounts(t, db, sourceID, fromID, toID)
	if _, err := db.Exec(`INSERT INTO transfers (id, from_account_id, to_account_id, amount_tambala) VALUES ($1, $2, $3, $4)`, fundingID, sourceID, fromID, amount); err != nil {
		t.Fatalf("insert funding transfer: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO ledger_entries (transfer_id, account_id, entry_type, amount_tambala) VALUES ($1, $2, 'debit', $3), ($1, $4, 'credit', $3)`, fundingID, sourceID, amount, fromID); err != nil {
		t.Fatalf("insert funding entries: %v", err)
	}
}

func seedPlatformAccount(t *testing.T, db *sql.DB) {
	t.Helper()
	seedAccounts(t, db, platformID)
	if _, err := db.Exec(`UPDATE accounts SET account_type = 'platform_float' WHERE id = $1`, platformID); err != nil {
		t.Fatalf("set fee account type: %v", err)
	}
}

func assertEveryTransferBalanced(t *testing.T, db *sql.DB) {
	t.Helper()
	rows, err := db.Query(`
		SELECT t.id, t.amount_tambala,
			COUNT(le.id) FILTER (WHERE le.entry_type = 'debit'),
			COALESCE(SUM(le.amount_tambala) FILTER (WHERE le.entry_type = 'debit'), 0),
			COUNT(le.id) FILTER (WHERE le.entry_type = 'credit'),
			COALESCE(SUM(le.amount_tambala) FILTER (WHERE le.entry_type = 'credit'), 0),
			COUNT(le.id) FILTER (WHERE le.entry_type = 'debit' AND le.account_id <> t.from_account_id),
			COUNT(le.id) FILTER (WHERE le.entry_type = 'credit' AND le.account_id <> t.to_account_id)
		FROM transfers t
		LEFT JOIN ledger_entries le ON le.transfer_id = t.id
		GROUP BY t.id, t.amount_tambala, t.from_account_id, t.to_account_id`)
	if err != nil {
		t.Fatalf("query transfer entries: %v", err)
	}
	defer rows.Close()

	transferCount := 0
	for rows.Next() {
		var id string
		var amount, debitCount, debits, creditCount, credits, wrongDebitAccount, wrongCreditAccount int64
		if err := rows.Scan(&id, &amount, &debitCount, &debits, &creditCount, &credits, &wrongDebitAccount, &wrongCreditAccount); err != nil {
			t.Fatalf("scan transfer entries: %v", err)
		}
		transferCount++
		if debitCount != 1 || creditCount != 1 || debits != amount || credits != amount ||
			wrongDebitAccount != 0 || wrongCreditAccount != 0 {
			t.Errorf("transfer %s has invalid entries: amount=%d debit_count=%d debits=%d credit_count=%d credits=%d wrong_accounts=(%d,%d)",
				id, amount, debitCount, debits, creditCount, credits, wrongDebitAccount, wrongCreditAccount)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate transfer entries: %v", err)
	}
	if transferCount == 0 {
		t.Fatal("expected at least one transfer to verify")
	}
}

func TestPostTransferBalanced(t *testing.T) {
	db := testdb.Database(t)
	seedFunding(t, db, 1000)

	transferID, err := ledger.PostTransfer(context.Background(), db, fromID, toID, 250)
	if err != nil {
		t.Fatalf("PostTransfer returned error: %v", err)
	}
	if transferID == "" {
		t.Fatal("PostTransfer returned an empty transfer id")
	}

	check, err := ledger.CheckLedger(context.Background(), db)
	if err != nil {
		t.Fatalf("CheckLedger returned error: %v", err)
	}
	if check.DebitTambala != 1250 || check.CreditTambala != 1250 || check.UnbalancedTransfers != 0 {
		t.Fatalf("unexpected ledger check: %+v", check)
	}
	assertEveryTransferBalanced(t, db)
}

func TestFeePostsAsSeparateBalancedTransfer(t *testing.T) {
	db := testdb.Database(t)
	seedFunding(t, db, 2000)
	seedPlatformAccount(t, db)

	tx, err := db.Begin()
	if err != nil {
		t.Fatalf("begin payment and fee: %v", err)
	}
	principalID, err := ledger.PostTransferTx(context.Background(), tx, fromID, toID, 1000)
	if err != nil {
		_ = tx.Rollback()
		t.Fatalf("post principal transfer: %v", err)
	}
	feeTransferID, err := ledger.PostTransferTx(context.Background(), tx, fromID, platformID, 50)
	if err != nil {
		_ = tx.Rollback()
		t.Fatalf("post fee transfer: %v", err)
	}
	if principalID == feeTransferID {
		_ = tx.Rollback()
		t.Fatal("principal and fee must be distinct ledger transfers")
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit payment and fee: %v", err)
	}

	assertEveryTransferBalanced(t, db)
	check, err := ledger.CheckLedger(context.Background(), db)
	if err != nil {
		t.Fatalf("CheckLedger returned error: %v", err)
	}
	if check.DebitTambala != 3050 || check.CreditTambala != 3050 || check.UnbalancedTransfers != 0 {
		t.Fatalf("payment and fee entries are not balanced: %+v", check)
	}
	assertAccountBalance(t, db, fromID, 950)
	assertAccountBalance(t, db, toID, 1000)
	assertAccountBalance(t, db, platformID, 50)
}

func TestFeeFailureRollsBackPrincipalTransfer(t *testing.T) {
	db := testdb.Database(t)
	seedFunding(t, db, 2000)
	seedPlatformAccount(t, db)

	if _, err := db.Exec(`
		CREATE FUNCTION fail_fee_transfer() RETURNS trigger
		LANGUAGE plpgsql AS $$
		BEGIN
			IF NEW.to_account_id = '00000000-0000-4000-8000-000000000005'::uuid THEN
				RAISE EXCEPTION 'simulated fee transfer failure';
			END IF;
			RETURN NEW;
		END;
		$$`); err != nil {
		t.Fatalf("create fee failure function: %v", err)
	}
	if _, err := db.Exec(`CREATE TRIGGER fail_fee_transfer BEFORE INSERT ON transfers FOR EACH ROW EXECUTE FUNCTION fail_fee_transfer()`); err != nil {
		t.Fatalf("create fee failure trigger: %v", err)
	}
	t.Cleanup(func() {
		if _, err := db.Exec(`DROP TRIGGER IF EXISTS fail_fee_transfer ON transfers`); err != nil {
			t.Errorf("drop fee failure trigger: %v", err)
		}
		if _, err := db.Exec(`DROP FUNCTION IF EXISTS fail_fee_transfer()`); err != nil {
			t.Errorf("drop fee failure function: %v", err)
		}
	})

	tx, err := db.Begin()
	if err != nil {
		t.Fatalf("begin payment and fee: %v", err)
	}
	if _, err := ledger.PostTransferTx(context.Background(), tx, fromID, toID, 1000); err != nil {
		_ = tx.Rollback()
		t.Fatalf("post principal transfer: %v", err)
	}
	if _, err := ledger.PostTransferTx(context.Background(), tx, fromID, platformID, 50); err == nil || !strings.Contains(err.Error(), "simulated fee transfer failure") {
		_ = tx.Rollback()
		t.Fatalf("fee transfer error = %v, want simulated failure", err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatalf("rollback payment and fee: %v", err)
	}

	var transferCount, entryCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM transfers`).Scan(&transferCount); err != nil {
		t.Fatalf("count transfers after rollback: %v", err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM ledger_entries`).Scan(&entryCount); err != nil {
		t.Fatalf("count entries after rollback: %v", err)
	}
	if transferCount != 1 || entryCount != 2 {
		t.Fatalf("failed payment left rows behind: transfers=%d entries=%d; want only funding transfer and its two entries", transferCount, entryCount)
	}
	var paymentRows int
	if err := db.QueryRow(`SELECT COUNT(*) FROM transfers WHERE from_account_id = $1`, fromID).Scan(&paymentRows); err != nil {
		t.Fatalf("count payment legs after rollback: %v", err)
	}
	if paymentRows != 0 {
		t.Fatalf("failed payment left %d principal or fee transfer(s)", paymentRows)
	}
	assertEveryTransferBalanced(t, db)
}

func assertAccountBalance(t *testing.T, db *sql.DB, accountID string, want int64) {
	t.Helper()
	var got int64
	if err := db.QueryRow(`
		SELECT COALESCE(SUM(CASE WHEN entry_type = 'credit' THEN amount_tambala ELSE -amount_tambala END), 0)
		FROM ledger_entries WHERE account_id = $1`, accountID).Scan(&got); err != nil {
		t.Fatalf("read account %s balance: %v", accountID, err)
	}
	if got != want {
		t.Errorf("account %s balance = %d, want %d", accountID, got, want)
	}
}

func TestPostTransferInsufficientBalance(t *testing.T) {
	db := testdb.Database(t)
	seedFunding(t, db, 99)

	_, err := ledger.PostTransfer(context.Background(), db, fromID, toID, 100)
	if !errors.Is(err, ledger.ErrInsufficientBalance) {
		t.Fatalf("expected ErrInsufficientBalance, got %v", err)
	}
	var transfers int
	if err := db.QueryRow(`SELECT COUNT(*) FROM transfers WHERE from_account_id = $1 AND to_account_id = $2`, fromID, toID).Scan(&transfers); err != nil {
		t.Fatalf("count attempted transfers: %v", err)
	}
	if transfers != 0 {
		t.Fatalf("insufficient transfer persisted: found %d transfer(s)", transfers)
	}
}

func TestPostTransferRollsBackWhenLedgerInsertFails(t *testing.T) {
	db := testdb.Database(t)
	seedFunding(t, db, 1000)

	if _, err := db.Exec(`
		CREATE FUNCTION fail_ledger_entries_insert() RETURNS trigger
		LANGUAGE plpgsql AS $$
		BEGIN
			RAISE EXCEPTION 'simulated ledger insert failure';
		END;
		$$`); err != nil {
		t.Fatalf("create failure function: %v", err)
	}
	if _, err := db.Exec(`CREATE TRIGGER fail_ledger_entries_insert BEFORE INSERT ON ledger_entries FOR EACH STATEMENT EXECUTE FUNCTION fail_ledger_entries_insert()`); err != nil {
		t.Fatalf("create failure trigger: %v", err)
	}
	t.Cleanup(func() {
		if _, err := db.Exec(`DROP TRIGGER IF EXISTS fail_ledger_entries_insert ON ledger_entries`); err != nil {
			t.Errorf("drop failure trigger: %v", err)
		}
		if _, err := db.Exec(`DROP FUNCTION IF EXISTS fail_ledger_entries_insert()`); err != nil {
			t.Errorf("drop failure function: %v", err)
		}
	})

	_, err := ledger.PostTransfer(context.Background(), db, fromID, toID, 250)
	if err == nil || !strings.Contains(err.Error(), "simulated ledger insert failure") {
		t.Fatalf("expected simulated insert failure, got %v", err)
	}
	var transfers int
	if err := db.QueryRow(`SELECT COUNT(*) FROM transfers WHERE from_account_id = $1 AND to_account_id = $2`, fromID, toID).Scan(&transfers); err != nil {
		t.Fatalf("count attempted transfers: %v", err)
	}
	if transfers != 0 {
		t.Fatalf("failed transfer was not rolled back: found %d transfer(s)", transfers)
	}
	var fundingEntries int
	if err := db.QueryRow(`SELECT COUNT(*) FROM ledger_entries WHERE transfer_id = $1`, fundingID).Scan(&fundingEntries); err != nil {
		t.Fatalf("count funding entries: %v", err)
	}
	if fundingEntries != 2 {
		t.Fatalf("funding entries changed after failed transfer: got %d, want 2", fundingEntries)
	}
}

func TestCheckLedgerReportsEqualDebitsAndCredits(t *testing.T) {
	db := testdb.Database(t)
	seedFunding(t, db, 250)

	check, err := ledger.CheckLedger(context.Background(), db)
	if err != nil {
		t.Fatalf("CheckLedger returned error: %v", err)
	}
	if check.DebitTambala != 250 || check.CreditTambala != 250 || !check.Balanced() {
		t.Fatalf("unexpected ledger check: %+v", check)
	}
}

func TestLedgerEntriesCannotBeUpdatedOrDeleted(t *testing.T) {
	db := testdb.Database(t)
	seedFunding(t, db, 250)

	if _, err := db.Exec(`UPDATE ledger_entries SET amount_tambala = amount_tambala + 1 WHERE transfer_id = $1`, fundingID); err == nil || !strings.Contains(err.Error(), "ledger entries are immutable") {
		t.Fatalf("UPDATE error = %v, want immutable ledger-entry error", err)
	}
	if _, err := db.Exec(`DELETE FROM ledger_entries WHERE transfer_id = $1`, fundingID); err == nil || !strings.Contains(err.Error(), "ledger entries are immutable") {
		t.Fatalf("DELETE error = %v, want immutable ledger-entry error", err)
	}

	var entryCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM ledger_entries WHERE transfer_id = $1`, fundingID).Scan(&entryCount); err != nil {
		t.Fatalf("count ledger entries after rejected mutations: %v", err)
	}
	if entryCount != 2 {
		t.Fatalf("ledger entry count after rejected mutations = %d, want 2", entryCount)
	}
	if _, err := ledger.CheckLedger(context.Background(), db); err != nil {
		t.Fatalf("ledger changed after rejected mutations: %v", err)
	}
}

func TestCheckLedgerRejectsMalformedTransfer(t *testing.T) {
	db := testdb.Database(t)
	seedAccounts(t, db, fromID, toID)
	if _, err := db.Exec(`INSERT INTO transfers (id, from_account_id, to_account_id, amount_tambala) VALUES ($1, $2, $3, 250)`, fundingID, fromID, toID); err != nil {
		t.Fatalf("insert transfer without entries: %v", err)
	}

	check, err := ledger.CheckLedger(context.Background(), db)
	if !errors.Is(err, ledger.ErrUnbalancedLedger) {
		t.Fatalf("CheckLedger returned %v, want ErrUnbalancedLedger", err)
	}
	if check.Balanced() || check.UnbalancedTransfers != 1 {
		t.Fatalf("unexpected malformed ledger check: %+v", check)
	}
}

func TestPostTransferRejectsInvalidInputs(t *testing.T) {
	db := testdb.Database(t)
	tests := []struct {
		name     string
		from, to string
		amount   int64
	}{
		{name: "empty account", from: "", to: toID, amount: 10},
		{name: "same account", from: fromID, to: fromID, amount: 10},
		{name: "nonpositive amount", from: fromID, to: toID, amount: 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := ledger.PostTransfer(context.Background(), db, test.from, test.to, test.amount)
			if !errors.Is(err, ledger.ErrInvalidTransfer) {
				t.Fatalf("PostTransfer returned %v, want ErrInvalidTransfer", err)
			}
		})
	}
}

func TestPostTransferRequiresActiveAccounts(t *testing.T) {
	db := testdb.Database(t)
	seedAccounts(t, db, fromID, toID)
	if _, err := db.Exec(`UPDATE accounts SET status = 'inactive' WHERE id = $1`, toID); err != nil {
		t.Fatalf("deactivate recipient: %v", err)
	}

	_, err := ledger.PostTransfer(context.Background(), db, fromID, toID, 10)
	if !errors.Is(err, ledger.ErrAccountInactive) {
		t.Fatalf("PostTransfer returned %v, want ErrAccountInactive", err)
	}
}

func TestPostTransferRollsBackIfRecipientIsMissing(t *testing.T) {
	db := testdb.Database(t)
	seedAccounts(t, db, fromID)

	_, err := ledger.PostTransfer(context.Background(), db, fromID, toID, 10)
	if !errors.Is(err, ledger.ErrAccountNotFound) {
		t.Fatalf("PostTransfer returned %v, want ErrAccountNotFound", err)
	}
	var transfers int
	if err := db.QueryRow(`SELECT COUNT(*) FROM transfers`).Scan(&transfers); err != nil {
		t.Fatalf("count transfers: %v", err)
	}
	if transfers != 0 {
		t.Fatalf("missing-recipient transfer persisted: found %d transfer(s)", transfers)
	}
}

package ledger

import (
	"context"
	"crypto/rand"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
)

var (
	ErrInvalidTransfer     = errors.New("invalid transfer")
	ErrInsufficientBalance = errors.New("insufficient balance")
	ErrAccountNotFound     = errors.New("account not found")
	ErrAccountInactive     = errors.New("account inactive")
	ErrUnbalancedLedger    = errors.New("ledger contains unbalanced transfers")
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// ApplyMigrations applies embedded SQL migrations once, in filename order.
func ApplyMigrations(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version TEXT PRIMARY KEY,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)`); err != nil {
		return fmt.Errorf("create migration table: %w", err)
	}

	files, err := fs.Glob(migrationFiles, "migrations/*.sql")
	if err != nil {
		return fmt.Errorf("list migrations: %w", err)
	}
	sort.Strings(files)
	for _, name := range files {
		version := strings.TrimSuffix(strings.TrimPrefix(name, "migrations/"), ".sql")
		var applied bool
		if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = $1)`, version).Scan(&applied); err != nil {
			return fmt.Errorf("check migration %s: %w", version, err)
		}
		if applied {
			continue
		}

		sqlText, err := migrationFiles.ReadFile(name)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", version, err)
		}
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("begin migration %s: %w", version, err)
		}
		for _, statement := range splitSQLStatements(string(sqlText)) {
			if statement == "" {
				continue
			}
			if _, err = tx.ExecContext(ctx, statement); err != nil {
				break
			}
		}
		if err == nil {
			_, err = tx.ExecContext(ctx, `INSERT INTO schema_migrations (version) VALUES ($1)`, version)
		}
		if err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply migration %s: %w", version, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration %s: %w", version, err)
		}
	}
	return nil
}

func splitSQLStatements(sqlText string) []string {
	var statements []string
	statementStart := 0
	for i := 0; i < len(sqlText); {
		switch {
		case sqlText[i] == '\'' || sqlText[i] == '"':
			quote := sqlText[i]
			i++
			for i < len(sqlText) {
				if sqlText[i] == '\\' && quote == '\'' {
					i += 2
					continue
				}
				if sqlText[i] == quote {
					if i+1 < len(sqlText) && sqlText[i+1] == quote {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
		case strings.HasPrefix(sqlText[i:], "--"):
			if end := strings.IndexByte(sqlText[i:], '\n'); end >= 0 {
				i += end + 1
			} else {
				i = len(sqlText)
			}
		case strings.HasPrefix(sqlText[i:], "/*"):
			if end := strings.Index(sqlText[i+2:], "*/"); end >= 0 {
				i += end + 4
			} else {
				i = len(sqlText)
			}
		case sqlText[i] == '$':
			if end := dollarQuoteEnd(sqlText, i); end > i {
				i = end
			} else {
				i++
			}
		case sqlText[i] == ';':
			if statement := strings.TrimSpace(sqlText[statementStart:i]); statement != "" {
				statements = append(statements, statement)
			}
			i++
			statementStart = i
		default:
			i++
		}
	}
	if statement := strings.TrimSpace(sqlText[statementStart:]); statement != "" {
		statements = append(statements, statement)
	}
	return statements
}

func dollarQuoteEnd(sqlText string, start int) int {
	i := start + 1
	if i < len(sqlText) && sqlText[i] != '$' {
		if !isSQLIdentifierStart(sqlText[i]) {
			return start
		}
		i++
		for i < len(sqlText) && isSQLIdentifierContinue(sqlText[i]) {
			i++
		}
	}
	if i >= len(sqlText) || sqlText[i] != '$' {
		return start
	}
	delimiter := sqlText[start : i+1]
	end := strings.Index(sqlText[i+1:], delimiter)
	if end < 0 {
		return len(sqlText)
	}
	return i + 1 + end + len(delimiter)
}

func isSQLIdentifierStart(char byte) bool {
	return char == '_' || char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z'
}

func isSQLIdentifierContinue(char byte) bool {
	return isSQLIdentifierStart(char) || char >= '0' && char <= '9'
}

// PostTransfer atomically records equal debit and credit entries in tambala.
func PostTransfer(ctx context.Context, db *sql.DB, fromAccountID, toAccountID string, amountTambala int64) (string, error) {
	if fromAccountID == "" || toAccountID == "" || fromAccountID == toAccountID || amountTambala <= 0 {
		return "", ErrInvalidTransfer
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("begin transfer: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	transferID, err := PostTransferTx(ctx, tx, fromAccountID, toAccountID, amountTambala)
	if err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("commit transfer: %w", err)
	}
	return transferID, nil
}

// PostTransferTx records equal debit and credit entries in a caller-owned transaction.
func PostTransferTx(ctx context.Context, tx *sql.Tx, fromAccountID, toAccountID string, amountTambala int64) (string, error) {
	if fromAccountID == "" || toAccountID == "" || fromAccountID == toAccountID || amountTambala <= 0 {
		return "", ErrInvalidTransfer
	}
	if err := checkTransferFunds(ctx, tx, fromAccountID, toAccountID, amountTambala); err != nil {
		return "", err
	}
	transferID, err := newUUID()
	if err != nil {
		return "", fmt.Errorf("create transfer id: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO transfers (id, from_account_id, to_account_id, amount_tambala)
		VALUES ($1, $2, $3, $4)`, transferID, fromAccountID, toAccountID, amountTambala); err != nil {
		return "", fmt.Errorf("insert transfer: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO ledger_entries (transfer_id, account_id, entry_type, amount_tambala)
		VALUES ($1, $2, 'debit', $4), ($1, $3, 'credit', $4)`, transferID, fromAccountID, toAccountID, amountTambala); err != nil {
		return "", fmt.Errorf("insert ledger entries: %w", err)
	}
	return transferID, nil
}

// CheckTransferFundsTx locks both accounts and checks their available balance,
// including reservations held by pending provider payments.
func CheckTransferFundsTx(ctx context.Context, tx *sql.Tx, fromAccountID, toAccountID string, amountTambala int64) error {
	if fromAccountID == "" || toAccountID == "" || fromAccountID == toAccountID || amountTambala <= 0 {
		return ErrInvalidTransfer
	}
	return checkTransferFunds(ctx, tx, fromAccountID, toAccountID, amountTambala)
}

func checkTransferFunds(ctx context.Context, tx *sql.Tx, fromAccountID, toAccountID string, amountTambala int64) error {
	rows, err := tx.QueryContext(ctx, `
		SELECT id, status FROM accounts
		WHERE id IN ($1, $2)
		ORDER BY id
		FOR UPDATE`, fromAccountID, toAccountID)
	if err != nil {
		return fmt.Errorf("lock transfer accounts: %w", err)
	}
	locked := 0
	inactive := false
	for rows.Next() {
		locked++
		var id string
		var status string
		if err := rows.Scan(&id, &status); err != nil {
			_ = rows.Close()
			return fmt.Errorf("read locked account: %w", err)
		}
		inactive = inactive || status != "active"
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("read locked accounts: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("close locked accounts: %w", err)
	}
	if locked != 2 {
		return ErrAccountNotFound
	}
	if inactive {
		return ErrAccountInactive
	}

	var balance int64
	if err := tx.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(CASE WHEN entry_type = 'credit' THEN amount_tambala ELSE -amount_tambala END), 0)
			- COALESCE((SELECT SUM(amount_tambala) FROM provider_payments WHERE from_account_id = $1 AND status IN ('pending', 'paid')), 0)
			- COALESCE((SELECT SUM(amount_tambala) FROM reversal_requests WHERE recipient_account_id = $1 AND status = 'pending'), 0)
		FROM ledger_entries WHERE account_id = $1`, fromAccountID).Scan(&balance); err != nil {
		return fmt.Errorf("read sender balance: %w", err)
	}
	if balance < amountTambala {
		return ErrInsufficientBalance
	}
	return nil
}

type LedgerCheck struct {
	DebitTambala        int64
	CreditTambala       int64
	UnbalancedTransfers int64
}

func (c LedgerCheck) Balanced() bool {
	return c.DebitTambala == c.CreditTambala && c.UnbalancedTransfers == 0
}

// CheckLedger reports total debit and credit amounts and detects malformed transfers.
func CheckLedger(ctx context.Context, db *sql.DB) (LedgerCheck, error) {
	var check LedgerCheck
	err := db.QueryRowContext(ctx, `
		SELECT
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
		FROM ledger_entries`).Scan(&check.DebitTambala, &check.CreditTambala, &check.UnbalancedTransfers)
	if err != nil {
		return LedgerCheck{}, fmt.Errorf("check ledger: %w", err)
	}
	if !check.Balanced() {
		return check, ErrUnbalancedLedger
	}
	return check, nil
}

func newUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

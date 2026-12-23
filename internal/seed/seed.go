package seed

import (
	"context"
	"database/sql"
	"fmt"

	"golang.org/x/crypto/bcrypt"
)

type account struct {
	id          string
	typeName    string
	displayName string
}

type user struct {
	id, accountID, fullName, phone string
}

type merchant struct {
	id, accountID, code, displayName string
}

type wallet struct {
	id, accountID, provider, reference string
}

var accounts = []account{
	{"10000000-0000-4000-8000-000000000001", "user", "Fictional User A"},
	{"10000000-0000-4000-8000-000000000002", "user", "Fictional User B"},
	{"20000000-0000-4000-8000-000000000001", "merchant", "Fictional Mwayi Market"},
	{"20000000-0000-4000-8000-000000000002", "merchant", "Fictional Kasupe Cafe"},
	{"30000000-0000-4000-8000-000000000001", "provider_wallet", "Fictional Airtel wallet"},
	{"30000000-0000-4000-8000-000000000002", "provider_wallet", "Fictional Mpamba wallet"},
	{"30000000-0000-4000-8000-000000000003", "provider_wallet", "Fictional bank wallet"},
	{"40000000-0000-4000-8000-000000000001", "platform_float", "Pay265 demo platform float"},
}

var users = []user{
	{"11000000-0000-4000-8000-000000000001", accounts[0].id, "Fictional User A", "+265000000001"},
	{"11000000-0000-4000-8000-000000000002", accounts[1].id, "Fictional User B", "+265000000002"},
}

var merchants = []merchant{
	{"22000000-0000-4000-8000-000000000001", accounts[2].id, "DEMO-M265-001", "Fictional Mwayi Market"},
	{"22000000-0000-4000-8000-000000000002", accounts[3].id, "DEMO-M265-002", "Fictional Kasupe Cafe"},
}

var wallets = []wallet{
	{"33000000-0000-4000-8000-000000000001", accounts[4].id, "airtel", "fake-airtel-wallet-001"},
	{"33000000-0000-4000-8000-000000000002", accounts[5].id, "mpamba", "fake-mpamba-wallet-001"},
	{"33000000-0000-4000-8000-000000000003", accounts[6].id, "bank", "fake-bank-wallet-001"},
}

var openingBalances = []struct {
	transferID, fromID, toID string
	amount                   int64
}{
	{"51000000-0000-4000-8000-000000000001", accounts[7].id, accounts[0].id, 500000},
	{"51000000-0000-4000-8000-000000000002", accounts[7].id, accounts[1].id, 300000},
}

// Seed inserts the fixed fictional demo records. Repeated calls update the same IDs.
// Set reset to clear all application data before reseeding; this is for local demos only.
func Seed(ctx context.Context, db *sql.DB, reset bool) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin seed: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if reset {
		if _, err := tx.ExecContext(ctx, `TRUNCATE accounts RESTART IDENTITY CASCADE`); err != nil {
			return fmt.Errorf("reset application data: %w", err)
		}
	}
	demoPINHash, err := bcrypt.GenerateFromPassword([]byte("1234"), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash fictional demo PIN: %w", err)
	}
	for _, item := range accounts {
		var pinHash any
		if item.typeName == "user" {
			pinHash = demoPINHash
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO accounts (id, account_type, display_name, pin_hash) VALUES ($1, $2, $3, $4)
			ON CONFLICT (id) DO UPDATE SET account_type = EXCLUDED.account_type, display_name = EXCLUDED.display_name, pin_hash = COALESCE(EXCLUDED.pin_hash, accounts.pin_hash)`,
			item.id, item.typeName, item.displayName, pinHash); err != nil {
			return fmt.Errorf("seed account %s: %w", item.id, err)
		}
	}
	for _, item := range openingBalances {
		if _, err := tx.ExecContext(ctx, `INSERT INTO transfers(id,from_account_id,to_account_id,amount_tambala) VALUES($1,$2,$3,$4) ON CONFLICT(id) DO NOTHING`, item.transferID, item.fromID, item.toID, item.amount); err != nil {
			return fmt.Errorf("seed opening transfer %s: %w", item.transferID, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO ledger_entries(transfer_id,account_id,entry_type,amount_tambala) VALUES($1,$2,'debit',$4),($1,$3,'credit',$4) ON CONFLICT(transfer_id,entry_type) DO NOTHING`, item.transferID, item.fromID, item.toID, item.amount); err != nil {
			return fmt.Errorf("seed opening entries %s: %w", item.transferID, err)
		}
	}
	for _, item := range users {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO users (id, account_id, full_name, phone_e164) VALUES ($1, $2, $3, $4)
			ON CONFLICT (id) DO UPDATE SET account_id = EXCLUDED.account_id, full_name = EXCLUDED.full_name, phone_e164 = EXCLUDED.phone_e164`,
			item.id, item.accountID, item.fullName, item.phone); err != nil {
			return fmt.Errorf("seed user %s: %w", item.id, err)
		}
	}
	for _, item := range merchants {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO merchants (id, account_id, merchant_code, display_name, status) VALUES ($1, $2, $3, $4, 'active')
			ON CONFLICT (id) DO UPDATE SET account_id = EXCLUDED.account_id, merchant_code = EXCLUDED.merchant_code, display_name = EXCLUDED.display_name, status = EXCLUDED.status`,
			item.id, item.accountID, item.code, item.displayName); err != nil {
			return fmt.Errorf("seed merchant %s: %w", item.id, err)
		}
	}
	for _, item := range wallets {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO provider_wallets (id, account_id, provider, wallet_reference) VALUES ($1, $2, $3, $4)
			ON CONFLICT (id) DO UPDATE SET account_id = EXCLUDED.account_id, provider = EXCLUDED.provider, wallet_reference = EXCLUDED.wallet_reference`,
			item.id, item.accountID, item.provider, item.reference); err != nil {
			return fmt.Errorf("seed wallet %s: %w", item.id, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit seed: %w", err)
	}
	return nil
}

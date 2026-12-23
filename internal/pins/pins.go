package pins

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

var (
	ErrInvalidPIN     = errors.New("PIN is invalid")
	ErrRateLimited    = errors.New("PIN attempts are temporarily locked")
	ErrInvalidRequest = errors.New("invalid PIN verification request")
)

var digits = regexp.MustCompile(`^[0-9]{4,8}$`)

type Service struct {
	DB  *sql.DB
	Now func() time.Time
}

// Verify checks a bcrypt hash and limits failures to five per account/device
// in a 15 minute window. Neither the PIN nor hash is returned or logged.
func (s Service) Verify(ctx context.Context, accountID, deviceID, pin string) error {
	if s.DB == nil || accountID == "" || len(deviceID) < 8 || len(deviceID) > 128 || !digits.MatchString(pin) {
		return ErrInvalidRequest
	}
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin PIN check: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `INSERT INTO ussd_pin_attempts(account_id,device_id) VALUES($1,$2) ON CONFLICT(account_id,device_id) DO NOTHING`, accountID, deviceID); err != nil {
		return fmt.Errorf("reserve PIN attempt: %w", err)
	}
	var failures int
	var started time.Time
	var locked sql.NullTime
	if err := tx.QueryRowContext(ctx, `SELECT failed_attempts,window_started_at,locked_until FROM ussd_pin_attempts WHERE account_id=$1 AND device_id=$2 FOR UPDATE`, accountID, deviceID).Scan(&failures, &started, &locked); err != nil {
		return fmt.Errorf("read PIN attempt count: %w", err)
	}
	if locked.Valid && locked.Time.After(now) {
		return ErrRateLimited
	}
	if now.Sub(started) >= 15*time.Minute {
		failures = 0
		started = now
	}
	var hash []byte
	if err := tx.QueryRowContext(ctx, `SELECT pin_hash FROM accounts WHERE id=$1 AND account_type='user' AND status='active'`, accountID).Scan(&hash); err != nil {
		return ErrInvalidPIN
	}
	if err := bcrypt.CompareHashAndPassword(hash, []byte(pin)); err != nil {
		failures++
		var lockedUntil any
		if failures >= 5 {
			lockedUntil = now.Add(15 * time.Minute)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE ussd_pin_attempts SET failed_attempts=$3,window_started_at=$4,locked_until=$5,updated_at=now() WHERE account_id=$1 AND device_id=$2`, accountID, deviceID, failures, started, lockedUntil); err != nil {
			return fmt.Errorf("record failed PIN attempt: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit failed PIN attempt: %w", err)
		}
		if failures >= 5 {
			return ErrRateLimited
		}
		return ErrInvalidPIN
	}
	if _, err := tx.ExecContext(ctx, `UPDATE ussd_pin_attempts SET failed_attempts=0,window_started_at=$3,locked_until=NULL,updated_at=now() WHERE account_id=$1 AND device_id=$2`, accountID, deviceID, now); err != nil {
		return fmt.Errorf("reset PIN attempts: %w", err)
	}
	return tx.Commit()
}

func Hash(pin string) ([]byte, error) {
	if !digits.MatchString(strings.TrimSpace(pin)) {
		return nil, ErrInvalidRequest
	}
	return bcrypt.GenerateFromPassword([]byte(pin), bcrypt.DefaultCost)
}

package authlogin

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"time"

	"pay265/internal/registration"
)

var (
	ErrInvalidPhone = errors.New("invalid Malawi phone number")
	ErrInvalidOTP   = errors.New("invalid or expired one-time code")
	malawiPhone     = regexp.MustCompile(`^\+265[89][0-9]{8}$`)
)

const sessionLifetime = 24 * time.Hour

type Service struct {
	DB       *sql.DB
	OTP      registration.OTPDelivery
	HMACKey  []byte
	Generate func() (string, error)
}

type Session struct {
	Token     string    `json:"session_token"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (s Service) RequestOTP(ctx context.Context, phone string) error {
	phone = strings.TrimSpace(phone)
	if !malawiPhone.MatchString(phone) {
		return ErrInvalidPhone
	}
	if s.DB == nil || s.OTP == nil || len(s.HMACKey) < 32 {
		return errors.New("login service is unavailable")
	}
	var userID string
	err := s.DB.QueryRowContext(ctx, `
		SELECT id FROM users
		WHERE phone_e164 = $1 AND verification_status = 'verified'`, phone).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // Keep the request response identical for unknown phone numbers.
	}
	if err != nil {
		return fmt.Errorf("find login user: %w", err)
	}
	generate := s.Generate
	if generate == nil {
		generate = generateOTP
	}
	code, err := generate()
	if err != nil {
		return fmt.Errorf("generate login code: %w", err)
	}
	if len(code) != 6 {
		return errors.New("OTP generator returned invalid code")
	}
	for _, digit := range code {
		if digit < '0' || digit > '9' {
			return errors.New("OTP generator returned invalid code")
		}
	}
	if _, err := s.DB.ExecContext(ctx, `
		UPDATE users
		SET otp_hash = $2, otp_expires_at = now() + interval '5 minutes', verification_attempts = 0
		WHERE id = $1 AND verification_status = 'verified'`, userID, s.hashOTP(userID, code)); err != nil {
		return fmt.Errorf("store login code: %w", err)
	}
	if err := s.OTP.Send(ctx, phone, code); err != nil {
		return fmt.Errorf("send login code: %w", err)
	}
	return nil
}

func (s Service) VerifyOTP(ctx context.Context, phone, code string) (Session, error) {
	phone = strings.TrimSpace(phone)
	if !malawiPhone.MatchString(phone) || len(code) != 6 {
		return Session{}, ErrInvalidOTP
	}
	for _, digit := range code {
		if digit < '0' || digit > '9' {
			return Session{}, ErrInvalidOTP
		}
	}
	if s.DB == nil || len(s.HMACKey) < 32 {
		return Session{}, errors.New("login service is unavailable")
	}

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return Session{}, fmt.Errorf("begin login verification: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var userID string
	var expectedHash []byte
	var expiresAt sql.NullTime
	var attempts int
	if err := tx.QueryRowContext(ctx, `
		SELECT id, otp_hash, otp_expires_at, verification_attempts
		FROM users
		WHERE phone_e164 = $1 AND verification_status = 'verified'
		FOR UPDATE`, phone).Scan(&userID, &expectedHash, &expiresAt, &attempts); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Session{}, ErrInvalidOTP
		}
		return Session{}, fmt.Errorf("read login challenge: %w", err)
	}
	if attempts >= 3 || !expiresAt.Valid || time.Now().After(expiresAt.Time) || !hmac.Equal(expectedHash, s.hashOTP(userID, code)) {
		if attempts < 3 {
			if _, err := tx.ExecContext(ctx, `UPDATE users SET verification_attempts = verification_attempts + 1 WHERE id = $1`, userID); err != nil {
				return Session{}, fmt.Errorf("record failed login code: %w", err)
			}
			if err := tx.Commit(); err != nil {
				return Session{}, fmt.Errorf("commit failed login code: %w", err)
			}
		}
		return Session{}, ErrInvalidOTP
	}

	token, err := generateSessionToken()
	if err != nil {
		return Session{}, fmt.Errorf("generate session: %w", err)
	}
	expires := time.Now().Add(sessionLifetime)
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO auth_sessions (token_hash, user_id, expires_at)
		VALUES ($1, $2, $3)`, hashToken(token), userID, expires); err != nil {
		return Session{}, fmt.Errorf("store session: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE users SET otp_hash = NULL, otp_expires_at = NULL, verification_attempts = 0 WHERE id = $1`, userID); err != nil {
		return Session{}, fmt.Errorf("clear login code: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Session{}, fmt.Errorf("commit login session: %w", err)
	}
	return Session{Token: token, ExpiresAt: expires}, nil
}

func (s Service) hashOTP(userID, code string) []byte {
	mac := hmac.New(sha256.New, s.HMACKey)
	_, _ = mac.Write([]byte(userID))
	_, _ = mac.Write([]byte{0})
	_, _ = mac.Write([]byte(code))
	return mac.Sum(nil)
}

func hashToken(token string) []byte {
	digest := sha256.Sum256([]byte(token))
	return digest[:]
}

func generateSessionToken() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw[:]), nil
}

func generateOTP() (string, error) {
	value, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", value.Int64()), nil
}

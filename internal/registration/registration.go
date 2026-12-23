package registration

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"time"
)

const maxAttempts = 3

var (
	ErrInvalidRegistration = errors.New("invalid registration")
	ErrInvalidOTP          = errors.New("OTP or provider name did not match")
	ErrNeedsReview         = errors.New("verification needs review")
	ErrNoProviderRecord    = errors.New("no simulated provider name record")
	ErrUserNotFound        = errors.New("user not found")
	ErrUnavailable         = errors.New("registration service is unavailable")
)

type OTPDelivery interface {
	Send(ctx context.Context, phone, code string) error
}

type OTPDiscarder interface {
	Clear(phone string)
}

type NameLookup interface {
	Lookup(ctx context.Context, phone string) (string, error)
}

type FakeOTPDelivery struct {
	mu    sync.Mutex
	codes map[string]deliveredOTP
}

type deliveredOTP struct {
	code      string
	expiresAt time.Time
}

func NewFakeOTPDelivery() *FakeOTPDelivery {
	return &FakeOTPDelivery{codes: make(map[string]deliveredOTP)}
}

func (d *FakeOTPDelivery) Send(_ context.Context, phone, code string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	for recipient, delivered := range d.codes {
		if now.After(delivered.expiresAt) {
			delete(d.codes, recipient)
		}
	}
	d.codes[phone] = deliveredOTP{code: code, expiresAt: now.Add(5 * time.Minute)}
	return nil
}

// CodeForTesting reads a simulated provider inbox for test harnesses only.
func (d *FakeOTPDelivery) CodeForTesting(phone string) (string, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delivered, ok := d.codes[phone]
	if ok && time.Now().After(delivered.expiresAt) {
		delete(d.codes, phone)
		return "", false
	}
	code := delivered.code
	return code, ok
}

func (d *FakeOTPDelivery) Clear(phone string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.codes, phone)
}

type FakeNameLookup struct {
	Records map[string]string
}

func (p FakeNameLookup) Lookup(_ context.Context, phone string) (string, error) {
	name, ok := p.Records[phone]
	if !ok {
		return "", ErrNoProviderRecord
	}
	return name, nil
}

type Service struct {
	DB       *sql.DB
	OTP      OTPDelivery
	Names    NameLookup
	HMACKey  []byte
	Generate func() (string, error)
}

type User struct {
	ID                 string `json:"id"`
	Phone              string `json:"phone"`
	VerificationStatus string `json:"verification_status"`
	OTPSent            bool   `json:"otp_sent"`
}

type VerificationResult struct {
	UserID             string `json:"user_id"`
	VerificationStatus string `json:"verification_status"`
	Attempts           int    `json:"attempts"`
}

func (s Service) Register(ctx context.Context, phone, fullName string) (User, error) {
	if s.DB == nil || s.OTP == nil || len(s.HMACKey) < 32 {
		return User{}, ErrUnavailable
	}
	phone = strings.TrimSpace(phone)
	fullName = strings.TrimSpace(fullName)
	if !validPhone(phone) || fullName == "" || len(fullName) > 100 {
		return User{}, ErrInvalidRegistration
	}

	userID, err := newUUID()
	if err != nil {
		return User{}, fmt.Errorf("generate user id: %w", err)
	}
	accountID, err := newUUID()
	if err != nil {
		return User{}, fmt.Errorf("generate account id: %w", err)
	}
	generate := s.Generate
	if generate == nil {
		generate = randomOTP
	}
	code, err := generate()
	if err != nil {
		return User{}, fmt.Errorf("generate OTP: %w", err)
	}
	if len(code) != 6 || !digits(code) {
		return User{}, errors.New("OTP generator returned invalid code")
	}

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return User{}, fmt.Errorf("begin registration: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO accounts (id, account_type, display_name, status)
		VALUES ($1, 'user', $2, 'inactive')`, accountID, fullName); err != nil {
		return User{}, fmt.Errorf("create user account: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO users (id, account_id, full_name, phone_e164, verification_status, otp_hash, otp_expires_at)
		VALUES ($1, $2, $3, $4, 'pending', $5, now() + interval '5 minutes')`,
		userID, accountID, fullName, phone, s.hashOTP(userID, code)); err != nil {
		return User{}, fmt.Errorf("create user record: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return User{}, fmt.Errorf("commit registration: %w", err)
	}
	if err := s.OTP.Send(ctx, phone, code); err != nil {
		return User{}, fmt.Errorf("send simulated OTP: %w", err)
	}
	return User{ID: userID, Phone: maskPhone(phone), VerificationStatus: "pending", OTPSent: true}, nil
}

func (s Service) Verify(ctx context.Context, userID, code string) (VerificationResult, error) {
	if s.DB == nil || s.Names == nil || len(s.HMACKey) < 32 {
		return VerificationResult{}, ErrUnavailable
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return VerificationResult{}, fmt.Errorf("begin verification: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var phone, fullName, status string
	var attempts int
	var expectedHash []byte
	var expiresAt sql.NullTime
	if err := tx.QueryRowContext(ctx, `
		SELECT u.phone_e164, u.full_name, u.verification_status, u.verification_attempts, u.otp_hash, u.otp_expires_at
		FROM users u JOIN accounts a ON a.id = u.account_id
		WHERE u.id = $1 FOR UPDATE OF u, a`, userID).
		Scan(&phone, &fullName, &status, &attempts, &expectedHash, &expiresAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return VerificationResult{}, ErrUserNotFound
		}
		return VerificationResult{}, fmt.Errorf("read verification record: %w", err)
	}
	if status == "verified" {
		return VerificationResult{UserID: userID, VerificationStatus: status, Attempts: attempts}, nil
	}
	if status == "needs_review" || attempts >= maxAttempts {
		return VerificationResult{UserID: userID, VerificationStatus: "needs_review", Attempts: attempts}, ErrNeedsReview
	}
	if status != "pending" {
		return VerificationResult{}, errors.New("invalid stored verification status")
	}
	if !expiresAt.Valid || time.Now().After(expiresAt.Time) || !hmac.Equal(expectedHash, s.hashOTP(userID, code)) {
		return s.recordFailure(ctx, tx, userID, phone, attempts)
	}

	providerName, err := s.Names.Lookup(ctx, phone)
	if errors.Is(err, ErrNoProviderRecord) || err == nil && normalizeProviderName(providerName) != normalizeProviderName(fullName) {
		return s.recordFailure(ctx, tx, userID, phone, attempts)
	}
	if err != nil {
		return VerificationResult{}, fmt.Errorf("simulated provider lookup: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE users SET verification_status = 'verified', otp_hash = NULL, otp_expires_at = NULL
		WHERE id = $1`, userID); err != nil {
		return VerificationResult{}, fmt.Errorf("mark user verified: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE accounts SET status = 'active' WHERE id = (SELECT account_id FROM users WHERE id = $1)`, userID); err != nil {
		return VerificationResult{}, fmt.Errorf("activate user account: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return VerificationResult{}, fmt.Errorf("commit verification: %w", err)
	}
	s.clearOTP(phone)
	return VerificationResult{UserID: userID, VerificationStatus: "verified", Attempts: attempts}, nil
}

func (s Service) recordFailure(ctx context.Context, tx *sql.Tx, userID, phone string, attempts int) (VerificationResult, error) {
	attempts++
	status := "pending"
	if attempts >= maxAttempts {
		status = "needs_review"
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE users
		SET verification_attempts = $2,
		    verification_status = $3,
		    otp_hash = CASE WHEN $3 = 'needs_review' THEN NULL ELSE otp_hash END,
		    otp_expires_at = CASE WHEN $3 = 'needs_review' THEN NULL ELSE otp_expires_at END
		WHERE id = $1`, userID, attempts, status); err != nil {
		return VerificationResult{}, fmt.Errorf("record verification attempt: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return VerificationResult{}, fmt.Errorf("commit verification attempt: %w", err)
	}
	if status == "needs_review" {
		s.clearOTP(phone)
	}
	result := VerificationResult{UserID: userID, VerificationStatus: status, Attempts: attempts}
	if status == "needs_review" {
		return result, ErrNeedsReview
	}
	return result, ErrInvalidOTP
}

func (s Service) clearOTP(phone string) {
	if discarder, ok := s.OTP.(OTPDiscarder); ok {
		discarder.Clear(phone)
	}
}

func (s Service) hashOTP(userID, code string) []byte {
	mac := hmac.New(sha256.New, s.HMACKey)
	_, _ = mac.Write([]byte(userID))
	_, _ = mac.Write([]byte{0})
	_, _ = mac.Write([]byte(code))
	return mac.Sum(nil)
}

func validPhone(phone string) bool {
	if len(phone) < 9 || len(phone) > 16 || phone[0] != '+' {
		return false
	}
	for _, r := range phone[1:] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func maskPhone(phone string) string {
	if len(phone) <= 7 {
		return "***"
	}
	return phone[:4] + strings.Repeat("*", len(phone)-7) + phone[len(phone)-3:]
}

func randomOTP() (string, error) {
	value, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", value.Int64()), nil
}

func newUUID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	value[6] = value[6]&0x0f | 0x40
	value[8] = value[8]&0x3f | 0x80
	encoded := make([]byte, 32)
	hex.Encode(encoded, value[:])
	return string(encoded[0:8]) + "-" + string(encoded[8:12]) + "-" + string(encoded[12:16]) + "-" + string(encoded[16:20]) + "-" + string(encoded[20:32]), nil
}

func digits(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func normalizeProviderName(name string) string {
	return strings.Join(strings.Fields(strings.ToLower(name)), " ")
}

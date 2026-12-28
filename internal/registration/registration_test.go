package registration

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"pay265/internal/ledger"
	"pay265/internal/testdb"
)

const (
	testPhone           = "+265000000003"
	testUser            = "51000000-0000-4000-8000-000000000001"
	testFundingSource   = "51000000-0000-4000-8000-000000000002"
	testRecipient       = "51000000-0000-4000-8000-000000000003"
	testFundingTransfer = "51000000-0000-4000-8000-000000000004"
)

func newRegistrationMock(t *testing.T) (*sql.DB, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherFunc(func(expected, actual string) error {
		if !strings.Contains(strings.Join(strings.Fields(actual), " "), strings.Join(strings.Fields(expected), " ")) {
			return errors.New("SQL did not contain expected fragment")
		}
		return nil
	})))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, mock
}

func TestRegisterAndVerifyWithFakeProviders(t *testing.T) {
	db, mock := newRegistrationMock(t)
	delivery := NewFakeOTPDelivery()
	service := Service{
		DB:       db,
		OTP:      delivery,
		Names:    FakeNameLookup{Records: map[string]string{testPhone: "Fictional Test User"}},
		HMACKey:  []byte(strings.Repeat("h", 32)),
		Generate: func() (string, error) { return "123456", nil },
	}
	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO accounts").
		WithArgs(sqlmock.AnyArg(), "Fictional Test User").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO users").
		WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), "Fictional Test User", testPhone, sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	registerBody, _ := json.Marshal(map[string]string{"phone": testPhone, "full_name": "Fictional Test User"})
	registerRequest := httptest.NewRequest("POST", "/users", bytes.NewReader(registerBody))
	registerResponse := httptest.NewRecorder()
	handler := NewHandler(service)
	handler.Register(registerResponse, registerRequest)
	if registerResponse.Code != 201 {
		t.Fatalf("registration returned HTTP %d: %s", registerResponse.Code, registerResponse.Body.String())
	}
	if bytes.Contains(registerResponse.Body.Bytes(), []byte("123456")) {
		t.Fatal("registration response exposed the OTP")
	}
	var user User
	if err := json.Unmarshal(registerResponse.Body.Bytes(), &user); err != nil {
		t.Fatal(err)
	}
	if !user.OTPSent || user.VerificationStatus != "pending" {
		t.Fatalf("unexpected registration result: %+v", user)
	}
	if user.Phone == testPhone || !strings.Contains(user.Phone, "*") {
		t.Fatalf("registration response did not mask the phone: %q", user.Phone)
	}
	code, ok := delivery.CodeForTesting(testPhone)
	if !ok || code != "123456" {
		t.Fatal("simulated OTP provider did not receive the code")
	}

	mock.ExpectBegin()
	mock.ExpectQuery("SELECT u.phone_e164, u.full_name, u.verification_status").
		WithArgs(user.ID).
		WillReturnRows(sqlmock.NewRows([]string{"phone", "full_name", "status", "attempts", "otp_hash", "otp_expires_at"}).
			AddRow(testPhone, "Fictional Test User", "pending", 0, service.hashOTP(user.ID, code), time.Now().Add(time.Minute)))
	mock.ExpectExec("UPDATE users SET verification_status = 'verified'").
		WithArgs(user.ID).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("UPDATE accounts SET status = 'active'").
		WithArgs(user.ID).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	verifyBody, _ := json.Marshal(map[string]string{"otp": code})
	verifyRequest := httptest.NewRequest("POST", "/users/"+user.ID+"/verify", bytes.NewReader(verifyBody))
	verifyRequest.SetPathValue("id", user.ID)
	verifyResponse := httptest.NewRecorder()
	handler.Verify(verifyResponse, verifyRequest)
	if verifyResponse.Code != 200 {
		t.Fatalf("verification returned HTTP %d: %s", verifyResponse.Code, verifyResponse.Body.String())
	}
	var verified VerificationResult
	if err := json.Unmarshal(verifyResponse.Body.Bytes(), &verified); err != nil {
		t.Fatal(err)
	}
	if verified.VerificationStatus != "verified" {
		t.Fatalf("unexpected verification result: %+v", verified)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestThreeFailuresMoveAccountToReview(t *testing.T) {
	db, mock := newRegistrationMock(t)
	service := Service{DB: db, Names: FakeNameLookup{Records: map[string]string{testPhone: "Fictional Test User"}}, HMACKey: []byte(strings.Repeat("h", 32))}
	expectedHash := service.hashOTP(testUser, "123456")
	for attempt := 0; attempt < maxAttempts; attempt++ {
		status := "pending"
		if attempt+1 == maxAttempts {
			status = "needs_review"
		}
		mock.ExpectBegin()
		mock.ExpectQuery("SELECT u.phone_e164, u.full_name, u.verification_status").
			WithArgs(testUser).
			WillReturnRows(sqlmock.NewRows([]string{"phone", "full_name", "status", "attempts", "otp_hash", "otp_expires_at"}).
				AddRow(testPhone, "Fictional Test User", "pending", attempt, expectedHash, time.Now().Add(time.Minute)))
		mock.ExpectExec("UPDATE users").
			WithArgs(testUser, attempt+1, status).
			WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()

		result, err := service.Verify(context.Background(), testUser, "999999")
		if attempt+1 < maxAttempts {
			if !errors.Is(err, ErrInvalidOTP) || result.VerificationStatus != "pending" {
				t.Fatalf("attempt %d returned result %+v and error %v", attempt+1, result, err)
			}
		} else if !errors.Is(err, ErrNeedsReview) || result.VerificationStatus != "needs_review" {
			t.Fatalf("third failure returned result %+v and error %v", result, err)
		}
	}
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT u.phone_e164, u.full_name, u.verification_status").
		WithArgs(testUser).
		WillReturnRows(sqlmock.NewRows([]string{"phone", "full_name", "status", "attempts", "otp_hash", "otp_expires_at"}).
			AddRow(testPhone, "Fictional Test User", "needs_review", maxAttempts, nil, nil))
	mock.ExpectRollback()
	result, err := service.Verify(context.Background(), testUser, "123456")
	if !errors.Is(err, ErrNeedsReview) || result.VerificationStatus != "needs_review" || result.Attempts != maxAttempts {
		t.Fatalf("locked OTP verification returned result %+v and error %v; want needs_review", result, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidOTPAndPasswordInputNeverAppearInResponsesOrLogs(t *testing.T) {
	db, mock := newRegistrationMock(t)
	service := Service{DB: db, Names: FakeNameLookup{Records: map[string]string{testPhone: "Fictional Test User"}}, HMACKey: []byte(strings.Repeat("h", 32))}
	handler := NewHandler(service)
	const wrongOTP = "654321"
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT u.phone_e164, u.full_name, u.verification_status").
		WithArgs(testUser).
		WillReturnRows(sqlmock.NewRows([]string{"phone", "full_name", "status", "attempts", "otp_hash", "otp_expires_at"}).
			AddRow(testPhone, "Fictional Test User", "pending", 0, service.hashOTP(testUser, "123456"), time.Now().Add(time.Minute)))
	mock.ExpectExec("UPDATE users").
		WithArgs(testUser, 1, "pending").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	var logs bytes.Buffer
	previousLogWriter := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(previousLogWriter) })

	verifyRequest := httptest.NewRequest("POST", "/users/"+testUser+"/verify", strings.NewReader(`{"otp":"`+wrongOTP+`"}`))
	verifyRequest.SetPathValue("id", testUser)
	verifyResponse := httptest.NewRecorder()
	handler.Verify(verifyResponse, verifyRequest)
	if verifyResponse.Code != 422 {
		t.Fatalf("verification returned HTTP %d: %s", verifyResponse.Code, verifyResponse.Body.String())
	}

	const password = "password-secret-marker"
	registerRequest := httptest.NewRequest("POST", "/users", strings.NewReader(`{"phone":"`+testPhone+`","full_name":"Fictional Test User","password":"`+password+`"}`))
	registerResponse := httptest.NewRecorder()
	handler.Register(registerResponse, registerRequest)
	if registerResponse.Code != 400 {
		t.Fatalf("registration with an unsupported password field returned HTTP %d", registerResponse.Code)
	}

	for _, secret := range []string{wrongOTP, "123456", password} {
		if strings.Contains(verifyResponse.Body.String(), secret) || strings.Contains(registerResponse.Body.String(), secret) || strings.Contains(logs.String(), secret) {
			t.Fatalf("sensitive value was exposed in API output or logs: %q", secret)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestExpiredOTPCountsAsFailure(t *testing.T) {
	db, mock := newRegistrationMock(t)
	service := Service{DB: db, Names: FakeNameLookup{Records: map[string]string{testPhone: "Fictional Test User"}}, HMACKey: []byte(strings.Repeat("h", 32))}
	code := "123456"
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT u.phone_e164, u.full_name, u.verification_status").
		WithArgs(testUser).
		WillReturnRows(sqlmock.NewRows([]string{"phone", "full_name", "status", "attempts", "otp_hash", "otp_expires_at"}).
			AddRow(testPhone, "Fictional Test User", "pending", 0, service.hashOTP(testUser, code), time.Now().Add(-time.Minute)))
	mock.ExpectExec("UPDATE users").
		WithArgs(testUser, 1, "pending").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	result, err := service.Verify(context.Background(), testUser, code)
	if !errors.Is(err, ErrInvalidOTP) || result.VerificationStatus != "pending" || result.Attempts != 1 {
		t.Fatalf("expired OTP returned result %+v and error %v; want one pending failure", result, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestProviderNameMismatchCountsAsFailure(t *testing.T) {
	db, mock := newRegistrationMock(t)
	service := Service{
		DB: db, Names: FakeNameLookup{Records: map[string]string{testPhone: "Different Fictional Name"}},
		HMACKey: []byte(strings.Repeat("h", 32)),
	}
	code := "123456"
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT u.phone_e164, u.full_name, u.verification_status").
		WithArgs(testUser).
		WillReturnRows(sqlmock.NewRows([]string{"phone", "full_name", "status", "attempts", "otp_hash", "otp_expires_at"}).
			AddRow(testPhone, "Fictional Test User", "pending", 0, service.hashOTP(testUser, code), time.Now().Add(time.Minute)))
	mock.ExpectExec("UPDATE users").
		WithArgs(testUser, 1, "pending").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	result, err := service.Verify(context.Background(), testUser, code)
	if !errors.Is(err, ErrInvalidOTP) || result.VerificationStatus != "pending" || result.Attempts != 1 {
		t.Fatalf("name mismatch returned result %+v and error %v; want one pending failure", result, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestUnverifiedAccountCannotTransferUntilVerified(t *testing.T) {
	db := testdb.Database(t)
	ctx := context.Background()
	if _, err := db.Exec(`INSERT INTO accounts (id, account_type, display_name) VALUES ($1, 'user', 'Test funding source')`, testFundingSource); err != nil {
		t.Fatalf("insert funding source: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO accounts (id, account_type, display_name) VALUES ($1, 'user', 'Test recipient')`, testRecipient); err != nil {
		t.Fatalf("insert recipient: %v", err)
	}

	delivery := NewFakeOTPDelivery()
	service := Service{
		DB: db, OTP: delivery,
		Names:    FakeNameLookup{Records: map[string]string{testPhone: "Fictional Test User"}},
		HMACKey:  []byte(strings.Repeat("h", 32)),
		Generate: func() (string, error) { return "123456", nil },
	}
	user, err := service.Register(ctx, testPhone, "Fictional Test User")
	if err != nil {
		t.Fatalf("register user: %v", err)
	}

	var accountID, accountStatus, verificationStatus string
	if err := db.QueryRow(`
		SELECT a.id, a.status, u.verification_status
		FROM accounts a JOIN users u ON u.account_id = a.id
		WHERE u.id = $1`, user.ID).Scan(&accountID, &accountStatus, &verificationStatus); err != nil {
		t.Fatalf("read pending registration state: %v", err)
	}
	if accountStatus != "inactive" || verificationStatus != "pending" {
		t.Fatalf("new registration has account status %q and verification status %q; want inactive and pending", accountStatus, verificationStatus)
	}

	if _, err := db.Exec(`
		INSERT INTO transfers (id, from_account_id, to_account_id, amount_tambala)
		VALUES ($1, $2, $3, 500)`, testFundingTransfer, testFundingSource, accountID); err != nil {
		t.Fatalf("seed test wallet transfer: %v", err)
	}
	if _, err := db.Exec(`
		INSERT INTO ledger_entries (transfer_id, account_id, entry_type, amount_tambala)
		VALUES ($1, $2, 'debit', 500), ($1, $3, 'credit', 500)`, testFundingTransfer, testFundingSource, accountID); err != nil {
		t.Fatalf("seed test wallet entries: %v", err)
	}
	if _, err := ledger.PostTransfer(ctx, db, accountID, testRecipient, 100); !errors.Is(err, ledger.ErrAccountInactive) {
		t.Fatalf("transfer from unverified account returned %v, want ErrAccountInactive", err)
	}

	code, ok := delivery.CodeForTesting(testPhone)
	if !ok {
		t.Fatal("simulated OTP provider has no code for registered user")
	}
	result, err := service.Verify(ctx, user.ID, code)
	if err != nil || result.VerificationStatus != "verified" {
		t.Fatalf("valid OTP returned result %+v and error %v", result, err)
	}
	if _, err := ledger.PostTransfer(ctx, db, accountID, testRecipient, 100); err != nil {
		t.Fatalf("transfer after verification: %v", err)
	}
	if err := db.QueryRow(`SELECT status FROM accounts WHERE id = $1`, accountID).Scan(&accountStatus); err != nil {
		t.Fatalf("read activated account status: %v", err)
	}
	if accountStatus != "active" {
		t.Fatalf("verified account status = %q, want active", accountStatus)
	}
}

func TestUnknownProviderNameCountsAsFailure(t *testing.T) {
	db, mock := newRegistrationMock(t)
	service := Service{DB: db, Names: FakeNameLookup{Records: map[string]string{}}, HMACKey: []byte(strings.Repeat("h", 32))}
	code := "123456"
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT u.phone_e164, u.full_name, u.verification_status").
		WithArgs(testUser).
		WillReturnRows(sqlmock.NewRows([]string{"phone", "full_name", "status", "attempts", "otp_hash", "otp_expires_at"}).
			AddRow(testPhone, "Fictional Test User", "pending", 0, service.hashOTP(testUser, code), time.Now().Add(time.Minute)))
	mock.ExpectExec("UPDATE users").
		WithArgs(testUser, 1, "pending").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	result, err := service.Verify(context.Background(), testUser, code)
	if !errors.Is(err, ErrInvalidOTP) || result.Attempts != 1 {
		t.Fatalf("provider mismatch returned result %+v and error %v", result, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

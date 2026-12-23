package registration

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

const (
	testPhone = "+265000000003"
	testUser  = "51000000-0000-4000-8000-000000000001"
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
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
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

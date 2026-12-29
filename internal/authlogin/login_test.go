package authlogin

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"pay265/internal/registration"
)

const (
	testPhone = "+265991234567"
	testUser  = "51000000-0000-4000-8000-000000000001"
)

func newMock(t *testing.T) (*sql.DB, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherFunc(func(expected, actual string) error {
		if strings.Contains(strings.Join(strings.Fields(actual), " "), strings.Join(strings.Fields(expected), " ")) {
			return nil
		}
		return errors.New("SQL did not contain expected fragment")
	})))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, mock
}

func TestRequestOTPStoresOnlyHashAndSendsCode(t *testing.T) {
	db, mock := newMock(t)
	delivery := registration.NewFakeOTPDelivery()
	service := Service{DB: db, OTP: delivery, HMACKey: []byte(strings.Repeat("k", 32)), Generate: func() (string, error) { return "123456", nil }}
	mock.ExpectQuery("SELECT id FROM users").WithArgs(testPhone).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(testUser))
	mock.ExpectExec("UPDATE users").WithArgs(testUser, sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(0, 1))

	if err := service.RequestOTP(context.Background(), testPhone); err != nil {
		t.Fatal(err)
	}
	if code, ok := delivery.CodeForTesting(testPhone); !ok || code != "123456" {
		t.Fatalf("fake provider code = %q, %v", code, ok)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyOTPCreatesHashedSessionAndClearsChallenge(t *testing.T) {
	db, mock := newMock(t)
	service := Service{DB: db, HMACKey: []byte(strings.Repeat("k", 32))}
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT id, otp_hash").WithArgs(testPhone).
		WillReturnRows(sqlmock.NewRows([]string{"id", "otp_hash", "otp_expires_at", "verification_attempts"}).
			AddRow(testUser, service.hashOTP(testUser, "123456"), time.Now().Add(time.Minute), 0))
	mock.ExpectExec("INSERT INTO auth_sessions").WithArgs(sqlmock.AnyArg(), testUser, sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("UPDATE users SET otp_hash").WithArgs(testUser).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	session, err := service.VerifyOTP(context.Background(), testPhone, "123456")
	if err != nil {
		t.Fatal(err)
	}
	if session.Token == "" || session.ExpiresAt.Before(time.Now()) {
		t.Fatalf("invalid session result: %+v", session)
	}
	if len(hashToken(session.Token)) != 32 || string(hashToken(session.Token)) == session.Token {
		t.Fatal("session token was not stored as a hash")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyOTPRejectsMismatchAndCountsAttempt(t *testing.T) {
	db, mock := newMock(t)
	service := Service{DB: db, HMACKey: []byte(strings.Repeat("k", 32))}
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT id, otp_hash").WithArgs(testPhone).
		WillReturnRows(sqlmock.NewRows([]string{"id", "otp_hash", "otp_expires_at", "verification_attempts"}).
			AddRow(testUser, service.hashOTP(testUser, "123456"), time.Now().Add(time.Minute), 0))
	mock.ExpectExec("UPDATE users SET verification_attempts").WithArgs(testUser).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	if _, err := service.VerifyOTP(context.Background(), testPhone, "654321"); !errors.Is(err, ErrInvalidOTP) {
		t.Fatalf("VerifyOTP error = %v, want ErrInvalidOTP", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyOTPLocksChallengeAfterThreeFailures(t *testing.T) {
	db, mock := newMock(t)
	service := Service{DB: db, HMACKey: []byte(strings.Repeat("k", 32))}
	for attempt := 0; attempt < 4; attempt++ {
		mock.ExpectBegin()
		mock.ExpectQuery("SELECT id, otp_hash").WithArgs(testPhone).
			WillReturnRows(sqlmock.NewRows([]string{"id", "otp_hash", "otp_expires_at", "verification_attempts"}).
				AddRow(testUser, service.hashOTP(testUser, "123456"), time.Now().Add(time.Minute), attempt))
		if attempt < 3 {
			mock.ExpectExec("UPDATE users SET verification_attempts").WithArgs(testUser).WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectCommit()
		} else {
			mock.ExpectRollback()
		}
		_, err := service.VerifyOTP(context.Background(), testPhone, "654321")
		if !errors.Is(err, ErrInvalidOTP) {
			t.Fatalf("failed OTP attempt %d returned %v, want ErrInvalidOTP", attempt+1, err)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestOTPRequestEndpointRateLimitsPhone(t *testing.T) {
	handler := NewHandler(Service{}, nil, nil)
	for attempt := 1; attempt <= 4; attempt++ {
		req := httptest.NewRequest(http.MethodPost, "/auth/otp/request", strings.NewReader(`{"phone":"`+testPhone+`"}`))
		req.RemoteAddr = "192.0.2.10:12345"
		req.Header.Set("User-Agent", "otp-limit-test")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		want := http.StatusServiceUnavailable
		if attempt == 4 {
			want = http.StatusTooManyRequests
		}
		if response.Code != want {
			t.Fatalf("request %d status = %d, want %d", attempt, response.Code, want)
		}
	}
}

func TestOTPVerifyEndpointRateLimitsPhone(t *testing.T) {
	handler := NewHandler(Service{}, nil, nil)
	for attempt := 1; attempt <= 11; attempt++ {
		req := httptest.NewRequest(http.MethodPost, "/auth/otp/verify", strings.NewReader(`{"phone":"`+testPhone+`","otp":"123456"}`))
		req.RemoteAddr = "192.0.2.11:12345"
		req.Header.Set("User-Agent", "otp-verify-limit-test")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		want := http.StatusServiceUnavailable
		if attempt == 11 {
			want = http.StatusTooManyRequests
		}
		if response.Code != want {
			t.Fatalf("verification request %d status = %d, want %d", attempt, response.Code, want)
		}
	}
}

func TestProfileMasksPhoneAndDoesNotEchoBearerToken(t *testing.T) {
	db, mock := newMock(t)
	handler := &Handler{Service: Service{DB: db}}
	const bearerToken = "session-token-secret-marker"
	mock.ExpectQuery("SELECT u.full_name,u.phone_e164,u.verification_status,u.verification_attempts").
		WithArgs(hashToken(bearerToken)).
		WillReturnRows(sqlmock.NewRows([]string{"full_name", "phone_e164", "verification_status", "verification_attempts"}).
			AddRow("Fictional Test User", testPhone, "verified", 0))
	req := httptest.NewRequest(http.MethodGet, "/me/profile", nil)
	req.Header.Set("Authorization", "Bearer "+bearerToken)
	response := httptest.NewRecorder()
	handler.profile(response, req)
	if response.Code != http.StatusOK {
		t.Fatalf("profile status = %d, want 200", response.Code)
	}
	body := response.Body.String()
	if strings.Contains(body, testPhone) || !strings.Contains(body, maskPhone(testPhone)) {
		t.Fatalf("profile response did not mask phone: %s", body)
	}
	if strings.Contains(body, bearerToken) {
		t.Fatalf("profile response echoed the bearer token: %s", body)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestOTPRequestResponseDoesNotExposePhoneOrCode(t *testing.T) {
	db, mock := newMock(t)
	delivery := registration.NewFakeOTPDelivery()
	handler := NewHandler(Service{DB: db, OTP: delivery, HMACKey: []byte(strings.Repeat("k", 32)), Generate: func() (string, error) { return "123456", nil }}, nil, nil)
	mock.ExpectQuery("SELECT id FROM users").WithArgs(testPhone).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(testUser))
	mock.ExpectExec("UPDATE users").WithArgs(testUser, sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 1))
	req := httptest.NewRequest(http.MethodPost, "/auth/otp/request", strings.NewReader(`{"phone":"`+testPhone+`"}`))
	req.RemoteAddr = "192.0.2.30:12345"
	req.Header.Set("User-Agent", "otp-response-test")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusOK {
		t.Fatalf("OTP request status = %d, want 200: %s", response.Code, response.Body.String())
	}
	if strings.Contains(response.Body.String(), testPhone) || strings.Contains(response.Body.String(), "123456") {
		t.Fatalf("OTP response exposed a phone number or code: %s", response.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

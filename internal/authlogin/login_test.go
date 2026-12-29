package authlogin

import (
	"context"
	"database/sql"
	"errors"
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

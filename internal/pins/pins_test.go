package pins

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"golang.org/x/crypto/bcrypt"
)

func TestFiveWrongPINAttemptsLockAccountDevice(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	hash, err := Hash("1234")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	for attempt := 1; attempt <= 5; attempt++ {
		mock.ExpectBegin()
		mock.ExpectExec("INSERT INTO ussd_pin_attempts").WithArgs("10000000-0000-4000-8000-000000000001", "device-12345678").WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectQuery("SELECT failed_attempts,window_started_at,locked_until").WithArgs("10000000-0000-4000-8000-000000000001", "device-12345678").WillReturnRows(sqlmock.NewRows([]string{"failed_attempts", "window_started_at", "locked_until"}).AddRow(attempt-1, now, nil))
		mock.ExpectQuery("SELECT pin_hash FROM accounts").WithArgs("10000000-0000-4000-8000-000000000001").WillReturnRows(sqlmock.NewRows([]string{"pin_hash"}).AddRow(hash))
		var locked any
		if attempt == 5 {
			locked = now.Add(15 * time.Minute)
		}
		mock.ExpectExec("UPDATE ussd_pin_attempts SET failed_attempts").WithArgs("10000000-0000-4000-8000-000000000001", "device-12345678", attempt, now, locked).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()
		got := (Service{DB: db, Now: func() time.Time { return now }}).Verify(context.Background(), "10000000-0000-4000-8000-000000000001", "device-12345678", "9999")
		if attempt < 5 && !errors.Is(got, ErrInvalidPIN) {
			t.Fatalf("attempt %d returned %v, want invalid PIN", attempt, got)
		}
		if attempt == 5 && !errors.Is(got, ErrRateLimited) {
			t.Fatalf("fifth attempt returned %v, want rate limit", got)
		}
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestLockedAccountDeviceCannotTryPINAgain(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO ussd_pin_attempts").
		WithArgs("10000000-0000-4000-8000-000000000001", "device-12345678").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("SELECT failed_attempts,window_started_at,locked_until").
		WithArgs("10000000-0000-4000-8000-000000000001", "device-12345678").
		WillReturnRows(sqlmock.NewRows([]string{"failed_attempts", "window_started_at", "locked_until"}).
			AddRow(5, now.Add(-time.Minute), now.Add(15*time.Minute)))
	mock.ExpectRollback()

	err = (Service{DB: db, Now: func() time.Time { return now }}).
		Verify(context.Background(), "10000000-0000-4000-8000-000000000001", "device-12345678", "1234")
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("locked verification returned %v, want ErrRateLimited", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestPINLockoutExpiresAfterFifteenMinutes(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Date(2026, 12, 23, 10, 16, 0, 0, time.UTC)
	started := now.Add(-16 * time.Minute)
	lockedUntil := now.Add(-time.Minute)
	hash, err := Hash("1234")
	if err != nil {
		t.Fatal(err)
	}
	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO ussd_pin_attempts").WithArgs("10000000-0000-4000-8000-000000000001", "device-12345678").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery("SELECT failed_attempts,window_started_at,locked_until").
		WithArgs("10000000-0000-4000-8000-000000000001", "device-12345678").
		WillReturnRows(sqlmock.NewRows([]string{"failed_attempts", "window_started_at", "locked_until"}).AddRow(5, started, lockedUntil))
	mock.ExpectQuery("SELECT pin_hash FROM accounts").WithArgs("10000000-0000-4000-8000-000000000001").
		WillReturnRows(sqlmock.NewRows([]string{"pin_hash"}).AddRow(hash))
	mock.ExpectExec("UPDATE ussd_pin_attempts SET failed_attempts").
		WithArgs("10000000-0000-4000-8000-000000000001", "device-12345678", 1, now, nil).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	err = (Service{DB: db, Now: func() time.Time { return now }}).
		Verify(context.Background(), "10000000-0000-4000-8000-000000000001", "device-12345678", "9999")
	if !errors.Is(err, ErrInvalidPIN) {
		t.Fatalf("PIN attempt after expired lock returned %v, want ErrInvalidPIN", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestHashStoresBcryptHashInsteadOfPIN(t *testing.T) {
	const pin = "4826"
	first, err := Hash(pin)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Hash(pin)
	if err != nil {
		t.Fatal(err)
	}
	if string(first) == pin || string(second) == pin || string(first) == string(second) {
		t.Fatal("PIN hashes should be salted bcrypt hashes, not the PIN or a repeated hash")
	}
	if err := bcrypt.CompareHashAndPassword(first, []byte(pin)); err != nil {
		t.Fatalf("bcrypt hash did not verify the PIN: %v", err)
	}
	if _, err := Hash("12"); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("invalid PIN returned %v, want ErrInvalidRequest", err)
	}
}

package pins

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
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

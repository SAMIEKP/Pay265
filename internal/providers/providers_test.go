package providers

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestMocksSupportTimeoutFailureAndIdempotentRetry(t *testing.T) {
	factories := []struct {
		name string
		new  func(Options) Provider
	}{
		{name: Airtel, new: func(options Options) Provider { return NewAirtelMock(options) }},
		{name: Mpamba, new: func(options Options) Provider { return NewMpambaMock(options) }},
		{name: Bank, new: func(options Options) Provider { return NewBankMock(options) }},
	}
	for _, factory := range factories {
		t.Run(factory.name, func(t *testing.T) {
			provider := factory.new(Options{TimeoutAfterCharge: 1})
			if err := provider.Charge(context.Background(), "payment-ref", 700); !errors.Is(err, ErrTimeout) {
				t.Fatalf("first call returned %v, want timeout", err)
			}
			if err := provider.Charge(context.Background(), "payment-ref", 700); err != nil {
				t.Fatalf("retry returned %v", err)
			}
			mock := provider.(interface {
				Attempts() int
				SuccessfulCharges() int
			})
			if mock.SuccessfulCharges() != 1 || mock.Attempts() != 2 {
				t.Fatalf("charges=%d attempts=%d, want one charge over two attempts", mock.SuccessfulCharges(), mock.Attempts())
			}
		})
	}
}

func TestMockCanSimulateDelayFailureAndRequestTimeout(t *testing.T) {
	mock := NewMock(Options{Delay: 20 * time.Millisecond, Failures: 1})
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	if err := mock.Charge(ctx, "payment-delay", 100); !errors.Is(err, ErrTimeout) {
		t.Fatalf("delayed call returned %v, want timeout", err)
	}
	if err := mock.Charge(context.Background(), "payment-failure", 100); !errors.Is(err, ErrFailure) {
		t.Fatalf("first available call returned %v, want transient failure", err)
	}
	if err := mock.Charge(context.Background(), "payment-failure", 100); err != nil {
		t.Fatalf("retry returned %v", err)
	}
	if mock.SuccessfulCharges() != 1 {
		t.Fatalf("got %d charges, want one", mock.SuccessfulCharges())
	}
}

func TestMockTimeoutBeforeChargeCanRetryOnce(t *testing.T) {
	mock := NewMock(Options{TimeoutBeforeCharge: 1})

	if err := mock.Charge(context.Background(), "payment-timeout-before-charge", 500); !errors.Is(err, ErrTimeout) {
		t.Fatalf("first call returned %v, want timeout", err)
	}
	if mock.SuccessfulCharges() != 0 {
		t.Fatalf("timeout moved money: got %d charges, want zero", mock.SuccessfulCharges())
	}

	if err := mock.Charge(context.Background(), "payment-timeout-before-charge", 500); err != nil {
		t.Fatalf("retry returned %v, want success", err)
	}
	if mock.SuccessfulCharges() != 1 || mock.Attempts() != 2 {
		t.Fatalf("charges=%d attempts=%d, want one charge over two attempts", mock.SuccessfulCharges(), mock.Attempts())
	}
}

func TestMockFailureDoesNotMoveMoney(t *testing.T) {
	mock := NewMock(Options{Failures: 1})

	if err := mock.Charge(context.Background(), "payment-failure", 500); !errors.Is(err, ErrFailure) {
		t.Fatalf("call returned %v, want provider failure", err)
	}
	if mock.SuccessfulCharges() != 0 || mock.Attempts() != 1 {
		t.Fatalf("charges=%d attempts=%d, want zero charges over one failed attempt", mock.SuccessfulCharges(), mock.Attempts())
	}
}

func TestMockRejectsChangedAmountForOperation(t *testing.T) {
	mock := NewMock(Options{})
	if err := mock.Charge(context.Background(), "stable-ref", 100); err != nil {
		t.Fatal(err)
	}
	if err := mock.Charge(context.Background(), "stable-ref", 101); !errors.Is(err, ErrConflict) {
		t.Fatalf("got %v, want ErrConflict", err)
	}
}

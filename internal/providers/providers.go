package providers

import (
	"context"
	"errors"
	"sync"
	"time"
)

const (
	Airtel = "airtel"
	Mpamba = "mpamba"
	Bank   = "bank"
)

var (
	ErrTimeout  = errors.New("provider timeout")
	ErrFailure  = errors.New("temporary provider failure")
	ErrConflict = errors.New("provider operation reference reused with different amount")
)

type Provider interface {
	Charge(ctx context.Context, operationID string, amountTambala int64) error
}

type Options struct {
	Delay               time.Duration
	TimeoutBeforeCharge int
	TimeoutAfterCharge  int
	Failures            int
}

type Mock struct {
	mu         sync.Mutex
	options    Options
	operations map[string]int64
	attempts   int
	charges    int
}

func NewMock(options Options) *Mock {
	return &Mock{options: options, operations: make(map[string]int64)}
}

func (m *Mock) Charge(ctx context.Context, operationID string, amountTambala int64) error {
	if m.options.Delay > 0 {
		timer := time.NewTimer(m.options.Delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ErrTimeout
		case <-timer.C:
		}
	}
	if err := ctx.Err(); err != nil {
		return ErrTimeout
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.attempts++
	if previousAmount, found := m.operations[operationID]; found {
		if previousAmount != amountTambala {
			return ErrConflict
		}
		return nil
	}
	if m.options.Failures > 0 {
		m.options.Failures--
		return ErrFailure
	}
	if m.options.TimeoutBeforeCharge > 0 {
		m.options.TimeoutBeforeCharge--
		return ErrTimeout
	}
	if operationID == "" || amountTambala <= 0 {
		return ErrConflict
	}
	m.operations[operationID] = amountTambala
	m.charges++
	if m.options.TimeoutAfterCharge > 0 {
		m.options.TimeoutAfterCharge--
		return ErrTimeout
	}
	return nil
}

func (m *Mock) Attempts() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.attempts
}

func (m *Mock) SuccessfulCharges() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.charges
}

type AirtelMock struct{ *Mock }
type MpambaMock struct{ *Mock }
type BankMock struct{ *Mock }

func NewAirtelMock(options Options) *AirtelMock { return &AirtelMock{Mock: NewMock(options)} }
func NewMpambaMock(options Options) *MpambaMock { return &MpambaMock{Mock: NewMock(options)} }
func NewBankMock(options Options) *BankMock     { return &BankMock{Mock: NewMock(options)} }

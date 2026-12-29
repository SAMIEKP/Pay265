package payments

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"pay265/internal/ledger"
	"pay265/internal/pins"
	"pay265/internal/providers"
	"pay265/internal/refunds"
)

var (
	ErrInvalidPayment      = errors.New("invalid payment")
	ErrIdempotencyConflict = errors.New("idempotency key reused with different request")
	ErrUnavailable         = errors.New("payments database is unavailable")
	ErrProviderUnavailable = errors.New("payment provider is unavailable")
)

type Request struct {
	Type               string `json:"type"`
	FromAccountID      string `json:"from_account_id"`
	RecipientAccountID string `json:"recipient_account_id,omitempty"`
	MerchantCode       string `json:"merchant_code,omitempty"`
	Provider           string `json:"provider,omitempty"`
	AmountTambala      int64  `json:"amount_tambala"`
}

type Response struct {
	TransferID    string `json:"transfer_id"`
	Type          string `json:"type"`
	AmountTambala int64  `json:"amount_tambala"`
	PaymentID     string `json:"payment_id,omitempty"`
	Provider      string `json:"provider,omitempty"`
	Status        string `json:"status,omitempty"`
	MerchantName  string `json:"merchant_name,omitempty"`
	CreatedAt     string `json:"created_at,omitempty"`
}

type Service struct {
	DB        *sql.DB
	Providers map[string]providers.Provider
	PINs      *pins.Service
}

func (s Service) Create(ctx context.Context, key string, request Request) (Response, bool, error) {
	if s.DB == nil {
		return Response{}, false, ErrUnavailable
	}
	if err := validateRequest(key, request); err != nil {
		return Response{}, false, err
	}
	if request.Provider != "" && s.Providers[request.Provider] == nil {
		return Response{}, false, ErrProviderUnavailable
	}
	requestHash, err := hashRequest(request)
	if err != nil {
		return Response{}, false, fmt.Errorf("hash payment request: %w", err)
	}

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return Response{}, false, fmt.Errorf("begin payment: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	result, err := tx.ExecContext(ctx, `
		INSERT INTO idempotency_keys (key, request_hash) VALUES ($1, $2)
		ON CONFLICT (key) DO NOTHING`, key, requestHash[:])
	if err != nil {
		return Response{}, false, fmt.Errorf("reserve idempotency key: %w", err)
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return Response{}, false, fmt.Errorf("read idempotency reservation: %w", err)
	}
	if inserted == 0 {
		var storedHash []byte
		var transferID sql.NullString
		if err := tx.QueryRowContext(ctx, `
			SELECT request_hash, transfer_id FROM idempotency_keys WHERE key = $1`, key).
			Scan(&storedHash, &transferID); err != nil {
			return Response{}, false, fmt.Errorf("read idempotent payment: %w", err)
		}
		if len(storedHash) != len(requestHash) || subtle.ConstantTimeCompare(storedHash, requestHash[:]) != 1 {
			return Response{}, false, ErrIdempotencyConflict
		}
		if transferID.Valid {
			response := Response{TransferID: transferID.String, Type: request.Type, AmountTambala: request.AmountTambala}
			if request.Provider != "" {
				var payment providerPayment
				if err := tx.QueryRowContext(ctx, `
					SELECT id, provider, from_account_id, to_account_id, amount_tambala, status, transfer_id
					FROM provider_payments WHERE idempotency_key = $1`, key).
					Scan(&payment.ID, &payment.Provider, &payment.FromAccountID, &payment.ToAccountID, &payment.AmountTambala, &payment.Status, &payment.TransferID); err != nil {
					return Response{}, false, fmt.Errorf("read settled provider payment: %w", err)
				}
				response.PaymentID, response.Provider, response.Status = payment.ID, payment.Provider, payment.Status
			}
			if err := tx.Commit(); err != nil {
				return Response{}, false, fmt.Errorf("commit idempotent replay: %w", err)
			}
			return response, true, nil
		}
		payment, err := loadProviderPayment(ctx, tx, key)
		if err != nil {
			return Response{}, false, err
		}
		if err := tx.Commit(); err != nil {
			return Response{}, false, fmt.Errorf("commit pending payment retry: %w", err)
		}
		if payment.Status == "paid" {
			return providerResponse(payment, request.Type), true, nil
		}
		return s.processProviderPayment(ctx, payment, request.Type, true)
	}

	toAccountID, err := s.resolveRecipient(ctx, tx, request)
	if err != nil {
		return Response{}, false, err
	}
	var senderID string
	if err := tx.QueryRowContext(ctx, `
		SELECT id FROM accounts WHERE id = $1 AND account_type = 'user'`, request.FromAccountID).Scan(&senderID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Response{}, false, ledger.ErrAccountNotFound
		}
		return Response{}, false, fmt.Errorf("read sender account: %w", err)
	}
	if request.Provider != "" {
		if err := ledger.CheckTransferFundsTx(ctx, tx, request.FromAccountID, toAccountID, request.AmountTambala); err != nil {
			return Response{}, false, err
		}
		paymentID, err := newPaymentID()
		if err != nil {
			return Response{}, false, fmt.Errorf("create provider payment id: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO provider_payments (id, idempotency_key, provider, from_account_id, to_account_id, amount_tambala, status)
			VALUES ($1, $2, $3, $4, $5, $6, 'pending')`,
			paymentID, key, request.Provider, request.FromAccountID, toAccountID, request.AmountTambala); err != nil {
			return Response{}, false, fmt.Errorf("create pending provider payment: %w", err)
		}
		payment := providerPayment{ID: paymentID, Provider: request.Provider, FromAccountID: request.FromAccountID, ToAccountID: toAccountID, AmountTambala: request.AmountTambala, Status: "pending"}
		if err := tx.Commit(); err != nil {
			return Response{}, false, fmt.Errorf("commit pending provider payment: %w", err)
		}
		return s.processProviderPayment(ctx, payment, request.Type, false)
	}
	transferID, err := ledger.PostTransferTx(ctx, tx, request.FromAccountID, toAccountID, request.AmountTambala)
	if err != nil {
		return Response{}, false, err
	}
	if request.Type == "merchant" {
		if err := refunds.CollectMerchantRefundDebtTx(ctx, tx, toAccountID, request.AmountTambala); err != nil {
			return Response{}, false, err
		}
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE idempotency_keys SET transfer_id = $2 WHERE key = $1`, key, transferID); err != nil {
		return Response{}, false, fmt.Errorf("save idempotent payment result: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Response{}, false, fmt.Errorf("commit payment: %w", err)
	}
	return Response{TransferID: transferID, Type: request.Type, AmountTambala: request.AmountTambala}, false, nil
}

type providerPayment struct {
	ID            string
	Provider      string
	FromAccountID string
	ToAccountID   string
	AmountTambala int64
	Status        string
	TransferID    sql.NullString
}

func loadProviderPayment(ctx context.Context, tx *sql.Tx, key string) (providerPayment, error) {
	var payment providerPayment
	err := tx.QueryRowContext(ctx, `
		SELECT id, provider, from_account_id, to_account_id, amount_tambala, status, transfer_id
		FROM provider_payments WHERE idempotency_key = $1`, key).
		Scan(&payment.ID, &payment.Provider, &payment.FromAccountID, &payment.ToAccountID, &payment.AmountTambala, &payment.Status, &payment.TransferID)
	if err != nil {
		return providerPayment{}, fmt.Errorf("read pending provider payment: %w", err)
	}
	return payment, nil
}

func (s Service) processProviderPayment(ctx context.Context, payment providerPayment, paymentType string, replay bool) (Response, bool, error) {
	provider := s.Providers[payment.Provider]
	if provider == nil {
		return Response{}, replay, ErrProviderUnavailable
	}
	if err := provider.Charge(ctx, payment.ID, payment.AmountTambala); err != nil {
		return providerResponse(payment, paymentType), replay, nil
	}
	status, err := s.markProviderPaid(ctx, payment.ID)
	if err != nil {
		return Response{}, replay, err
	}
	payment.Status = status
	return providerResponse(payment, paymentType), replay, nil
}

func providerResponse(payment providerPayment, paymentType string) Response {
	return Response{
		PaymentID:     payment.ID,
		Provider:      payment.Provider,
		Type:          paymentType,
		AmountTambala: payment.AmountTambala,
		Status:        payment.Status,
		TransferID:    payment.TransferID.String,
	}
}

func (s Service) markProviderPaid(ctx context.Context, paymentID string) (string, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("begin provider payment update: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `UPDATE provider_payments SET status = 'paid', updated_at = now() WHERE id = $1 AND status = 'pending'`, paymentID); err != nil {
		return "", fmt.Errorf("mark provider payment paid: %w", err)
	}
	var status string
	if err := tx.QueryRowContext(ctx, `SELECT status FROM provider_payments WHERE id = $1`, paymentID).Scan(&status); err != nil {
		return "", fmt.Errorf("read paid provider payment: %w", err)
	}
	if status != "paid" && status != "settled" {
		return "", errors.New("provider payment did not reach paid status")
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("commit provider payment state: %w", err)
	}
	return status, nil
}

func newPaymentID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	value[6] = value[6]&0x0f | 0x40
	value[8] = value[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", value[0:4], value[4:6], value[6:8], value[8:10], value[10:16]), nil
}

func (s Service) resolveRecipient(ctx context.Context, tx *sql.Tx, request Request) (string, error) {
	if request.Type == "p2p" {
		var accountID string
		if err := tx.QueryRowContext(ctx, `
			SELECT id FROM accounts WHERE id = $1 AND account_type = 'user'`, request.RecipientAccountID).Scan(&accountID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return "", ledger.ErrAccountNotFound
			}
			return "", fmt.Errorf("read recipient account: %w", err)
		}
		return accountID, nil
	}

	var accountID, merchantStatus, accountStatus string
	if err := tx.QueryRowContext(ctx, `
		SELECT m.account_id, m.status, a.status
		FROM merchants m JOIN accounts a ON a.id = m.account_id
		WHERE m.merchant_code = $1`, request.MerchantCode).
		Scan(&accountID, &merchantStatus, &accountStatus); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", ledger.ErrAccountNotFound
		}
		return "", fmt.Errorf("read merchant: %w", err)
	}
	if merchantStatus != "active" || accountStatus != "active" {
		return "", ledger.ErrAccountInactive
	}
	return accountID, nil
}

func validateRequest(key string, request Request) error {
	if key == "" || len(key) > 255 || strings.TrimSpace(key) != key || strings.ContainsAny(key, "\r\n\x00") {
		return fmt.Errorf("%w: invalid Idempotency-Key", ErrInvalidPayment)
	}
	if request.FromAccountID == "" || request.AmountTambala <= 0 {
		return fmt.Errorf("%w: sender and positive amount_tambala are required", ErrInvalidPayment)
	}
	switch request.Type {
	case "merchant":
		if request.MerchantCode == "" || request.RecipientAccountID != "" {
			return fmt.Errorf("%w: merchant_code is required for merchant payments", ErrInvalidPayment)
		}
	case "p2p":
		if request.RecipientAccountID == "" || request.MerchantCode != "" || request.FromAccountID == request.RecipientAccountID {
			return fmt.Errorf("%w: distinct recipient_account_id is required for p2p payments", ErrInvalidPayment)
		}
	default:
		return fmt.Errorf("%w: type must be merchant or p2p", ErrInvalidPayment)
	}
	if request.Provider != "" && request.Provider != providers.Airtel && request.Provider != providers.Mpamba && request.Provider != providers.Bank {
		return fmt.Errorf("%w: provider must be airtel, mpamba, or bank", ErrInvalidPayment)
	}
	return nil
}

func hashRequest(request Request) ([32]byte, error) {
	encoded, err := json.Marshal(request)
	if err != nil {
		return [32]byte{}, err
	}
	return sha256.Sum256(encoded), nil
}

type Handler struct {
	Service Service
}

func NewHandler(db *sql.DB) http.Handler {
	return Handler{Service: Service{DB: db}}
}

func NewHandlerWithProviders(db *sql.DB, providerSet map[string]providers.Provider) http.Handler {
	return Handler{Service: Service{DB: db, Providers: providerSet}}
}

func NewHandlerWithProvidersAndPIN(db *sql.DB, providerSet map[string]providers.Provider, pinService *pins.Service) http.Handler {
	return Handler{Service: Service{DB: db, Providers: providerSet, PINs: pinService}}
}

func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if h.Service.DB == nil {
		writeError(w, http.StatusServiceUnavailable, ErrUnavailable.Error())
		return
	}
	key := r.Header.Get("Idempotency-Key")
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	var request Request
	if err := decoder.Decode(&request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON payment request")
		return
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "request must contain one JSON object")
		return
	}
	if pin := r.Header.Get("X-USSD-PIN"); pin != "" || r.Header.Get("X-USSD-Device") != "" {
		if pin == "" || h.Service.PINs == nil {
			writeError(w, http.StatusBadRequest, "PIN verification is unavailable")
			return
		}
		if err := h.Service.PINs.Verify(r.Context(), request.FromAccountID, r.Header.Get("X-USSD-Device"), pin); err != nil {
			status := http.StatusUnauthorized
			message := "PIN is invalid"
			if errors.Is(err, pins.ErrRateLimited) {
				status = http.StatusTooManyRequests
				message = err.Error()
			} else if errors.Is(err, pins.ErrInvalidRequest) {
				status = http.StatusBadRequest
				message = err.Error()
			} else if errors.Is(err, pins.ErrInvalidPIN) {
				status = http.StatusUnauthorized
				message = err.Error()
			} else {
				status = http.StatusServiceUnavailable
				message = "PIN verification is unavailable"
			}
			writeError(w, status, message)
			return
		}
	}

	response, replay, err := h.Service.Create(r.Context(), key, request)
	if err != nil {
		status := http.StatusInternalServerError
		message := "payment could not be processed"
		switch {
		case errors.Is(err, ErrInvalidPayment), errors.Is(err, ledger.ErrInvalidTransfer):
			status = http.StatusBadRequest
			message = err.Error()
		case errors.Is(err, ErrIdempotencyConflict):
			status = http.StatusConflict
			message = ErrIdempotencyConflict.Error()
		case errors.Is(err, ledger.ErrInsufficientBalance), errors.Is(err, ledger.ErrAccountInactive):
			status = http.StatusUnprocessableEntity
			message = err.Error()
		case errors.Is(err, ledger.ErrAccountNotFound):
			status = http.StatusNotFound
			message = ledger.ErrAccountNotFound.Error()
		case errors.Is(err, ErrUnavailable):
			status = http.StatusServiceUnavailable
			message = ErrUnavailable.Error()
		case errors.Is(err, ErrProviderUnavailable):
			status = http.StatusServiceUnavailable
			message = ErrProviderUnavailable.Error()
		}
		writeError(w, status, message)
		return
	}
	status := http.StatusCreated
	if response.Status == "pending" || response.Status == "paid" {
		status = http.StatusAccepted
	} else if replay {
		status = http.StatusOK
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(response)
}

func writeError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}

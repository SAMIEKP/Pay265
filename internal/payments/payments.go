package payments

import (
	"context"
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
)

var (
	ErrInvalidPayment      = errors.New("invalid payment")
	ErrIdempotencyConflict = errors.New("idempotency key reused with different request")
	ErrUnavailable         = errors.New("payments database is unavailable")
)

type Request struct {
	Type               string `json:"type"`
	FromAccountID      string `json:"from_account_id"`
	RecipientAccountID string `json:"recipient_account_id,omitempty"`
	MerchantCode       string `json:"merchant_code,omitempty"`
	AmountTambala      int64  `json:"amount_tambala"`
}

type Response struct {
	TransferID    string `json:"transfer_id"`
	Type          string `json:"type"`
	AmountTambala int64  `json:"amount_tambala"`
}

type Service struct {
	DB *sql.DB
}

func (s Service) Create(ctx context.Context, key string, request Request) (Response, bool, error) {
	if s.DB == nil {
		return Response{}, false, ErrUnavailable
	}
	if err := validateRequest(key, request); err != nil {
		return Response{}, false, err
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
		if !transferID.Valid {
			return Response{}, false, errors.New("idempotency record has no transfer result")
		}
		if err := tx.Commit(); err != nil {
			return Response{}, false, fmt.Errorf("commit idempotent replay: %w", err)
		}
		return Response{TransferID: transferID.String, Type: request.Type, AmountTambala: request.AmountTambala}, true, nil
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
	transferID, err := ledger.PostTransferTx(ctx, tx, request.FromAccountID, toAccountID, request.AmountTambala)
	if err != nil {
		return Response{}, false, err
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
		}
		writeError(w, status, message)
		return
	}
	status := http.StatusCreated
	if replay {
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

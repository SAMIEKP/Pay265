package merchants

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"pay265/internal/qr"
)

const Pending = "pending"

var (
	ErrInvalidMerchant = errors.New("invalid merchant")
	ErrNotFound        = errors.New("merchant not found")
	ErrUnavailable     = errors.New("merchant service is unavailable")
	ErrSuspended       = errors.New("merchant is suspended")
)

type CreateRequest struct {
	Name string `json:"name"`
	City string `json:"city"`
}

type Merchant struct {
	Code   string `json:"merchant_code"`
	Name   string `json:"name"`
	City   string `json:"city"`
	Status string `json:"status"`
}

type QRResponse struct {
	MerchantCode string `json:"merchant_code"`
	Status       string `json:"status"`
	Payload      string `json:"payload"`
}

type Service struct {
	DB *sql.DB
}

func (s Service) FixedQR(ctx context.Context, code string, amount int64) (QRResponse, error) {
	if s.DB == nil {
		return QRResponse{}, ErrUnavailable
	}
	if amount <= 0 {
		return QRResponse{}, ErrInvalidMerchant
	}
	var merchant Merchant
	if err := s.DB.QueryRowContext(ctx, `SELECT merchant_code,display_name,city,status FROM merchants WHERE merchant_code=$1`, code).Scan(&merchant.Code, &merchant.Name, &merchant.City, &merchant.Status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return QRResponse{}, ErrNotFound
		}
		return QRResponse{}, err
	}
	if merchant.Status != "active" {
		return QRResponse{}, ErrSuspended
	}
	payload, err := qr.Build(qr.Data{Type: qr.Merchant, RecipientID: merchant.Code, AmountTambala: amount, Name: merchant.Name, City: merchant.City})
	if err != nil {
		return QRResponse{}, err
	}
	return QRResponse{MerchantCode: merchant.Code, Status: merchant.Status, Payload: payload}, nil
}

func (s Service) Create(ctx context.Context, request CreateRequest) (Merchant, error) {
	if s.DB == nil {
		return Merchant{}, ErrUnavailable
	}
	request.Name = strings.TrimSpace(request.Name)
	request.City = strings.TrimSpace(request.City)
	if request.Name == "" || request.City == "" {
		return Merchant{}, fmt.Errorf("%w: name and city are required", ErrInvalidMerchant)
	}
	if _, err := qr.Build(qr.Data{Type: qr.Merchant, RecipientID: "M265000000000", Name: request.Name, City: request.City}); err != nil {
		return Merchant{}, fmt.Errorf("%w: %v", ErrInvalidMerchant, err)
	}

	merchantID, err := newUUID()
	if err != nil {
		return Merchant{}, fmt.Errorf("create merchant id: %w", err)
	}
	accountID, err := newUUID()
	if err != nil {
		return Merchant{}, fmt.Errorf("create merchant account id: %w", err)
	}
	merchantCode := "M265" + strings.ToUpper(strings.ReplaceAll(merchantID, "-", "")[:10])

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return Merchant{}, fmt.Errorf("begin merchant creation: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO accounts (id, account_type, display_name, status)
		VALUES ($1, 'merchant', $2, 'active')`, accountID, request.Name); err != nil {
		return Merchant{}, fmt.Errorf("create merchant account: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO merchants (id, account_id, merchant_code, display_name, status, city)
		VALUES ($1, $2, $3, $4, 'pending', $5)`, merchantID, accountID, merchantCode, request.Name, request.City); err != nil {
		return Merchant{}, fmt.Errorf("create merchant record: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Merchant{}, fmt.Errorf("commit merchant creation: %w", err)
	}
	return Merchant{Code: merchantCode, Name: request.Name, City: request.City, Status: Pending}, nil
}

func (s Service) QR(ctx context.Context, code string) (QRResponse, error) {
	if s.DB == nil {
		return QRResponse{}, ErrUnavailable
	}
	var merchant Merchant
	if err := s.DB.QueryRowContext(ctx, `
		SELECT merchant_code, display_name, city, status
		FROM merchants WHERE merchant_code = $1`, code).
		Scan(&merchant.Code, &merchant.Name, &merchant.City, &merchant.Status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return QRResponse{}, ErrNotFound
		}
		return QRResponse{}, fmt.Errorf("read merchant for QR: %w", err)
	}
	if merchant.Status == "suspended" {
		return QRResponse{}, ErrSuspended
	}
	payload, err := qr.Build(qr.Data{Type: qr.Merchant, RecipientID: merchant.Code, Name: merchant.Name, City: merchant.City})
	if err != nil {
		return QRResponse{}, fmt.Errorf("build merchant QR: %w", err)
	}
	return QRResponse{MerchantCode: merchant.Code, Status: merchant.Status, Payload: payload}, nil
}

type CreateHandler struct{ Service Service }

func NewCreateHandler(db *sql.DB) http.Handler {
	return CreateHandler{Service: Service{DB: db}}
}

func (h CreateHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.Service.DB == nil {
		merchantError(w, http.StatusServiceUnavailable, ErrUnavailable.Error())
		return
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	var request CreateRequest
	if err := decoder.Decode(&request); err != nil {
		merchantError(w, http.StatusBadRequest, "invalid merchant request")
		return
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		merchantError(w, http.StatusBadRequest, "request must contain one JSON object")
		return
	}
	merchant, err := h.Service.Create(r.Context(), request)
	if err != nil {
		status, message := merchantStatus(err)
		merchantError(w, status, message)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(merchant)
}

type QRHandler struct{ Service Service }

func NewQRHandler(db *sql.DB) http.Handler {
	return QRHandler{Service: Service{DB: db}}
}

func (h QRHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.Service.DB == nil {
		merchantError(w, http.StatusServiceUnavailable, ErrUnavailable.Error())
		return
	}
	response, err := h.Service.QR(r.Context(), r.PathValue("code"))
	if err != nil {
		status, message := merchantStatus(err)
		merchantError(w, status, message)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(response)
}

func merchantStatus(err error) (int, string) {
	switch {
	case errors.Is(err, ErrInvalidMerchant):
		return http.StatusBadRequest, err.Error()
	case errors.Is(err, ErrNotFound):
		return http.StatusNotFound, ErrNotFound.Error()
	case errors.Is(err, ErrSuspended):
		return http.StatusConflict, ErrSuspended.Error()
	case errors.Is(err, ErrUnavailable):
		return http.StatusServiceUnavailable, ErrUnavailable.Error()
	default:
		return http.StatusInternalServerError, "merchant request could not be processed"
	}
}

func merchantError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}

func newUUID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	value[6] = value[6]&0x0f | 0x40
	value[8] = value[8]&0x3f | 0x80
	encoded := make([]byte, 32)
	hex.Encode(encoded, value[:])
	return string(encoded[0:8]) + "-" + string(encoded[8:12]) + "-" + string(encoded[12:16]) + "-" + string(encoded[16:20]) + "-" + string(encoded[20:32]), nil
}

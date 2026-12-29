package authlogin

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"pay265/internal/ledger"
	"pay265/internal/merchants"
	"pay265/internal/payments"
	"pay265/internal/pins"
	"pay265/internal/providers"
	"pay265/internal/qr"
)

type Handler struct {
	Service   Service
	limits    *rateLimiter
	Providers map[string]providers.Provider
	PINs      *pins.Service
}

func NewHandler(service Service, providerSet map[string]providers.Provider, pinService *pins.Service) http.Handler {
	h := &Handler{Service: service, limits: newRateLimiter(), Providers: providerSet, PINs: pinService}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /auth/otp/request", h.requestOTP)
	mux.HandleFunc("POST /auth/otp/verify", h.verifyOTP)
	mux.HandleFunc("GET /me/home", h.home)
	mux.HandleFunc("POST /qr/parse", h.parseQR)
	mux.HandleFunc("POST /payments", h.payment)
	mux.HandleFunc("GET /payments/{id}/status", h.paymentStatus)
	mux.HandleFunc("GET /me/transactions", h.transactions)
	mux.HandleFunc("GET /me/transactions/{id}", h.transactionDetail)
	mux.HandleFunc("POST /me/transactions/{id}/problems", h.reportTransactionProblem)
	mux.HandleFunc("GET /recipients/lookup", h.recipientLookup)
	mux.HandleFunc("GET /me/merchant", h.merchantDashboard)
	mux.HandleFunc("POST /me/merchant/qr", h.createFixedQR)
	mux.HandleFunc("GET /me/profile", h.profile)
	mux.HandleFunc("POST /auth/logout", h.logout)
	return mux
}

type HomeTransaction struct {
	ID            string    `json:"id"`
	Direction     string    `json:"direction"`
	AmountTambala int64     `json:"amount_tambala"`
	Counterparty  string    `json:"counterparty"`
	CreatedAt     time.Time `json:"created_at"`
}

type HomeResponse struct {
	BalanceTambala int64             `json:"balance_tambala"`
	Transactions   []HomeTransaction `json:"transactions"`
}

type ParsedQR struct {
	Type               qr.Type `json:"type"`
	MerchantCode       string  `json:"merchant_code,omitempty"`
	RecipientAccountID string  `json:"recipient_account_id,omitempty"`
	RecipientName      string  `json:"recipient_name"`
	City               string  `json:"city,omitempty"`
	AmountTambala      int64   `json:"amount_tambala"`
	Reference          string  `json:"reference,omitempty"`
}

func (h *Handler) parseQR(w http.ResponseWriter, r *http.Request) {
	token := bearerToken(r.Header.Get("Authorization"))
	if token == "" {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	var request struct {
		QRText string `json:"qr_text"`
	}
	if !decodeJSON(w, r, &request) || len(request.QRText) == 0 || len(request.QRText) > 2048 {
		writeError(w, http.StatusBadRequest, "invalid QR request")
		return
	}
	data, err := qr.Parse(request.QRText)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid QR code")
		return
	}
	if h.Service.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "QR validation is unavailable")
		return
	}
	var userID string
	err = h.Service.DB.QueryRowContext(r.Context(), `
		SELECT u.id FROM auth_sessions s
		JOIN users u ON u.id = s.user_id
		JOIN accounts a ON a.id = u.account_id
		WHERE s.token_hash = $1 AND s.revoked_at IS NULL AND s.expires_at > now()
		  AND u.verification_status = 'verified' AND a.status = 'active'`, hashToken(token)).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusUnauthorized, "session expired")
		return
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "QR validation is unavailable")
		return
	}

	validated := ParsedQR{Type: data.Type, AmountTambala: data.AmountTambala, Reference: data.Reference}
	var target string
	switch data.Type {
	case qr.Merchant:
		err = h.Service.DB.QueryRowContext(r.Context(), `
			SELECT merchant_code, display_name, city FROM merchants
			WHERE merchant_code = $1 AND status = 'active'`, data.RecipientID).
			Scan(&validated.MerchantCode, &validated.RecipientName, &validated.City)
		target = data.RecipientID
	case qr.Personal:
		err = h.Service.DB.QueryRowContext(r.Context(), `
			SELECT a.id, a.display_name FROM accounts a
			JOIN users u ON u.account_id = a.id
			WHERE (a.id::text = $1 OR u.id::text = $1)
			  AND a.status = 'active' AND u.verification_status = 'verified'`, data.RecipientID).
			Scan(&validated.RecipientAccountID, &validated.RecipientName)
		target = validated.RecipientAccountID
	default:
		writeError(w, http.StatusUnprocessableEntity, "invalid QR recipient")
		return
	}
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "QR recipient is unavailable")
		return
	}
	if _, err := h.Service.DB.ExecContext(r.Context(), `
		INSERT INTO admin_audit_log (actor, action, target, outcome)
		VALUES ($1, 'customer.qr.recipient.view', $2, 'success')`, "customer:"+userID, target); err != nil {
		writeError(w, http.StatusInternalServerError, "QR could not be validated")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(validated)
}

func (h *Handler) home(w http.ResponseWriter, r *http.Request) {
	token := bearerToken(r.Header.Get("Authorization"))
	if token == "" {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	if h.Service.DB == nil {
		writeError(w, http.StatusServiceUnavailable, "home data is unavailable")
		return
	}
	tx, err := h.Service.DB.BeginTx(r.Context(), &sql.TxOptions{ReadOnly: false})
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "home data is unavailable")
		return
	}
	defer func() { _ = tx.Rollback() }()

	var userID, accountID string
	err = tx.QueryRowContext(r.Context(), `
		SELECT u.id, u.account_id
		FROM auth_sessions s
		JOIN users u ON u.id = s.user_id
		JOIN accounts a ON a.id = u.account_id
		WHERE s.token_hash = $1 AND s.revoked_at IS NULL AND s.expires_at > now()
		  AND u.verification_status = 'verified' AND a.status = 'active'`, hashToken(token)).Scan(&userID, &accountID)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusUnauthorized, "session expired")
		return
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "home data is unavailable")
		return
	}

	var home HomeResponse
	err = tx.QueryRowContext(r.Context(), `
		SELECT COALESCE(SUM(CASE WHEN le.entry_type = 'credit' THEN le.amount_tambala ELSE -le.amount_tambala END), 0)
			- COALESCE((SELECT SUM(amount_tambala) FROM provider_payments WHERE from_account_id = $1 AND status IN ('pending', 'paid')), 0)
			- COALESCE((SELECT SUM(amount_tambala) FROM reversal_requests WHERE recipient_account_id = $1 AND status = 'pending'), 0)
		FROM ledger_entries le WHERE le.account_id = $1`, accountID).Scan(&home.BalanceTambala)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "home data is unavailable")
		return
	}
	rows, err := tx.QueryContext(r.Context(), `
		SELECT t.id,
			CASE WHEN t.from_account_id = $1 THEN 'sent' ELSE 'received' END,
			t.amount_tambala,
			CASE WHEN t.from_account_id = $1 THEN 'Sent payment' ELSE 'Received payment' END,
			t.created_at
		FROM transfers t
		WHERE t.from_account_id = $1 OR t.to_account_id = $1
		ORDER BY t.created_at DESC, t.id DESC
		LIMIT 5`, accountID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "home data is unavailable")
		return
	}
	home.Transactions = make([]HomeTransaction, 0, 5)
	for rows.Next() {
		var item HomeTransaction
		if err := rows.Scan(&item.ID, &item.Direction, &item.AmountTambala, &item.Counterparty, &item.CreatedAt); err != nil {
			_ = rows.Close()
			writeError(w, http.StatusInternalServerError, "home data is unavailable")
			return
		}
		home.Transactions = append(home.Transactions, item)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		writeError(w, http.StatusInternalServerError, "home data is unavailable")
		return
	}
	if err := rows.Close(); err != nil {
		writeError(w, http.StatusInternalServerError, "home data is unavailable")
		return
	}
	if _, err := tx.ExecContext(r.Context(), `
		INSERT INTO admin_audit_log (actor, action, target, outcome)
		VALUES ($1, 'customer.home.view', $2, 'success')`, "customer:"+userID, accountID); err != nil {
		writeError(w, http.StatusInternalServerError, "home data is unavailable")
		return
	}
	if err := tx.Commit(); err != nil {
		writeError(w, http.StatusInternalServerError, "home data is unavailable")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(home)
}

func bearerToken(header string) string {
	parts := strings.Fields(header)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return ""
	}
	return parts[1]
}

func (h *Handler) requestOTP(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Phone string `json:"phone"`
	}
	if !decodeJSON(w, r, &request) {
		writeError(w, http.StatusBadRequest, "invalid OTP request")
		return
	}
	phone := strings.TrimSpace(request.Phone)
	if !malawiPhone.MatchString(phone) {
		writeError(w, http.StatusBadRequest, "invalid Malawi phone number")
		return
	}
	if !h.withinLimits(r, phone, 3) {
		writeError(w, http.StatusTooManyRequests, "too many code requests; try again later")
		return
	}
	if err := h.Service.RequestOTP(r.Context(), phone); err != nil {
		if errors.Is(err, ErrInvalidPhone) {
			writeError(w, http.StatusBadRequest, "invalid Malawi phone number")
			return
		}
		writeError(w, http.StatusServiceUnavailable, "could not request a code")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]bool{"otp_sent": true})
}

func (h *Handler) verifyOTP(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Phone string `json:"phone"`
		OTP   string `json:"otp"`
	}
	if !decodeJSON(w, r, &request) {
		writeError(w, http.StatusBadRequest, "invalid verification request")
		return
	}
	request.Phone = strings.TrimSpace(request.Phone)
	if !malawiPhone.MatchString(request.Phone) {
		writeError(w, http.StatusUnauthorized, "invalid or expired code")
		return
	}
	if !h.withinLimits(r, request.Phone, 10) {
		writeError(w, http.StatusTooManyRequests, "too many verification attempts; try again later")
		return
	}
	session, err := h.Service.VerifyOTP(r.Context(), request.Phone, request.OTP)
	if errors.Is(err, ErrInvalidOTP) {
		writeError(w, http.StatusUnauthorized, "invalid or expired code")
		return
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "could not verify code")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(session)
}

func (h *Handler) payment(w http.ResponseWriter, r *http.Request) {
	if h.Service.DB == nil || h.PINs == nil {
		writeError(w, http.StatusServiceUnavailable, "payment service is unavailable")
		return
	}
	var request struct {
		Type               string `json:"type"`
		MerchantCode       string `json:"merchant_code,omitempty"`
		RecipientAccountID string `json:"recipient_account_id,omitempty"`
		AmountTambala      int64  `json:"amount_tambala"`
		Provider           string `json:"provider"`
	}
	if !decodeJSON(w, r, &request) {
		writeError(w, http.StatusBadRequest, "invalid payment request")
		return
	}
	token := bearerToken(r.Header.Get("Authorization"))
	if token == "" {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	var accountID string
	if err := h.Service.DB.QueryRowContext(r.Context(), `
		SELECT u.account_id FROM auth_sessions s
		JOIN users u ON u.id = s.user_id JOIN accounts a ON a.id = u.account_id
		WHERE s.token_hash = $1 AND s.revoked_at IS NULL AND s.expires_at > now()
		AND u.verification_status = 'verified' AND a.status = 'active'`, hashToken(token)).Scan(&accountID); err != nil {
		writeError(w, http.StatusUnauthorized, "session expired")
		return
	}
	pin := r.Header.Get("X-USSD-PIN")
	if err := h.PINs.Verify(r.Context(), accountID, "pay265-app-device", pin); err != nil {
		status := http.StatusUnauthorized
		message := "PIN is invalid"
		if errors.Is(err, pins.ErrRateLimited) {
			status, message = http.StatusTooManyRequests, err.Error()
		} else if errors.Is(err, pins.ErrInvalidRequest) {
			status, message = http.StatusBadRequest, err.Error()
		} else if !errors.Is(err, pins.ErrInvalidPIN) {
			status, message = http.StatusServiceUnavailable, "PIN verification is unavailable"
		}
		writeError(w, status, message)
		return
	}
	key := r.Header.Get("Idempotency-Key")
	response, replay, err := (payments.Service{DB: h.Service.DB, Providers: h.Providers}).Create(r.Context(), key, payments.Request{
		Type: request.Type, FromAccountID: accountID, MerchantCode: request.MerchantCode,
		RecipientAccountID: request.RecipientAccountID, AmountTambala: request.AmountTambala, Provider: request.Provider,
	})
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, payments.ErrInvalidPayment) {
			status = http.StatusBadRequest
		}
		if errors.Is(err, payments.ErrIdempotencyConflict) {
			status = http.StatusConflict
		}
		if errors.Is(err, payments.ErrProviderUnavailable) {
			status = http.StatusServiceUnavailable
		}
		if errors.Is(err, ledger.ErrInsufficientBalance) || errors.Is(err, ledger.ErrAccountInactive) {
			status = http.StatusUnprocessableEntity
		}
		writeError(w, status, "payment could not be processed")
		return
	}
	if response.PaymentID != "" {
		_ = h.Service.DB.QueryRowContext(r.Context(), `
			SELECT COALESCE(m.display_name, a.display_name, 'Pay265 recipient'), p.created_at
			FROM provider_payments p LEFT JOIN merchants m ON m.account_id = p.to_account_id
			LEFT JOIN accounts a ON a.id = p.to_account_id WHERE p.id = $1`, response.PaymentID).
			Scan(&response.MerchantName, &response.CreatedAt)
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

func (h *Handler) paymentStatus(w http.ResponseWriter, r *http.Request) {
	token := bearerToken(r.Header.Get("Authorization"))
	if token == "" || h.Service.DB == nil {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	var result payments.Response
	var created time.Time
	err := h.Service.DB.QueryRowContext(r.Context(), `
		SELECT p.id, p.status, p.amount_tambala, p.transfer_id, p.created_at,
		       COALESCE(m.display_name, recipient.display_name, 'Pay265 recipient')
		FROM auth_sessions s
		JOIN users u ON u.id = s.user_id
		JOIN provider_payments p ON p.from_account_id = u.account_id
		LEFT JOIN merchants m ON m.account_id = p.to_account_id
		LEFT JOIN accounts recipient ON recipient.id = p.to_account_id AND m.id IS NULL
		WHERE s.token_hash = $1 AND s.revoked_at IS NULL AND s.expires_at > now()
		  AND p.id = $2`, hashToken(token), r.PathValue("id")).
		Scan(&result.PaymentID, &result.Status, &result.AmountTambala, &result.TransferID, &created, &result.MerchantName)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "payment not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "payment status unavailable")
		return
	}
	result.CreatedAt = created.UTC().Format(time.RFC3339)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}

type TransactionItem struct {
	ID            string    `json:"id"`
	Kind          string    `json:"kind"`
	Status        string    `json:"status"`
	Direction     string    `json:"direction"`
	AmountTambala int64     `json:"amount_tambala"`
	Counterparty  string    `json:"counterparty"`
	CreatedAt     time.Time `json:"created_at"`
}

type TransactionPage struct {
	Items      []TransactionItem `json:"items"`
	NextCursor string            `json:"next_cursor,omitempty"`
}

func (h *Handler) transactions(w http.ResponseWriter, r *http.Request) {
	accountID, ok := h.accountForRequest(w, r)
	if !ok {
		return
	}
	limit := 20
	if raw := r.URL.Query().Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 50 {
			writeError(w, http.StatusBadRequest, "invalid page size")
			return
		}
		limit = parsed
	}
	kind := r.URL.Query().Get("type")
	if kind != "" && kind != "payment" && kind != "refund" && kind != "transfer" {
		writeError(w, http.StatusBadRequest, "invalid transaction filter")
		return
	}
	var cursorTime time.Time
	var cursorID string
	if cursor := r.URL.Query().Get("cursor"); cursor != "" {
		parts := strings.SplitN(cursor, "|", 2)
		if len(parts) != 2 {
			writeError(w, http.StatusBadRequest, "invalid page cursor")
			return
		}
		parsed, err := time.Parse(time.RFC3339Nano, parts[0])
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid page cursor")
			return
		}
		cursorTime, cursorID = parsed, parts[1]
	}
	rows, err := h.Service.DB.QueryContext(r.Context(), `
		SELECT id, kind, status, direction, amount_tambala, counterparty, created_at FROM (
		 SELECT t.id::text id, CASE WHEN EXISTS(SELECT 1 FROM provider_payments p WHERE p.transfer_id=t.id) THEN 'payment' ELSE 'transfer' END kind,
		 CASE WHEN EXISTS(SELECT 1 FROM provider_payments p WHERE p.transfer_id=t.id) THEN 'paid' ELSE 'completed' END status,
		 CASE WHEN t.from_account_id=$1 THEN 'sent' ELSE 'received' END direction, t.amount_tambala,
		 CASE WHEN t.from_account_id=$1 THEN COALESCE(m.display_name, recipient.display_name, 'Recipient') ELSE COALESCE(sender.display_name, 'Sender') END counterparty, t.created_at
		 FROM transfers t JOIN accounts sender ON sender.id=t.from_account_id JOIN accounts recipient ON recipient.id=t.to_account_id
		 LEFT JOIN merchants m ON m.account_id=CASE WHEN t.from_account_id=$1 THEN t.to_account_id ELSE t.from_account_id END
		 WHERE (t.from_account_id=$1 OR t.to_account_id=$1) AND NOT EXISTS(SELECT 1 FROM refund_transfers rt WHERE rt.transfer_id=t.id)
		 UNION ALL
		 SELECT r.id::text, 'refund', 'paid', 'received', r.amount_tambala, COALESCE(m.display_name,'Merchant refund'), r.created_at
		 FROM refunds r LEFT JOIN merchants m ON m.account_id=r.merchant_account_id WHERE r.payer_account_id=$1
		) history
		WHERE ($2='' OR kind=$2) AND ($3::timestamptz IS NULL OR (created_at,id)<($3,$4))
		ORDER BY created_at DESC,id DESC LIMIT $5`, accountID, kind, nullableTime(cursorTime), cursorID, limit+1)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "transaction history unavailable")
		return
	}
	defer rows.Close()
	page := TransactionPage{Items: make([]TransactionItem, 0, limit)}
	for rows.Next() {
		var item TransactionItem
		if err := rows.Scan(&item.ID, &item.Kind, &item.Status, &item.Direction, &item.AmountTambala, &item.Counterparty, &item.CreatedAt); err != nil {
			writeError(w, http.StatusInternalServerError, "transaction history unavailable")
			return
		}
		page.Items = append(page.Items, item)
	}
	if err := rows.Err(); err != nil {
		writeError(w, http.StatusInternalServerError, "transaction history unavailable")
		return
	}
	if len(page.Items) > limit {
		page.Items = page.Items[:limit]
		last := page.Items[len(page.Items)-1]
		page.NextCursor = last.CreatedAt.UTC().Format(time.RFC3339Nano) + "|" + last.ID
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(page)
}

func (h *Handler) transactionDetail(w http.ResponseWriter, r *http.Request) {
	accountID, ok := h.accountForRequest(w, r)
	if !ok {
		return
	}
	var item TransactionItem
	err := h.Service.DB.QueryRowContext(r.Context(), `SELECT t.id::text, CASE WHEN p.id IS NULL THEN 'transfer' ELSE 'payment' END, CASE WHEN p.status='pending' THEN 'pending' ELSE 'paid' END, CASE WHEN t.from_account_id=$1 THEN 'sent' ELSE 'received' END, t.amount_tambala, CASE WHEN t.from_account_id=$1 THEN COALESCE(m.display_name,a2.display_name,'Recipient') ELSE a1.display_name END,t.created_at FROM transfers t LEFT JOIN provider_payments p ON p.transfer_id=t.id JOIN accounts a1 ON a1.id=t.from_account_id JOIN accounts a2 ON a2.id=t.to_account_id LEFT JOIN merchants m ON m.account_id=t.to_account_id WHERE t.id::text=$2 AND (t.from_account_id=$1 OR t.to_account_id=$1)`, accountID, r.PathValue("id")).Scan(&item.ID, &item.Kind, &item.Status, &item.Direction, &item.AmountTambala, &item.Counterparty, &item.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "transaction not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "transaction unavailable")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(item)
}

func (h *Handler) accountForRequest(w http.ResponseWriter, r *http.Request) (string, bool) {
	token := bearerToken(r.Header.Get("Authorization"))
	if token == "" || h.Service.DB == nil {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return "", false
	}
	var accountID string
	err := h.Service.DB.QueryRowContext(r.Context(), `SELECT u.account_id FROM auth_sessions s JOIN users u ON u.id=s.user_id WHERE s.token_hash=$1 AND s.revoked_at IS NULL AND s.expires_at>now()`, hashToken(token)).Scan(&accountID)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "session expired")
		return "", false
	}
	return accountID, true
}

func nullableTime(value time.Time) any {
	if value.IsZero() {
		return nil
	}
	return value
}

func newUUID() string {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return ""
	}
	value[6] = value[6]&0x0f | 0x40
	value[8] = value[8]&0x3f | 0x80
	encoded := make([]byte, 32)
	hex.Encode(encoded, value[:])
	return string(encoded[:8]) + "-" + string(encoded[8:12]) + "-" + string(encoded[12:16]) + "-" + string(encoded[16:20]) + "-" + string(encoded[20:])
}

func (h *Handler) reportTransactionProblem(w http.ResponseWriter, r *http.Request) {
	accountID, ok := h.accountForRequest(w, r)
	if !ok {
		return
	}
	var input struct {
		Reason string `json:"reason"`
		Note   string `json:"note"`
	}
	if !decodeJSON(w, r, &input) || (input.Reason != "wrong_merchant" && input.Reason != "wrong_amount" && input.Reason != "duplicate" && input.Reason != "other") || len(strings.TrimSpace(input.Note)) > 500 {
		writeError(w, http.StatusBadRequest, "invalid problem report")
		return
	}
	var transferID string
	if err := h.Service.DB.QueryRowContext(r.Context(), `SELECT id::text FROM transfers WHERE id::text=$1 AND (from_account_id=$2 OR to_account_id=$2)`, r.PathValue("id"), accountID).Scan(&transferID); err != nil {
		writeError(w, http.StatusNotFound, "transaction not found")
		return
	}
	var id string
	err := h.Service.DB.QueryRowContext(r.Context(), `INSERT INTO disputes(id,transfer_id,opened_by_account_id,reason,status) VALUES($1,$2,$3,$4,'open') RETURNING id::text`, newUUID(), transferID, accountID, input.Reason+": "+strings.TrimSpace(input.Note)).Scan(&id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "problem report could not be submitted")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]string{"case_reference": id, "status": "open"})
}

func (h *Handler) recipientLookup(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.accountForRequest(w, r); !ok {
		return
	}
	phone := strings.TrimSpace(r.URL.Query().Get("phone"))
	if !malawiPhone.MatchString(phone) {
		writeError(w, http.StatusBadRequest, "invalid Malawi phone number")
		return
	}
	var result struct {
		AccountID string `json:"account_id"`
		Name      string `json:"name"`
	}
	err := h.Service.DB.QueryRowContext(r.Context(), `SELECT a.id::text,u.full_name FROM users u JOIN accounts a ON a.id=u.account_id WHERE u.phone_e164=$1 AND u.verification_status='verified' AND a.status='active'`, phone).Scan(&result.AccountID, &result.Name)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "verified recipient not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "recipient lookup unavailable")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}

type MerchantDashboard struct {
	Code       string            `json:"merchant_code"`
	Name       string            `json:"name"`
	City       string            `json:"city"`
	Payload    string            `json:"payload"`
	TodaySales int64             `json:"today_sales_tambala"`
	Payments   []MerchantPayment `json:"payments"`
}
type MerchantPayment struct {
	ID            string    `json:"id"`
	AmountTambala int64     `json:"amount_tambala"`
	CreatedAt     time.Time `json:"created_at"`
	Status        string    `json:"status"`
}

func (h *Handler) merchantDashboard(w http.ResponseWriter, r *http.Request) {
	accountID, ok := h.accountForRequest(w, r)
	if !ok {
		return
	}
	var data MerchantDashboard
	err := h.Service.DB.QueryRowContext(r.Context(), `SELECT merchant_code,display_name,city FROM merchants WHERE account_id=$1 AND status='active'`, accountID).Scan(&data.Code, &data.Name, &data.City)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusForbidden, "merchant access required")
		return
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "merchant data unavailable")
		return
	}
	qrResponse, err := (merchants.Service{DB: h.Service.DB}).QR(r.Context(), data.Code)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "merchant QR unavailable")
		return
	}
	data.Payload = qrResponse.Payload
	if err := h.Service.DB.QueryRowContext(r.Context(), `SELECT COALESCE(SUM(t.amount_tambala),0) FROM provider_payments p JOIN transfers t ON t.id=p.transfer_id WHERE p.to_account_id=$1 AND t.created_at >= CURRENT_DATE`, accountID).Scan(&data.TodaySales); err != nil {
		writeError(w, http.StatusServiceUnavailable, "sales unavailable")
		return
	}
	rows, err := h.Service.DB.QueryContext(r.Context(), `SELECT p.id,p.amount_tambala,p.updated_at,p.status FROM provider_payments p WHERE p.to_account_id=$1 ORDER BY p.created_at DESC LIMIT 10`, accountID)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "payments unavailable")
		return
	}
	defer rows.Close()
	data.Payments = make([]MerchantPayment, 0)
	for rows.Next() {
		var item MerchantPayment
		if err := rows.Scan(&item.ID, &item.AmountTambala, &item.CreatedAt, &item.Status); err != nil {
			writeError(w, http.StatusInternalServerError, "payments unavailable")
			return
		}
		data.Payments = append(data.Payments, item)
	}
	if rows.Err() != nil {
		writeError(w, http.StatusInternalServerError, "payments unavailable")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(data)
}

func (h *Handler) createFixedQR(w http.ResponseWriter, r *http.Request) {
	accountID, ok := h.accountForRequest(w, r)
	if !ok {
		return
	}
	var input struct {
		AmountTambala int64 `json:"amount_tambala"`
	}
	if !decodeJSON(w, r, &input) || input.AmountTambala <= 0 {
		writeError(w, http.StatusBadRequest, "invalid fixed amount")
		return
	}
	var code string
	if err := h.Service.DB.QueryRowContext(r.Context(), `SELECT merchant_code FROM merchants WHERE account_id=$1 AND status='active'`, accountID).Scan(&code); err != nil {
		writeError(w, http.StatusForbidden, "merchant access required")
		return
	}
	result, err := (merchants.Service{DB: h.Service.DB}).FixedQR(r.Context(), code, input.AmountTambala)
	if err != nil {
		writeError(w, http.StatusBadRequest, "could not create fixed amount QR")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}

func (h *Handler) profile(w http.ResponseWriter, r *http.Request) {
	token := bearerToken(r.Header.Get("Authorization"))
	if token == "" || h.Service.DB == nil {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	var profile struct {
		Name                          string `json:"name"`
		Phone                         string `json:"phone"`
		VerificationStatus            string `json:"verification_status"`
		VerificationAttempts          int    `json:"verification_attempts"`
		VerificationAttemptsRemaining int    `json:"verification_attempts_remaining"`
		DailyLimitTambala             int64  `json:"daily_limit_tambala"`
		TransactionLimitTambala       int64  `json:"transaction_limit_tambala"`
	}
	err := h.Service.DB.QueryRowContext(r.Context(), `SELECT u.full_name,u.phone_e164,u.verification_status,u.verification_attempts FROM auth_sessions s JOIN users u ON u.id=s.user_id WHERE s.token_hash=$1 AND s.revoked_at IS NULL AND s.expires_at>now()`, hashToken(token)).Scan(&profile.Name, &profile.Phone, &profile.VerificationStatus, &profile.VerificationAttempts)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "session expired")
		return
	}
	profile.Phone = maskPhone(profile.Phone)
	profile.VerificationAttemptsRemaining = 3 - profile.VerificationAttempts
	profile.DailyLimitTambala = 5000000
	profile.TransactionLimitTambala = 1000000
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(profile)
}

func maskPhone(phone string) string {
	if len(phone) <= 7 {
		return "***"
	}
	return phone[:4] + strings.Repeat("*", len(phone)-7) + phone[len(phone)-3:]
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	token := bearerToken(r.Header.Get("Authorization"))
	if token != "" && h.Service.DB != nil {
		_, _ = h.Service.DB.ExecContext(r.Context(), `UPDATE auth_sessions SET revoked_at=now() WHERE token_hash=$1 AND revoked_at IS NULL`, hashToken(token))
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) withinLimits(r *http.Request, phone string, phoneLimit int) bool {
	window := 15 * time.Minute
	return h.limits.allow("phone:"+phone, phoneLimit, window) &&
		h.limits.allow("ip:"+clientIP(r), 10, window) &&
		h.limits.allow("device:"+r.UserAgent(), 10, window)
}

func decodeJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target) == nil && errors.Is(decoder.Decode(new(any)), io.EOF)
}

func writeError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return host
	}
	return r.RemoteAddr
}

type rateLimiter struct {
	mu      sync.Mutex
	entries map[string][]time.Time
}

func newRateLimiter() *rateLimiter {
	return &rateLimiter{entries: make(map[string][]time.Time)}
}

func (l *rateLimiter) allow(key string, limit int, window time.Duration) bool {
	now := time.Now()
	cutoff := now.Add(-window)
	l.mu.Lock()
	defer l.mu.Unlock()
	previous := l.entries[key]
	active := previous[:0]
	for _, at := range previous {
		if at.After(cutoff) {
			active = append(active, at)
		}
	}
	if len(active) >= limit {
		l.entries[key] = active
		return false
	}
	l.entries[key] = append(active, now)
	if len(l.entries) > 10000 {
		for staleKey, entries := range l.entries {
			kept := entries[:0]
			for _, at := range entries {
				if at.After(cutoff) {
					kept = append(kept, at)
				}
			}
			if len(kept) == 0 {
				delete(l.entries, staleKey)
			} else {
				l.entries[staleKey] = kept
			}
		}
	}
	return true
}

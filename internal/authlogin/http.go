package authlogin

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"pay265/internal/qr"
)

type Handler struct {
	Service Service
	limits  *rateLimiter
}

func NewHandler(service Service) http.Handler {
	h := &Handler{Service: service, limits: newRateLimiter()}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /auth/otp/request", h.requestOTP)
	mux.HandleFunc("POST /auth/otp/verify", h.verifyOTP)
	mux.HandleFunc("GET /me/home", h.home)
	mux.HandleFunc("POST /qr/parse", h.parseQR)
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

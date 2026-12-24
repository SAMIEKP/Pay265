package ussd

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

type Handler struct{ DB *sql.DB }

func NewHandler(db *sql.DB) http.Handler {
	h := Handler{DB: db}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/ussd/accounts/{id}/balance", h.balance)
	mux.HandleFunc("GET /api/ussd/accounts/{id}/transactions", h.transactions)
	mux.HandleFunc("GET /api/ussd/merchants/{code}", h.merchant)
	mux.HandleFunc("POST /api/ussd/problems", h.problem)
	return mux
}

func (h Handler) merchant(w http.ResponseWriter, r *http.Request) {
	if h.DB == nil {
		ussdJSON(w, 503, map[string]string{"error": "USSD data is unavailable"})
		return
	}
	var merchant struct {
		Code   string `json:"merchant_code"`
		Name   string `json:"name"`
		Status string `json:"status"`
	}
	err := h.DB.QueryRowContext(r.Context(), `SELECT merchant_code,display_name,status FROM merchants WHERE merchant_code=$1`, r.PathValue("code")).
		Scan(&merchant.Code, &merchant.Name, &merchant.Status)
	if errors.Is(err, sql.ErrNoRows) {
		ussdJSON(w, 404, map[string]string{"error": "merchant not found"})
		return
	}
	if err != nil {
		ussdJSON(w, 500, map[string]string{"error": "merchant unavailable"})
		return
	}
	if merchant.Status != "active" {
		ussdJSON(w, 409, map[string]string{"error": "merchant is not available for payments"})
		return
	}
	ussdJSON(w, 200, merchant)
}

func (h Handler) balance(w http.ResponseWriter, r *http.Request) {
	if h.DB == nil {
		ussdJSON(w, 503, map[string]string{"error": "USSD data is unavailable"})
		return
	}
	var balance int64
	err := h.DB.QueryRowContext(r.Context(), `SELECT COALESCE(SUM(CASE WHEN le.entry_type='credit' THEN le.amount_tambala ELSE -le.amount_tambala END),0)
		- COALESCE((SELECT SUM(amount_tambala) FROM provider_payments WHERE from_account_id=a.id AND status IN ('pending','paid')),0)
		- COALESCE((SELECT SUM(amount_tambala) FROM reversal_requests WHERE recipient_account_id=a.id AND status='pending'),0)
		FROM accounts a LEFT JOIN ledger_entries le ON le.account_id=a.id WHERE a.id=$1 AND a.account_type='user' AND a.status='active' GROUP BY a.id`, r.PathValue("id")).Scan(&balance)
	if errors.Is(err, sql.ErrNoRows) {
		ussdJSON(w, 404, map[string]string{"error": "demo account not found"})
		return
	}
	if err != nil {
		ussdJSON(w, 500, map[string]string{"error": "balance unavailable"})
		return
	}
	ussdJSON(w, 200, map[string]int64{"available_tambala": balance})
}

func (h Handler) transactions(w http.ResponseWriter, r *http.Request) {
	if h.DB == nil {
		ussdJSON(w, 503, map[string]string{"error": "USSD data is unavailable"})
		return
	}
	rows, err := h.DB.QueryContext(r.Context(), `SELECT t.id,CASE WHEN t.from_account_id=$1 THEN 'sent' ELSE 'received' END,COALESCE(NULLIF(u.full_name,''),NULLIF(sender.display_name,''),'Unknown sender'),t.amount_tambala,t.created_at FROM transfers t JOIN accounts sender ON sender.id=t.from_account_id LEFT JOIN users u ON u.account_id=sender.id WHERE t.from_account_id=$1 OR t.to_account_id=$1 ORDER BY t.created_at DESC LIMIT 10`, r.PathValue("id"))
	if err != nil {
		ussdJSON(w, 500, map[string]string{"error": "history unavailable"})
		return
	}
	defer rows.Close()
	type item struct {
		ID            string    `json:"id"`
		Direction     string    `json:"direction"`
		SenderName    string    `json:"sender_name"`
		AmountTambala int64     `json:"amount_tambala"`
		CreatedAt     time.Time `json:"created_at"`
	}
	items := []item{}
	for rows.Next() {
		var value item
		if err := rows.Scan(&value.ID, &value.Direction, &value.SenderName, &value.AmountTambala, &value.CreatedAt); err != nil {
			ussdJSON(w, 500, map[string]string{"error": "history unavailable"})
			return
		}
		items = append(items, value)
	}
	if err := rows.Err(); err != nil {
		ussdJSON(w, 500, map[string]string{"error": "history unavailable"})
		return
	}
	ussdJSON(w, 200, items)
}

func (h Handler) problem(w http.ResponseWriter, r *http.Request) {
	if h.DB == nil {
		ussdJSON(w, 503, map[string]string{"error": "USSD data is unavailable"})
		return
	}
	var input struct {
		AccountID   string `json:"account_id"`
		Category    string `json:"category"`
		Description string `json:"description"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || input.AccountID == "" || (input.Category != "payment" && input.Category != "account" && input.Category != "other") || strings.TrimSpace(input.Description) == "" || len(input.Description) > 1000 {
		ussdJSON(w, 400, map[string]string{"error": "invalid problem report"})
		return
	}
	id := randomID()
	result, err := h.DB.ExecContext(r.Context(), `INSERT INTO ussd_problems(id,account_id,category,description) SELECT $1,a.id,$3,$4 FROM accounts a WHERE a.id=$2 AND a.account_type='user'`, id, input.AccountID, input.Category, strings.TrimSpace(input.Description))
	if err != nil {
		ussdJSON(w, 500, map[string]string{"error": "problem report failed"})
		return
	}
	rows, err := result.RowsAffected()
	if err != nil || rows != 1 {
		ussdJSON(w, 404, map[string]string{"error": "demo account not found"})
		return
	}
	ussdJSON(w, 201, map[string]string{"id": id, "status": "open", "message": "Your problem was recorded."})
}

func randomID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic("secure random unavailable")
	}
	s := hex.EncodeToString(b)
	return fmt.Sprintf("%s-%s-4%s-8%s-%s", s[:8], s[8:12], s[13:16], s[17:20], s[20:32])
}
func ussdJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

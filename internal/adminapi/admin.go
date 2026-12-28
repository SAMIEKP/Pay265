package adminapi

import (
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

type Handler struct {
	DB                *sql.DB
	Token, OTP, Actor string
}

func NewHandler(db *sql.DB, token, otp, actor string) http.Handler {
	h := Handler{DB: db, Token: token, OTP: otp, Actor: actor}
	if h.Actor == "" {
		h.Actor = "demo-admin"
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/admin/transactions", h.transactions)
	mux.HandleFunc("GET /api/admin/summary", h.summary)
	mux.HandleFunc("GET /api/admin/merchants", h.merchants)
	mux.HandleFunc("PATCH /api/admin/merchants/{code}/status", h.merchantStatus)
	mux.HandleFunc("GET /api/admin/balances", h.balances)
	mux.HandleFunc("GET /api/admin/ledger/check", h.ledgerCheck)
	mux.HandleFunc("GET /api/admin/disputes", h.disputes)
	mux.HandleFunc("GET /api/admin/audit", h.auditLog)
	mux.HandleFunc("GET /api/admin/ussd/problems", h.ussdProblems)
	mux.HandleFunc("PATCH /api/admin/disputes/{id}", h.resolveDispute)
	return h.authorize(mux)
}

func (h Handler) summary(w http.ResponseWriter, r *http.Request) {
	h.run(w, r, "summary.read", "dashboard", func(tx *sql.Tx) (any, int, error) {
		var transferCount, volume, activeMerchants, suspendedMerchants, openDisputes, merchantDebt, unbalanced int64
		if err := tx.QueryRowContext(r.Context(), `SELECT COUNT(*),COALESCE(SUM(amount_tambala),0) FROM transfers`).Scan(&transferCount, &volume); err != nil {
			return nil, 500, err
		}
		if err := tx.QueryRowContext(r.Context(), `SELECT COUNT(*) FILTER(WHERE status='active'),COUNT(*) FILTER(WHERE status='suspended') FROM merchants`).Scan(&activeMerchants, &suspendedMerchants); err != nil {
			return nil, 500, err
		}
		if err := tx.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM disputes WHERE status='open'`).Scan(&openDisputes); err != nil {
			return nil, 500, err
		}
		if err := tx.QueryRowContext(r.Context(), `SELECT COALESCE(SUM(outstanding_tambala),0) FROM merchant_refund_debts`).Scan(&merchantDebt); err != nil {
			return nil, 500, err
		}
		if err := tx.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM (SELECT t.id FROM transfers t LEFT JOIN ledger_entries le ON le.transfer_id=t.id GROUP BY t.id,t.amount_tambala HAVING COUNT(le.id)<>2 OR COALESCE(SUM(le.amount_tambala) FILTER(WHERE le.entry_type='debit'),0)<>t.amount_tambala OR COALESCE(SUM(le.amount_tambala) FILTER(WHERE le.entry_type='credit'),0)<>t.amount_tambala) bad`).Scan(&unbalanced); err != nil {
			return nil, 500, err
		}
		alerts := []string{}
		if suspendedMerchants > 0 {
			alerts = append(alerts, "Suspended merchants need review.")
		}
		if openDisputes > 0 {
			alerts = append(alerts, "Open disputes need a decision.")
		}
		if merchantDebt > 0 {
			alerts = append(alerts, "Merchant refund debt is outstanding.")
		}
		if unbalanced > 0 {
			alerts = append(alerts, "Ledger check found unbalanced transfers.")
		}
		return map[string]any{"transaction_count": transferCount, "volume_tambala": volume, "active_merchants": activeMerchants, "suspended_merchants": suspendedMerchants, "open_disputes": openDisputes, "merchant_debt_tambala": merchantDebt, "unbalanced_transfers": unbalanced, "alerts": alerts}, 200, nil
	})
}

func (h Handler) authorize(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		otp := r.Header.Get("X-Admin-OTP")
		valid := h.Token != "" && h.OTP != "" && subtle.ConstantTimeCompare([]byte(token), []byte(h.Token)) == 1 && subtle.ConstantTimeCompare([]byte(otp), []byte(h.OTP)) == 1
		if !valid {
			h.auditDenied(r)
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "admin authentication required"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (h Handler) auditDenied(r *http.Request) {
	if h.DB == nil {
		return
	}
	_, _ = h.DB.ExecContext(r.Context(), `INSERT INTO admin_audit_log(actor,action,target,outcome) VALUES($1,$2,$3,'denied')`, h.Actor, "admin.auth_denied", r.Method+" "+r.URL.Path)
}

func (h Handler) auditInvalid(r *http.Request, action, target string) {
	if h.DB == nil {
		return
	}
	_, _ = h.DB.ExecContext(r.Context(), `INSERT INTO admin_audit_log(actor,action,target,outcome) VALUES($1,$2,$3,'error')`, h.Actor, action, target)
}

func (h Handler) run(w http.ResponseWriter, r *http.Request, action, target string, work func(*sql.Tx) (any, int, error)) {
	tx, err := h.DB.BeginTx(r.Context(), nil)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": "admin request failed"})
		return
	}
	defer func() { _ = tx.Rollback() }()
	data, status, workErr := work(tx)
	outcome := "success"
	if workErr != nil {
		outcome = "error"
	}
	if _, err := tx.ExecContext(r.Context(), `INSERT INTO admin_audit_log(actor,action,target,outcome) VALUES($1,$2,$3,$4)`, h.Actor, action, target, outcome); err != nil {
		writeJSON(w, 500, map[string]string{"error": "admin audit could not be recorded"})
		return
	}
	if err := tx.Commit(); err != nil {
		writeJSON(w, 500, map[string]string{"error": "admin request failed"})
		return
	}
	if workErr != nil {
		writeJSON(w, status, map[string]string{"error": "admin request failed"})
		return
	}
	writeJSON(w, status, data)
}

func (h Handler) transactions(w http.ResponseWriter, r *http.Request) {
	h.run(w, r, "transactions.list", "transfers", func(tx *sql.Tx) (any, int, error) {
		rows, err := tx.QueryContext(r.Context(), `SELECT t.id,t.from_account_id,t.to_account_id,t.amount_tambala,t.created_at,COALESCE(NULLIF(u.full_name,''),NULLIF(sender.display_name,''),'Unknown sender') FROM transfers t JOIN accounts sender ON sender.id=t.from_account_id LEFT JOIN users u ON u.account_id=sender.id ORDER BY t.created_at DESC LIMIT 200`)
		if err != nil {
			return nil, 500, err
		}
		defer rows.Close()
		out := []map[string]any{}
		for rows.Next() {
			var id, from, to, senderName string
			var amount int64
			var created time.Time
			if err := rows.Scan(&id, &from, &to, &amount, &created, &senderName); err != nil {
				return nil, 500, err
			}
			out = append(out, map[string]any{"id": id, "sender_name": senderName, "from_account_id": from, "to_account_id": to, "amount_tambala": amount, "created_at": created})
		}
		return out, 200, rows.Err()
	})
}
func (h Handler) merchants(w http.ResponseWriter, r *http.Request) {
	h.run(w, r, "merchants.list", "merchants", func(tx *sql.Tx) (any, int, error) {
		rows, err := tx.QueryContext(r.Context(), `SELECT merchant_code,display_name,status,account_id FROM merchants ORDER BY merchant_code LIMIT 500`)
		if err != nil {
			return nil, 500, err
		}
		defer rows.Close()
		out := []map[string]any{}
		for rows.Next() {
			var code, name, status, account string
			if err := rows.Scan(&code, &name, &status, &account); err != nil {
				return nil, 500, err
			}
			out = append(out, map[string]any{"merchant_code": code, "display_name": name, "status": status, "account_id": account})
		}
		return out, 200, rows.Err()
	})
}
func (h Handler) merchantStatus(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Status string `json:"status"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&input) != nil || (input.Status != "active" && input.Status != "suspended") {
		h.auditInvalid(r, "merchants.status", r.PathValue("code"))
		writeJSON(w, 400, map[string]string{"error": "invalid merchant status"})
		return
	}
	code := r.PathValue("code")
	h.run(w, r, "merchants.status", code, func(tx *sql.Tx) (any, int, error) {
		res, err := tx.ExecContext(r.Context(), `UPDATE merchants SET status=$2 WHERE merchant_code=$1`, code, input.Status)
		if err != nil {
			return nil, 500, err
		}
		n, _ := res.RowsAffected()
		if n != 1 {
			return nil, 404, errors.New("merchant not found")
		}
		return map[string]string{"merchant_code": code, "status": input.Status}, 200, nil
	})
}
func (h Handler) balances(w http.ResponseWriter, r *http.Request) {
	h.run(w, r, "balances.list", "accounts", func(tx *sql.Tx) (any, int, error) {
		rows, err := tx.QueryContext(r.Context(), `SELECT a.id,a.account_type,a.display_name,a.status,COALESCE(SUM(CASE WHEN le.entry_type='credit' THEN le.amount_tambala ELSE -le.amount_tambala END),0) FROM accounts a LEFT JOIN ledger_entries le ON le.account_id=a.id GROUP BY a.id ORDER BY a.id LIMIT 500`)
		if err != nil {
			return nil, 500, err
		}
		defer rows.Close()
		out := []map[string]any{}
		for rows.Next() {
			var id, typ, name, status string
			var balance int64
			if err := rows.Scan(&id, &typ, &name, &status, &balance); err != nil {
				return nil, 500, err
			}
			out = append(out, map[string]any{"account_id": id, "account_type": typ, "display_name": name, "status": status, "balance_tambala": balance})
		}
		return out, 200, rows.Err()
	})
}
func (h Handler) ledgerCheck(w http.ResponseWriter, r *http.Request) {
	h.run(w, r, "ledger.check", "ledger", func(tx *sql.Tx) (any, int, error) {
		var debits, credits, invalid int64
		err := tx.QueryRowContext(r.Context(), `SELECT COALESCE(SUM(amount_tambala) FILTER(WHERE entry_type='debit'),0),COALESCE(SUM(amount_tambala) FILTER(WHERE entry_type='credit'),0),(SELECT COUNT(*) FROM (SELECT t.id FROM transfers t LEFT JOIN ledger_entries le ON le.transfer_id=t.id GROUP BY t.id,t.amount_tambala HAVING COUNT(le.id)<>2 OR COALESCE(SUM(le.amount_tambala) FILTER(WHERE le.entry_type='debit'),0)<>t.amount_tambala OR COALESCE(SUM(le.amount_tambala) FILTER(WHERE le.entry_type='credit'),0)<>t.amount_tambala) x) FROM ledger_entries`).Scan(&debits, &credits, &invalid)
		return map[string]any{"debits_tambala": debits, "credits_tambala": credits, "unbalanced_transfers": invalid, "balanced": err == nil && debits == credits && invalid == 0}, 200, err
	})
}
func (h Handler) disputes(w http.ResponseWriter, r *http.Request) {
	h.run(w, r, "disputes.list", "disputes", func(tx *sql.Tx) (any, int, error) {
		rows, err := tx.QueryContext(r.Context(), `SELECT id,transfer_id,opened_by_account_id,reason,status,resolution,created_at FROM disputes ORDER BY created_at DESC LIMIT 200`)
		if err != nil {
			return nil, 500, err
		}
		defer rows.Close()
		out := []map[string]any{}
		for rows.Next() {
			var id, transfer, account, reason, status, resolution string
			var created time.Time
			if err := rows.Scan(&id, &transfer, &account, &reason, &status, &resolution, &created); err != nil {
				return nil, 500, err
			}
			out = append(out, map[string]any{"id": id, "transfer_id": transfer, "opened_by_account_id": account, "reason": reason, "status": status, "resolution": resolution, "created_at": created})
		}
		return out, 200, rows.Err()
	})
}

func (h Handler) auditLog(w http.ResponseWriter, r *http.Request) {
	h.run(w, r, "audit.list", "admin_audit_log", func(tx *sql.Tx) (any, int, error) {
		rows, err := tx.QueryContext(r.Context(), `SELECT id,actor,action,target,outcome,created_at FROM admin_audit_log ORDER BY id DESC LIMIT 500`)
		if err != nil {
			return nil, 500, err
		}
		defer rows.Close()
		out := []map[string]any{}
		for rows.Next() {
			var id int64
			var actor, action, target, outcome string
			var created time.Time
			if err := rows.Scan(&id, &actor, &action, &target, &outcome, &created); err != nil {
				return nil, 500, err
			}
			out = append(out, map[string]any{"id": id, "actor": actor, "action": action, "target": target, "outcome": outcome, "created_at": created})
		}
		return out, 200, rows.Err()
	})
}

func (h Handler) ussdProblems(w http.ResponseWriter, r *http.Request) {
	h.run(w, r, "ussd.problems.list", "ussd_problems", func(tx *sql.Tx) (any, int, error) {
		rows, err := tx.QueryContext(r.Context(), `SELECT p.id,p.account_id,p.category,p.description,p.status,p.created_at FROM ussd_problems p ORDER BY p.created_at DESC LIMIT 200`)
		if err != nil {
			return nil, 500, err
		}
		defer rows.Close()
		out := []map[string]any{}
		for rows.Next() {
			var id, account, category, description, status string
			var created time.Time
			if err := rows.Scan(&id, &account, &category, &description, &status, &created); err != nil {
				return nil, 500, err
			}
			out = append(out, map[string]any{"id": id, "account_id": account, "category": category, "description": description, "status": status, "created_at": created})
		}
		return out, 200, rows.Err()
	})
}
func (h Handler) resolveDispute(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Status     string `json:"status"`
		Resolution string `json:"resolution"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&input) != nil || (input.Status != "resolved" && input.Status != "rejected") || len(input.Resolution) > 1000 {
		h.auditInvalid(r, "disputes.decide", r.PathValue("id"))
		writeJSON(w, 400, map[string]string{"error": "invalid dispute decision"})
		return
	}
	id := r.PathValue("id")
	h.run(w, r, "disputes.decide", id, func(tx *sql.Tx) (any, int, error) {
		res, err := tx.ExecContext(r.Context(), `UPDATE disputes SET status=$2,resolution=$3,updated_at=now() WHERE id=$1 AND status='open'`, id, input.Status, input.Resolution)
		if err != nil {
			return nil, 500, err
		}
		n, _ := res.RowsAffected()
		if n != 1 {
			return nil, 404, errors.New("open dispute not found")
		}
		return map[string]string{"id": id, "status": input.Status}, 200, nil
	})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

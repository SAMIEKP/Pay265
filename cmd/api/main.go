package main

import (
	"context"
	"database/sql"
	"log"
	"net/http"
	"os"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"pay265/internal/ledger"
	"pay265/internal/merchants"
	"pay265/internal/payments"
)

func main() {
	addr := os.Getenv("HTTP_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	var db *sql.DB
	if dsn := os.Getenv("DATABASE_URL"); dsn != "" {
		openedDB, err := sql.Open("pgx", dsn)
		if err != nil {
			log.Fatal("open database: ", err)
		}
		db = openedDB
		defer db.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := db.PingContext(ctx); err != nil {
			log.Fatal("connect to database: ", err)
		}
		if err := ledger.ApplyMigrations(ctx, db); err != nil {
			log.Fatal("apply database migrations: ", err)
		}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("OK\n"))
	})
	mux.Handle("POST /payments", payments.NewHandler(db))
	mux.Handle("POST /merchants", merchants.NewCreateHandler(db))
	mux.Handle("GET /merchants/{code}/qr", merchants.NewQRHandler(db))

	server := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("Pay265 API listening on %s", addr)
	log.Fatal(server.ListenAndServe())
}

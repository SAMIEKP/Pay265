package main

import (
	"context"
	"database/sql"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	adminui "pay265/admin"
	"pay265/internal/adminapi"
	"pay265/internal/authlogin"
	"pay265/internal/cors"
	"pay265/internal/ledger"
	"pay265/internal/merchants"
	"pay265/internal/payments"
	"pay265/internal/pins"
	"pay265/internal/providers"
	"pay265/internal/registration"
	"pay265/internal/ussd"
	ussdpage "pay265/ussd"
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
	providerOptions := providers.Options{}
	if delayMS, err := strconv.Atoi(os.Getenv("MOCK_PROVIDER_DELAY_MS")); err == nil && delayMS > 0 {
		providerOptions.Delay = time.Duration(delayMS) * time.Millisecond
	}
	if timeouts, err := strconv.Atoi(os.Getenv("MOCK_PROVIDER_TIMEOUTS")); err == nil && timeouts > 0 {
		providerOptions.TimeoutAfterCharge = timeouts
	}
	if failures, err := strconv.Atoi(os.Getenv("MOCK_PROVIDER_FAILURES")); err == nil && failures > 0 {
		providerOptions.Failures = failures
	}
	providerSet := map[string]providers.Provider{
		providers.Airtel: providers.NewAirtelMock(providerOptions),
		providers.Mpamba: providers.NewMpambaMock(providerOptions),
		providers.Bank:   providers.NewBankMock(providerOptions),
	}
	pinService := &pins.Service{DB: db}
	mux.Handle("POST /payments", payments.NewHandlerWithProvidersAndPIN(db, providerSet, pinService))
	mux.Handle("POST /merchants", merchants.NewCreateHandler(db))
	mux.Handle("GET /merchants/{code}/qr", merchants.NewQRHandler(db))
	otpDelivery := registration.NewFakeOTPDelivery()
	registrationHandler := registration.NewHandler(registration.Service{
		DB:      db,
		OTP:     otpDelivery,
		Names:   registration.FakeNameLookup{Records: map[string]string{"+265990000003": "Fictional Test User", "+265880000004": "Fictional Review User"}},
		HMACKey: []byte(os.Getenv("OTP_HMAC_KEY")),
	})
	if code := os.Getenv("SIMULATED_OTP_CODE"); code != "" {
		registrationHandler.Service.Generate = func() (string, error) { return code, nil }
	}
	mux.HandleFunc("POST /users", registrationHandler.Register)
	mux.HandleFunc("POST /users/{id}/verify", registrationHandler.Verify)
	loginService := authlogin.Service{DB: db, OTP: otpDelivery, HMACKey: []byte(os.Getenv("OTP_HMAC_KEY"))}
	if code := os.Getenv("SIMULATED_OTP_CODE"); code != "" {
		loginService.Generate = func() (string, error) { return code, nil }
	}
	loginHandler := authlogin.NewHandler(loginService)
	mux.Handle("/auth/", loginHandler)
	mux.Handle("/me/", loginHandler)
	mux.Handle("/qr/", loginHandler)
	mux.Handle("/api/admin/", adminapi.NewHandler(db, os.Getenv("ADMIN_API_TOKEN"), os.Getenv("ADMIN_API_OTP"), os.Getenv("ADMIN_ACTOR_ID")))
	mux.HandleFunc("GET /admin", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/admin/", http.StatusPermanentRedirect)
	})
	mux.Handle("/admin/", http.StripPrefix("/admin/", adminui.Handler()))
	mux.HandleFunc("GET /ussd", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/ussd/", http.StatusPermanentRedirect)
	})
	mux.Handle("/ussd/", http.StripPrefix("/ussd/", ussdpage.StaticHandler()))
	mux.Handle("/api/ussd/", ussd.NewHandler(db))

	server := &http.Server{
		Addr:              addr,
		Handler:           cors.Middleware(cors.AllowedOrigins(os.Getenv("CORS_ALLOWED_ORIGINS")), mux),
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("Pay265 API listening on %s", addr)
	log.Fatal(server.ListenAndServe())
}

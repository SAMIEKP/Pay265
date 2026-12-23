package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"log"
	"os"
	"path/filepath"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"pay265/internal/ledger"
	"pay265/internal/reconciliation"
)

func main() {
	reportPath := flag.String("report", "reports/provider-report.csv", "provider report CSV path")
	generate := flag.Bool("generate", false, "generate a simulated provider report before reconciling")
	flag.Parse()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		log.Fatal("DATABASE_URL is required")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		log.Fatal("open database: ", err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		log.Fatal("connect to database: ", err)
	}
	if err := ledger.ApplyMigrations(ctx, db); err != nil {
		log.Fatal("apply database migrations: ", err)
	}
	if *generate {
		if err := os.MkdirAll(filepath.Dir(*reportPath), 0755); err != nil {
			log.Fatal("create report directory: ", err)
		}
		file, err := os.Create(*reportPath)
		if err != nil {
			log.Fatal("create provider report: ", err)
		}
		err = reconciliation.WriteProviderReport(ctx, db, file)
		closeErr := file.Close()
		if err != nil {
			log.Fatal("generate provider report: ", err)
		}
		if closeErr != nil {
			log.Fatal("close provider report: ", closeErr)
		}
	}
	file, err := os.Open(*reportPath)
	if err != nil {
		log.Fatal("open provider report: ", err)
	}
	defer file.Close()
	result, err := reconciliation.Reconcile(ctx, db, file)
	if err != nil {
		log.Fatal("reconcile provider report: ", err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
		log.Fatal("write reconciliation result: ", err)
	}
	if len(result.Mismatches) > 0 {
		os.Exit(1)
	}
}

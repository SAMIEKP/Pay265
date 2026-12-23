package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"os"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"pay265/internal/ledger"
	"pay265/internal/settlement"
)

func main() {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		log.Fatal("DATABASE_URL is required")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		log.Fatal("open database: ", err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		log.Fatal("connect to database: ", err)
	}
	if err := ledger.ApplyMigrations(ctx, db); err != nil {
		log.Fatal("apply database migrations: ", err)
	}
	result, err := settlement.Run(ctx, db)
	if err != nil {
		log.Fatal("run settlement: ", err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
		log.Fatal("write settlement result: ", err)
	}
}

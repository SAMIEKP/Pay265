package main

import (
	"context"
	"database/sql"
	"flag"
	"log"
	"os"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"pay265/internal/ledger"
	"pay265/internal/seed"
)

func main() {
	reset := flag.Bool("reset", false, "clear all application data before reseeding (local demo use only)")
	flag.Parse()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		log.Fatal("DATABASE_URL must be set")
	}

	db, err := sql.Open("pgx", dsn)
	if err != nil {
		log.Fatal("open database: ", err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		log.Fatal("connect to database: ", err)
	}
	if err := ledger.ApplyMigrations(ctx, db); err != nil {
		log.Fatal("apply database migrations: ", err)
	}
	if err := seed.Seed(ctx, db, *reset); err != nil {
		log.Fatal("seed demo data: ", err)
	}
	log.Println("fictional demo data is ready")
}

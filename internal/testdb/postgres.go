package testdb

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	"pay265/internal/ledger"
)

const (
	image    = "postgres:16-alpine"
	database = "pay265_test"
	username = "pay265_test"
	password = "pay265_test"
)

var (
	testLock sync.Mutex
	start    sync.Once
	db       *sql.DB
	err      error
)

// Database returns a migrated PostgreSQL database shared by tests in this
// process. Tests using it are serialized and the public tables are truncated
// before and after each test; do not call t.Parallel from those tests.
func Database(t *testing.T) *sql.DB {
	t.Helper()
	testcontainers.SkipIfProviderIsNotHealthy(t)

	testLock.Lock()
	t.Cleanup(func() {
		defer testLock.Unlock()
		if db == nil {
			return
		}
		if resetErr := reset(db); resetErr != nil {
			t.Errorf("reset test database: %v", resetErr)
		}
	})

	start.Do(func() {
		db, err = startPostgres()
	})
	if err != nil {
		t.Fatalf("start test PostgreSQL: %v", err)
	}
	if err := reset(db); err != nil {
		t.Fatalf("reset test database: %v", err)
	}
	return db
}

func startPostgres() (*sql.DB, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        image,
			Env:          map[string]string{"POSTGRES_DB": database, "POSTGRES_USER": username, "POSTGRES_PASSWORD": password},
			ExposedPorts: []string{"5432/tcp"},
			WaitingFor: wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(90 * time.Second),
		},
		Started: true,
	})
	if err != nil {
		return nil, fmt.Errorf("start %s container: %w", image, err)
	}

	cleanup := func(db *sql.DB) {
		if db != nil {
			_ = db.Close()
		}
		_ = container.Terminate(context.Background())
	}

	host, err := container.Host(ctx)
	if err != nil {
		cleanup(nil)
		return nil, fmt.Errorf("get PostgreSQL host: %w", err)
	}
	port, err := container.MappedPort(ctx, "5432/tcp")
	if err != nil {
		cleanup(nil)
		return nil, fmt.Errorf("get PostgreSQL port: %w", err)
	}
	dsn := fmt.Sprintf("postgres://%s:%s@%s:%s/%s?sslmode=disable", username, password, host, port.Port(), database)
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		cleanup(nil)
		return nil, fmt.Errorf("open PostgreSQL connection: %w", err)
	}
	if err := db.PingContext(ctx); err != nil {
		cleanup(db)
		return nil, fmt.Errorf("ping PostgreSQL: %w", err)
	}
	if err := ledger.ApplyMigrations(ctx, db); err != nil {
		cleanup(db)
		return nil, fmt.Errorf("apply migrations: %w", err)
	}
	return db, nil
}

func reset(db *sql.DB) error {
	rows, err := db.Query(`SELECT tablename FROM pg_tables WHERE schemaname = 'public' AND tablename <> 'schema_migrations' ORDER BY tablename`)
	if err != nil {
		return fmt.Errorf("list public tables: %w", err)
	}
	var tables []string
	for rows.Next() {
		var table string
		if err := rows.Scan(&table); err != nil {
			_ = rows.Close()
			return fmt.Errorf("read public table name: %w", err)
		}
		tables = append(tables, pgx.Identifier{table}.Sanitize())
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("iterate public tables: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("close public tables: %w", err)
	}
	if len(tables) == 0 {
		return nil
	}
	if _, err := db.Exec(`TRUNCATE TABLE ` + strings.Join(tables, ", ") + ` RESTART IDENTITY CASCADE`); err != nil {
		return fmt.Errorf("truncate public tables: %w", err)
	}
	return nil
}

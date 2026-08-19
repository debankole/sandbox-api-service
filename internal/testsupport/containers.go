// Package testsupport provides shared test infrastructure: real Postgres and
// Redis containers, started once per test binary and reused across tests.
package testsupport

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/redis/go-redis/v9"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	tcredis "github.com/testcontainers/testcontainers-go/modules/redis"

	"github.com/debankole/sbx/db/migrations"
)

var (
	pgOnce sync.Once
	pgPool *pgxpool.Pool
	pgDSN  string
	pgErr  error

	rdOnce   sync.Once
	rdClient *redis.Client
	rdURL    string
	rdErr    error
)

// Postgres returns a pool against a migrated Postgres container. The container
// is started once per test binary; call TruncateAll for per-test isolation.
func Postgres(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pgOnce.Do(func() { pgPool, pgErr = startPostgres() })
	if pgErr != nil {
		t.Fatalf("start postgres: %v", pgErr)
	}
	return pgPool
}

// PostgresDSN returns the shared container's connection string, for tests that
// configure a component from the environment (config.Load) rather than being
// handed a pool directly.
func PostgresDSN(t *testing.T) string {
	t.Helper()
	Postgres(t) // ensures the container is up and pgDSN is set
	return pgDSN
}

func startPostgres() (*pgxpool.Pool, error) {
	ctx := context.Background()
	container, err := tcpostgres.Run(ctx, "postgres:16-alpine",
		tcpostgres.WithDatabase("e2b"),
		tcpostgres.WithUsername("e2b"),
		tcpostgres.WithPassword("e2b"),
		tcpostgres.BasicWaitStrategies(),
	)
	if err != nil {
		return nil, err
	}

	dsn, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		terminate(ctx, container)
		return nil, err
	}
	if err := applyMigrations(dsn); err != nil {
		terminate(ctx, container)
		return nil, err
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		terminate(ctx, container)
		return nil, err
	}
	pgDSN = dsn
	return pool, nil
}

type terminator interface {
	Terminate(ctx context.Context) error
}

func terminate(ctx context.Context, c terminator) {
	if err := c.Terminate(ctx); err != nil {
		log.Printf("testsupport: terminate container after failed startup: %v", err)
	}
}

func applyMigrations(dsn string) error {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return err
	}
	defer db.Close()

	goose.SetBaseFS(migrations.FS)
	goose.SetLogger(goose.NopLogger())
	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}
	return waitForMigrations(db)
}

func waitForMigrations(db *sql.DB) error {
	var lastErr error
	for range 10 {
		if lastErr = goose.Up(db, "."); lastErr == nil {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("apply migrations: %w", lastErr)
}

// Redis returns a client against a Redis container, flushed for the caller.
func Redis(t *testing.T) *redis.Client {
	t.Helper()
	rdOnce.Do(func() { rdClient, rdErr = startRedis() })
	if rdErr != nil {
		t.Fatalf("start redis: %v", rdErr)
	}
	if err := rdClient.FlushAll(context.Background()).Err(); err != nil {
		t.Fatalf("flush redis: %v", err)
	}
	return rdClient
}

// RedisURL returns the shared container's URL, for tests that configure a
// component from the environment rather than being handed a client.
func RedisURL(t *testing.T) string {
	t.Helper()
	Redis(t) // ensures the container is up and rdURL is set
	return rdURL
}

func startRedis() (*redis.Client, error) {
	ctx := context.Background()
	container, err := tcredis.Run(ctx, "redis:7-alpine",
		tcredis.WithLogLevel(tcredis.LogLevelNotice),
	)
	if err != nil {
		return nil, err
	}
	uri, err := container.ConnectionString(ctx)
	if err != nil {
		terminate(ctx, container)
		return nil, err
	}
	opts, err := redis.ParseURL(uri)
	if err != nil {
		terminate(ctx, container)
		return nil, err
	}
	client := redis.NewClient(opts)
	if err := client.Ping(ctx).Err(); err != nil {
		terminate(ctx, container)
		return nil, err
	}
	rdURL = uri
	return client, nil
}

// TruncateAll empties every application table, leaving seeded plans intact.
func TruncateAll(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	_, err := pool.Exec(context.Background(),
		`TRUNCATE project_sandbox_counters, sandboxes, project_members, projects, users CASCADE`)
	if err != nil {
		t.Fatalf("truncate: %v", err)
	}
}

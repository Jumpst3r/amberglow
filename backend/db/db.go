package db

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"github.com/Jumpst3r/amberglow/backend/logging"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database/postgres"
	"github.com/golang-migrate/migrate/v4/source"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	_ "github.com/lib/pq"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

var DB *sql.DB

// Init connects to POSTGRES_URL and migrates, fataling on any failure. It is
// what the cmd binaries call: a process that cannot reach its database has
// nothing useful to do.
func Init() {
	dsn := os.Getenv("POSTGRES_URL")
	if dsn == "" {
		logging.Fatalf("POSTGRES_URL is not set")
	}
	if err := Connect(dsn); err != nil {
		logging.Fatalf("database init failed: %v", err)
	}
	cfg := dbLogConfig.Load()
	logging.Infof("Connected to PostgreSQL (pool max %d; slow-statement threshold %s; per-statement debug logging %t)",
		DB.Stats().MaxOpenConnections, cfg.slow, cfg.logAll)
	for _, w := range WarnRetiredLimitSettings() {
		logging.Warnf("%s", w)
	}
	monitorPool(DB, nil)
}

// Connect opens the pool against dsn and runs migrations, returning an error
// instead of exiting. Tests use it to point the package at a scratch database.
func Connect(dsn string) error {
	var err error
	// Opened through the logging wrapper (dblog.go) so every failed or slow
	// statement is a structured log record, not only an error a caller may
	// or may not pass on.
	DB, err = openPostgres(dsn)
	if err != nil {
		return fmt.Errorf("open postgres: %w", err)
	}
	if err := DB.Ping(); err != nil {
		return fmt.Errorf("ping postgres: %w", err)
	}

	// Several processes may share one small Postgres server with a low
	// max_connections, so each is given its own slice of it through
	// DB_MAX_OPEN_CONNS. Callers past the cap wait for a free connection
	// rather than fail.
	maxOpen := poolSize()
	DB.SetMaxOpenConns(maxOpen)
	// Keep the whole pool open between bursts: a page load fans out into
	// several parallel requests, and each reopened connection pays a fresh
	// TCP + TLS handshake.
	DB.SetMaxIdleConns(min(maxOpen, 10))
	DB.SetConnMaxLifetime(5 * time.Minute)
	DB.SetConnMaxIdleTime(2 * time.Minute)

	if err := runMigrations(); err != nil {
		return fmt.Errorf("run migrations: %w", err)
	}
	return nil
}

// defaultMaxOpenConns is the pool cap when DB_MAX_OPEN_CONNS is unset, as in
// docker compose, where each stack has a Postgres of its own.
const defaultMaxOpenConns = 20

// minMaxOpenConns is the smallest pool that can boot: the migration run holds
// the repair lock's connection and golang-migrate's own while the repair
// checks query on a third. With fewer, Connect would block forever.
const minMaxOpenConns = 3

func poolSize() int {
	v := strings.TrimSpace(os.Getenv("DB_MAX_OPEN_CONNS"))
	if v == "" {
		return defaultMaxOpenConns
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		logging.Infof("DB_MAX_OPEN_CONNS=%q is not a positive integer; using %d", v, defaultMaxOpenConns)
		return defaultMaxOpenConns
	}
	if n < minMaxOpenConns {
		logging.Infof("DB_MAX_OPEN_CONNS=%d is below the %d connections migrations need; using %d", n, minMaxOpenConns, minMaxOpenConns)
		return minMaxOpenConns
	}
	return n
}

// Advisory-lock key for the dirty-flag repair below. Postgres keeps two-key
// advisory locks in a separate space from the single-key ones, and
// golang-migrate takes a single-key lock for the migration run itself, so
// these can never collide.
const (
	migrationRepairLockClass = 4707
	migrationRepairLockKey   = 1
)

func runMigrations() error {
	source, err := iofs.New(migrationsFS, "migrations")
	if err != nil {
		return err
	}

	// The driver runs on a connection checked out for it here rather than
	// through postgres.WithInstance: that one takes a pool connection for the
	// driver's whole life, and its Close would close DB as well. Left unclosed,
	// every process would run one connection short for good; closing this
	// one hands it back to the pool once migrations are done.
	ctx := context.Background()
	conn, err := DB.Conn(ctx)
	if err != nil {
		return fmt.Errorf("connection for migrations: %w", err)
	}
	defer conn.Close()

	driver, err := postgres.WithConnection(ctx, conn, &postgres.Config{})
	if err != nil {
		return err
	}

	m, err := migrate.NewWithInstance("iofs", source, "postgres", driver)
	if err != nil {
		return err
	}

	// Held across the repair and the migration run so two replicas booting
	// together cannot roll the version back underneath each other.
	unlock, err := lockMigrationRepair()
	if err != nil {
		return err
	}
	defer unlock()

	if err := repairDirtyVersion(m, source); err != nil {
		return err
	}

	err = m.Up()
	if errors.Is(err, migrate.ErrNoChange) {
		logging.Ctx(ctx).Infof("Database schema is up to date")
		return nil
	}
	if err != nil {
		return err
	}

	logging.Ctx(ctx).Infof("Database migrations applied successfully")
	return nil
}

// lockMigrationRepair takes a session-scoped advisory lock on a dedicated
// connection and returns the release. It blocks until the lock is free.
func lockMigrationRepair() (func(), error) {
	ctx := context.Background()
	conn, err := DB.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("connection for the migration lock: %w", err)
	}
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1, $2)`,
		migrationRepairLockClass, migrationRepairLockKey); err != nil {
		conn.Close()
		return nil, fmt.Errorf("take the migration lock: %w", err)
	}
	return func() {
		if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_unlock($1, $2)`,
			migrationRepairLockClass, migrationRepairLockKey); err != nil {
			logging.Ctx(ctx).Errorf("releasing the migration lock: %v", err)
		}
		// Closing returns the connection to the pool, which also drops any
		// session locks still held on it.
		conn.Close()
	}, nil
}

// repairDirtyVersion clears the "dirty" marker golang-migrate writes before it
// runs a migration and only removes once that migration succeeds. Without
// this, one failed migration bricks every later boot with "Dirty database
// version N. Fix and force version.", and a managed Postgres may offer no easy
// console to force the version by hand.
//
// Rolling the recorded version back to the migration before N (not N-1: the
// numbers may have gaps) and letting Up() re-run the file is
// safe because every migration here is a single multi-statement file with no
// explicit transaction control and nothing that has to run outside one (a
// concurrently-built index, say): lib/pq sends it over the simple query
// protocol, which Postgres wraps in one implicit transaction, so a migration
// that fails leaves the schema untouched. A migration that cannot run inside
// a transaction would break that guarantee and cannot rely on this.
//
// A migration that is still broken fails again, and the log carries the real
// Postgres error on every boot.
func repairDirtyVersion(m *migrate.Migrate, src source.Driver) error {
	version, dirty, err := m.Version()
	if errors.Is(err, migrate.ErrNilVersion) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the schema version: %w", err)
	}
	if !dirty {
		return nil
	}

	// -1 is golang-migrate's nil version: nothing recorded as applied.
	previous := -1
	if prev, err := src.Prev(version); err == nil {
		previous = int(prev)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("find the migration before %d: %w", version, err)
	}
	logging.Infof("Schema version %d is marked dirty: a previous migration failed part-way and rolled back. "+
		"Resetting the recorded version to %d and re-running it.", version, previous)
	if err := m.Force(previous); err != nil {
		return fmt.Errorf("reset the dirty schema version to %d: %w", previous, err)
	}
	return nil
}

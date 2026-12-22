// Package testdb gives each package's tests a Postgres database of their own,
// so packages can run in parallel and none sees another's rows, or those an
// earlier run left. Only tests import it.
package testdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"hash/fnv"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database/postgres"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/lib/pq"
)

// lockKey serialises the packages of a run while they create databases.
const lockKey = 4708

var own struct {
	once sync.Once
	dsn  string
	err  error
}

// DSN returns the URL of this package's database: a new one, with every
// migration applied, the first time a test asks in a run, and the same one
// after that. The test is skipped when TEST_POSTGRES_URL is unset.
//
// TEST_POSTGRES_URL names a database on the server to use, as a role that may
// create others. That database is left alone; the ones made here are named
// after it and are replaced by the next run.
func DSN(t testing.TB) string {
	t.Helper()
	return dsn(t, true)
}

// EmptyDSN is DSN without the migrations. Package db uses it, so its tests
// run them all through db.Connect, as a server's first start does.
func EmptyDSN(t testing.TB) string {
	t.Helper()
	return dsn(t, false)
}

func dsn(t testing.TB, migrated bool) string {
	t.Helper()
	base := os.Getenv("TEST_POSTGRES_URL")
	if base == "" {
		t.Skip("TEST_POSTGRES_URL not set; skipping database integration test")
	}
	own.once.Do(func() { own.dsn, own.err = create(context.Background(), base, migrated) })
	if own.err != nil {
		t.Fatalf("creating the package's test database: %v", own.err)
	}
	return own.dsn
}

func create(ctx context.Context, base string, migrated bool) (string, error) {
	u, err := url.Parse(base)
	if err != nil || u.Scheme == "" {
		return "", errors.New("TEST_POSTGRES_URL must be a postgres:// URL")
	}
	baseName := strings.TrimPrefix(u.Path, "/")
	dir, err := os.Getwd() // go test runs a package's tests in its directory
	if err != nil {
		return "", err
	}
	name := baseName + "_" + packageName(dir)

	admin, err := sql.Open("postgres", base)
	if err != nil {
		return "", err
	}
	defer admin.Close()
	conn, err := admin.Conn(ctx) // the lock belongs to the session
	if err != nil {
		return "", err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, lockKey); err != nil {
		return "", err
	}
	defer conn.ExecContext(ctx, `SELECT pg_advisory_unlock($1)`, lockKey) //nolint:errcheck

	template := "template1"
	if migrated {
		if template, err = ensureTemplate(ctx, conn, u, baseName, dir); err != nil {
			return "", fmt.Errorf("migrated template: %w", err)
		}
	}
	if err := exec(ctx, conn,
		`DROP DATABASE IF EXISTS `+pq.QuoteIdentifier(name)+` WITH (FORCE)`,
		`CREATE DATABASE `+pq.QuoteIdentifier(name)+` TEMPLATE `+pq.QuoteIdentifier(template),
	); err != nil {
		return "", err
	}
	return withDatabase(u, name), nil
}

// ensureTemplate migrates a database once for each version of the migrations;
// copying it takes a fraction of the time running them does.
func ensureTemplate(ctx context.Context, conn *sql.Conn, u *url.URL, baseName, dir string) (string, error) {
	migrations, err := migrationsFS(dir)
	if err != nil {
		return "", err
	}
	sum, err := checksum(migrations)
	if err != nil {
		return "", err
	}
	template := baseName + "_template_" + sum
	const ready = "migrated"
	var comment sql.NullString
	err = conn.QueryRowContext(ctx, `SELECT shobj_description(oid, 'pg_database') FROM pg_database WHERE datname = $1`, template).Scan(&comment)
	if err == nil && comment.String == ready {
		return template, nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}

	// Templates of other migrations, and one whose migration was interrupted.
	rows, err := conn.QueryContext(ctx, `SELECT datname FROM pg_database WHERE starts_with(datname, $1)`, baseName+"_template_")
	if err != nil {
		return "", err
	}
	var drop []string
	for rows.Next() {
		var old string
		if err := rows.Scan(&old); err != nil {
			rows.Close()
			return "", err
		}
		drop = append(drop, `DROP DATABASE `+pq.QuoteIdentifier(old)+` WITH (FORCE)`)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if err := exec(ctx, conn, append(drop, `CREATE DATABASE `+pq.QuoteIdentifier(template))...); err != nil {
		return "", err
	}

	if err := applyMigrations(withDatabase(u, template), migrations); err != nil {
		return "", err
	}
	return template, exec(ctx, conn, `COMMENT ON DATABASE `+pq.QuoteIdentifier(template)+` IS '`+ready+`'`)
}

func applyMigrations(dsn string, migrations fs.FS) error {
	source, err := iofs.New(migrations, ".")
	if err != nil {
		return err
	}
	conn, err := sql.Open("postgres", dsn)
	if err != nil {
		return err
	}
	driver, err := postgres.WithInstance(conn, &postgres.Config{})
	if err != nil {
		conn.Close()
		return err
	}
	m, err := migrate.NewWithInstance("iofs", source, "postgres", driver)
	if err != nil {
		conn.Close()
		return err
	}
	upErr := m.Up()
	srcErr, dbErr := m.Close() // a template must have no connections
	return errors.Join(upErr, srcErr, dbErr)
}

// migrationsFS finds db/migrations in the module that holds dir.
func migrationsFS(dir string) (fs.FS, error) {
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return os.DirFS(filepath.Join(dir, "db", "migrations")), nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil, errors.New("no go.mod above the test's directory")
		}
		dir = parent
	}
}

func checksum(migrations fs.FS) (string, error) {
	files, err := fs.Glob(migrations, "*.sql")
	if err != nil {
		return "", err
	}
	if len(files) == 0 {
		return "", errors.New("no migrations found in db/migrations")
	}
	h := fnv.New64a()
	for _, f := range files {
		b, err := fs.ReadFile(migrations, f)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s %d\n%s", f, len(b), b)
	}
	return fmt.Sprintf("%016x", h.Sum64()), nil
}

var notNameChar = regexp.MustCompile(`[^a-z0-9]+`)

// packageName is the end of the package's path, as a database name.
func packageName(dir string) string {
	return notNameChar.ReplaceAllString(strings.ToLower(filepath.Base(filepath.Dir(dir))+"_"+filepath.Base(dir)), "_")
}

// withDatabase is u with another database and JIT off. The tables here are
// new, so the planner has no statistics and guesses costs high enough to
// compile queries over a handful of rows, at up to 2 s each.
func withDatabase(u *url.URL, name string) string {
	out := *u
	out.Path = "/" + name
	q := out.Query()
	q.Set("options", strings.TrimSpace(q.Get("options")+" -c jit=off"))
	out.RawQuery = strings.ReplaceAll(q.Encode(), "+", "%20")
	return out.String()
}

func exec(ctx context.Context, conn *sql.Conn, statements ...string) error {
	for _, s := range statements {
		if _, err := conn.ExecContext(ctx, s); err != nil {
			return fmt.Errorf("%s: %w", s, err)
		}
	}
	return nil
}

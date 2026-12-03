package db

// Statement-level logging for every Postgres call the application makes.
//
// The pool is opened through a driver wrapper (loggingConnector) instead of
// sql.Open, so every statement — the hand-written ones in this package, the
// ones other packages issue through DB directly, and golang-migrate's — passes
// through one place that can see its SQL, its duration and its error. That is
// what lets a failed import or a 500 be debugged from the logs alone, without
// connecting to the database to look at error_message columns.
//
// What is logged:
//
//   - event=db.error  every failed statement, connection, begin, commit or
//     rollback, with the SQLSTATE code and its name, the table / column /
//     constraint Postgres blamed, the statement, and both the db function
//     that issued it (source) and the application code that called that
//     function (caller);
//   - event=db.slow   statements slower than DB_SLOW_QUERY_MS (default 500,
//     0 disables);
//   - event=db.query  every statement at DEBUG, only when DB_LOG_QUERIES is
//     set (and LOG_LEVEL=debug), for local tracing;
//   - event=db.pool_wait  callers that had to queue for a pool connection
//     during the last interval (see monitorPool).
//
// What is never logged: bind arguments (only their count) and Postgres'
// DETAIL / WHERE text. Both routinely carry row values — titles, account
// emails, a duplicated key — and logs are readable by more people than the
// rows are (see logsafe). The SQL text itself is application code and is safe.

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"log/slog"
	"os"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/lib/pq"

	"github.com/Jumpst3r/amberglow/backend/logging"
)

// maxLoggedSQL caps the statement text on a record. The longest hand-written
// statements are a few KB; the cap keeps a generated IN-list from producing a
// record the log pipeline truncates or drops.
const maxLoggedSQL = 2000

// defaultSlowQuery is the slow-statement threshold when DB_SLOW_QUERY_MS is
// unset. The pool is small (see Connect), so a statement holding a connection
// for half a second is already one other requests are queueing behind.
const defaultSlowQuery = 500 * time.Millisecond

type queryLogConfig struct {
	slow     time.Duration // 0 disables slow-statement records
	logAll   bool          // every statement at DEBUG
	disabled bool          // set by tests that assert on exact output
}

var dbLogConfig atomic.Pointer[queryLogConfig]

func init() { dbLogConfig.Store(loadQueryLogConfig()) }

func loadQueryLogConfig() *queryLogConfig {
	cfg := &queryLogConfig{slow: defaultSlowQuery}
	if v := strings.TrimSpace(os.Getenv("DB_SLOW_QUERY_MS")); v != "" {
		if ms, err := strconv.Atoi(v); err == nil && ms >= 0 {
			cfg.slow = time.Duration(ms) * time.Millisecond
		}
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("DB_LOG_QUERIES"))) {
	case "1", "true", "yes", "on":
		cfg.logAll = true
	}
	return cfg
}

// openPostgres opens the pool through the logging wrapper.
func openPostgres(dsn string) (*sql.DB, error) {
	c, err := pq.NewConnector(dsn)
	if err != nil {
		return nil, err
	}
	return sql.OpenDB(loggingConnector{inner: c}), nil
}

// ---- driver wrapper ------------------------------------------------------

type loggingConnector struct{ inner driver.Connector }

func (c loggingConnector) Connect(ctx context.Context) (driver.Conn, error) {
	start := time.Now()
	conn, err := c.inner.Connect(ctx)
	if err != nil {
		logStatement(ctx, "connect", "", 0, time.Since(start), err)
		return nil, err
	}
	return &loggingConn{inner: conn}, nil
}

func (c loggingConnector) Driver() driver.Driver { return c.inner.Driver() }

// loggingConn forwards to the pq connection. It implements every optional
// interface pq's conn does, so database/sql behaves exactly as it would
// against pq directly.
type loggingConn struct{ inner driver.Conn }

var (
	_ driver.ExecerContext      = (*loggingConn)(nil)
	_ driver.QueryerContext     = (*loggingConn)(nil)
	_ driver.ConnPrepareContext = (*loggingConn)(nil)
	_ driver.ConnBeginTx        = (*loggingConn)(nil)
	_ driver.Pinger             = (*loggingConn)(nil)
	_ driver.SessionResetter    = (*loggingConn)(nil)
	_ driver.Validator          = (*loggingConn)(nil)
	_ driver.NamedValueChecker  = (*loggingConn)(nil)
)

func (c *loggingConn) Prepare(query string) (driver.Stmt, error) {
	return c.PrepareContext(context.Background(), query)
}

func (c *loggingConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	start := time.Now()
	var (
		st  driver.Stmt
		err error
	)
	if p, ok := c.inner.(driver.ConnPrepareContext); ok {
		st, err = p.PrepareContext(ctx, query)
	} else {
		st, err = c.inner.Prepare(query)
	}
	if err != nil {
		logStatement(ctx, "prepare", query, 0, time.Since(start), err)
		return nil, err
	}
	return &loggingStmt{inner: st, query: query}, nil
}

func (c *loggingConn) Close() error { return c.inner.Close() }

func (c *loggingConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

func (c *loggingConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	start := time.Now()
	var (
		tx  driver.Tx
		err error
	)
	if b, ok := c.inner.(driver.ConnBeginTx); ok {
		tx, err = b.BeginTx(ctx, opts)
	} else {
		tx, err = c.inner.Begin() //nolint:staticcheck // fallback for drivers without BeginTx
	}
	if err != nil {
		logStatement(ctx, "begin", "", 0, time.Since(start), err)
		return nil, err
	}
	return &loggingTx{inner: tx, ctx: ctx}, nil
}

func (c *loggingConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	e, ok := c.inner.(driver.ExecerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	start := time.Now()
	res, err := e.ExecContext(ctx, query, args)
	if !errors.Is(err, driver.ErrSkip) {
		logStatement(ctx, "exec", query, len(args), time.Since(start), err)
	}
	return res, err
}

func (c *loggingConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	q, ok := c.inner.(driver.QueryerContext)
	if !ok {
		return nil, driver.ErrSkip
	}
	start := time.Now()
	rows, err := q.QueryContext(ctx, query, args)
	if !errors.Is(err, driver.ErrSkip) {
		logStatement(ctx, "query", query, len(args), time.Since(start), err)
	}
	if err != nil {
		return nil, err
	}
	return wrapRows(ctx, rows, query), nil
}

func (c *loggingConn) Ping(ctx context.Context) error {
	p, ok := c.inner.(driver.Pinger)
	if !ok {
		return nil
	}
	start := time.Now()
	err := p.Ping(ctx)
	if err != nil {
		logStatement(ctx, "ping", "", 0, time.Since(start), err)
	}
	return err
}

func (c *loggingConn) ResetSession(ctx context.Context) error {
	if r, ok := c.inner.(driver.SessionResetter); ok {
		return r.ResetSession(ctx)
	}
	return nil
}

func (c *loggingConn) IsValid() bool {
	if v, ok := c.inner.(driver.Validator); ok {
		return v.IsValid()
	}
	return true
}

func (c *loggingConn) CheckNamedValue(nv *driver.NamedValue) error {
	if n, ok := c.inner.(driver.NamedValueChecker); ok {
		return n.CheckNamedValue(nv)
	}
	return driver.ErrSkip
}

type loggingStmt struct {
	inner driver.Stmt
	query string
}

var (
	_ driver.StmtExecContext   = (*loggingStmt)(nil)
	_ driver.StmtQueryContext  = (*loggingStmt)(nil)
	_ driver.NamedValueChecker = (*loggingStmt)(nil)
)

func (s *loggingStmt) Close() error  { return s.inner.Close() }
func (s *loggingStmt) NumInput() int { return s.inner.NumInput() }

func (s *loggingStmt) Exec(args []driver.Value) (driver.Result, error) {
	return s.ExecContext(context.Background(), valuesToNamed(args))
}

func (s *loggingStmt) Query(args []driver.Value) (driver.Rows, error) {
	return s.QueryContext(context.Background(), valuesToNamed(args))
}

func (s *loggingStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	start := time.Now()
	var (
		res driver.Result
		err error
	)
	if e, ok := s.inner.(driver.StmtExecContext); ok {
		res, err = e.ExecContext(ctx, args)
	} else {
		res, err = s.inner.Exec(namedToValues(args)) //nolint:staticcheck // fallback
	}
	logStatement(ctx, "exec", s.query, len(args), time.Since(start), err)
	return res, err
}

func (s *loggingStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	start := time.Now()
	var (
		rows driver.Rows
		err  error
	)
	if q, ok := s.inner.(driver.StmtQueryContext); ok {
		rows, err = q.QueryContext(ctx, args)
	} else {
		rows, err = s.inner.Query(namedToValues(args)) //nolint:staticcheck // fallback
	}
	logStatement(ctx, "query", s.query, len(args), time.Since(start), err)
	if err != nil {
		return nil, err
	}
	return wrapRows(ctx, rows, s.query), nil
}

func (s *loggingStmt) CheckNamedValue(nv *driver.NamedValue) error {
	if n, ok := s.inner.(driver.NamedValueChecker); ok {
		return n.CheckNamedValue(nv)
	}
	return driver.ErrSkip
}

func valuesToNamed(args []driver.Value) []driver.NamedValue {
	out := make([]driver.NamedValue, len(args))
	for i, v := range args {
		out[i] = driver.NamedValue{Ordinal: i + 1, Value: v}
	}
	return out
}

func namedToValues(args []driver.NamedValue) []driver.Value {
	out := make([]driver.Value, len(args))
	for i, a := range args {
		out[i] = a.Value
	}
	return out
}

type loggingTx struct {
	inner driver.Tx
	ctx   context.Context
}

func (t *loggingTx) Commit() error {
	start := time.Now()
	err := t.inner.Commit()
	if err != nil {
		logStatement(t.ctx, "commit", "", 0, time.Since(start), err)
	}
	return err
}

func (t *loggingTx) Rollback() error {
	start := time.Now()
	err := t.inner.Rollback()
	if err != nil {
		logStatement(t.ctx, "rollback", "", 0, time.Since(start), err)
	}
	return err
}

// loggingRows reports an error that surfaces while rows are being read — a
// runtime error on a later row, a dropped connection mid-result — which the
// initial Query call never sees. It forwards every optional Rows interface pq
// implements so ColumnTypes keeps working.
type loggingRows struct {
	inner  driver.Rows
	ctx    context.Context
	query  string
	logged bool
}

func wrapRows(ctx context.Context, rows driver.Rows, query string) driver.Rows {
	return &loggingRows{inner: rows, ctx: ctx, query: query}
}

func (r *loggingRows) Columns() []string { return r.inner.Columns() }
func (r *loggingRows) Close() error      { return r.inner.Close() }

func (r *loggingRows) Next(dest []driver.Value) error {
	err := r.inner.Next(dest)
	if err != nil && err != io.EOF && !r.logged {
		r.logged = true
		logStatement(r.ctx, "rows", r.query, 0, 0, err)
	}
	return err
}

func (r *loggingRows) HasNextResultSet() bool {
	if n, ok := r.inner.(driver.RowsNextResultSet); ok {
		return n.HasNextResultSet()
	}
	return false
}

func (r *loggingRows) NextResultSet() error {
	if n, ok := r.inner.(driver.RowsNextResultSet); ok {
		return n.NextResultSet()
	}
	return io.EOF
}

func (r *loggingRows) ColumnTypeScanType(i int) reflect.Type {
	if c, ok := r.inner.(driver.RowsColumnTypeScanType); ok {
		return c.ColumnTypeScanType(i)
	}
	return reflect.TypeFor[any]()
}

func (r *loggingRows) ColumnTypeDatabaseTypeName(i int) string {
	if c, ok := r.inner.(driver.RowsColumnTypeDatabaseTypeName); ok {
		return c.ColumnTypeDatabaseTypeName(i)
	}
	return ""
}

func (r *loggingRows) ColumnTypeLength(i int) (int64, bool) {
	if c, ok := r.inner.(driver.RowsColumnTypeLength); ok {
		return c.ColumnTypeLength(i)
	}
	return 0, false
}

func (r *loggingRows) ColumnTypeNullable(i int) (bool, bool) {
	if c, ok := r.inner.(driver.RowsColumnTypeNullable); ok {
		return c.ColumnTypeNullable(i)
	}
	return false, false
}

func (r *loggingRows) ColumnTypePrecisionScale(i int) (int64, int64, bool) {
	if c, ok := r.inner.(driver.RowsColumnTypePrecisionScale); ok {
		return c.ColumnTypePrecisionScale(i)
	}
	return 0, 0, false
}

// ---- records -------------------------------------------------------------

// logStatement decides whether one driver call is worth a record and emits
// it. The happy path costs one config load and a duration comparison; the
// stack walk and SQL normalisation only happen for records actually written.
func logStatement(ctx context.Context, op, query string, nargs int, dur time.Duration, err error) {
	cfg := dbLogConfig.Load()
	if cfg.disabled {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}

	var (
		lvl   slog.Level
		event string
		msg   string
	)
	switch {
	case err != nil:
		lvl = errorLevel(ctx, err)
		event = "db.error"
		msg = "db: " + op + " failed: " + err.Error()
	case cfg.slow > 0 && dur >= cfg.slow:
		lvl = slog.LevelWarn
		event = "db.slow"
		msg = "db: slow " + op + " (" + dur.Round(time.Millisecond).String() + ")"
	case cfg.logAll:
		lvl = slog.LevelDebug
		event = "db.query"
		msg = "db: " + op
	default:
		return
	}

	logger := slog.Default()
	if !logger.Enabled(ctx, lvl) {
		return
	}

	attrs := make([]slog.Attr, 0, 20)
	attrs = append(attrs,
		slog.String("event", event),
		slog.String("component", "db"),
		slog.String("db_op", op),
	)
	if query != "" {
		norm := normalizeSQL(query)
		attrs = append(attrs,
			slog.String("sql", norm),
			slog.String("sql_verb", sqlVerb(norm)),
			slog.Int("sql_args", nargs),
		)
	}
	if dur > 0 {
		attrs = append(attrs, slog.Int64("duration_ms", dur.Milliseconds()))
	}
	if err != nil {
		attrs = append(attrs, errorAttrs(ctx, err)...)
	}
	source, fn, caller := statementCallers()
	if source != "" {
		attrs = append(attrs, slog.String("source", source))
	}
	if fn != "" {
		attrs = append(attrs, slog.String("db_func", fn))
	}
	if caller != "" && caller != source {
		attrs = append(attrs, slog.String("caller", caller))
	}

	r := slog.NewRecord(time.Now(), lvl, msg, 0)
	r.AddAttrs(attrs...)
	_ = logger.Handler().Handle(ctx, r)
}

// errorLevel grades a failed call. Postgres errors the application expects
// and handles — a unique violation turned into "already exists", a deadlock
// that is retried — are WARN; a cancelled request is DEBUG; everything else,
// from a syntax error to a refused connection, is ERROR.
func errorLevel(ctx context.Context, err error) slog.Level {
	if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
		return slog.LevelDebug
	}
	if errors.Is(err, driver.ErrBadConn) {
		// database/sql retries a bad connection on a fresh one by itself.
		return slog.LevelWarn
	}
	var pqErr *pq.Error
	if errors.As(err, &pqErr) {
		switch {
		case pqErr.Code.Class() == "23": // integrity_constraint_violation
			return slog.LevelWarn
		case pqErr.Code == "40001", pqErr.Code == "40P01": // serialization_failure, deadlock_detected
			return slog.LevelWarn
		case pqErr.Code == "57014" && ctx.Err() != nil: // query_canceled by our own deadline
			return slog.LevelWarn
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return slog.LevelWarn
	}
	return slog.LevelError
}

func errorAttrs(ctx context.Context, err error) []slog.Attr {
	attrs := []slog.Attr{slog.String("error", err.Error())}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
		attrs = append(attrs, slog.Bool("error_cancelled", true))
	}
	var pqErr *pq.Error
	if !errors.As(err, &pqErr) {
		return attrs
	}
	add := func(key, val string) {
		if val != "" {
			attrs = append(attrs, slog.String(key, val))
		}
	}
	add("pg_code", string(pqErr.Code))
	add("pg_code_name", pqErr.Code.Name())
	add("pg_severity", pqErr.Severity)
	add("pg_schema", pqErr.Schema)
	add("pg_table", pqErr.Table)
	add("pg_column", pqErr.Column)
	add("pg_constraint", pqErr.Constraint)
	add("pg_datatype", pqErr.DataTypeName)
	add("pg_hint", pqErr.Hint)
	add("pg_position", pqErr.Position)
	add("pg_routine", pqErr.Routine)
	return attrs
}

// statementCallers walks the stack out of database/sql and this wrapper.
//
//   - source is the first application frame: the line that ran the
//     statement, normally a function in this package ("db/jobs.go:56");
//   - fn is that frame's function ("db.UpdateJobStatus");
//   - caller is the first application frame outside this package
//     ("refimport/worker.go:296"), i.e. which import, handler or job asked.
//
// Together they answer "which query failed, and on whose behalf" for the
// many functions here that take no context to carry a request or job id.
func statementCallers() (source, fn, caller string) {
	var pcs [48]uintptr
	n := runtime.Callers(3, pcs[:])
	frames := runtime.CallersFrames(pcs[:n])
	for {
		f, more := frames.Next()
		name := f.Function
		if strings.HasPrefix(name, "github.com/Jumpst3r/amberglow/backend/") && !isWrapperFrame(name) {
			if source == "" {
				source = shortFile(f.File, f.Line)
				fn = strings.TrimPrefix(name, "github.com/Jumpst3r/amberglow/backend/")
			}
			if !strings.HasPrefix(name, "github.com/Jumpst3r/amberglow/backend/db.") {
				caller = shortFile(f.File, f.Line)
				return
			}
		}
		if !more {
			return
		}
	}
}

func isWrapperFrame(fn string) bool {
	for _, p := range []string{
		"github.com/Jumpst3r/amberglow/backend/db.logStatement",
		"github.com/Jumpst3r/amberglow/backend/db.statementCallers",
		"github.com/Jumpst3r/amberglow/backend/db.(*loggingConn)",
		"github.com/Jumpst3r/amberglow/backend/db.(*loggingStmt)",
		"github.com/Jumpst3r/amberglow/backend/db.(*loggingTx)",
		"github.com/Jumpst3r/amberglow/backend/db.(*loggingRows)",
		"github.com/Jumpst3r/amberglow/backend/db.loggingConnector",
	} {
		if strings.HasPrefix(fn, p) {
			return true
		}
	}
	return false
}

// shortFile keeps "package/file.go:line", matching logging's source field.
func shortFile(file string, line int) string {
	if i := strings.LastIndex(file, "/"); i >= 0 {
		if j := strings.LastIndex(file[:i], "/"); j >= 0 {
			file = file[j+1:]
		}
	}
	return file + ":" + strconv.Itoa(line)
}

// normalizeSQL turns a hand-formatted statement into one log-friendly line:
// "--" comments dropped (once newlines are gone they would swallow the rest
// of the statement), whitespace collapsed, and the result capped. String
// literals are copied verbatim.
func normalizeSQL(q string) string {
	var b strings.Builder
	b.Grow(min(len(q), maxLoggedSQL+16))
	inQuote, space := false, false
	for i := 0; i < len(q); i++ {
		c := q[i]
		if !inQuote && c == '-' && i+1 < len(q) && q[i+1] == '-' {
			for i < len(q) && q[i] != '\n' {
				i++
			}
			space = b.Len() > 0
			continue
		}
		if c == '\'' {
			inQuote = !inQuote
		}
		if !inQuote && (c == ' ' || c == '\t' || c == '\n' || c == '\r') {
			space = b.Len() > 0
			continue
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		b.WriteByte(c)
		if b.Len() >= maxLoggedSQL {
			b.WriteString(" …[truncated]")
			break
		}
	}
	return b.String()
}

// sqlVerb is the statement's leading keyword (SELECT, UPDATE, WITH, …), a
// low-cardinality field to group errors and slow statements by.
func sqlVerb(norm string) string {
	verb, _, _ := strings.Cut(norm, " ")
	verb = strings.TrimLeft(verb, "(")
	return strings.ToUpper(verb)
}

// ---- pool ----------------------------------------------------------------

// poolMonitorInterval is how often monitorPool samples the pool.
const poolMonitorInterval = time.Minute

// monitorPool reports pool pressure. The pool is deliberately small and
// callers past its cap wait rather than fail (see Connect), so exhaustion
// never shows up as an error — only as requests that are mysteriously slow.
// A WARN for every interval in which anyone waited, with how many and for how
// long, is what connects the two. A DEBUG snapshot is written each interval
// for anyone who wants the full picture.
func monitorPool(db *sql.DB, stop <-chan struct{}) {
	logging.GoForever("db.monitorPool", func() {
		t := time.NewTicker(poolMonitorInterval)
		defer t.Stop()
		prev := db.Stats()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
			}
			cur := db.Stats()
			waits := cur.WaitCount - prev.WaitCount
			waited := cur.WaitDuration - prev.WaitDuration
			attrs := []slog.Attr{
				slog.String("component", "db"),
				slog.Int("pool_max_open", cur.MaxOpenConnections),
				slog.Int("pool_open", cur.OpenConnections),
				slog.Int("pool_in_use", cur.InUse),
				slog.Int("pool_idle", cur.Idle),
				slog.Int64("pool_waits", waits),
				slog.Int64("pool_wait_ms", waited.Milliseconds()),
				slog.Int64("pool_closed_max_idle", cur.MaxIdleClosed-prev.MaxIdleClosed),
				slog.Int64("pool_closed_max_lifetime", cur.MaxLifetimeClosed-prev.MaxLifetimeClosed),
			}
			if waits > 0 {
				avg := time.Duration(int64(waited) / waits)
				slog.LogAttrs(context.Background(), slog.LevelWarn,
					"db: "+strconv.FormatInt(waits, 10)+" caller(s) waited for a pool connection (avg "+avg.Round(time.Millisecond).String()+")",
					append(attrs, slog.String("event", "db.pool_wait"))...)
			} else {
				slog.LogAttrs(context.Background(), slog.LevelDebug, "db: pool stats",
					append(attrs, slog.String("event", "db.pool_stats"))...)
			}
			prev = cur
		}
	})
}

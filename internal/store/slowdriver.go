package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	sqlite "modernc.org/sqlite"
)

// SlowQueryThreshold is the duration above which a SQL statement is logged.
// It can be overridden with the MMA_SLOW_SQL_MS environment variable.
var SlowQueryThreshold = 500 * time.Millisecond

func slowQueryThreshold() time.Duration {
	if v := strings.TrimSpace(os.Getenv("MMA_SLOW_SQL_MS")); v != "" {
		if ms, err := strconv.Atoi(v); err == nil && ms > 0 {
			return time.Duration(ms) * time.Millisecond
		}
	}
	return SlowQueryThreshold
}

func logSlowQuery(query string, d time.Duration) {
	if d < slowQueryThreshold() {
		return
	}
	q := strings.Join(strings.Fields(query), " ")
	if len(q) > 400 {
		q = q[:400] + "..."
	}
	log.Printf("[slow sql] %dms: %s", d.Milliseconds(), q)
}

func openSlow(dsn string) (*sql.DB, error) {
	c := &slowConnector{base: &sqlite.Driver{}, dsn: dsn}
	return sql.OpenDB(c), nil
}

type slowConnector struct {
	base driver.Driver
	dsn  string
}

func (c *slowConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.base.Open(c.dsn)
	if err != nil {
		return nil, err
	}
	return &slowConn{conn: conn}, nil
}

func (c *slowConnector) Driver() driver.Driver { return c.base }

type slowConn struct {
	conn driver.Conn
}

func (c *slowConn) Prepare(query string) (driver.Stmt, error) {
	st, err := c.conn.Prepare(query)
	if err != nil {
		return nil, err
	}
	return &slowStmt{stmt: st, query: query}, nil
}

func (c *slowConn) Close() error { return c.conn.Close() }

func (c *slowConn) Begin() (driver.Tx, error) { return c.conn.Begin() }

func (c *slowConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	var (
		st  driver.Stmt
		err error
	)
	if pc, ok := c.conn.(driver.ConnPrepareContext); ok {
		st, err = pc.PrepareContext(ctx, query)
	} else {
		st, err = c.conn.Prepare(query)
	}
	if err != nil {
		return nil, err
	}
	return &slowStmt{stmt: st, query: query}, nil
}

func (c *slowConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if bt, ok := c.conn.(driver.ConnBeginTx); ok {
		return bt.BeginTx(ctx, opts)
	}
	return c.conn.Begin()
}

func (c *slowConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	start := time.Now()
	var (
		res driver.Result
		err error
	)
	if ec, ok := c.conn.(driver.ExecerContext); ok {
		res, err = ec.ExecContext(ctx, query, args)
	} else {
		res, err = execFallback(ctx, c.conn, query, args)
	}
	logSlowQuery(query, time.Since(start))
	return res, err
}

func (c *slowConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	start := time.Now()
	var (
		rows driver.Rows
		err  error
	)
	if qc, ok := c.conn.(driver.QueryerContext); ok {
		rows, err = qc.QueryContext(ctx, query, args)
	} else {
		rows, err = queryFallback(ctx, c.conn, query, args)
	}
	logSlowQuery(query, time.Since(start))
	return rows, err
}

func (c *slowConn) Ping(ctx context.Context) error {
	if p, ok := c.conn.(driver.Pinger); ok {
		return p.Ping(ctx)
	}
	return nil
}

func (c *slowConn) ResetSession(ctx context.Context) error {
	if rs, ok := c.conn.(driver.SessionResetter); ok {
		return rs.ResetSession(ctx)
	}
	return nil
}

func (c *slowConn) IsValid() bool {
	if v, ok := c.conn.(driver.Validator); ok {
		return v.IsValid()
	}
	return true
}

func (c *slowConn) CheckNamedValue(nv *driver.NamedValue) error {
	if nc, ok := c.conn.(driver.NamedValueChecker); ok {
		return nc.CheckNamedValue(nv)
	}
	return driver.ErrSkip
}

type slowStmt struct {
	stmt  driver.Stmt
	query string
}

func (s *slowStmt) Close() error  { return s.stmt.Close() }
func (s *slowStmt) NumInput() int { return s.stmt.NumInput() }

func (s *slowStmt) Exec(args []driver.Value) (driver.Result, error) {
	start := time.Now()
	res, err := s.stmt.Exec(args)
	logSlowQuery(s.query, time.Since(start))
	return res, err
}

func (s *slowStmt) Query(args []driver.Value) (driver.Rows, error) {
	start := time.Now()
	rows, err := s.stmt.Query(args)
	logSlowQuery(s.query, time.Since(start))
	return rows, err
}

func (s *slowStmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	start := time.Now()
	var (
		res driver.Result
		err error
	)
	if ec, ok := s.stmt.(driver.StmtExecContext); ok {
		res, err = ec.ExecContext(ctx, args)
	} else {
		res, err = s.stmt.Exec(namedToValues(args))
	}
	logSlowQuery(s.query, time.Since(start))
	return res, err
}

func (s *slowStmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	start := time.Now()
	var (
		rows driver.Rows
		err  error
	)
	if qc, ok := s.stmt.(driver.StmtQueryContext); ok {
		rows, err = qc.QueryContext(ctx, args)
	} else {
		rows, err = s.stmt.Query(namedToValues(args))
	}
	logSlowQuery(s.query, time.Since(start))
	return rows, err
}

func (s *slowStmt) CheckNamedValue(nv *driver.NamedValue) error {
	if nc, ok := s.stmt.(driver.NamedValueChecker); ok {
		return nc.CheckNamedValue(nv)
	}
	return driver.ErrSkip
}

func namedToValues(args []driver.NamedValue) []driver.Value {
	out := make([]driver.Value, len(args))
	for i := range args {
		out[i] = args[i].Value
	}
	return out
}

func execFallback(ctx context.Context, conn driver.Conn, query string, args []driver.NamedValue) (driver.Result, error) {
	st, err := prepareOn(ctx, conn, query)
	if err != nil {
		return nil, err
	}
	defer st.Close()
	if ec, ok := st.(driver.StmtExecContext); ok {
		return ec.ExecContext(ctx, args)
	}
	return st.Exec(namedToValues(args))
}

func queryFallback(ctx context.Context, conn driver.Conn, query string, args []driver.NamedValue) (driver.Rows, error) {
	st, err := prepareOn(ctx, conn, query)
	if err != nil {
		return nil, err
	}
	if qc, ok := st.(driver.StmtQueryContext); ok {
		return qc.QueryContext(ctx, args)
	}
	return st.Query(namedToValues(args))
}

func prepareOn(ctx context.Context, conn driver.Conn, query string) (driver.Stmt, error) {
	if pc, ok := conn.(driver.ConnPrepareContext); ok {
		return pc.PrepareContext(ctx, query)
	}
	return conn.Prepare(query)
}

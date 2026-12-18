// Package db is the data layer entry point: the pgx pool and the transactions of the use cases.
//
// Application code never holds a pgx.Tx or a pgx.Conn. A service opens a unit of work with WithTenant,
// WithEnvironment, WithoutTenant (or the autocommit handle Pool.Unscoped) and receives an opaque handle with no query
// methods. Only repo files and sqlc output turn a handle into something that runs SQL, through Q (static SQL) or
// Collect (SQL built by go-jet). See README.md in this directory.
package db

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Config configures Open.
type Config struct {
	// URL is the Postgres URL of the application role. pgx and pgxpool read their parameters from it
	// (pool_max_conns, default_query_exec_mode, sslmode, ...).
	URL string
	// MaxConns overrides pool_max_conns of the URL when it is above zero.
	MaxConns int32
	// ExecMode overrides default_query_exec_mode of the URL when it is not zero. With neither set the mode is
	// pgx.QueryExecModeCacheDescribe: it is correct behind a transaction-mode pooler whatever its
	// max_prepared_statements. The pgx default (CacheStatement) breaks when the pooler has max_prepared_statements = 0,
	// and needs PgBouncer 1.21+ with max_prepared_statements > 0 (200 is a good value) to work.
	ExecMode pgx.QueryExecMode
}

// Pool is the connection pool. It has no query methods: the ways in are WithTenant, WithEnvironment, WithoutTenant
// and Unscoped.
type Pool struct {
	p *pgxpool.Pool
}

// Open creates the pool. It does not connect until the first use. The caller owns Close.
func Open(ctx context.Context, c Config) (*Pool, error) {
	cfg, err := pgxpool.ParseConfig(c.URL)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	if c.MaxConns > 0 {
		cfg.MaxConns = c.MaxConns
	}
	switch {
	case c.ExecMode != 0:
		cfg.ConnConfig.DefaultQueryExecMode = c.ExecMode
	case !urlSetsExecMode(c.URL):
		cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeCacheDescribe
	}
	p, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open database pool: %w", err)
	}
	return &Pool{p: p}, nil
}

// urlSetsExecMode reports whether the connection string names default_query_exec_mode itself.
func urlSetsExecMode(dsn string) bool {
	const param = "default_query_exec_mode"
	if u, err := url.Parse(dsn); err == nil && u.Scheme != "" {
		return u.Query().Has(param)
	}
	return strings.Contains(dsn, param+"=")
}

// Close releases every connection.
func (p *Pool) Close() { p.p.Close() }

// Ping checks that one connection works.
func (p *Pool) Ping(ctx context.Context) error {
	if err := p.p.Ping(ctx); err != nil {
		return fmt.Errorf("ping database: %w", err)
	}
	return nil
}

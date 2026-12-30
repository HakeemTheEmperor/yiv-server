// Package store is the data-access layer: pgx-backed, hand-written SQL, no ORM
// (decisions/0009). Methods take a DBTX querier — satisfied by both the pool
// and a transaction — and return domain models. The transaction boundary lives
// in the service layer, which drives WithTx; the store never decides when to
// start one.
//
// IDs are Go strings: selects cast uuid columns with ::text and id params cast
// back with $n::uuid, so no UUID-scanning dependency is needed.
package store

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrNoRows is returned when a lookup finds nothing. It aliases pgx's sentinel
// so callers (services) can test for it without importing pgx.
var ErrNoRows = pgx.ErrNoRows

// DBTX is the minimal querier the store methods need. Both *pgxpool.Pool and
// pgx.Tx satisfy it, so the same method works inside or outside a transaction.
type DBTX interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// PostgresStore owns the connection pool and runs all SQL.
type PostgresStore struct {
	pool *pgxpool.Pool
}

// New wraps a pool in a store.
func New(pool *pgxpool.Pool) *PostgresStore {
	return &PostgresStore{pool: pool}
}

// DB returns the pool as a DBTX, for reads and single writes that need no
// transaction. Services pass it to store methods directly.
func (s *PostgresStore) DB() DBTX { return s.pool }

// WithTx runs fn inside a transaction, committing if it returns nil and rolling
// back otherwise (and on panic). This is the only place a transaction begins.
func (s *PostgresStore) WithTx(ctx context.Context, fn func(DBTX) error) (err error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback(ctx)
			panic(p)
		}
		if err != nil {
			_ = tx.Rollback(ctx)
			return
		}
		err = tx.Commit(ctx)
	}()

	err = fn(tx)
	return err
}

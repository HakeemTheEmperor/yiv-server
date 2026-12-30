// Package store is the data-access layer: pgx-backed, hand-written SQL, no ORM.
// Methods accept a DBTX querier and return models; it owns the pool and a
// WithTx helper for transactions (decisions/0009). Implemented in step p-101.
package store

package db

import (
	"context"
	"database/sql"
)

type txKey struct{}

// InTx runs fn in one transaction: every query made with the context it is given belongs to it. It is kept
// only when fn returns nil. fn must use that context for all its queries; one made with another context
// would wait for this transaction to end.
func (d *DB) InTx(ctx context.Context, fn func(ctx context.Context) error) error {
	if ctx.Value(txKey{}) != nil { // already in one
		return fn(ctx)
	}
	tx, err := d.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() // after Commit this does nothing
	if err := fn(context.WithValue(ctx, txKey{}, tx)); err != nil {
		return err
	}
	return tx.Commit()
}

func (d *DB) ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error) {
	if tx, ok := ctx.Value(txKey{}).(*sql.Tx); ok {
		return tx.ExecContext(ctx, q, args...)
	}
	return d.DB.ExecContext(ctx, q, args...)
}

func (d *DB) QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	if tx, ok := ctx.Value(txKey{}).(*sql.Tx); ok {
		return tx.QueryContext(ctx, q, args...)
	}
	return d.DB.QueryContext(ctx, q, args...)
}

func (d *DB) QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row {
	if tx, ok := ctx.Value(txKey{}).(*sql.Tx); ok {
		return tx.QueryRowContext(ctx, q, args...)
	}
	return d.DB.QueryRowContext(ctx, q, args...)
}

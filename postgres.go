package id

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Each sequence is a native PostgreSQL SEQUENCE named pgPrefix+name with
// INCREMENT BY step: one nextval reserves [v, v+increment-1]. Sequences are
// created on first use (needs CREATE on the schema). The range size is taken
// from the database, so instances registered with different steps never
// overlap. The pool must point to a writable primary.
const pgPrefix = "ids_"

const pgReserveSQL = `SELECT nextval(to_regclass($1)), seqincrement
FROM pg_sequence WHERE seqrelid = to_regclass($1)`

// NewPostgres returns a Provider storing sequences in PostgreSQL. node (0-1023)
// must be unique per running instance: it is used by the snowflake fallback
// when PostgreSQL fails. The pool is not closed by the Provider.
func NewPostgres(node int, pool *pgxpool.Pool) *Provider {
	return &Provider{fallback: newSnowflake(node), reserve: func(ctx context.Context, name string, step int64) (int64, int64, error) {
		seq := pgPrefix + name

		var from, inc int64
		err := pool.QueryRow(ctx, pgReserveSQL, seq).Scan(&from, &inc)
		if errors.Is(err, pgx.ErrNoRows) {
			// MAXVALUE keeps from+step-1 below sfFlag (snowflake IDs).
			create := fmt.Sprintf("CREATE SEQUENCE IF NOT EXISTS %s INCREMENT BY %d MINVALUE 1 MAXVALUE %d",
				seq, step, sfFlag-step)
			// A concurrent CREATE may fail on a race; the sequence exists then.
			_, cerr := pool.Exec(ctx, create)
			if err = pool.QueryRow(ctx, pgReserveSQL, seq).Scan(&from, &inc); err != nil && cerr != nil {
				err = cerr
			}
		}
		if err != nil {
			return 0, 0, err
		}
		if inc <= 0 || from < 1 || from > sfFlag-inc {
			return 0, 0, fmt.Errorf("id: invalid range from %s: %d+%d", seq, from, inc)
		}
		return from, from + inc - 1, nil
	}}
}

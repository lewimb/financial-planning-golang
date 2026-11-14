package postgres

import (
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
)

// isUniqueViolation reports whether err is Postgres refusing a duplicate
// (SQLSTATE 23505). Repositories turn it into domain.ErrConflict, so a
// duplicate is a 409 even when it slips past a prior existence check.
func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

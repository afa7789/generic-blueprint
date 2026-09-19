package database

import (
	kitdatabase "github.com/afa/blueprint/kit/database"
	"github.com/jackc/pgx/v5/pgxpool"
)

// NewPool builds a Postgres pool from dsn. The implementation is the database
// kit primitive (github.com/afa/blueprint/kit/database); this wrapper keeps the
// shell's existing callers compiling against the unchanged API.
//
// ponytail: pass-through shim; delete it and this file once cmd/ and
// internal/ import the kit directly.
func NewPool(dsn string) (*pgxpool.Pool, error) {
	return kitdatabase.NewPool(dsn)
}

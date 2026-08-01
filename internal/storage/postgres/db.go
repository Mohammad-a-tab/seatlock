package postgres

import (
	"database/sql"
	"fmt"
	"time"

	// pgx registers itself as a database/sql driver named "pgx" via its
	// stdlib compatibility package. Requires:
	//   go get github.com/jackc/pgx/v5/stdlib
	// (not fetchable in the sandbox this project was scaffolded in --
	// run `go mod tidy` after unzipping, on a machine with network access.)
	_ "github.com/jackc/pgx/v5/stdlib"
)

// Connect opens and verifies a connection pool to Postgres at
// databaseURL (e.g. "postgres://user:pass@localhost:5432/seatlock").
func Connect(databaseURL string) (*sql.DB, error) {
	db, err := sql.Open("pgx", databaseURL)
	if err != nil {
		return nil, fmt.Errorf("opening database: %w", err)
	}

	db.SetMaxOpenConns(20)
	db.SetMaxIdleConns(10)
	db.SetConnMaxLifetime(30 * time.Minute)

	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("pinging database: %w", err)
	}
	return db, nil
}

module github.com/yourusername/seatlock

go 1.22

// Only dependency in the whole project, needed for internal/storage/postgres
// (phase 6). Everything else (HTTP routing, logging, metrics) is stdlib.
//
// This module could not be fetched or verified in the sandbox this
// project was built in (no network access), so go.sum is not included.
// Run `go mod tidy` after unzipping on a machine with network access to
// resolve and verify it.
require github.com/jackc/pgx/v5 v5.6.0

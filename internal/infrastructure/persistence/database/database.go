// Package database holds the deadlines of the database calls and the pool type the
// repositories take.
package database

import (
	"context"
	"database/sql"
	"time"
)

// DB represents a wrapper around the standard SQL database connection.
type DB struct {
	*sql.DB
}

// Variables only so that tests can shorten them.
var (
	// QueryTimeout bounds one repository method: the wait for a pooled connection and
	// every statement it sends. Turso ends a transaction that blocks another writer after
	// 5 s, so a method can wait out another writer and still finish.
	QueryTimeout = 15 * time.Second

	// StartupTimeout bounds long work nobody waits on: a tenant's boot steps, an
	// analytics warm and the search rebuild.
	StartupTimeout = 5 * time.Minute
)

// QueryContext returns the context of one repository method. It does not end with the
// request, so work a request leaves behind still finishes.
func QueryContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), QueryTimeout)
}

// StartupContext returns the context of long background work.
func StartupContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), StartupTimeout)
}

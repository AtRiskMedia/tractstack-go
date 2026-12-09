package tenant

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
)

// ErrTursoURL is returned for a database URL that is not a Turso database's own address.
// It never carries the URL.
var ErrTursoURL = errors.New("The database URL must look like libsql://<name>.turso.io")

// ErrTursoURLMissing is returned when a database token is given without a URL.
var ErrTursoURLMissing = errors.New("A database token was given without a database URL")

var tursoHostPattern = regexp.MustCompile(`^([a-z0-9-]+\.)+turso\.io$`)

// ValidateTursoURL accepts only the address of a Turso database: scheme libsql or https,
// a host ending in .turso.io with no port and no user info, no path but "/", and no query
// or fragment. The token is never part of the URL. A file: URL or another host is
// refused, so a request can never open a local file or reach an internal host.
func ValidateTursoURL(raw string) error {
	if raw == "" || strings.ContainsAny(raw, "?#") {
		return ErrTursoURL
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ErrTursoURL
	}
	if u.Scheme != "libsql" && u.Scheme != "https" {
		return ErrTursoURL
	}
	if u.Opaque != "" || u.User != nil || strings.Contains(u.Host, ":") {
		return ErrTursoURL
	}
	if u.Path != "" && u.Path != "/" {
		return ErrTursoURL
	}
	if !tursoHostPattern.MatchString(strings.ToLower(u.Host)) {
		return ErrTursoURL
	}
	return nil
}

// ValidateProvisionDatabase checks the database settings of a new tenant. Without a
// token Turso stays off and the URL is never opened, which is the SaaS sandbox shape
// (file:local.db); with a token the URL must be a Turso database's address.
func ValidateProvisionDatabase(databaseURL, token string) error {
	if token == "" {
		return nil
	}
	if databaseURL == "" {
		return ErrTursoURLMissing
	}
	return ValidateTursoURL(databaseURL)
}

package database

// SQLiteDSN is the data source name every local SQLite database is opened with: foreign
// keys on, write-ahead logging, a 5 s busy timeout and transactions that take the write
// lock at BEGIN. WAL without immediate transactions makes concurrent read-then-write
// transactions fail, so the two always go together.
func SQLiteDSN(path string) string {
	return path + "?_fk=1&_journal_mode=WAL&_busy_timeout=5000&_txlock=immediate"
}

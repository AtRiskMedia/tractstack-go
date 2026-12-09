package tursoretry

import (
	"database/sql"
	"testing"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/tursoretry/tursotest"
)

// A transaction takes the write lock when it begins. Options it cannot keep are refused.
func TestTransactionBeginsWithTheWriteLock(t *testing.T) {
	srv := tursotest.New(t)
	db := openDB(t, srv.URL)
	for _, opts := range []*sql.TxOptions{{ReadOnly: true}, {Isolation: sql.LevelSerializable}} {
		if _, err := db.BeginTx(t.Context(), opts); err == nil {
			t.Errorf("a transaction with %+v began", *opts)
		}
	}
	wantSeen(t, srv)
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	wantSeen(t, srv, "BEGIN IMMEDIATE", "COMMIT")
}

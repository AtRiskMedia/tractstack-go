//go:build fts5

package services

import "testing"

// The full schema creates booking_holds with the columns the repository uses.
func TestBookingHoldsTableCreated(t *testing.T) {
	site := newOutboxTestSite(t)
	rows, err := site.tenantCtx.Database.Conn.Query(`SELECT name FROM pragma_table_info('booking_holds')`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	got := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		got[name] = true
	}
	for _, want := range []string{"booking_id", "secret_hash", "created_at"} {
		if !got[want] {
			t.Errorf("booking_holds lacks %s: %v", want, got)
		}
	}
}

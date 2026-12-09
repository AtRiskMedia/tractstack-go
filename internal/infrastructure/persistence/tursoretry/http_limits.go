package tursoretry

import (
	"net/http"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/database"
)

// All queries of a Turso database share one HTTP/2 connection, and a query's deadline
// ends the query, not the connection. A connection that goes silent is tested after
// silentAfter and dropped when the test is not answered within pingTimeout, so a dead one
// is replaced within about one query deadline.
const (
	silentAfter = 10 * time.Second
	pingTimeout = 5 * time.Second
)

// LimitHTTP sets the time limits no context can set, because the libsql driver takes no
// HTTP client and sends through http.DefaultClient. The overall limit ends the requests it
// sends without a context (closing a stream); it is as long as the longest database
// deadline, so that it never cuts schema work. Call it before the first database is
// opened. Only the libsql driver uses http.DefaultClient; the program's other clients have
// their own limits, and get the connection test through the transport they share.
func LimitHTTP() {
	http.DefaultClient.Timeout = database.StartupTimeout
	limitTransport(http.DefaultTransport.(*http.Transport), silentAfter, pingTimeout)
}

func limitTransport(transport *http.Transport, silentAfter, pingTimeout time.Duration) {
	transport.HTTP2 = &http.HTTP2Config{SendPingTimeout: silentAfter, PingTimeout: pingTimeout}
}

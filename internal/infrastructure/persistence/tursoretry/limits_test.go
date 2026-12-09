package tursoretry

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/persistence/tursoretry/tursotest"
)

// A COMMIT that is not answered ends with the context the transaction began with, not
// with the HTTP client.
func TestCommitEndsWithTheTransactionsContext(t *testing.T) {
	srv := tursotest.New(t)
	db := openDB(t, srv.URL)
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	srv.Stall("COMMIT")
	start := time.Now()
	if err := tx.Commit(); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("commit = %v, want the deadline", err)
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("the commit took %v", took)
	}
}

// A ROLLBACK that is not answered has its own limit: the transaction's context may have
// ended already, or have long to go.
func TestRollbackIsBounded(t *testing.T) {
	old := rollbackTimeout
	rollbackTimeout = 200 * time.Millisecond
	t.Cleanup(func() { rollbackTimeout = old })

	srv := tursotest.New(t)
	tx, err := openDB(t, srv.URL).BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	srv.Stall("ROLLBACK")
	start := time.Now()
	if err := tx.Rollback(); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("rollback = %v, want the deadline", err)
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("the rollback took %v", took)
	}
}

// When a deadline ends inside a transaction, the rollback still reaches the server.
func TestDeadlineInsideATransactionRollsBack(t *testing.T) {
	srv := tursotest.New(t)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	tx, err := openDB(t, srv.URL).BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	srv.Stall("UPDATE")
	if _, err := tx.ExecContext(ctx, "UPDATE t SET a = 1"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("update = %v, want the deadline", err)
	}
	_ = tx.Rollback()
	for end := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		seen := srv.Seen()
		if seen[len(seen)-1] == "ROLLBACK" {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("seen %v, want a rollback last", seen)
		}
	}
}

// Turso's connection is one HTTP/2 connection for all queries. When it dies without a
// word, queries fail until it is tested and replaced, not until TCP gives up.
func TestDeadConnectionIsReplaced(t *testing.T) {
	var proto atomic.Value
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		proto.Store(r.Proto)
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	line := newLine(t, srv.Listener.Addr().String())
	// Closed first, so that no connection outlives the line.
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })

	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	limitTransport(transport, 200*time.Millisecond, 200*time.Millisecond)
	t.Cleanup(transport.CloseIdleConnections)
	client := &http.Client{Transport: transport}
	query := func() error {
		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		defer cancel()
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+line.listener.Addr().String(), nil)
		if err != nil {
			return err
		}
		response, err := client.Do(request)
		if err != nil {
			return err
		}
		return response.Body.Close()
	}

	if err := query(); err != nil || proto.Load() != "HTTP/2.0" {
		t.Fatalf("first query = %v over %v", err, proto.Load())
	}
	line.kill()
	for end := time.Now().Add(5 * time.Second); query() != nil; {
		if time.Now().After(end) {
			t.Fatal("queries still fail 5 s after the connection died")
		}
	}
}

// line forwards TCP connections. kill silences the ones open now: they stay open and
// nothing passes. Later ones work.
type line struct {
	listener net.Listener
	mu       sync.Mutex
	dead     []*atomic.Bool
}

func newLine(t *testing.T, to string) *line {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	l := &line{listener: listener}
	go func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			server, err := net.Dial("tcp", to)
			if err != nil {
				_ = client.Close()
				continue
			}
			dead := &atomic.Bool{}
			l.mu.Lock()
			l.dead = append(l.dead, dead)
			l.mu.Unlock()
			go forward(server, client, dead)
			go forward(client, server, dead)
		}
	}()
	return l
}

func (l *line) kill() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, dead := range l.dead {
		dead.Store(true)
	}
}

func forward(to, from net.Conn, dead *atomic.Bool) {
	buffer := make([]byte, 32<<10)
	for {
		n, err := from.Read(buffer)
		if dead.Load() {
			if err != nil {
				return
			}
			continue
		}
		if err != nil {
			_ = to.Close()
			return
		}
		_, _ = to.Write(buffer[:n])
	}
}

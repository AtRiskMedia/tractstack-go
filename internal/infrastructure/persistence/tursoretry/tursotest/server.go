// Package tursotest is a stand-in for Turso's HTTP endpoint, for tests of code that
// opens a Turso connection.
package tursotest

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// Server answers every statement with one row holding the integer 1, or, when made with
// NewOver, runs it on a SQLite database. It can drop requests without answering, can
// answer with an error status, and can stall.
type Server struct {
	URL string

	mu         sync.Mutex
	seen       []string
	dropNext   int
	status     int
	stall      string
	stallAfter string
	latency    time.Duration
	hold       *hold
	sqlite     *sqlite
}

// New starts a server that is closed when the test ends.
func New(t *testing.T) *Server {
	t.Helper()
	s := &Server{}
	srv := httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(func() {
		srv.CloseClientConnections() // a stalled request ends with its connection
		srv.Close()
	})
	s.URL = srv.URL
	return s
}

// NewOver starts a server that runs every statement on db, one connection per stream, as
// Turso does.
func NewOver(t *testing.T, db *sql.DB) *Server {
	t.Helper()
	s := New(t)
	s.sqlite = &sqlite{db: db, streams: map[string]*sql.Conn{}}
	return s
}

// Stall makes the server never answer, and not run, a request whose SQL contains match;
// "*" matches every request. An empty match ends it for later requests.
func (s *Server) Stall(match string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stall = match
}

// StallAfter makes the server run a request whose SQL contains match and never answer it.
func (s *Server) StallAfter(match string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stallAfter = match
}

type hold struct {
	match     string
	ran, free chan struct{}
}

// Hold runs the next request whose SQL contains match and keeps its answer back. ran is
// closed once the request has run; release lets the answer go.
func (s *Server) Hold(match string) (ran <-chan struct{}, release func()) {
	h := &hold{match: match, ran: make(chan struct{}), free: make(chan struct{})}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hold = h
	return h.ran, func() { close(h.free) }
}

// Latency delays every later answer.
func (s *Server) Latency(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.latency = d
}

// Forget empties the list Seen returns.
func (s *Server) Forget() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seen = nil
}

// Drop makes the server close the connection, without answering, on each of the next
// n statements. It also forgets the statements seen so far.
func (s *Server) Drop(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seen = nil
	s.dropNext = n
	s.status = 0
}

// DropMore adds n dropped statements without forgetting the ones seen.
func (s *Server) DropMore(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dropNext += n
}

// Fail makes the server answer every statement with the given HTTP status. It also
// forgets the statements seen so far.
func (s *Server) Fail(status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seen = nil
	s.dropNext = 0
	s.status = status
}

// Seen returns the SQL of every request received, dropped and stalled ones included. A
// request of several statements is one entry, its statements joined with ";\n".
func (s *Server) Seen() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string{}, s.seen...)
}

func matches(match, statement string) bool {
	return match == "*" || match != "" && strings.Contains(statement, match)
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var req pipeline
	if err := json.Unmarshal(body, &req); err != nil || len(req.Requests) == 0 {
		http.Error(w, "bad pipeline request", http.StatusBadRequest)
		return
	}

	// A stream close carries no statement; it is answered and never counted.
	if req.Requests[0].Type == "close" {
		if s.sqlite != nil {
			s.sqlite.close(req.Baton)
		}
		fmt.Fprint(w, `{"baton":null,"base_url":null,"results":[{"type":"ok","response":{"type":"close"}}]}`)
		return
	}

	statement := req.Requests[0].text()
	s.mu.Lock()
	s.seen = append(s.seen, statement)
	drop := s.dropNext > 0
	if drop {
		s.dropNext--
	}
	status, latency := s.status, s.latency
	stall, stallAfter := matches(s.stall, statement), matches(s.stallAfter, statement)
	var held *hold
	if s.hold != nil && matches(s.hold.match, statement) {
		held, s.hold = s.hold, nil
	}
	s.mu.Unlock()

	time.Sleep(latency)
	if stall {
		<-r.Context().Done()
		return
	}
	if drop {
		if c, _, err := w.(http.Hijacker).Hijack(); err == nil {
			c.Close()
		}
		return
	}
	if status != 0 {
		w.WriteHeader(status)
		fmt.Fprint(w, `{"error":"refused by the test server"}`)
		return
	}

	baton, results := "stream", make([]string, len(req.Requests))
	if s.sqlite != nil {
		var err error
		if baton, results, err = s.sqlite.run(req); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	} else {
		for i := range req.Requests {
			results[i] = `{"type":"ok","response":{"type":"execute","result":{"cols":[{"name":"1","decltype":null}],"rows":[[{"type":"integer","value":"1"}]],"affected_row_count":0,"last_insert_rowid":null}}}`
		}
	}
	if stallAfter {
		<-r.Context().Done()
		return
	}
	if held != nil {
		close(held.ran)
		select {
		case <-held.free:
		case <-r.Context().Done():
			return
		}
	}
	fmt.Fprintf(w, `{"baton":%q,"base_url":null,"results":[%s]}`, baton, strings.Join(results, ","))
}

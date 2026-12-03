// Package tursotest is a stand-in for Turso's HTTP endpoint, for tests of code that
// opens a Turso connection.
package tursotest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// Server answers every statement with one row holding the integer 1. It can drop
// requests without answering and can answer with an error status.
type Server struct {
	URL string

	mu       sync.Mutex
	seen     []string
	dropNext int
	status   int
}

// New starts a server that is closed when the test ends.
func New(t *testing.T) *Server {
	t.Helper()
	s := &Server{}
	srv := httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(srv.Close)
	s.URL = srv.URL
	return s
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

// Seen returns the SQL of every statement received, dropped ones included.
func (s *Server) Seen() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string{}, s.seen...)
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var req struct {
		Requests []struct {
			Type string `json:"type"`
			Stmt *struct {
				SQL *string `json:"sql"`
			} `json:"stmt"`
		} `json:"requests"`
	}
	if err := json.Unmarshal(body, &req); err != nil || len(req.Requests) == 0 {
		http.Error(w, "bad pipeline request", http.StatusBadRequest)
		return
	}

	// A stream close carries no statement; it is answered and never counted.
	if req.Requests[0].Type == "close" {
		fmt.Fprint(w, `{"baton":null,"base_url":null,"results":[{"type":"ok","response":{"type":"close"}}]}`)
		return
	}

	statement := req.Requests[0].Type
	if req.Requests[0].Stmt != nil && req.Requests[0].Stmt.SQL != nil {
		statement = *req.Requests[0].Stmt.SQL
	}

	s.mu.Lock()
	s.seen = append(s.seen, statement)
	drop := s.dropNext > 0
	if drop {
		s.dropNext--
	}
	status := s.status
	s.mu.Unlock()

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

	results := make([]string, len(req.Requests))
	for i := range req.Requests {
		results[i] = `{"type":"ok","response":{"type":"execute","result":{"cols":[{"name":"1","decltype":null}],"rows":[[{"type":"integer","value":"1"}]],"affected_row_count":0,"last_insert_rowid":null}}}`
	}
	fmt.Fprintf(w, `{"baton":"stream","base_url":null,"results":[%s]}`, strings.Join(results, ","))
}

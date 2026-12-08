package tursotest

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// pipeline is the request of Turso's HTTP protocol, as far as the libsql driver uses it.
type pipeline struct {
	Baton    string    `json:"baton"`
	Requests []request `json:"requests"`
}

type request struct {
	Type  string     `json:"type"`
	Stmt  *statement `json:"stmt"`
	Batch *struct {
		Steps []struct {
			Stmt      statement  `json:"stmt"`
			Condition *condition `json:"condition"`
		} `json:"steps"`
	} `json:"batch"`
}

type statement struct {
	SQL      string  `json:"sql"`
	Args     []value `json:"args"`
	WantRows bool    `json:"want_rows"`
}

type condition struct {
	Type string     `json:"type"`
	Step int        `json:"step"`
	Cond *condition `json:"cond"`
}

type value struct {
	Type   string `json:"type"`
	Value  any    `json:"value,omitempty"`
	Base64 string `json:"base64,omitempty"`
}

type column struct {
	Name string `json:"name"`
	Type string `json:"decltype"`
}

func (r request) text() string {
	if r.Stmt != nil {
		return r.Stmt.SQL
	}
	if r.Batch == nil {
		return r.Type
	}
	var parts []string
	for _, step := range r.Batch.Steps {
		parts = append(parts, step.Stmt.SQL)
	}
	return strings.Join(parts, ";\n")
}

// sqlite runs streams on a SQLite database: each stream has its own connection, so a
// transaction stays open between its requests.
type sqlite struct {
	db      *sql.DB
	mu      sync.Mutex
	streams map[string]*sql.Conn
	made    int
}

func (s *sqlite) close(baton string) {
	s.mu.Lock()
	conn := s.streams[baton]
	delete(s.streams, baton)
	s.mu.Unlock()
	if conn != nil {
		_, _ = conn.ExecContext(context.Background(), "ROLLBACK") // fails outside a transaction
		_ = conn.Close()
	}
}

func (s *sqlite) stream(baton string) (string, *sql.Conn, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if conn := s.streams[baton]; conn != nil {
		return baton, conn, nil
	}
	if baton != "" {
		return "", nil, fmt.Errorf("the stream %s has expired", baton)
	}
	conn, err := s.db.Conn(context.Background())
	if err != nil {
		return "", nil, err
	}
	s.made++
	baton = "stream-" + strconv.Itoa(s.made)
	s.streams[baton] = conn
	return baton, conn, nil
}

func (s *sqlite) run(req pipeline) (string, []string, error) {
	baton, conn, err := s.stream(req.Baton)
	if err != nil {
		return "", nil, err
	}
	var results []string
	for _, r := range req.Requests {
		if r.Stmt != nil {
			result, err := execute(conn, *r.Stmt)
			if err != nil {
				results = append(results, `{"type":"error","error":`+message(err)+`}`)
				continue
			}
			results = append(results, `{"type":"ok","response":{"type":"execute","result":`+result+`}}`)
			continue
		}
		results = append(results, `{"type":"ok","response":{"type":"batch","result":`+batch(conn, r)+`}}`)
	}
	return baton, results, nil
}

// batch runs the steps whose condition holds. There is no transaction around them, as on
// Turso.
func batch(conn *sql.Conn, r request) string {
	passed := make([]bool, len(r.Batch.Steps))
	var holds func(c *condition) bool
	holds = func(c *condition) bool {
		switch {
		case c == nil:
			return true
		case c.Type == "not":
			return !holds(c.Cond)
		default:
			return passed[c.Step]
		}
	}
	results, failures := []string{}, []string{}
	for i, step := range r.Batch.Steps {
		result, failure := "null", "null"
		if holds(step.Condition) {
			done, err := execute(conn, step.Stmt)
			if err != nil {
				failure = message(err)
			} else {
				result, passed[i] = done, true
			}
		}
		results, failures = append(results, result), append(failures, failure)
	}
	return `{"step_results":[` + strings.Join(results, ",") + `],"step_errors":[` + strings.Join(failures, ",") + `]}`
}

func message(err error) string {
	text, _ := json.Marshal(map[string]string{"message": "SQLite error: " + err.Error()})
	return string(text)
}

func execute(conn *sql.Conn, stmt statement) (string, error) {
	args := make([]any, len(stmt.Args))
	for i, arg := range stmt.Args {
		switch arg.Type {
		case "integer":
			args[i], _ = strconv.ParseInt(arg.Value.(string), 10, 64)
		case "text":
			args[i], _ = arg.Value.(string) // the driver leaves an empty text out
		case "float":
			args[i] = arg.Value
		case "blob":
			args[i], _ = base64.RawStdEncoding.DecodeString(arg.Base64)
		}
	}
	if !stmt.WantRows {
		result, err := conn.ExecContext(context.Background(), stmt.SQL, args...)
		if err != nil {
			return "", err
		}
		affected, _ := result.RowsAffected()
		return fmt.Sprintf(`{"cols":[],"rows":[],"affected_row_count":%d,"last_insert_rowid":null}`, affected), nil
	}

	rows, err := conn.QueryContext(context.Background(), stmt.SQL, args...)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	types, err := rows.ColumnTypes()
	if err != nil {
		return "", err
	}
	cols, lines := []column{}, [][]value{}
	for _, t := range types {
		cols = append(cols, column{t.Name(), t.DatabaseTypeName()})
	}
	for rows.Next() {
		cells, into := make([]any, len(cols)), make([]any, len(cols))
		for i := range cells {
			into[i] = &cells[i]
		}
		if err := rows.Scan(into...); err != nil {
			return "", err
		}
		line := make([]value, len(cells))
		for i, cell := range cells {
			line[i] = encode(cell)
		}
		lines = append(lines, line)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	answer, err := json.Marshal(map[string]any{"cols": cols, "rows": lines, "affected_row_count": 0, "last_insert_rowid": nil})
	return string(answer), err
}

func encode(cell any) value {
	switch v := cell.(type) {
	case nil:
		return value{Type: "null"}
	case int64:
		return value{Type: "integer", Value: strconv.FormatInt(v, 10)}
	case bool:
		if v {
			return value{Type: "integer", Value: "1"}
		}
		return value{Type: "integer", Value: "0"}
	case float64:
		return value{Type: "float", Value: v}
	case time.Time:
		return value{Type: "text", Value: v.Format("2006-01-02 15:04:05.999999999-07:00")}
	case []byte:
		return value{Type: "text", Value: string(v)}
	default:
		return value{Type: "text", Value: v}
	}
}

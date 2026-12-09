package fts

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/services/markdown"
)

// Counts is how many rows a rebuild wrote per table.
type Counts struct{ Panes, Pages, Resources int }

// Rebuild empties the search tables and fills them from the saved content, with the rules a
// save uses. It is one transaction: a failure leaves the tables as they were. The first
// statement is a write, so no save can land between the reading and the filling.
func Rebuild(ctx context.Context, db *sql.DB) (Counts, error) {
	var counts Counts
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return counts, fmt.Errorf("failed to begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, source := range []struct {
		table searchTable
		count *int
		query string
		text  func(id, first, second string) (string, error)
	}{
		{paneTable, &counts.Panes, `SELECT id, options_payload, '' FROM panes`, func(id, options, _ string) (string, error) {
			var payload map[string]any
			if err := json.Unmarshal([]byte(options), &payload); err != nil {
				return "", err
			}
			body, err := markdown.NewConverter().PaneMarkdown(id, payload)
			return PaneText(payload, body), err
		}},
		{pageTable, &counts.Pages, `SELECT f.id, f.title, COALESCE(d.description, '') FROM storyfragments f LEFT JOIN storyfragment_details d ON d.storyfragment_id = f.id`, func(_, title, description string) (string, error) {
			return pageText(title, description), nil
		}},
		{resourceTable, &counts.Resources, `SELECT id, options_payload, '' FROM resources`, func(_, options, _ string) (string, error) {
			var payload map[string]any
			err := json.Unmarshal([]byte(options), &payload)
			return ResourceBodyText(payload), err
		}},
	} {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+source.table.name); err != nil {
			return Counts{}, fmt.Errorf("failed to empty %s: %w", source.table.name, err)
		}
		items, err := readItems(ctx, tx, source.query, source.text)
		if err != nil {
			return Counts{}, fmt.Errorf("failed to read the content for %s: %w", source.table.name, err)
		}
		if *source.count, err = source.table.insert(ctx, tx, items...); err != nil {
			return Counts{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Counts{}, fmt.Errorf("failed to commit: %w", err)
	}
	return counts, nil
}

func readItems(ctx context.Context, tx *sql.Tx, query string, text func(id, first, second string) (string, error)) ([]item, error) {
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []item
	for rows.Next() {
		var id, first, second string
		if err := rows.Scan(&id, &first, &second); err != nil {
			return nil, err
		}
		content, err := text(id, first, second)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", id, err)
		}
		items = append(items, item{id, content})
	}
	return items, rows.Err()
}

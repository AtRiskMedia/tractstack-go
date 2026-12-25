package database

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
)

// contentRepair removes one kind of dangling reference: rows of table whose column
// names a row of parent that does not exist.
type contentRepair struct {
	table  string
	parent string
	query  string
}

// contentRepairs covers every foreign key of the content tables except
// storyfragments.tractstack_id, which is NOT NULL and cannot be cleared.
var contentRepairs = []contentRepair{
	{"storyfragments", "menus", `UPDATE storyfragments SET menu_id = NULL WHERE menu_id IS NOT NULL AND menu_id NOT IN (SELECT id FROM menus)`},
	{"panes", "markdowns", `UPDATE panes SET markdown_id = NULL WHERE markdown_id IS NOT NULL AND markdown_id NOT IN (SELECT id FROM markdowns)`},
	{"storyfragment_panes", "storyfragments", `DELETE FROM storyfragment_panes WHERE storyfragment_id NOT IN (SELECT id FROM storyfragments)`},
	{"storyfragment_panes", "panes", `DELETE FROM storyfragment_panes WHERE pane_id NOT IN (SELECT id FROM panes)`},
	{"file_panes", "files", `DELETE FROM file_panes WHERE file_id NOT IN (SELECT id FROM files)`},
	{"file_panes", "panes", `DELETE FROM file_panes WHERE pane_id NOT IN (SELECT id FROM panes)`},
	{"storyfragment_has_topic", "storyfragments", `DELETE FROM storyfragment_has_topic WHERE storyfragment_id NOT IN (SELECT id FROM storyfragments)`},
	{"storyfragment_has_topic", "storyfragment_topics", `DELETE FROM storyfragment_has_topic WHERE topic_id NOT IN (SELECT id FROM storyfragment_topics)`},
	{"storyfragment_details", "storyfragments", `DELETE FROM storyfragment_details WHERE storyfragment_id NOT IN (SELECT id FROM storyfragments)`},
	{"storyfragment_meta", "storyfragments", `DELETE FROM storyfragment_meta WHERE storyfragment_id NOT IN (SELECT id FROM storyfragments)`},
	{"pane_meta", "panes", `DELETE FROM pane_meta WHERE pane_id NOT IN (SELECT id FROM panes)`},
	{"pane_details", "panes", `DELETE FROM pane_details WHERE pane_id NOT IN (SELECT id FROM panes)`},
}

// contentTables are the tables RepairContentForeignKeys checks. The visitor tables are
// left out: checking them would read every action at every start.
var contentTables = []string{
	"storyfragments",
	"panes",
	"storyfragment_panes",
	"file_panes",
	"storyfragment_has_topic",
	"storyfragment_details",
	"storyfragment_meta",
	"pane_meta",
	"pane_details",
}

// RepairContentForeignKeys repairs content rows that point at a row that no longer
// exists, so that saves pass once foreign keys are enforced: a missing menu or markdown
// reference is set to NULL and a dangling junction row is deleted. It runs at every
// start; a clean database costs one check per table. A page whose tractstack is missing
// cannot be repaired: it is logged at Error and left.
func RepairContentForeignKeys(ctx context.Context, db *sql.DB, tenantID string, logger *logging.ChanneledLogger) error {
	for _, table := range contentTables {
		parents, err := danglingParents(ctx, db, table)
		if err != nil {
			return fmt.Errorf("foreign key check of %s: %w", table, err)
		}
		if len(parents) == 0 {
			continue
		}

		fixed := int64(0)
		for _, repair := range contentRepairs {
			if repair.table != table || !parents[repair.parent] {
				continue
			}
			result, err := db.ExecContext(ctx, repair.query)
			if err != nil {
				return fmt.Errorf("foreign key repair of %s (%s): %w", table, repair.parent, err)
			}
			affected, err := result.RowsAffected()
			if err != nil {
				return fmt.Errorf("foreign key repair of %s (%s): %w", table, repair.parent, err)
			}
			fixed += affected
		}
		if fixed > 0 {
			logger.Database().Info("Foreign key repair", "tenantID", tenantID, "table", table, "fixed", fixed)
		}

		if table == "storyfragments" && parents["tractstacks"] {
			ids, err := storyFragmentsWithoutTractStack(ctx, db)
			if err != nil {
				return fmt.Errorf("foreign key check of storyfragments: %w", err)
			}
			logger.Database().Error("Story fragments point at a missing tractstack and cannot be repaired", "tenantID", tenantID, "storyFragmentIds", ids)
		}
	}
	return nil
}

// danglingParents returns the parent tables that rows of table point at without a
// matching row.
func danglingParents(ctx context.Context, db *sql.DB, table string) (map[string]bool, error) {
	// The table name comes from contentTables, never from a request.
	rows, err := db.QueryContext(ctx, `PRAGMA foreign_key_check(`+table+`)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	parents := make(map[string]bool)
	for rows.Next() {
		var child, parent string
		var rowID sql.NullInt64
		var foreignKey int64
		if err := rows.Scan(&child, &rowID, &parent, &foreignKey); err != nil {
			return nil, err
		}
		parents[parent] = true
	}
	return parents, rows.Err()
}

func storyFragmentsWithoutTractStack(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT id FROM storyfragments WHERE tractstack_id NOT IN (SELECT id FROM tractstacks)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

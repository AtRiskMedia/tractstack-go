// Package database provides tenant instantiation
package database

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/security"
)

// TableCreator handles the creation of the database schema for a new tenant.
type TableCreator struct{}

// NewTableCreator creates a new TableCreator.
func NewTableCreator() *TableCreator {
	return &TableCreator{}
}

// CreateSchema creates the tables and indexes that do not exist yet. They go out as one
// request: on Turso every request is a network round trip. A failure keeps what was made
// before it, and the next run makes the rest.
func (tc *TableCreator) CreateSchema(ctx context.Context, db *sql.DB) error {
	statements := strings.Join(slices.Concat(tables, indexes), ";\n")
	if _, err := db.ExecContext(ctx, statements); err != nil {
		return fmt.Errorf("schema batch: %w", err)
	}
	return nil
}

// SeedInitialContent adds the default content required for a new tenant to function.
func (tc *TableCreator) SeedInitialContent(ctx context.Context, db *sql.DB) error {
	// Idempotently create the default "HELLO" TractStack.
	var tractStackID string
	err := db.QueryRowContext(ctx, "SELECT id FROM tractstacks WHERE slug = 'HELLO'").Scan(&tractStackID)
	if err == sql.ErrNoRows {
		tractStackID = security.GenerateULID()
		_, err = db.ExecContext(ctx, `INSERT INTO tractstacks (id, title, slug) VALUES (?, ?, ?)`, tractStackID, "Tract Stack", "HELLO")
		if err != nil {
			return fmt.Errorf("failed to insert default tractstack: %w", err)
		}
	} else if err != nil {
		return fmt.Errorf("failed to check for default tractstack: %w", err)
	}

	// Idempotently create the default "hello" StoryFragment: empty, and a draft until its
	// author publishes it.
	var storyFragmentExists bool
	err = db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM storyfragments WHERE slug = 'hello')").Scan(&storyFragmentExists)
	if err != nil {
		return fmt.Errorf("failed to check for storyfragment existence: %w", err)
	}

	if !storyFragmentExists {
		storyFragmentID := security.GenerateULID()
		now := time.Now().UTC()
		_, err = db.ExecContext(ctx, `INSERT INTO storyfragments (id, title, slug, tractstack_id, created, changed, is_published) VALUES (?, ?, ?, ?, ?, ?, 0)`,
			storyFragmentID, "", "hello", tractStackID, now, now)
		if err != nil {
			return fmt.Errorf("failed to insert default storyfragment: %w", err)
		}
	}

	// Idempotently create the default epinet.
	var epinetExists bool
	err = db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM epinets WHERE title = 'My Tract Stack')").Scan(&epinetExists)
	if err != nil {
		return fmt.Errorf("failed to check for epinet existence: %w", err)
	}

	if !epinetExists {
		epinetID := security.GenerateULID()
		optionsPayload := `{"promoted":true,"steps":[{"title":"Entered Site","gateType":"commitmentAction","objectType":"StoryFragment","values":["ENTERED"]},{"title":"Experienced Site","gateType":"commitmentAction","objectType":"StoryFragment","values":["PAGEVIEWED"]},{"title":"Experienced Content","gateType":"commitmentAction","objectType":"Pane","values":["READ","GLOSSED","CLICKED","WATCHED"]}]}`
		_, err = db.ExecContext(ctx, `INSERT INTO epinets (id, title, options_payload) VALUES (?, ?, ?)`, epinetID, "My Tract Stack", optionsPayload)
		if err != nil {
			return fmt.Errorf("failed to insert default epinet: %w", err)
		}
	}

	return nil
}

// Schema definitions extracted from schema.json
var tables = []string{
	`CREATE TABLE IF NOT EXISTS tractstacks (id TEXT PRIMARY KEY, title TEXT NOT NULL, slug TEXT NOT NULL UNIQUE, social_image_path TEXT)`,
	`CREATE TABLE IF NOT EXISTS menus (id TEXT PRIMARY KEY, title TEXT NOT NULL, theme TEXT NOT NULL, options_payload TEXT NOT NULL)`,
	`CREATE TABLE IF NOT EXISTS resources (id TEXT PRIMARY KEY, title TEXT NOT NULL, slug TEXT NOT NULL UNIQUE, category_slug TEXT, oneliner TEXT NOT NULL, options_payload TEXT NOT NULL, action_lisp TEXT)`,
	`CREATE TABLE IF NOT EXISTS files_resource (id TEXT PRIMARY KEY, resource_id TEXT NOT NULL REFERENCES resources(id), file_id TEXT NOT NULL REFERENCES files(id), UNIQUE(resource_id, file_id))`,
	`CREATE TABLE IF NOT EXISTS epinets (id TEXT PRIMARY KEY, title TEXT NOT NULL, options_payload TEXT NOT NULL)`,
	`CREATE TABLE IF NOT EXISTS files (id TEXT PRIMARY KEY, filename TEXT NOT NULL, alt_description TEXT NOT NULL, url TEXT NOT NULL, src_set TEXT)`,
	`CREATE TABLE IF NOT EXISTS markdowns (id TEXT PRIMARY KEY, body TEXT NOT NULL)`,
	`CREATE TABLE IF NOT EXISTS storyfragments (id TEXT PRIMARY KEY, title TEXT NOT NULL, slug TEXT NOT NULL UNIQUE, social_image_path TEXT, tailwind_background_colour TEXT, created TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, changed TIMESTAMP, menu_id TEXT REFERENCES menus(id), tractstack_id TEXT NOT NULL REFERENCES tractstacks(id), is_published BOOLEAN NOT NULL DEFAULT 1)`,
	`CREATE TABLE IF NOT EXISTS panes (id TEXT PRIMARY KEY, title TEXT NOT NULL, slug TEXT NOT NULL UNIQUE, created TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, changed TIMESTAMP, markdown_id TEXT REFERENCES markdowns(id), options_payload TEXT NOT NULL, is_context_pane BOOLEAN DEFAULT 0, pane_type TEXT NOT NULL)`,
	`CREATE TABLE IF NOT EXISTS storyfragment_panes (id TEXT PRIMARY KEY, storyfragment_id TEXT NOT NULL REFERENCES storyfragments(id), pane_id TEXT NOT NULL REFERENCES panes(id), weight INTEGER NOT NULL, UNIQUE(storyfragment_id, pane_id))`,
	`CREATE TABLE IF NOT EXISTS file_panes (id TEXT PRIMARY KEY, file_id TEXT NOT NULL REFERENCES files(id), pane_id TEXT NOT NULL REFERENCES panes(id), UNIQUE(file_id, pane_id))`,
	`CREATE TABLE IF NOT EXISTS file_resources (id TEXT PRIMARY KEY, file_id TEXT, resource_id TEXT)`,
	`CREATE TABLE IF NOT EXISTS visits (id TEXT PRIMARY KEY, fingerprint_id TEXT NOT NULL REFERENCES fingerprints(id), campaign_id TEXT REFERENCES campaigns(id), created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
	`CREATE TABLE IF NOT EXISTS fingerprints (id TEXT PRIMARY KEY, lead_id TEXT REFERENCES leads(id), created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
	`CREATE TABLE IF NOT EXISTS leads (id TEXT PRIMARY KEY, first_name TEXT NOT NULL, email TEXT NOT NULL UNIQUE, password_hash TEXT NOT NULL, contact_persona TEXT NOT NULL, short_bio TEXT, encrypted_email TEXT, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, changed TIMESTAMP)`,
	`CREATE TABLE IF NOT EXISTS campaigns (id TEXT PRIMARY KEY, name TEXT NOT NULL, source TEXT, medium TEXT, term TEXT, content TEXT, http_referrer TEXT, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
	// The link of a campaign an author made. A campaign with no link is a site visitors came from.
	`CREATE TABLE IF NOT EXISTS campaign_links (code TEXT PRIMARY KEY, campaign_id TEXT NOT NULL UNIQUE REFERENCES campaigns(id), page_slug TEXT NOT NULL, belief_slug TEXT NOT NULL DEFAULT '', answer TEXT NOT NULL DEFAULT '', archived BOOLEAN NOT NULL DEFAULT 0)`,
	// What a lead said about being written to, and when. visitor_id is for counting only.
	`CREATE TABLE IF NOT EXISTS lead_consents (id TEXT PRIMARY KEY, lead_id TEXT NOT NULL REFERENCES leads(id), preference TEXT NOT NULL, source TEXT NOT NULL, page TEXT NOT NULL DEFAULT '', note TEXT NOT NULL DEFAULT '', visitor_id TEXT NOT NULL DEFAULT '', created_at TIMESTAMP NOT NULL)`,
	// First drafts being made, and each step of one. A build is deleted when it is old.
	`CREATE TABLE IF NOT EXISTS page_builds (id TEXT PRIMARY KEY, owner TEXT NOT NULL, address TEXT NOT NULL DEFAULT '', status TEXT NOT NULL, source TEXT NOT NULL, site TEXT NOT NULL, created_at TIMESTAMP NOT NULL, updated_at TIMESTAMP NOT NULL)`,
	`CREATE TABLE IF NOT EXISTS page_build_steps (build_id TEXT NOT NULL REFERENCES page_builds(id), name TEXT NOT NULL, fingerprint TEXT NOT NULL, state TEXT NOT NULL, result TEXT NOT NULL DEFAULT '', error TEXT NOT NULL DEFAULT '', cost INTEGER NOT NULL DEFAULT 0, updated_at TIMESTAMP NOT NULL, PRIMARY KEY (build_id, name))`,
	// What the text models cost each day, in millionths of a US dollar.
	`CREATE TABLE IF NOT EXISTS llm_spend (day TEXT NOT NULL, vendor TEXT NOT NULL, model TEXT NOT NULL, calls INTEGER NOT NULL DEFAULT 0, input_tokens INTEGER NOT NULL DEFAULT 0, output_tokens INTEGER NOT NULL DEFAULT 0, cost INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (day, vendor, model))`,
	// How far the sandbox's visitors came each day, as numbers and nothing else.
	`CREATE TABLE IF NOT EXISTS sandbox_days (day TEXT NOT NULL, step TEXT NOT NULL, number INTEGER NOT NULL DEFAULT 0, PRIMARY KEY (day, step))`,
	`CREATE TABLE IF NOT EXISTS actions (id TEXT PRIMARY KEY, object_id TEXT NOT NULL, object_type TEXT NOT NULL, duration INTEGER, visit_id TEXT NOT NULL REFERENCES visits(id), fingerprint_id TEXT NOT NULL REFERENCES fingerprints(id), verb TEXT NOT NULL, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
	`CREATE TABLE IF NOT EXISTS beliefs (id TEXT PRIMARY KEY, title TEXT NOT NULL, slug TEXT NOT NULL UNIQUE, scale TEXT NOT NULL, custom_values TEXT)`,
	`CREATE TABLE IF NOT EXISTS heldbeliefs (id TEXT PRIMARY KEY, belief_id TEXT NOT NULL REFERENCES beliefs(id), fingerprint_id TEXT NOT NULL REFERENCES fingerprints(id), verb TEXT NOT NULL, object TEXT, updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
	`CREATE TABLE IF NOT EXISTS stories (id INTEGER PRIMARY KEY AUTOINCREMENT, transcript_id TEXT, uuid TEXT, data TEXT)`,
	`CREATE TABLE IF NOT EXISTS transcript_overrides (id INTEGER PRIMARY KEY AUTOINCREMENT, transcript_id TEXT, data TEXT)`,
	`CREATE TABLE IF NOT EXISTS aai_tokens_used (id INTEGER PRIMARY KEY, timestamp DATETIME NOT NULL, tokens_used INTEGER NOT NULL)`,
	`CREATE TABLE IF NOT EXISTS storyfragment_topics (id NUMERIC PRIMARY KEY, title TEXT NOT NULL)`,
	`CREATE TABLE IF NOT EXISTS storyfragment_has_topic (id NUMERIC PRIMARY KEY, storyfragment_id TEXT NOT NULL REFERENCES storyfragments(id), topic_id NUMERIC NOT NULL REFERENCES storyfragment_topics(id))`,
	`CREATE TABLE IF NOT EXISTS storyfragment_details (id NUMERIC PRIMARY KEY, storyfragment_id TEXT NOT NULL REFERENCES storyfragments(id), description TEXT NOT NULL)`,
	`CREATE TABLE IF NOT EXISTS bookings (id TEXT PRIMARY KEY, resource_ids TEXT NOT NULL, lead_id TEXT REFERENCES leads(id), start_time TIMESTAMP NOT NULL, end_time TIMESTAMP NOT NULL, status TEXT NOT NULL, shopify_order_id TEXT, appointment_mode TEXT NOT NULL DEFAULT 'IN_PERSON', google_event_id TEXT, google_meet_url TEXT, google_sync_status TEXT NOT NULL DEFAULT 'NOT_SYNCED', google_last_error TEXT, confirmation_email_sent INTEGER NOT NULL DEFAULT 0, link_added_email_sent INTEGER NOT NULL DEFAULT 0, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
	// The SHA-256 of each pending hold's secret, which release and free confirm require.
	`CREATE TABLE IF NOT EXISTS booking_holds (booking_id TEXT PRIMARY KEY, secret_hash TEXT NOT NULL, created_at TIMESTAMP NOT NULL)`,
	`CREATE TABLE IF NOT EXISTS sales (id TEXT PRIMARY KEY, lead_id TEXT, booking_id TEXT, shopify_order_id TEXT NOT NULL UNIQUE, total_amount TEXT NOT NULL, status TEXT NOT NULL, products TEXT NOT NULL, appointment_intent INTEGER NOT NULL DEFAULT 0, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP, trace_id TEXT, refunded_amount TEXT NOT NULL DEFAULT '0')`,
	`CREATE TABLE IF NOT EXISTS redirects (from_slug TEXT PRIMARY KEY, to_slug TEXT NOT NULL, created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP)`,
	`CREATE TABLE IF NOT EXISTS sale_refunds (refund_id TEXT PRIMARY KEY, shopify_order_id TEXT NOT NULL, amount TEXT NOT NULL, created_at TIMESTAMP NOT NULL)`,
	`CREATE VIRTUAL TABLE IF NOT EXISTS pane_content_fts USING fts5(pane_id UNINDEXED, content, tokenize = 'porter unicode61')`,
	`CREATE VIRTUAL TABLE IF NOT EXISTS storyfragment_metadata_fts USING fts5(storyfragment_id UNINDEXED, content, tokenize = 'porter unicode61')`,
	`CREATE VIRTUAL TABLE IF NOT EXISTS resource_body_fts USING fts5(resource_id UNINDEXED, content, tokenize = 'porter unicode61')`,
	`CREATE TABLE IF NOT EXISTS admins (
		id TEXT PRIMARY KEY,
		username TEXT NOT NULL COLLATE NOCASE UNIQUE,
		email TEXT NOT NULL COLLATE NOCASE UNIQUE,
		display_name TEXT,
		role TEXT NOT NULL CHECK (role IN ('admin','editor')),
		is_main INTEGER NOT NULL DEFAULT 0 CHECK (is_main IN (0,1)),
		password_hash TEXT NOT NULL,
		must_change_password INTEGER NOT NULL DEFAULT 0,
		token_version INTEGER NOT NULL DEFAULT 0,
		created_by TEXT,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
		changed TIMESTAMP,
		last_login_at TIMESTAMP,
		CHECK (is_main = 0 OR role = 'admin')
	)`,
	`CREATE TABLE IF NOT EXISTS admin_tokens (
		id TEXT PRIMARY KEY,
		admin_id TEXT NOT NULL REFERENCES admins(id),
		purpose TEXT NOT NULL CHECK (purpose IN ('reset')),
		token_hash TEXT NOT NULL UNIQUE,
		expires_at TIMESTAMP NOT NULL,
		used_at TIMESTAMP,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
	)`,
	`CREATE TABLE IF NOT EXISTS lead_tokens (
		id TEXT PRIMARY KEY,
		lead_id TEXT NOT NULL REFERENCES leads(id),
		purpose TEXT NOT NULL CHECK (purpose IN ('reset')),
		token_hash TEXT NOT NULL UNIQUE,
		expires_at TIMESTAMP NOT NULL,
		used_at TIMESTAMP,
		created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
	)`,
	`CREATE TABLE IF NOT EXISTS video_pipeline_jobs (
		id TEXT PRIMARY KEY,
		resource_id TEXT NOT NULL UNIQUE,
		bunny_guid TEXT NOT NULL UNIQUE,
		stage TEXT NOT NULL,
		auto_transcribe INTEGER NOT NULL DEFAULT 0,
		attempts INTEGER NOT NULL DEFAULT 0,
		next_run_at TIMESTAMP NOT NULL,
		aai_transcript_id TEXT,
		media_url TEXT,
		webhook_base TEXT,
		last_error TEXT,
		created_at TIMESTAMP NOT NULL,
		updated_at TIMESTAMP NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS email_outbox (
		id TEXT PRIMARY KEY,
		category TEXT NOT NULL,
		template_name TEXT NOT NULL,
		recipients TEXT NOT NULL,
		data TEXT NOT NULL,
		status TEXT NOT NULL,
		attempts INTEGER NOT NULL DEFAULT 0,
		next_run_at TIMESTAMP NOT NULL,
		claimed_at TIMESTAMP,
		sent_at TIMESTAMP,
		last_error TEXT,
		created_at TIMESTAMP NOT NULL,
		updated_at TIMESTAMP NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS shopify_webhooks (
		webhook_id TEXT PRIMARY KEY,
		topic TEXT NOT NULL,
		event_id TEXT,
		shop_domain TEXT,
		triggered_at TEXT,
		body TEXT NOT NULL,
		status TEXT NOT NULL,
		attempts INTEGER NOT NULL DEFAULT 0,
		next_run_at TIMESTAMP NOT NULL,
		claimed_at TIMESTAMP,
		processed_at TIMESTAMP,
		last_error TEXT,
		received_at TIMESTAMP NOT NULL,
		updated_at TIMESTAMP NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS shopify_sync_state (id INTEGER PRIMARY KEY CHECK (id = 1), last_success_at TEXT)`,
	`CREATE TABLE IF NOT EXISTS bunny_webhook_events (
		event_id TEXT PRIMARY KEY,
		video_guid TEXT,
		status INTEGER,
		received_at TIMESTAMP NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS transcripts (
		id TEXT PRIMARY KEY,
		resource_id TEXT NOT NULL UNIQUE,
		bunny_guid TEXT NOT NULL,
		aai_transcript_id TEXT NOT NULL,
		language_code TEXT,
		speech_model TEXT,
		audio_duration_ms INTEGER,
		word_count INTEGER NOT NULL,
		chunk_size INTEGER NOT NULL,
		sentences_json TEXT NOT NULL,
		paragraphs_json TEXT NOT NULL,
		created_at TIMESTAMP NOT NULL,
		updated_at TIMESTAMP NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS transcript_word_chunks (
		transcript_id TEXT NOT NULL,
		chunk_index INTEGER NOT NULL,
		first_word INTEGER NOT NULL,
		words_json TEXT NOT NULL,
		PRIMARY KEY (transcript_id, chunk_index)
	)`,
	`CREATE TABLE IF NOT EXISTS transcript_edits (
		transcript_id TEXT PRIMARY KEY,
		data TEXT NOT NULL,
		version INTEGER NOT NULL,
		updated_at TIMESTAMP NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS transcript_moments (
		id TEXT PRIMARY KEY,
		transcript_id TEXT NOT NULL,
		resource_id TEXT NOT NULL,
		label TEXT NOT NULL,
		start_word INTEGER NOT NULL,
		end_word INTEGER NOT NULL,
		start_ms INTEGER NOT NULL,
		end_ms INTEGER NOT NULL,
		spans TEXT NOT NULL,
		position INTEGER NOT NULL,
		created_at TIMESTAMP NOT NULL,
		updated_at TIMESTAMP NOT NULL,
		version INTEGER NOT NULL DEFAULT 1
	)`,
	// Page-level values, one row per page and key; value is JSON text. A page with no rows has no meta.
	`CREATE TABLE IF NOT EXISTS storyfragment_meta (
		storyfragment_id TEXT NOT NULL REFERENCES storyfragments(id),
		key TEXT NOT NULL,
		value TEXT NOT NULL,
		PRIMARY KEY (storyfragment_id, key)
	)`,
	// Pane-level values that are not the pane's content, one row per pane and key; value
	// is JSON text. They are kept beside the pane and never inside its options, because
	// the pane reads are public and send the options whole. Key "made" is the record of
	// what made the pane (content.PaneMetaKeyMade).
	// What a context page says about itself to search engines and when shared: one row
	// per pane, as storyfragment_details is one row per page. A pane with no row has
	// neither. It is a table of its own, not columns on panes, because every table here
	// is made with CREATE TABLE IF NOT EXISTS at start-up and nothing alters a table
	// that exists.
	`CREATE TABLE IF NOT EXISTS pane_details (
		pane_id TEXT PRIMARY KEY REFERENCES panes(id),
		description TEXT NOT NULL DEFAULT '',
		social_image_path TEXT
	)`,
	`CREATE TABLE IF NOT EXISTS pane_meta (
		pane_id TEXT NOT NULL REFERENCES panes(id),
		key TEXT NOT NULL,
		value TEXT NOT NULL,
		PRIMARY KEY (pane_id, key)
	)`,
}

var indexes = []string{
	`CREATE INDEX IF NOT EXISTS idx_storyfragments_slug ON storyfragments(slug)`,
	`CREATE INDEX IF NOT EXISTS idx_storyfragment_tractstack_id ON storyfragments(tractstack_id)`,
	`CREATE INDEX IF NOT EXISTS idx_storyfragment_menu_id ON storyfragments(menu_id)`,
	`CREATE INDEX IF NOT EXISTS idx_storyfragment_pane_storyfragment_id ON storyfragment_panes(storyfragment_id)`,
	`CREATE INDEX IF NOT EXISTS idx_storyfragment_pane_pane_id ON storyfragment_panes(pane_id)`,
	`CREATE INDEX IF NOT EXISTS idx_file_pane_file_id ON file_panes(file_id)`,
	`CREATE INDEX IF NOT EXISTS idx_file_pane_pane_id ON file_panes(pane_id)`,
	`CREATE INDEX IF NOT EXISTS idx_file_resources_file_id ON file_resources (file_id)`,
	`CREATE INDEX IF NOT EXISTS idx_file_resources_resource_id ON file_resources (resource_id)`,
	`CREATE INDEX IF NOT EXISTS idx_pane_markdown_id ON panes(markdown_id)`,
	`CREATE INDEX IF NOT EXISTS idx_visits_fingerprint_id ON visits(fingerprint_id)`,
	`CREATE INDEX IF NOT EXISTS idx_visits_campaign_id ON visits(campaign_id)`,
	`CREATE INDEX IF NOT EXISTS idx_fingerprints_lead_id ON fingerprints(lead_id)`,
	`CREATE INDEX IF NOT EXISTS idx_leads_email ON leads(email)`,
	`CREATE INDEX IF NOT EXISTS idx_lead_consents_lead_id ON lead_consents(lead_id)`,
	`CREATE INDEX IF NOT EXISTS idx_lead_consents_visitor_id ON lead_consents(visitor_id)`,
	`CREATE INDEX IF NOT EXISTS idx_page_builds_created_at ON page_builds(created_at)`,
	`CREATE INDEX IF NOT EXISTS idx_page_builds_owner ON page_builds(owner)`,
	`CREATE INDEX IF NOT EXISTS idx_actions_object ON actions(object_id, object_type)`,
	`CREATE INDEX IF NOT EXISTS idx_actions_visit_id ON actions(visit_id)`,
	`CREATE INDEX IF NOT EXISTS idx_actions_fingerprint_id ON actions(fingerprint_id)`,
	`CREATE INDEX IF NOT EXISTS idx_actions_verb ON actions(verb)`,
	`CREATE INDEX IF NOT EXISTS idx_actions_created_at ON actions(created_at)`,
	`CREATE INDEX IF NOT EXISTS idx_actions_verb_created_at ON actions(verb, created_at)`,
	`CREATE INDEX IF NOT EXISTS idx_beliefs_slug ON beliefs(slug)`,
	`CREATE INDEX IF NOT EXISTS idx_heldbeliefs_belief_id ON heldbeliefs(belief_id)`,
	`CREATE INDEX IF NOT EXISTS idx_heldbeliefs_fingerprint_id ON heldbeliefs(fingerprint_id)`,
	`CREATE INDEX IF NOT EXISTS idx_heldbeliefs_composite ON heldbeliefs(fingerprint_id, belief_id)`,
	`CREATE INDEX IF NOT EXISTS idx_heldbeliefs_updated_at ON heldbeliefs(updated_at)`,
	`CREATE INDEX IF NOT EXISTS idx_panes_slug ON panes(slug)`,
	`CREATE INDEX IF NOT EXISTS idx_resources_slug ON resources(slug)`,
	`CREATE INDEX IF NOT EXISTS idx_resources_category ON resources(category_slug)`,
	`CREATE INDEX IF NOT EXISTS idx_storyfragment_panes_weight ON storyfragment_panes(weight)`,
	`CREATE INDEX IF NOT EXISTS idx_aai_tokens_used_timestamp ON aai_tokens_used(timestamp)`,
	`CREATE INDEX IF NOT EXISTS idx_storyfragment_has_topic_storyfragment_id ON storyfragment_has_topic(storyfragment_id)`,
	`CREATE INDEX IF NOT EXISTS idx_storyfragment_has_topic_topic_id ON storyfragment_has_topic(topic_id)`,
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_storyfragment_has_topic_unique ON storyfragment_has_topic(storyfragment_id, topic_id)`,
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_storyfragment_details_storyfragment_id ON storyfragment_details(storyfragment_id)`,
	`CREATE INDEX IF NOT EXISTS idx_files_resource_resource_id ON files_resource(resource_id)`,
	`CREATE INDEX IF NOT EXISTS idx_files_resource_file_id ON files_resource(file_id)`,
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_files_resource_unique ON files_resource(resource_id, file_id)`,
	`CREATE INDEX IF NOT EXISTS idx_bookings_time ON bookings(start_time, end_time)`,
	`CREATE INDEX IF NOT EXISTS idx_bookings_status ON bookings(status)`,
	`CREATE INDEX IF NOT EXISTS idx_sales_created_at ON sales(created_at DESC)`,
	`CREATE INDEX IF NOT EXISTS idx_sales_trace_id ON sales(trace_id)`,
	`CREATE INDEX IF NOT EXISTS idx_sale_refunds_order ON sale_refunds(shopify_order_id)`,
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_admins_one_main ON admins(is_main) WHERE is_main = 1`,
	`CREATE INDEX IF NOT EXISTS idx_admin_tokens_admin ON admin_tokens(admin_id)`,
	`CREATE INDEX IF NOT EXISTS idx_admin_tokens_expires ON admin_tokens(expires_at)`,
	`CREATE INDEX IF NOT EXISTS idx_lead_tokens_lead ON lead_tokens(lead_id)`,
	`CREATE INDEX IF NOT EXISTS idx_lead_tokens_expires ON lead_tokens(expires_at)`,
	`CREATE INDEX IF NOT EXISTS idx_vpj_due ON video_pipeline_jobs(stage, next_run_at)`,
	`CREATE INDEX IF NOT EXISTS idx_vpj_aai ON video_pipeline_jobs(aai_transcript_id)`,
	`CREATE INDEX IF NOT EXISTS idx_email_outbox_due ON email_outbox(status, next_run_at)`,
	`CREATE INDEX IF NOT EXISTS idx_shopify_webhooks_due ON shopify_webhooks(status, next_run_at)`,
	`CREATE INDEX IF NOT EXISTS idx_transcript_moments_t ON transcript_moments(transcript_id, position)`,
}

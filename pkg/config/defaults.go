// Package config provides centralized default values for TractStack
package config

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

var envLoaded sync.Once

// envPair is one KEY=value line read from a .env file.
type envPair struct {
	Key   string
	Value string
}

// parseEnv reads .env content. It returns the key/value pairs in file order and a
// warning for every non-blank, non-comment line that has no "=" (line number only,
// never the content).
//
// Values: an unquoted value ends at a "#" that starts the value or follows a space or
// tab (an inline comment), and is then trimmed, so "abc#123" is kept whole. A value
// that starts with a double or single quote ends at the matching closing quote; a "#"
// inside is kept and anything after the closing quote is ignored. A quote that is
// never closed is part of an unquoted value.
func parseEnv(r io.Reader) ([]envPair, []string, error) {
	var pairs []envPair
	var warnings []string
	scanner := bufio.NewScanner(r)
	lineNumber := 0
	for scanner.Scan() {
		lineNumber++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, rawValue, found := strings.Cut(line, "=")
		if !found {
			warnings = append(warnings, fmt.Sprintf(".env line %d has no '=' and was skipped", lineNumber))
			continue
		}
		pairs = append(pairs, envPair{Key: strings.TrimSpace(key), Value: parseEnvValue(rawValue)})
	}
	return pairs, warnings, scanner.Err()
}

// parseEnvValue applies the quoting and inline-comment rules of parseEnv to the text
// after the first "=".
func parseEnvValue(raw string) string {
	raw = strings.TrimLeft(raw, " \t")
	if raw != "" && (raw[0] == '"' || raw[0] == '\'') {
		if end := strings.IndexByte(raw[1:], raw[0]); end >= 0 {
			return raw[1 : end+1]
		}
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] == '#' && (i == 0 || raw[i-1] == ' ' || raw[i-1] == '\t') {
			raw = raw[:i]
			break
		}
	}
	return strings.TrimSpace(raw)
}

// applyEnv sets each pair in the process environment unless the key already has a
// non-empty value there, so the real environment wins and the first copy of a
// duplicated key is kept.
func applyEnv(pairs []envPair) {
	for _, pair := range pairs {
		if os.Getenv(pair.Key) == "" {
			if setErr := os.Setenv(pair.Key, pair.Value); setErr != nil {
				log.Printf("Warning: Failed to set environment variable %s: %v", pair.Key, setErr)
			}
		}
	}
}

func loadEnvFile() {
	envLoaded.Do(func() {
		file, err := os.Open(".env")
		if err != nil {
			return
		}
		defer func() {
			if closeErr := file.Close(); closeErr != nil {
				log.Printf("Warning: Failed to close .env file: %v", closeErr)
			}
		}()

		log.Println("Loading configuration overrides from .env file...")
		pairs, warnings, scanErr := parseEnv(file)
		for _, warning := range warnings {
			log.Printf("Warning: %s", warning)
		}
		if scanErr != nil {
			log.Printf("Warning: Error reading .env file: %v", scanErr)
		}
		applyEnv(pairs)
	})
}

var (
	// loadErrors collects every setting that failed to parse or is out of range.
	loadErrors []error
	// knownKeys holds every key the helpers read.
	knownKeys map[string]struct{}
)

// Err reports every invalid setting found when the configuration was loaded, or nil.
// startup.Initialize returns it before doing anything else.
func Err() error {
	return errors.Join(loadErrors...)
}

// isSecretKey reports whether a key's value must never be logged.
func isSecretKey(key string) bool {
	upper := strings.ToUpper(key)
	for _, word := range []string{"SECRET", "PASSWORD", "TOKEN", "KEY", "SETUP_CODE"} {
		if strings.Contains(upper, word) {
			return true
		}
	}
	return false
}

// recordInvalid adds an error naming the key and, unless the key is secret, its value.
func recordInvalid(key, value, problem string) {
	if isSecretKey(key) {
		loadErrors = append(loadErrors, fmt.Errorf("%s: %s (value hidden)", key, problem))
		return
	}
	loadErrors = append(loadErrors, fmt.Errorf("%s=%q: %s", key, value, problem))
}

// logOverride logs a value that differs from its default, hiding secret values.
func logOverride(key string, value, defaultValue any) {
	if isSecretKey(key) {
		log.Printf("Config override: %s is set", key)
		return
	}
	log.Printf("Config override: %s=%v (default: %v)", key, value, defaultValue)
}

func getEnvInt(key string, defaultValue int) int {
	knownKeys[key] = struct{}{}
	valStr := os.Getenv(key)
	if valStr == "" {
		return defaultValue
	}
	val, err := strconv.Atoi(valStr)
	if err != nil {
		recordInvalid(key, valStr, "not a whole number")
		return defaultValue
	}
	if val != defaultValue {
		logOverride(key, val, defaultValue)
	}
	return val
}

func getEnvString(key string, defaultValue string) string {
	knownKeys[key] = struct{}{}
	val := os.Getenv(key)
	if val == "" {
		return defaultValue
	}
	if val != defaultValue {
		logOverride(key, val, defaultValue)
	}
	return val
}

func getEnvBool(key string, defaultValue bool) bool {
	knownKeys[key] = struct{}{}
	valStr := os.Getenv(key)
	if valStr == "" {
		return defaultValue
	}
	val, err := strconv.ParseBool(valStr)
	if err != nil {
		recordInvalid(key, valStr, "not true or false")
		return defaultValue
	}
	if val != defaultValue {
		logOverride(key, val, defaultValue)
	}
	return val
}

func getEnvDuration(key string, defaultValue time.Duration) time.Duration {
	knownKeys[key] = struct{}{}
	valStr := os.Getenv(key)
	if valStr == "" {
		return defaultValue
	}
	val, err := time.ParseDuration(valStr)
	if err != nil {
		recordInvalid(key, valStr, "not a duration such as 30s or 5m")
		return defaultValue
	}
	if val != defaultValue {
		logOverride(key, val, defaultValue)
	}
	return val
}

// getEnvPositiveInt is getEnvInt for a setting that drives a ticker or a timeout,
// where zero or less would crash or stop the work.
func getEnvPositiveInt(key string, defaultValue int) int {
	val := getEnvInt(key, defaultValue)
	if val <= 0 {
		recordInvalid(key, os.Getenv(key), "must be greater than zero")
		return defaultValue
	}
	return val
}

// getEnvPositiveDuration is getEnvDuration for a setting that drives a ticker.
func getEnvPositiveDuration(key string, defaultValue time.Duration) time.Duration {
	val := getEnvDuration(key, defaultValue)
	if val <= 0 {
		recordInvalid(key, os.Getenv(key), "must be greater than zero")
		return defaultValue
	}
	return val
}

var (
	// BackendPath defines the root directory for backend storage and configuration.
	BackendPath string

	// Port specifies the network port the server listens on.
	Port string
	// ServerReadTimeout is the maximum duration for reading the entire request, including the body.
	ServerReadTimeout time.Duration
	// ServerWriteTimeout is the maximum duration the server will wait for a write to complete.
	ServerWriteTimeout time.Duration
	// ServerIdleTimeout is the maximum amount of time to wait for the next request when keep-alives are enabled.
	ServerIdleTimeout time.Duration

	// EnableMultiTenant indicates whether multi-tenant support is active.
	EnableMultiTenant bool

	// ShopifyReconcileInterval is the frequency at which the system performs a full reconciliation scan of Shopify products.
	ShopifyReconcileInterval time.Duration
	// ShopifyReconcileStartupDelay is the initial delay after server startup before the first reconciliation scan begins.
	ShopifyReconcileStartupDelay time.Duration
	// ShopifyDataTTL is the cache interval for shopify data
	ShopifyDataTTL time.Duration
	// ShopifyRequestTimeout is the maximum duration to wait for a Shopify API response
	ShopifyRequestTimeout time.Duration
	// BunnyRequestTimeout is the maximum duration to wait for a Bunny API response
	BunnyRequestTimeout time.Duration
	// BunnyProbeTimeout is the maximum duration to wait for the first byte of a media URL probe
	BunnyProbeTimeout time.Duration
	// BunnyUploadSignatureLifetime is how long a TUS upload signature stays valid. An upload
	// not finished by then can never finish, and the pipeline worker cleans it up.
	BunnyUploadSignatureLifetime time.Duration
	// AAITranscriptRequestTimeout is the maximum duration to wait for an AssemblyAI transcript API response
	AAITranscriptRequestTimeout time.Duration
	// VideoPipelineTick is how often the video pipeline worker looks for due jobs,
	// and how long a waiting job sleeps between polls
	VideoPipelineTick time.Duration
	// VideoPipelineStartupDelay is the delay after server startup before the first pass
	VideoPipelineStartupDelay time.Duration
	// VideoPipelineBackoffBase is the delay after a job's first temporary failure; it doubles each time
	VideoPipelineBackoffBase time.Duration
	// VideoPipelineBackoffCap is the longest delay between two tries of a failing job
	VideoPipelineBackoffCap time.Duration
	// VideoPipelineMaxAttempts is the number of temporary failures after which a job errors
	VideoPipelineMaxAttempts int
	// VideoPipelineBatchSize is the most due jobs one tenant pass handles
	VideoPipelineBatchSize int
	// BunnyWebhookEventRetention is how long recorded Bunny webhook event ids are kept
	BunnyWebhookEventRetention time.Duration

	// MaxTenants is the most tenants a multi-tenant server provisions, counting every
	// registry row that is not "inactive"; 0 means no limit.
	MaxTenants int
	// MaxSessionsPerTenant is the maximum open SSE streams per tenant; a stream over it
	// is refused with 429.
	MaxSessionsPerTenant int

	// DBMaxOpenConns sets the maximum number of open connections to the database.
	DBMaxOpenConns int
	// DBMaxIdleConns defines the maximum number of idle connections allowed in the database pool.
	DBMaxIdleConns int
	// DBConnMaxLifetimeMinutes defines the maximum number of minutes a database connection may be reused.
	DBConnMaxLifetimeMinutes int
	// DBConnMaxIdleMinutes defines the maximum number of minutes a database connection can remain idle in the pool.
	DBConnMaxIdleMinutes int
	// SlowQueryThreshold defines the duration after which a database query is logged as a slow operation.
	SlowQueryThreshold time.Duration

	// SSEConnectionTimeoutMinutes defines the maximum duration in minutes that a Server-Sent Events connection is allowed to remain open before being cycled.
	SSEConnectionTimeoutMinutes int
	// SSEHeartbeatIntervalSeconds defines the frequency at which keep-alive signals are sent over SSE connections.
	SSEHeartbeatIntervalSeconds int

	// ContentCacheTTL is the time-to-live for cached content items.
	ContentCacheTTL time.Duration
	// UserStateTTL defines the duration before cached visitor belief states are considered stale.
	UserStateTTL time.Duration
	// HTMLChunkTTL defines the duration that rendered HTML fragments remain in the cache before expiration.
	HTMLChunkTTL time.Duration
	// AnalyticsBinTTL defines the duration that aggregated analytics bins are kept in the cache.
	AnalyticsBinTTL time.Duration
	// CurrentHourTTL defines the time-to-live duration for analytics data pertaining to the current active hour.
	CurrentHourTTL time.Duration

	// BookingHoldTimeout defines how long a pending booking is held
	BookingHoldTimeout time.Duration
	// GoogleOAuthRefreshLead defines how early tokens are refreshed before expiry.
	GoogleOAuthRefreshLead time.Duration
	// GoogleOAuthRefreshRetries defines retry attempts for token refresh.
	GoogleOAuthRefreshRetries int
	// GoogleOAuthRefreshBackoffBase defines base backoff duration for oauth retries.
	GoogleOAuthRefreshBackoffBase time.Duration
	// GoogleOAuthRefreshBackoffMax defines max backoff duration for oauth retries.
	GoogleOAuthRefreshBackoffMax time.Duration
	// GoogleOAuthHTTPTimeout defines timeout for oauth token HTTP calls.
	GoogleOAuthHTTPTimeout time.Duration
	// GoogleCalendarHTTPTimeout defines timeout for google calendar API calls.
	GoogleCalendarHTTPTimeout time.Duration
	// GoogleOAuthStateTTL defines validity window for oauth state tokens.
	GoogleOAuthStateTTL time.Duration
	// YouTubeRequestTimeout is the maximum duration to wait for a YouTube Data API response
	YouTubeRequestTimeout time.Duration
	// YouTubeReconcileInterval is how often every stored youtube-video resource is refreshed from YouTube
	YouTubeReconcileInterval time.Duration
	// YouTubeReconcileStartupDelay is the delay after server startup before the first YouTube pass
	YouTubeReconcileStartupDelay time.Duration
	// YouTubeUploadsIndexTTL is how long the cached list of a channel's uploads is served before it is rebuilt
	YouTubeUploadsIndexTTL time.Duration
	// YouTubeRevokedPurgeAfter is how long after access was removed at Google the imported videos are deleted
	YouTubeRevokedPurgeAfter time.Duration
	// YouTubeBroadcastPollInterval is how often the live broadcasts of a tenant that tracks them are read from YouTube
	YouTubeBroadcastPollInterval time.Duration
	// YouTubeBroadcastFreshFor is how long after a complete broadcast tracking pass a tenant's stored live statuses are trusted
	YouTubeBroadcastFreshFor time.Duration
	// YouTubeWebSubLeaseSeconds is the lease asked of YouTube's hub for a channel's push notifications
	YouTubeWebSubLeaseSeconds int
	// YouTubeWebSubRenewLead is how long before a push subscription expires the worker subscribes again
	YouTubeWebSubRenewLead time.Duration
	// YouTubeNewUploadWindow is how long after it was published an upload that is not imported is marked New
	YouTubeNewUploadWindow time.Duration

	// RepositoryCleanupInterval is how often the cache cleanup worker runs.
	RepositoryCleanupInterval time.Duration
	// RepositoryCleanupVerbose determines if detailed logs should be emitted during repository cleanup operations.
	RepositoryCleanupVerbose bool

	// SSLEnabled indicates if the server should run with SSL/TLS encryption.
	SSLEnabled bool
	// SSLCertPath is the file path to the SSL certificate.
	SSLCertPath string
	// SSLKeyPath is the file path to the SSL private key.
	SSLKeyPath string
	// BindAddress is the specific network interface address the server binds to.
	BindAddress string

	// CollectionRoutes defines the list of category slugs that should be treated as collections.
	CollectionRoutes []string

	// LogVerbosity sets the level of logging detail (e.g., DEBUG, INFO, WARN).
	LogVerbosity string

	// SandboxSecret is the secret key used to authorize access to sandbox features.
	SandboxSecret string

	// ProvisioningSecret is what a host sends in X-Provisioning-Secret when it calls
	// /setup/initialize. When set, every initialize needs it; when unset, a multi-tenant
	// server initializes no tenant but "default". A site that a host set up sends it to that
	// host in turn, at the address in the site's own TRACTSTACK_SAAS_ENDPOINT.
	ProvisioningSecret string

	// SetupCode is the one-time code the installer prints. When it is set and no
	// provisioning secret is, the first-run setup of "default" needs it, once.
	SetupCode string

	// ExposeAnalytics indicates whether analytics data should be exposed via API.
	ExposeAnalytics bool

	// ExtendFileHistorySlots is the max immutable per-file history slots per path (keyed by build stamp).
	ExtendFileHistorySlots int
	// ExtendSiteHistorySlots is the max sealed site design-history points (keyed by rebuild jobId).
	ExtendSiteHistorySlots int
)

func parseCollectionRoutes(value string) []string {
	if value == "" {
		return []string{}
	}
	routes := strings.Split(value, ",")
	for i, route := range routes {
		routes[i] = strings.TrimSpace(route)
	}
	return routes
}

func init() {
	loadEnvFile()
	load()
}

// load reads every setting from the environment. It resets the collected errors and
// known keys, so tests can call it again after changing the environment.
func load() {
	loadErrors = nil
	knownKeys = make(map[string]struct{})

	// Folder location
	homeDir, _ := os.UserHomeDir()
	BackendPath = getEnvString("GO_BACKEND_PATH", filepath.Join(homeDir, "t8k-go-server"))

	// Server Configuration
	Port = getEnvString("PORT", "8080")
	ServerReadTimeout = getEnvDuration("SERVER_READ_TIMEOUT", 30*time.Second)
	ServerWriteTimeout = getEnvDuration("SERVER_WRITE_TIMEOUT", 120*time.Second)
	ServerIdleTimeout = getEnvDuration("SERVER_IDLE_TIMEOUT", 120*time.Second)

	// Multi-tenant Configuration
	EnableMultiTenant = getEnvBool("ENABLE_MULTI_TENANT", false)

	// Shopify service
	ShopifyReconcileInterval = time.Duration(getEnvInt("SHOPIFY_RECONCILE_INTERVAL_HOURS", 48)) * time.Hour
	ShopifyReconcileStartupDelay = time.Duration(getEnvInt("SHOPIFY_RECONCILE_STARTUP_DELAY_MINUTES", 48)) * time.Minute
	ShopifyDataTTL = time.Duration(getEnvInt("SHOPIFY_DATA_TTL", 5)) * time.Minute
	ShopifyRequestTimeout = getEnvDuration("SHOPIFY_REQUEST_TIMEOUT", 30*time.Second)

	// Bunny service
	BunnyRequestTimeout = getEnvDuration("BUNNY_REQUEST_TIMEOUT", 30*time.Second)
	BunnyProbeTimeout = getEnvDuration("BUNNY_PROBE_TIMEOUT", 15*time.Second)
	BunnyUploadSignatureLifetime = time.Duration(getEnvInt("BUNNY_UPLOAD_SIGNATURE_LIFETIME_HOURS", 24)) * time.Hour

	// Video pipeline (upload, encode, transcribe)
	AAITranscriptRequestTimeout = getEnvDuration("AAI_TRANSCRIPT_REQUEST_TIMEOUT", 60*time.Second)
	VideoPipelineTick = getEnvPositiveDuration("VIDEO_PIPELINE_TICK", 60*time.Second)
	VideoPipelineStartupDelay = getEnvDuration("VIDEO_PIPELINE_STARTUP_DELAY", 30*time.Second)
	VideoPipelineBackoffBase = getEnvDuration("VIDEO_PIPELINE_BACKOFF_BASE", 60*time.Second)
	VideoPipelineBackoffCap = getEnvDuration("VIDEO_PIPELINE_BACKOFF_CAP", 30*time.Minute)
	VideoPipelineMaxAttempts = getEnvInt("VIDEO_PIPELINE_MAX_ATTEMPTS", 8)
	VideoPipelineBatchSize = getEnvInt("VIDEO_PIPELINE_BATCH_SIZE", 25)
	BunnyWebhookEventRetention = time.Duration(getEnvInt("BUNNY_WEBHOOK_EVENT_RETENTION_DAYS", 7)) * 24 * time.Hour

	// Memory Management
	MaxTenants = getEnvInt("MAX_TENANTS", 0)
	MaxSessionsPerTenant = getEnvInt("MAX_SESSIONS_PER_TENANT", 1000)

	// Database Pool
	DBMaxOpenConns = getEnvInt("DB_MAX_OPEN_CONNS", 40)
	DBMaxIdleConns = getEnvInt("DB_MAX_IDLE_CONNS", 10)
	DBConnMaxLifetimeMinutes = getEnvInt("DB_CONN_MAX_LIFETIME_MINUTES", 15)
	DBConnMaxIdleMinutes = getEnvInt("DB_CONN_MAX_IDLE_MINUTES", 5)
	SlowQueryThreshold = getEnvDuration("SLOW_QUERY_THRESHOLD", 500*time.Millisecond)

	// Bookings
	BookingHoldTimeout = time.Duration(getEnvInt("BOOKING_HOLD_TIMEOUT_MINUTES", 50)) * time.Minute
	GoogleOAuthRefreshLead = time.Duration(getEnvInt("GOOGLE_OAUTH_REFRESH_LEAD_MINUTES", 10)) * time.Minute
	GoogleOAuthRefreshRetries = getEnvInt("GOOGLE_OAUTH_REFRESH_RETRIES", 3)
	GoogleOAuthRefreshBackoffBase = getEnvDuration("GOOGLE_OAUTH_REFRESH_BACKOFF_BASE", 2*time.Second)
	GoogleOAuthRefreshBackoffMax = getEnvDuration("GOOGLE_OAUTH_REFRESH_BACKOFF_MAX", 30*time.Second)
	GoogleOAuthHTTPTimeout = getEnvDuration("GOOGLE_OAUTH_HTTP_TIMEOUT", 15*time.Second)
	GoogleCalendarHTTPTimeout = getEnvDuration("GOOGLE_CALENDAR_HTTP_TIMEOUT", 20*time.Second)
	GoogleOAuthStateTTL = time.Duration(getEnvInt("GOOGLE_OAUTH_STATE_TTL_MINUTES", 10)) * time.Minute

	// YouTube service
	YouTubeRequestTimeout = getEnvDuration("YOUTUBE_REQUEST_TIMEOUT", 30*time.Second)
	YouTubeReconcileInterval = time.Duration(getEnvInt("YOUTUBE_RECONCILE_INTERVAL_HOURS", 6)) * time.Hour
	YouTubeReconcileStartupDelay = time.Duration(getEnvInt("YOUTUBE_RECONCILE_STARTUP_DELAY_MINUTES", 10)) * time.Minute
	YouTubeUploadsIndexTTL = time.Duration(getEnvInt("YOUTUBE_UPLOADS_INDEX_TTL_MINUTES", 10)) * time.Minute
	YouTubeRevokedPurgeAfter = time.Duration(getEnvInt("YOUTUBE_REVOKED_PURGE_DAYS", 30)) * 24 * time.Hour
	YouTubeBroadcastPollInterval = getEnvPositiveDuration("YOUTUBE_BROADCAST_POLL_INTERVAL", 60*time.Second)
	YouTubeBroadcastFreshFor = getEnvDuration("YOUTUBE_BROADCAST_FRESH_FOR", 3*time.Minute)
	YouTubeWebSubLeaseSeconds = getEnvInt("YOUTUBE_WEBSUB_LEASE_SECONDS", 432000)
	YouTubeWebSubRenewLead = time.Duration(getEnvInt("YOUTUBE_WEBSUB_RENEW_LEAD_HOURS", 48)) * time.Hour
	YouTubeNewUploadWindow = time.Duration(getEnvInt("YOUTUBE_NEW_UPLOAD_DAYS", 7)) * 24 * time.Hour

	// SSE Configuration
	SSEConnectionTimeoutMinutes = getEnvPositiveInt("SSE_CONNECTION_TIMEOUT_MINUTES", 30)
	SSEHeartbeatIntervalSeconds = getEnvPositiveInt("SSE_HEARTBEAT_INTERVAL_SECONDS", 30)

	// TTL Configuration
	ContentCacheTTL = time.Duration(getEnvInt("CONTENT_CACHE_TTL_HOURS", 24)) * time.Hour
	UserStateTTL = time.Duration(getEnvInt("USER_STATE_TTL_HOURS", 168)) * time.Hour
	HTMLChunkTTL = time.Duration(getEnvInt("HTML_CHUNK_TTL_HOURS", 1)) * time.Hour
	AnalyticsBinTTL = time.Duration(getEnvInt("ANALYTICS_BIN_TTL_DAYS", 28)) * 24 * time.Hour
	CurrentHourTTL = time.Duration(getEnvInt("CURRENT_HOUR_TTL_MINUTES", 5)) * time.Minute

	// Cleanup Intervals
	RepositoryCleanupInterval = time.Duration(getEnvPositiveInt("REPOSITORY_CLEANUP_INTERVAL", 30)) * time.Minute
	RepositoryCleanupVerbose = getEnvBool("REPOSITORY_CLEANUP_VERBOSE", false)

	// SSL Configuration
	SSLEnabled = getEnvBool("SSL_ENABLED", false)
	SSLCertPath = getEnvString("SSL_CERT_PATH", "")
	SSLKeyPath = getEnvString("SSL_KEY_PATH", "")
	BindAddress = getEnvString("BIND_ADDRESS", "127.0.0.1")

	// Collection Configuration
	CollectionRoutes = parseCollectionRoutes(getEnvString("COLLECTION_ROUTES", ""))

	// Logging Configuration
	LogVerbosity = getEnvString("LOG_VERBOSITY", "WARN")

	// Sandbox Access
	SandboxSecret = getEnvString("SANDBOX_SECRET", "")

	// Tenant provisioning (SaaS node)
	ProvisioningSecret = getEnvString("PROVISIONING_SECRET", "")
	SetupCode = getEnvString("SETUP_CODE", "")

	// Analytics Configuration
	ExposeAnalytics = getEnvBool("EXPOSE_ANALYTICS", false)

	// Extend design history
	ExtendFileHistorySlots = getEnvInt("EXTEND_FILE_HISTORY_SLOTS", 3)
	if ExtendFileHistorySlots < 1 {
		ExtendFileHistorySlots = 1
	}
	ExtendSiteHistorySlots = getEnvInt("EXTEND_SITE_HISTORY_SLOTS", 3)
	if ExtendSiteHistorySlots < 1 {
		ExtendSiteHistorySlots = 1
	}
}

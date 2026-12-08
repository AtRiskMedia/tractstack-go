// Package fts provides application-level services that orchestrate
// business logic and coordinate between repositories and domain entities.
package fts

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/rendering"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/observability/logging"
)

// Service provides methods to interact with the Full-Text Search (FTS5) virtual tables.
// It is designed to be called from within existing database transactions in the repository layer.
type Service struct {
	logger *logging.ChanneledLogger
}

// NewService creates a new FTS service.
func NewService(logger *logging.ChanneledLogger) *Service {
	return &Service{
		logger: logger,
	}
}

// Stop words to filter out during indexing - common words that don't add search value
var stopWords = map[string]bool{
	// Articles, prepositions, conjunctions
	"a": true, "an": true, "and": true, "are": true, "as": true, "at": true,
	"be": true, "by": true, "for": true, "from": true, "has": true, "he": true,
	"in": true, "is": true, "it": true, "its": true, "of": true, "on": true,
	"that": true, "the": true, "to": true, "was": true, "were": true, "will": true,
	"with": true, "but": true, "if": true, "or": true, "because": true, "until": true,
	"while": true, "about": true, "against": true, "between": true, "into": true,
	"through": true, "during": true, "before": true, "after": true, "above": true,
	"below": true, "up": true, "down": true, "out": true, "off": true, "over": true,
	"under": true, "again": true, "further": true, "then": true, "once": true,

	// Pronouns
	"i": true, "me": true, "my": true, "myself": true, "we": true, "our": true,
	"ours": true, "ourselves": true, "you": true, "your": true, "yours": true,
	"yourself": true, "yourselves": true, "him": true, "his": true, "himself": true,
	"she": true, "her": true, "hers": true, "herself": true, "itself": true,
	"they": true, "them": true, "their": true, "theirs": true, "themselves": true,

	// Question words
	"what": true, "which": true, "who": true, "whom": true, "where": true,
	"when": true, "why": true, "how": true,

	// Demonstratives
	"this": true, "these": true, "those": true,

	// Common verbs
	"am": true, "been": true, "being": true, "have": true, "had": true,
	"having": true, "do": true, "does": true, "did": true, "doing": true,

	// Common modal and auxiliary verbs
	"not": true, "no": true, "nor": true, "very": true, "can": true,
	"could": true, "should": true, "would": true, "may": true, "might": true,
	"must": true, "shall": true,

	// Common short words that add noise
	"all": true, "any": true, "both": true, "each": true, "few": true, "more": true,
	"most": true, "other": true, "some": true, "such": true, "only": true, "own": true,
	"same": true, "so": true, "than": true, "too": true, "way": true, "well": true,
}

// Regex patterns for content sanitization
var (
	// markdownRegex strips markdown formatting while preserving word boundaries
	markdownRegex = regexp.MustCompile("(?m)`{3,}.*?`{3,}|`[^`]+`|" + // Code blocks and inline code
		"#{1,6} |" + // Headers
		"\\*\\*|__|\\*|_|~~|" + // Bold, italic, strikethrough
		"!\\[[^\\]]*\\]\\([^\\)]+\\)|" + // Images
		"^\\s*[-*+] |^\\s*[0-9]+\\. ") // List items

	// linkRegex finds a markdown link, whose text stays. It runs after markdownRegex, which
	// removes images
	linkRegex = regexp.MustCompile(`\[([^\]]+)\]\([^\)]+\)`)

	// htmlTagRegex removes any HTML tags that might be present
	htmlTagRegex = regexp.MustCompile(`<[^>]*>`)

	// urlRegex removes URLs
	urlRegex = regexp.MustCompile(`https?://[^\s]+`)
)

// Limits of a word the index holds.
const (
	minWordBytes   = 3  // 3 Latin letters; one or two letters of a script with longer encodings
	maxWordLetters = 50 // longer runs are malformed content
)

// splitWords lower-cases text and cuts it into runs of letters, marks and digits.
func splitWords(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsMark(r) && !unicode.IsNumber(r)
	})
}

// indexable reports whether the index holds word. Queries ask it too: a word the index
// never holds must not be required of a match.
func indexable(word string) bool {
	if len(word) < minWordBytes || utf8.RuneCountInString(word) > maxWordLetters || stopWords[word] {
		return false
	}
	first, _ := utf8.DecodeRuneInString(word)
	return strings.TrimFunc(word, unicode.IsNumber) != "" && strings.Trim(word, string(first)) != ""
}

// SearchText returns the words of content that the index holds, or "" when there is none.
func SearchText(content string) string {
	text := urlRegex.ReplaceAllString(content, " ")
	text = htmlTagRegex.ReplaceAllString(text, " ")
	text = markdownRegex.ReplaceAllString(text, " ")
	text = linkRegex.ReplaceAllString(text, " $1 ")
	return strings.Join(slices.DeleteFunc(splitWords(text), func(word string) bool { return !indexable(word) }), " ")
}

// maxQueryLetters bounds the text a search reads. The cost of an FTS5 query grows with the
// square of its words, and a request can carry a megabyte of them.
const maxQueryLetters = 100

// LimitQuery cuts what a visitor typed to its first maxQueryLetters characters.
func LimitQuery(input string) string {
	if letters := []rune(input); len(letters) > maxQueryLetters {
		return string(letters[:maxQueryLetters])
	}
	return input
}

// BuildMatchQuery turns what a visitor typed into an FTS5 query that cannot fail to parse:
// every word quoted, all of them required, the last one a prefix because it may still be
// being typed. Words the index never holds are left out. When only such words were typed
// the last one is kept as a prefix ("the" may become "theme"). "" means nothing to search.
func BuildMatchQuery(input string) string {
	words := splitWords(LimitQuery(input))
	if len(words) == 0 {
		return ""
	}
	last := words[len(words)-1]
	var terms []string
	for _, word := range words {
		if indexable(word) {
			terms = append(terms, `"`+word+`"`)
		}
	}
	switch {
	case indexable(last):
		terms[len(terms)-1] += "*"
	case len(terms) == 0 && len(last) >= minWordBytes:
		terms = []string{`"` + last + `"*`}
	}
	return strings.Join(terms, " ")
}

// PaneText returns the text a visitor reads in a pane: the text of its HTML for a creative
// pane, else its markdown.
func PaneText(optionsPayload map[string]any, markdownBody string) string {
	stored, ok := optionsPayload["htmlAst"]
	if !ok {
		return markdownBody
	}
	var ast rendering.HTMLAST
	data, _ := json.Marshal(stored)
	if err := json.Unmarshal(data, &ast); err != nil {
		return markdownBody
	}
	var sb strings.Builder
	for _, node := range ast.Tree {
		extractText(&sb, node)
	}
	return sb.String()
}

func extractText(sb *strings.Builder, node rendering.HTMLASTNode) {
	switch node.Tag {
	case "text":
		sb.WriteString(node.Text)
		sb.WriteString(" ")
	case "style", "script":
	default:
		for _, child := range node.Children {
			extractText(sb, child)
		}
	}
}

// ResourceBodyText returns the body of a resource, stored as a string or a list of strings.
func ResourceBodyText(optionsPayload map[string]any) string {
	switch body := optionsPayload["body"].(type) {
	case string:
		return body
	case []any:
		var parts []string
		for _, part := range body {
			if text, ok := part.(string); ok {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, " ")
	}
	return ""
}

// searchTable is one FTS5 table: the id of an item and its words.
type searchTable struct{ name, idColumn string }

var (
	paneTable     = searchTable{"pane_content_fts", "pane_id"}
	pageTable     = searchTable{"storyfragment_metadata_fts", "storyfragment_id"}
	resourceTable = searchTable{"resource_body_fts", "resource_id"}
)

// item is a piece of content to index.
type item struct{ id, content string }

// insertBatch is how many rows one INSERT writes. On Turso every statement is a round trip
// and a transaction must end within 5 seconds.
const insertBatch = 100

// insert writes one row per item that has a word to index, and returns how many it wrote.
func (t searchTable) insert(ctx context.Context, tx *sql.Tx, items ...item) (int, error) {
	var args []any
	for _, i := range items {
		if text := SearchText(i.content); text != "" {
			args = append(args, i.id, text)
		}
	}
	for batch := range slices.Chunk(args, 2*insertBatch) {
		query := `INSERT INTO ` + t.name + ` (` + t.idColumn + `, content) VALUES (?, ?)` + strings.Repeat(`, (?, ?)`, len(batch)/2-1)
		if _, err := tx.ExecContext(ctx, query, batch...); err != nil {
			return 0, fmt.Errorf("failed to insert into %s: %w", t.name, err)
		}
	}
	return len(args) / 2, nil
}

// replaceRow makes content the only row of id, or removes the row when no word of content
// is indexed. FTS5 has no unique ids, so the old row is deleted first.
func (s *Service) replaceRow(ctx context.Context, tx *sql.Tx, table searchTable, id, content string) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM `+table.name+` WHERE `+table.idColumn+` = ?`, id)
	if err == nil {
		_, err = table.insert(ctx, tx, item{id, content})
	}
	if err != nil {
		s.logger.Database().Error("Failed to replace a search row", "error", err, "table", table.name, "id", id)
		return fmt.Errorf("failed to replace the %s row of %s: %w", table.name, id, err)
	}
	return nil
}

// IndexPaneContent makes content the search row of a pane.
func (s *Service) IndexPaneContent(ctx context.Context, tx *sql.Tx, paneID, content string) error {
	return s.replaceRow(ctx, tx, paneTable, paneID, content)
}

// DeletePaneContents removes the search rows of panes.
func (s *Service) DeletePaneContents(ctx context.Context, tx *sql.Tx, paneIDs []string) error {
	if len(paneIDs) == 0 {
		return nil
	}
	args := make([]any, len(paneIDs))
	for i, id := range paneIDs {
		args[i] = id
	}
	query := `DELETE FROM ` + paneTable.name + ` WHERE ` + paneTable.idColumn + ` IN (?` + strings.Repeat(`, ?`, len(args)-1) + `)`
	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("failed to delete from %s: %w", paneTable.name, err)
	}
	return nil
}

// IndexStoryFragmentMetadata makes the title and description the search row of a page.
func (s *Service) IndexStoryFragmentMetadata(ctx context.Context, tx *sql.Tx, sfID, title, description string) error {
	return s.replaceRow(ctx, tx, pageTable, sfID, pageText(title, description))
}

func pageText(title, description string) string { return title + " " + description }

// IndexResourceBody makes the body the search row of a resource.
func (s *Service) IndexResourceBody(ctx context.Context, tx *sql.Tx, resourceID, bodyContent string) error {
	return s.replaceRow(ctx, tx, resourceTable, resourceID, bodyContent)
}

// DeleteResourceBody removes a resource's search row.
func (s *Service) DeleteResourceBody(ctx context.Context, tx *sql.Tx, resourceID string) error {
	return s.replaceRow(ctx, tx, resourceTable, resourceID, "")
}

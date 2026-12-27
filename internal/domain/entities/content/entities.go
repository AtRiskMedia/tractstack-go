// Package content defines the application's core content-related domain entities.
package content

import (
	"encoding/json"
	"fmt"
	"regexp"
	"time"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/rendering"
)

// TractStackNode represents the core structure of a TractStack content node, containing metadata like ID, title, and type.
type TractStackNode struct {
	ID              string  `json:"id"`
	Title           string  `json:"title"`
	NodeType        string  `json:"nodeType"`
	Slug            string  `json:"slug"`
	SocialImagePath *string `json:"socialImagePath,omitempty"`
}

// StoryFragmentNode represents a story fragment content node, linking menus and panes.
type StoryFragmentNode struct {
	ID               string            `json:"id"`
	Title            string            `json:"title"`
	NodeType         string            `json:"nodeType"`
	Slug             string            `json:"slug"`
	TractStackID     string            `json:"tractStackId"`
	MenuID           *string           `json:"menuId,omitempty"`
	Menu             *MenuNode         `json:"menu,omitempty"`
	PaneIDs          []string          `json:"paneIds"`
	TailwindBgColour *string           `json:"tailwindBgColour,omitempty"`
	SocialImagePath  *string           `json:"socialImagePath,omitempty"`
	CodeHookTargets  map[string]string `json:"codeHookTargets,omitempty"`
	IsHome           bool              `json:"isHome"`
	// IsPublished is false for a draft, which only a signed-in admin or editor may
	// see. It is read-only here: a page is made a draft, and only SetPublished
	// changes that. What a save sends is ignored.
	IsPublished bool       `json:"isPublished"`
	Created     time.Time  `json:"created"`
	Changed     *time.Time `json:"changed,omitempty"`
	// Meta is the page's rows of storyfragment_meta, by key; each value is JSON.
	// A page with no rows has no Meta. On a save it holds only the keys to
	// change: a JSON null deletes the key, and a key that is not there is left
	// as stored.
	Meta map[string]json.RawMessage `json:"meta,omitempty"`
}

// Page meta keys.
const (
	// MetaKeyStriping holds {"colours": [first, second]}; present means striping is on.
	MetaKeyStriping = "striping"
	// MetaKeyStory holds the page record of a page made from a video's moments:
	// the video, the recipe and what each pane was written from.
	MetaKeyStory = "story"
	// MetaKeyLook holds the look a page was drafted in: its idea, colours and rules.
	MetaKeyLook = "look"
)

// privateMetaKeys are the page meta keys only a signed-in admin or editor is
// sent. A story record names its video and holds the prompt edits of its
// panes; the public page needs neither. Striping is not private: the public
// page is drawn from it.
var privateMetaKeys = map[string]bool{
	MetaKeyStory: true,
	MetaKeyLook:  true,
}

// ForPublic returns the page as a request with no admin or editor sign-in may
// see it: without its private meta keys. The page itself is not changed (it
// may be the cached node); a page with no private key is returned as it is.
func (n *StoryFragmentNode) ForPublic() *StoryFragmentNode {
	if n == nil {
		return nil
	}
	private := false
	for key := range n.Meta {
		if privateMetaKeys[key] {
			private = true
			break
		}
	}
	if !private {
		return n
	}
	public := *n
	public.Meta = make(map[string]json.RawMessage, len(n.Meta))
	for key, value := range n.Meta {
		if !privateMetaKeys[key] {
			public.Meta[key] = value
		}
	}
	if len(public.Meta) == 0 {
		public.Meta = nil
	}
	return &public
}

// StoryVideoResourceID returns the id of the video resource a page's story
// record names, from the meta sent with a save. ok is false when the save
// stores no story record (the key is not sent, or is deleted).
func StoryVideoResourceID(meta map[string]json.RawMessage) (resourceID string, ok bool, err error) {
	raw, sent := meta[MetaKeyStory]
	if !sent || MetaValueIsNull(raw) {
		return "", false, nil
	}
	var record struct {
		ResourceID string `json:"resourceId"`
	}
	if err := json.Unmarshal(raw, &record); err != nil {
		return "", true, fmt.Errorf("the story record can't be read: %w", err)
	}
	return record.ResourceID, true, nil
}

// Limits of one page meta row.
const (
	MetaKeyMaxLength   = 64
	MetaValueMaxLength = 256 * 1024
)

var metaKeyPattern = regexp.MustCompile(`^[a-z0-9-]+$`)

// MetaValueIsNull reports whether a meta value sent with a save is a JSON
// null, which deletes its key.
func MetaValueIsNull(value json.RawMessage) bool {
	return len(value) == 0 || string(value) == "null"
}

// ValidateMeta checks the meta sent with a page save: each key is 1 to
// MetaKeyMaxLength lowercase letters, digits and hyphens, and each value is
// JSON of at most MetaValueMaxLength bytes.
func ValidateMeta(meta map[string]json.RawMessage) error {
	for key, value := range meta {
		if len(key) == 0 || len(key) > MetaKeyMaxLength || !metaKeyPattern.MatchString(key) {
			return fmt.Errorf("the meta key %q must be 1 to %d lowercase letters, digits and hyphens", key, MetaKeyMaxLength)
		}
		if MetaValueIsNull(value) {
			continue
		}
		if len(value) > MetaValueMaxLength {
			return fmt.Errorf("the meta value of %q is larger than %d bytes", key, MetaValueMaxLength)
		}
		if !json.Valid(value) {
			return fmt.Errorf("the meta value of %q is not JSON", key)
		}
	}
	return nil
}

// StoryFragmentCompletePayload represents the full payload for a story fragment, including associated topics and descriptions.
type StoryFragmentCompletePayload struct {
	StoryFragmentNode
	Topics      []string `json:"topics,omitempty"`
	Description *string  `json:"description,omitempty"`
}

// SEOUpdate is what the narrow save of a page's or a context page's search and
// share details may change, and nothing else: a field that is not sent is left
// as it is. It never touches a page's panes, menu, colour, title or slug.
type SEOUpdate struct {
	// Description replaces the description; "" clears it.
	Description *string `json:"description,omitempty"`
	// Topics replaces the page's topics; an empty list clears them. A context
	// page has no topics: sending them for one is refused.
	Topics *[]string `json:"topics,omitempty"`
	// SocialImagePath replaces the social image; "" clears it.
	SocialImagePath *string `json:"socialImagePath,omitempty"`
}

// Empty reports an update that changes nothing.
func (u SEOUpdate) Empty() bool {
	return u.Description == nil && u.Topics == nil && u.SocialImagePath == nil
}

// descriptionMaxLength is the longest description stored. The editor's own
// field stops far short of it.
const descriptionMaxLength = 1000

// Valid reports whether the update may be stored.
func (u SEOUpdate) Valid() error {
	if u.Empty() {
		return fmt.Errorf("nothing to save: send description, topics or socialImagePath")
	}
	if u.Description != nil && len(*u.Description) > descriptionMaxLength {
		return fmt.Errorf("the description is longer than %d characters", descriptionMaxLength)
	}
	if u.Topics != nil {
		if len(*u.Topics) > 50 {
			return fmt.Errorf("more than 50 topics")
		}
		for _, topic := range *u.Topics {
			if len(topic) == 0 || len(topic) > 100 {
				return fmt.Errorf("a topic is empty or longer than 100 characters")
			}
		}
	}
	return nil
}

// PaneNode represents a reusable content pane, containing HTML AST, styles, and belief logic.
type PaneNode struct {
	ID              string              `json:"id"`
	Title           string              `json:"title"`
	NodeType        string              `json:"nodeType"`
	Slug            string              `json:"slug"`
	IsContextPane   bool                `json:"isContextPane"`
	IsDecorative    bool                `json:"isDecorative"`
	OptionsPayload  map[string]any      `json:"optionsPayload,omitempty"`
	BgColour        *string             `json:"bgColour,omitempty"`
	CodeHookTarget  *string             `json:"codeHookTarget,omitempty"`
	CodeHookPayload map[string]string   `json:"codeHookPayload,omitempty"`
	HTMLAST         *rendering.HTMLAST  `json:"htmlAst,omitempty"`
	HeldBeliefs     map[string][]string `json:"heldBeliefs,omitempty"`
	WithheldBeliefs map[string][]string `json:"withheldBeliefs,omitempty"`
	MarkdownBody    *string             `json:"markdownBody,omitempty"`
	MarkdownID      *string             `json:"markdownId,omitempty"`
	Created         time.Time           `json:"created"`
	Changed         *time.Time          `json:"changed,omitempty"`
	// Meta is the pane's rows of pane_meta, by key; each value is JSON. It is
	// private: no repository read fills it, so no cached pane and none of the
	// public pane reads can carry it. Only the two payloads the editor loads
	// set it, on their own copy of the pane, for a signed-in admin or editor
	// (handlers.panesFor).
	Meta map[string]json.RawMessage `json:"meta,omitempty"`
}

// PaneMetaKeyMade is the pane meta key that holds the record of what made a
// pane: a short history, newest first, of the editor steps that wrote it, with
// the model each used. The editor writes it; the backend stores it as it comes.
const PaneMetaKeyMade = "made"

// PaneMetaKeyBrief is the pane meta key that holds what a section was drafted from: its
// part of the plan, its facts, and what has been asked since.
const PaneMetaKeyBrief = "brief"

// paneMetaMaxBytes is the most one pane meta value may hold. The record of what
// made a pane is at most ten short entries.
const paneMetaMaxBytes = 16 * 1024

// ValidPaneMeta reports whether the meta sent with a pane save may be stored:
// only known keys, each a JSON value of a sane size (null deletes the key).
func ValidPaneMeta(meta map[string]json.RawMessage) error {
	for key, value := range meta {
		if key != PaneMetaKeyMade && key != PaneMetaKeyBrief {
			return fmt.Errorf("unknown pane meta key %q", key)
		}
		if len(value) > paneMetaMaxBytes {
			return fmt.Errorf("pane meta %q is %d bytes, more than %d", key, len(value), paneMetaMaxBytes)
		}
		if !json.Valid(value) {
			return fmt.Errorf("pane meta %q is not JSON", key)
		}
	}
	return nil
}

// MenuNode represents a navigation menu structure.
type MenuNode struct {
	ID             string      `json:"id"`
	Title          string      `json:"title"`
	NodeType       string      `json:"nodeType"`
	Theme          string      `json:"theme"`
	OptionsPayload []*MenuLink `json:"optionsPayload,omitempty"`
}

// MenuLink represents a single link item within a menu.
type MenuLink struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Featured    bool   `json:"featured"`
	ActionLisp  string `json:"actionLisp"`
}

// ResourceNode represents an external or internal resource reference.
type ResourceNode struct {
	ID             string         `json:"id"`
	Title          string         `json:"title"`
	NodeType       string         `json:"nodeType"`
	Slug           string         `json:"slug"`
	CategorySlug   *string        `json:"categorySlug,omitempty"`
	OneLiner       string         `json:"oneliner"`
	ActionLisp     string         `json:"actionLisp"`
	OptionsPayload map[string]any `json:"optionsPayload"`
}

// BeliefNode represents a belief entity used for personalization logic.
type BeliefNode struct {
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	NodeType     string   `json:"nodeType"`
	Slug         string   `json:"slug"`
	Scale        string   `json:"scale"`
	CustomValues []string `json:"customValues,omitempty"`
}

// EpinetNode represents an Epinet structure for interactive storytelling steps.
type EpinetNode struct {
	ID       string        `json:"id"`
	NodeType string        `json:"nodeType"`
	Title    string        `json:"title"`
	Promoted bool          `json:"promoted"`
	Steps    []*EpinetStep `json:"steps"`
}

// EpinetStep represents a single decision or logic step within an Epinet.
type EpinetStep struct {
	GateType   string   `json:"gateType"`
	Title      string   `json:"title"`
	Values     []string `json:"values"`
	ObjectType *string  `json:"objectType,omitempty"`
	ObjectIDs  []string `json:"objectIds,omitempty"`
	BeliefSlug *string  `json:"beliefSlug,omitempty"`
}

// ImageFileNode represents an uploaded image file with metadata and source sets.
type ImageFileNode struct {
	ID             string  `json:"id"`
	Filename       string  `json:"filename"`
	NodeType       string  `json:"nodeType"`
	AltDescription string  `json:"altDescription"`
	Src            string  `json:"src"`
	SrcSet         *string `json:"srcSet,omitempty"`
	Base64Data     *string `json:"base64Data,omitempty"`
}

// ImpressionNode represents a tracked impression or interaction point.
type ImpressionNode struct {
	ID          string `json:"id"`
	NodeType    string `json:"nodeType"`
	TagName     string `json:"tagName"`
	ParentID    string `json:"parentId"`
	Title       string `json:"title"`
	Body        string `json:"body"`
	ButtonText  string `json:"buttonText"`
	ActionsLisp string `json:"actionsLisp"`
}

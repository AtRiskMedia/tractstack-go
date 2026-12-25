package templates

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
)

// pane_contract.json says what a pane can hold. It is the one place the lists
// below are written; astro-tractstack carries a copy of the same bytes
// (templates/src/constants/paneContract.json), and a test in each repo holds
// the file's digest so the two cannot drift apart unnoticed.
//
//go:embed pane_contract.json
var paneContractJSON []byte

// creativeContract is the "creative" section of pane_contract.json.
type creativeContract struct {
	// EditableTags are the elements whose text the editor can edit.
	EditableTags []string `json:"editableTags"`
	// WrapperTags are renamed to div when HTML enters a pane (in the browser):
	// the policy does not serve them.
	WrapperTags []string `json:"wrapperTags"`
	// VoidTags have no closing tag.
	VoidTags []string `json:"voidTags"`
	// HandleTags are the elements the editor gives a handle: a link, a button,
	// an image.
	HandleTags []string `json:"handleTags"`
	// StoredAttributes are kept in a pane's tree on any element.
	StoredAttributes []string `json:"storedAttributes"`
	// StoredAttributesByTag are kept only on the element named.
	StoredAttributesByTag map[string][]string `json:"storedAttributesByTag"`
	// EditorAttributes are kept in the tree for the editor and never served.
	EditorAttributes []string `json:"editorAttributes"`
	// EditorLinkGuard is what the editor's preview puts on every link so that a
	// click in the editor does not follow it. It is never stored: the editor takes
	// exactly these strings off again before it saves a text edit.
	EditorLinkGuard struct {
		Onclick string `json:"onclick"`
		Style   string `json:"style"`
	} `json:"editorLinkGuard"`
	// IconTags and IconAttributes are what an inline icon is made of.
	IconTags       []string `json:"iconTags"`
	IconAttributes []string `json:"iconAttributes"`
	// AriaAttributes are the WAI-ARIA states and properties. The policy matches
	// attribute names exactly, so each one is listed.
	AriaAttributes []string `json:"ariaAttributes"`
	// LinkSchemes are the schemes an address may have. One with no scheme is a
	// path on this site.
	LinkSchemes []string `json:"linkSchemes"`

	editable, void, editorOnly map[string]bool
}

var creative = mustReadCreativeContract(paneContractJSON)

// standardContract is the "standard" section of pane_contract.json: the tags a
// standard pane is given by the editor's parser. The renderer's own allowlist
// (elements/nodeBasicTag.go) is wider, for content stored before the parser
// existed; a test holds that every tag named here is rendered.
type standardContract struct {
	Tags []string `json:"tags"`
}

func readStandardContract(raw []byte) (*standardContract, error) {
	var file struct {
		Standard *standardContract `json:"standard"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, err
	}
	if file.Standard == nil || len(file.Standard.Tags) == 0 {
		return nil, fmt.Errorf("pane_contract.json: the standard section is missing its tags")
	}
	return file.Standard, nil
}

func mustReadCreativeContract(raw []byte) *creativeContract {
	var file struct {
		Creative *creativeContract `json:"creative"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		panic(fmt.Sprintf("pane_contract.json: %v", err))
	}
	c := file.Creative
	if c == nil || len(c.EditableTags) == 0 || len(c.VoidTags) == 0 || len(c.HandleTags) == 0 ||
		len(c.StoredAttributes) == 0 || len(c.IconTags) == 0 || len(c.IconAttributes) == 0 ||
		len(c.AriaAttributes) == 0 || len(c.LinkSchemes) == 0 ||
		c.EditorLinkGuard.Onclick == "" || c.EditorLinkGuard.Style == "" {
		panic("pane_contract.json: the creative section is missing a list")
	}
	c.editable = setOf(c.EditableTags)
	c.void = setOf(c.VoidTags)
	c.editorOnly = setOf(c.EditorAttributes)
	return c
}

func setOf(names []string) map[string]bool {
	set := make(map[string]bool, len(names))
	for _, name := range names {
		set[strings.ToLower(name)] = true
	}
	return set
}

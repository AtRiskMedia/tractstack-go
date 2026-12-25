package templates

import (
	"encoding/json"
	"fmt"
	"html/template"
	"log"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"github.com/AtRiskMedia/tractstack-go/internal/domain/entities/rendering"
	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/lisp"
	"github.com/microcosm-cc/bluemonday"
)

var playIconSVG = `<svg viewBox="0 0 459 459" xmlns="http://www.w3.org/2000/svg" preserveAspectRatio="xMidYMid meet" class="inline-block" style="height:1em; margin-left: 0.25em;"><path d="M229.5,0C102.751,0,0,102.751,0,229.5S102.751,459,229.5,459S459,356.249,459,229.5S356.249,0,229.5,0z M310.292,239.651 l-111.764,76.084c-3.761,2.56-8.63,2.831-12.652,0.704c-4.022-2.128-6.538-6.305-6.538-10.855V153.416 c0-4.55,2.516-8.727,6.538-10.855c4.022-2.127,8.891-1.857,12.652,0.704l111.764,76.084c3.359,2.287,5.37,6.087,5.37,10.151 C315.662,233.564,313.652,237.364,310.292,239.651z" fill="currentColor"></path></svg>`

// HastRenderer handles the rendering of an HTML Abstract Syntax Tree (HAST) into a string.
type HastRenderer struct {
	ctx *rendering.RenderContext
}

// Render traverses the HAST and produces the final sanitized HTML string.
func (hr *HastRenderer) Render(ast *rendering.HTMLAST) string {
	var sb strings.Builder

	// A pane's CSS is served for that pane alone: it is rewritten for a wrapper that
	// only this pane has (see css_scope.go). The wrapper is written here, outside the
	// policy, which would strip it. A pane whose CSS cannot be read to its end is
	// served as it always was, unscoped.
	scopeClass := ""
	if ast.CSS != "" && (hr.ctx == nil || !hr.ctx.IsEditorPreview) {
		css := ast.CSS
		if hr.ctx != nil {
			if token := ScopeToken(hr.ctx.ContainingPaneID); token != "" {
				if scoped, ok := ScopeCSS(css, token); ok {
					css = scoped
					scopeClass = ScopeClass(token)
				} else {
					log.Printf("WARN: creative pane %q: its CSS could not be scoped and is served as stored", hr.ctx.ContainingPaneID)
				}
			}
		}
		sb.WriteString("<style>")
		// "</" cannot close the style element once written as "<\/", which CSS reads the same.
		sb.WriteString(strings.ReplaceAll(css, "</", `<\/`))
		sb.WriteString("</style>")
	}

	body := hr.policy().Sanitize(hr.renderBody(ast.Tree))
	if scopeClass != "" {
		sb.WriteString(`<div class="`)
		sb.WriteString(scopeClass)
		sb.WriteString(`">`)
		sb.WriteString(body)
		sb.WriteString("</div>")
	} else {
		sb.WriteString(body)
	}

	return sb.String()
}

// renderBody writes the tree as HTML, before the policy has read it.
func (hr *HastRenderer) renderBody(tree []rendering.HTMLASTNode) string {
	var bodySb strings.Builder
	for _, node := range tree {
		hr.renderNode(&bodySb, node)
	}
	return bodySb.String()
}

// policy is the sanitizer every creative pane is served through.
func (hr *HastRenderer) policy() *bluemonday.Policy {
	p := bluemonday.UGCPolicy()
	p.AllowDataURIImages()
	p.AllowRelativeURLs(true)
	// The UGC policy marks every link nofollow; only a link that names a host keeps it.
	p.RequireNoFollowOnLinks(false)
	p.RequireNoFollowOnFullyQualifiedLinks(true)
	p.AllowAttrs("class", "style", "id", "data-callback", "data-bunny-payload", "data-external").Globally()
	p.AllowAttrs(creative.AriaAttributes...).Globally()
	p.AllowAttrs("role").Matching(bluemonday.SpaceSeparatedTokens).Globally()
	// The UGC policy keeps alt only when it is letters, digits and a few marks; alt is free text.
	p.AllowAttrs("alt").OnElements("img")
	// The policy does not read the URLs in srcset; renderNode only writes one that isSafeSrcset passed.
	p.AllowAttrs("srcset").OnElements("img")

	// Feature Parity: Allow HTMX and interactive attributes
	p.AllowAttrs("hx-post", "hx-trigger", "hx-swap", "hx-vals", "onclick", "target", "rel").Globally()
	p.AllowElements("button")
	// An inline icon.
	p.AllowElements(creative.IconTags...)
	p.AllowAttrs(creative.IconAttributes...).OnElements(creative.IconTags...)
	// The UGC policy serves http, https and mailto; the contract adds tel.
	p.AllowURLSchemes(creative.LinkSchemes...)

	if hr.ctx != nil && hr.ctx.IsEditorPreview {
		p.AllowAttrs("data-ast-id", "contenteditable").Globally()
		p.AllowAttrs(creative.EditorAttributes...).Globally()
	}
	return p
}

func isEditableTag(tag string) bool {
	return creative.editable[tag]
}

var (
	plainTagName     = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]*$`)
	plainAttrName    = regexp.MustCompile(`^[A-Za-z_:][A-Za-z0-9_:-]*$`)
	srcsetDescriptor = regexp.MustCompile(`^(\d+w|\d+(\.\d+)?x)$`)
	// A link that stays on this site: a path (not "//" or "/\"), a fragment, a query,
	// a relative slug, or mailto/tel.
	internalHref = regexp.MustCompile(`^(/([^/\\]|$)|[#?]|[a-z0-9-]+(/|$)|(?i:mailto|tel):)`)
)

// needsNoFollow reports a link the policy may not see as external: anything but a plain
// link on this site. The policy itself marks only links whose URL names a host, which
// "/\evil.com" or "https:evil.com" do not, though browsers open them on another site.
func needsNoFollow(href string) bool {
	return strings.ContainsFunc(href, unicode.IsControl) || !internalHref.MatchString(href)
}

// isAuthorScriptAttr reports an event handler or htmx attribute. The editor never
// writes these; the only ones allowed out are those renderNode builds from data-callback.
func isAuthorScriptAttr(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasPrefix(lower, "on") || strings.HasPrefix(lower, "hx-")
}

// isSafeSrcset reports whether every image candidate in a srcset value is a relative
// or http(s) URL followed by at most one width or density descriptor. A URL that
// holds a comma is read as two candidates, so it can fail but never pass unchecked.
func isSafeSrcset(value string) bool {
	for _, candidate := range strings.Split(value, ",") {
		fields := strings.Fields(candidate)
		if len(fields) == 0 || len(fields) > 2 {
			return false
		}
		u, err := url.Parse(fields[0])
		if err != nil || (u.Scheme != "" && u.Scheme != "http" && u.Scheme != "https") {
			return false
		}
		if len(fields) == 2 && !srcsetDescriptor.MatchString(fields[1]) {
			return false
		}
	}
	return true
}

func (hr *HastRenderer) renderNode(sb *strings.Builder, node rendering.HTMLASTNode) {
	if node.Tag == "text" {
		sb.WriteString(template.HTMLEscapeString(node.Text))
		return
	}

	// A tag that is not a plain name would carry attributes of its own past the policy.
	if !plainTagName.MatchString(node.Tag) {
		return
	}

	sb.WriteString("<")
	sb.WriteString(node.Tag)

	// Determine if we should apply interactive logic (Not in Editor Preview)
	shouldApplyInteractions := hr.ctx == nil || !hr.ctx.IsEditorPreview

	// Helpers for processing
	var buttonParsedAction *lisp.ParsedAction
	isExternalLink := false
	hasTarget := false

	if _, ok := node.Attrs["target"]; ok {
		hasTarget = true
	}

	noFollow := false
	if href, ok := node.Attrs["href"]; ok && node.Tag == "a" {
		noFollow = needsNoFollow(href)
	}

	// In the editor a link is not to be followed. Its guard goes into the link's
	// one style attribute: a second style attribute would be dropped, and a link
	// with a style of its own would be live in the editor.
	guardLink := !shouldApplyInteractions && node.ID != "" && node.Tag == "a"
	guardWritten := false

	for k, v := range node.Attrs {
		if !plainAttrName.MatchString(k) || isAuthorScriptAttr(k) {
			continue
		}
		if strings.EqualFold(k, "srcset") && !isSafeSrcset(v) {
			continue
		}
		if guardLink && strings.EqualFold(k, "style") {
			if guardWritten {
				continue
			}
			v = joinStyle(v, creative.EditorLinkGuard.Style)
			guardWritten = true
		}
		if noFollow && strings.EqualFold(k, "rel") {
			if !strings.Contains(v, "nofollow") {
				v += " nofollow"
			}
			noFollow = false
		}
		sb.WriteString(" ")
		sb.WriteString(k)
		sb.WriteString("=\"")
		sb.WriteString(template.HTMLEscapeString(v))
		sb.WriteString("\"")
	}
	if noFollow {
		sb.WriteString(` rel="nofollow"`)
	}

	// Logic for Interactive Elements
	if shouldApplyInteractions {
		paneID := ""
		if hr.ctx != nil {
			paneID = hr.ctx.ContainingPaneID
		}

		switch node.Tag {
		case "button":
			if payload, ok := node.Attrs["data-callback"]; ok && payload != "" {
				parsed := lisp.Parse(payload, paneID, "")
				buttonParsedAction = parsed // Save for icon rendering later

				if parsed.IsValid {
					if parsed.IsClientSideEvent {
						payloadBytes, _ := json.Marshal(parsed.ClientSidePayload)
						onclickVal := fmt.Sprintf(`document.dispatchEvent(new CustomEvent('%s', { bubbles: true, detail: %s }))`, parsed.ClientSideEventName, string(payloadBytes))
						fmt.Fprintf(sb, ` onclick="%s"`, template.HTMLEscapeString(onclickVal))
					} else if parsed.HxVals != nil {
						hxValsBytes, _ := json.Marshal(parsed.HxVals)
						sb.WriteString(` hx-post="/api/v1/state" hx-trigger="click" hx-swap="none"`)
						fmt.Fprintf(sb, ` hx-vals='%s'`, template.HTMLEscapeString(string(hxValsBytes)))
					}
				}
			}
		case "a":
			// External Link Attributes
			if val, ok := node.Attrs["data-external"]; ok && val == "true" {
				isExternalLink = true
				if !hasTarget {
					sb.WriteString(` target="_blank"`)
				}
			}

			// Click Tracking Attributes
			if payload, ok := node.Attrs["data-callback"]; ok && payload != "" {
				vals := map[string]string{
					"beliefId":     paneID,
					"beliefType":   "Pane",
					"beliefValue":  "CLICKED",
					"beliefObject": payload,
				}
				valsBytes, _ := json.Marshal(vals)
				sb.WriteString(` hx-post="/api/v1/state" hx-trigger="mousedown" hx-swap="none"`)
				fmt.Fprintf(sb, ` hx-vals='%s'`, template.HTMLEscapeString(string(valsBytes)))
			}
		}
	}

	// Editor Preview Attributes
	if !shouldApplyInteractions && node.ID != "" {
		sb.WriteString(" data-ast-id=\"")
		sb.WriteString(template.HTMLEscapeString(node.ID))
		sb.WriteString("\"")

		if isEditableTag(node.Tag) {
			sb.WriteString(" contenteditable=\"true\"")
		}
		if node.Tag == "button" {
			sb.WriteString(" disabled=\"true\"")
		}
		if node.Tag == "a" {
			fmt.Fprintf(sb, ` onclick="%s"`, template.HTMLEscapeString(creative.EditorLinkGuard.Onclick))
			if !guardWritten {
				fmt.Fprintf(sb, ` style="%s"`, template.HTMLEscapeString(creative.EditorLinkGuard.Style))
			}
		}
	}

	sb.WriteString(">")

	for _, child := range node.Children {
		hr.renderNode(sb, child)
	}

	// Content Injection for Feature Parity
	if shouldApplyInteractions {
		// External Link Icon
		if node.Tag == "a" && isExternalLink {
			sb.WriteString(`<span class="ml-1" aria-label="external link">↗</span>`)
		}
		// Video Play Icon
		if node.Tag == "button" && buttonParsedAction != nil && buttonParsedAction.IsClientSideEvent && buttonParsedAction.ClientSideEventName == "update-video" {
			sb.WriteString(playIconSVG)
		}
	}

	if !isVoidTag(node.Tag) {
		sb.WriteString("</")
		sb.WriteString(node.Tag)
		sb.WriteString(">")
	}
}

// joinStyle puts a declaration after the declarations a style attribute holds.
func joinStyle(style, declaration string) string {
	style = strings.TrimRight(strings.TrimSpace(style), "; ")
	if style == "" {
		return declaration
	}
	return style + "; " + declaration
}

func isVoidTag(tag string) bool {
	return creative.void[tag]
}

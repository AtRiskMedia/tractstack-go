// Package services provides business logic and orchestration for the application.
package services

import (
	"bytes"
	"encoding/json"
	"fmt"
	htmltemplate "html/template"
	"strings"
	texttemplate "text/template"

	"github.com/AtRiskMedia/tractstack-go/internal/infrastructure/email/templates"
)

// BaseBlock is used to unmarshal the generic type field of a polymorphic block
// before deciding how to unmarshal the rest of the raw JSON payload.
type BaseBlock struct {
	Type string `json:"type"`
}

// TextBlock represents a standardized paragraph or heading element.
type TextBlock struct {
	Content string `json:"content"`
	Align   string `json:"align"`
	Color   string `json:"color"`
	IsBold  bool   `json:"isBold"`
}

// ButtonBlock represents a CTA linking to external or dynamic relative URLs.
type ButtonBlock struct {
	Label     string `json:"label"`
	URL       string `json:"url"`
	BgColor   string `json:"bgColor"`
	TextColor string `json:"textColor"`
}

// DividerBlock represents a structural line break.
type DividerBlock struct {
	Color string `json:"color"`
}

// ParseEmailBlocks maps a generic array of json.RawMessage JSON objects
// into strict, compiled Go HTML layout strings.
//
// Data values are plain text, never markup: in text blocks and button labels every
// string value is HTML-escaped and each line break becomes <br> (htmlDataValues), and
// every string value has its braces broken up first, so a value cannot become a
// template action when Compile parses the result again. Button URLs get the plain value.
func ParseEmailBlocks(blocks []json.RawMessage, siteURL string, data map[string]any) (string, error) {
	var builder strings.Builder
	urlData := neutraliseTemplateBraces(data)
	textData := htmlDataValues(urlData)

	for _, rawBlock := range blocks {
		var base BaseBlock
		if err := json.Unmarshal(rawBlock, &base); err != nil {
			return "", fmt.Errorf("failed to parse base block type: %w", err)
		}

		switch base.Type {
		case "text":
			var textBlock TextBlock
			if err := json.Unmarshal(rawBlock, &textBlock); err != nil {
				return "", fmt.Errorf("failed to parse text block: %w", err)
			}
			content, err := renderHTMLFragment("text", textBlock.Content, textData)
			if err != nil {
				// Optional tokens in body blocks are allowed to fail by omission.
				continue
			}
			html := templates.GetParagraphWithOptions(templates.ParagraphProps{
				Text:           content,
				AllowBasicHTML: true,
				Align:          textBlock.Align,
				Color:          textBlock.Color,
				IsBold:         textBlock.IsBold,
				SiteURL:        siteURL,
			})
			builder.WriteString(html)

		case "button":
			var buttonBlock ButtonBlock
			if err := json.Unmarshal(rawBlock, &buttonBlock); err != nil {
				return "", fmt.Errorf("failed to parse button block: %w", err)
			}
			label, err := renderHTMLFragment("button_label", buttonBlock.Label, textData)
			if err != nil {
				continue
			}
			buttonURL, err := renderTemplateFragment("button_url", buttonBlock.URL, urlData)
			if err != nil {
				continue
			}

			html := templates.GetButton(templates.ButtonProps{
				Text:            label,
				URL:             buttonURL,
				BackgroundColor: buttonBlock.BgColor,
				TextColor:       buttonBlock.TextColor,
				SiteURL:         siteURL,
			})
			builder.WriteString(html)

		case "divider":
			var dividerBlock DividerBlock
			if err := json.Unmarshal(rawBlock, &dividerBlock); err != nil {
				return "", fmt.Errorf("failed to parse divider block: %w", err)
			}
			html := templates.GetDivider(dividerBlock.Color)
			builder.WriteString(html)

		default:
			// Unrecognized block types are silently skipped to maintain transactional delivery
			continue
		}
	}

	return builder.String(), nil
}

// neutraliseTemplateBraces returns a copy of data whose string values have "{{" and "}}"
// written as "{ {" and "} }".
func neutraliseTemplateBraces(data map[string]any) map[string]any {
	if data == nil {
		return nil
	}
	out := make(map[string]any, len(data))
	for key, value := range data {
		if text, ok := value.(string); ok {
			text = strings.ReplaceAll(text, "{{", "{ {")
			value = strings.ReplaceAll(text, "}}", "} }")
		}
		out[key] = value
	}
	return out
}

// htmlDataValues returns a copy of data whose string values are HTML-escaped, with each
// line break as <br>, typed as safe HTML so html/template inserts them as they are.
func htmlDataValues(data map[string]any) map[string]any {
	if data == nil {
		return nil
	}
	out := make(map[string]any, len(data))
	for key, value := range data {
		if text, ok := value.(string); ok {
			escaped := htmltemplate.HTMLEscapeString(strings.ReplaceAll(text, "\r\n", "\n"))
			value = htmltemplate.HTML(strings.ReplaceAll(escaped, "\n", "<br>"))
		}
		out[key] = value
	}
	return out
}

// renderHTMLFragment renders a block's text with html/template: the block's own basic
// HTML stays, and any value that is not already escaped (htmlDataValues) is escaped.
func renderHTMLFragment(name, value string, data map[string]any) (string, error) {
	tmpl, err := htmltemplate.New(name).Option("missingkey=error").Parse(value)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	if err := tmpl.Execute(&out, data); err != nil {
		return "", err
	}
	return out.String(), nil
}

// renderTemplateFragment renders a button URL with text/template; GetButton escapes the
// attribute.
func renderTemplateFragment(name, value string, data map[string]any) (string, error) {
	tmpl, err := texttemplate.New(name).Option("missingkey=error").Parse(value)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	if err := tmpl.Execute(&out, data); err != nil {
		return "", err
	}
	return out.String(), nil
}

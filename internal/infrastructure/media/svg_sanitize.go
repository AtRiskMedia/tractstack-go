package media

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// svgAllowedElements are the static SVG elements a sanitised file keeps, by exact
// (case-sensitive) local name. Anything else is dropped with everything inside it.
var svgAllowedElements = map[string]bool{
	"svg": true, "g": true, "defs": true, "symbol": true, "use": true, "view": true,
	"path": true, "rect": true, "circle": true, "ellipse": true, "line": true,
	"polyline": true, "polygon": true, "image": true, "marker": true,
	"text": true, "tspan": true, "textPath": true, "title": true, "desc": true,
	"linearGradient": true, "radialGradient": true, "stop": true,
	"clipPath": true, "mask": true, "pattern": true, "style": true, "filter": true,
	"feBlend": true, "feColorMatrix": true, "feComponentTransfer": true, "feComposite": true,
	"feConvolveMatrix": true, "feDiffuseLighting": true, "feDisplacementMap": true,
	"feDistantLight": true, "feDropShadow": true, "feFlood": true, "feFuncA": true,
	"feFuncB": true, "feFuncG": true, "feFuncR": true, "feGaussianBlur": true,
	"feImage": true, "feMerge": true, "feMergeNode": true, "feMorphology": true,
	"feOffset": true, "fePointLight": true, "feSpecularLighting": true,
	"feSpotLight": true, "feTile": true, "feTurbulence": true,
}

// svgUnwrappedElements are dropped while their children are kept: a link, and the
// switch that design tools wrap around their artwork (its foreignObject branch is
// dropped as an unknown element).
var svgUnwrappedElements = map[string]bool{"a": true, "switch": true}

var (
	svgDataImageHref = regexp.MustCompile(`^data:image/(png|jpeg|gif|webp);base64,[A-Za-z0-9+/=\s]*$`)
	svgSpace         = regexp.MustCompile(`[\s\x00-\x1f]+`)
)

var errSVGRoot = errors.New("svg root element required")

// svgTextEscaper escapes character data and keeps line breaks as written.
var svgTextEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// svgAttrEscaper escapes a double-quoted attribute value; line breaks and tabs become
// character references, which XML parsers would otherwise turn into spaces.
var svgAttrEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;",
	"\n", "&#xA;", "\r", "&#xD;", "\t", "&#x9;")

// SanitizeSVG rewrites an SVG document keeping only static content. It keeps the
// elements in svgAllowedElements (attribute names and their case as written, so
// viewBox survives) and the children of a and switch. It drops script, foreignObject
// and every other element with its content; every on* attribute; any href or
// xlink:href that is not a #fragment or a base64 png, jpeg, gif or webp data URL; any
// attribute or style element whose value holds javascript:, @import or a url() that is
// not a #fragment; comments, processing instructions and DOCTYPE.
func SanitizeSVG(raw []byte) ([]byte, error) {
	decoder := xml.NewDecoder(bytes.NewReader(raw))
	decoder.Strict = false

	var out bytes.Buffer
	var stack []string // what each open input element became: "keep", "unwrap" or "drop"
	dropDepth := 0
	sawRoot := false
	var style *bytes.Buffer // text of the style element being read, if any

	for {
		token, err := decoder.RawToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("parse svg: %w", err)
		}
		switch t := token.(type) {
		case xml.StartElement:
			if dropDepth > 0 {
				dropDepth++
				stack = append(stack, "drop")
				continue
			}
			local := t.Name.Local
			inSVG := t.Name.Space == "" || t.Name.Space == "svg"
			if !sawRoot {
				if local != "svg" || !inSVG {
					return nil, errSVGRoot
				}
				sawRoot = true
			}
			switch {
			case inSVG && svgAllowedElements[local]:
				stack = append(stack, "keep")
				out.WriteString("<" + xmlName(t.Name))
				for _, attr := range t.Attr {
					if keepSVGAttr(attr) {
						out.WriteString(" " + xmlName(attr.Name) + `="` + svgAttrEscaper.Replace(attr.Value) + `"`)
					}
				}
				out.WriteString(">")
				if local == "style" {
					style = &bytes.Buffer{}
				}
			case inSVG && svgUnwrappedElements[local]:
				stack = append(stack, "unwrap")
			default:
				stack = append(stack, "drop")
				dropDepth = 1
			}
		case xml.EndElement:
			if len(stack) == 0 {
				return nil, fmt.Errorf("parse svg: unbalanced end element")
			}
			what := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			switch what {
			case "drop":
				dropDepth--
			case "keep":
				if t.Name.Local == "style" && style != nil {
					if safeSVGValue(style.String()) {
						out.WriteString(svgTextEscaper.Replace(style.String()))
					}
					style = nil
				}
				out.WriteString("</" + xmlName(t.Name) + ">")
			}
		case xml.CharData:
			if dropDepth > 0 || !sawRoot {
				continue
			}
			if style != nil {
				style.Write(t)
				continue
			}
			out.WriteString(svgTextEscaper.Replace(string(t)))
		}
		// Comments, processing instructions and directives (DOCTYPE) are dropped.
	}
	if !sawRoot {
		return nil, errSVGRoot
	}
	if len(stack) != 0 {
		return nil, fmt.Errorf("parse svg: unclosed element")
	}
	return out.Bytes(), nil
}

func xmlName(name xml.Name) string {
	if name.Space == "" {
		return name.Local
	}
	return name.Space + ":" + name.Local
}

func keepSVGAttr(attr xml.Attr) bool {
	if strings.HasPrefix(strings.ToLower(attr.Name.Local), "on") {
		return false
	}
	if attr.Name.Local == "href" {
		value := strings.TrimSpace(attr.Value)
		return strings.HasPrefix(value, "#") || svgDataImageHref.MatchString(value)
	}
	return safeSVGValue(attr.Value)
}

// safeSVGValue reports whether an attribute value or style text holds no script URL,
// no @import and no url() other than a #fragment. A backslash is refused too: CSS
// escapes could spell any of those.
func safeSVGValue(value string) bool {
	if strings.Contains(value, "\\") {
		return false
	}
	normalised := strings.ToLower(svgSpace.ReplaceAllString(value, ""))
	if strings.Contains(normalised, "javascript:") || strings.Contains(normalised, "@import") {
		return false
	}
	for rest := normalised; ; {
		i := strings.Index(rest, "url(")
		if i < 0 {
			return true
		}
		rest = strings.TrimLeft(rest[i+len("url("):], `"'`)
		if !strings.HasPrefix(rest, "#") {
			return false
		}
	}
}

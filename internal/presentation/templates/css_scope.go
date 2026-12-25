package templates

import (
	"fmt"
	"hash/fnv"
	"regexp"
	"strings"
)

// A creative pane's CSS is served in a style block of its own, and a browser reads
// every style block on a page as one sheet. Left as stored, one pane's rules reach
// every other pane and the page around them: a later pane's base rule beats an earlier
// pane's desktop rule for the same hashed class, a pasted "h2 {...}" recolours every
// h2 on the page, and two panes' @keyframes of one name overwrite each other.
//
// ScopeCSS rewrites a pane's CSS so that it applies inside that pane only. The same
// rewrite is done in the editor (astro-tractstack, utils/compositor/scopeCss.ts), and
// both are run against one list of cases (testdata/scope_cases.json there and here).
//
// It reads CSS with a scanner of its own that always moves forward, so no input can
// make it loop, and it changes nothing it does not understand: an unknown at-rule is
// copied as it is.

// scopeMaxNesting is how deep grouping rules may nest before the rest is copied as it is.
const scopeMaxNesting = 32

// groupingAtRules hold rules of their own; the rewrite goes on inside them.
var groupingAtRules = map[string]bool{
	"media": true, "supports": true, "layer": true, "container": true,
	"document": true, "scope": true, "starting-style": true,
}

var (
	scopeAtName      = regexp.MustCompile(`^@(-[a-z]+-)?([a-zA-Z-]+)`)
	scopeRootStart   = regexp.MustCompile(`^(?i:html|body|:root)($|[^A-Za-z0-9_-])`)
	scopeBodyAfter   = regexp.MustCompile(`^\s+(?i:body)($|[^A-Za-z0-9_-])`)
	scopePlainToken  = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	scopeAnimateProp = regexp.MustCompile(`^(?i:(-[a-z]+-)?animation(-name)?)$`)
)

// ScopeToken is the short name a pane's wrapper and its CSS share. It is made from
// the pane's id, which is not always a database id: the check and preview routes
// pass a label. The result is always a plain CSS identifier.
func ScopeToken(paneID string) string {
	if paneID == "" {
		return ""
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(paneID))
	return fmt.Sprintf("%08x", h.Sum32())
}

// ScopeClass is the class the pane's wrapper carries.
func ScopeClass(token string) string {
	return "t8ks-" + token
}

// ScopeCSS returns css rewritten to apply only inside the element with ScopeClass(token):
//   - every selector of every style rule is prefixed, inside grouping rules at any depth;
//   - a selector that names html, body or :root is pointed at the wrapper;
//   - every @keyframes the CSS defines gets the token as a suffix, with its uses in
//     animation and animation-name; a name it does not define is left alone;
//   - @font-face, @property and anything else is copied as it is.
//
// ok is false, and css is returned unchanged, when the CSS cannot be read to its end
// (an unclosed block, string or comment).
func ScopeCSS(css, token string) (out string, ok bool) {
	if token == "" || !scopePlainToken.MatchString(token) {
		return css, false
	}
	s := &cssScoper{src: css, prefix: "." + ScopeClass(token), suffix: "-" + token, names: map[string]bool{}}
	s.collect = true
	s.ruleList(0, 0, true)
	if s.broken {
		return css, false
	}
	s.collect = false
	s.out.Reset()
	s.out.Grow(len(css) + len(css)/2)
	s.ruleList(0, 0, true)
	if s.broken {
		return css, false
	}
	return s.out.String(), true
}

type cssScoper struct {
	src     string
	prefix  string
	suffix  string
	names   map[string]bool // keyframes this CSS defines
	collect bool            // first pass: only gather names
	broken  bool
	out     strings.Builder
}

func (s *cssScoper) write(text string) {
	if !s.collect {
		s.out.WriteString(text)
	}
}

// skipString returns the index after the string that opens at i.
func (s *cssScoper) skipString(i int) int {
	quote := s.src[i]
	for j := i + 1; j < len(s.src); j++ {
		switch s.src[j] {
		case '\\':
			j++
		case quote:
			return j + 1
		case '\n':
			// An unescaped newline ends a bad string, as in CSS.
			return j
		}
	}
	s.broken = true
	return len(s.src)
}

// skipComment returns the index after the comment that opens at i.
func (s *cssScoper) skipComment(i int) int {
	end := strings.Index(s.src[i+2:], "*/")
	if end < 0 {
		s.broken = true
		return len(s.src)
	}
	return i + 2 + end + 2
}

// skipToken returns the index after the string, comment or escape at i, or i+1.
func (s *cssScoper) skipToken(i int) int {
	switch c := s.src[i]; {
	case c == '"' || c == '\'':
		return s.skipString(i)
	case c == '/' && i+1 < len(s.src) && s.src[i+1] == '*':
		return s.skipComment(i)
	case c == '\\' && i+1 < len(s.src):
		return i + 2
	}
	return i + 1
}

// preludeEnd scans from i to the first '{', ';' or '}' that is not inside brackets,
// parentheses, a string or a comment, and returns its index (len(src) when none).
func (s *cssScoper) preludeEnd(i int) int {
	depth := 0
	for i < len(s.src) {
		switch c := s.src[i]; c {
		case '(', '[':
			depth++
			i++
		case ')', ']':
			if depth > 0 {
				depth--
			}
			i++
		case '{', ';', '}':
			if depth == 0 {
				return i
			}
			i++
		default:
			i = s.skipToken(i)
		}
	}
	return i
}

// blockEnd returns the index of the '}' that closes the block whose '{' is at open.
func (s *cssScoper) blockEnd(open int) int {
	depth := 0
	i := open
	for i < len(s.src) {
		switch s.src[i] {
		case '{':
			depth++
			i++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
			i++
		default:
			i = s.skipToken(i)
		}
	}
	s.broken = true
	return len(s.src)
}

// ruleList rewrites rules from i until the '}' that ends the enclosing block (not
// consumed) or the end of the CSS, and returns where it stopped. Every turn of the
// loop moves i forward.
func (s *cssScoper) ruleList(i, depth int, top bool) int {
	for i < len(s.src) {
		c := s.src[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == ';':
			s.write(s.src[i : i+1])
			i++
			continue
		case c == '/' && i+1 < len(s.src) && s.src[i+1] == '*':
			end := s.skipComment(i)
			s.write(s.src[i:end])
			i = end
			continue
		case c == '}':
			if !top {
				return i
			}
			// A stray close at the top level: keep it and go on.
			s.write("}")
			i++
			continue
		}

		end := s.preludeEnd(i)
		prelude := s.src[i:end]
		if end >= len(s.src) || s.src[end] != '{' {
			// A statement (@import ...;) or text that leads nowhere: copy it.
			s.write(prelude)
			i = end
			continue
		}
		closeAt := s.blockEnd(end)
		inner := ""
		if end+1 <= closeAt {
			inner = s.src[end+1 : closeAt]
		}
		after := closeAt + 1
		if closeAt >= len(s.src) {
			after = len(s.src)
		}

		name := ""
		if m := scopeAtName.FindStringSubmatch(strings.TrimSpace(prelude)); m != nil {
			name = strings.ToLower(m[2])
		}
		switch {
		case name != "" && groupingAtRules[name] && depth < scopeMaxNesting:
			s.write(prelude)
			s.write("{")
			s.ruleList(end+1, depth+1, false)
			s.write("}")
		case name == "keyframes":
			s.keyframes(prelude)
			s.write("{")
			s.write(inner)
			s.write("}")
		case name != "" || strings.TrimSpace(prelude) == "":
			// @font-face, @property, @page, an unknown at-rule, or a block with no
			// selector: copied as it is.
			s.write(s.src[i:after])
		default:
			s.write(s.selectors(prelude))
			s.write("{")
			s.write(s.animations(inner))
			s.write("}")
		}
		i = after
	}
	return i
}

// keyframes writes an @keyframes prelude, renamed. In the first pass it records the name.
func (s *cssScoper) keyframes(prelude string) {
	trimmed := strings.TrimRight(prelude, " \t\n\r\f")
	tail := prelude[len(trimmed):]
	cut := strings.LastIndexAny(trimmed, " \t\n\r\f")
	if cut < 0 {
		s.write(prelude)
		return
	}
	name := trimmed[cut+1:]
	if !scopePlainToken.MatchString(name) {
		// A quoted or escaped name: left as it is, and so still shared.
		s.write(prelude)
		return
	}
	if s.collect {
		s.names[name] = true
		return
	}
	s.write(trimmed[:cut+1] + name + s.suffix + tail)
}

// selectors prefixes each selector of a list. The list is cut only at commas that
// are not inside brackets, parentheses or a string.
func (s *cssScoper) selectors(prelude string) string {
	if s.collect {
		return ""
	}
	var b strings.Builder
	depth, start := 0, 0
	flush := func(end int) {
		part := prelude[start:end]
		lead := len(part) - len(strings.TrimLeft(part, " \t\n\r\f"))
		body := strings.TrimRight(part[lead:], " \t\n\r\f")
		trail := part[lead+len(body):]
		b.WriteString(part[:lead])
		b.WriteString(s.scopeSelector(body))
		b.WriteString(trail)
	}
	for i := 0; i < len(prelude); {
		switch c := prelude[i]; {
		case c == '(' || c == '[':
			depth++
			i++
		case c == ')' || c == ']':
			if depth > 0 {
				depth--
			}
			i++
		case c == ',' && depth == 0:
			flush(i)
			b.WriteByte(',')
			i++
			start = i
		case c == '"' || c == '\'':
			quote := c
			i++
			for i < len(prelude) && prelude[i] != quote {
				if prelude[i] == '\\' {
					i++
				}
				i++
			}
			i++
		case c == '\\':
			i += 2
		case c == '/' && i+1 < len(prelude) && prelude[i+1] == '*':
			end := strings.Index(prelude[i+2:], "*/")
			if end < 0 {
				i = len(prelude)
			} else {
				i += 2 + end + 2
			}
		default:
			i++
		}
	}
	if start <= len(prelude) {
		flush(len(prelude))
	}
	return b.String()
}

func (s *cssScoper) scopeSelector(selector string) string {
	if selector == "" {
		return selector
	}
	if loc := scopeRootStart.FindStringSubmatchIndex(selector); loc != nil {
		// html, body or :root is the wrapper itself; "html body" is one wrapper.
		rest := selector[loc[2]:]
		if m := scopeBodyAfter.FindStringSubmatchIndex(rest); m != nil {
			rest = rest[m[2]:]
		}
		return s.prefix + rest
	}
	return s.prefix + " " + selector
}

// animations renames, inside a style rule's block (nested rules included), the
// keyframes this CSS defines where animation or animation-name uses them.
func (s *cssScoper) animations(block string) string {
	if s.collect || len(s.names) == 0 {
		return block
	}
	var b strings.Builder
	atStart := true // at the start of a declaration
	i := 0
	for i < len(block) {
		c := block[i]
		switch {
		case c == '{' || c == '}' || c == ';':
			atStart = true
			b.WriteByte(c)
			i++
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f':
			b.WriteByte(c)
			i++
		case c == '"' || c == '\'' || c == '\\' || (c == '/' && i+1 < len(block) && block[i+1] == '*'):
			end := skipInText(block, i)
			b.WriteString(block[i:end])
			i = end
			atStart = false
		case atStart && isIdentByte(c):
			j := i
			for j < len(block) && isIdentByte(block[j]) {
				j++
			}
			word := block[i:j]
			b.WriteString(word)
			i = j
			atStart = false
			k := i
			for k < len(block) && (block[k] == ' ' || block[k] == '\t' || block[k] == '\n') {
				k++
			}
			if k < len(block) && block[k] == ':' && scopeAnimateProp.MatchString(word) {
				end := valueEnd(block, k+1)
				b.WriteString(block[i : k+1])
				b.WriteString(s.renameIn(block[k+1 : end]))
				i = end
			}
		default:
			b.WriteByte(c)
			i++
			atStart = false
		}
	}
	return b.String()
}

// renameIn renames defined keyframes among the words of one animation value. Words
// inside parentheses or strings are left alone.
func (s *cssScoper) renameIn(value string) string {
	var b strings.Builder
	depth := 0
	for i := 0; i < len(value); {
		c := value[i]
		switch {
		case c == '(':
			depth++
			b.WriteByte(c)
			i++
		case c == ')':
			if depth > 0 {
				depth--
			}
			b.WriteByte(c)
			i++
		case c == '"' || c == '\'' || c == '\\' || (c == '/' && i+1 < len(value) && value[i+1] == '*'):
			end := skipInText(value, i)
			b.WriteString(value[i:end])
			i = end
		case isIdentByte(c):
			j := i
			for j < len(value) && isIdentByte(value[j]) {
				j++
			}
			word := value[i:j]
			if depth == 0 && s.names[word] {
				word += s.suffix
			}
			b.WriteString(word)
			i = j
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

func isIdentByte(c byte) bool {
	return c == '-' || c == '_' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80
}

// skipInText returns the index after the string, comment or escape that starts at i.
func skipInText(text string, i int) int {
	switch c := text[i]; {
	case c == '"' || c == '\'':
		for j := i + 1; j < len(text); j++ {
			if text[j] == '\\' {
				j++
			} else if text[j] == c {
				return j + 1
			}
		}
		return len(text)
	case c == '/':
		end := strings.Index(text[i+2:], "*/")
		if end < 0 {
			return len(text)
		}
		return i + 2 + end + 2
	case c == '\\':
		if i+2 <= len(text) {
			return i + 2
		}
	}
	return i + 1
}

// valueEnd returns the index of the ';' or '}' that ends the declaration value
// starting at i, outside parentheses and strings.
func valueEnd(text string, i int) int {
	depth := 0
	for i < len(text) {
		c := text[i]
		switch {
		case c == '(':
			depth++
			i++
		case c == ')':
			if depth > 0 {
				depth--
			}
			i++
		case (c == ';' || c == '}') && depth == 0:
			return i
		case c == '"' || c == '\'' || c == '\\' || (c == '/' && i+1 < len(text) && text[i+1] == '*'):
			i = skipInText(text, i)
		default:
			i++
		}
	}
	return i
}

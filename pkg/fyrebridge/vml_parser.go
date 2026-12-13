package fyrebridge

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// VMLParseError describes a strict XML or security validation error encountered
// while parsing a VML 2.0 document.
type VMLParseError struct {
	Code    string
	Message string
	Line    int
	Column  int
}

// Error implements the error interface.
func (e *VMLParseError) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("vml parse error [%s] at line %d, column %d: %s", e.Code, e.Line, e.Column, e.Message)
	}
	return fmt.Sprintf("vml parse error [%s]: %s", e.Code, e.Message)
}

// StylesheetLink represents a `<link rel="stylesheet" ...>` entry from `<head>`.
type StylesheetLink struct {
	Href  string
	Type  string
	Media string
	Rel   string
}

// InlineStyleBlock represents a `<style ...>...</style>` block from `<head>`.
type InlineStyleBlock struct {
	Type    string
	Media   string
	Content string
}

// MetaEntry represents a `<meta .../>` declaration from `<head>`.
type MetaEntry struct {
	Name       string
	Content    string
	Attributes map[string]string
}

// HeadMetadata contains metadata, stylesheet references, inline styles, and
// VML §5 lifecycle templates extracted from `<head>`.
type HeadMetadata struct {
	Title        string
	Stylesheets  []StylesheetLink
	InlineStyles []InlineStyleBlock
	Meta         []MetaEntry
	Templates    map[LifecycleTemplateKind]*LifecycleTemplate
}

// ParsedVMLDocument is the result of parsing a VML 2.0 full document or fragment.
type ParsedVMLDocument struct {
	// IsFullDocument is true when the input was rooted at `<vml>`, and false for fragment mode.
	IsFullDocument bool
	// Root is the document root (`<vml>` in document mode, or the fragment root).
	Root *SubtreeNode
	// Head holds metadata extracted from `<vml><head>...</head>` (empty in fragment mode).
	Head HeadMetadata
	// Body points to `<body>` in document mode (nil if `<vml>` omitted `<body>`),
	// or equals Root in fragment mode.
	Body *SubtreeNode
	// NextNodeID is the next monotonic NodeID available after the parsed tree.
	NextNodeID NodeID
	// NodeCount is the total number of SubtreeNode instances created.
	NodeCount int
}

var safeVMLDoctypeRe = regexp.MustCompile(`(?i)^<!doctype\s+(?:bubbletea\+vml|vml)\s*>`)

// ParseVML strictly parses a VML 2.0 (`text/bubbletea+vml`) document or fragment,
// starting NodeIDs at 1.
func ParseVML(input string) (*ParsedVMLDocument, error) {
	return ParseVMLWithStartID(input, 1)
}

// ParseVMLWithStartID strictly parses a VML 2.0 document or fragment, allocating
// monotonic NodeIDs starting from startID (minimum 1).
func ParseVMLWithStartID(input string, startID NodeID) (*ParsedVMLDocument, error) {
	if strings.TrimSpace(strings.TrimPrefix(input, "\uFEFF")) == "" {
		return nil, &VMLParseError{
			Code:    "VML_EMPTY_INPUT",
			Message: "VML input is empty",
		}
	}

	sanitized, err := sanitizePrologAndRejectDisallowedDTD(input)
	if err != nil {
		return nil, err
	}

	nextID := startID
	if nextID == 0 {
		nextID = 1
	}
	nodeCount := 0
	allocID := func() NodeID {
		id := nextID
		nextID++
		nodeCount++
		return id
	}

	dec := xml.NewDecoder(strings.NewReader(sanitized))
	dec.Strict = true
	dec.Entity = nil // XML 1.0 predefined entities only; never enable xml.HTMLEntity.

	type frame struct {
		node    *SubtreeNode
		textBuf strings.Builder
	}

	var stack []*frame
	var topLevel []*SubtreeNode

	flushText := func(f *frame) {
		if f == nil || f.textBuf.Len() == 0 {
			return
		}
		raw := f.textBuf.String()
		f.textBuf.Reset()
		if !preservesPureWhitespace(f.node.Tag) && strings.TrimSpace(raw) == "" && strings.Contains(raw, "\n") {
			return
		}
		f.node.Children = append(f.node.Children, &SubtreeNode{
			ID:   allocID(),
			Kind: NodeKindText,
			Text: raw,
		})
	}

	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			line, col := dec.InputPos()
			return nil, &VMLParseError{
				Code:    "VML_XML_SYNTAX",
				Message: err.Error(),
				Line:    line,
				Column:  col,
			}
		}

		switch t := tok.(type) {
		case xml.Directive:
			line, col := dec.InputPos()
			return nil, &VMLParseError{
				Code:    "VML_DISALLOWED_DTD",
				Message: "disallowed XML directive or DTD declaration in VML",
				Line:    line,
				Column:  col,
			}

		case xml.StartElement:
			if len(stack) > 0 {
				flushText(stack[len(stack)-1])
			}
			tagName := qualifiedName(t.Name)
			attrs := make(map[string]string, len(t.Attr))
			for _, a := range t.Attr {
				attrs[qualifiedAttrName(a.Name)] = a.Value
			}
			ctrlState := inferControlState(tagName, attrs)
			interaction := inferInteractionStates(tagName, attrs, ctrlState)
			node := &SubtreeNode{
				ID:                allocID(),
				Kind:              NodeKindElement,
				Tag:               tagName,
				Attributes:        attrs,
				ControlState:      ctrlState,
				InteractionStates: interaction,
			}
			stack = append(stack, &frame{node: node})

		case xml.CharData:
			if len(t) == 0 {
				continue
			}
			if len(stack) == 0 {
				if strings.TrimSpace(string(t)) != "" {
					line, col := dec.InputPos()
					return nil, &VMLParseError{
						Code:    "VML_STRAY_TEXT",
						Message: "unexpected character data outside root element",
						Line:    line,
						Column:  col,
					}
				}
				continue
			}
			stack[len(stack)-1].textBuf.Write(t)

		case xml.EndElement:
			if len(stack) == 0 {
				line, col := dec.InputPos()
				return nil, &VMLParseError{
					Code:    "VML_UNEXPECTED_END",
					Message: fmt.Sprintf("unexpected closing tag </%s>", qualifiedName(t.Name)),
					Line:    line,
					Column:  col,
				}
			}
			top := stack[len(stack)-1]
			flushText(top)
			stack = stack[:len(stack)-1]
			if len(stack) > 0 {
				parent := stack[len(stack)-1]
				parent.node.Children = append(parent.node.Children, top.node)
			} else {
				topLevel = append(topLevel, top.node)
			}

		case xml.Comment, xml.ProcInst:
			// Comments and processing instructions are ignored in the rendered tree.
		}
	}

	if len(topLevel) == 0 {
		return nil, &VMLParseError{
			Code:    "VML_MISSING_ROOT",
			Message: "VML document did not contain a root element",
		}
	}

	doc := &ParsedVMLDocument{
		NextNodeID: nextID,
		NodeCount:  nodeCount,
	}

	if len(topLevel) == 1 && topLevel[0].Kind == NodeKindElement && topLevel[0].Tag == "vml" {
		doc.IsFullDocument = true
		doc.Root = topLevel[0]
		for _, child := range doc.Root.Children {
			if child.Kind != NodeKindElement {
				continue
			}
			switch child.Tag {
			case "head":
				doc.Head = extractHeadMetadata(child, allocID)
			case "body":
				if doc.Body == nil {
					doc.Body = child
				}
			}
		}
		doc.NextNodeID = nextID
		doc.NodeCount = nodeCount
		return doc, nil
	}

	if len(topLevel) == 1 {
		doc.Root = topLevel[0]
		doc.Body = topLevel[0]
	} else {
		frag := &SubtreeNode{
			ID:       allocID(),
			Kind:     NodeKindFragment,
			Children: topLevel,
		}
		doc.Root = frag
		doc.Body = frag
	}
	doc.NextNodeID = nextID
	doc.NodeCount = nodeCount
	return doc, nil
}

// sanitizePrologAndRejectDisallowedDTD strips an optional UTF-8 BOM, rejects
// any DTD internal subset, external DTD (SYSTEM/PUBLIC), ENTITY, ATTLIST,
// ELEMENT, or NOTATION declaration anywhere outside comments/PIs/CDATA, and
// blanks out a single safe leading `<!doctype bubbletea+vml>` or `<!doctype vml>`
// with spaces (preserving newlines for accurate error line numbers).
func sanitizePrologAndRejectDisallowedDTD(vml string) (string, error) {
	src := strings.TrimPrefix(vml, "\uFEFF")
	n := len(src)
	i := 0
	line := 1
	col := 1
	inProlog := true
	safeStart := -1
	safeEnd := -1

	for i < n {
		ch := src[i]
		if ch == '<' {
			// Processing instruction: <? ... ?>
			if i+1 < n && src[i+1] == '?' {
				startLine, startCol := line, col
				i += 2
				col += 2
				closed := false
				for i < n {
					if src[i] == '?' && i+1 < n && src[i+1] == '>' {
						i += 2
						col += 2
						closed = true
						break
					}
					if src[i] == '\n' {
						line++
						col = 1
					} else {
						col++
					}
					i++
				}
				if !closed {
					return "", &VMLParseError{
						Code:    "VML_UNTERMINATED_PI",
						Message: "unterminated XML processing instruction",
						Line:    startLine,
						Column:  startCol,
					}
				}
				continue
			}

			// Comment: <!-- ... -->
			if strings.HasPrefix(src[i:], "<!--") {
				startLine, startCol := line, col
				i += 4
				col += 4
				closed := false
				for i < n {
					if strings.HasPrefix(src[i:], "-->") {
						i += 3
						col += 3
						closed = true
						break
					}
					if src[i] == '\n' {
						line++
						col = 1
					} else {
						col++
					}
					i++
				}
				if !closed {
					return "", &VMLParseError{
						Code:    "VML_UNTERMINATED_COMMENT",
						Message: "unterminated XML comment",
						Line:    startLine,
						Column:  startCol,
					}
				}
				continue
			}

			// CDATA section: <![CDATA[ ... ]]>
			if strings.HasPrefix(src[i:], "<![CDATA[") {
				startLine, startCol := line, col
				i += 9
				col += 9
				closed := false
				for i < n {
					if strings.HasPrefix(src[i:], "]]>") {
						i += 3
						col += 3
						closed = true
						break
					}
					if src[i] == '\n' {
						line++
						col = 1
					} else {
						col++
					}
					i++
				}
				if !closed {
					return "", &VMLParseError{
						Code:    "VML_UNTERMINATED_CDATA",
						Message: "unterminated CDATA section",
						Line:    startLine,
						Column:  startCol,
					}
				}
				continue
			}

			// Any <! markup declaration: DOCTYPE, ENTITY, ATTLIST, ELEMENT, NOTATION, ...
			if i+1 < n && src[i+1] == '!' {
				if inProlog && safeStart < 0 {
					if loc := safeVMLDoctypeRe.FindStringIndex(src[i:]); loc != nil && loc[0] == 0 {
						safeStart = i
						safeEnd = i + loc[1]
						for k := safeStart; k < safeEnd; k++ {
							if src[k] == '\n' {
								line++
								col = 1
							} else {
								col++
							}
						}
						i = safeEnd
						continue
					}
				}
				return "", &VMLParseError{
					Code:    "VML_DISALLOWED_DTD",
					Message: "disallowed XML DTD, internal subset, or entity declaration in VML",
					Line:    line,
					Column:  col,
				}
			}

			// First opening tag closes the XML prolog.
			if i+1 < n && src[i+1] != '/' {
				inProlog = false
			}
		}

		if ch == '\n' {
			line++
			col = 1
		} else {
			col++
		}
		i++
	}

	if safeStart < 0 {
		return src, nil
	}

	var out strings.Builder
	out.Grow(len(src))
	out.WriteString(src[:safeStart])
	for k := safeStart; k < safeEnd; k++ {
		if src[k] == '\n' || src[k] == '\r' {
			out.WriteByte(src[k])
		} else {
			out.WriteByte(' ')
		}
	}
	out.WriteString(src[safeEnd:])
	return out.String(), nil
}

func extractHeadMetadata(head *SubtreeNode, allocID func() NodeID) HeadMetadata {
	meta := HeadMetadata{
		Templates: make(map[LifecycleTemplateKind]*LifecycleTemplate),
	}
	if head == nil {
		return meta
	}

	for _, child := range head.Children {
		if child == nil || child.Kind != NodeKindElement {
			continue
		}

		switch child.Tag {
		case "title":
			if txt := strings.TrimSpace(child.TextContent()); txt != "" {
				meta.Title = txt
			}

		case "link":
			relRaw := strings.TrimSpace(child.Attributes["rel"])
			relTokens := strings.Fields(strings.ToLower(relRaw))
			hasStylesheet := false
			hasAlternate := false
			for _, tok := range relTokens {
				if tok == "stylesheet" {
					hasStylesheet = true
				}
				if tok == "alternate" {
					hasAlternate = true
				}
			}
			href := strings.TrimSpace(child.Attributes["href"])
			if hasStylesheet && !hasAlternate && href != "" {
				meta.Stylesheets = append(meta.Stylesheets, StylesheetLink{
					Href:  href,
					Type:  strings.TrimSpace(child.Attributes["type"]),
					Media: strings.TrimSpace(child.Attributes["media"]),
					Rel:   relRaw,
				})
			}

		case "style":
			meta.InlineStyles = append(meta.InlineStyles, InlineStyleBlock{
				Type:    strings.TrimSpace(child.Attributes["type"]),
				Media:   strings.TrimSpace(child.Attributes["media"]),
				Content: child.TextContent(),
			})

		case "meta":
			attrsCopy := make(map[string]string, len(child.Attributes))
			for k, v := range child.Attributes {
				attrsCopy[k] = v
			}
			meta.Meta = append(meta.Meta, MetaEntry{
				Name:       child.Attributes["name"],
				Content:    child.Attributes["content"],
				Attributes: attrsCopy,
			})

		case "template":
			nameAttr := child.Attributes["name"]
			if nameAttr == "" {
				nameAttr = child.Attributes["template"]
			}
			if kind, ok := ParseLifecycleTemplateKind(nameAttr); ok {
				pres := ParseLifecyclePresentation(child.Attributes["presentation"])
				var subtree *SubtreeNode
				switch len(child.Children) {
				case 0:
					subtree = &SubtreeNode{ID: allocID(), Kind: NodeKindFragment}
				case 1:
					subtree = child.Children[0].Clone()
				default:
					clones := make([]*SubtreeNode, 0, len(child.Children))
					for _, c := range child.Children {
						if c != nil {
							clones = append(clones, c.Clone())
						}
					}
					subtree = &SubtreeNode{
						ID:       allocID(),
						Kind:     NodeKindFragment,
						Children: clones,
					}
				}
				meta.Templates[kind] = &LifecycleTemplate{
					Kind:         kind,
					Presentation: pres,
					Subtree:      subtree,
					Tier:         LifecycleTierLive,
				}
			}

		default:
			// Also support VML §5 direct-child `<Box template="connecting" presentation="overlay">` form.
			if tmplName, ok := child.Attributes["template"]; ok {
				if kind, valid := ParseLifecycleTemplateKind(tmplName); valid {
					pres := ParseLifecyclePresentation(child.Attributes["presentation"])
					cloned := child.Clone()
					delete(cloned.Attributes, "template")
					meta.Templates[kind] = &LifecycleTemplate{
						Kind:         kind,
						Presentation: pres,
						Subtree:      cloned,
						Tier:         LifecycleTierLive,
					}
				}
			}
		}
	}

	return meta
}

func qualifiedName(n xml.Name) string {
	if n.Space == "" {
		return n.Local
	}
	// If encoding/xml resolved a default xmlns URI (contains ':'), preserve Local tag name.
	if strings.Contains(n.Space, ":") {
		return n.Local
	}
	return n.Space + ":" + n.Local
}

func qualifiedAttrName(n xml.Name) string {
	if n.Space == "" {
		return n.Local
	}
	if n.Space == "xmlns" {
		return "xmlns:" + n.Local
	}
	if strings.Contains(n.Space, ":") {
		return n.Local
	}
	return n.Space + ":" + n.Local
}

func preservesPureWhitespace(tag string) bool {
	switch tag {
	case "Text", "Code", "Pre", "TextArea", "style", "script", "title":
		return true
	default:
		return false
	}
}

func parseBoolAttr(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "true", "1", "yes", "on":
		return true
	case "false", "0", "no", "off":
		return false
	default:
		return true
	}
}

func parseFiniteFloat(raw string) (float64, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(trimmed, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

func parseCSVTokens(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func inferControlState(tag string, attrs map[string]string) *ControlState {
	switch tag {
	case "TextInput", "TextArea", "Input", "SearchInput":
		val := attrs["value"]
		if val == "" {
			val = attrs["text"]
		}
		cs := TextControlState(val)
		return &cs

	case "Checkbox", "Toggle", "Switch", "Radio":
		checked := false
		if v, ok := attrs["checked"]; ok {
			checked = parseBoolAttr(v)
		} else if v, ok := attrs["selected"]; ok {
			checked = parseBoolAttr(v)
		} else if v, ok := attrs["isOn"]; ok {
			checked = parseBoolAttr(v)
		}
		cs := BoolControlState(checked)
		return &cs

	case "Slider", "Progress", "NumberInput", "Stepper":
		var minPtr, maxPtr, stepPtr *float64
		if v, ok := parseFiniteFloat(attrs["min"]); ok {
			minPtr = &v
		}
		if v, ok := parseFiniteFloat(attrs["max"]); ok {
			maxPtr = &v
		}
		if v, ok := parseFiniteFloat(attrs["step"]); ok {
			stepPtr = &v
		}
		val := 0.0
		if v, ok := parseFiniteFloat(attrs["value"]); ok {
			val = v
		} else if minPtr != nil {
			val = *minPtr
		}
		cs := NumberControlState(val, minPtr, maxPtr, stepPtr)
		return &cs

	case "Select", "List", "Tabs", "TabBar", "Table", "Picker":
		isMulti := false
		if v, ok := attrs["multiple"]; ok {
			isMulti = parseBoolAttr(v)
		}
		var vals []string
		if raw, ok := attrs["values"]; ok {
			vals = parseCSVTokens(raw)
		} else {
			single := attrs["selection"]
			if single == "" {
				single = attrs["selected"]
			}
			if single == "" {
				single = attrs["value"]
			}
			if single != "" {
				if isMulti {
					vals = parseCSVTokens(single)
				} else {
					vals = []string{single}
				}
			}
		}
		cs := SelectionControlState(vals...)
		return &cs

	default:
		return nil
	}
}

func inferInteractionStates(tag string, attrs map[string]string, ctrl *ControlState) InteractionStates {
	states := InteractionNone
	if v, ok := attrs["disabled"]; ok && parseBoolAttr(v) {
		states = states.With(InteractionDisabled)
	}
	if v, ok := attrs["enabled"]; ok && !parseBoolAttr(v) {
		states = states.With(InteractionDisabled)
	}
	if ctrl != nil && ctrl.Kind == ControlStateBool && ctrl.Bool {
		states = states.With(InteractionChecked)
	} else if (tag == "Tab" || tag == "Option" || tag == "ListItem") && attrs["selected"] != "" && parseBoolAttr(attrs["selected"]) {
		states = states.With(InteractionChecked)
	}
	return states
}

// SerializeVML iteratively serializes a SubtreeNode tree back into deterministic
// case-preserving XML (attributes sorted lexicographically).
func SerializeVML(root *SubtreeNode) string {
	if root == nil {
		return ""
	}
	type workItem struct {
		node     *SubtreeNode
		closeTag string
	}
	var sb strings.Builder
	stack := []workItem{{node: root}}

	for len(stack) > 0 {
		item := stack[len(stack)-1]
		stack = stack[:len(stack)-1]

		if item.closeTag != "" {
			sb.WriteString("</")
			sb.WriteString(item.closeTag)
			sb.WriteByte('>')
			continue
		}

		cur := item.node
		if cur == nil {
			continue
		}

		switch cur.Kind {
		case NodeKindText:
			writeEscapedXMLText(&sb, cur.Text)

		case NodeKindFragment:
			for i := len(cur.Children) - 1; i >= 0; i-- {
				if cur.Children[i] != nil {
					stack = append(stack, workItem{node: cur.Children[i]})
				}
			}

		case NodeKindElement:
			tag := cur.Tag
			if tag == "" {
				tag = "div"
			}
			sb.WriteByte('<')
			sb.WriteString(tag)
			if len(cur.Attributes) > 0 {
				keys := make([]string, 0, len(cur.Attributes))
				for k := range cur.Attributes {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				for _, k := range keys {
					sb.WriteByte(' ')
					sb.WriteString(k)
					sb.WriteString(`="`)
					writeEscapedXMLAttr(&sb, cur.Attributes[k])
					sb.WriteByte('"')
				}
			}
			if len(cur.Children) == 0 {
				sb.WriteString("/>")
			} else {
				sb.WriteByte('>')
				stack = append(stack, workItem{closeTag: tag})
				for i := len(cur.Children) - 1; i >= 0; i-- {
					if cur.Children[i] != nil {
						stack = append(stack, workItem{node: cur.Children[i]})
					}
				}
			}
		}
	}
	return sb.String()
}

func writeEscapedXMLText(sb *strings.Builder, s string) {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '&':
			sb.WriteString("&amp;")
		case '<':
			sb.WriteString("&lt;")
		case '>':
			sb.WriteString("&gt;")
		default:
			sb.WriteByte(s[i])
		}
	}
}

func writeEscapedXMLAttr(sb *strings.Builder, s string) {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '&':
			sb.WriteString("&amp;")
		case '<':
			sb.WriteString("&lt;")
		case '>':
			sb.WriteString("&gt;")
		case '"':
			sb.WriteString("&quot;")
		default:
			sb.WriteByte(s[i])
		}
	}
}

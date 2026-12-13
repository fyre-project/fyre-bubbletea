package fyrebridge

import (
	"fmt"
	"math"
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

// ParseVML strictly parses a VML 2.0 (`text/bubbletea+vml`) document or fragment,
// starting NodeIDs at 1.
func ParseVML(input string) (*ParsedVMLDocument, error) {
	return ParseVMLWithStartID(input, 1)
}

// ParseVMLWithStartID strictly parses a VML 2.0 document or fragment via the
// shared Zig `crane-mock` VML 2.0 parser (`crane_vml_parse_ex`), allocating
// monotonic NodeIDs starting from startID (minimum 1).
func ParseVMLWithStartID(input string, startID NodeID) (*ParsedVMLDocument, error) {
	nextID := startID
	if nextID == 0 {
		nextID = 1
	}

	wireBytes, errMsg, errLine, errCol, status := craneVMLParseEx(input, &nextID, false)
	if status != 0 {
		// Support multi-root VML fragments (e.g. `<Text>One</Text><Text>Two</Text>`)
		// using Zig's multi-root envelope parser while preserving strict XML/DTD rejection.
		if strings.Contains(errMsg, "Malformed XML") {
			envNext := nextID
			envWire, _, _, _, envStatus := craneVMLParseEx(input, &envNext, true)
			if envStatus == 0 {
				envRes, decErr := newWireDecoder(envWire).readEnvelopeResult()
				if decErr == nil && envRes.Root != nil && len(envRes.Root.Children) > 1 {
					converted := subtreeFromWire(envRes.Root)
					frag := &SubtreeNode{
						ID:       converted.ID,
						Kind:     NodeKindFragment,
						Children: converted.Children,
					}
					return &ParsedVMLDocument{
						IsFullDocument: false,
						Root:           frag,
						Body:           frag,
						NextNodeID:     envNext,
						NodeCount:      countSubtreeNodes(frag),
					}, nil
				}
			}
		}
		return nil, &VMLParseError{
			Code:    classifyVMLParseError(errMsg),
			Message: errMsg,
			Line:    errLine,
			Column:  errCol,
		}
	}

	wroot, err := newWireDecoder(wireBytes).readSubtreeNode()
	if err != nil {
		return nil, &VMLParseError{
			Code:    "VML_WIRE_DECODE",
			Message: err.Error(),
		}
	}

	root := subtreeFromWire(wroot)
	if root == nil {
		return nil, &VMLParseError{
			Code:    "VML_MISSING_ROOT",
			Message: "VML document did not contain a root element",
		}
	}

	allocID := func() NodeID {
		id := nextID
		nextID++
		return id
	}

	doc := &ParsedVMLDocument{
		Root: root,
	}

	if root.Kind == NodeKindElement && root.Tag == "vml" {
		doc.IsFullDocument = true
		for _, child := range root.Children {
			if child == nil || child.Kind != NodeKindElement {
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
	} else {
		doc.Body = root
	}

	doc.NextNodeID = nextID
	doc.NodeCount = countSubtreeNodes(root)
	return doc, nil
}

// SerializeVML iteratively serializes a SubtreeNode tree back into deterministic
// case-preserving XML (attributes sorted lexicographically) via `crane_vml_serialize`.
func SerializeVML(root *SubtreeNode) string {
	if root == nil {
		return ""
	}
	s, ok := craneVMLSerialize(subtreeToWire(root))
	if !ok {
		return ""
	}
	return s
}

func classifyVMLParseError(msg string) string {
	switch {
	case strings.Contains(msg, "Empty VML"):
		return "VML_EMPTY_INPUT"
	case strings.Contains(msg, "security violation"):
		return "VML_DISALLOWED_DTD"
	case strings.Contains(msg, "depth limit"):
		return "VML_DEPTH_LIMIT"
	case strings.Contains(msg, "node count limit"):
		return "VML_NODE_LIMIT"
	default:
		return "VML_XML_SYNTAX"
	}
}

func countSubtreeNodes(root *SubtreeNode) int {
	if root == nil {
		return 0
	}
	count := 0
	stack := []*SubtreeNode{root}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur == nil {
			continue
		}
		count++
		for _, ch := range cur.Children {
			if ch != nil {
				stack = append(stack, ch)
			}
		}
	}
	return count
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

// enrichBubbleTeaNode fills in Bubble Tea dialect control states & derived interaction
// states for Bubble Tea tags beyond the generic cross-dialect defaults inferred in Zig.
func enrichBubbleTeaNode(n *SubtreeNode) {
	if n == nil || n.Kind != NodeKindElement {
		return
	}
	attrs := n.Attributes
	if n.ControlState == nil {
		switch n.Tag {
		case "TextArea", "Input", "SearchInput", "SearchBar":
			val := attrs["value"]
			if val == "" {
				val = attrs["text"]
			}
			cs := TextControlState(val)
			n.ControlState = &cs

		case "Radio", "Switch":
			checked := false
			if v, ok := attrs["checked"]; ok {
				checked = parseBoolAttr(v)
			} else if v, ok := attrs["selected"]; ok {
				checked = parseBoolAttr(v)
			} else if v, ok := attrs["isOn"]; ok {
				checked = parseBoolAttr(v)
			}
			cs := BoolControlState(checked)
			n.ControlState = &cs

		case "Progress", "LineGauge", "NumberInput":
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
			n.ControlState = &cs

		case "Select", "List", "Tabs", "TabBar", "Table":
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
			n.ControlState = &cs
		}
	} else {
		// Ensure Slider/Stepper without explicit `value` default to `min` when present.
		if (n.Tag == "Slider" || n.Tag == "Stepper") && n.ControlState.Kind == ControlStateNumber {
			if _, hasVal := attrs["value"]; !hasVal && n.ControlState.Min != nil {
				n.ControlState.Number = *n.ControlState.Min
			}
		}
	}

	if v, ok := attrs["disabled"]; ok && !parseBoolAttr(v) {
		n.InteractionStates = n.InteractionStates.Without(InteractionDisabled)
	}
	if v, ok := attrs["enabled"]; ok && !parseBoolAttr(v) {
		n.InteractionStates = n.InteractionStates.With(InteractionDisabled)
	}
	if n.ControlState != nil && n.ControlState.Kind == ControlStateBool {
		if n.ControlState.Bool {
			n.InteractionStates = n.InteractionStates.With(InteractionChecked)
		} else {
			n.InteractionStates = n.InteractionStates.Without(InteractionChecked)
		}
	} else if (n.Tag == "Tab" || n.Tag == "Option" || n.Tag == "ListItem") && attrs["selected"] != "" && parseBoolAttr(attrs["selected"]) {
		n.InteractionStates = n.InteractionStates.With(InteractionChecked)
	}
}

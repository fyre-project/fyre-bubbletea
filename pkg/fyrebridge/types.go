// Package fyrebridge bridges Fyre Bubble Tea clients (`text/bubbletea+vml`,
// `text/bubbletea+vss`) to the shared Zig `crane-mock` engine (`libcrane_mock.a`)
// via Go cgo and the `FYRE_WIRE_V1` binary protocol, providing VML 2.0 parsing
// and serialization, VSS 1.0 Core cascade resolution, RFC 9110 client profile
// negotiation, VML §5 lifecycle template cascading, and the thread-safe
// `LocalVMLMockHost`.
//
// This package has zero third-party Go dependencies and no UI/TUI imports.
package fyrebridge

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Canonical dialect and MIME media type constants for Fyre Bubble Tea.
const (
	Dialect             = "bubbletea"
	VMLMediaType        = "text/bubbletea+vml"
	LegacyVMLMediaType  = "application/bubbletea+vml"
	VSSMediaType        = "text/bubbletea+vss"
	LegacyVSSMediaType  = "application/bubbletea+vss"
	GenericVSSMediaType = "text/vss"
)

// NodeID uniquely identifies a VML/DOM node within a tab's document tree.
// Zero is reserved to represent the absence of a node.
type NodeID uint64

// TabID uniquely identifies a tab managed by a Host.
// Zero is reserved to represent an invalid/absent tab.
type TabID uint64

// NodeKind classifies the structural kind of a SubtreeNode.
type NodeKind uint8

const (
	// NodeKindElement represents a VML element tag (e.g., Box, Text, Button).
	NodeKindElement NodeKind = iota
	// NodeKindText represents character data inside an element.
	NodeKindText
	// NodeKindFragment represents a lightweight document/fragment container
	// holding one or more top-level children without an enclosing tag.
	NodeKindFragment
)

// String returns the canonical wire name for k.
func (k NodeKind) String() string {
	switch k {
	case NodeKindElement:
		return "element"
	case NodeKindText:
		return "text"
	case NodeKindFragment:
		return "fragment"
	default:
		return "unknown"
	}
}

// InteractionStates is a bitmask of live pseudo-class and interactive states on a node.
type InteractionStates uint32

const (
	InteractionNone         InteractionStates = 0
	InteractionHover        InteractionStates = 1 << 0
	InteractionActive       InteractionStates = 1 << 1
	InteractionFocus        InteractionStates = 1 << 2
	InteractionFocusVisible InteractionStates = 1 << 3
	InteractionDisabled     InteractionStates = 1 << 4
	InteractionChecked      InteractionStates = 1 << 5
)

// Has reports whether all bits in flag are set in s.
func (s InteractionStates) Has(flag InteractionStates) bool {
	return (s & flag) == flag
}

// With returns s with flag bits set.
func (s InteractionStates) With(flag InteractionStates) InteractionStates {
	return s | flag
}

// Without returns s with flag bits cleared.
func (s InteractionStates) Without(flag InteractionStates) InteractionStates {
	return s &^ flag
}

// ControlStateKind identifies the active variant stored in a ControlState.
type ControlStateKind uint8

const (
	ControlStateNone ControlStateKind = iota
	ControlStateText
	ControlStateBool
	ControlStateNumber
	ControlStateSelection
	ControlStateDate
	ControlStateMultiDate
	ControlStateColor
)

// String returns the canonical name of k.
func (k ControlStateKind) String() string {
	switch k {
	case ControlStateNone:
		return "none"
	case ControlStateText:
		return "text"
	case ControlStateBool:
		return "bool"
	case ControlStateNumber:
		return "number"
	case ControlStateSelection:
		return "selection"
	case ControlStateDate:
		return "date"
	case ControlStateMultiDate:
		return "multi_date"
	case ControlStateColor:
		return "color"
	default:
		return "unknown"
	}
}

// ControlState holds live synchronized state for interactive Bubble Tea controls.
// SelectionStart and SelectionEnd use UTF-16 code unit offsets per client-spec v1.2.0.
type ControlState struct {
	Kind           ControlStateKind
	Text           string
	SelectionStart *int32
	SelectionEnd   *int32
	Bool           bool
	Number         float64
	Min            *float64
	Max            *float64
	Step           *float64
	Selection      []string
	Date           string
	Dates          []string
	Color          string
}

// TextControlState constructs a text ControlState.
func TextControlState(value string) ControlState {
	return ControlState{Kind: ControlStateText, Text: value}
}

// BoolControlState constructs a boolean ControlState.
func BoolControlState(checked bool) ControlState {
	return ControlState{Kind: ControlStateBool, Bool: checked}
}

// NumberControlState constructs a numeric ControlState with optional min/max/step.
func NumberControlState(value float64, minVal, maxVal, step *float64) ControlState {
	return ControlState{
		Kind:   ControlStateNumber,
		Number: value,
		Min:    cloneFloatPtr(minVal),
		Max:    cloneFloatPtr(maxVal),
		Step:   cloneFloatPtr(step),
	}
}

// SelectionControlState constructs a selection ControlState.
func SelectionControlState(values ...string) ControlState {
	copied := make([]string, len(values))
	copy(copied, values)
	return ControlState{Kind: ControlStateSelection, Selection: copied}
}

// Clone returns a deep copy of cs.
func (cs ControlState) Clone() ControlState {
	out := ControlState{
		Kind:           cs.Kind,
		Text:           cs.Text,
		SelectionStart: cloneInt32Ptr(cs.SelectionStart),
		SelectionEnd:   cloneInt32Ptr(cs.SelectionEnd),
		Bool:           cs.Bool,
		Number:         cs.Number,
		Min:            cloneFloatPtr(cs.Min),
		Max:            cloneFloatPtr(cs.Max),
		Step:           cloneFloatPtr(cs.Step),
		Date:           cs.Date,
		Color:          cs.Color,
	}
	if cs.Selection != nil {
		out.Selection = make([]string, len(cs.Selection))
		copy(out.Selection, cs.Selection)
	}
	if cs.Dates != nil {
		out.Dates = make([]string, len(cs.Dates))
		copy(out.Dates, cs.Dates)
	}
	return out
}

func cloneInt32Ptr(p *int32) *int32 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneFloatPtr(p *float64) *float64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// SubtreeNode represents a node and its descendants in a VML document tree.
type SubtreeNode struct {
	ID                NodeID
	Kind              NodeKind
	Tag               string
	Text              string
	Attributes        map[string]string
	Children          []*SubtreeNode
	ControlState      *ControlState
	InteractionStates InteractionStates
	ResolvedStyles    []string
}

// Attr looks up an exact-case attribute on n.
func (n *SubtreeNode) Attr(name string) (string, bool) {
	if n == nil || n.Attributes == nil {
		return "", false
	}
	v, ok := n.Attributes[name]
	return v, ok
}

// Classes returns whitespace-separated CSS/VSS class names from the node's `class` attribute.
func (n *SubtreeNode) Classes() []string {
	if n == nil || n.Attributes == nil {
		return nil
	}
	raw := n.Attributes["class"]
	if raw == "" {
		return nil
	}
	return strings.Fields(raw)
}

// TextContent iteratively concatenates all descendant text content inside n.
func (n *SubtreeNode) TextContent() string {
	if n == nil {
		return ""
	}
	var sb strings.Builder
	stack := []*SubtreeNode{n}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur.Kind == NodeKindText {
			sb.WriteString(cur.Text)
			continue
		}
		for i := len(cur.Children) - 1; i >= 0; i-- {
			if cur.Children[i] != nil {
				stack = append(stack, cur.Children[i])
			}
		}
	}
	return sb.String()
}

// FindByID iteratively finds the first node with the given NodeID in n's subtree.
func (n *SubtreeNode) FindByID(id NodeID) *SubtreeNode {
	if n == nil || id == 0 {
		return nil
	}
	stack := []*SubtreeNode{n}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur.ID == id {
			return cur
		}
		for i := len(cur.Children) - 1; i >= 0; i-- {
			if cur.Children[i] != nil {
				stack = append(stack, cur.Children[i])
			}
		}
	}
	return nil
}

// FindByAttrID iteratively finds the first element node whose `id` attribute equals domID.
func (n *SubtreeNode) FindByAttrID(domID string) *SubtreeNode {
	if n == nil || domID == "" {
		return nil
	}
	stack := []*SubtreeNode{n}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur.Kind == NodeKindElement && cur.Attributes != nil && cur.Attributes["id"] == domID {
			return cur
		}
		for i := len(cur.Children) - 1; i >= 0; i-- {
			if cur.Children[i] != nil {
				stack = append(stack, cur.Children[i])
			}
		}
	}
	return nil
}

// Clone iteratively produces an independent deep copy of n and all its descendants.
func (n *SubtreeNode) Clone() *SubtreeNode {
	if n == nil {
		return nil
	}
	type frame struct {
		src *SubtreeNode
		dst *SubtreeNode
	}
	cloneShallow := func(s *SubtreeNode) *SubtreeNode {
		c := &SubtreeNode{
			ID:                s.ID,
			Kind:              s.Kind,
			Tag:               s.Tag,
			Text:              s.Text,
			InteractionStates: s.InteractionStates,
		}
		if len(s.Attributes) > 0 {
			c.Attributes = make(map[string]string, len(s.Attributes))
			for k, v := range s.Attributes {
				c.Attributes[k] = v
			}
		}
		if s.ControlState != nil {
			cs := s.ControlState.Clone()
			c.ControlState = &cs
		}
		if s.ResolvedStyles != nil {
			c.ResolvedStyles = make([]string, len(s.ResolvedStyles))
			copy(c.ResolvedStyles, s.ResolvedStyles)
		}
		if len(s.Children) > 0 {
			c.Children = make([]*SubtreeNode, len(s.Children))
		}
		return c
	}

	rootClone := cloneShallow(n)
	stack := []frame{{src: n, dst: rootClone}}
	for len(stack) > 0 {
		top := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for i, ch := range top.src.Children {
			if ch == nil {
				continue
			}
			chClone := cloneShallow(ch)
			top.dst.Children[i] = chClone
			if len(ch.Children) > 0 {
				stack = append(stack, frame{src: ch, dst: chClone})
			}
		}
	}
	return rootClone
}

// RenderOp is an atomic DOM or style mutation inside a RenderCommit.
type RenderOp interface {
	renderOp()
}

// ReplaceRootOp replaces the entire rendered document tree with Root.
type ReplaceRootOp struct {
	Root *SubtreeNode
}

func (ReplaceRootOp) renderOp() {}

// CreateNodeOp stages a detached node that can subsequently be attached via InsertChildOp.
type CreateNodeOp struct {
	Node *SubtreeNode
}

func (CreateNodeOp) renderOp() {}

// InsertChildOp inserts a child node under ParentID.
//
// Either Node (a full subtree) or ChildID (referring to a node previously created
// via CreateNodeOp or moved from elsewhere in the tree) may be supplied.
//
// Insertion position precedence:
//  1. BeforeID != 0: immediately before the sibling with ID == BeforeID.
//  2. AfterID != 0: immediately after the sibling with ID == AfterID.
//  3. Index != nil: at *Index (clamped to [0, len(children)]).
//  4. Otherwise: appended to the end of ParentID's children.
type InsertChildOp struct {
	ParentID NodeID
	ChildID  NodeID
	BeforeID NodeID
	AfterID  NodeID
	Index    *int
	Node     *SubtreeNode
}

func (InsertChildOp) renderOp() {}

// RemoveNodeOp detaches and removes NodeID and its descendants from the tree.
type RemoveNodeOp struct {
	NodeID NodeID
}

func (RemoveNodeOp) renderOp() {}

// SetAttributeOp sets an exact-case attribute on NodeID.
type SetAttributeOp struct {
	NodeID NodeID
	Name   string
	Value  string
}

func (SetAttributeOp) renderOp() {}

// RemoveAttributeOp removes an exact-case attribute from NodeID.
type RemoveAttributeOp struct {
	NodeID NodeID
	Name   string
}

func (RemoveAttributeOp) renderOp() {}

// SetTextOp updates the text content of a text node.
type SetTextOp struct {
	NodeID NodeID
	Text   string
}

func (SetTextOp) renderOp() {}

// SetControlStateOp updates the synchronized ControlState of NodeID.
// AcknowledgedEditRevision carries the host-acknowledged client edit revision
// (0 indicates an authoritative server override that supersedes local drafts).
type SetControlStateOp struct {
	NodeID                   NodeID
	State                    ControlState
	AcknowledgedEditRevision uint64
}

func (SetControlStateOp) renderOp() {}

// SetFocusOp moves focus to NodeID (or clears focus when NodeID == 0).
type SetFocusOp struct {
	NodeID NodeID
}

func (SetFocusOp) renderOp() {}

// SetInteractionStatesOp replaces the InteractionStates bitmask on NodeID.
type SetInteractionStatesOp struct {
	NodeID NodeID
	States InteractionStates
}

func (SetInteractionStatesOp) renderOp() {}

// SetInternedStylesOp assigns resolved VSS modifier statements to NodeID by
// indexing into the enclosing RenderCommit.StyleTable.
type SetInternedStylesOp struct {
	NodeID  NodeID
	Indices []int
}

func (SetInternedStylesOp) renderOp() {}

// ClearStylesOp clears all resolved VSS modifier statements on NodeID.
type ClearStylesOp struct {
	NodeID NodeID
}

func (ClearStylesOp) renderOp() {}

// ScrollAnchor selects where ScrollIntoViewOp positions the target node inside
// its scroll container (aligned 1:1 with `crane-mock` ScrollAnchor).
type ScrollAnchor uint8

const (
	ScrollAnchorTop ScrollAnchor = iota
	ScrollAnchorCenter
	ScrollAnchorBottom
	ScrollAnchorLeading
	ScrollAnchorTrailing
	ScrollAnchorNearest
)

// String returns the canonical name of a.
func (a ScrollAnchor) String() string {
	switch a {
	case ScrollAnchorTop:
		return "top"
	case ScrollAnchorCenter:
		return "center"
	case ScrollAnchorBottom:
		return "bottom"
	case ScrollAnchorLeading:
		return "leading"
	case ScrollAnchorTrailing:
		return "trailing"
	case ScrollAnchorNearest:
		return "nearest"
	default:
		return "nearest"
	}
}

// ScrollToOp scrolls NodeID (or the root viewport when NodeID == 0) to (X, Y).
type ScrollToOp struct {
	NodeID   NodeID
	X        float64
	Y        float64
	Animated bool
}

func (ScrollToOp) renderOp() {}

// ScrollIntoViewOp scrolls the enclosing viewport so NodeID becomes visible
// according to Anchor.
type ScrollIntoViewOp struct {
	NodeID   NodeID
	Anchor   ScrollAnchor
	Animated bool
}

func (ScrollIntoViewOp) renderOp() {}

// IntPtr returns a pointer to v (useful for InsertChildOp.Index).
func IntPtr(v int) *int {
	return &v
}

// DiagnosticSeverity classifies the severity of a Diagnostic.
type DiagnosticSeverity uint8

const (
	DiagnosticInfo DiagnosticSeverity = iota
	DiagnosticWarning
	DiagnosticError
)

// String returns the canonical wire name for s.
func (s DiagnosticSeverity) String() string {
	switch s {
	case DiagnosticInfo:
		return "info"
	case DiagnosticWarning:
		return "warning"
	case DiagnosticError:
		return "error"
	default:
		return "unknown"
	}
}

// Diagnostic carries a structured informational, warning, or error message
// produced during VML parsing, VSS resolution, or host mutations.
type Diagnostic struct {
	Severity DiagnosticSeverity
	Code     string
	Message  string
	NodeID   NodeID
}

// RenderCommit is an ordered, atomic batch of RenderOp mutations and interned
// VSS modifier statements emitted for a tab.
type RenderCommit struct {
	TabID       TabID
	Revision    uint64
	Ops         []RenderOp
	StyleTable  []string
	Diagnostics []Diagnostic
}

// InputEvent represents a user interaction dispatched from the UI to a Host.
type InputEvent interface {
	inputEvent()
}

// ActivateEvent signals primary activation (Enter/Space/click) on NodeID.
type ActivateEvent struct {
	NodeID NodeID
}

func (ActivateEvent) inputEvent() {}

// EditControlEvent signals a live value edit on a form control node.
// EditRevision is a monotonically increasing per-control revision echoed back
// by the host in SetControlStateOp.AcknowledgedEditRevision.
type EditControlEvent struct {
	NodeID       NodeID
	State        ControlState
	EditRevision uint64
}

func (EditControlEvent) inputEvent() {}

// CustomEvent dispatches an arbitrary named event with optional JSON/text detail.
type CustomEvent struct {
	NodeID NodeID
	Name   string
	Detail string
}

func (CustomEvent) inputEvent() {}

// FocusChangedEvent signals focus moving to NodeID (or 0 when blurred).
type FocusChangedEvent struct {
	NodeID NodeID
}

func (FocusChangedEvent) inputEvent() {}

// KeyPressEvent delivers a terminal key press/release with modifier flags.
type KeyPressEvent struct {
	NodeID NodeID
	Key    string
	Code   string
	IsDown bool
	Alt    bool
	Ctrl   bool
	Shift  bool
	Meta   bool
	Repeat bool
}

func (KeyPressEvent) inputEvent() {}

// HoverEvent signals pointer hover state changes on NodeID.
type HoverEvent struct {
	NodeID   NodeID
	Hovering bool
}

func (HoverEvent) inputEvent() {}

// IMEPhase classifies an input method composition or bracketed-paste event phase.
type IMEPhase uint8

const (
	IMEPhaseStart IMEPhase = iota
	IMEPhaseUpdate
	IMEPhaseEnd
	IMEPhaseCancel
)

// String returns the canonical wire name for p.
func (p IMEPhase) String() string {
	switch p {
	case IMEPhaseStart:
		return "start"
	case IMEPhaseUpdate:
		return "update"
	case IMEPhaseEnd:
		return "end"
	case IMEPhaseCancel:
		return "cancel"
	default:
		return "unknown"
	}
}

// IMEEvent delivers IME composition or terminal bracketed-paste text for NodeID.
type IMEEvent struct {
	NodeID NodeID
	Phase  IMEPhase
	Text   string
}

func (IMEEvent) inputEvent() {}

// DialogKind identifies the kind of modal dialog requested by the host.
type DialogKind uint8

const (
	DialogAlert DialogKind = iota
	DialogConfirm
	DialogPrompt
)

// String returns the canonical name of k.
func (k DialogKind) String() string {
	switch k {
	case DialogAlert:
		return "alert"
	case DialogConfirm:
		return "confirm"
	case DialogPrompt:
		return "prompt"
	default:
		return "unknown"
	}
}

// DialogRequest represents a modal dialog prompt waiting for a DialogResponse.
type DialogRequest struct {
	ID           uint64
	TabID        TabID
	Kind         DialogKind
	Title        string
	Message      string
	DefaultValue string
}

// DialogResponse conveys the user's decision and optional prompt input for a DialogRequest.
type DialogResponse struct {
	RequestID uint64
	Accepted  bool
	Value     string
}

// NavigationEventKind classifies a navigation lifecycle transition.
type NavigationEventKind uint8

const (
	NavigationStarted NavigationEventKind = iota
	NavigationCommitted
	NavigationFailed
	NavigationSameDocumentPush
	NavigationSameDocumentReplace
	NavigationSameDocumentTraverse
)

// String returns the canonical wire name for k.
func (k NavigationEventKind) String() string {
	switch k {
	case NavigationStarted:
		return "started"
	case NavigationCommitted:
		return "committed"
	case NavigationFailed:
		return "failed"
	case NavigationSameDocumentPush:
		return "same-document-push"
	case NavigationSameDocumentReplace:
		return "same-document-replace"
	case NavigationSameDocumentTraverse:
		return "same-document-traverse"
	default:
		return "unknown"
	}
}

// PresentationHint hints how a navigation transition should be presented.
type PresentationHint uint8

const (
	PresentationPush PresentationHint = iota
	PresentationReplace
	PresentationModal
	PresentationPopToRoot
	PresentationSheet
	PresentationFullScreenCover
)

// String returns the canonical presentation hint name.
func (h PresentationHint) String() string {
	switch h {
	case PresentationPush:
		return "push"
	case PresentationReplace:
		return "replace"
	case PresentationModal:
		return "modal"
	case PresentationPopToRoot:
		return "pop-to-root"
	case PresentationSheet:
		return "sheet"
	case PresentationFullScreenCover:
		return "full-screen-cover"
	default:
		return "push"
	}
}

// NavigationEvent describes a tab navigation lifecycle transition.
type NavigationEvent struct {
	TabID            TabID
	Kind             NavigationEventKind
	URL              string
	Title            string
	StatusCode       int
	Error            string
	IsOffline        bool
	PresentationHint PresentationHint
	EntryIndex       int
	CanGoBack        bool
	CanGoForward     bool
}

// ConnectionStateKind identifies the current connectivity/lifecycle state of a tab.
type ConnectionStateKind uint8

const (
	ConnectionConnecting ConnectionStateKind = iota
	ConnectionConnected
	ConnectionDisconnected
	ConnectionError
	ConnectionLaunch
)

// String returns the canonical wire name for k.
func (k ConnectionStateKind) String() string {
	switch k {
	case ConnectionLaunch:
		return "launch"
	case ConnectionConnecting:
		return "connecting"
	case ConnectionConnected:
		return "connected"
	case ConnectionDisconnected:
		return "disconnected"
	case ConnectionError:
		return "error"
	default:
		return "unknown"
	}
}

// ConnectionState represents a tab's live connection status and failure context.
type ConnectionState struct {
	Kind       ConnectionStateKind
	Reason     string
	URL        string
	StatusCode int
	IsOffline  bool
}

// LifecycleTemplateKind returns the matching VML §5 lifecycle template kind
// for this connection state, or ("", false) when connected.
func (c ConnectionState) LifecycleTemplateKind() (LifecycleTemplateKind, bool) {
	switch c.Kind {
	case ConnectionLaunch:
		return LifecycleLaunch, true
	case ConnectionConnecting:
		return LifecycleConnecting, true
	case ConnectionDisconnected:
		return LifecycleDisconnected, true
	case ConnectionError:
		if c.StatusCode == 404 {
			return LifecycleNotFound, true
		}
		return LifecycleError, true
	default:
		return "", false
	}
}

// FontStyle classifies a CSS/VML @font-face style (crane-mock v0.3.0).
type FontStyle uint8

const (
	FontStyleNormal  FontStyle = 0
	FontStyleItalic  FontStyle = 1
	FontStyleOblique FontStyle = 2
)

// FontDisplay classifies a CSS/VML @font-face font-display policy (crane-mock v0.3.0).
type FontDisplay uint8

const (
	FontDisplayAuto     FontDisplay = 0
	FontDisplayBlock    FontDisplay = 1
	FontDisplaySwap     FontDisplay = 2
	FontDisplayFallback FontDisplay = 3
	FontDisplayOptional FontDisplay = 4
)

// FontFacePayload carries a CRANE_EVENT_FONT_FACE (kind=7) font declaration
// and optional raw binary font data (NOT UTF-8 validated).
type FontFacePayload struct {
	NodeID    NodeID
	Family    string
	Weight    uint16
	Style     FontStyle
	Display   FontDisplay
	SrcURL    *string
	FontBytes []byte
}

// CSSEnv carries physical TRBL safe-area insets and keyboard height in logical
// units (`crane_mock_host_set_css_env` wire v0.3.0).
type CSSEnv struct {
	SafeAreaTop    float64
	SafeAreaRight  float64
	SafeAreaBottom float64
	SafeAreaLeft   float64
	KeyboardHeight float64
}

// MARK: - Dialect Manifest, DevTools, Preferences, Reachability & Console (crane-mock v0.2.0)

// ControlStateSchema identifies the control state schema declared in a DialectManifest.
type ControlStateSchema uint8

const (
	ControlStateSchemaNone      ControlStateSchema = 0
	ControlStateSchemaText      ControlStateSchema = 1
	ControlStateSchemaChecked   ControlStateSchema = 2
	ControlStateSchemaSelection ControlStateSchema = 3
	ControlStateSchemaNumeric   ControlStateSchema = 4
	ControlStateSchemaDate      ControlStateSchema = 5
	ControlStateSchemaMultiDate ControlStateSchema = 6
	ControlStateSchemaColor     ControlStateSchema = 7
)

// ElementDefinitionSpec describes a dialect or custom element registered in a
// DialectManifest (aligned 1:1 with `FYRE_WIRE_V1` ElementDefinitionSpec).
type ElementDefinitionSpec struct {
	TagName                  string             `json:"tagName"`
	ObservedAttributes       []string           `json:"observedAttributes,omitempty"`
	FormAssociated           bool               `json:"formAssociated,omitempty"`
	ControlStateSchema       ControlStateSchema `json:"controlStateSchema,omitempty"`
	DefaultARIARole          string             `json:"defaultAriaRole,omitempty"`
	TemplateSlots            []string           `json:"templateSlots,omitempty"`
	ContextSpecificModifiers bool               `json:"contextSpecificModifiers,omitempty"`
	JSProperties             []string           `json:"jsProperties,omitempty"`
	JSMethods                []string           `json:"jsMethods,omitempty"`
	DispatchedEvents         []string           `json:"dispatchedEvents,omitempty"`
}

// DialectManifest publishes a Fyre client's full dialect schema, elements,
// modifiers, native functions, and capability IDs at boot time (`FYRE_WIRE_V1`).
type DialectManifest struct {
	Dialect         string                  `json:"dialect"`
	ContentType     string                  `json:"contentType"`
	VSSMediaType    string                  `json:"vssMediaType"`
	Elements        []ElementDefinitionSpec `json:"elements,omitempty"`
	Modifiers       []string                `json:"modifiers,omitempty"`
	NativeFunctions []string                `json:"nativeFunctions,omitempty"`
	CapabilityIDs   []string                `json:"capabilityIds,omitempty"`
}

// DevToolsOptions configures the mock host & local DevTools / MCP server.
type DevToolsOptions struct {
	Enabled   bool   `json:"enabled"`
	Host      string `json:"host"`
	Port      uint16 `json:"port"`
	EnableMCP bool   `json:"enableMcp"`
	MCPPort   uint16 `json:"mcpPort"`
}

// DevToolsInfo reports active DevTools / MCP endpoints returned by StartDevTools.
type DevToolsInfo struct {
	Active       bool   `json:"active"`
	InspectorURL string `json:"inspectorUrl"`
	FrontendURL  string `json:"frontendUrl"`
	MCPURL       string `json:"mcpUrl"`
	Port         uint16 `json:"port"`
}

// ReachabilityState describes live network reachability reported to the host.
type ReachabilityState struct {
	IsConnected   bool   `json:"isConnected"`
	IsExpensive   bool   `json:"isExpensive"`
	IsConstrained bool   `json:"isConstrained"`
	InterfaceKind string `json:"interfaceKind"`
}

// UserPreferences conveys user accessibility/appearance preferences to the host.
type UserPreferences struct {
	ColorScheme   ColorScheme `json:"colorScheme"`
	ReducedMotion bool        `json:"reducedMotion"`
	HighContrast  bool        `json:"highContrast"`
}

// MemoryPressureLevel classifies OS/runtime memory pressure notifications.
type MemoryPressureLevel uint8

const (
	MemoryPressureNormal   MemoryPressureLevel = 0
	MemoryPressureWarning  MemoryPressureLevel = 1
	MemoryPressureCritical MemoryPressureLevel = 2
)

// ConsoleLevel classifies host console output events (`CRANE_EVENT_CONSOLE`).
type ConsoleLevel uint8

const (
	ConsoleDebug   ConsoleLevel = 0
	ConsoleLog     ConsoleLevel = 1
	ConsoleInfo    ConsoleLevel = 2
	ConsoleWarning ConsoleLevel = 3
	ConsoleError   ConsoleLevel = 4
)

// String returns the canonical console level name.
func (l ConsoleLevel) String() string {
	switch l {
	case ConsoleDebug:
		return "debug"
	case ConsoleLog:
		return "log"
	case ConsoleInfo:
		return "info"
	case ConsoleWarning:
		return "warning"
	case ConsoleError:
		return "error"
	default:
		return "log"
	}
}

// ConsoleEvent represents a message emitted via `CRANE_EVENT_CONSOLE`.
type ConsoleEvent struct {
	Level   ConsoleLevel
	Message string
}

// Wire kind constants matching `crane_wire_kind` in `crane_mock.h`.
const (
	WireKindSubtreeNode     uint32 = 1
	WireKindRenderCommit    uint32 = 2
	WireKindInputEvent      uint32 = 3
	WireKindNavigationEvent uint32 = 4
	WireKindClientProfile   uint32 = 5
	WireKindDialectManifest uint32 = 6
)

// MARK: - VML §5 Lifecycle Templates & 4-Tier Cascade

// LifecycleTemplateKind identifies a VML §5 `<head>` lifecycle template slot.
type LifecycleTemplateKind string

const (
	LifecycleLaunch       LifecycleTemplateKind = "launch"
	LifecycleConnecting   LifecycleTemplateKind = "connecting"
	LifecycleDisconnected LifecycleTemplateKind = "disconnected"
	LifecycleError        LifecycleTemplateKind = "error"
	LifecycleNotFound     LifecycleTemplateKind = "not-found"
)

// ParseLifecycleTemplateKind parses a wire name into a LifecycleTemplateKind.
func ParseLifecycleTemplateKind(raw string) (LifecycleTemplateKind, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(LifecycleLaunch):
		return LifecycleLaunch, true
	case string(LifecycleConnecting):
		return LifecycleConnecting, true
	case string(LifecycleDisconnected):
		return LifecycleDisconnected, true
	case string(LifecycleError):
		return LifecycleError, true
	case string(LifecycleNotFound):
		return LifecycleNotFound, true
	default:
		return "", false
	}
}

// LifecyclePresentation controls how a lifecycle template is presented over live content.
type LifecyclePresentation string

const (
	LifecyclePresentationAutomatic LifecyclePresentation = "automatic"
	LifecyclePresentationOverlay   LifecyclePresentation = "overlay"
	LifecyclePresentationReplace   LifecyclePresentation = "replace"
)

// ParseLifecyclePresentation parses a presentation mode, defaulting to Automatic.
func ParseLifecyclePresentation(raw string) LifecyclePresentation {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(LifecyclePresentationOverlay):
		return LifecyclePresentationOverlay
	case string(LifecyclePresentationReplace):
		return LifecyclePresentationReplace
	default:
		return LifecyclePresentationAutomatic
	}
}

// LifecycleTemplateTier identifies which tier of the VML §5 4-tier cascade supplied a template.
type LifecycleTemplateTier uint8

const (
	// LifecycleTierLive is Tier 1: live remote `<head>` in memory for the origin.
	LifecycleTierLive LifecycleTemplateTier = iota + 1
	// LifecycleTierPersisted is Tier 2: persisted per-origin `<head>` cache.
	LifecycleTierPersisted
	// LifecycleTierBundled is Tier 3: app-bundled lifecycle templates.
	LifecycleTierBundled
	// LifecycleTierBuiltIn is Tier 4: built-in Bubble Tea client fallback templates.
	LifecycleTierBuiltIn
)

// String returns a human-readable tier label.
func (t LifecycleTemplateTier) String() string {
	switch t {
	case LifecycleTierLive:
		return "live"
	case LifecycleTierPersisted:
		return "persisted"
	case LifecycleTierBundled:
		return "bundled"
	case LifecycleTierBuiltIn:
		return "built-in"
	default:
		return "unknown"
	}
}

// LifecycleTemplate represents a resolved VML §5 lifecycle template.
type LifecycleTemplate struct {
	Kind         LifecycleTemplateKind
	Presentation LifecyclePresentation
	Subtree      *SubtreeNode
	Tier         LifecycleTemplateTier
}

// Clone returns an independent deep copy of t.
func (t *LifecycleTemplate) Clone() *LifecycleTemplate {
	if t == nil {
		return nil
	}
	return &LifecycleTemplate{
		Kind:         t.Kind,
		Presentation: t.Presentation,
		Subtree:      t.Subtree.Clone(),
		Tier:         t.Tier,
	}
}

// DefaultMaxLifecycleCacheBytesPerOrigin caps persisted per-origin lifecycle template storage (128 KiB).
const DefaultMaxLifecycleCacheBytesPerOrigin = 128 * 1024

// DefaultMaxLifecycleOrigins bounds the number of origins retained in both
// Tier 1 (live) and Tier 2 (persisted) LRU caches per client-spec v1.2.0 §9.2.
const DefaultMaxLifecycleOrigins = 32

const defaultLocalOrigin = "fyre://local"

// LifecycleTemplateStore implements the VML §5 4-tier lifecycle template cascade:
//
//  1. Live `<head>` (in-memory per canonical origin, 32-origin LRU)
//  2. Persisted `<head>` (per-origin memory/disk cache, 32-origin LRU, 128 KiB/origin)
//  3. App-Bundled templates
//  4. Built-in Bubble Tea defaults
type LifecycleTemplateStore struct {
	mu                sync.RWMutex
	cacheDir          string
	maxBytesPerOrigin int
	maxOrigins        int
	live              map[string]map[LifecycleTemplateKind]*LifecycleTemplate
	liveLRU           []string
	persisted         map[string]map[LifecycleTemplateKind]*LifecycleTemplate
	persistedLRU      []string
	diskLoaded        map[string]bool
	bundled           map[LifecycleTemplateKind]*LifecycleTemplate
	builtIn           map[LifecycleTemplateKind]*LifecycleTemplate
}

// NewLifecycleTemplateStore creates a LifecycleTemplateStore pre-populated with
// Tier 4 built-in Bubble Tea defaults. If cacheDir is non-empty, Tier 2 templates
// are also persisted to disk per origin up to DefaultMaxLifecycleCacheBytesPerOrigin
// with a bounded 32-origin LRU eviction policy.
func NewLifecycleTemplateStore(cacheDir string) *LifecycleTemplateStore {
	s := &LifecycleTemplateStore{
		cacheDir:          cacheDir,
		maxBytesPerOrigin: DefaultMaxLifecycleCacheBytesPerOrigin,
		maxOrigins:        DefaultMaxLifecycleOrigins,
		live:              make(map[string]map[LifecycleTemplateKind]*LifecycleTemplate),
		persisted:         make(map[string]map[LifecycleTemplateKind]*LifecycleTemplate),
		diskLoaded:        make(map[string]bool),
		bundled:           make(map[LifecycleTemplateKind]*LifecycleTemplate),
		builtIn:           defaultBuiltInLifecycleTemplates(),
	}
	return s
}

func touchOriginLRU(order []string, origin string) []string {
	for i, existing := range order {
		if existing == origin {
			copy(order[i:], order[i+1:])
			order[len(order)-1] = origin
			return order
		}
	}
	return append(order, origin)
}

func removeOriginLRU(order []string, origin string) []string {
	for i, existing := range order {
		if existing == origin {
			copy(order[i:], order[i+1:])
			return order[:len(order)-1]
		}
	}
	return order
}

func (s *LifecycleTemplateStore) touchLiveLocked(origin string) {
	s.liveLRU = touchOriginLRU(s.liveLRU, origin)
	for len(s.liveLRU) > s.maxOrigins {
		evict := s.liveLRU[0]
		s.liveLRU = s.liveLRU[1:]
		delete(s.live, evict)
	}
}

func (s *LifecycleTemplateStore) touchPersistedLocked(origin string) {
	s.persistedLRU = touchOriginLRU(s.persistedLRU, origin)
	for len(s.persistedLRU) > s.maxOrigins {
		evict := s.persistedLRU[0]
		s.persistedLRU = s.persistedLRU[1:]
		delete(s.persisted, evict)
		delete(s.diskLoaded, evict)
		if s.cacheDir != "" {
			_ = os.Remove(s.diskCachePath(evict))
		}
	}
}

// LiveOriginCount returns the number of canonical origins cached in Tier 1.
func (s *LifecycleTemplateStore) LiveOriginCount() int {
	if s == nil {
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.live)
}

// PersistedOriginCount returns the number of canonical origins cached in Tier 2.
func (s *LifecycleTemplateStore) PersistedOriginCount() int {
	if s == nil {
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.persisted)
}

// CacheDir returns the configured Tier 2 per-origin disk cache directory (empty if in-memory only).
func (s *LifecycleTemplateStore) CacheDir() string {
	if s == nil {
		return ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cacheDir
}

// OriginKey normalizes a raw URL to `scheme://host[:port]` for per-origin cache scoping.
func OriginKey(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return defaultLocalOrigin
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" || u.Hostname() == "" {
		return defaultLocalOrigin
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port == "" || (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		return scheme + "://" + host
	}
	return scheme + "://" + host + ":" + port
}

// IngestHead ingests Tier 1 live `<head>` lifecycle templates for originURL and
// merges them into Tier 2 persisted storage.
//
// Per VML §5, documents whose `<head>` omits lifecycle templates NEVER wipe
// previously cached templates for that origin.
func (s *LifecycleTemplateStore) IngestHead(originURL string, head HeadMetadata) {
	if len(head.Templates) == 0 {
		return
	}
	origin := OriginKey(originURL)

	s.mu.Lock()
	defer s.mu.Unlock()

	liveMap := s.live[origin]
	if liveMap == nil {
		liveMap = make(map[LifecycleTemplateKind]*LifecycleTemplate)
		s.live[origin] = liveMap
	}

	s.ensureDiskLoadedLocked(origin)
	persistedMap := s.persisted[origin]
	if persistedMap == nil {
		persistedMap = make(map[LifecycleTemplateKind]*LifecycleTemplate)
		s.persisted[origin] = persistedMap
	}

	for kind, tmpl := range head.Templates {
		if tmpl == nil {
			continue
		}
		liveCopy := tmpl.Clone()
		liveCopy.Tier = LifecycleTierLive
		liveMap[kind] = liveCopy

		persistedCopy := tmpl.Clone()
		persistedCopy.Tier = LifecycleTierPersisted
		persistedMap[kind] = persistedCopy
	}
	s.touchLiveLocked(origin)
	s.touchPersistedLocked(origin)

	if s.cacheDir != "" {
		s.persistOriginToDiskLocked(origin, persistedMap)
	}
}

// SetLive registers a Tier 1 live `<head>` template for originURL.
func (s *LifecycleTemplateStore) SetLive(originURL string, tmpl *LifecycleTemplate) {
	if tmpl == nil {
		return
	}
	origin := OriginKey(originURL)
	s.mu.Lock()
	defer s.mu.Unlock()

	liveMap := s.live[origin]
	if liveMap == nil {
		liveMap = make(map[LifecycleTemplateKind]*LifecycleTemplate)
		s.live[origin] = liveMap
	}
	cp := tmpl.Clone()
	cp.Tier = LifecycleTierLive
	liveMap[cp.Kind] = cp
	s.touchLiveLocked(origin)
}

// SetPersisted registers a Tier 2 persisted `<head>` template for originURL.
func (s *LifecycleTemplateStore) SetPersisted(originURL string, tmpl *LifecycleTemplate) {
	if tmpl == nil {
		return
	}
	origin := OriginKey(originURL)
	s.mu.Lock()
	defer s.mu.Unlock()

	s.ensureDiskLoadedLocked(origin)
	persistedMap := s.persisted[origin]
	if persistedMap == nil {
		persistedMap = make(map[LifecycleTemplateKind]*LifecycleTemplate)
		s.persisted[origin] = persistedMap
	}
	cp := tmpl.Clone()
	cp.Tier = LifecycleTierPersisted
	persistedMap[cp.Kind] = cp
	s.touchPersistedLocked(origin)

	if s.cacheDir != "" {
		s.persistOriginToDiskLocked(origin, persistedMap)
	}
}

// SetBundled registers a Tier 3 app-bundled template.
func (s *LifecycleTemplateStore) SetBundled(tmpl *LifecycleTemplate) {
	if tmpl == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := tmpl.Clone()
	cp.Tier = LifecycleTierBundled
	s.bundled[cp.Kind] = cp
}

// RegisterBundledVML parses a VML document and registers any `<head>` lifecycle
// templates it defines into Tier 3 (App-Bundled).
func (s *LifecycleTemplateStore) RegisterBundledVML(vml string) error {
	doc, err := ParseVML(vml)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for kind, tmpl := range doc.Head.Templates {
		if tmpl == nil {
			continue
		}
		cp := tmpl.Clone()
		cp.Tier = LifecycleTierBundled
		s.bundled[kind] = cp
	}
	return nil
}

// SetBuiltIn overrides a Tier 4 built-in fallback template.
func (s *LifecycleTemplateStore) SetBuiltIn(tmpl *LifecycleTemplate) {
	if tmpl == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := tmpl.Clone()
	cp.Tier = LifecycleTierBuiltIn
	s.builtIn[cp.Kind] = cp
}

// ClearLive clears Tier 1 live `<head>` templates. When originURL is empty, all
// origins' live templates are cleared while keeping Tier 2 persisted caches intact.
func (s *LifecycleTemplateStore) ClearLive(originURL string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.TrimSpace(originURL) == "" {
		s.live = make(map[string]map[LifecycleTemplateKind]*LifecycleTemplate)
		s.liveLRU = nil
		return
	}
	origin := OriginKey(originURL)
	delete(s.live, origin)
	s.liveLRU = removeOriginLRU(s.liveLRU, origin)
}

// ClearPersisted clears Tier 2 persisted templates (in memory and on disk).
func (s *LifecycleTemplateStore) ClearPersisted(originURL string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.TrimSpace(originURL) == "" {
		s.persisted = make(map[string]map[LifecycleTemplateKind]*LifecycleTemplate)
		s.persistedLRU = nil
		s.diskLoaded = make(map[string]bool)
		if s.cacheDir != "" {
			if entries, err := os.ReadDir(s.cacheDir); err == nil {
				for _, e := range entries {
					if strings.HasPrefix(e.Name(), "lifecycle-") && strings.HasSuffix(e.Name(), ".vml") {
						_ = os.Remove(filepath.Join(s.cacheDir, e.Name()))
					}
				}
			}
		}
		return
	}
	origin := OriginKey(originURL)
	delete(s.persisted, origin)
	s.persistedLRU = removeOriginLRU(s.persistedLRU, origin)
	delete(s.diskLoaded, origin)
	if s.cacheDir != "" {
		_ = os.Remove(s.diskCachePath(origin))
	}
}

// Resolve selects the highest-precedence template for (kind, originURL) across
// the 4-tier cascade: Live <head> > Persisted <head> > App-Bundled > Built-in.
func (s *LifecycleTemplateStore) Resolve(kind LifecycleTemplateKind, originURL string) *LifecycleTemplate {
	origin := OriginKey(originURL)

	s.mu.Lock()
	defer s.mu.Unlock()

	if liveMap, ok := s.live[origin]; ok {
		if tmpl, ok := liveMap[kind]; ok && tmpl != nil {
			s.touchLiveLocked(origin)
			return tmpl.Clone()
		}
	}

	s.ensureDiskLoadedLocked(origin)
	if persistedMap, ok := s.persisted[origin]; ok {
		if tmpl, ok := persistedMap[kind]; ok && tmpl != nil {
			s.touchPersistedLocked(origin)
			return tmpl.Clone()
		}
	}

	if tmpl, ok := s.bundled[kind]; ok && tmpl != nil {
		return tmpl.Clone()
	}

	if tmpl, ok := s.builtIn[kind]; ok && tmpl != nil {
		return tmpl.Clone()
	}

	return nil
}

func (s *LifecycleTemplateStore) ensureDiskLoadedLocked(origin string) {
	if s.cacheDir == "" || s.diskLoaded[origin] {
		return
	}
	s.diskLoaded[origin] = true
	path := s.diskCachePath(origin)
	info, err := os.Stat(path)
	if err != nil || info.IsDir() || info.Size() <= 0 || info.Size() > int64(s.maxBytesPerOrigin) {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	doc, err := ParseVML(string(data))
	if err != nil || len(doc.Head.Templates) == 0 {
		return
	}
	persistedMap := s.persisted[origin]
	if persistedMap == nil {
		persistedMap = make(map[LifecycleTemplateKind]*LifecycleTemplate)
		s.persisted[origin] = persistedMap
	}
	for kind, tmpl := range doc.Head.Templates {
		if tmpl == nil {
			continue
		}
		if _, exists := persistedMap[kind]; !exists {
			cp := tmpl.Clone()
			cp.Tier = LifecycleTierPersisted
			persistedMap[kind] = cp
		}
	}
}

func (s *LifecycleTemplateStore) persistOriginToDiskLocked(origin string, templates map[LifecycleTemplateKind]*LifecycleTemplate) {
	if s.cacheDir == "" {
		return
	}
	var sb strings.Builder
	sb.WriteString("<vml><head>")
	ordered := []LifecycleTemplateKind{
		LifecycleLaunch,
		LifecycleConnecting,
		LifecycleDisconnected,
		LifecycleError,
		LifecycleNotFound,
	}
	for _, kind := range ordered {
		tmpl := templates[kind]
		if tmpl == nil || tmpl.Subtree == nil {
			continue
		}
		fmt.Fprintf(&sb, `<template name="%s" presentation="%s">`, kind, tmpl.Presentation)
		sb.WriteString(SerializeVML(tmpl.Subtree))
		sb.WriteString("</template>")
	}
	sb.WriteString("</head></vml>")

	payload := []byte(sb.String())
	if len(payload) > s.maxBytesPerOrigin {
		return
	}
	if err := os.MkdirAll(s.cacheDir, 0o755); err != nil {
		return
	}
	dst := s.diskCachePath(origin)
	f, err := os.CreateTemp(s.cacheDir, ".lifecycle-*.tmp")
	if err != nil {
		return
	}
	tmp := f.Name()
	if _, err := f.Write(payload); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.WriteFile(dst, payload, 0o644)
		_ = os.Remove(tmp)
	}
}

func (s *LifecycleTemplateStore) diskCachePath(origin string) string {
	sum := sha256.Sum256([]byte(origin))
	return filepath.Join(s.cacheDir, "lifecycle-"+hex.EncodeToString(sum[:])+".vml")
}

func defaultBuiltInLifecycleTemplates() map[LifecycleTemplateKind]*LifecycleTemplate {
	makeDefault := func(kind LifecycleTemplateKind, pres LifecyclePresentation, title, subtitle string) *LifecycleTemplate {
		return &LifecycleTemplate{
			Kind:         kind,
			Presentation: pres,
			Tier:         LifecycleTierBuiltIn,
			Subtree: &SubtreeNode{
				ID:   1,
				Kind: NodeKindElement,
				Tag:  "Box",
				Attributes: map[string]string{
					"class": "fyre-lifecycle fyre-lifecycle-" + string(kind),
				},
				Children: []*SubtreeNode{
					{
						ID:   2,
						Kind: NodeKindElement,
						Tag:  "Text",
						Attributes: map[string]string{
							"class": "fyre-lifecycle-title",
						},
						Children: []*SubtreeNode{
							{ID: 3, Kind: NodeKindText, Text: title},
						},
					},
					{
						ID:   4,
						Kind: NodeKindElement,
						Tag:  "Text",
						Attributes: map[string]string{
							"class": "fyre-lifecycle-message",
						},
						Children: []*SubtreeNode{
							{ID: 5, Kind: NodeKindText, Text: subtitle},
						},
					},
				},
			},
		}
	}
	return map[LifecycleTemplateKind]*LifecycleTemplate{
		LifecycleLaunch: makeDefault(
			LifecycleLaunch,
			LifecyclePresentationReplace,
			"Starting...",
			"Preparing Fyre Bubble Tea session.",
		),
		LifecycleConnecting: makeDefault(
			LifecycleConnecting,
			LifecyclePresentationOverlay,
			"Connecting...",
			"Establishing session with Fyre server.",
		),
		LifecycleDisconnected: makeDefault(
			LifecycleDisconnected,
			LifecyclePresentationOverlay,
			"Disconnected",
			"Connection lost. Press r to retry.",
		),
		LifecycleError: makeDefault(
			LifecycleError,
			LifecyclePresentationReplace,
			"Error",
			"Unable to load view. Press r to retry.",
		),
		LifecycleNotFound: makeDefault(
			LifecycleNotFound,
			LifecyclePresentationReplace,
			"Not Found (404)",
			"The requested route does not exist.",
		),
	}
}

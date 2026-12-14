package fyrebubbletea

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"charm.land/lipgloss/v2"

	"github.com/fyre-project/fyre-bubbletea/pkg/fyrebridge"
)

// ElementDescriptor describes a built-in or custom Bubble Tea VML element for
// dialect manifest publication, WAI-ARIA defaults, and tag-casing diagnostics.
type ElementDescriptor struct {
	TagName                  string
	ObservedAttributes       []string
	FormAssociated           bool
	ControlStateSchema       fyrebridge.ControlStateSchema
	DefaultARIARole          string
	TemplateSlots            []string
	ContextSpecificModifiers bool
	JSProperties             []string
	JSMethods                []string
	DispatchedEvents         []string
}

// ToWireSpec converts d to a `FYRE_WIRE_V1` fyrebridge.ElementDefinitionSpec.
func (d ElementDescriptor) ToWireSpec() fyrebridge.ElementDefinitionSpec {
	return fyrebridge.ElementDefinitionSpec{
		TagName:                  d.TagName,
		ObservedAttributes:       append([]string(nil), d.ObservedAttributes...),
		FormAssociated:           d.FormAssociated,
		ControlStateSchema:       d.ControlStateSchema,
		DefaultARIARole:          d.DefaultARIARole,
		TemplateSlots:            append([]string(nil), d.TemplateSlots...),
		ContextSpecificModifiers: d.ContextSpecificModifiers,
		JSProperties:             append([]string(nil), d.JSProperties...),
		JSMethods:                append([]string(nil), d.JSMethods...),
		DispatchedEvents:         append([]string(nil), d.DispatchedEvents...),
	}
}

// ElementRenderer renders a custom VML element into a terminal string.
// Any panic raised inside an ElementRenderer is isolated by the fault boundary
// and recorded as `FYRE-VIEW-001`.
type ElementRenderer func(node *fyrebridge.SubtreeNode, ctx *RenderContext, maxWidth int) string

// NativeFunction is an invocable JS->Native function registered on ElementRegistry.
type NativeFunction func(tabID fyrebridge.TabID, nodeID fyrebridge.NodeID, argJSON string) (string, error)

// reservedEnvelopeTags cannot be overridden by custom elements (matching `crane-mock` & client-spec v1.2.0).
var reservedEnvelopeTags = map[string]bool{
	"vml":      true,
	"head":     true,
	"body":     true,
	"script":   true,
	"style":    true,
	"link":     true,
	"title":    true,
	"meta":     true,
	"template": true,
}

// IsReservedEnvelopeTag reports whether tag is one of the 9 reserved lowercase VML envelope tags.
func IsReservedEnvelopeTag(tag string) bool {
	return reservedEnvelopeTags[strings.TrimSpace(tag)]
}

type registeredElement struct {
	descriptor ElementDescriptor
	renderer   ElementRenderer
}

// ElementRegistry stores built-in and custom Bubble Tea VML element descriptors,
// custom renderers with panic fault boundaries, O(1) case-insensitive tag-casing
// suggestions (`FYRE-TAG-002`), and JS->Native functions.
type ElementRegistry struct {
	mu           sync.RWMutex
	builtins     map[string]ElementDescriptor
	custom       map[string]registeredElement
	lowerIndex   map[string]string // strings.ToLower(tag) -> canonical tag name
	functions    map[string]NativeFunction
	onChanged    func()
}

// NewElementRegistry constructs an ElementRegistry pre-populated with all
// built-in Fyre Bubble Tea element descriptors.
func NewElementRegistry() *ElementRegistry {
	r := &ElementRegistry{
		builtins:   make(map[string]ElementDescriptor),
		custom:     make(map[string]registeredElement),
		lowerIndex: make(map[string]string),
		functions:  make(map[string]NativeFunction),
	}
	for _, d := range builtInElementDescriptors() {
		r.builtins[d.TagName] = d
		low := strings.ToLower(d.TagName)
		if _, exists := r.lowerIndex[low]; !exists {
			r.lowerIndex[low] = d.TagName
		}
	}
	return r
}

func (r *ElementRegistry) setOnChanged(fn func()) {
	r.mu.Lock()
	r.onChanged = fn
	r.mu.Unlock()
}

// RegisterElement registers a custom VML element and optional descriptor metadata.
// Reserved VML envelope tags (`vml`, `head`, `body`, `script`, `style`, `link`,
// `title`, `meta`) and malformed names are rejected.
func (r *ElementRegistry) RegisterElement(tag string, descriptor ElementDescriptor, renderer ElementRenderer) error {
	tag = strings.TrimSpace(tag)
	if tag == "" || (tag[0] >= '0' && tag[0] <= '9') {
		return fmt.Errorf("%s: invalid custom element tag name %q", fyrebridge.DiagTagReserved, tag)
	}
	for i := 0; i < len(tag); i++ {
		if tag[i] <= 0x20 || tag[i] == 0x7f {
			return fmt.Errorf("%s: invalid control/space character in tag name %q", fyrebridge.DiagTagReserved, tag)
		}
	}
	if IsReservedEnvelopeTag(tag) {
		return fmt.Errorf("%s: cannot register reserved VML envelope tag <%s>", fyrebridge.DiagTagReserved, tag)
	}
	if renderer == nil {
		return fmt.Errorf("%s: custom element <%s> requires a non-nil renderer", fyrebridge.DiagViewPanic, tag)
	}
	if descriptor.TagName == "" {
		descriptor.TagName = tag
	}

	r.mu.Lock()
	r.custom[tag] = registeredElement{
		descriptor: descriptor,
		renderer:   renderer,
	}
	low := strings.ToLower(tag)
	if _, exists := r.lowerIndex[low]; !exists {
		r.lowerIndex[low] = tag
	}
	cb := r.onChanged
	r.mu.Unlock()

	if cb != nil {
		cb()
	}
	return nil
}

// UnregisterElement removes a previously registered custom element.
func (r *ElementRegistry) UnregisterElement(tag string) {
	r.mu.Lock()
	delete(r.custom, tag)
	low := strings.ToLower(tag)
	if cur, ok := r.lowerIndex[low]; ok && cur == tag {
		delete(r.lowerIndex, low)
		// Restore built-in canonical name if present.
		for k := range r.builtins {
			if strings.ToLower(k) == low {
				r.lowerIndex[low] = k
				break
			}
		}
	}
	cb := r.onChanged
	r.mu.Unlock()

	if cb != nil {
		cb()
	}
}

// LookupCustom returns the custom ElementRenderer and descriptor for exact-case tag.
func (r *ElementRegistry) LookupCustom(tag string) (ElementDescriptor, ElementRenderer, bool) {
	if r == nil {
		return ElementDescriptor{}, nil, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	reg, ok := r.custom[tag]
	if !ok {
		return ElementDescriptor{}, nil, false
	}
	return reg.descriptor, reg.renderer, true
}

// Descriptor returns the ElementDescriptor for exact-case tag (custom overrides built-in).
func (r *ElementRegistry) Descriptor(tag string) (ElementDescriptor, bool) {
	if r == nil {
		return ElementDescriptor{}, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if reg, ok := r.custom[tag]; ok {
		return reg.descriptor, true
	}
	d, ok := r.builtins[tag]
	return d, ok
}

// SuggestTag performs an O(1) case-insensitive lookup returning the canonical tag
// casing when tag differs only in capitalization (used for `FYRE-TAG-002`).
func (r *ElementRegistry) SuggestTag(tag string) (string, bool) {
	if r == nil || tag == "" {
		return "", false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	canon, ok := r.lowerIndex[strings.ToLower(tag)]
	if !ok || canon == tag {
		return "", false
	}
	return canon, true
}

// HasElement reports whether exact-case tag is registered (built-in or custom).
func (r *ElementRegistry) HasElement(tag string) bool {
	if r == nil {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if _, ok := r.custom[tag]; ok {
		return true
	}
	_, ok := r.builtins[tag]
	return ok
}

// ElementNames returns all registered built-in + custom tag names in sorted order.
func (r *ElementRegistry) ElementNames() []string {
	if r == nil {
		return SupportedElements()
	}
	r.mu.RLock()
	seen := make(map[string]struct{}, len(r.builtins)+len(r.custom))
	for k := range r.builtins {
		seen[k] = struct{}{}
	}
	for k := range r.custom {
		seen[k] = struct{}{}
	}
	r.mu.RUnlock()
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Descriptors returns sorted ElementDescriptors for all built-in + custom tags
// (excluding reserved VML envelope tags so the manifest is valid for crane-mock).
func (r *ElementRegistry) Descriptors() []ElementDescriptor {
	if r == nil {
		return builtInElementDescriptors()
	}
	r.mu.RLock()
	merged := make(map[string]ElementDescriptor, len(r.builtins)+len(r.custom))
	for k, d := range r.builtins {
		if !IsReservedEnvelopeTag(k) {
			merged[k] = d
		}
	}
	for k, reg := range r.custom {
		if !IsReservedEnvelopeTag(k) {
			merged[k] = reg.descriptor
		}
	}
	r.mu.RUnlock()

	keys := make([]string, 0, len(merged))
	for k := range merged {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]ElementDescriptor, len(keys))
	for i, k := range keys {
		out[i] = merged[k]
	}
	return out
}

// RegisterFunction registers a JS->Native element function invoked via
// `crane_mock_host_invoke_native_function` or `ElementRegistry.InvokeFunction`.
func (r *ElementRegistry) RegisterFunction(name string, fn NativeFunction) {
	name = strings.TrimSpace(name)
	if name == "" || fn == nil {
		return
	}
	r.mu.Lock()
	r.functions[name] = fn
	cb := r.onChanged
	r.mu.Unlock()
	if cb != nil {
		cb()
	}
}

// UnregisterFunction removes a registered native function.
func (r *ElementRegistry) UnregisterFunction(name string) {
	r.mu.Lock()
	delete(r.functions, name)
	cb := r.onChanged
	r.mu.Unlock()
	if cb != nil {
		cb()
	}
}

// InvokeFunction executes a registered native function by name with panic recovery.
func (r *ElementRegistry) InvokeFunction(tabID fyrebridge.TabID, nodeID fyrebridge.NodeID, fnName, argJSON string) (res string, err error) {
	if r == nil {
		return "", fmt.Errorf("native function %q not registered", fnName)
	}
	r.mu.RLock()
	fn, ok := r.functions[fnName]
	r.mu.RUnlock()
	if !ok || fn == nil {
		return "", fmt.Errorf("native function %q not registered", fnName)
	}
	defer func() {
		if rec := recover(); rec != nil {
			err = fmt.Errorf("%s: native function %q panicked: %v", fyrebridge.DiagViewPanic, fnName, rec)
			res = ""
		}
	}()
	return fn(tabID, nodeID, argJSON)
}

// FunctionNames returns all registered native function names in sorted order.
func (r *ElementRegistry) FunctionNames() []string {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	out := make([]string, 0, len(r.functions))
	for k := range r.functions {
		out = append(out, k)
	}
	r.mu.RUnlock()
	sort.Strings(out)
	return out
}

// renderCustomWithFaultBoundary runs renderer inside a panic-recovering fault
// boundary, recording `FYRE-VIEW-001` and falling back cleanly if it panics.
func renderCustomWithFaultBoundary(
	node *fyrebridge.SubtreeNode,
	renderer ElementRenderer,
	ctx *RenderContext,
	maxWidth int,
) (block renderedBlock) {
	defer func() {
		if rec := recover(); rec != nil {
			ctx.Diagnostics = append(ctx.Diagnostics, fyrebridge.Diagnostic{
				Severity: fyrebridge.DiagnosticError,
				Code:     fyrebridge.DiagViewPanic,
				Message:  fmt.Sprintf("custom element <%s> panicked during render: %v", node.Tag, rec),
				NodeID:   node.ID,
			})
			block = renderFallbackElementBlock(node, ctx, maxWidth)
		}
	}()
	out := renderer(node, ctx, maxWidth)
	return renderedBlock{text: out}
}

// MARK: - ModifierRegistry

// ModifierHandler applies a custom Lip Gloss / VSS modifier to style.
type ModifierHandler func(style lipgloss.Style, args []string, hints *LayoutHints, opts StyleApplyOptions) (lipgloss.Style, error)

type registeredModifier struct {
	name        string
	allowedTags map[string]bool // empty/nil means allowed on all tags
	handler     ModifierHandler
}

// ModifierRegistry manages custom VSS/Lip Gloss modifiers with an atomic
// generation counter that automatically invalidates the 512-entry LRU style cache.
type ModifierRegistry struct {
	mu         sync.RWMutex
	mods       map[string]registeredModifier // lowercased name -> handler
	names      map[string]string             // lowercased name -> canonical name
	generation atomic.Uint64
	onChanged  func()
}

// NewModifierRegistry constructs an empty ModifierRegistry.
func NewModifierRegistry() *ModifierRegistry {
	r := &ModifierRegistry{
		mods:  make(map[string]registeredModifier),
		names: make(map[string]string),
	}
	r.generation.Store(1)
	return r
}

func (r *ModifierRegistry) setOnChanged(fn func()) {
	r.mu.Lock()
	r.onChanged = fn
	r.mu.Unlock()
}

// Generation returns the monotonically increasing registry generation number.
func (r *ModifierRegistry) Generation() uint64 {
	if r == nil {
		return 0
	}
	return r.generation.Load()
}

// RegisterModifier registers a custom VSS/Lip Gloss modifier. If allowedTags is
// non-empty, applying the modifier to any other element tag emits `FYRE-MOD-003`.
func (r *ModifierRegistry) RegisterModifier(name string, allowedTags []string, handler ModifierHandler) {
	name = strings.TrimSpace(name)
	if name == "" || handler == nil {
		return
	}
	var allowed map[string]bool
	if len(allowedTags) > 0 {
		allowed = make(map[string]bool, len(allowedTags))
		for _, t := range allowedTags {
			if trimmed := strings.TrimSpace(t); trimmed != "" {
				allowed[trimmed] = true
			}
		}
	}
	low := strings.ToLower(name)
	r.mu.Lock()
	r.mods[low] = registeredModifier{
		name:        name,
		allowedTags: allowed,
		handler:     handler,
	}
	r.names[low] = name
	r.generation.Add(1)
	cb := r.onChanged
	r.mu.Unlock()

	if cb != nil {
		cb()
	}
}

// UnregisterModifier removes a custom modifier and bumps the cache generation.
func (r *ModifierRegistry) UnregisterModifier(name string) {
	low := strings.ToLower(strings.TrimSpace(name))
	r.mu.Lock()
	delete(r.mods, low)
	delete(r.names, low)
	r.generation.Add(1)
	cb := r.onChanged
	r.mu.Unlock()

	if cb != nil {
		cb()
	}
}

func (r *ModifierRegistry) lookup(lowerName string) (registeredModifier, bool) {
	if r == nil {
		return registeredModifier{}, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	m, ok := r.mods[lowerName]
	return m, ok
}

// ModifierNames returns all custom registered modifier names in sorted order.
func (r *ModifierRegistry) ModifierNames() []string {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	out := make([]string, 0, len(r.names))
	for _, n := range r.names {
		out = append(out, n)
	}
	r.mu.RUnlock()
	sort.Strings(out)
	return out
}

// builtInElementDescriptors returns canonical descriptors for all built-in
// Bubble Tea VML elements (excluding reserved envelope tags).
func builtInElementDescriptors() []ElementDescriptor {
	return []ElementDescriptor{
		// Layout containers
		{TagName: "VStack", ObservedAttributes: []string{"spacing", "gap", "alignment"}, DefaultARIARole: "group"},
		{TagName: "LazyVStack", ObservedAttributes: []string{"spacing", "gap", "alignment"}, DefaultARIARole: "group"},
		{TagName: "Group", ObservedAttributes: []string{"spacing", "gap", "alignment"}, DefaultARIARole: "group"},
		{TagName: "Column", ObservedAttributes: []string{"spacing", "gap", "alignment"}, DefaultARIARole: "group"},
		{TagName: "HStack", ObservedAttributes: []string{"spacing", "gap", "alignment", "split", "equal"}, DefaultARIARole: "group"},
		{TagName: "Row", ObservedAttributes: []string{"spacing", "gap", "alignment", "header"}, DefaultARIARole: "row"},
		{TagName: "ZStack", ObservedAttributes: []string{"alignment"}, DefaultARIARole: "group"},
		{TagName: "Overlay", ObservedAttributes: []string{"alignment"}, DefaultARIARole: "group"},
		{TagName: "Center", ObservedAttributes: []string{"height"}, DefaultARIARole: "group"},
		{TagName: "Clear", ObservedAttributes: []string{"width", "height"}, DefaultARIARole: "presentation"},
		{TagName: "Box", ObservedAttributes: []string{"border", "padding", "title", "spacing", "fullWidth"}, DefaultARIARole: "region"},
		{TagName: "Card", ObservedAttributes: []string{"border", "padding", "title", "spacing"}, DefaultARIARole: "region"},
		{TagName: "Panel", ObservedAttributes: []string{"border", "padding", "title", "spacing"}, DefaultARIARole: "region"},
		{TagName: "Block", ObservedAttributes: []string{"border", "padding", "title", "spacing"}, DefaultARIARole: "region"},
		{TagName: "Section", ObservedAttributes: []string{"border", "padding", "title", "spacing"}, DefaultARIARole: "region"},
		{TagName: "Grid", ObservedAttributes: []string{"columns", "spacing", "gap"}, DefaultARIARole: "grid"},
		{TagName: "Spacer", ObservedAttributes: []string{"size"}, DefaultARIARole: "presentation"},
		{TagName: "Divider", ObservedAttributes: []string{"label", "title"}, DefaultARIARole: "separator"},
		{TagName: "Rule", ObservedAttributes: []string{"label", "title"}, DefaultARIARole: "separator"},
		{TagName: "ScrollView", ObservedAttributes: []string{"offset", "scrollOffset", "height"}, DefaultARIARole: "region"},
		{TagName: "Viewport", ObservedAttributes: []string{"offset", "scrollOffset", "height"}, DefaultARIARole: "region"},
		{TagName: "Modal", ObservedAttributes: []string{"open", "visible", "title", "presentation"}, DefaultARIARole: "dialog"},
		{TagName: "Popup", ObservedAttributes: []string{"open", "visible", "title"}, DefaultARIARole: "dialog"},

		// Typography & Media
		{TagName: "Text", ObservedAttributes: []string{"variant", "bold", "italic", "underline", "faint", "color", "format", "value", "currency", "decimals", "context"}, DefaultARIARole: "text"},
		{TagName: "Paragraph", ObservedAttributes: []string{"variant", "color"}, DefaultARIARole: "paragraph"},
		{TagName: "Heading", ObservedAttributes: []string{"level", "color"}, DefaultARIARole: "heading"},
		{TagName: "Label", ObservedAttributes: []string{"icon", "systemName", "title", "color"}, DefaultARIARole: "text"},
		{TagName: "Span", ObservedAttributes: []string{"bold", "italic", "underline", "strikethrough", "faint", "color", "bg", "format", "value", "context"}, DefaultARIARole: "text"},
		{TagName: "Markdown", ObservedAttributes: []string{}, DefaultARIARole: "document"},
		{TagName: "Badge", ObservedAttributes: []string{"variant", "label"}, DefaultARIARole: "status"},
		{TagName: "Tag", ObservedAttributes: []string{"variant", "label"}, DefaultARIARole: "status"},
		{TagName: "Code", ObservedAttributes: []string{"block", "language"}, DefaultARIARole: "code"},
		{TagName: "Image", ObservedAttributes: []string{"systemName", "src", "alt", "color", "width", "height"}, DefaultARIARole: "img"},
		{TagName: "AsyncImage", ObservedAttributes: []string{"src", "url", "alt", "width", "height", "mode", "placeholder"}, DefaultARIARole: "img"},

		// Interactive Controls
		{TagName: "Button", ObservedAttributes: []string{"variant", "label", "disabled", "action"}, DefaultARIARole: "button", DispatchedEvents: []string{"activate", "click"}},
		{TagName: "TextInput", ObservedAttributes: []string{"label", "placeholder", "value", "password", "type", "width", "disabled"}, FormAssociated: true, ControlStateSchema: fyrebridge.ControlStateSchemaText, DefaultARIARole: "textbox", JSProperties: []string{"value", "disabled"}, DispatchedEvents: []string{"input", "change"}},
		{TagName: "TextField", ObservedAttributes: []string{"label", "placeholder", "value", "password", "type", "width", "disabled"}, FormAssociated: true, ControlStateSchema: fyrebridge.ControlStateSchemaText, DefaultARIARole: "textbox", JSProperties: []string{"value", "disabled"}, DispatchedEvents: []string{"input", "change"}},
		{TagName: "Input", ObservedAttributes: []string{"label", "placeholder", "value", "password", "type", "width", "disabled"}, FormAssociated: true, ControlStateSchema: fyrebridge.ControlStateSchemaText, DefaultARIARole: "textbox", JSProperties: []string{"value", "disabled"}, DispatchedEvents: []string{"input", "change"}},
		{TagName: "TextArea", ObservedAttributes: []string{"label", "placeholder", "value", "rows", "width", "disabled"}, FormAssociated: true, ControlStateSchema: fyrebridge.ControlStateSchemaText, DefaultARIARole: "textbox", JSProperties: []string{"value", "disabled"}, DispatchedEvents: []string{"input", "change"}},
		{TagName: "SearchBar", ObservedAttributes: []string{"label", "placeholder", "value", "width", "disabled"}, FormAssociated: true, ControlStateSchema: fyrebridge.ControlStateSchemaText, DefaultARIARole: "searchbox", JSProperties: []string{"value", "disabled"}, DispatchedEvents: []string{"input", "change", "submit"}},
		{TagName: "SearchInput", ObservedAttributes: []string{"label", "placeholder", "value", "width", "disabled"}, FormAssociated: true, ControlStateSchema: fyrebridge.ControlStateSchemaText, DefaultARIARole: "searchbox", JSProperties: []string{"value", "disabled"}, DispatchedEvents: []string{"input", "change", "submit"}},
		{TagName: "Checkbox", ObservedAttributes: []string{"checked", "isOn", "label", "disabled"}, FormAssociated: true, ControlStateSchema: fyrebridge.ControlStateSchemaChecked, DefaultARIARole: "checkbox", JSProperties: []string{"checked", "disabled"}, DispatchedEvents: []string{"change", "activate"}},
		{TagName: "Toggle", ObservedAttributes: []string{"checked", "isOn", "label", "disabled"}, FormAssociated: true, ControlStateSchema: fyrebridge.ControlStateSchemaChecked, DefaultARIARole: "switch", JSProperties: []string{"checked", "disabled"}, DispatchedEvents: []string{"change", "activate"}},
		{TagName: "Switch", ObservedAttributes: []string{"checked", "isOn", "label", "disabled"}, FormAssociated: true, ControlStateSchema: fyrebridge.ControlStateSchemaChecked, DefaultARIARole: "switch", JSProperties: []string{"checked", "disabled"}, DispatchedEvents: []string{"change", "activate"}},
		{TagName: "RadioGroup", ObservedAttributes: []string{"label", "value", "selected"}, FormAssociated: true, ControlStateSchema: fyrebridge.ControlStateSchemaSelection, DefaultARIARole: "radiogroup", DispatchedEvents: []string{"change"}},
		{TagName: "RadioItem", ObservedAttributes: []string{"value", "selected", "label", "disabled"}, FormAssociated: true, ControlStateSchema: fyrebridge.ControlStateSchemaChecked, DefaultARIARole: "radio", DispatchedEvents: []string{"change", "activate"}},
		{TagName: "Radio", ObservedAttributes: []string{"value", "checked", "selected", "label", "disabled"}, FormAssociated: true, ControlStateSchema: fyrebridge.ControlStateSchemaChecked, DefaultARIARole: "radio", DispatchedEvents: []string{"change", "activate"}},
		{TagName: "Slider", ObservedAttributes: []string{"label", "value", "min", "max", "step", "disabled"}, FormAssociated: true, ControlStateSchema: fyrebridge.ControlStateSchemaNumeric, DefaultARIARole: "slider", JSProperties: []string{"value", "min", "max"}, DispatchedEvents: []string{"input", "change"}},
		{TagName: "Stepper", ObservedAttributes: []string{"label", "value", "min", "max", "step", "unit", "disabled"}, FormAssociated: true, ControlStateSchema: fyrebridge.ControlStateSchemaNumeric, DefaultARIARole: "spinbutton", JSProperties: []string{"value", "min", "max"}, DispatchedEvents: []string{"change"}},
		{TagName: "NumberInput", ObservedAttributes: []string{"label", "value", "min", "max", "step", "unit", "disabled"}, FormAssociated: true, ControlStateSchema: fyrebridge.ControlStateSchemaNumeric, DefaultARIARole: "spinbutton", JSProperties: []string{"value", "min", "max"}, DispatchedEvents: []string{"input", "change"}},
		{TagName: "Select", ObservedAttributes: []string{"label", "value", "selected", "disabled"}, FormAssociated: true, ControlStateSchema: fyrebridge.ControlStateSchemaSelection, DefaultARIARole: "combobox", DispatchedEvents: []string{"change"}},
		{TagName: "Option", ObservedAttributes: []string{"value", "label", "selected", "disabled"}, DefaultARIARole: "option"},
		{TagName: "Tabs", ObservedAttributes: []string{"selected", "value"}, ControlStateSchema: fyrebridge.ControlStateSchemaSelection, DefaultARIARole: "tablist", DispatchedEvents: []string{"change"}},
		{TagName: "Tab", ObservedAttributes: []string{"value", "label", "title", "selected", "disabled"}, DefaultARIARole: "tab", DispatchedEvents: []string{"activate"}},
		{TagName: "Link", ObservedAttributes: []string{"href", "disabled"}, DefaultARIARole: "link", DispatchedEvents: []string{"activate"}},

		// Data, Charts, Canvas & Motion
		{TagName: "List", ObservedAttributes: []string{"selection", "selected"}, ControlStateSchema: fyrebridge.ControlStateSchemaSelection, DefaultARIARole: "list", DispatchedEvents: []string{"change"}},
		{TagName: "ListItem", ObservedAttributes: []string{"value", "title", "label", "subtitle", "meta", "badge", "selected", "disabled"}, DefaultARIARole: "listitem", DispatchedEvents: []string{"activate"}},
		{TagName: "Table", ObservedAttributes: []string{"headers", "selection"}, ControlStateSchema: fyrebridge.ControlStateSchemaSelection, DefaultARIARole: "table", DispatchedEvents: []string{"activate"}},
		{TagName: "Cell", ObservedAttributes: []string{}, DefaultARIARole: "cell"},
		{TagName: "Header", ObservedAttributes: []string{}, DefaultARIARole: "columnheader"},
		{TagName: "Progress", ObservedAttributes: []string{"label", "value", "min", "max", "animated"}, ControlStateSchema: fyrebridge.ControlStateSchemaNumeric, DefaultARIARole: "progressbar"},
		{TagName: "Gauge", ObservedAttributes: []string{"label", "value", "min", "max", "animated"}, ControlStateSchema: fyrebridge.ControlStateSchemaNumeric, DefaultARIARole: "meter"},
		{TagName: "LineGauge", ObservedAttributes: []string{"label", "value", "min", "max", "color", "filledChar", "unfilledChar", "animated"}, ControlStateSchema: fyrebridge.ControlStateSchemaNumeric, DefaultARIARole: "meter"},
		{TagName: "Sparkline", ObservedAttributes: []string{"label", "values"}, DefaultARIARole: "img"},
		{TagName: "BarChart", ObservedAttributes: []string{"data"}, DefaultARIARole: "img"},
		{TagName: "Bar", ObservedAttributes: []string{"label", "value", "color"}, DefaultARIARole: "img"},
		{TagName: "Canvas", ObservedAttributes: []string{"width", "height", "marker", "xMin", "xMax", "yMin", "yMax", "title", "border"}, DefaultARIARole: "img"},
		{TagName: "CanvasLine", ObservedAttributes: []string{"x1", "y1", "x2", "y2", "color"}, DefaultARIARole: "presentation"},
		{TagName: "CanvasRect", ObservedAttributes: []string{"x", "y", "width", "height", "fill", "color"}, DefaultARIARole: "presentation"},
		{TagName: "CanvasCircle", ObservedAttributes: []string{"cx", "cy", "r", "fill", "color"}, DefaultARIARole: "presentation"},
		{TagName: "CanvasWave", ObservedAttributes: []string{"amplitude", "frequency", "phase", "offsetY", "color"}, DefaultARIARole: "presentation"},
		{TagName: "CanvasOrbit", ObservedAttributes: []string{"cx", "cy", "rx", "ry", "speed", "points", "color"}, DefaultARIARole: "presentation"},
		{TagName: "Spinner", ObservedAttributes: []string{"kind", "label"}, DefaultARIARole: "status"},
		{TagName: "PhaseAnimator", ObservedAttributes: []string{"phases", "speed", "label"}, DefaultARIARole: "status"},
		{TagName: "AnimatedCounter", ObservedAttributes: []string{"value", "prefix", "suffix", "label", "live", "animated"}, DefaultARIARole: "status"},
	}
}

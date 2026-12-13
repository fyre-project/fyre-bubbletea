package fyrebridge

import (
	"encoding/binary"
	"errors"
	"math"
	"sort"
)

const (
	wireMagic          uint32 = 0x46595201 // "FYR\x01"
	wireMaxTreeNodes          = 500_000
	wireMaxListItems          = 500_000
	wireMaxStringBytes        = 32 * 1024 * 1024
)

var (
	errWireUnexpectedEOF = errors.New("fyrebridge wire: unexpected EOF")
	errWireInvalidMagic  = errors.New("fyrebridge wire: invalid magic")
	errWireInvalidTag    = errors.New("fyrebridge wire: invalid tag")
	errWireLimitExceeded = errors.New("fyrebridge wire: limit exceeded")
)

// Wire enum constants aligned 1:1 with `crane-mock/src/types.zig`.
const (
	wireNodeKindDocument         uint8 = 0
	wireNodeKindElement          uint8 = 1
	wireNodeKindText             uint8 = 2
	wireNodeKindComment          uint8 = 3
	wireNodeKindDocumentType     uint8 = 4
	wireNodeKindDocumentFragment uint8 = 5
	wireNodeKindTemplate         uint8 = 6
)

const (
	wireControlNone      uint8 = 0
	wireControlText      uint8 = 1
	wireControlChecked   uint8 = 2
	wireControlSelection uint8 = 3
	wireControlNumeric   uint8 = 4
	wireControlDate      uint8 = 5
	wireControlMultiDate uint8 = 6
	wireControlColor     uint8 = 7
)

const (
	wireOpResetDocument        uint8 = 0
	wireOpInsertSubtree        uint8 = 1
	wireOpRemoveNode           uint8 = 2
	wireOpSetAttribute         uint8 = 3
	wireOpRemoveAttribute      uint8 = 4
	wireOpSetText              uint8 = 5
	wireOpSetControlState      uint8 = 6
	wireOpSetFocus             uint8 = 7
	wireOpSetInteractionStates uint8 = 8
	wireOpScrollTo             uint8 = 9
	wireOpScrollIntoView       uint8 = 10
	wireOpSetResolvedStyles    uint8 = 11
	wireOpSetInternedStyles    uint8 = 12
)

const (
	wireInputActivate          uint8 = 0
	wireInputEditControl       uint8 = 1
	wireInputKey               uint8 = 2
	wireInputIME               uint8 = 3
	wireInputFocus             uint8 = 4
	wireInputHover             uint8 = 5
	wireInputCustomEvent       uint8 = 6
	wireInputAttributeMutation uint8 = 7
)

const (
	wirePresentationNone            uint8 = 0
	wirePresentationPush            uint8 = 1
	wirePresentationReplace         uint8 = 2
	wirePresentationSheet           uint8 = 3
	wirePresentationFullScreenCover uint8 = 4
	wirePresentationPopToRoot       uint8 = 5
)

const (
	wireColorSchemeLight  uint8 = 0
	wireColorSchemeDark   uint8 = 1
	wireColorSchemeSystem uint8 = 2
)

const (
	wireConsoleDebug   uint8 = 0
	wireConsoleLog     uint8 = 1
	wireConsoleInfo    uint8 = 2
	wireConsoleWarning uint8 = 3
	wireConsoleError   uint8 = 4
)

type wireKV struct {
	Key   string
	Value string
}

type wireControlState struct {
	Tag            uint8
	Text           string
	SelectionStart *int32
	SelectionEnd   *int32
	Checked        bool
	Selection      []string
	NumericValue   float64
	NumericMin     *float64
	NumericMax     *float64
	NumericStep    *float64
	Date           string
	MultiDate      []string
	Color          string
}

type wireSubtreeNode struct {
	ID                NodeID
	Kind              uint8
	TagName           string
	TextValue         string
	Attributes        []wireKV
	ControlState      wireControlState
	InteractionStates uint32
	ResolvedStyles    []string
	HasResolvedStyles bool
	Children          []*wireSubtreeNode
}

type wireRenderOp struct {
	Tag               uint8
	Root              *wireSubtreeNode
	ParentID          NodeID
	PreviousSiblingID *NodeID
	Node              *wireSubtreeNode
	NodeID            NodeID
	FocusNodeID       *NodeID
	Name              string
	Value             string
	Text              string
	ControlState      wireControlState
	InteractionStates uint32
	ScrollX           float64
	ScrollY           float64
	ScrollAnchor      uint8
	Animated          bool
	ResolvedStyles    []string
	HasResolvedStyles bool
	StyleIndices      []uint32
}

type wireRenderCommit struct {
	TabID       TabID
	Sequence    uint64
	TimestampNS uint64
	StyleTable  []string
	Ops         []wireRenderOp
}

type wireNavigationEvent struct {
	TabID            TabID
	Kind             uint8
	URL              string
	Title            *string
	EntryIndex       int32
	EntryKey         string
	PresentationHint uint8
}

type wireNavigationFailure struct {
	TabID      TabID
	URL        string
	Message    string
	StatusCode *int32
	IsOffline  bool
}

type wireConnectionState struct {
	Tag        uint8
	Disconnect *string
	Error      *wireNavigationFailure
}

type wireDialogRequest struct {
	ID          uint64
	TabID       TabID
	Kind        uint8
	Message     string
	DefaultText string
}

type wireDialogResponse struct {
	Accepted bool
	Text     *string
}

type wireConsoleEvent struct {
	Level   uint8
	Message string
}

type wireFontFacePayload struct {
	Family        string
	SourceURL     *string
	Weight        uint16
	Style         uint8
	Display       uint8
	Data          *string
	FileExtension *string
}

type wireInputEvent struct {
	Tag        uint8
	NodeID     NodeID
	OptNodeID  *NodeID
	State      wireControlState
	Key        string
	Code       string
	IsDown     bool
	Modifiers  uint32
	IMEPhase   uint8
	Text       string
	IsHovering bool
	Name       string
	DetailJSON *string
	AttrValue  *string
	EventName  string
}

type wireClientProfile struct {
	Dialect   string
	MediaType string
	Params    []wireKV
}

type wireDialectCapabilities struct {
	Dialect            string
	SupportedElements  []string
	SupportedModifiers []string
	HasSignatureProbe  bool
}

type wireStylesheetLink struct {
	Href       string
	MediaType  *string
	MediaQuery *string
}

type wireInlineStyleBlock struct {
	MediaType *string
	Body      string
}

type wireLifecycleTemplate struct {
	Kind         uint8
	Presentation uint8
	Node         *wireSubtreeNode
}

type wireEnvelopeResult struct {
	Root               *wireSubtreeNode
	Title              *string
	StylesheetLinks    []wireStylesheetLink
	InlineStyles       []wireInlineStyleBlock
	FontFaces          []wireFontFacePayload
	LifecycleTemplates []wireLifecycleTemplate
}

type wireVSSDiagnostic struct {
	Severity uint8 // 0=warning, 1=error
	Message  string
}

type wireVSSParsedStylesheet struct {
	ItemCount   uint32
	TotalRules  uint32
	FontFaces   []wireFontFacePayload
	Diagnostics []wireVSSDiagnostic
}

type wireVSSInlineStyleResult struct {
	CustomProperties []VSSCustomProperty
	Statements       []VSSRuleStatement
	Diagnostics      []wireVSSDiagnostic
}

type wireVSSStylesheetSource struct {
	URL         string
	ContentType *string
	Body        string
}

type wireVSSRegistryEntry struct {
	Key    string
	Source wireVSSStylesheetSource
}

type wireVSSMediaEnv struct {
	ViewportWidth  float64
	ViewportHeight float64
	ScaleFactor    float64
	ColorScheme    uint8
	ReducedMotion  bool
	HighContrast   bool
	Profile        *wireClientProfile
}

type wireVSSResolveRequest struct {
	Root         *wireSubtreeNode
	Stylesheets  []wireVSSStylesheetSource
	Registry     []wireVSSRegistryEntry
	InlineBlocks []wireInlineStyleBlock
	Env          wireVSSMediaEnv
	Capabilities wireDialectCapabilities
}

type wireVSSNodeStyleEntry struct {
	NodeID  NodeID
	Indices []uint32
}

type wireVSSResolveResult struct {
	StyleTable  []string
	NodeStyles  []wireVSSNodeStyleEntry
	FontFaces   []wireFontFacePayload
	Diagnostics []wireVSSDiagnostic
}

type wireTabHistory struct {
	CurrentIndex     int32
	HistoryBaseIndex int32
	URLs             []string
}

// ---- Encoder ----

type wireEncoder struct {
	buf []byte
}

func newWireEncoder(capHint int) *wireEncoder {
	return &wireEncoder{buf: make([]byte, 0, capHint)}
}

func (e *wireEncoder) bytes() []byte      { return e.buf }
func (e *wireEncoder) writeU8(v uint8)    { e.buf = append(e.buf, v) }
func (e *wireEncoder) writeU16(v uint16)  { e.buf = binary.LittleEndian.AppendUint16(e.buf, v) }
func (e *wireEncoder) writeU32(v uint32)  { e.buf = binary.LittleEndian.AppendUint32(e.buf, v) }
func (e *wireEncoder) writeI32(v int32)   { e.buf = binary.LittleEndian.AppendUint32(e.buf, uint32(v)) }
func (e *wireEncoder) writeU64(v uint64)  { e.buf = binary.LittleEndian.AppendUint64(e.buf, v) }
func (e *wireEncoder) writeF64(v float64) { e.writeU64(math.Float64bits(v)) }

func (e *wireEncoder) writeBool(v bool) {
	if v {
		e.buf = append(e.buf, 1)
	} else {
		e.buf = append(e.buf, 0)
	}
}

func (e *wireEncoder) writeStr(s string) {
	e.writeU32(uint32(len(s)))
	e.buf = append(e.buf, s...)
}

func (e *wireEncoder) writeOptStr(s *string) {
	if s == nil {
		e.writeU8(0)
		return
	}
	e.writeU8(1)
	e.writeStr(*s)
}

func (e *wireEncoder) writeOptNodeID(v *NodeID) {
	if v == nil {
		e.writeU8(0)
		return
	}
	e.writeU8(1)
	e.writeU64(uint64(*v))
}

func (e *wireEncoder) writeOptI32(v *int32) {
	if v == nil {
		e.writeU8(0)
		return
	}
	e.writeU8(1)
	e.writeI32(*v)
}

func (e *wireEncoder) writeOptF64(v *float64) {
	if v == nil {
		e.writeU8(0)
		return
	}
	e.writeU8(1)
	e.writeF64(*v)
}

func (e *wireEncoder) writeStrList(items []string) {
	e.writeU32(uint32(len(items)))
	for _, s := range items {
		e.writeStr(s)
	}
}

func (e *wireEncoder) writeOptStrList(present bool, items []string) {
	if !present {
		e.writeU8(0)
		return
	}
	e.writeU8(1)
	e.writeStrList(items)
}

func (e *wireEncoder) writeKVList(items []wireKV) {
	e.writeU32(uint32(len(items)))
	for _, kv := range items {
		e.writeStr(kv.Key)
		e.writeStr(kv.Value)
	}
}

func (e *wireEncoder) writeControlState(cs wireControlState) {
	e.writeU8(cs.Tag)
	switch cs.Tag {
	case wireControlText:
		e.writeStr(cs.Text)
		e.writeOptI32(cs.SelectionStart)
		e.writeOptI32(cs.SelectionEnd)
	case wireControlChecked:
		e.writeBool(cs.Checked)
	case wireControlSelection:
		e.writeStrList(cs.Selection)
	case wireControlNumeric:
		e.writeF64(cs.NumericValue)
		e.writeOptF64(cs.NumericMin)
		e.writeOptF64(cs.NumericMax)
		e.writeOptF64(cs.NumericStep)
	case wireControlDate:
		e.writeStr(cs.Date)
	case wireControlMultiDate:
		e.writeStrList(cs.MultiDate)
	case wireControlColor:
		e.writeStr(cs.Color)
	}
}

// writeSubtreeNode encodes root iteratively in pre-order (safe at 2,500+ depth).
func (e *wireEncoder) writeSubtreeNode(root *wireSubtreeNode) {
	if root == nil {
		return
	}
	stack := []*wireSubtreeNode{root}
	for len(stack) > 0 {
		node := stack[len(stack)-1]
		stack = stack[:len(stack)-1]

		e.writeU64(uint64(node.ID))
		e.writeU8(node.Kind)
		e.writeStr(node.TagName)
		e.writeStr(node.TextValue)
		e.writeKVList(node.Attributes)
		e.writeControlState(node.ControlState)
		e.writeU32(node.InteractionStates)
		e.writeOptStrList(node.HasResolvedStyles, node.ResolvedStyles)
		e.writeU32(uint32(len(node.Children)))

		for i := len(node.Children) - 1; i >= 0; i-- {
			stack = append(stack, node.Children[i])
		}
	}
}

func (e *wireEncoder) writeRenderOp(op wireRenderOp) {
	e.writeU8(op.Tag)
	switch op.Tag {
	case wireOpResetDocument:
		e.writeSubtreeNode(op.Root)
	case wireOpInsertSubtree:
		e.writeU64(uint64(op.ParentID))
		e.writeOptNodeID(op.PreviousSiblingID)
		e.writeSubtreeNode(op.Node)
	case wireOpRemoveNode:
		e.writeU64(uint64(op.NodeID))
	case wireOpSetAttribute:
		e.writeU64(uint64(op.NodeID))
		e.writeStr(op.Name)
		e.writeStr(op.Value)
	case wireOpRemoveAttribute:
		e.writeU64(uint64(op.NodeID))
		e.writeStr(op.Name)
	case wireOpSetText:
		e.writeU64(uint64(op.NodeID))
		e.writeStr(op.Text)
	case wireOpSetControlState:
		e.writeU64(uint64(op.NodeID))
		e.writeControlState(op.ControlState)
	case wireOpSetFocus:
		e.writeOptNodeID(op.FocusNodeID)
	case wireOpSetInteractionStates:
		e.writeU64(uint64(op.NodeID))
		e.writeU32(op.InteractionStates)
	case wireOpScrollTo:
		e.writeU64(uint64(op.NodeID))
		e.writeF64(op.ScrollX)
		e.writeF64(op.ScrollY)
		e.writeBool(op.Animated)
	case wireOpScrollIntoView:
		e.writeU64(uint64(op.NodeID))
		e.writeU8(op.ScrollAnchor)
		e.writeBool(op.Animated)
	case wireOpSetResolvedStyles:
		e.writeU64(uint64(op.NodeID))
		e.writeOptStrList(op.HasResolvedStyles, op.ResolvedStyles)
	case wireOpSetInternedStyles:
		e.writeU64(uint64(op.NodeID))
		e.writeU32(uint32(len(op.StyleIndices)))
		for _, idx := range op.StyleIndices {
			e.writeU32(idx)
		}
	}
}

func (e *wireEncoder) writeOpsList(ops []wireRenderOp) {
	e.writeU32(uint32(len(ops)))
	for _, op := range ops {
		e.writeRenderOp(op)
	}
}

func (e *wireEncoder) writeDialogRequest(req wireDialogRequest) {
	e.writeU64(req.ID)
	e.writeU64(uint64(req.TabID))
	e.writeU8(req.Kind)
	e.writeStr(req.Message)
	e.writeStr(req.DefaultText)
}

func (e *wireEncoder) writeDialogResponse(resp wireDialogResponse) {
	e.writeBool(resp.Accepted)
	e.writeOptStr(resp.Text)
}

func (e *wireEncoder) writeInputEvent(ev wireInputEvent) {
	e.writeU8(ev.Tag)
	switch ev.Tag {
	case wireInputActivate:
		e.writeU64(uint64(ev.NodeID))
	case wireInputEditControl:
		e.writeU64(uint64(ev.NodeID))
		e.writeControlState(ev.State)
	case wireInputKey:
		e.writeOptNodeID(ev.OptNodeID)
		e.writeStr(ev.Key)
		e.writeStr(ev.Code)
		e.writeBool(ev.IsDown)
		e.writeU32(ev.Modifiers)
	case wireInputIME:
		e.writeU64(uint64(ev.NodeID))
		e.writeU8(ev.IMEPhase)
		e.writeStr(ev.Text)
	case wireInputFocus:
		e.writeOptNodeID(ev.OptNodeID)
	case wireInputHover:
		e.writeU64(uint64(ev.NodeID))
		e.writeBool(ev.IsHovering)
	case wireInputCustomEvent:
		e.writeU64(uint64(ev.NodeID))
		e.writeStr(ev.Name)
		e.writeOptStr(ev.DetailJSON)
	case wireInputAttributeMutation:
		e.writeU64(uint64(ev.NodeID))
		e.writeStr(ev.Name)
		e.writeOptStr(ev.AttrValue)
		e.writeStr(ev.EventName)
		e.writeOptStr(ev.DetailJSON)
	}
}

func (e *wireEncoder) writeClientProfile(p wireClientProfile) {
	e.writeStr(p.Dialect)
	e.writeStr(p.MediaType)
	e.writeKVList(p.Params)
}

func (e *wireEncoder) writeDialectCapabilities(c wireDialectCapabilities) {
	e.writeStr(c.Dialect)
	e.writeStrList(c.SupportedElements)
	e.writeStrList(c.SupportedModifiers)
	e.writeBool(c.HasSignatureProbe)
}

func (e *wireEncoder) writeNavigationEvent(ev wireNavigationEvent) {
	e.writeU64(uint64(ev.TabID))
	e.writeU8(ev.Kind)
	e.writeStr(ev.URL)
	e.writeOptStr(ev.Title)
	e.writeI32(ev.EntryIndex)
	e.writeStr(ev.EntryKey)
	e.writeU8(ev.PresentationHint)
}

func (e *wireEncoder) writeReachability(r ReachabilityState) {
	e.writeBool(r.IsConnected)
	e.writeBool(r.IsExpensive)
	e.writeBool(r.IsConstrained)
	e.writeStr(r.InterfaceKind)
}

func (e *wireEncoder) writeUserPreferences(p UserPreferences) {
	scheme := wireColorSchemeDark
	if p.ColorScheme == ColorSchemeLight {
		scheme = wireColorSchemeLight
	} else if p.ColorScheme == "" {
		scheme = wireColorSchemeSystem
	}
	e.writeU8(scheme)
	e.writeBool(p.ReducedMotion)
	e.writeBool(p.HighContrast)
}

func (e *wireEncoder) writeElementDefinitionSpec(spec ElementDefinitionSpec) {
	e.writeStr(spec.TagName)
	e.writeStrList(spec.ObservedAttributes)
	e.writeBool(spec.FormAssociated)
	e.writeU8(uint8(spec.ControlStateSchema))
	e.writeStr(spec.DefaultARIARole)
	e.writeStrList(spec.TemplateSlots)
	e.writeBool(spec.ContextSpecificModifiers)
	e.writeStrList(spec.JSProperties)
	e.writeStrList(spec.JSMethods)
	e.writeStrList(spec.DispatchedEvents)
}

func (e *wireEncoder) writeDialectManifest(m DialectManifest) {
	e.writeU32(wireMagic)
	e.writeStr(m.Dialect)
	e.writeStr(m.ContentType)
	e.writeStr(m.VSSMediaType)
	e.writeU32(uint32(len(m.Elements)))
	for _, el := range m.Elements {
		e.writeElementDefinitionSpec(el)
	}
	e.writeStrList(m.Modifiers)
	e.writeStrList(m.NativeFunctions)
	e.writeStrList(m.CapabilityIDs)
}

func (e *wireEncoder) writeDevToolsOptions(o DevToolsOptions) {
	e.writeBool(o.Enabled)
	e.writeStr(o.Host)
	e.writeU16(o.Port)
	e.writeBool(o.EnableMCP)
	e.writeU16(o.MCPPort)
}

func (e *wireEncoder) writeDevToolsInfo(info DevToolsInfo) {
	e.writeBool(info.Active)
	e.writeStr(info.InspectorURL)
	e.writeStr(info.FrontendURL)
	e.writeStr(info.MCPURL)
	e.writeU16(info.Port)
}

func (e *wireEncoder) writeVSSResolveRequest(req *wireVSSResolveRequest) {
	e.writeU32(wireMagic)
	e.writeSubtreeNode(req.Root)

	e.writeU32(uint32(len(req.Stylesheets)))
	for _, s := range req.Stylesheets {
		e.writeStr(s.URL)
		e.writeOptStr(s.ContentType)
		e.writeStr(s.Body)
	}

	e.writeU32(uint32(len(req.Registry)))
	for _, entry := range req.Registry {
		e.writeStr(entry.Key)
		e.writeStr(entry.Source.URL)
		e.writeOptStr(entry.Source.ContentType)
		e.writeStr(entry.Source.Body)
	}

	e.writeU32(uint32(len(req.InlineBlocks)))
	for _, blk := range req.InlineBlocks {
		e.writeOptStr(blk.MediaType)
		e.writeStr(blk.Body)
	}

	e.writeF64(req.Env.ViewportWidth)
	e.writeF64(req.Env.ViewportHeight)
	e.writeF64(req.Env.ScaleFactor)
	e.writeU8(req.Env.ColorScheme)
	e.writeBool(req.Env.ReducedMotion)
	e.writeBool(req.Env.HighContrast)
	if req.Env.Profile != nil {
		e.writeU8(1)
		e.writeClientProfile(*req.Env.Profile)
	} else {
		e.writeU8(0)
	}
	e.writeDialectCapabilities(req.Capabilities)
}

// ---- Sticky-Error Decoder ----

type wireDecoder struct {
	data []byte
	pos  int
	err  error
}

func newWireDecoder(data []byte) *wireDecoder {
	return &wireDecoder{data: data}
}

func (d *wireDecoder) fail(err error) {
	if d.err == nil {
		d.err = err
	}
}

func (d *wireDecoder) checkMagic() {
	if d.u32() != wireMagic && d.err == nil {
		d.err = errWireInvalidMagic
	}
}

func (d *wireDecoder) listLen() int {
	n := d.u32()
	if d.err != nil {
		return 0
	}
	if int(n) > wireMaxListItems {
		d.fail(errWireLimitExceeded)
		return 0
	}
	return int(n)
}

func (d *wireDecoder) u8() uint8 {
	if d.err != nil {
		return 0
	}
	if d.pos >= len(d.data) {
		d.err = errWireUnexpectedEOF
		return 0
	}
	v := d.data[d.pos]
	d.pos++
	return v
}

func (d *wireDecoder) bool() bool { return d.u8() != 0 }

func (d *wireDecoder) u16() uint16 {
	if d.err != nil {
		return 0
	}
	if d.pos+2 > len(d.data) {
		d.err = errWireUnexpectedEOF
		return 0
	}
	v := binary.LittleEndian.Uint16(d.data[d.pos : d.pos+2])
	d.pos += 2
	return v
}

func (d *wireDecoder) u32() uint32 {
	if d.err != nil {
		return 0
	}
	if d.pos+4 > len(d.data) {
		d.err = errWireUnexpectedEOF
		return 0
	}
	v := binary.LittleEndian.Uint32(d.data[d.pos : d.pos+4])
	d.pos += 4
	return v
}

func (d *wireDecoder) i32() int32 { return int32(d.u32()) }

func (d *wireDecoder) u64() uint64 {
	if d.err != nil {
		return 0
	}
	if d.pos+8 > len(d.data) {
		d.err = errWireUnexpectedEOF
		return 0
	}
	v := binary.LittleEndian.Uint64(d.data[d.pos : d.pos+8])
	d.pos += 8
	return v
}

func (d *wireDecoder) f64() float64 { return math.Float64frombits(d.u64()) }

func (d *wireDecoder) str() string {
	n := d.u32()
	if d.err != nil {
		return ""
	}
	if int(n) > wireMaxStringBytes {
		d.err = errWireLimitExceeded
		return ""
	}
	if d.pos+int(n) > len(d.data) {
		d.err = errWireUnexpectedEOF
		return ""
	}
	s := string(d.data[d.pos : d.pos+int(n)])
	d.pos += int(n)
	return s
}

func (d *wireDecoder) optStr() *string {
	if d.u8() == 0 || d.err != nil {
		return nil
	}
	s := d.str()
	if d.err != nil {
		return nil
	}
	return &s
}

func (d *wireDecoder) optNodeID() *NodeID {
	if d.u8() == 0 || d.err != nil {
		return nil
	}
	id := NodeID(d.u64())
	if d.err != nil {
		return nil
	}
	return &id
}

func (d *wireDecoder) optI32() *int32 {
	if d.u8() == 0 || d.err != nil {
		return nil
	}
	v := d.i32()
	if d.err != nil {
		return nil
	}
	return &v
}

func (d *wireDecoder) optF64() *float64 {
	if d.u8() == 0 || d.err != nil {
		return nil
	}
	v := d.f64()
	if d.err != nil {
		return nil
	}
	return &v
}

func (d *wireDecoder) strList() []string {
	n := d.listLen()
	if n == 0 {
		return nil
	}
	out := make([]string, n)
	for i := range out {
		out[i] = d.str()
		if d.err != nil {
			return nil
		}
	}
	return out
}

func (d *wireDecoder) optStrList() (bool, []string) {
	if d.u8() == 0 || d.err != nil {
		return false, nil
	}
	return true, d.strList()
}

func (d *wireDecoder) kvList() []wireKV {
	n := d.listLen()
	if n == 0 {
		return nil
	}
	out := make([]wireKV, n)
	for i := range out {
		out[i] = wireKV{Key: d.str(), Value: d.str()}
		if d.err != nil {
			return nil
		}
	}
	return out
}

func (d *wireDecoder) controlState() wireControlState {
	tag := d.u8()
	if d.err != nil {
		return wireControlState{}
	}
	cs := wireControlState{Tag: tag}
	switch tag {
	case wireControlNone:
	case wireControlText:
		cs.Text = d.str()
		cs.SelectionStart = d.optI32()
		cs.SelectionEnd = d.optI32()
	case wireControlChecked:
		cs.Checked = d.bool()
	case wireControlSelection:
		cs.Selection = d.strList()
	case wireControlNumeric:
		cs.NumericValue = d.f64()
		cs.NumericMin = d.optF64()
		cs.NumericMax = d.optF64()
		cs.NumericStep = d.optF64()
	case wireControlDate:
		cs.Date = d.str()
	case wireControlMultiDate:
		cs.MultiDate = d.strList()
	case wireControlColor:
		cs.Color = d.str()
	default:
		d.fail(errWireInvalidTag)
	}
	return cs
}

func (d *wireDecoder) fontFace() wireFontFacePayload {
	return wireFontFacePayload{
		Family:        d.str(),
		SourceURL:     d.optStr(),
		Weight:        d.u16(),
		Style:         d.u8(),
		Display:       d.u8(),
		Data:          d.optStr(),
		FileExtension: d.optStr(),
	}
}

func (d *wireDecoder) fontFaces() []wireFontFacePayload {
	n := d.listLen()
	if n == 0 {
		return nil
	}
	out := make([]wireFontFacePayload, n)
	for i := range out {
		out[i] = d.fontFace()
		if d.err != nil {
			return nil
		}
	}
	return out
}

func (d *wireDecoder) vssDiagnostics() []wireVSSDiagnostic {
	n := d.listLen()
	if n == 0 {
		return nil
	}
	out := make([]wireVSSDiagnostic, n)
	for i := range out {
		out[i] = wireVSSDiagnostic{Severity: d.u8(), Message: d.str()}
		if d.err != nil {
			return nil
		}
	}
	return out
}

// readSubtreeNode decodes a SubtreeNode iteratively in pre-order (safe at 2,500+ depth).
func (d *wireDecoder) readSubtreeNode() (*wireSubtreeNode, error) {
	type frame struct {
		node     *wireSubtreeNode
		expected int
		filled   int
	}
	var stack []frame
	nodesRead := 0

	for {
		nodesRead++
		if nodesRead > wireMaxTreeNodes {
			d.fail(errWireLimitExceeded)
			return nil, d.err
		}
		node := &wireSubtreeNode{
			ID:                NodeID(d.u64()),
			Kind:              d.u8(),
			TagName:           d.str(),
			TextValue:         d.str(),
			Attributes:        d.kvList(),
			ControlState:      d.controlState(),
			InteractionStates: d.u32(),
		}
		node.HasResolvedStyles, node.ResolvedStyles = d.optStrList()
		childCount := d.listLen()
		if d.err != nil {
			return nil, d.err
		}

		if childCount > 0 {
			node.Children = make([]*wireSubtreeNode, childCount)
			stack = append(stack, frame{node: node, expected: childCount})
			continue
		}

		completed := node
		for len(stack) > 0 {
			top := &stack[len(stack)-1]
			top.node.Children[top.filled] = completed
			top.filled++
			if top.filled < top.expected {
				break
			}
			completed = top.node
			stack = stack[:len(stack)-1]
		}
		if len(stack) == 0 {
			return completed, nil
		}
	}
}

func (d *wireDecoder) renderOp() wireRenderOp {
	tag := d.u8()
	if d.err != nil {
		return wireRenderOp{}
	}
	op := wireRenderOp{Tag: tag}
	switch tag {
	case wireOpResetDocument:
		op.Root, _ = d.readSubtreeNode()
	case wireOpInsertSubtree:
		op.ParentID = NodeID(d.u64())
		op.PreviousSiblingID = d.optNodeID()
		op.Node, _ = d.readSubtreeNode()
	case wireOpRemoveNode:
		op.NodeID = NodeID(d.u64())
	case wireOpSetAttribute:
		op.NodeID = NodeID(d.u64())
		op.Name = d.str()
		op.Value = d.str()
	case wireOpRemoveAttribute:
		op.NodeID = NodeID(d.u64())
		op.Name = d.str()
	case wireOpSetText:
		op.NodeID = NodeID(d.u64())
		op.Text = d.str()
	case wireOpSetControlState:
		op.NodeID = NodeID(d.u64())
		op.ControlState = d.controlState()
	case wireOpSetFocus:
		op.FocusNodeID = d.optNodeID()
	case wireOpSetInteractionStates:
		op.NodeID = NodeID(d.u64())
		op.InteractionStates = d.u32()
	case wireOpScrollTo:
		op.NodeID = NodeID(d.u64())
		op.ScrollX = d.f64()
		op.ScrollY = d.f64()
		op.Animated = d.bool()
	case wireOpScrollIntoView:
		op.NodeID = NodeID(d.u64())
		op.ScrollAnchor = d.u8()
		op.Animated = d.bool()
	case wireOpSetResolvedStyles:
		op.NodeID = NodeID(d.u64())
		op.HasResolvedStyles, op.ResolvedStyles = d.optStrList()
	case wireOpSetInternedStyles:
		op.NodeID = NodeID(d.u64())
		if n := d.listLen(); n > 0 {
			op.StyleIndices = make([]uint32, n)
			for i := range op.StyleIndices {
				op.StyleIndices[i] = d.u32()
			}
		}
	default:
		d.fail(errWireInvalidTag)
	}
	return op
}

func (d *wireDecoder) readRenderCommit() (wireRenderCommit, error) {
	d.checkMagic()
	c := wireRenderCommit{
		TabID:       TabID(d.u64()),
		Sequence:    d.u64(),
		TimestampNS: d.u64(),
		StyleTable:  d.strList(),
	}
	if n := d.listLen(); n > 0 {
		c.Ops = make([]wireRenderOp, n)
		for i := range c.Ops {
			c.Ops[i] = d.renderOp()
			if d.err != nil {
				return c, d.err
			}
		}
	}
	return c, d.err
}

func (d *wireDecoder) readNavigationEvent() (wireNavigationEvent, error) {
	return wireNavigationEvent{
		TabID:            TabID(d.u64()),
		Kind:             d.u8(),
		URL:              d.str(),
		Title:            d.optStr(),
		EntryIndex:       d.i32(),
		EntryKey:         d.str(),
		PresentationHint: d.u8(),
	}, d.err
}

func (d *wireDecoder) readNavigationFailure() (wireNavigationFailure, error) {
	return wireNavigationFailure{
		TabID:      TabID(d.u64()),
		URL:        d.str(),
		Message:    d.str(),
		StatusCode: d.optI32(),
		IsOffline:  d.bool(),
	}, d.err
}

func (d *wireDecoder) readConnectionState() (wireConnectionState, error) {
	s := wireConnectionState{Tag: d.u8()}
	switch s.Tag {
	case 0, 1, 2:
	case 3:
		s.Disconnect = d.optStr()
	case 4:
		f, _ := d.readNavigationFailure()
		s.Error = &f
	default:
		d.fail(errWireInvalidTag)
	}
	return s, d.err
}

func (d *wireDecoder) readDialogRequest() (wireDialogRequest, error) {
	return wireDialogRequest{
		ID:          d.u64(),
		TabID:       TabID(d.u64()),
		Kind:        d.u8(),
		Message:     d.str(),
		DefaultText: d.str(),
	}, d.err
}

func (d *wireDecoder) readDialogResponse() (wireDialogResponse, error) {
	return wireDialogResponse{
		Accepted: d.bool(),
		Text:     d.optStr(),
	}, d.err
}

func (d *wireDecoder) readConsoleEvent() (wireConsoleEvent, error) {
	return wireConsoleEvent{
		Level:   d.u8(),
		Message: d.str(),
	}, d.err
}

func (d *wireDecoder) readInputEvent() (wireInputEvent, error) {
	ev := wireInputEvent{Tag: d.u8()}
	if d.err != nil {
		return ev, d.err
	}
	switch ev.Tag {
	case wireInputActivate:
		ev.NodeID = NodeID(d.u64())
	case wireInputEditControl:
		ev.NodeID = NodeID(d.u64())
		ev.State = d.controlState()
	case wireInputKey:
		ev.OptNodeID = d.optNodeID()
		ev.Key = d.str()
		ev.Code = d.str()
		ev.IsDown = d.bool()
		ev.Modifiers = d.u32()
	case wireInputIME:
		ev.NodeID = NodeID(d.u64())
		ev.IMEPhase = d.u8()
		ev.Text = d.str()
	case wireInputFocus:
		ev.OptNodeID = d.optNodeID()
	case wireInputHover:
		ev.NodeID = NodeID(d.u64())
		ev.IsHovering = d.bool()
	case wireInputCustomEvent:
		ev.NodeID = NodeID(d.u64())
		ev.Name = d.str()
		ev.DetailJSON = d.optStr()
	case wireInputAttributeMutation:
		ev.NodeID = NodeID(d.u64())
		ev.Name = d.str()
		ev.AttrValue = d.optStr()
		ev.EventName = d.str()
		ev.DetailJSON = d.optStr()
	default:
		d.fail(errWireInvalidTag)
	}
	return ev, d.err
}

func (d *wireDecoder) readClientProfile() (wireClientProfile, error) {
	return wireClientProfile{
		Dialect:   d.str(),
		MediaType: d.str(),
		Params:    d.kvList(),
	}, d.err
}

func (d *wireDecoder) readEnvelopeResult() (wireEnvelopeResult, error) {
	var res wireEnvelopeResult
	res.Root, _ = d.readSubtreeNode()
	res.Title = d.optStr()
	if n := d.listLen(); n > 0 {
		res.StylesheetLinks = make([]wireStylesheetLink, n)
		for i := range res.StylesheetLinks {
			res.StylesheetLinks[i] = wireStylesheetLink{
				Href:       d.str(),
				MediaType:  d.optStr(),
				MediaQuery: d.optStr(),
			}
		}
	}
	if n := d.listLen(); n > 0 {
		res.InlineStyles = make([]wireInlineStyleBlock, n)
		for i := range res.InlineStyles {
			res.InlineStyles[i] = wireInlineStyleBlock{
				MediaType: d.optStr(),
				Body:      d.str(),
			}
		}
	}
	res.FontFaces = d.fontFaces()
	if n := d.listLen(); n > 0 {
		res.LifecycleTemplates = make([]wireLifecycleTemplate, n)
		for i := range res.LifecycleTemplates {
			k := d.u8()
			p := d.u8()
			node, _ := d.readSubtreeNode()
			res.LifecycleTemplates[i] = wireLifecycleTemplate{Kind: k, Presentation: p, Node: node}
		}
	}
	return res, d.err
}

func (d *wireDecoder) readVSSParsedStylesheet() (wireVSSParsedStylesheet, error) {
	d.checkMagic()
	return wireVSSParsedStylesheet{
		ItemCount:   d.u32(),
		TotalRules:  d.u32(),
		FontFaces:   d.fontFaces(),
		Diagnostics: d.vssDiagnostics(),
	}, d.err
}

func (d *wireDecoder) readVSSInlineStyleResult() (wireVSSInlineStyleResult, error) {
	d.checkMagic()
	var out wireVSSInlineStyleResult
	if n := d.listLen(); n > 0 {
		out.CustomProperties = make([]VSSCustomProperty, n)
		for i := range out.CustomProperties {
			out.CustomProperties[i] = VSSCustomProperty{Name: d.str(), Value: d.str()}
		}
	}
	if n := d.listLen(); n > 0 {
		out.Statements = make([]VSSRuleStatement, n)
		for i := range out.Statements {
			switch d.u8() {
			case 0:
				out.Statements[i] = VSSRuleStatement{IsReset: true}
			case 1:
				out.Statements[i] = VSSRuleStatement{Statement: d.str()}
			default:
				d.fail(errWireInvalidTag)
				return out, d.err
			}
		}
	}
	out.Diagnostics = d.vssDiagnostics()
	return out, d.err
}

func (d *wireDecoder) readVSSResolveResult() (wireVSSResolveResult, error) {
	d.checkMagic()
	out := wireVSSResolveResult{StyleTable: d.strList()}
	if n := d.listLen(); n > 0 {
		out.NodeStyles = make([]wireVSSNodeStyleEntry, n)
		for i := range out.NodeStyles {
			nid := NodeID(d.u64())
			var indices []uint32
			if m := d.listLen(); m > 0 {
				indices = make([]uint32, m)
				for j := range indices {
					indices[j] = d.u32()
				}
			}
			out.NodeStyles[i] = wireVSSNodeStyleEntry{NodeID: nid, Indices: indices}
			if d.err != nil {
				return out, d.err
			}
		}
	}
	out.FontFaces = d.fontFaces()
	out.Diagnostics = d.vssDiagnostics()
	return out, d.err
}

func (d *wireDecoder) readTabHistory() (wireTabHistory, error) {
	return wireTabHistory{
		CurrentIndex:     d.i32(),
		HistoryBaseIndex: d.i32(),
		URLs:             d.strList(),
	}, d.err
}

func (d *wireDecoder) readElementDefinitionSpec() ElementDefinitionSpec {
	spec := ElementDefinitionSpec{
		TagName:                  d.str(),
		ObservedAttributes:       d.strList(),
		FormAssociated:           d.bool(),
		ControlStateSchema:       ControlStateSchema(d.u8()),
		DefaultARIARole:          d.str(),
		TemplateSlots:            d.strList(),
		ContextSpecificModifiers: d.bool(),
		JSProperties:             d.strList(),
		JSMethods:                d.strList(),
		DispatchedEvents:         d.strList(),
	}
	if spec.ControlStateSchema > ControlStateSchemaColor {
		d.fail(errWireInvalidTag)
	}
	return spec
}

func (d *wireDecoder) readDialectManifest() (DialectManifest, error) {
	d.checkMagic()
	m := DialectManifest{
		Dialect:      d.str(),
		ContentType:  d.str(),
		VSSMediaType: d.str(),
	}
	if n := d.listLen(); n > 0 {
		m.Elements = make([]ElementDefinitionSpec, n)
		for i := range m.Elements {
			m.Elements[i] = d.readElementDefinitionSpec()
			if d.err != nil {
				return m, d.err
			}
		}
	}
	m.Modifiers = d.strList()
	m.NativeFunctions = d.strList()
	m.CapabilityIDs = d.strList()
	return m, d.err
}

func (d *wireDecoder) readDevToolsOptions() (DevToolsOptions, error) {
	return DevToolsOptions{
		Enabled:   d.bool(),
		Host:      d.str(),
		Port:      d.u16(),
		EnableMCP: d.bool(),
		MCPPort:   d.u16(),
	}, d.err
}

func (d *wireDecoder) readDevToolsInfo() (DevToolsInfo, error) {
	return DevToolsInfo{
		Active:       d.bool(),
		InspectorURL: d.str(),
		FrontendURL:  d.str(),
		MCPURL:       d.str(),
		Port:         d.u16(),
	}, d.err
}

// EncodeDialectManifest encodes m into the framed FYRE_WIRE_V1 binary format.
func EncodeDialectManifest(m DialectManifest) []byte {
	enc := newWireEncoder(1024)
	enc.writeDialectManifest(m)
	return enc.bytes()
}

// DecodeDialectManifest decodes a framed FYRE_WIRE_V1 DialectManifest payload.
func DecodeDialectManifest(data []byte) (DialectManifest, error) {
	return newWireDecoder(data).readDialectManifest()
}

// ---- Go <-> Wire Model Conversions (Iterative, Zero Recursion) ----

func controlStateToWire(cs *ControlState) wireControlState {
	if cs == nil {
		return wireControlState{Tag: wireControlNone}
	}
	switch cs.Kind {
	case ControlStateText:
		return wireControlState{Tag: wireControlText, Text: cs.Text}
	case ControlStateBool:
		return wireControlState{Tag: wireControlChecked, Checked: cs.Bool}
	case ControlStateNumber:
		return wireControlState{
			Tag:          wireControlNumeric,
			NumericValue: cs.Number,
			NumericMin:   cloneFloatPtr(cs.Min),
			NumericMax:   cloneFloatPtr(cs.Max),
			NumericStep:  cloneFloatPtr(cs.Step),
		}
	case ControlStateSelection:
		sel := make([]string, len(cs.Selection))
		copy(sel, cs.Selection)
		return wireControlState{Tag: wireControlSelection, Selection: sel}
	default:
		return wireControlState{Tag: wireControlNone}
	}
}

func controlStateFromWire(cs wireControlState) *ControlState {
	switch cs.Tag {
	case wireControlText:
		v := TextControlState(cs.Text)
		return &v
	case wireControlChecked:
		v := BoolControlState(cs.Checked)
		return &v
	case wireControlSelection:
		v := SelectionControlState(cs.Selection...)
		return &v
	case wireControlNumeric:
		v := NumberControlState(cs.NumericValue, cs.NumericMin, cs.NumericMax, cs.NumericStep)
		return &v
	case wireControlDate:
		v := TextControlState(cs.Date)
		return &v
	case wireControlMultiDate:
		v := SelectionControlState(cs.MultiDate...)
		return &v
	case wireControlColor:
		v := TextControlState(cs.Color)
		return &v
	default:
		return nil
	}
}

func subtreeToWire(root *SubtreeNode) *wireSubtreeNode {
	if root == nil {
		return nil
	}
	convertShallow := func(n *SubtreeNode) *wireSubtreeNode {
		kind := wireNodeKindElement
		tag := n.Tag
		switch n.Kind {
		case NodeKindText:
			kind = wireNodeKindText
		case NodeKindFragment:
			kind = wireNodeKindDocumentFragment
		case NodeKindElement:
			if tag == "" {
				tag = "div"
			}
		}
		var attrs []wireKV
		if len(n.Attributes) > 0 {
			keys := make([]string, 0, len(n.Attributes))
			for k := range n.Attributes {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			attrs = make([]wireKV, len(keys))
			for i, k := range keys {
				attrs[i] = wireKV{Key: k, Value: n.Attributes[k]}
			}
		}
		return &wireSubtreeNode{
			ID:                n.ID,
			Kind:              kind,
			TagName:           tag,
			TextValue:         n.Text,
			Attributes:        attrs,
			ControlState:      controlStateToWire(n.ControlState),
			InteractionStates: uint32(n.InteractionStates),
			HasResolvedStyles: n.ResolvedStyles != nil,
			ResolvedStyles:    n.ResolvedStyles,
		}
	}

	type frame struct {
		src *SubtreeNode
		dst *wireSubtreeNode
	}
	wroot := convertShallow(root)
	stack := []frame{{src: root, dst: wroot}}
	for len(stack) > 0 {
		top := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if len(top.src.Children) == 0 {
			continue
		}
		children := make([]*wireSubtreeNode, 0, len(top.src.Children))
		for _, ch := range top.src.Children {
			if ch == nil {
				continue
			}
			wch := convertShallow(ch)
			children = append(children, wch)
			if len(ch.Children) > 0 {
				stack = append(stack, frame{src: ch, dst: wch})
			}
		}
		top.dst.Children = children
	}
	return wroot
}

// subtreeFromWire iteratively converts a Zig wireSubtreeNode into a Go *SubtreeNode,
// filtering out comment/doctype nodes, unwrapping synthetic `.document` wrappers,
// and enriching Bubble Tea dialect control/interaction states.
func subtreeFromWire(root *wireSubtreeNode) *SubtreeNode {
	if root == nil {
		return nil
	}
	if root.Kind == wireNodeKindDocument {
		var significant []*wireSubtreeNode
		for _, ch := range root.Children {
			if ch != nil && ch.Kind != wireNodeKindComment && ch.Kind != wireNodeKindDocumentType {
				significant = append(significant, ch)
			}
		}
		if len(significant) == 0 {
			return nil
		}
		if len(significant) == 1 {
			root = significant[0]
		} else {
			frag := &SubtreeNode{ID: root.ID, Kind: NodeKindFragment, Children: make([]*SubtreeNode, 0, len(significant))}
			for _, ch := range significant {
				if converted := subtreeFromWire(ch); converted != nil {
					frag.Children = append(frag.Children, converted)
				}
			}
			return frag
		}
	}

	convertShallow := func(w *wireSubtreeNode) *SubtreeNode {
		kind := NodeKindElement
		switch w.Kind {
		case wireNodeKindText:
			kind = NodeKindText
		case wireNodeKindDocumentFragment, wireNodeKindDocument:
			kind = NodeKindFragment
		}
		var attrs map[string]string
		if len(w.Attributes) > 0 {
			attrs = make(map[string]string, len(w.Attributes))
			for _, kv := range w.Attributes {
				attrs[kv.Key] = kv.Value
			}
		}
		var resolved []string
		if w.HasResolvedStyles && len(w.ResolvedStyles) > 0 {
			resolved = append([]string(nil), w.ResolvedStyles...)
		}
		n := &SubtreeNode{
			ID:                w.ID,
			Kind:              kind,
			Tag:               w.TagName,
			Text:              w.TextValue,
			Attributes:        attrs,
			ControlState:      controlStateFromWire(w.ControlState),
			InteractionStates: InteractionStates(w.InteractionStates),
			ResolvedStyles:    resolved,
		}
		if kind == NodeKindElement {
			enrichBubbleTeaNode(n)
		}
		return n
	}

	type frame struct {
		src *wireSubtreeNode
		dst *SubtreeNode
	}
	goRoot := convertShallow(root)
	stack := []frame{{src: root, dst: goRoot}}
	for len(stack) > 0 {
		top := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if len(top.src.Children) == 0 {
			continue
		}
		children := make([]*SubtreeNode, 0, len(top.src.Children))
		for _, ch := range top.src.Children {
			if ch == nil || ch.Kind == wireNodeKindComment || ch.Kind == wireNodeKindDocumentType {
				continue
			}
			gch := convertShallow(ch)
			children = append(children, gch)
			if len(ch.Children) > 0 {
				stack = append(stack, frame{src: ch, dst: gch})
			}
		}
		if len(children) > 0 {
			top.dst.Children = children
		}
	}
	return goRoot
}

func inputEventToWire(ev InputEvent) (wireInputEvent, bool) {
	switch e := ev.(type) {
	case ActivateEvent:
		return wireInputEvent{Tag: wireInputActivate, NodeID: e.NodeID}, true
	case EditControlEvent:
		return wireInputEvent{Tag: wireInputEditControl, NodeID: e.NodeID, State: controlStateToWire(&e.State)}, true
	case KeyPressEvent:
		var optID *NodeID
		if e.NodeID != 0 {
			id := e.NodeID
			optID = &id
		}
		var mods uint32
		if e.Shift {
			mods |= 1 << 0
		}
		if e.Ctrl {
			mods |= 1 << 1
		}
		if e.Alt {
			mods |= 1 << 2
		}
		if e.Meta {
			mods |= 1 << 3
		}
		return wireInputEvent{Tag: wireInputKey, OptNodeID: optID, Key: e.Key, Code: e.Code, IsDown: true, Modifiers: mods}, true
	case FocusChangedEvent:
		var optID *NodeID
		if e.NodeID != 0 {
			id := e.NodeID
			optID = &id
		}
		return wireInputEvent{Tag: wireInputFocus, OptNodeID: optID}, true
	case HoverEvent:
		return wireInputEvent{Tag: wireInputHover, NodeID: e.NodeID, IsHovering: e.Hovering}, true
	case IMEEvent:
		return wireInputEvent{Tag: wireInputIME, NodeID: e.NodeID, IMEPhase: uint8(e.Phase), Text: e.Text}, true
	case CustomEvent:
		var detail *string
		if e.Detail != "" {
			d := e.Detail
			detail = &d
		}
		return wireInputEvent{Tag: wireInputCustomEvent, NodeID: e.NodeID, Name: e.Name, DetailJSON: detail}, true
	case AttributeMutationEvent:
		var detail *string
		if e.Detail != "" {
			d := e.Detail
			detail = &d
		}
		var val *string
		if e.Value != nil {
			v := *e.Value
			val = &v
		}
		return wireInputEvent{
			Tag:        wireInputAttributeMutation,
			NodeID:     e.NodeID,
			Name:       e.Name,
			AttrValue:  val,
			EventName:  e.EventName,
			DetailJSON: detail,
		}, true
	default:
		return wireInputEvent{}, false
	}
}

func inputEventFromWire(w wireInputEvent) (InputEvent, bool) {
	switch w.Tag {
	case wireInputActivate:
		return ActivateEvent{NodeID: w.NodeID}, true
	case wireInputEditControl:
		if cs := controlStateFromWire(w.State); cs != nil {
			return EditControlEvent{NodeID: w.NodeID, State: *cs}, true
		}
		return EditControlEvent{NodeID: w.NodeID}, true
	case wireInputKey:
		var nid NodeID
		if w.OptNodeID != nil {
			nid = *w.OptNodeID
		}
		return KeyPressEvent{
			NodeID: nid,
			Key:    w.Key,
			Code:   w.Code,
			Shift:  (w.Modifiers & (1 << 0)) != 0,
			Ctrl:   (w.Modifiers & (1 << 1)) != 0,
			Alt:    (w.Modifiers & (1 << 2)) != 0,
			Meta:   (w.Modifiers & (1 << 3)) != 0,
		}, true
	case wireInputFocus:
		var nid NodeID
		if w.OptNodeID != nil {
			nid = *w.OptNodeID
		}
		return FocusChangedEvent{NodeID: nid}, true
	case wireInputHover:
		return HoverEvent{NodeID: w.NodeID, Hovering: w.IsHovering}, true
	case wireInputIME:
		return IMEEvent{NodeID: w.NodeID, Phase: IMEPhase(w.IMEPhase), Text: w.Text}, true
	case wireInputCustomEvent:
		detail := ""
		if w.DetailJSON != nil {
			detail = *w.DetailJSON
		}
		return CustomEvent{NodeID: w.NodeID, Name: w.Name, Detail: detail}, true
	case wireInputAttributeMutation:
		detail := ""
		if w.DetailJSON != nil {
			detail = *w.DetailJSON
		}
		var val *string
		if w.AttrValue != nil {
			v := *w.AttrValue
			val = &v
		}
		return AttributeMutationEvent{
			NodeID:    w.NodeID,
			Name:      w.Name,
			Value:     val,
			EventName: w.EventName,
			Detail:    detail,
		}, true
	default:
		return nil, false
	}
}

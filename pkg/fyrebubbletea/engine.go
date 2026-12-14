package fyrebubbletea

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/fyre-project/fyre-bubbletea/pkg/fyrebridge"
)

type historyLenProvider interface {
	HistoryLength(fyrebridge.TabID) int
}

type lifecycleStoreProvider interface {
	LifecycleTemplates() *fyrebridge.LifecycleTemplateStore
}

type sameDocReplaceProvider interface {
	SameDocumentReplace(fyrebridge.TabID, string, string) error
}

// TabSession holds the live reactive state for a single Fyre Bubble Tea tab.
type TabSession struct {
	ID              fyrebridge.TabID
	Store           *Store
	Geometry        *fyrebridge.GeometrySnapshot
	FrozenSnapshots *FrozenSnapshotCache
	Transitions     *NumericTransitionTracker

	mu                sync.RWMutex
	currentURL        string
	title             string
	connectionState   fyrebridge.ConnectionState
	presentationHint  fyrebridge.PresentationHint
	canGoBack         bool
	canGoForward      bool
	historyDepth      int
	historyURLs       []string
	activeDialog      *fyrebridge.DialogRequest
	dialogPromptValue string
	dialogSelectedBtn int // 0=OK, 1=Cancel
	scrollOffset      int
	focusableIDs      []fyrebridge.NodeID
	focusedNodeID     fyrebridge.NodeID
	hoveredNodeID     fyrebridge.NodeID
	highlightedNodeID fyrebridge.NodeID
	selectedRows      map[fyrebridge.NodeID]int
	textCursors       map[fyrebridge.NodeID]int
	overlayActions    map[fyrebridge.NodeID]string
	activeOverlayTier fyrebridge.LifecycleTemplateTier
	liveAnnouncements []LiveAnnouncement
	showingFrozen     bool
	frozenRoot        *fyrebridge.SubtreeNode
	lastCommitSeq     uint64
	lastNavError      string
	lastNavStatusCode int
	lastNavFailedURL  string
	lastNavIsOffline  bool
}

func newTabSession(id fyrebridge.TabID) *TabSession {
	return &TabSession{
		ID:              id,
		Store:           NewStore(),
		Geometry:        fyrebridge.NewGeometrySnapshot(),
		FrozenSnapshots: NewFrozenSnapshotCache(FrozenSnapshotCapacity),
		Transitions:     NewNumericTransitionTracker(),
		selectedRows:    make(map[fyrebridge.NodeID]int),
		textCursors:     make(map[fyrebridge.NodeID]int),
		overlayActions:  make(map[fyrebridge.NodeID]string),
		connectionState: fyrebridge.ConnectionState{
			Kind: fyrebridge.ConnectionLaunch,
		},
	}
}

func (s *TabSession) close() {
	if s == nil {
		return
	}
	if s.Geometry != nil {
		s.Geometry.Close()
	}
	if s.FrozenSnapshots != nil {
		s.FrozenSnapshots.Clear()
	}
}

// CurrentURL returns the tab's current committed or attempted URL.
func (s *TabSession) CurrentURL() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.currentURL
}

// Title returns the document `<title>` of the current view.
func (s *TabSession) Title() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.title
}

// ConnectionState returns the live connectivity/lifecycle state of the tab.
func (s *TabSession) ConnectionState() fyrebridge.ConnectionState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.connectionState
}

// CanGoBack reports whether the tab can navigate backward.
func (s *TabSession) CanGoBack() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.canGoBack
}

// CanGoForward reports whether the tab can navigate forward.
func (s *TabSession) CanGoForward() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.canGoForward
}

// HistoryDepth returns the tracked navigation history depth for this tab.
func (s *TabSession) HistoryDepth() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.historyDepth
}

// ActiveDialog returns a copy of the currently active modal dialog, or nil.
func (s *TabSession) ActiveDialog() *fyrebridge.DialogRequest {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.activeDialog == nil {
		return nil
	}
	cp := *s.activeDialog
	return &cp
}

// DialogPromptValue returns the live editable value for an active Prompt dialog.
func (s *TabSession) DialogPromptValue() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.dialogPromptValue
}

// SetDialogPromptValue updates the live editable value for an active Prompt dialog.
func (s *TabSession) SetDialogPromptValue(v string) {
	s.mu.Lock()
	s.dialogPromptValue = v
	s.mu.Unlock()
}

// DialogSelectedButton returns the currently focused dialog action button (0=OK, 1=Cancel).
func (s *TabSession) DialogSelectedButton() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.dialogSelectedBtn
}

// SetDialogSelectedButton selects the active dialog action button (0=OK, 1=Cancel).
func (s *TabSession) SetDialogSelectedButton(idx int) {
	if idx < 0 {
		idx = 0
	}
	if idx > 1 {
		idx = 1
	}
	s.mu.Lock()
	s.dialogSelectedBtn = idx
	s.mu.Unlock()
}

// TextCursor returns the current rune cursor position for nodeID clamped to [0, textLen].
// If no explicit cursor has been set for nodeID yet, defaults to textLen (end of text).
func (s *TabSession) TextCursor(nodeID fyrebridge.NodeID, textLen int) int {
	if textLen < 0 {
		textLen = 0
	}
	s.mu.RLock()
	pos, ok := s.textCursors[nodeID]
	s.mu.RUnlock()
	if !ok {
		return textLen
	}
	if pos < 0 {
		return 0
	}
	if pos > textLen {
		return textLen
	}
	return pos
}

// SetTextCursor stores the rune cursor position for nodeID.
func (s *TabSession) SetTextCursor(nodeID fyrebridge.NodeID, pos int) {
	if pos < 0 {
		pos = 0
	}
	s.mu.Lock()
	if s.textCursors == nil {
		s.textCursors = make(map[fyrebridge.NodeID]int)
	}
	s.textCursors[nodeID] = pos
	s.mu.Unlock()
}

func (s *TabSession) snapshotTextCursors() map[fyrebridge.NodeID]int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := make(map[fyrebridge.NodeID]int, len(s.textCursors))
	for k, v := range s.textCursors {
		cp[k] = v
	}
	return cp
}

// ScrollOffset returns the vertical scroll line offset of the tab viewport.
func (s *TabSession) ScrollOffset() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.scrollOffset
}

// SetScrollOffset sets the vertical scroll offset (clamped >= 0).
func (s *TabSession) SetScrollOffset(offset int) {
	if offset < 0 {
		offset = 0
	}
	s.mu.Lock()
	s.scrollOffset = offset
	s.mu.Unlock()
}

// ScrollBy adjusts the vertical scroll offset by delta lines.
func (s *TabSession) ScrollBy(delta int) {
	s.mu.Lock()
	s.scrollOffset += delta
	if s.scrollOffset < 0 {
		s.scrollOffset = 0
	}
	s.mu.Unlock()
}

// FocusedNodeID returns the currently focused NodeID in this tab.
func (s *TabSession) FocusedNodeID() fyrebridge.NodeID {
	s.mu.RLock()
	id := s.focusedNodeID
	s.mu.RUnlock()
	if id != 0 {
		return id
	}
	return s.Store.FocusedNodeID()
}

// SetFocusedNodeID updates the tab's locally tracked focused NodeID.
func (s *TabSession) SetFocusedNodeID(nodeID fyrebridge.NodeID) {
	s.mu.Lock()
	s.focusedNodeID = nodeID
	s.mu.Unlock()
}

// FocusableIDs returns a copy of the focusable NodeIDs collected during the latest render.
func (s *TabSession) FocusableIDs() []fyrebridge.NodeID {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]fyrebridge.NodeID, len(s.focusableIDs))
	copy(out, s.focusableIDs)
	return out
}

// ActiveOverlayTier returns the VML §5 tier currently displayed as a lifecycle overlay (0 if none).
func (s *TabSession) ActiveOverlayTier() fyrebridge.LifecycleTemplateTier {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.activeOverlayTier
}

// PresentationHint returns the active navigation presentation hint (Push, Replace, Sheet, FullScreenCover, PopToRoot).
func (s *TabSession) PresentationHint() fyrebridge.PresentationHint {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.presentationHint
}

// HoveredNodeID returns the currently hovered NodeID in this tab (0 if none).
func (s *TabSession) HoveredNodeID() fyrebridge.NodeID {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.hoveredNodeID
}

// SetHoveredNodeID updates the locally tracked hovered NodeID.
func (s *TabSession) SetHoveredNodeID(nodeID fyrebridge.NodeID) {
	s.mu.Lock()
	s.hoveredNodeID = nodeID
	s.mu.Unlock()
}

// HighlightedNodeID returns the NodeID targeted by NodeHighlightOverlay (0 if none).
func (s *TabSession) HighlightedNodeID() fyrebridge.NodeID {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.highlightedNodeID
}

// SetHighlightedNodeID sets (or clears when 0) the NodeID highlighted by NodeHighlightOverlay.
func (s *TabSession) SetHighlightedNodeID(nodeID fyrebridge.NodeID) {
	s.mu.Lock()
	s.highlightedNodeID = nodeID
	s.mu.Unlock()
}

// IsShowingFrozenSnapshot reports whether this tab is currently displaying a
// frozen LRU back-stack snapshot (during which interactive events are suppressed).
func (s *TabSession) IsShowingFrozenSnapshot() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.showingFrozen
}

// FrozenRoot returns a deep copy of the active frozen snapshot tree, or nil.
func (s *TabSession) FrozenRoot() *fyrebridge.SubtreeNode {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.showingFrozen || s.frozenRoot == nil {
		return nil
	}
	return s.frozenRoot.Clone()
}

// LiveAnnouncements returns the WAI-ARIA `aria-live` announcements from the latest render.
func (s *TabSession) LiveAnnouncements() []LiveAnnouncement {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.liveAnnouncements) == 0 {
		return nil
	}
	out := make([]LiveAnnouncement, len(s.liveAnnouncements))
	copy(out, s.liveAnnouncements)
	return out
}

// LastAnnouncement returns the highest-priority (assertive over polite) live
// announcement text from the latest render, or "" if none.
func (s *TabSession) LastAnnouncement() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	polite := ""
	for _, a := range s.liveAnnouncements {
		if a.Politeness == "assertive" && a.Text != "" {
			return a.Text
		}
		if a.Text != "" {
			polite = a.Text
		}
	}
	return polite
}

func (s *TabSession) setLiveAnnouncements(list []LiveAnnouncement) {
	s.mu.Lock()
	if len(list) == 0 {
		s.liveAnnouncements = nil
	} else {
		s.liveAnnouncements = make([]LiveAnnouncement, len(list))
		copy(s.liveAnnouncements, list)
	}
	s.mu.Unlock()
}

func (s *TabSession) captureFrozenSnapshot() {
	if s == nil || s.FrozenSnapshots == nil {
		return
	}
	root := s.Store.Root()
	if root == nil {
		return
	}
	s.mu.RLock()
	u := s.currentURL
	t := s.title
	off := s.scrollOffset
	s.mu.RUnlock()
	if u == "" {
		return
	}
	s.FrozenSnapshots.Put(FrozenSnapshot{
		URL:          u,
		Title:        t,
		ScrollOffset: off,
		Root:         root,
	})
}

// SelectedRow returns the highlighted row index for a List or Table node.
func (s *TabSession) SelectedRow(nodeID fyrebridge.NodeID) int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.selectedRows[nodeID]
}

// SetSelectedRow sets the highlighted row index for a List or Table node.
func (s *TabSession) SetSelectedRow(nodeID fyrebridge.NodeID, row int) {
	if row < 0 {
		row = 0
	}
	s.mu.Lock()
	s.selectedRows[nodeID] = row
	s.mu.Unlock()
}

func (s *TabSession) snapshotSelectedRows() map[fyrebridge.NodeID]int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := make(map[fyrebridge.NodeID]int, len(s.selectedRows))
	for k, v := range s.selectedRows {
		cp[k] = v
	}
	return cp
}

func (s *TabSession) updateRenderMetadata(focusables []fyrebridge.NodeID, overlayActions map[fyrebridge.NodeID]string, tier fyrebridge.LifecycleTemplateTier) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.focusableIDs = make([]fyrebridge.NodeID, len(focusables))
	copy(s.focusableIDs, focusables)

	s.overlayActions = make(map[fyrebridge.NodeID]string, len(overlayActions))
	for k, v := range overlayActions {
		s.overlayActions[k] = v
	}
	s.activeOverlayTier = tier

	// Keep focus valid when the set of focusable nodes changes.
	if len(s.focusableIDs) == 0 {
		s.focusedNodeID = 0
		return
	}
	if s.focusedNodeID != 0 {
		for _, id := range s.focusableIDs {
			if id == s.focusedNodeID {
				return
			}
		}
	}
	// Default focus to the first focusable control if previous focus vanished.
	s.focusedNodeID = s.focusableIDs[0]
}

// Engine bridges a fyrebridge.Host with TabSessions, lifecycle template resolution,
// custom element & modifier registries, native TUI capabilities, client profile
// synchronization, reachability monitoring, DevTools, and Bubble Tea input dispatch.
type Engine struct {
	Host           fyrebridge.Host
	LifecycleStore *fyrebridge.LifecycleTemplateStore
	Elements       *ElementRegistry
	Modifiers      *ModifierRegistry
	ImageCache     *ImageCache
	DeepLinks      *DeepLinkRouter
	Reachability   *ReachabilityMonitor
	DevTools       *DevToolsServer

	mu           sync.RWMutex
	profile      fyrebridge.ClientProfile
	tabs         map[fyrebridge.TabID]*TabSession
	tabOrder     []fyrebridge.TabID
	activeTabID  fyrebridge.TabID
	capabilities map[string]Capability
	loadedFonts  map[string]fyrebridge.FontFacePayload
	diagnostics  *fyrebridge.DiagnosticSink
	unsubs       []func()
}

// NewEngine constructs an Engine wired to host, registers built-in TUI
// capabilities, wires JS->Native capability & native function hooks, and
// publishes the Bubble Tea `DialectManifest`, `DialectCapabilities`, and
// initial terminal `ClientProfile`.
func NewEngine(host fyrebridge.Host, profile fyrebridge.ClientProfile) *Engine {
	if strings.TrimSpace(profile.Dialect) == "" {
		profile.Dialect = fyrebridge.Dialect
	}

	var lifecycleStore *fyrebridge.LifecycleTemplateStore
	if provider, ok := host.(lifecycleStoreProvider); ok && provider.LifecycleTemplates() != nil {
		lifecycleStore = provider.LifecycleTemplates()
	} else {
		lifecycleStore = fyrebridge.NewLifecycleTemplateStore("")
	}

	e := &Engine{
		Host:           host,
		LifecycleStore: lifecycleStore,
		Elements:       NewElementRegistry(),
		Modifiers:      NewModifierRegistry(),
		ImageCache:     NewImageCache(64, 4*1024*1024),
		DeepLinks:      NewDeepLinkRouter(),
		profile:        profile,
		tabs:           make(map[fyrebridge.TabID]*TabSession),
		capabilities:   make(map[string]Capability),
		loadedFonts:    make(map[string]fyrebridge.FontFacePayload),
		diagnostics:    fyrebridge.NewDiagnosticSink(),
	}
	e.Reachability = NewReachabilityMonitor(e, nil)
	e.DevTools = NewDevToolsServer(e)

	// Register the 4 built-in canonical TUI capabilities (`fyre.*` only).
	builtins := []Capability{
		NewOSC52Clipboard(nil),
		NewBellHaptics(nil),
		NewOSCNotifications(nil),
		NewTUIFilePicker(""),
	}
	for _, capImpl := range builtins {
		e.capabilities[capImpl.ID()] = capImpl
	}

	if host != nil {
		for _, capImpl := range builtins {
			_ = host.RegisterCapabilityID(capImpl.ID())
		}
		host.SetCapabilityHook(e.dispatchCapabilityHook)
		host.SetNativeFunctionHook(e.dispatchNativeFunctionHook)

		_ = host.SetDialectCapabilities(e.currentDialectCapabilities())
		_ = host.RegisterDialectManifest(e.BuildDialectManifest())
		_ = host.SyncClientProfile(profile)

		e.unsubs = append(e.unsubs,
			host.OnCommit(e.handleCommit),
			host.OnNavigation(e.handleNavigation),
			host.OnConnectionState(e.handleConnectionState),
			host.OnDialogRequest(e.handleDialogRequest),
			host.OnDialogResponse(e.handleDialogResponse),
			host.OnConsole(e.handleConsole),
			host.OnFontFace(e.handleFontFace),
		)
	}

	e.Elements.setOnChanged(func() {
		_ = e.SyncDialectManifest()
	})
	e.Modifiers.setOnChanged(func() {
		ClearStyleCache()
		_ = e.SyncDialectManifest()
	})

	return e
}

// Close stops background monitors/DevTools, releases cgo hook handles and
// GC root cycles, releases tab GeometrySnapshots, and detaches host listeners.
func (e *Engine) Close() {
	if e == nil {
		return
	}
	if e.Reachability != nil {
		e.Reachability.Stop()
		e.Reachability.detach()
	}
	if e.DevTools != nil {
		e.DevTools.Stop()
		e.DevTools.detach()
	}
	if e.ImageCache != nil {
		e.ImageCache.Close()
	}
	if e.Elements != nil {
		e.Elements.setOnChanged(nil)
	}
	if e.Modifiers != nil {
		e.Modifiers.setOnChanged(nil)
	}

	// Explicitly clear cgo callback hooks on Host BEFORE detaching listeners or
	// closing tabs so cgo.Handle -> Engine -> LocalVMLMockHost GC root cycles
	// are broken immediately.
	if e.Host != nil {
		e.Host.SetCapabilityHook(nil)
		e.Host.SetNativeFunctionHook(nil)
		_ = e.Host.SetDialectCapabilities(nil)
	}

	e.mu.Lock()
	unsubs := e.unsubs
	e.unsubs = nil
	tabs := make([]*TabSession, 0, len(e.tabs))
	for _, s := range e.tabs {
		tabs = append(tabs, s)
	}
	e.tabs = make(map[fyrebridge.TabID]*TabSession)
	e.tabOrder = nil
	e.activeTabID = 0
	e.mu.Unlock()

	for _, fn := range unsubs {
		if fn != nil {
			fn()
		}
	}
	for _, s := range tabs {
		s.close()
	}
}

// SetTerminalWriter configures w as the output writer for built-in terminal
// escape capabilities (OSC52Clipboard, BellHaptics, and OSCNotifications).
func (e *Engine) SetTerminalWriter(w io.Writer) {
	if e == nil {
		return
	}
	if clip := e.Clipboard(); clip != nil {
		clip.SetWriter(w)
	}
	if hap := e.Haptics(); hap != nil {
		hap.SetWriter(w)
	}
	if notif := e.Notifications(); notif != nil {
		notif.SetWriter(w)
	}
}

// WaitImageLoadedCmd returns a Bubble Tea v2 command that wakes up whenever a
// background `<AsyncImage>` fetch finishes, allowing standalone apps without a
// tick timer to repaint immediately on image arrival.
func (e *Engine) WaitImageLoadedCmd() tea.Cmd {
	if e == nil || e.ImageCache == nil {
		return nil
	}
	return e.ImageCache.WaitImageLoadedCmd()
}

// Diagnostics returns the engine's deduplicated 1024-key FYRE-* diagnostic sink.
func (e *Engine) Diagnostics() *fyrebridge.DiagnosticSink {
	return e.diagnostics
}

// RecordDiagnostic emits d into the engine's deduplicated diagnostic sink and
// optionally records it on tabID's Store.
func (e *Engine) RecordDiagnostic(tabID fyrebridge.TabID, d fyrebridge.Diagnostic) {
	if e.diagnostics != nil {
		e.diagnostics.Emit(d)
	}
	if tabID != 0 {
		if s := e.Session(tabID); s != nil {
			s.Store.RecordDiagnostic(d)
		}
	}
}

// MARK: - Capabilities, Custom Registries & Dialect Manifest

// RegisterCapability registers a native TUI capability on both Engine and Host
// and refreshes the published DialectManifest.
func (e *Engine) RegisterCapability(capImpl Capability) error {
	if capImpl == nil || strings.TrimSpace(capImpl.ID()) == "" {
		return fyrebridge.ErrInvalidArgument
	}
	id := strings.TrimSpace(capImpl.ID())
	e.mu.Lock()
	e.capabilities[id] = capImpl
	e.mu.Unlock()

	if e.Host != nil {
		if err := e.Host.RegisterCapabilityID(id); err != nil {
			return err
		}
	}
	return e.SyncDialectManifest()
}

// UnregisterCapability removes a native TUI capability from Engine and Host
// and refreshes the published DialectManifest.
func (e *Engine) UnregisterCapability(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return fyrebridge.ErrInvalidArgument
	}
	e.mu.Lock()
	delete(e.capabilities, id)
	e.mu.Unlock()

	if e.Host != nil {
		if err := e.Host.UnregisterCapabilityID(id); err != nil {
			return err
		}
	}
	return e.SyncDialectManifest()
}

// Capability returns the registered Capability for exact canonical id.
func (e *Engine) Capability(id string) (Capability, bool) {
	key := strings.TrimSpace(id)
	e.mu.RLock()
	defer e.mu.RUnlock()
	c, ok := e.capabilities[key]
	return c, ok
}

// Clipboard returns the registered OSC52Clipboard capability (`fyre.clipboard`) if present.
func (e *Engine) Clipboard() *OSC52Clipboard {
	if c, ok := e.Capability(ClipboardCapabilityID); ok {
		if clip, ok := c.(*OSC52Clipboard); ok {
			return clip
		}
	}
	return nil
}

// Haptics returns the registered BellHaptics capability (`fyre.haptics`) if present.
func (e *Engine) Haptics() *BellHaptics {
	if c, ok := e.Capability(HapticsCapabilityID); ok {
		if h, ok := c.(*BellHaptics); ok {
			return h
		}
	}
	return nil
}

// Notifications returns the registered OSCNotifications capability (`fyre.notifications`) if present.
func (e *Engine) Notifications() *OSCNotifications {
	if c, ok := e.Capability(NotificationsCapabilityID); ok {
		if n, ok := c.(*OSCNotifications); ok {
			return n
		}
	}
	return nil
}

// FilePicker returns the registered TUIFilePicker capability (`fyre.filePicker`) if present.
func (e *Engine) FilePicker() *TUIFilePicker {
	if c, ok := e.Capability(FilePickerCapabilityID); ok {
		if fp, ok := c.(*TUIFilePicker); ok {
			return fp
		}
	}
	return nil
}

// LoadedFonts returns a snapshot of validated @font-face payloads registered on this engine.
func (e *Engine) LoadedFonts() map[string]fyrebridge.FontFacePayload {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make(map[string]fyrebridge.FontFacePayload, len(e.loadedFonts))
	for k, v := range e.loadedFonts {
		out[k] = v
	}
	return out
}

// CapabilityIDs returns all registered capability IDs in sorted order.
func (e *Engine) CapabilityIDs() []string {
	e.mu.RLock()
	out := make([]string, 0, len(e.capabilities))
	for id := range e.capabilities {
		out = append(out, id)
	}
	e.mu.RUnlock()
	sort.Strings(out)
	return out
}

// InvokeCapability invokes a registered capability through the host C ABI
// (`crane_mock_host_invoke_capability` -> cgo hook -> Capability.Invoke).
func (e *Engine) InvokeCapability(capID, method, payloadJSON string) (string, error) {
	if e.Host != nil {
		res, err := e.Host.InvokeCapability(capID, method, payloadJSON)
		if err != nil {
			return "", err
		}
		var errWrap struct {
			Error string `json:"error"`
		}
		if json.Unmarshal([]byte(res), &errWrap) == nil && errWrap.Error != "" {
			return res, fmt.Errorf("%s", errWrap.Error)
		}
		return res, nil
	}
	capImpl, ok := e.Capability(capID)
	if !ok {
		return "", fmt.Errorf("capability %q not registered", capID)
	}
	return capImpl.Invoke(method, payloadJSON)
}

func (e *Engine) dispatchCapabilityHook(capID, method, payloadJSON string) string {
	capImpl, ok := e.Capability(capID)
	if !ok {
		out, _ := json.Marshal(map[string]string{"error": fmt.Sprintf("capability %q not found", capID)})
		return string(out)
	}
	res, err := capImpl.Invoke(method, payloadJSON)
	if err != nil {
		out, _ := json.Marshal(map[string]string{"error": err.Error()})
		return string(out)
	}
	return res
}

// RegisterElement registers a custom VML element on Engine.Elements and updates the manifest.
func (e *Engine) RegisterElement(tag string, descriptor ElementDescriptor, renderer ElementRenderer) error {
	return e.Elements.RegisterElement(tag, descriptor, renderer)
}

// RegisterModifier registers a custom VSS/Lip Gloss modifier on Engine.Modifiers.
func (e *Engine) RegisterModifier(name string, allowedTags []string, handler ModifierHandler) {
	e.Modifiers.RegisterModifier(name, allowedTags, handler)
}

// RegisterFunction registers a JS->Native element function on Engine.Elements.
func (e *Engine) RegisterFunction(name string, fn NativeFunction) {
	e.Elements.RegisterFunction(name, fn)
}

// InvokeFunction invokes a registered native function through the host C ABI
// (`crane_mock_host_invoke_native_function` -> cgo hook -> NativeFunction).
func (e *Engine) InvokeFunction(tabID fyrebridge.TabID, nodeID fyrebridge.NodeID, fnName, argJSON string) (string, error) {
	if e.Host != nil {
		res, err := e.Host.InvokeNativeFunction(tabID, nodeID, fnName, argJSON)
		if err != nil {
			return "", err
		}
		var errWrap struct {
			Error string `json:"error"`
		}
		if json.Unmarshal([]byte(res), &errWrap) == nil && errWrap.Error != "" {
			return res, fmt.Errorf("%s", errWrap.Error)
		}
		return res, nil
	}
	return e.Elements.InvokeFunction(tabID, nodeID, fnName, argJSON)
}

func (e *Engine) dispatchNativeFunctionHook(tabID fyrebridge.TabID, nodeID fyrebridge.NodeID, fnName, argJSON string) string {
	res, err := e.Elements.InvokeFunction(tabID, nodeID, fnName, argJSON)
	if err != nil {
		out, _ := json.Marshal(map[string]string{"error": err.Error()})
		return string(out)
	}
	return res
}

// BuildDialectManifest constructs the complete `FYRE_WIRE_V1` DialectManifest
// describing all built-in + custom elements, modifiers, native functions, and capabilities.
func (e *Engine) BuildDialectManifest() fyrebridge.DialectManifest {
	descs := e.Elements.Descriptors()
	elems := make([]fyrebridge.ElementDefinitionSpec, len(descs))
	for i, d := range descs {
		elems[i] = d.ToWireSpec()
	}

	modSet := make(map[string]struct{})
	for _, m := range SupportedModifiers() {
		modSet[m] = struct{}{}
	}
	for _, m := range e.Modifiers.ModifierNames() {
		modSet[m] = struct{}{}
	}
	mods := make([]string, 0, len(modSet))
	for m := range modSet {
		mods = append(mods, m)
	}
	sort.Strings(mods)

	return fyrebridge.DialectManifest{
		Dialect:         fyrebridge.Dialect,
		ContentType:     fyrebridge.VMLMediaType,
		VSSMediaType:    fyrebridge.VSSMediaType,
		Elements:        elems,
		Modifiers:       mods,
		NativeFunctions: e.Elements.FunctionNames(),
		CapabilityIDs:   e.CapabilityIDs(),
	}
}

func (e *Engine) currentDialectCapabilities() *fyrebridge.DialectCapabilities {
	elems := append([]string{"vml", "head", "body"}, e.Elements.ElementNames()...)
	mods := append([]string(nil), SupportedModifiers()...)
	mods = append(mods, e.Modifiers.ModifierNames()...)
	reg := e.Modifiers
	return fyrebridge.NewDialectCapabilities(
		fyrebridge.Dialect,
		elems,
		mods,
		func(signature string) bool {
			trimmed := strings.TrimSpace(signature)
			if trimmed == "" {
				return false
			}
			opts := DefaultStyleApplyOptions()
			opts.Registry = reg
			_, hints := ApplyModifiersWithOptions(lipgloss.NewStyle(), []string{trimmed}, opts)
			return len(hints.Diagnostics) == 0
		},
	)
}

// SyncDialectManifest republishes both DialectManifest and DialectCapabilities to Host.
func (e *Engine) SyncDialectManifest() error {
	if e.Host == nil {
		return nil
	}
	_ = e.Host.SetDialectCapabilities(e.currentDialectCapabilities())
	return e.Host.RegisterDialectManifest(e.BuildDialectManifest())
}

// StartDevTools starts the local HTTP/JSON-RPC/MCP DevTools server backed by the host.
func (e *Engine) StartDevTools(opts fyrebridge.DevToolsOptions) (fyrebridge.DevToolsInfo, error) {
	return e.DevTools.Start(opts)
}

// StopDevTools stops the local DevTools server and notifies the host.
func (e *Engine) StopDevTools() {
	if e.DevTools != nil {
		e.DevTools.Stop()
	}
}

// Profile returns the current terminal ClientProfile.
func (e *Engine) Profile() fyrebridge.ClientProfile {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.profile
}

// SyncClientProfile updates the active terminal ClientProfile and propagates it
// to the underlying Host so VSS `@media` rules re-evaluate reactively.
func (e *Engine) SyncClientProfile(profile fyrebridge.ClientProfile) error {
	if strings.TrimSpace(profile.Dialect) == "" {
		profile.Dialect = fyrebridge.Dialect
	}
	e.mu.Lock()
	e.profile = profile
	e.mu.Unlock()
	if e.Host == nil {
		return nil
	}
	return e.Host.SyncClientProfile(profile)
}

// CreateTab creates a new tab in the host and registers its TabSession.
// Even if initial navigation fails (e.g. offline/503), the TabSession is created
// so lifecycle overlays can be rendered cleanly.
func (e *Engine) CreateTab(initialURL string) (*TabSession, error) {
	if e.Host == nil {
		return nil, fyrebridge.ErrTabNotFound
	}
	// Create empty tab first so our TabSession exists BEFORE initial commits/events fire.
	id, err := e.Host.CreateTab("")
	if err != nil {
		return nil, err
	}
	session := newTabSession(id)
	e.mu.Lock()
	e.tabs[id] = session
	e.tabOrder = append(e.tabOrder, id)
	if e.activeTabID == 0 {
		e.activeTabID = id
	}
	e.mu.Unlock()

	if strings.TrimSpace(initialURL) != "" {
		if navErr := e.Navigate(id, initialURL); navErr != nil {
			return session, navErr
		}
	}
	return session, nil
}

// CloseTab closes tabID on the host and removes its session.
func (e *Engine) CloseTab(tabID fyrebridge.TabID) error {
	e.mu.Lock()
	sess := e.tabs[tabID]
	delete(e.tabs, tabID)
	for i, id := range e.tabOrder {
		if id == tabID {
			e.tabOrder = append(e.tabOrder[:i], e.tabOrder[i+1:]...)
			break
		}
	}
	if e.activeTabID == tabID {
		e.activeTabID = 0
		if len(e.tabOrder) > 0 {
			e.activeTabID = e.tabOrder[0]
		}
	}
	e.mu.Unlock()
	if sess != nil {
		sess.close()
	}
	if e.Host == nil {
		return nil
	}
	return e.Host.CloseTab(tabID)
}

// Session returns the TabSession for tabID, or nil if absent.
func (e *Engine) Session(tabID fyrebridge.TabID) *TabSession {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.tabs[tabID]
}

// ActiveSession returns the currently active TabSession, or nil.
func (e *Engine) ActiveSession() *TabSession {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.tabs[e.activeTabID]
}

// SetActiveTab selects tabID as the active tab.
func (e *Engine) SetActiveTab(tabID fyrebridge.TabID) {
	e.mu.Lock()
	if _, ok := e.tabs[tabID]; ok {
		e.activeTabID = tabID
	}
	e.mu.Unlock()
}

// SetCSSEnv forwards physical TRBL CSS env() safe-area & keyboard insets to Host.
func (e *Engine) SetCSSEnv(tabID fyrebridge.TabID, env fyrebridge.CSSEnv) error {
	if e.Host == nil {
		return fyrebridge.ErrTabNotFound
	}
	return e.Host.SetCSSEnv(tabID, env)
}

// Navigate validates rawURL against the client-spec v1.2.0 navigation policy,
// captures a frozen back-stack snapshot, resets scroll offset, and navigates tabID.
func (e *Engine) Navigate(tabID fyrebridge.TabID, rawURL string) error {
	var baseURL string
	if s := e.Session(tabID); s != nil {
		baseURL = s.CurrentURL()
	}
	cleanURL, ok := SanitizeURL(rawURL, baseURL, URLContextNavigation)
	if !ok {
		err := fmt.Errorf("%s: navigation URL %q rejected by security policy", fyrebridge.DiagNavInvalid, rawURL)
		e.RecordDiagnostic(tabID, fyrebridge.Diagnostic{
			Severity: fyrebridge.DiagnosticError,
			Code:     fyrebridge.DiagNavInvalid,
			Message:  err.Error(),
		})
		return err
	}
	if s := e.Session(tabID); s != nil {
		s.captureFrozenSnapshot()
		s.SetScrollOffset(0)
	}
	if e.Host == nil {
		return fyrebridge.ErrTabNotFound
	}
	return e.Host.Navigate(tabID, cleanURL)
}

// GoBack navigates tabID backward one history entry.
func (e *Engine) GoBack(tabID fyrebridge.TabID) error {
	if s := e.Session(tabID); s != nil {
		s.captureFrozenSnapshot()
		s.SetScrollOffset(0)
	}
	if e.Host == nil {
		return fyrebridge.ErrTabNotFound
	}
	return e.Host.GoBack(tabID)
}

// GoForward navigates tabID forward one history entry.
func (e *Engine) GoForward(tabID fyrebridge.TabID) error {
	if s := e.Session(tabID); s != nil {
		s.captureFrozenSnapshot()
		s.SetScrollOffset(0)
	}
	if e.Host == nil {
		return fyrebridge.ErrTabNotFound
	}
	return e.Host.GoForward(tabID)
}

// GoHistory traverses tabID's history stack by an arbitrary signed delta.
func (e *Engine) GoHistory(tabID fyrebridge.TabID, delta int) error {
	if s := e.Session(tabID); s != nil {
		s.captureFrozenSnapshot()
		s.SetScrollOffset(0)
	}
	if e.Host == nil {
		return fyrebridge.ErrTabNotFound
	}
	return e.Host.GoHistory(tabID, delta)
}

// RequestResync requests a full state resynchronization for tabID from the Host.
func (e *Engine) RequestResync(tabID fyrebridge.TabID) error {
	if e.Host == nil {
		return fyrebridge.ErrTabNotFound
	}
	return e.Host.RequestResync(tabID)
}

// SameDocumentReplace replaces tabID's current URL & title in place without
// pushing a new history entry or tearing down the DOM tree.
func (e *Engine) SameDocumentReplace(tabID fyrebridge.TabID, rawURL, title string) error {
	if e.Host == nil {
		return fyrebridge.ErrTabNotFound
	}
	if strings.TrimSpace(rawURL) != "" {
		cleanURL, ok := SanitizeURL(rawURL, "", URLContextNavigation)
		if !ok {
			return fmt.Errorf("%s: same-document URL %q rejected by security policy", fyrebridge.DiagNavInvalid, rawURL)
		}
		rawURL = cleanURL
	}
	if p, ok := e.Host.(sameDocReplaceProvider); ok {
		return p.SameDocumentReplace(tabID, rawURL, title)
	}
	if s := e.Session(tabID); s != nil {
		s.mu.Lock()
		s.currentURL = rawURL
		if title != "" {
			s.title = title
		}
		s.presentationHint = fyrebridge.PresentationReplace
		s.mu.Unlock()
	}
	return nil
}

// ShowFrozenSnapshot activates the cached LRU frozen snapshot for url on tabID.
// While showing a frozen snapshot, non-navigation input events are suppressed
// (`FYRE-EVT-002`) until a live commit replaces the root or ClearFrozenSnapshot is called.
func (e *Engine) ShowFrozenSnapshot(tabID fyrebridge.TabID, url string) bool {
	s := e.Session(tabID)
	if s == nil || s.FrozenSnapshots == nil {
		return false
	}
	snap, ok := s.FrozenSnapshots.Get(url)
	if !ok {
		return false
	}
	s.mu.Lock()
	s.showingFrozen = true
	s.frozenRoot = snap.Root
	s.scrollOffset = snap.ScrollOffset
	s.mu.Unlock()
	return true
}

// ClearFrozenSnapshot exits frozen back-stack snapshot display mode on tabID.
func (e *Engine) ClearFrozenSnapshot(tabID fyrebridge.TabID) {
	if s := e.Session(tabID); s != nil {
		s.mu.Lock()
		s.showingFrozen = false
		s.frozenRoot = nil
		s.mu.Unlock()
	}
}

// SetPreferences propagates user accessibility/appearance preferences to the
// Host and updates the active ClientProfile reactively.
func (e *Engine) SetPreferences(prefs fyrebridge.UserPreferences) error {
	if e.Host != nil {
		if err := e.Host.SetPreferences(prefs); err != nil {
			return err
		}
	}
	p := e.Profile()
	if prefs.ColorScheme != "" {
		p.ColorScheme = prefs.ColorScheme
	}
	p.ReducedMotion = prefs.ReducedMotion
	p.HighContrast = prefs.HighContrast
	return e.SyncClientProfile(p)
}

// SetVisibility informs the Host whether tabID is currently visible.
func (e *Engine) SetVisibility(tabID fyrebridge.TabID, visible bool) error {
	if e.Host == nil {
		return fyrebridge.ErrTabNotFound
	}
	return e.Host.SetVisibility(tabID, visible)
}

// FlushStorage triggers persistent storage flushing on the Host.
func (e *Engine) FlushStorage() error {
	if e.Host == nil {
		return nil
	}
	return e.Host.FlushStorage()
}

// HandleMemoryPressure notifies the Host of memory pressure and reclaims client
// caches: clears the 512-entry style LRU, shrinks/clears ImageCache and frozen
// back-stack snapshots, and invokes Store.ShrinkIfNeeded() on all open tabs.
func (e *Engine) HandleMemoryPressure(level fyrebridge.MemoryPressureLevel) error {
	ClearStyleCache()
	if e.ImageCache != nil {
		if level >= fyrebridge.MemoryPressureCritical {
			e.ImageCache.Clear()
		} else {
			e.ImageCache.ShrinkHalf()
		}
	}

	e.mu.RLock()
	tabs := make([]*TabSession, 0, len(e.tabs))
	for _, s := range e.tabs {
		tabs = append(tabs, s)
	}
	e.mu.RUnlock()

	for _, s := range tabs {
		s.Store.ShrinkIfNeeded()
		if s.FrozenSnapshots != nil {
			if level >= fyrebridge.MemoryPressureCritical {
				s.FrozenSnapshots.Clear()
			} else {
				s.FrozenSnapshots.EvictHalf()
			}
		}
		if level >= fyrebridge.MemoryPressureCritical && s.Transitions != nil {
			s.Transitions.Reset()
		}
	}

	if e.Host != nil {
		return e.Host.NotifyMemoryPressure(level)
	}
	return nil
}

// SaveSessionState serializes all open tabs into a bounded <= 64 KB JSON
// RestorableSessionState snapshot.
func (e *Engine) SaveSessionState() ([]byte, error) {
	e.mu.RLock()
	order := append([]fyrebridge.TabID(nil), e.tabOrder...)
	activeID := e.activeTabID
	tabsMap := make(map[fyrebridge.TabID]*TabSession, len(e.tabs))
	for id, s := range e.tabs {
		tabsMap[id] = s
	}
	e.mu.RUnlock()

	st := RestorableSessionState{
		Version: 1,
		Tabs:    make([]RestorableTabState, 0, len(order)),
	}
	for i, id := range order {
		s := tabsMap[id]
		if s == nil {
			continue
		}
		if id == activeID {
			st.ActiveTabIdx = len(st.Tabs)
		}
		s.mu.RLock()
		rt := RestorableTabState{
			URL:          s.currentURL,
			Title:        s.title,
			ScrollOffset: s.scrollOffset,
			History:      append([]string(nil), s.historyURLs...),
		}
		focusedID := s.focusedNodeID
		s.mu.RUnlock()

		if focusedID != 0 {
			if n := s.Store.Node(focusedID); n != nil {
				if domID, ok := n.Attr("id"); ok {
					rt.FocusedDOMID = domID
				}
			}
		}
		rt.FormValues = collectFormValues(s.Store.Root())
		st.Tabs = append(st.Tabs, rt)
		_ = i
	}
	return st.MarshalBounded()
}

// RestoreSessionState restores tabs, scroll offsets, and focus from a bounded
// <= 64 KB JSON RestorableSessionState payload.
func (e *Engine) RestoreSessionState(data []byte) error {
	st, err := UnmarshalRestorableSessionState(data)
	if err != nil {
		return err
	}
	if len(st.Tabs) == 0 {
		return nil
	}
	var restoredIDs []fyrebridge.TabID
	for _, rt := range st.Tabs {
		sess, navErr := e.CreateTab(rt.URL)
		if sess == nil {
			return navErr
		}
		sess.SetScrollOffset(rt.ScrollOffset)
		if rt.FocusedDOMID != "" {
			if n := sess.Store.FindByAttrID(rt.FocusedDOMID); n != nil {
				e.SetFocus(sess.ID, n.ID)
			}
		}
		for domID, val := range rt.FormValues {
			if n := sess.Store.FindByAttrID(domID); n != nil {
				st := fyrebridge.TextControlState(val)
				rev := sess.Store.RecordLocalEdit(n.ID, st)
				_ = e.DispatchInput(sess.ID, fyrebridge.EditControlEvent{
					NodeID:       n.ID,
					State:        st,
					EditRevision: rev,
				})
			}
		}
		restoredIDs = append(restoredIDs, sess.ID)
	}
	if st.ActiveTabIdx >= 0 && st.ActiveTabIdx < len(restoredIDs) {
		e.SetActiveTab(restoredIDs[st.ActiveTabIdx])
	}
	return nil
}

func collectFormValues(root *fyrebridge.SubtreeNode) map[string]string {
	if root == nil {
		return nil
	}
	var vals map[string]string
	stack := []*fyrebridge.SubtreeNode{root}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur == nil {
			continue
		}
		if cur.Kind == fyrebridge.NodeKindElement && cur.ControlState != nil && cur.ControlState.Kind == fyrebridge.ControlStateText {
			if domID, ok := cur.Attr("id"); ok && domID != "" && cur.ControlState.Text != "" {
				if vals == nil {
					vals = make(map[string]string)
				}
				vals[domID] = cur.ControlState.Text
			}
		}
		for i := len(cur.Children) - 1; i >= 0; i-- {
			if cur.Children[i] != nil {
				stack = append(stack, cur.Children[i])
			}
		}
	}
	return vals
}

func (e *Engine) reloadDisconnectedTabs() {
	e.mu.RLock()
	tabs := make([]*TabSession, 0, len(e.tabs))
	for _, s := range e.tabs {
		tabs = append(tabs, s)
	}
	e.mu.RUnlock()

	for _, s := range tabs {
		if s.ConnectionState().Kind == fyrebridge.ConnectionDisconnected {
			_ = e.Reload(s.ID)
		}
	}
}

// Reload reloads the active URL of tabID. If the previous navigation failed
// before committing to history, it retries the failed URL directly.
func (e *Engine) Reload(tabID fyrebridge.TabID) error {
	if e.Host == nil {
		return fyrebridge.ErrTabNotFound
	}
	if s := e.Session(tabID); s != nil {
		s.mu.RLock()
		failedURL := s.lastNavFailedURL
		connKind := s.connectionState.Kind
		s.mu.RUnlock()
		if connKind != fyrebridge.ConnectionConnected && failedURL != "" {
			return e.Host.Navigate(tabID, failedURL)
		}
	}
	return e.Host.Reload(tabID)
}

// PopToRoot pops tabID's navigation history back to entry 0.
func (e *Engine) PopToRoot(tabID fyrebridge.TabID) error {
	if s := e.Session(tabID); s != nil {
		s.SetScrollOffset(0)
	}
	if e.Host == nil {
		return fyrebridge.ErrTabNotFound
	}
	return e.Host.PopToRoot(tabID)
}

// HistoryDepth returns the total number of entries in tabID's history stack.
func (e *Engine) HistoryDepth(tabID fyrebridge.TabID) int {
	if p, ok := e.Host.(historyLenProvider); ok {
		return p.HistoryLength(tabID)
	}
	if s := e.Session(tabID); s != nil {
		return s.HistoryDepth()
	}
	return 0
}

// DispatchInput validates and dispatches an InputEvent to the underlying Host.
// Suppresses non-navigation events while showing a frozen back-stack snapshot
// (`FYRE-EVT-002`) and validates CustomEvent JSON detail (`FYRE-EVT-001`).
func (e *Engine) DispatchInput(tabID fyrebridge.TabID, event fyrebridge.InputEvent) error {
	if s := e.Session(tabID); s != nil && s.IsShowingFrozenSnapshot() {
		e.RecordDiagnostic(tabID, fyrebridge.Diagnostic{
			Severity: fyrebridge.DiagnosticWarning,
			Code:     fyrebridge.DiagEventDropped,
			Message:  fmt.Sprintf("suppressed %T while displaying frozen back-stack snapshot", event),
		})
		return nil
	}
	if ce, ok := event.(fyrebridge.CustomEvent); ok && strings.TrimSpace(ce.Detail) != "" {
		if !json.Valid([]byte(ce.Detail)) {
			err := fmt.Errorf("%s: CustomEvent %q has invalid JSON detail", fyrebridge.DiagEventInvalidJSON, ce.Name)
			e.RecordDiagnostic(tabID, fyrebridge.Diagnostic{
				Severity: fyrebridge.DiagnosticError,
				Code:     fyrebridge.DiagEventInvalidJSON,
				Message:  err.Error(),
				NodeID:   ce.NodeID,
			})
			return err
		}
	}
	if e.Host == nil {
		return fyrebridge.ErrTabNotFound
	}
	return e.Host.DispatchInput(tabID, event)
}

// SetHover updates the hovered NodeID on tabID and dispatches HoverEvent leave/enter
// transitions to the Host so VSS `:hover` rules react live.
func (e *Engine) SetHover(tabID fyrebridge.TabID, nodeID fyrebridge.NodeID) error {
	s := e.Session(tabID)
	if s == nil {
		return fyrebridge.ErrTabNotFound
	}
	prev := s.HoveredNodeID()
	if prev == nodeID {
		return nil
	}
	s.SetHoveredNodeID(nodeID)
	if prev != 0 {
		if err := e.DispatchInput(tabID, fyrebridge.HoverEvent{NodeID: prev, Hovering: false}); err != nil {
			return err
		}
	}
	if nodeID != 0 {
		if err := e.DispatchInput(tabID, fyrebridge.HoverEvent{NodeID: nodeID, Hovering: true}); err != nil {
			return err
		}
	}
	return nil
}

// DispatchPaste handles terminal bracketed-paste text by emitting an IMEEvent
// (phase=end) for the focused text control and inserting the pasted text.
func (e *Engine) DispatchPaste(tabID fyrebridge.TabID, text string) error {
	if text == "" {
		return nil
	}
	s := e.Session(tabID)
	if s == nil {
		return fyrebridge.ErrTabNotFound
	}
	if dlg := s.ActiveDialog(); dlg != nil && dlg.Kind == fyrebridge.DialogPrompt {
		s.SetDialogPromptValue(s.DialogPromptValue() + text)
		return nil
	}
	nodeID := s.FocusedNodeID()
	if nodeID == 0 {
		return nil
	}
	if err := e.DispatchInput(tabID, fyrebridge.IMEEvent{
		NodeID: nodeID,
		Phase:  fyrebridge.IMEPhaseEnd,
		Text:   text,
	}); err != nil {
		return err
	}
	if e.IsFocusedTextInput(tabID) {
		_, err := e.EditFocusedText(tabID, "insert", text)
		return err
	}
	return nil
}

// RespondDialog resolves the active dialog on tabID and notifies the Host.
func (e *Engine) RespondDialog(tabID fyrebridge.TabID, accepted bool, value string) error {
	s := e.Session(tabID)
	if s == nil {
		return fyrebridge.ErrTabNotFound
	}
	dlg := s.ActiveDialog()
	if dlg == nil {
		return fyrebridge.ErrDialogNotFound
	}
	s.mu.Lock()
	s.activeDialog = nil
	s.dialogPromptValue = ""
	s.dialogSelectedBtn = 0
	s.mu.Unlock()

	if e.Host == nil {
		return nil
	}
	return e.Host.RespondDialog(fyrebridge.DialogResponse{
		RequestID: dlg.ID,
		Accepted:  accepted,
		Value:     value,
	})
}

// ResolveLifecycleTemplate resolves the highest-precedence VML §5 lifecycle
// template for tabID's current ConnectionState across the 4-tier cascade:
// Live <head> > Persisted <head> > App-Bundled > Built-in.
func (e *Engine) ResolveLifecycleTemplate(tabID fyrebridge.TabID) *fyrebridge.LifecycleTemplate {
	s := e.Session(tabID)
	if s == nil || e.LifecycleStore == nil {
		return nil
	}
	conn := s.ConnectionState()
	kind, ok := conn.LifecycleTemplateKind()
	if !ok {
		return nil
	}
	originURL := conn.URL
	if originURL == "" {
		originURL = s.CurrentURL()
	}
	return e.LifecycleStore.Resolve(kind, originURL)
}

// HandleLifecycleAction executes a local VML §5 lifecycle button action
// (`retry`, `reload`, `back`, `pop-to-root`).
func (e *Engine) HandleLifecycleAction(tabID fyrebridge.TabID, action string) error {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "retry", "reload":
		return e.Reload(tabID)
	case "back":
		return e.GoBack(tabID)
	case "pop-to-root", "root":
		return e.PopToRoot(tabID)
	default:
		return nil
	}
}

// FocusNext moves focus to the next focusable control in tabID.
func (e *Engine) FocusNext(tabID fyrebridge.TabID) fyrebridge.NodeID {
	return e.moveFocus(tabID, +1)
}

// FocusPrev moves focus to the previous focusable control in tabID.
func (e *Engine) FocusPrev(tabID fyrebridge.TabID) fyrebridge.NodeID {
	return e.moveFocus(tabID, -1)
}

func (e *Engine) moveFocus(tabID fyrebridge.TabID, delta int) fyrebridge.NodeID {
	s := e.Session(tabID)
	if s == nil {
		return 0
	}
	ids := s.FocusableIDs()
	if len(ids) == 0 {
		return 0
	}
	cur := s.FocusedNodeID()
	idx := -1
	for i, id := range ids {
		if id == cur {
			idx = i
			break
		}
	}
	nextIdx := 0
	if idx >= 0 {
		nextIdx = (idx + delta + len(ids)) % len(ids)
	} else if delta < 0 {
		nextIdx = len(ids) - 1
	}
	nextID := ids[nextIdx]
	e.SetFocus(tabID, nextID)
	return nextID
}

// SetFocus moves focus to nodeID in tabID and notifies the Host if nodeID belongs
// to the live DOM tree (so VSS `:focus` rules react immediately).
func (e *Engine) SetFocus(tabID fyrebridge.TabID, nodeID fyrebridge.NodeID) {
	s := e.Session(tabID)
	if s == nil {
		return
	}
	s.SetFocusedNodeID(nodeID)
	s.mu.RLock()
	_, isOverlay := s.overlayActions[nodeID]
	s.mu.RUnlock()

	if !isOverlay && e.Host != nil {
		_ = e.Host.DispatchInput(tabID, fyrebridge.FocusChangedEvent{NodeID: nodeID})
	}
}

// FocusNode focuses nodeID in tabID and synchronizes `:focus` interaction state
// on the Host so VSS `&:focus` rules fire immediately.
func (e *Engine) FocusNode(tabID fyrebridge.TabID, nodeID fyrebridge.NodeID) {
	e.SetFocus(tabID, nodeID)
}

// ClickHit handles a cell-space left-click on hit (where relX = clickX - hit.X).
func (e *Engine) ClickHit(tabID fyrebridge.TabID, hit HitRect, relX int) error {
	s := e.Session(tabID)
	if s == nil {
		return fyrebridge.ErrTabNotFound
	}

	switch hit.Kind {
	case "filepicker-up":
		if fp := e.FilePicker(); fp != nil {
			return fp.ParentDir()
		}
		return nil

	case "filepicker-item":
		if fp := e.FilePicker(); fp != nil && hit.RowIndex >= 0 {
			_, _, err := fp.SelectIndex(hit.RowIndex)
			return err
		}
		return nil

	case "filepicker-confirm":
		if fp := e.FilePicker(); fp != nil {
			_, _, err := fp.ActivateCursor()
			return err
		}
		return nil

	case "filepicker-cancel":
		if fp := e.FilePicker(); fp != nil {
			fp.Close()
		}
		return nil

	case "dialog-ok":
		return e.RespondDialog(tabID, true, s.DialogPromptValue())

	case "dialog-cancel":
		return e.RespondDialog(tabID, false, "")

	case "dialog-input":
		// Active Prompt dialog already captures keyboard typing.
		return nil

	case "textinput":
		if hit.NodeID != 0 {
			e.FocusNode(tabID, hit.NodeID)
		}
		return nil

	case "button", "checkbox", "toggle", "switch", "radio", "select", "tab", "link", "modal-close":
		if hit.NodeID != 0 {
			e.FocusNode(tabID, hit.NodeID)
		}
		if hit.Action != "" {
			act := strings.ToLower(strings.TrimSpace(hit.Action))
			switch act {
			case "retry", "reload", "back", "pop-to-root", "root":
				return e.HandleLifecycleAction(tabID, act)
			}
		}
		if hit.NodeID != 0 {
			return e.ActivateNode(tabID, hit.NodeID)
		}
		return nil

	case "list":
		if hit.NodeID == 0 {
			return nil
		}
		e.FocusNode(tabID, hit.NodeID)
		node := s.Store.Node(hit.NodeID)
		if node != nil && node.Tag == "List" {
			if hit.RowIndex >= 0 {
				s.SetSelectedRow(hit.NodeID, hit.RowIndex)
			}
			return e.ActivateNode(tabID, hit.NodeID)
		}
		if node != nil && node.Tag == "ListItem" && hit.RowIndex >= 0 {
			if parentID := s.Store.ParentID(hit.NodeID); parentID != 0 {
				s.SetSelectedRow(parentID, hit.RowIndex)
			}
		}
		return e.ActivateNode(tabID, hit.NodeID)

	case "table":
		if hit.NodeID == 0 {
			return nil
		}
		e.FocusNode(tabID, hit.NodeID)
		if hit.RowIndex >= 0 {
			s.SetSelectedRow(hit.NodeID, hit.RowIndex)
		}
		return e.ActivateNode(tabID, hit.NodeID)

	case "slider", "stepper", "numberinput":
		if hit.NodeID == 0 {
			return nil
		}
		e.FocusNode(tabID, hit.NodeID)
		delta := +1
		switch hit.Action {
		case "dec":
			delta = -1
		case "inc":
			delta = +1
		default:
			if hit.W > 0 && relX < hit.W/2 {
				delta = -1
			}
		}
		return e.AdjustFocusedRange(tabID, delta)

	default:
		if hit.NodeID != 0 {
			e.FocusNode(tabID, hit.NodeID)
			return e.ActivateNode(tabID, hit.NodeID)
		}
		return nil
	}
}

// ActivateFocused activates the currently focused control in tabID.
func (e *Engine) ActivateFocused(tabID fyrebridge.TabID) error {
	s := e.Session(tabID)
	if s == nil {
		return fyrebridge.ErrTabNotFound
	}
	focused := s.FocusedNodeID()
	if focused == 0 {
		ids := s.FocusableIDs()
		if len(ids) == 0 {
			return nil
		}
		focused = ids[0]
		e.SetFocus(tabID, focused)
	}
	return e.ActivateNode(tabID, focused)
}

// ActivateNode activates nodeID in tabID (handling overlay actions, links,
// toggles, radios, tabs, steppers, and general button activation).
func (e *Engine) ActivateNode(tabID fyrebridge.TabID, nodeID fyrebridge.NodeID) error {
	s := e.Session(tabID)
	if s == nil {
		return fyrebridge.ErrTabNotFound
	}
	if nodeID == 0 {
		return nil
	}

	s.mu.RLock()
	overlayAct, isOverlay := s.overlayActions[nodeID]
	s.mu.RUnlock()
	if isOverlay {
		return e.HandleLifecycleAction(tabID, overlayAct)
	}

	node := s.Store.Node(nodeID)
	if node == nil || isARIADisabled(node) {
		return nil
	}

	switch node.Tag {
	case "Checkbox", "Toggle", "Switch":
		nextVal := true
		if node.ControlState != nil && node.ControlState.Kind == fyrebridge.ControlStateBool {
			nextVal = !node.ControlState.Bool
		} else if v, ok := node.Attr("checked"); ok {
			nextVal = !isTruthyAttr(v)
		}
		st := fyrebridge.BoolControlState(nextVal)
		rev := s.Store.RecordLocalEdit(nodeID, st)
		if err := e.DispatchInput(tabID, fyrebridge.EditControlEvent{
			NodeID:       nodeID,
			State:        st,
			EditRevision: rev,
		}); err != nil {
			return err
		}
		return e.DispatchInput(tabID, fyrebridge.ActivateEvent{NodeID: nodeID})

	case "RadioItem", "Radio":
		val, _ := node.Attr("value")
		if val == "" {
			val = strings.TrimSpace(node.TextContent())
		}
		parentID := s.Store.ParentID(nodeID)
		if parentID != 0 {
			if parent := s.Store.Node(parentID); parent != nil && parent.Tag == "RadioGroup" {
				st := fyrebridge.SelectionControlState(val)
				rev := s.Store.RecordLocalEdit(parentID, st)
				_ = e.DispatchInput(tabID, fyrebridge.EditControlEvent{
					NodeID:       parentID,
					State:        st,
					EditRevision: rev,
				})
			}
		} else if node.Tag == "Radio" {
			st := fyrebridge.BoolControlState(true)
			rev := s.Store.RecordLocalEdit(nodeID, st)
			_ = e.DispatchInput(tabID, fyrebridge.EditControlEvent{
				NodeID:       nodeID,
				State:        st,
				EditRevision: rev,
			})
		}
		return e.DispatchInput(tabID, fyrebridge.ActivateEvent{NodeID: nodeID})

	case "Select":
		return e.cycleSelectOption(tabID, node, +1)

	case "Tab":
		val, _ := node.Attr("value")
		if val == "" {
			val, _ = node.Attr("id")
		}
		if val == "" {
			val, _ = node.Attr("label")
		}
		parentID := s.Store.ParentID(nodeID)
		if parentID != 0 {
			if parent := s.Store.Node(parentID); parent != nil && parent.Tag == "Tabs" {
				st := fyrebridge.SelectionControlState(val)
				rev := s.Store.RecordLocalEdit(parentID, st)
				_ = e.DispatchInput(tabID, fyrebridge.EditControlEvent{
					NodeID:       parentID,
					State:        st,
					EditRevision: rev,
				})
			}
		}
		return e.DispatchInput(tabID, fyrebridge.ActivateEvent{NodeID: nodeID})

	case "ListItem":
		val, _ := node.Attr("value")
		if val == "" {
			val, _ = node.Attr("id")
		}
		if val == "" {
			val = strings.TrimSpace(node.TextContent())
		}
		parentID := s.Store.ParentID(nodeID)
		if parentID != 0 {
			if parent := s.Store.Node(parentID); parent != nil && parent.Tag == "List" {
				for idx, ch := range elementChildrenByTag(parent, "ListItem") {
					if ch != nil && ch.ID == nodeID {
						s.SetSelectedRow(parentID, idx)
						break
					}
				}
				st := fyrebridge.SelectionControlState(val)
				rev := s.Store.RecordLocalEdit(parentID, st)
				_ = e.DispatchInput(tabID, fyrebridge.EditControlEvent{
					NodeID:       parentID,
					State:        st,
					EditRevision: rev,
				})
			}
		}
		return e.DispatchInput(tabID, fyrebridge.ActivateEvent{NodeID: nodeID})

	case "List":
		idx := s.SelectedRow(nodeID)
		items := elementChildrenByTag(node, "ListItem")
		if len(items) > 0 {
			if idx >= len(items) {
				idx = len(items) - 1
			}
			item := items[idx]
			val, _ := item.Attr("value")
			if val == "" {
				val = strings.TrimSpace(item.TextContent())
			}
			st := fyrebridge.SelectionControlState(val)
			rev := s.Store.RecordLocalEdit(nodeID, st)
			_ = e.DispatchInput(tabID, fyrebridge.EditControlEvent{
				NodeID:       nodeID,
				State:        st,
				EditRevision: rev,
			})
			return e.DispatchInput(tabID, fyrebridge.ActivateEvent{NodeID: item.ID})
		}
		return e.DispatchInput(tabID, fyrebridge.ActivateEvent{NodeID: nodeID})

	case "Slider", "Stepper", "NumberInput":
		return e.AdjustFocusedRange(tabID, +1)

	case "Link":
		if href, ok := node.Attr("href"); ok && strings.TrimSpace(href) != "" {
			cleanHref, safe := SanitizeURL(href, s.CurrentURL(), URLContextLink)
			if !safe {
				e.RecordDiagnostic(tabID, fyrebridge.Diagnostic{
					Severity: fyrebridge.DiagnosticWarning,
					Code:     fyrebridge.DiagAttrSanitized,
					Message:  fmt.Sprintf("<Link> href=%q rejected by URL security policy", href),
					NodeID:   nodeID,
				})
				return fmt.Errorf("%s: unsafe link href rejected", fyrebridge.DiagAttrSanitized)
			}
			_ = e.DispatchInput(tabID, fyrebridge.ActivateEvent{NodeID: nodeID})
			low := strings.ToLower(cleanHref)
			if strings.HasPrefix(low, "mailto:") || strings.HasPrefix(low, "tel:") {
				return nil
			}
			return e.Navigate(tabID, cleanHref)
		}
		return e.DispatchInput(tabID, fyrebridge.ActivateEvent{NodeID: nodeID})

	default:
		return e.DispatchInput(tabID, fyrebridge.ActivateEvent{NodeID: nodeID})
	}
}

func isTextInputTag(tag string) bool {
	switch tag {
	case "TextInput", "TextField", "Input", "TextArea", "SearchBar", "SearchInput":
		return true
	default:
		return false
	}
}

// IsFocusedTextInput reports whether the currently focused control in tabID is a text input.
func (e *Engine) IsFocusedTextInput(tabID fyrebridge.TabID) bool {
	s := e.Session(tabID)
	if s == nil {
		return false
	}
	n := s.Store.Node(s.FocusedNodeID())
	return n != nil && isTextInputTag(n.Tag) && !isARIADisabled(n)
}

// IsFocusedTextArea reports whether the currently focused control in tabID is a multi-line `<TextArea>`.
func (e *Engine) IsFocusedTextArea(tabID fyrebridge.TabID) bool {
	s := e.Session(tabID)
	if s == nil {
		return false
	}
	n := s.Store.Node(s.FocusedNodeID())
	return n != nil && n.Tag == "TextArea" && !isARIADisabled(n)
}

type textLineSpan struct {
	start int
	end   int
}

func computeRuneLines(runes []rune) []textLineSpan {
	var lines []textLineSpan
	start := 0
	for i, r := range runes {
		if r == '\n' {
			lines = append(lines, textLineSpan{start: start, end: i})
			start = i + 1
		}
	}
	lines = append(lines, textLineSpan{start: start, end: len(runes)})
	return lines
}

func lineIndexForCursor(lines []textLineSpan, pos int) (lineIdx, col int) {
	for i, sp := range lines {
		if pos >= sp.start && pos <= sp.end {
			return i, pos - sp.start
		}
	}
	last := len(lines) - 1
	return last, lines[last].end - lines[last].start
}

// EditFocusedText applies cursor movement (`left`, `right`, `up`, `down`, `home`, `end`)
// or text edits (`insert`, `newline`, `backspace`, `delete`, `clear`) to a focused text
// input control at its live rune cursor index, dispatching unidirectional EditControlEvent
// with monotonic EditRevision and UTF-16 selection offsets.
func (e *Engine) EditFocusedText(tabID fyrebridge.TabID, action string, text string) (bool, error) {
	s := e.Session(tabID)
	if s == nil {
		return false, fyrebridge.ErrTabNotFound
	}
	nodeID := s.FocusedNodeID()
	n := s.Store.Node(nodeID)
	if n == nil || !isTextInputTag(n.Tag) || isARIADisabled(n) {
		return false, nil
	}

	cur := ""
	if n.ControlState != nil && n.ControlState.Kind == fyrebridge.ControlStateText {
		cur = n.ControlState.Text
	} else if v, ok := n.Attr("value"); ok {
		cur = v
	} else if n.Tag == "TextArea" {
		if txt := strings.TrimSpace(n.TextContent()); txt != "" {
			cur = txt
		}
	}

	runes := []rune(cur)
	pos := s.TextCursor(nodeID, len(runes))
	newPos := pos
	next := cur

	switch action {
	case "left":
		if pos > 0 {
			pos--
		}
		s.SetTextCursor(nodeID, pos)
		return true, nil
	case "right":
		if pos < len(runes) {
			pos++
		}
		s.SetTextCursor(nodeID, pos)
		return true, nil
	case "home":
		if n.Tag == "TextArea" {
			lines := computeRuneLines(runes)
			li, _ := lineIndexForCursor(lines, pos)
			s.SetTextCursor(nodeID, lines[li].start)
		} else {
			s.SetTextCursor(nodeID, 0)
		}
		return true, nil
	case "end":
		if n.Tag == "TextArea" {
			lines := computeRuneLines(runes)
			li, _ := lineIndexForCursor(lines, pos)
			s.SetTextCursor(nodeID, lines[li].end)
		} else {
			s.SetTextCursor(nodeID, len(runes))
		}
		return true, nil
	case "up":
		if n.Tag != "TextArea" {
			return false, nil
		}
		lines := computeRuneLines(runes)
		li, col := lineIndexForCursor(lines, pos)
		if li > 0 {
			prev := lines[li-1]
			targetCol := col
			if maxCol := prev.end - prev.start; targetCol > maxCol {
				targetCol = maxCol
			}
			s.SetTextCursor(nodeID, prev.start+targetCol)
		}
		return true, nil
	case "down":
		if n.Tag != "TextArea" {
			return false, nil
		}
		lines := computeRuneLines(runes)
		li, col := lineIndexForCursor(lines, pos)
		if li+1 < len(lines) {
			nxt := lines[li+1]
			targetCol := col
			if maxCol := nxt.end - nxt.start; targetCol > maxCol {
				targetCol = maxCol
			}
			s.SetTextCursor(nodeID, nxt.start+targetCol)
		}
		return true, nil
	case "insert":
		if text == "" {
			return false, nil
		}
		ins := []rune(text)
		next = string(runes[:pos]) + text + string(runes[pos:])
		newPos = pos + len(ins)
	case "newline":
		if n.Tag == "TextArea" {
			next = string(runes[:pos]) + "\n" + string(runes[pos:])
			newPos = pos + 1
		} else {
			return false, nil
		}
	case "backspace":
		if pos > 0 {
			next = string(runes[:pos-1]) + string(runes[pos:])
			newPos = pos - 1
		}
	case "delete":
		if pos < len(runes) {
			next = string(runes[:pos]) + string(runes[pos+1:])
			newPos = pos
		}
	case "clear":
		next = ""
		newPos = 0
	default:
		return false, nil
	}

	s.SetTextCursor(nodeID, newPos)
	if next == cur {
		return true, nil
	}
	u16Pos := RuneIndexToUTF16(next, newPos)
	st := fyrebridge.TextControlState(next)
	st.SelectionStart = &u16Pos
	st.SelectionEnd = &u16Pos
	rev := s.Store.RecordLocalEdit(nodeID, st)
	err := e.DispatchInput(tabID, fyrebridge.EditControlEvent{
		NodeID:       nodeID,
		State:        st,
		EditRevision: rev,
	})
	return true, err
}

func (e *Engine) cycleSelectOption(tabID fyrebridge.TabID, node *fyrebridge.SubtreeNode, delta int) error {
	opts := elementChildrenByTag(node, "Option")
	if len(opts) == 0 {
		return e.DispatchInput(tabID, fyrebridge.ActivateEvent{NodeID: node.ID})
	}
	curVal := ""
	if node.ControlState != nil && len(node.ControlState.Selection) > 0 {
		curVal = node.ControlState.Selection[0]
	} else {
		curVal = attrOr(node, "value", attrOr(node, "selected", ""))
	}
	curIdx := 0
	for i, opt := range opts {
		ov := attrOr(opt, "value", strings.TrimSpace(opt.TextContent()))
		if ov == curVal {
			curIdx = i
			break
		}
	}
	nextIdx := (curIdx + delta + len(opts)) % len(opts)
	nextVal := attrOr(opts[nextIdx], "value", strings.TrimSpace(opts[nextIdx].TextContent()))
	st := fyrebridge.SelectionControlState(nextVal)
	var rev uint64
	if s := e.Session(tabID); s != nil {
		rev = s.Store.RecordLocalEdit(node.ID, st)
	}
	if err := e.DispatchInput(tabID, fyrebridge.EditControlEvent{
		NodeID:       node.ID,
		State:        st,
		EditRevision: rev,
	}); err != nil {
		return err
	}
	return e.DispatchInput(tabID, fyrebridge.ActivateEvent{NodeID: node.ID})
}

// AdjustFocusedRange increments or decrements a focused Slider, Stepper, NumberInput, or Select by steps.
func (e *Engine) AdjustFocusedRange(tabID fyrebridge.TabID, steps int) error {
	s := e.Session(tabID)
	if s == nil {
		return fyrebridge.ErrTabNotFound
	}
	nodeID := s.FocusedNodeID()
	n := s.Store.Node(nodeID)
	if n == nil || isARIADisabled(n) {
		return nil
	}
	if n.Tag == "Select" {
		return e.cycleSelectOption(tabID, n, steps)
	}
	if n.Tag != "Slider" && n.Tag != "Stepper" && n.Tag != "NumberInput" {
		return nil
	}

	minVal := 0.0
	maxVal := 100.0
	stepVal := 1.0
	curVal := 0.0
	var minPtr, maxPtr, stepPtr *float64

	if n.ControlState != nil && n.ControlState.Kind == fyrebridge.ControlStateNumber {
		curVal = n.ControlState.Number
		if n.ControlState.Min != nil {
			minVal = *n.ControlState.Min
			minPtr = n.ControlState.Min
		}
		if n.ControlState.Max != nil {
			maxVal = *n.ControlState.Max
			maxPtr = n.ControlState.Max
		}
		if n.ControlState.Step != nil && *n.ControlState.Step > 0 {
			stepVal = *n.ControlState.Step
			stepPtr = n.ControlState.Step
		}
	} else {
		if v, err := strconv.ParseFloat(attrOr(n, "min", "0"), 64); err == nil {
			minVal = v
			minPtr = &minVal
		}
		if v, err := strconv.ParseFloat(attrOr(n, "max", "100"), 64); err == nil {
			maxVal = v
			maxPtr = &maxVal
		}
		if v, err := strconv.ParseFloat(attrOr(n, "step", "1"), 64); err == nil && v > 0 {
			stepVal = v
			stepPtr = &stepVal
		}
		if v, err := strconv.ParseFloat(attrOr(n, "value", "0"), 64); err == nil {
			curVal = v
		}
	}

	next := curVal + float64(steps)*stepVal
	if next < minVal {
		next = minVal
	}
	if next > maxVal {
		next = maxVal
	}
	// Clean floating-point drift for crisp display.
	next = math.Round(next*1000) / 1000
	st := fyrebridge.NumberControlState(next, minPtr, maxPtr, stepPtr)
	rev := s.Store.RecordLocalEdit(nodeID, st)

	return e.DispatchInput(tabID, fyrebridge.EditControlEvent{
		NodeID:       nodeID,
		State:        st,
		EditRevision: rev,
	})
}

// MoveFocusedSelection moves the highlighted row inside a focused List or Table.
// Returns true if handled by a focused collection widget.
func (e *Engine) MoveFocusedSelection(tabID fyrebridge.TabID, delta int) bool {
	s := e.Session(tabID)
	if s == nil {
		return false
	}
	nodeID := s.FocusedNodeID()
	n := s.Store.Node(nodeID)
	if n == nil {
		return false
	}

	switch n.Tag {
	case "List":
		items := elementChildrenByTag(n, "ListItem")
		if len(items) == 0 {
			return false
		}
		cur := s.SelectedRow(nodeID)
		next := cur + delta
		if next < 0 {
			next = 0
		}
		if next >= len(items) {
			next = len(items) - 1
		}
		s.SetSelectedRow(nodeID, next)
		val, _ := items[next].Attr("value")
		if val == "" {
			val = strings.TrimSpace(items[next].TextContent())
		}
		st := fyrebridge.SelectionControlState(val)
		rev := s.Store.RecordLocalEdit(nodeID, st)
		_ = e.DispatchInput(tabID, fyrebridge.EditControlEvent{
			NodeID:       nodeID,
			State:        st,
			EditRevision: rev,
		})
		return true

	case "Table":
		rows := tableDataRows(n)
		if len(rows) == 0 {
			return false
		}
		cur := s.SelectedRow(nodeID)
		next := cur + delta
		if next < 0 {
			next = 0
		}
		if next >= len(rows) {
			next = len(rows) - 1
		}
		s.SetSelectedRow(nodeID, next)
		return true
	}
	return false
}

// MARK: - Host Event Handlers

func (e *Engine) handleCommit(commit fyrebridge.RenderCommit) {
	s := e.Session(commit.TabID)
	if s == nil {
		return
	}

	hasReplaceRoot := false
	for _, op := range commit.Ops {
		if _, ok := op.(fyrebridge.ReplaceRootOp); ok {
			hasReplaceRoot = true
			break
		}
	}

	res := s.Store.ApplyCommit(commit)
	switch res.Status {
	case CommitApplied:
		s.mu.Lock()
		if hasReplaceRoot {
			s.showingFrozen = false
			s.frozenRoot = nil
		}
		s.lastCommitSeq = commit.Revision
		s.mu.Unlock()

		for _, d := range commit.Diagnostics {
			if e.diagnostics != nil {
				e.diagnostics.Emit(d)
			}
		}

	case CommitIgnoredDuplicate:
		return

	case CommitRejected:
		if res.Diagnostic != nil && e.diagnostics != nil {
			e.diagnostics.Emit(*res.Diagnostic)
		}
		if res.RequestResync {
			s.Store.MarkAwaitingResync()
			_ = e.RequestResync(commit.TabID)
		}
	}
}

const maxFontFacePayloadBytes = 16 * 1024 * 1024

func (e *Engine) handleFontFace(ff fyrebridge.FontFacePayload) {
	var tabID fyrebridge.TabID
	var baseURL string
	if ff.NodeID != 0 {
		e.mu.RLock()
		for id, s := range e.tabs {
			if s != nil && s.Store.Node(ff.NodeID) != nil {
				tabID = id
				baseURL = s.CurrentURL()
				break
			}
		}
		e.mu.RUnlock()
	}
	if tabID == 0 {
		if s := e.ActiveSession(); s != nil {
			tabID = s.ID
			baseURL = s.CurrentURL()
		}
	}

	reject := func(code, reason string) {
		e.RecordDiagnostic(tabID, fyrebridge.Diagnostic{
			Severity: fyrebridge.DiagnosticError,
			Code:     code,
			Message:  fmt.Sprintf("@font-face %q rejected: %s", ff.Family, reason),
			NodeID:   ff.NodeID,
		})
		if ff.NodeID != 0 {
			detail, _ := json.Marshal(map[string]any{
				"family": ff.Family,
				"code":   code,
				"error":  reason,
			})
			_ = e.DispatchInput(tabID, fyrebridge.CustomEvent{
				NodeID: ff.NodeID,
				Name:   "error",
				Detail: string(detail),
			})
		}
	}

	if strings.TrimSpace(ff.Family) == "" {
		reject(fyrebridge.DiagFontFormat, "missing font family")
		return
	}
	if len(ff.FontBytes) > maxFontFacePayloadBytes {
		reject(fyrebridge.DiagFontFormat, "font payload exceeds 16 MiB safety cap")
		return
	}
	hasSrc := ff.SrcURL != nil && strings.TrimSpace(*ff.SrcURL) != ""
	if !hasSrc && len(ff.FontBytes) == 0 {
		reject(fyrebridge.DiagFontLoad, "font face has neither src_url nor inline font_bytes")
		return
	}
	if hasSrc {
		cleanURL, ok := SanitizeURL(*ff.SrcURL, baseURL, URLContextFont)
		if !ok {
			reject(fyrebridge.DiagFontLoad, "src_url rejected by font URL security policy")
			return
		}
		if !strings.HasPrefix(strings.ToLower(cleanURL), "data:") {
			if _, ok := FontExtensionFromURL(cleanURL); !ok {
				reject(fyrebridge.DiagFontFormat, "src_url extension not in font allowlist (ttf, otf, woff2, ttc)")
				return
			}
		}
	}

	cp := ff
	if len(ff.FontBytes) > 0 {
		cp.FontBytes = append([]byte(nil), ff.FontBytes...)
	}
	e.mu.Lock()
	if e.loadedFonts == nil {
		e.loadedFonts = make(map[string]fyrebridge.FontFacePayload)
	}
	if len(e.loadedFonts) >= 64 {
		// Evict one entry when full to keep memory bounded.
		for k := range e.loadedFonts {
			delete(e.loadedFonts, k)
			break
		}
	}
	e.loadedFonts[ff.Family] = cp
	e.mu.Unlock()

	if ff.NodeID != 0 {
		detail, _ := json.Marshal(map[string]any{
			"family": ff.Family,
			"weight": ff.Weight,
			"style":  ff.Style,
			"bytes":  len(ff.FontBytes),
		})
		_ = e.DispatchInput(tabID, fyrebridge.CustomEvent{
			NodeID: ff.NodeID,
			Name:   "load",
			Detail: string(detail),
		})
	}
}

func (e *Engine) handleConsole(ev fyrebridge.ConsoleEvent) {
	sev := fyrebridge.DiagnosticInfo
	switch ev.Level {
	case fyrebridge.ConsoleWarning:
		sev = fyrebridge.DiagnosticWarning
	case fyrebridge.ConsoleError:
		sev = fyrebridge.DiagnosticError
	}
	diag := fyrebridge.Diagnostic{
		Severity: sev,
		Code:     fyrebridge.DiagConsole,
		Message:  fmt.Sprintf("[%s] %s", ev.Level.String(), ev.Message),
	}
	var activeID fyrebridge.TabID
	if sess := e.ActiveSession(); sess != nil {
		activeID = sess.ID
	}
	e.RecordDiagnostic(activeID, diag)
}

func (e *Engine) handleNavigation(ev fyrebridge.NavigationEvent) {
	s := e.Session(ev.TabID)
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch ev.Kind {
	case fyrebridge.NavigationStarted:
		if ev.URL != "" {
			s.currentURL = ev.URL
		}
	case fyrebridge.NavigationSameDocumentReplace:
		if ev.URL != "" {
			s.currentURL = ev.URL
			if len(s.historyURLs) > 0 {
				idx := ev.EntryIndex
				if idx < 0 || idx >= len(s.historyURLs) {
					idx = len(s.historyURLs) - 1
				}
				s.historyURLs[idx] = ev.URL
			}
		}
		if ev.Title != "" {
			s.title = ev.Title
		}
		s.presentationHint = fyrebridge.PresentationReplace
		s.canGoBack = ev.CanGoBack
		s.canGoForward = ev.CanGoForward
	case fyrebridge.NavigationCommitted, fyrebridge.NavigationSameDocumentPush, fyrebridge.NavigationSameDocumentTraverse:
		s.currentURL = ev.URL
		if ev.Title != "" {
			s.title = ev.Title
		}
		s.presentationHint = ev.PresentationHint
		s.canGoBack = ev.CanGoBack
		s.canGoForward = ev.CanGoForward
		if ev.EntryIndex >= 0 {
			if ev.PresentationHint == fyrebridge.PresentationPopToRoot {
				s.historyDepth = 1
				s.historyURLs = []string{ev.URL}
			} else if ev.EntryIndex+1 > s.historyDepth {
				s.historyDepth = ev.EntryIndex + 1
				s.historyURLs = append(s.historyURLs, ev.URL)
			} else if ev.PresentationHint == fyrebridge.PresentationPush {
				s.historyDepth = ev.EntryIndex + 1
				if ev.EntryIndex < len(s.historyURLs) {
					s.historyURLs = append(s.historyURLs[:ev.EntryIndex], ev.URL)
				} else {
					s.historyURLs = append(s.historyURLs, ev.URL)
				}
			}
		}
		s.showingFrozen = false
		s.frozenRoot = nil
		s.lastNavError = ""
		s.lastNavStatusCode = 0
		s.lastNavFailedURL = ""
		s.lastNavIsOffline = false
		s.focusedNodeID = 0
		s.hoveredNodeID = 0
		s.selectedRows = make(map[fyrebridge.NodeID]int)
		s.textCursors = make(map[fyrebridge.NodeID]int)
	case fyrebridge.NavigationFailed:
		s.lastNavError = ev.Error
		s.lastNavStatusCode = ev.StatusCode
		s.lastNavFailedURL = ev.URL
		s.lastNavIsOffline = ev.IsOffline
	}
}

func (e *Engine) handleConnectionState(tabID fyrebridge.TabID, state fyrebridge.ConnectionState) {
	s := e.Session(tabID)
	if s == nil {
		return
	}
	s.mu.Lock()
	s.connectionState = state
	s.mu.Unlock()
}

func (e *Engine) handleDialogRequest(req fyrebridge.DialogRequest) {
	s := e.Session(req.TabID)
	if s == nil {
		return
	}
	cp := req
	s.mu.Lock()
	s.activeDialog = &cp
	s.dialogPromptValue = req.DefaultValue
	s.dialogSelectedBtn = 0
	s.mu.Unlock()
}

func (e *Engine) handleDialogResponse(resp fyrebridge.DialogResponse) {
	e.mu.RLock()
	tabs := make([]*TabSession, 0, len(e.tabs))
	for _, s := range e.tabs {
		tabs = append(tabs, s)
	}
	e.mu.RUnlock()

	for _, s := range tabs {
		s.mu.Lock()
		if s.activeDialog != nil && s.activeDialog.ID == resp.RequestID {
			s.activeDialog = nil
			s.dialogPromptValue = ""
			s.dialogSelectedBtn = 0
		}
		s.mu.Unlock()
	}
}

func attrOr(n *fyrebridge.SubtreeNode, key, fallback string) string {
	if n == nil {
		return fallback
	}
	if v, ok := n.Attr(key); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return fallback
}

func elementChildrenByTag(n *fyrebridge.SubtreeNode, tag string) []*fyrebridge.SubtreeNode {
	if n == nil {
		return nil
	}
	var out []*fyrebridge.SubtreeNode
	for _, ch := range n.Children {
		if ch != nil && ch.Kind == fyrebridge.NodeKindElement && ch.Tag == tag {
			out = append(out, ch)
		}
	}
	return out
}

func tableDataRows(n *fyrebridge.SubtreeNode) []*fyrebridge.SubtreeNode {
	if n == nil {
		return nil
	}
	var out []*fyrebridge.SubtreeNode
	for _, ch := range n.Children {
		if ch == nil || ch.Kind != fyrebridge.NodeKindElement {
			continue
		}
		if ch.Tag == "Row" {
			if h, ok := ch.Attr("header"); ok && isTruthyAttr(h) {
				continue
			}
			out = append(out, ch)
		}
	}
	return out
}

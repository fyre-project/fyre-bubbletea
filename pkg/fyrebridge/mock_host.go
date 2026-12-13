package fyrebridge

import (
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync"
)

// Common sentinel errors returned by Host operations.
var (
	ErrTabNotFound     = errors.New("fyrebridge: tab not found")
	ErrCannotGoBack    = errors.New("fyrebridge: cannot go back in tab history")
	ErrCannotGoForward = errors.New("fyrebridge: cannot go forward in tab history")
	ErrEmptyHistory    = errors.New("fyrebridge: tab has no navigation history")
	ErrDialogNotFound  = errors.New("fyrebridge: dialog request not found")
)

// HostNavigationError is returned when navigation fails due to offline status,
// HTTP errors (e.g., 404, 503), or invalid VML markup.
type HostNavigationError struct {
	URL        string
	StatusCode int
	IsOffline  bool
	Message    string
	Cause      error
}

// Error implements the error interface.
func (e *HostNavigationError) Error() string {
	if e.IsOffline {
		return fmt.Sprintf("navigation failed (offline) for %s: %s", e.URL, e.Message)
	}
	if e.StatusCode > 0 {
		return fmt.Sprintf("navigation failed (HTTP %d) for %s: %s", e.StatusCode, e.URL, e.Message)
	}
	return fmt.Sprintf("navigation failed for %s: %s", e.URL, e.Message)
}

// Unwrap returns the underlying cause error, if any.
func (e *HostNavigationError) Unwrap() error { return e.Cause }

// Host defines the engine host abstraction consumed by native Bubble Tea Fyre runtimes.
type Host interface {
	CreateTab(initialURL string) (TabID, error)
	CloseTab(tabID TabID) error

	Navigate(tabID TabID, rawURL string) error
	GoBack(tabID TabID) error
	GoForward(tabID TabID) error
	Reload(tabID TabID) error
	PopToRoot(tabID TabID) error

	DispatchInput(tabID TabID, event InputEvent) error
	EmitOps(tabID TabID, ops []RenderOp) (RenderCommit, error)
	NodeSnapshot(tabID TabID) *SubtreeNode

	RequestDialog(tabID TabID, req DialogRequest) uint64
	RespondDialog(resp DialogResponse) error

	SyncClientProfile(profile ClientProfile) error
	SetDialectCapabilities(caps *DialectCapabilities) error

	OnCommit(fn func(RenderCommit)) (unsubscribe func())
	OnNavigation(fn func(NavigationEvent)) (unsubscribe func())
	OnConnectionState(fn func(TabID, ConnectionState)) (unsubscribe func())
	OnDialogRequest(fn func(DialogRequest)) (unsubscribe func())
	OnInput(fn func(TabID, InputEvent)) (unsubscribe func())
	OnDialogResponse(fn func(DialogResponse)) (unsubscribe func())
}

// Compile-time interface verification.
var _ Host = (*LocalVMLMockHost)(nil)

type registeredStylesheet struct {
	contentType string
	body        string
}

type failingRouteSpec struct {
	statusCode int
	message    string
}

type historyEntry struct {
	url   string
	vml   string
	title string
}

type mockTabState struct {
	opMu             sync.Mutex
	nextRevision     uint64
	nextNodeID       NodeID
	root             *SubtreeNode
	detached         map[NodeID]*SubtreeNode
	focusedNodeID    NodeID
	history          []historyEntry
	historyIndex     int
	currentURL       string
	lastAcceptHeader string
	vssActive        bool
	compiledVSS      *VSSCompiledStylesheetSet
	connectionState  ConnectionState
}

func newMockTabState() *mockTabState {
	return &mockTabState{
		nextRevision: 1,
		nextNodeID:   1,
		detached:     make(map[NodeID]*SubtreeNode),
		historyIndex: -1,
		connectionState: ConnectionState{
			Kind: ConnectionDisconnected,
		},
	}
}

type listenerEntry[T any] struct {
	id uint64
	fn T
}

// LocalVMLMockHost is a thread-safe, pure-Go VML 2.0 + VSS 1.0 Core host
// supporting route dispatch, offline PWA caching, HTTP error simulation,
// live atomic DOM mutations with incremental VSS recomputation, per-tab
// history navigation, dialog bridging, and live client profile reactivity.
type LocalVMLMockHost struct {
	mu               sync.RWMutex
	nextTabID        TabID
	nextDialogID     uint64
	nextListenerID   uint64
	tabs             map[TabID]*mockTabState
	routes           map[string]func(ClientProfile) string
	failingRoutes    map[string]failingRouteSpec
	pwaCachedRoutes  map[string]string
	stylesheets      map[string]registeredStylesheet
	cachedSheets     map[string]registeredStylesheet
	failingSheets    map[string]failingRouteSpec
	simulatedOffline bool
	profile          ClientProfile
	capabilities     *DialectCapabilities
	supportsCache    *SupportsCache
	vssEngine        *LocalVSSEngine
	lifecycleStore   *LifecycleTemplateStore

	pendingDialogs  map[uint64]DialogRequest
	dialogResponses map[uint64]DialogResponse

	commitListeners    []listenerEntry[func(RenderCommit)]
	navListeners       []listenerEntry[func(NavigationEvent)]
	connListeners      []listenerEntry[func(TabID, ConnectionState)]
	dialogReqListeners []listenerEntry[func(DialogRequest)]
	inputListeners     []listenerEntry[func(TabID, InputEvent)]
	dialogResListeners []listenerEntry[func(DialogResponse)]
}

// NewLocalVMLMockHost constructs a ready-to-use LocalVMLMockHost with default
// Bubble Tea client profile and built-in VML §5 lifecycle template store.
func NewLocalVMLMockHost() *LocalVMLMockHost {
	return &LocalVMLMockHost{
		nextTabID:       1,
		nextDialogID:    1,
		nextListenerID:  1,
		tabs:            make(map[TabID]*mockTabState),
		routes:          make(map[string]func(ClientProfile) string),
		failingRoutes:   make(map[string]failingRouteSpec),
		pwaCachedRoutes: make(map[string]string),
		stylesheets:     make(map[string]registeredStylesheet),
		cachedSheets:    make(map[string]registeredStylesheet),
		failingSheets:   make(map[string]failingRouteSpec),
		profile:         DefaultClientProfile(),
		supportsCache:   NewSupportsCache(),
		vssEngine:       NewLocalVSSEngine(),
		lifecycleStore:  NewLifecycleTemplateStore(""),
		pendingDialogs:  make(map[uint64]DialogRequest),
		dialogResponses: make(map[uint64]DialogResponse),
	}
}

// LifecycleTemplates returns the host's VML §5 4-tier lifecycle template store.
func (h *LocalVMLMockHost) LifecycleTemplates() *LifecycleTemplateStore {
	return h.lifecycleStore
}

// SetLifecycleTemplateStore replaces the host's lifecycle template store.
func (h *LocalVMLMockHost) SetLifecycleTemplateStore(store *LifecycleTemplateStore) {
	if store == nil {
		return
	}
	h.mu.Lock()
	h.lifecycleStore = store
	h.mu.Unlock()
}

// MARK: - Route, Stylesheet & Offline Simulation Configuration

// RegisterRoute registers a dynamic VML route handler invoked with the active ClientProfile.
func (h *LocalVMLMockHost) RegisterRoute(path string, handler func(ClientProfile) string) {
	if handler == nil {
		return
	}
	h.mu.Lock()
	h.routes[path] = handler
	delete(h.failingRoutes, path)
	h.mu.Unlock()
}

// RegisterStaticRoute registers static VML markup for path.
func (h *LocalVMLMockHost) RegisterStaticRoute(path, vml string) {
	h.RegisterRoute(path, func(ClientProfile) string { return vml })
}

// RegisterFailingRoute configures path to deterministically fail with statusCode (e.g., 503, 404).
func (h *LocalVMLMockHost) RegisterFailingRoute(path string, statusCode int, message string) {
	if message == "" {
		message = fmt.Sprintf("HTTP %d", statusCode)
	}
	h.mu.Lock()
	delete(h.routes, path)
	h.failingRoutes[path] = failingRouteSpec{statusCode: statusCode, message: message}
	h.mu.Unlock()
}

// RegisterStylesheet registers an external VSS stylesheet served for path.
func (h *LocalVMLMockHost) RegisterStylesheet(path, contentType, body string) {
	if strings.TrimSpace(contentType) == "" {
		contentType = VSSMediaType
	}
	h.mu.Lock()
	h.stylesheets[path] = registeredStylesheet{contentType: contentType, body: body}
	delete(h.failingSheets, path)
	h.mu.Unlock()
}

// RegisterCachedStylesheet registers an offline-available VSS stylesheet for path.
func (h *LocalVMLMockHost) RegisterCachedStylesheet(path, contentType, body string) {
	if strings.TrimSpace(contentType) == "" {
		contentType = VSSMediaType
	}
	h.mu.Lock()
	h.cachedSheets[path] = registeredStylesheet{contentType: contentType, body: body}
	h.mu.Unlock()
}

// RegisterFailingStylesheet configures an external stylesheet path to fail deterministically.
func (h *LocalVMLMockHost) RegisterFailingStylesheet(path string, statusCode int, message string) {
	h.mu.Lock()
	delete(h.stylesheets, path)
	h.failingSheets[path] = failingRouteSpec{statusCode: statusCode, message: message}
	h.mu.Unlock()
}

// SetSimulatedOffline toggles simulated network offline mode.
func (h *LocalVMLMockHost) SetSimulatedOffline(offline bool) {
	h.mu.Lock()
	h.simulatedOffline = offline
	h.mu.Unlock()
}

// IsSimulatedOffline reports whether the host is currently simulating offline mode.
func (h *LocalVMLMockHost) IsSimulatedOffline() bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.simulatedOffline
}

// MarkCachedRoute explicitly populates the offline PWA route cache for path.
//
// If vml is provided, that VML string is cached directly. Otherwise, the
// currently registered route handler for path is evaluated once using the active
// ClientProfile and cached.
func (h *LocalVMLMockHost) MarkCachedRoute(path string, vml ...string) {
	if len(vml) > 0 {
		h.mu.Lock()
		for _, k := range candidateLookupKeys(path) {
			h.pwaCachedRoutes[k] = vml[0]
		}
		h.mu.Unlock()
		return
	}

	h.mu.RLock()
	profile := h.profile
	var handler func(ClientProfile) string
	for _, k := range candidateLookupKeys(path) {
		if fn, ok := h.routes[k]; ok {
			handler = fn
			break
		}
	}
	h.mu.RUnlock()

	if handler == nil {
		return
	}
	body := handler(profile)
	h.mu.Lock()
	for _, k := range candidateLookupKeys(path) {
		h.pwaCachedRoutes[k] = body
	}
	h.mu.Unlock()
}

// ClearPWACache clears all cached offline routes and cached offline stylesheets.
func (h *LocalVMLMockHost) ClearPWACache() {
	h.mu.Lock()
	h.pwaCachedRoutes = make(map[string]string)
	h.cachedSheets = make(map[string]registeredStylesheet)
	h.mu.Unlock()
}

// MARK: - Tab Management

// CreateTab creates a new tab and optionally navigates it to initialURL.
func (h *LocalVMLMockHost) CreateTab(initialURL string) (TabID, error) {
	h.mu.Lock()
	id := h.nextTabID
	h.nextTabID++
	h.tabs[id] = newMockTabState()
	h.mu.Unlock()

	if strings.TrimSpace(initialURL) != "" {
		if err := h.Navigate(id, initialURL); err != nil {
			return id, err
		}
	}
	return id, nil
}

// CloseTab closes and removes tabID.
func (h *LocalVMLMockHost) CloseTab(tabID TabID) error {
	h.mu.Lock()
	if _, ok := h.tabs[tabID]; !ok {
		h.mu.Unlock()
		return ErrTabNotFound
	}
	delete(h.tabs, tabID)
	h.mu.Unlock()
	return nil
}

// MARK: - Navigation & History

// Navigate navigates tabID to rawURL, pushing a new history entry on success.
func (h *LocalVMLMockHost) Navigate(tabID TabID, rawURL string) error {
	tab, err := h.lookupTab(tabID)
	if err != nil {
		return err
	}

	h.emitNavigation(NavigationEvent{
		TabID: tabID,
		Kind:  NavigationStarted,
		URL:   rawURL,
	})
	h.setConnectionState(tabID, tab, ConnectionState{
		Kind: ConnectionConnecting,
		URL:  rawURL,
	})

	vml, navErr := h.fetchRoute(tabID, tab, rawURL)
	if navErr != nil {
		h.handleNavigationFailure(tabID, tab, navErr)
		return navErr
	}

	return h.commitDocument(tabID, tab, rawURL, vml, historyPush, PresentationPush)
}

// LoadVML directly loads raw VML markup into tabID (pushing to history) without
// going through route lookup.
func (h *LocalVMLMockHost) LoadVML(tabID TabID, rawURL, vml string) error {
	tab, err := h.lookupTab(tabID)
	if err != nil {
		return err
	}
	if rawURL == "" {
		rawURL = "about:blank"
	}
	h.emitNavigation(NavigationEvent{
		TabID: tabID,
		Kind:  NavigationStarted,
		URL:   rawURL,
	})
	return h.commitDocument(tabID, tab, rawURL, vml, historyPush, PresentationPush)
}

// GoBack navigates tabID backward one entry in its history stack.
func (h *LocalVMLMockHost) GoBack(tabID TabID) error {
	tab, err := h.lookupTab(tabID)
	if err != nil {
		return err
	}
	tab.opMu.Lock()
	h.mu.RLock()
	if tab.historyIndex <= 0 {
		h.mu.RUnlock()
		tab.opMu.Unlock()
		return ErrCannotGoBack
	}
	targetIdx := tab.historyIndex - 1
	entry := tab.history[targetIdx]
	h.mu.RUnlock()
	tab.opMu.Unlock()

	h.emitNavigation(NavigationEvent{
		TabID: tabID,
		Kind:  NavigationStarted,
		URL:   entry.url,
	})
	return h.commitDocumentAtIndex(tabID, tab, targetIdx, entry.url, entry.vml, PresentationReplace)
}

// GoForward navigates tabID forward one entry in its history stack.
func (h *LocalVMLMockHost) GoForward(tabID TabID) error {
	tab, err := h.lookupTab(tabID)
	if err != nil {
		return err
	}
	tab.opMu.Lock()
	h.mu.RLock()
	if tab.historyIndex < 0 || tab.historyIndex+1 >= len(tab.history) {
		h.mu.RUnlock()
		tab.opMu.Unlock()
		return ErrCannotGoForward
	}
	targetIdx := tab.historyIndex + 1
	entry := tab.history[targetIdx]
	h.mu.RUnlock()
	tab.opMu.Unlock()

	h.emitNavigation(NavigationEvent{
		TabID: tabID,
		Kind:  NavigationStarted,
		URL:   entry.url,
	})
	return h.commitDocumentAtIndex(tabID, tab, targetIdx, entry.url, entry.vml, PresentationReplace)
}

// Reload reloads the active history entry of tabID in place.
func (h *LocalVMLMockHost) Reload(tabID TabID) error {
	tab, err := h.lookupTab(tabID)
	if err != nil {
		return err
	}
	h.mu.RLock()
	if tab.historyIndex < 0 || tab.historyIndex >= len(tab.history) {
		h.mu.RUnlock()
		return ErrEmptyHistory
	}
	entry := tab.history[tab.historyIndex]
	h.mu.RUnlock()

	h.emitNavigation(NavigationEvent{
		TabID: tabID,
		Kind:  NavigationStarted,
		URL:   entry.url,
	})
	h.setConnectionState(tabID, tab, ConnectionState{
		Kind: ConnectionConnecting,
		URL:  entry.url,
	})

	vml, navErr := h.fetchRoute(tabID, tab, entry.url)
	if navErr != nil {
		// If the entry came from direct LoadVML (unregistered route while online),
		// re-render the stored VML snapshot on reload.
		if navErr.StatusCode == 404 && !navErr.IsOffline && entry.vml != "" && !h.hasExplicitFailingRoute(entry.url) {
			vml = entry.vml
		} else {
			h.handleNavigationFailure(tabID, tab, navErr)
			return navErr
		}
	}
	return h.commitDocument(tabID, tab, entry.url, vml, historyReload, PresentationReplace)
}

// PopToRoot pops tabID's navigation history back to entry 0, discarding all
// forward entries above root, and re-commits the root document.
func (h *LocalVMLMockHost) PopToRoot(tabID TabID) error {
	tab, err := h.lookupTab(tabID)
	if err != nil {
		return err
	}
	h.mu.RLock()
	if len(tab.history) == 0 {
		h.mu.RUnlock()
		return ErrEmptyHistory
	}
	rootEntry := tab.history[0]
	h.mu.RUnlock()

	h.emitNavigation(NavigationEvent{
		TabID:            tabID,
		Kind:             NavigationStarted,
		URL:              rootEntry.url,
		PresentationHint: PresentationPopToRoot,
	})
	return h.commitDocument(tabID, tab, rootEntry.url, rootEntry.vml, historyPopToRoot, PresentationPopToRoot)
}

type historyCommitMode uint8

const (
	historyPush historyCommitMode = iota
	historyReload
	historyPopToRoot
)

func (h *LocalVMLMockHost) fetchRoute(tabID TabID, tab *mockTabState, rawURL string) (string, *HostNavigationError) {
	h.mu.RLock()
	offline := h.simulatedOffline
	profile := h.profile
	keys := candidateLookupKeys(rawURL)

	var cachedVML string
	hasCached := false
	for _, k := range keys {
		if v, ok := h.pwaCachedRoutes[k]; ok {
			cachedVML = v
			hasCached = true
			break
		}
	}

	var failSpec failingRouteSpec
	hasFail := false
	for _, k := range keys {
		if f, ok := h.failingRoutes[k]; ok {
			failSpec = f
			hasFail = true
			break
		}
	}

	var handler func(ClientProfile) string
	for _, k := range keys {
		if fn, ok := h.routes[k]; ok {
			handler = fn
			break
		}
	}
	h.mu.RUnlock()

	acceptHeader := profile.AcceptHeader()
	h.mu.Lock()
	tab.lastAcceptHeader = acceptHeader
	h.mu.Unlock()

	if offline {
		if hasCached {
			return cachedVML, nil
		}
		return "", &HostNavigationError{
			URL:       rawURL,
			IsOffline: true,
			Message:   "network offline and route not found in PWA cache",
		}
	}

	if hasFail {
		return "", &HostNavigationError{
			URL:        rawURL,
			StatusCode: failSpec.statusCode,
			Message:    failSpec.message,
		}
	}

	if handler == nil {
		return "", &HostNavigationError{
			URL:        rawURL,
			StatusCode: 404,
			Message:    fmt.Sprintf("no VML route registered for %s", rawURL),
		}
	}

	// Execute route handler completely outside any lock.
	vml := handler(profile)

	// Automatic PWA cache-on-fetch!
	h.mu.Lock()
	for _, k := range keys {
		h.pwaCachedRoutes[k] = vml
	}
	h.mu.Unlock()

	return vml, nil
}

func (h *LocalVMLMockHost) hasExplicitFailingRoute(rawURL string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, k := range candidateLookupKeys(rawURL) {
		if _, ok := h.failingRoutes[k]; ok {
			return true
		}
	}
	return false
}

func (h *LocalVMLMockHost) handleNavigationFailure(tabID TabID, tab *mockTabState, navErr *HostNavigationError) {
	h.emitNavigation(NavigationEvent{
		TabID:      tabID,
		Kind:       NavigationFailed,
		URL:        navErr.URL,
		StatusCode: navErr.StatusCode,
		Error:      navErr.Message,
		IsOffline:  navErr.IsOffline,
	})
	if navErr.IsOffline {
		h.setConnectionState(tabID, tab, ConnectionState{
			Kind:      ConnectionDisconnected,
			Reason:    navErr.Message,
			URL:       navErr.URL,
			IsOffline: true,
		})
	} else {
		h.setConnectionState(tabID, tab, ConnectionState{
			Kind:       ConnectionError,
			Reason:     navErr.Message,
			URL:        navErr.URL,
			StatusCode: navErr.StatusCode,
		})
	}
}

func (h *LocalVMLMockHost) commitDocument(
	tabID TabID,
	tab *mockTabState,
	rawURL string,
	vml string,
	mode historyCommitMode,
	hint PresentationHint,
) error {
	return h.commitDocumentInternal(tabID, tab, rawURL, vml, mode, -1, hint)
}

func (h *LocalVMLMockHost) commitDocumentAtIndex(
	tabID TabID,
	tab *mockTabState,
	targetIdx int,
	rawURL string,
	vml string,
	hint PresentationHint,
) error {
	return h.commitDocumentInternal(tabID, tab, rawURL, vml, historyReload, targetIdx, hint)
}

func (h *LocalVMLMockHost) commitDocumentInternal(
	tabID TabID,
	tab *mockTabState,
	rawURL string,
	vml string,
	mode historyCommitMode,
	traverseIdx int,
	hint PresentationHint,
) error {
	tab.opMu.Lock()

	h.mu.RLock()
	startID := tab.nextNodeID
	profile := h.profile
	caps := h.capabilities
	supportsCache := h.supportsCache
	lifecycleStore := h.lifecycleStore
	h.mu.RUnlock()

	doc, parseErr := ParseVMLWithStartID(vml, startID)
	if parseErr != nil {
		tab.opMu.Unlock()
		navErr := &HostNavigationError{
			URL:     rawURL,
			Message: parseErr.Error(),
			Cause:   parseErr,
		}
		h.handleNavigationFailure(tabID, tab, navErr)
		return navErr
	}

	if lifecycleStore != nil && len(doc.Head.Templates) > 0 {
		lifecycleStore.IngestHead(rawURL, doc.Head)
	}

	compiled, loadDiags, hasVSS := h.compileDocumentStyles(doc.Root, rawURL, caps)
	var allDiags []Diagnostic
	allDiags = append(allDiags, loadDiags...)
	if compiled != nil {
		allDiags = append(allDiags, compiled.Diagnostics...)
	}

	var diff InternedStyleDiff
	if hasVSS {
		res := h.vssEngine.Resolve(doc.Root, compiled, profile, caps, supportsCache)
		allDiags = append(allDiags, res.Diagnostics...)
		AttachResolvedStyles(doc.Root, res.ByNodeID)
		diff = BuildInternedStyleDiff(nil, res.ResolvedStyles)
	}

	h.mu.Lock()
	tab.root = doc.Root
	tab.detached = make(map[NodeID]*SubtreeNode)
	tab.focusedNodeID = 0
	tab.nextNodeID = doc.NextNodeID
	tab.currentURL = rawURL
	tab.vssActive = hasVSS
	tab.compiledVSS = compiled

	entry := historyEntry{url: rawURL, vml: vml, title: doc.Head.Title}
	switch {
	case traverseIdx >= 0 && traverseIdx < len(tab.history):
		tab.historyIndex = traverseIdx
	case mode == historyPush:
		if tab.historyIndex+1 < len(tab.history) {
			tab.history = tab.history[:tab.historyIndex+1]
		}
		tab.history = append(tab.history, entry)
		tab.historyIndex = len(tab.history) - 1
	case mode == historyReload:
		if tab.historyIndex >= 0 && tab.historyIndex < len(tab.history) {
			tab.history[tab.historyIndex] = entry
		} else {
			tab.history = append(tab.history, entry)
			tab.historyIndex = len(tab.history) - 1
		}
	case mode == historyPopToRoot:
		tab.history = []historyEntry{entry}
		tab.historyIndex = 0
	}

	rev := tab.nextRevision
	tab.nextRevision++

	ops := make([]RenderOp, 0, 1+len(diff.Ops))
	ops = append(ops, ReplaceRootOp{Root: doc.Root.Clone()})
	ops = append(ops, diff.Ops...)

	commit := RenderCommit{
		TabID:       tabID,
		Revision:    rev,
		Ops:         ops,
		StyleTable:  diff.StyleTable,
		Diagnostics: allDiags,
	}
	navEvent := NavigationEvent{
		TabID:            tabID,
		Kind:             NavigationCommitted,
		URL:              rawURL,
		Title:            doc.Head.Title,
		PresentationHint: hint,
		EntryIndex:       tab.historyIndex,
		CanGoBack:        tab.historyIndex > 0,
		CanGoForward:     tab.historyIndex >= 0 && tab.historyIndex+1 < len(tab.history),
	}
	h.mu.Unlock()
	tab.opMu.Unlock()

	h.emitCommit(commit)
	h.emitNavigation(navEvent)
	h.setConnectionState(tabID, tab, ConnectionState{
		Kind: ConnectionConnected,
		URL:  rawURL,
	})
	return nil
}

// MARK: - Live Mutations & Atomic EmitOps

// EmitOps atomically applies ops to tabID's live DOM tree, incrementally
// recomputes VSS styles when classes/attributes/structure/focus change, and
// dispatches a single atomic RenderCommit to all registered commit listeners.
func (h *LocalVMLMockHost) EmitOps(tabID TabID, ops []RenderOp) (RenderCommit, error) {
	tab, err := h.lookupTab(tabID)
	if err != nil {
		return RenderCommit{}, err
	}

	tab.opMu.Lock()

	h.mu.Lock()
	if _, stillOpen := h.tabs[tabID]; !stillOpen {
		h.mu.Unlock()
		tab.opMu.Unlock()
		return RenderCommit{}, ErrTabNotFound
	}

	prevStyles := collectResolvedStyleMap(tab.root)
	needsStyleCheck := false
	needsRecompile := false

	for _, op := range ops {
		touchedSheet, mutated := h.applySingleOpLocked(tab, op)
		if mutated {
			needsStyleCheck = true
		}
		if touchedSheet {
			needsRecompile = true
		}
	}

	// Detect newly introduced inline style="..." attributes even if no stylesheet was active yet.
	if !tab.vssActive && (needsRecompile || opsIntroduceInlineStyle(ops)) {
		tab.vssActive = true
	}

	shouldRecompute := needsStyleCheck && (tab.vssActive || needsRecompile)
	rootSnap := tab.root.Clone()
	compiled := tab.compiledVSS
	docURL := tab.currentURL
	profile := h.profile
	caps := h.capabilities
	supportsCache := h.supportsCache
	h.mu.Unlock()

	var diff InternedStyleDiff
	var diags []Diagnostic
	var newCompiled *VSSCompiledStylesheetSet
	var resolvedByID map[NodeID][]string

	if shouldRecompute && rootSnap != nil {
		if needsRecompile {
			var loadDiags []Diagnostic
			var active bool
			newCompiled, loadDiags, active = h.compileDocumentStyles(rootSnap, docURL, caps)
			diags = append(diags, loadDiags...)
			if newCompiled != nil {
				diags = append(diags, newCompiled.Diagnostics...)
			}
			compiled = newCompiled
			_ = active
		}
		res := h.vssEngine.Resolve(rootSnap, compiled, profile, caps, supportsCache)
		diags = append(diags, res.Diagnostics...)
		diff = BuildInternedStyleDiff(prevStyles, res.ResolvedStyles)
		resolvedByID = res.ByNodeID
	}

	h.mu.Lock()
	if newCompiled != nil {
		tab.compiledVSS = newCompiled
	}
	if resolvedByID != nil && tab.root != nil {
		AttachResolvedStyles(tab.root, resolvedByID)
	}
	rev := tab.nextRevision
	tab.nextRevision++

	finalOps := make([]RenderOp, 0, len(ops)+len(diff.Ops))
	finalOps = append(finalOps, ops...)
	finalOps = append(finalOps, diff.Ops...)

	commit := RenderCommit{
		TabID:       tabID,
		Revision:    rev,
		Ops:         finalOps,
		StyleTable:  diff.StyleTable,
		Diagnostics: diags,
	}
	h.mu.Unlock()
	tab.opMu.Unlock()

	h.emitCommit(commit)
	return commit, nil
}

func (h *LocalVMLMockHost) applySingleOpLocked(tab *mockTabState, op RenderOp) (touchedStylesheet bool, affectsStyles bool) {
	switch o := op.(type) {
	case ReplaceRootOp:
		if o.Root == nil {
			tab.root = nil
		} else {
			tab.root = o.Root.Clone()
			advanceTabNextID(tab, tab.root)
		}
		tab.detached = make(map[NodeID]*SubtreeNode)
		tab.focusedNodeID = 0
		return subtreeContainsStylesheet(tab.root), true

	case CreateNodeOp:
		if o.Node != nil {
			cloned := o.Node.Clone()
			if cloned.ID == 0 {
				cloned.ID = tab.nextNodeID
				tab.nextNodeID++
			} else {
				advanceTabNextID(tab, cloned)
			}
			tab.detached[cloned.ID] = cloned
		}
		return false, false

	case InsertChildOp:
		if tab.root == nil {
			return false, false
		}
		parent := tab.root.FindByID(o.ParentID)
		if parent == nil {
			return false, false
		}
		var child *SubtreeNode
		if o.Node != nil {
			child = o.Node.Clone()
			if child.ID == 0 {
				child.ID = tab.nextNodeID
				tab.nextNodeID++
			} else {
				advanceTabNextID(tab, child)
			}
			// Detach if an existing node shares this ID.
			if existing := tab.root.FindByID(child.ID); existing != nil {
				if isDescendantOrSelf(existing, parent.ID) {
					return false, false
				}
				detachNode(tab.root, child.ID)
			}
			delete(tab.detached, child.ID)
		} else if o.ChildID != 0 {
			if staged, ok := tab.detached[o.ChildID]; ok {
				child = staged
				delete(tab.detached, o.ChildID)
			} else if existing := tab.root.FindByID(o.ChildID); existing != nil {
				if isDescendantOrSelf(existing, parent.ID) {
					return false, false
				}
				child = detachNode(tab.root, o.ChildID)
			}
		}
		if child == nil {
			return false, false
		}

		insertPos := len(parent.Children)
		switch {
		case o.BeforeID != 0:
			for i, c := range parent.Children {
				if c != nil && c.ID == o.BeforeID {
					insertPos = i
					break
				}
			}
		case o.AfterID != 0:
			for i, c := range parent.Children {
				if c != nil && c.ID == o.AfterID {
					insertPos = i + 1
					break
				}
			}
		case o.Index != nil:
			idx := *o.Index
			if idx < 0 {
				idx = 0
			}
			if idx > len(parent.Children) {
				idx = len(parent.Children)
			}
			insertPos = idx
		}

		parent.Children = append(parent.Children, nil)
		copy(parent.Children[insertPos+1:], parent.Children[insertPos:])
		parent.Children[insertPos] = child
		return isStylesheetNode(parent) || subtreeContainsStylesheet(child), true

	case RemoveNodeOp:
		if tab.root == nil || o.NodeID == 0 {
			return false, false
		}
		delete(tab.detached, o.NodeID)
		if tab.root.ID == o.NodeID {
			touched := subtreeContainsStylesheet(tab.root)
			tab.root = nil
			tab.focusedNodeID = 0
			return touched, true
		}
		parent := findParentNode(tab.root, o.NodeID)
		removed := detachNode(tab.root, o.NodeID)
		if removed == nil {
			return false, false
		}
		if tab.focusedNodeID != 0 && removed.FindByID(tab.focusedNodeID) != nil {
			tab.focusedNodeID = 0
		}
		return isStylesheetNode(parent) || subtreeContainsStylesheet(removed), true

	case SetAttributeOp:
		n := findNodeOrDetached(tab, o.NodeID)
		if n == nil {
			return false, false
		}
		if n.Attributes == nil {
			n.Attributes = make(map[string]string)
		}
		n.Attributes[o.Name] = o.Value
		syncNodeDerivedState(n, o.Name, false)
		return isStylesheetNode(n), true

	case RemoveAttributeOp:
		n := findNodeOrDetached(tab, o.NodeID)
		if n == nil || n.Attributes == nil {
			return false, false
		}
		delete(n.Attributes, o.Name)
		syncNodeDerivedState(n, o.Name, true)
		return isStylesheetNode(n), true

	case SetTextOp:
		n := findNodeOrDetached(tab, o.NodeID)
		if n == nil {
			return false, false
		}
		n.Text = o.Text
		parent := findParentNode(tab.root, o.NodeID)
		return isStylesheetNode(parent), isStylesheetNode(parent)

	case SetControlStateOp:
		n := findNodeOrDetached(tab, o.NodeID)
		if n == nil {
			return false, false
		}
		cp := o.State.Clone()
		n.ControlState = &cp
		if cp.Kind == ControlStateBool {
			if cp.Bool {
				n.InteractionStates = n.InteractionStates.With(InteractionChecked)
			} else {
				n.InteractionStates = n.InteractionStates.Without(InteractionChecked)
			}
		}
		return false, true

	case SetFocusOp:
		if tab.root == nil {
			return false, false
		}
		if tab.focusedNodeID != 0 && tab.focusedNodeID != o.NodeID {
			if prev := tab.root.FindByID(tab.focusedNodeID); prev != nil {
				prev.InteractionStates = prev.InteractionStates.Without(InteractionFocus)
			}
		}
		if o.NodeID == 0 {
			changed := tab.focusedNodeID != 0
			tab.focusedNodeID = 0
			return false, changed
		}
		target := tab.root.FindByID(o.NodeID)
		if target == nil {
			changed := tab.focusedNodeID != 0
			tab.focusedNodeID = 0
			return false, changed
		}
		changed := tab.focusedNodeID != o.NodeID || !target.InteractionStates.Has(InteractionFocus)
		target.InteractionStates = target.InteractionStates.With(InteractionFocus)
		tab.focusedNodeID = o.NodeID
		return false, changed

	case SetInteractionStatesOp:
		n := findNodeOrDetached(tab, o.NodeID)
		if n == nil {
			return false, false
		}
		n.InteractionStates = o.States
		if o.States.Has(InteractionFocus) {
			tab.focusedNodeID = o.NodeID
		} else if tab.focusedNodeID == o.NodeID {
			tab.focusedNodeID = 0
		}
		return false, true

	case ClearStylesOp:
		n := findNodeOrDetached(tab, o.NodeID)
		if n != nil {
			n.ResolvedStyles = nil
		}
		return false, false

	default:
		return false, false
	}
}

func syncNodeDerivedState(n *SubtreeNode, attrName string, removed bool) {
	if attrName == "disabled" || attrName == "enabled" {
		disabled := false
		if v, ok := n.Attributes["disabled"]; ok && parseBoolAttr(v) {
			disabled = true
		}
		if v, ok := n.Attributes["enabled"]; ok && !parseBoolAttr(v) {
			disabled = true
		}
		if disabled {
			n.InteractionStates = n.InteractionStates.With(InteractionDisabled)
		} else {
			n.InteractionStates = n.InteractionStates.Without(InteractionDisabled)
		}
	}
	if attrName == "checked" || attrName == "selected" || attrName == "isOn" {
		checked := false
		if !removed {
			if v, ok := n.Attributes[attrName]; ok {
				checked = parseBoolAttr(v)
			}
		} else {
			if v, ok := n.Attributes["checked"]; ok {
				checked = parseBoolAttr(v)
			} else if v, ok := n.Attributes["selected"]; ok {
				checked = parseBoolAttr(v)
			} else if v, ok := n.Attributes["isOn"]; ok {
				checked = parseBoolAttr(v)
			}
		}
		if n.ControlState != nil && n.ControlState.Kind == ControlStateBool {
			n.ControlState.Bool = checked
		}
		if checked {
			n.InteractionStates = n.InteractionStates.With(InteractionChecked)
		} else {
			n.InteractionStates = n.InteractionStates.Without(InteractionChecked)
		}
	}
}

// MARK: - Input, Dialog & Profile Reactivity

// DispatchInput handles a UI interaction event, reflecting focus, hover, and
// control edits into the live DOM and notifying all registered OnInput listeners.
func (h *LocalVMLMockHost) DispatchInput(tabID TabID, event InputEvent) error {
	if _, err := h.lookupTab(tabID); err != nil {
		return err
	}

	switch ev := event.(type) {
	case EditControlEvent:
		if _, err := h.EmitOps(tabID, []RenderOp{SetControlStateOp{NodeID: ev.NodeID, State: ev.State}}); err != nil {
			return err
		}
	case FocusChangedEvent:
		if _, err := h.EmitOps(tabID, []RenderOp{SetFocusOp{NodeID: ev.NodeID}}); err != nil {
			return err
		}
	case HoverEvent:
		tab, err := h.lookupTab(tabID)
		if err != nil {
			return err
		}
		h.mu.RLock()
		var next InteractionStates
		var found bool
		if tab.root != nil {
			if n := tab.root.FindByID(ev.NodeID); n != nil {
				found = true
				if ev.Hovering {
					next = n.InteractionStates.With(InteractionHover)
				} else {
					next = n.InteractionStates.Without(InteractionHover)
				}
			}
		}
		h.mu.RUnlock()
		if found {
			if _, err := h.EmitOps(tabID, []RenderOp{SetInteractionStatesOp{NodeID: ev.NodeID, States: next}}); err != nil {
				return err
			}
		}
	}

	h.mu.RLock()
	listeners := append([]listenerEntry[func(TabID, InputEvent)](nil), h.inputListeners...)
	h.mu.RUnlock()

	for _, l := range listeners {
		l.fn(tabID, event)
	}
	return nil
}

// RequestDialog issues a modal dialog request for tabID and notifies all
// OnDialogRequest listeners. Returns the assigned request ID.
func (h *LocalVMLMockHost) RequestDialog(tabID TabID, req DialogRequest) uint64 {
	h.mu.Lock()
	if req.ID == 0 {
		req.ID = h.nextDialogID
		h.nextDialogID++
	} else if req.ID >= h.nextDialogID {
		h.nextDialogID = req.ID + 1
	}
	req.TabID = tabID
	h.pendingDialogs[req.ID] = req
	listeners := append([]listenerEntry[func(DialogRequest)](nil), h.dialogReqListeners...)
	h.mu.Unlock()

	for _, l := range listeners {
		l.fn(req)
	}
	return req.ID
}

// RespondDialog resolves a pending DialogRequest and notifies all
// OnDialogResponse listeners.
func (h *LocalVMLMockHost) RespondDialog(resp DialogResponse) error {
	h.mu.Lock()
	if _, ok := h.pendingDialogs[resp.RequestID]; !ok {
		h.mu.Unlock()
		return ErrDialogNotFound
	}
	delete(h.pendingDialogs, resp.RequestID)
	h.dialogResponses[resp.RequestID] = resp
	listeners := append([]listenerEntry[func(DialogResponse)](nil), h.dialogResListeners...)
	h.mu.Unlock()

	for _, l := range listeners {
		l.fn(resp)
	}
	return nil
}

// DialogResponseFor returns the recorded response for requestID, if any.
func (h *LocalVMLMockHost) DialogResponseFor(requestID uint64) (DialogResponse, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	r, ok := h.dialogResponses[requestID]
	return r, ok
}

// SyncClientProfile updates the active terminal ClientProfile and re-evaluates
// `@media` VSS rules across all open tabs, emitting minimal interned RenderCommits
// for tabs whose resolved styles changed.
func (h *LocalVMLMockHost) SyncClientProfile(profile ClientProfile) error {
	if strings.TrimSpace(profile.Dialect) == "" {
		profile.Dialect = Dialect
	}
	h.mu.Lock()
	changed := h.profile != profile
	h.profile = profile
	if !changed {
		h.mu.Unlock()
		return nil
	}
	tabIDs := h.activeVSSTabIDsLocked(false)
	h.mu.Unlock()

	for _, tabID := range tabIDs {
		h.recomputeTabStyles(tabID, false)
	}
	return nil
}

// SetDialectCapabilities publishes the native renderer's dialect capabilities,
// invalidates the `@supports` memoization cache, and re-evaluates VSS rules across
// open tabs.
func (h *LocalVMLMockHost) SetDialectCapabilities(caps *DialectCapabilities) error {
	h.mu.Lock()
	oldDialect := Dialect
	if h.capabilities != nil && h.capabilities.Dialect != "" {
		oldDialect = strings.ToLower(h.capabilities.Dialect)
	}
	newDialect := Dialect
	if caps != nil && caps.Dialect != "" {
		newDialect = strings.ToLower(caps.Dialect)
	}
	dialectChanged := oldDialect != newDialect
	h.capabilities = caps
	h.supportsCache = NewSupportsCache()
	tabIDs := h.activeVSSTabIDsLocked(dialectChanged)
	h.mu.Unlock()

	for _, tabID := range tabIDs {
		h.recomputeTabStyles(tabID, dialectChanged)
	}
	return nil
}

func (h *LocalVMLMockHost) activeVSSTabIDsLocked(includeAll bool) []TabID {
	ids := make([]TabID, 0, len(h.tabs))
	for id, tab := range h.tabs {
		if includeAll || tab.vssActive {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func (h *LocalVMLMockHost) recomputeTabStyles(tabID TabID, forceRecompile bool) {
	tab, err := h.lookupTab(tabID)
	if err != nil {
		return
	}
	tab.opMu.Lock()

	h.mu.RLock()
	if tab.root == nil {
		h.mu.RUnlock()
		tab.opMu.Unlock()
		return
	}
	rootSnap := tab.root.Clone()
	prevStyles := collectResolvedStyleMap(tab.root)
	compiled := tab.compiledVSS
	docURL := tab.currentURL
	profile := h.profile
	caps := h.capabilities
	supportsCache := h.supportsCache
	h.mu.RUnlock()

	var diags []Diagnostic
	var newCompiled *VSSCompiledStylesheetSet
	if forceRecompile {
		var loadDiags []Diagnostic
		newCompiled, loadDiags, _ = h.compileDocumentStyles(rootSnap, docURL, caps)
		diags = append(diags, loadDiags...)
		if newCompiled != nil {
			diags = append(diags, newCompiled.Diagnostics...)
		}
		compiled = newCompiled
	}

	res := h.vssEngine.Resolve(rootSnap, compiled, profile, caps, supportsCache)
	diags = append(diags, res.Diagnostics...)
	diff := BuildInternedStyleDiff(prevStyles, res.ResolvedStyles)

	if len(diff.Ops) == 0 {
		h.mu.Lock()
		if newCompiled != nil {
			tab.compiledVSS = newCompiled
		}
		h.mu.Unlock()
		tab.opMu.Unlock()
		return
	}

	h.mu.Lock()
	if newCompiled != nil {
		tab.compiledVSS = newCompiled
	}
	if tab.root != nil {
		AttachResolvedStyles(tab.root, res.ByNodeID)
	}
	rev := tab.nextRevision
	tab.nextRevision++
	commit := RenderCommit{
		TabID:       tabID,
		Revision:    rev,
		Ops:         diff.Ops,
		StyleTable:  diff.StyleTable,
		Diagnostics: diags,
	}
	h.mu.Unlock()
	tab.opMu.Unlock()

	h.emitCommit(commit)
}

// MARK: - Snapshots & Inspection Helpers

// NodeSnapshot returns an independent deep copy of tabID's live DOM tree.
func (h *LocalVMLMockHost) NodeSnapshot(tabID TabID) *SubtreeNode {
	h.mu.RLock()
	defer h.mu.RUnlock()
	tab, ok := h.tabs[tabID]
	if !ok || tab.root == nil {
		return nil
	}
	return tab.root.Clone()
}

// CurrentURL returns the current URL loaded in tabID.
func (h *LocalVMLMockHost) CurrentURL(tabID TabID) string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	tab, ok := h.tabs[tabID]
	if !ok {
		return ""
	}
	return tab.currentURL
}

// CanGoBack reports whether tabID can navigate backward in history.
func (h *LocalVMLMockHost) CanGoBack(tabID TabID) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	tab, ok := h.tabs[tabID]
	return ok && tab.historyIndex > 0
}

// CanGoForward reports whether tabID can navigate forward in history.
func (h *LocalVMLMockHost) CanGoForward(tabID TabID) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	tab, ok := h.tabs[tabID]
	return ok && tab.historyIndex >= 0 && tab.historyIndex+1 < len(tab.history)
}

// HistoryLength returns the number of entries in tabID's history stack.
func (h *LocalVMLMockHost) HistoryLength(tabID TabID) int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	tab, ok := h.tabs[tabID]
	if !ok {
		return 0
	}
	return len(tab.history)
}

// LastAcceptHeader returns the exact RFC 9110 Accept header sent on tabID's last route fetch.
func (h *LocalVMLMockHost) LastAcceptHeader(tabID TabID) string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	tab, ok := h.tabs[tabID]
	if !ok {
		return ""
	}
	return tab.lastAcceptHeader
}

// ClientProfile returns the host's current ClientProfile.
func (h *LocalVMLMockHost) ClientProfile() ClientProfile {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.profile
}

// ConnectionStateFor returns tabID's current ConnectionState.
func (h *LocalVMLMockHost) ConnectionStateFor(tabID TabID) (ConnectionState, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	tab, ok := h.tabs[tabID]
	if !ok {
		return ConnectionState{}, false
	}
	return tab.connectionState, true
}

// MARK: - Event Subscriptions

// OnCommit registers a listener invoked whenever a RenderCommit is emitted.
func (h *LocalVMLMockHost) OnCommit(fn func(RenderCommit)) func() {
	h.mu.Lock()
	id := h.nextListenerID
	h.nextListenerID++
	h.commitListeners = append(h.commitListeners, listenerEntry[func(RenderCommit)]{id: id, fn: fn})
	h.mu.Unlock()
	return func() {
		h.mu.Lock()
		h.commitListeners = removeListener(h.commitListeners, id)
		h.mu.Unlock()
	}
}

// OnNavigation registers a listener invoked on navigation lifecycle transitions.
func (h *LocalVMLMockHost) OnNavigation(fn func(NavigationEvent)) func() {
	h.mu.Lock()
	id := h.nextListenerID
	h.nextListenerID++
	h.navListeners = append(h.navListeners, listenerEntry[func(NavigationEvent)]{id: id, fn: fn})
	h.mu.Unlock()
	return func() {
		h.mu.Lock()
		h.navListeners = removeListener(h.navListeners, id)
		h.mu.Unlock()
	}
}

// OnConnectionState registers a listener invoked on connection state changes.
func (h *LocalVMLMockHost) OnConnectionState(fn func(TabID, ConnectionState)) func() {
	h.mu.Lock()
	id := h.nextListenerID
	h.nextListenerID++
	h.connListeners = append(h.connListeners, listenerEntry[func(TabID, ConnectionState)]{id: id, fn: fn})
	h.mu.Unlock()
	return func() {
		h.mu.Lock()
		h.connListeners = removeListener(h.connListeners, id)
		h.mu.Unlock()
	}
}

// OnDialogRequest registers a listener invoked when a modal dialog is requested.
func (h *LocalVMLMockHost) OnDialogRequest(fn func(DialogRequest)) func() {
	h.mu.Lock()
	id := h.nextListenerID
	h.nextListenerID++
	h.dialogReqListeners = append(h.dialogReqListeners, listenerEntry[func(DialogRequest)]{id: id, fn: fn})
	h.mu.Unlock()
	return func() {
		h.mu.Lock()
		h.dialogReqListeners = removeListener(h.dialogReqListeners, id)
		h.mu.Unlock()
	}
}

// OnInput registers a listener invoked when UI input events are dispatched.
func (h *LocalVMLMockHost) OnInput(fn func(TabID, InputEvent)) func() {
	h.mu.Lock()
	id := h.nextListenerID
	h.nextListenerID++
	h.inputListeners = append(h.inputListeners, listenerEntry[func(TabID, InputEvent)]{id: id, fn: fn})
	h.mu.Unlock()
	return func() {
		h.mu.Lock()
		h.inputListeners = removeListener(h.inputListeners, id)
		h.mu.Unlock()
	}
}

// OnDialogResponse registers a listener invoked when a dialog response arrives.
func (h *LocalVMLMockHost) OnDialogResponse(fn func(DialogResponse)) func() {
	h.mu.Lock()
	id := h.nextListenerID
	h.nextListenerID++
	h.dialogResListeners = append(h.dialogResListeners, listenerEntry[func(DialogResponse)]{id: id, fn: fn})
	h.mu.Unlock()
	return func() {
		h.mu.Lock()
		h.dialogResListeners = removeListener(h.dialogResListeners, id)
		h.mu.Unlock()
	}
}

func removeListener[T any](list []listenerEntry[T], id uint64) []listenerEntry[T] {
	for i := range list {
		if list[i].id == id {
			return append(list[:i], list[i+1:]...)
		}
	}
	return list
}

func (h *LocalVMLMockHost) emitCommit(c RenderCommit) {
	h.mu.RLock()
	listeners := append([]listenerEntry[func(RenderCommit)](nil), h.commitListeners...)
	h.mu.RUnlock()
	for _, l := range listeners {
		l.fn(c)
	}
}

func (h *LocalVMLMockHost) emitNavigation(ev NavigationEvent) {
	h.mu.RLock()
	listeners := append([]listenerEntry[func(NavigationEvent)](nil), h.navListeners...)
	h.mu.RUnlock()
	for _, l := range listeners {
		l.fn(ev)
	}
}

func (h *LocalVMLMockHost) setConnectionState(tabID TabID, tab *mockTabState, state ConnectionState) {
	h.mu.Lock()
	tab.connectionState = state
	listeners := append([]listenerEntry[func(TabID, ConnectionState)](nil), h.connListeners...)
	h.mu.Unlock()
	for _, l := range listeners {
		l.fn(tabID, state)
	}
}

// MARK: - Stylesheet Loading & Compilation Helpers

func (h *LocalVMLMockHost) compileDocumentStyles(
	root *SubtreeNode,
	docURL string,
	caps *DialectCapabilities,
) (*VSSCompiledStylesheetSet, []Diagnostic, bool) {
	if root == nil {
		return nil, nil, false
	}
	activeDialect := Dialect
	if caps != nil && strings.TrimSpace(caps.Dialect) != "" {
		activeDialect = strings.ToLower(strings.TrimSpace(caps.Dialect))
	}

	var sources []VSSStylesheetSource
	var diags []Diagnostic
	hasAnyStyle := false

	// Iterative pre-order walk collecting `<link rel="stylesheet">`, `<style>`,
	// and noting whether any element carries inline `style="..."`.
	stack := []*SubtreeNode{root}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur == nil {
			continue
		}
		if cur.Kind == NodeKindElement {
			if cur.Tag == "template" {
				// Lifecycle template subtrees are inert until activated.
				continue
			}
			if cur.Attributes != nil && cur.Attributes["style"] != "" {
				hasAnyStyle = true
			}
			switch cur.Tag {
			case "style":
				hasAnyStyle = true
				sources = append(sources, VSSStylesheetSource{
					VSS:         cur.TextContent(),
					URL:         docURL,
					ContentType: strings.TrimSpace(cur.Attributes["type"]),
					Media:       strings.TrimSpace(cur.Attributes["media"]),
				})
			case "link":
				relTokens := strings.Fields(strings.ToLower(cur.Attributes["rel"]))
				isStylesheet, isAlternate := false, false
				for _, tok := range relTokens {
					if tok == "stylesheet" {
						isStylesheet = true
					}
					if tok == "alternate" {
						isAlternate = true
					}
				}
				href := strings.TrimSpace(cur.Attributes["href"])
				if isStylesheet && !isAlternate && href != "" {
					hasAnyStyle = true
					linkType := strings.TrimSpace(cur.Attributes["type"])
					if linkType != "" && !IsVSSContentTypeCompatible(linkType, activeDialect) {
						diags = append(diags, Diagnostic{
							Severity: DiagnosticInfo,
							Code:     "VSS_DIALECT_MISMATCH",
							Message:  fmt.Sprintf("skipped <link> stylesheet '%s' with foreign dialect type '%s' (active dialect: '%s')", href, linkType, activeDialect),
							NodeID:   cur.ID,
						})
						continue
					}
					resolved, safe := SanitizeVSSURL(href, docURL)
					if !safe {
						diags = append(diags, Diagnostic{
							Severity: DiagnosticWarning,
							Code:     "VSS_UNSAFE_STYLESHEET_URL",
							Message:  fmt.Sprintf("rejected unsafe <link> stylesheet URL '%s'", href),
							NodeID:   cur.ID,
						})
						continue
					}
					sheet, found, errMsg := h.lookupStylesheet(resolved)
					if errMsg != "" {
						diags = append(diags, Diagnostic{
							Severity: DiagnosticWarning,
							Code:     "VSS_STYLESHEET_FETCH_FAILED",
							Message:  fmt.Sprintf("failed to load stylesheet '%s': %s", resolved, errMsg),
							NodeID:   cur.ID,
						})
						continue
					}
					if !found {
						continue
					}
					effectiveType := sheet.contentType
					if effectiveType == "" {
						effectiveType = linkType
					}
					sources = append(sources, VSSStylesheetSource{
						VSS:         sheet.body,
						URL:         resolved,
						ContentType: effectiveType,
						Media:       strings.TrimSpace(cur.Attributes["media"]),
					})
				}
			}
		}
		for i := len(cur.Children) - 1; i >= 0; i-- {
			if cur.Children[i] != nil {
				stack = append(stack, cur.Children[i])
			}
		}
	}

	if len(sources) == 0 {
		return &VSSCompiledStylesheetSet{ActiveDialect: activeDialect}, diags, hasAnyStyle
	}

	loader := func(resolvedURL string) VSSImportResult {
		sheet, found, errMsg := h.lookupStylesheet(resolvedURL)
		if errMsg != "" {
			return VSSImportResult{Err: errors.New(errMsg)}
		}
		if !found {
			return VSSImportResult{Found: false}
		}
		return VSSImportResult{
			VSS:         sheet.body,
			ContentType: sheet.contentType,
			Found:       true,
		}
	}

	compiled := h.vssEngine.Compile(sources, activeDialect, loader)
	return compiled, diags, true
}

func (h *LocalVMLMockHost) lookupStylesheet(resolvedURL string) (registeredStylesheet, bool, string) {
	keys := candidateLookupKeys(resolvedURL)

	h.mu.RLock()
	offline := h.simulatedOffline
	for _, k := range keys {
		if offline {
			if s, ok := h.cachedSheets[k]; ok {
				h.mu.RUnlock()
				return s, true, ""
			}
		}
	}
	if offline {
		h.mu.RUnlock()
		return registeredStylesheet{}, false, "offline and stylesheet not in PWA cache"
	}
	for _, k := range keys {
		if f, ok := h.failingSheets[k]; ok {
			h.mu.RUnlock()
			return registeredStylesheet{}, false, f.message
		}
	}
	for _, k := range keys {
		if s, ok := h.stylesheets[k]; ok {
			h.mu.RUnlock()
			// Cache stylesheet automatically on fetch for offline visits.
			h.mu.Lock()
			for _, ck := range keys {
				h.cachedSheets[ck] = s
			}
			h.mu.Unlock()
			return s, true, ""
		}
	}
	h.mu.RUnlock()
	return registeredStylesheet{}, false, ""
}

// MARK: - Internal Tree & Lookup Helpers

func (h *LocalVMLMockHost) lookupTab(tabID TabID) (*mockTabState, error) {
	h.mu.RLock()
	tab, ok := h.tabs[tabID]
	h.mu.RUnlock()
	if !ok {
		return nil, ErrTabNotFound
	}
	return tab, nil
}

func candidateLookupKeys(raw string) []string {
	seen := make(map[string]bool, 4)
	var out []string
	add := func(k string) {
		if k != "" && !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	add(raw)
	if u, err := url.Parse(raw); err == nil {
		p := u.Path
		if p == "" && u.Host != "" {
			p = "/"
		}
		if p != "" {
			add(p)
			if len(p) > 1 && strings.HasSuffix(p, "/") {
				add(strings.TrimSuffix(p, "/"))
			}
		}
	}
	return out
}

func findNodeOrDetached(tab *mockTabState, id NodeID) *SubtreeNode {
	if id == 0 {
		return nil
	}
	if tab.root != nil {
		if n := tab.root.FindByID(id); n != nil {
			return n
		}
	}
	return tab.detached[id]
}

func findParentNode(root *SubtreeNode, targetID NodeID) *SubtreeNode {
	if root == nil || targetID == 0 || root.ID == targetID {
		return nil
	}
	stack := []*SubtreeNode{root}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, ch := range cur.Children {
			if ch == nil {
				continue
			}
			if ch.ID == targetID {
				return cur
			}
			stack = append(stack, ch)
		}
	}
	return nil
}

func detachNode(root *SubtreeNode, targetID NodeID) *SubtreeNode {
	parent := findParentNode(root, targetID)
	if parent == nil {
		return nil
	}
	for i, ch := range parent.Children {
		if ch != nil && ch.ID == targetID {
			parent.Children = append(parent.Children[:i], parent.Children[i+1:]...)
			return ch
		}
	}
	return nil
}

func isDescendantOrSelf(root *SubtreeNode, targetID NodeID) bool {
	if root == nil {
		return false
	}
	return root.FindByID(targetID) != nil
}

func advanceTabNextID(tab *mockTabState, node *SubtreeNode) {
	if node == nil {
		return
	}
	stack := []*SubtreeNode{node}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur.ID >= tab.nextNodeID {
			tab.nextNodeID = cur.ID + 1
		}
		for _, ch := range cur.Children {
			if ch != nil {
				stack = append(stack, ch)
			}
		}
	}
}

func isStylesheetNode(n *SubtreeNode) bool {
	return n != nil && n.Kind == NodeKindElement && (n.Tag == "style" || n.Tag == "link")
}

func subtreeContainsStylesheet(root *SubtreeNode) bool {
	if root == nil {
		return false
	}
	stack := []*SubtreeNode{root}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if isStylesheetNode(cur) {
			return true
		}
		for _, ch := range cur.Children {
			if ch != nil {
				stack = append(stack, ch)
			}
		}
	}
	return false
}

func opsIntroduceInlineStyle(ops []RenderOp) bool {
	for _, op := range ops {
		switch o := op.(type) {
		case SetAttributeOp:
			if o.Name == "style" && o.Value != "" {
				return true
			}
		case InsertChildOp:
			if subtreeHasInlineStyle(o.Node) {
				return true
			}
		case ReplaceRootOp:
			if subtreeHasInlineStyle(o.Root) {
				return true
			}
		}
	}
	return false
}

func subtreeHasInlineStyle(root *SubtreeNode) bool {
	if root == nil {
		return false
	}
	stack := []*SubtreeNode{root}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur.Kind == NodeKindElement && cur.Attributes != nil && cur.Attributes["style"] != "" {
			return true
		}
		for _, ch := range cur.Children {
			if ch != nil {
				stack = append(stack, ch)
			}
		}
	}
	return false
}

func collectResolvedStyleMap(root *SubtreeNode) map[NodeID][]string {
	out := make(map[NodeID][]string)
	if root == nil {
		return out
	}
	stack := []*SubtreeNode{root}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if len(cur.ResolvedStyles) > 0 {
			cp := make([]string, len(cur.ResolvedStyles))
			copy(cp, cur.ResolvedStyles)
			out[cur.ID] = cp
		}
		for _, ch := range cur.Children {
			if ch != nil {
				stack = append(stack, ch)
			}
		}
	}
	return out
}

package fyrebridge

import (
	"errors"
	"fmt"
	"net/url"
	"runtime"
	"runtime/cgo"
	"strings"
	"sync"
)

// Common sentinel errors returned by Host operations.
var (
	ErrTabNotFound          = errors.New("fyrebridge: tab not found")
	ErrCannotGoBack         = errors.New("fyrebridge: cannot go back in tab history")
	ErrCannotGoForward      = errors.New("fyrebridge: cannot go forward in tab history")
	ErrEmptyHistory         = errors.New("fyrebridge: tab has no navigation history")
	ErrDialogNotFound       = errors.New("fyrebridge: dialog request not found")
	ErrInvalidArgument      = errors.New("fyrebridge: invalid argument")
	ErrHostShutdown         = errors.New("fyrebridge: host is shut down")
	ErrCapabilityFailed     = errors.New("fyrebridge: capability invocation failed")
	ErrNativeFunctionFailed = errors.New("fyrebridge: native function invocation failed")
	ErrDevToolsFailed       = errors.New("fyrebridge: devtools operation failed")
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
	GoHistory(tabID TabID, delta int) error
	Reload(tabID TabID) error
	PopToRoot(tabID TabID) error
	RequestResync(tabID TabID) error

	DispatchInput(tabID TabID, event InputEvent) error
	EmitOps(tabID TabID, ops []RenderOp) (RenderCommit, error)
	NodeSnapshot(tabID TabID) *SubtreeNode

	RequestDialog(tabID TabID, req DialogRequest) uint64
	RespondDialog(resp DialogResponse) error

	SyncClientProfile(profile ClientProfile) error
	SetDialectCapabilities(caps *DialectCapabilities) error
	RegisterDialectManifest(manifest DialectManifest) error
	SetPreferences(prefs UserPreferences) error
	SetNetworkReachability(state ReachabilityState) error
	SetViewport(tabID TabID, metrics ViewportMetrics) error
	SetCSSEnv(tabID TabID, env CSSEnv) error
	SetVisibility(tabID TabID, visible bool) error
	NotifyMemoryPressure(level MemoryPressureLevel) error
	FlushStorage() error

	RegisterCapabilityID(id string) error
	UnregisterCapabilityID(id string) error
	SetCapabilityHook(fn func(capID, method, payloadJSON string) string)
	InvokeCapability(capID, method, payloadJSON string) (string, error)
	SetNativeFunctionHook(fn func(tabID TabID, nodeID NodeID, fnName, argJSON string) string)
	InvokeNativeFunction(tabID TabID, nodeID NodeID, fnName, argJSON string) (string, error)

	StartDevTools(opts DevToolsOptions) (DevToolsInfo, error)
	StopDevTools()

	OnCommit(fn func(RenderCommit)) (unsubscribe func())
	OnNavigation(fn func(NavigationEvent)) (unsubscribe func())
	OnConnectionState(fn func(TabID, ConnectionState)) (unsubscribe func())
	OnDialogRequest(fn func(DialogRequest)) (unsubscribe func())
	OnInput(fn func(TabID, InputEvent)) (unsubscribe func())
	OnDialogResponse(fn func(DialogResponse)) (unsubscribe func())
	OnConsole(fn func(ConsoleEvent)) (unsubscribe func())
	OnFontFace(fn func(FontFacePayload)) (unsubscribe func())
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

type mockTabMeta struct {
	detached        map[NodeID]*SubtreeNode
	connectionState ConnectionState
	rootURL         string
	rootVML         string
	sameDocURL      string
}

type listenerEntry[T any] struct {
	id uint64
	fn T
}

type queuedHostEventKind uint8

const (
	queuedEventCommit queuedHostEventKind = iota + 1
	queuedEventNavigation
	queuedEventNavFailure
	queuedEventDialogRequest
	queuedEventInput
	queuedEventDialogResponse
	queuedEventConsole
	queuedEventFontFace
)

type queuedHostEvent struct {
	kind       queuedHostEventKind
	tabID      TabID
	commit     RenderCommit
	nav        NavigationEvent
	navFailure wireNavigationFailure
	dialogReq  DialogRequest
	inputEv    InputEvent
	dialogResp DialogResponse
	consoleEv  ConsoleEvent
	hasConsole bool
	fontFace   FontFacePayload
	diag       Diagnostic
	hasDiag    bool
}

// mockHostCore owns the underlying Zig `crane_mock_host_t` and mutable Go metadata.
// Splitting it from LocalVMLMockHost prevents cgo.Handle closures from pinning the
// outer wrapper so runtime.SetFinalizer can release native resources automatically.
type mockHostCore struct {
	hostMu    sync.Mutex
	closed    bool
	inFlight  sync.WaitGroup
	zigCallMu sync.Mutex

	cHost       craneHostPtr
	eventHandle cgo.Handle
	closeOnce   sync.Once

	mu                  sync.RWMutex
	nextDialogID        uint64
	nextListenerID      uint64
	tabs                map[TabID]*mockTabMeta
	routes              map[string]func(ClientProfile) string
	staticRoutes        map[string]string
	failingRoutes       map[string]failingRouteSpec
	pwaCachedRoutes     map[string]string
	pwaCacheInvalidated bool
	onlineStylesheets   map[string]registeredStylesheet
	cachedStylesheets   map[string]registeredStylesheet
	failingStylesheets  map[string]failingRouteSpec
	simulatedOffline    bool
	profile             ClientProfile
	capabilities        *DialectCapabilities
	supportsCache       *SupportsCache
	lifecycleStore      *LifecycleTemplateStore
	pendingDialogs      map[uint64]DialogRequest
	dialogResponses     map[uint64]DialogResponse
	pendingEvents       []queuedHostEvent
	lastDynamicRoute    string
	lastDynamicKeys     []string
	hasLastDynamicVML   bool

	commitListeners    []listenerEntry[func(RenderCommit)]
	navListeners       []listenerEntry[func(NavigationEvent)]
	connListeners      []listenerEntry[func(TabID, ConnectionState)]
	dialogReqListeners []listenerEntry[func(DialogRequest)]
	inputListeners     []listenerEntry[func(TabID, InputEvent)]
	dialogResListeners []listenerEntry[func(DialogResponse)]
	consoleListeners   []listenerEntry[func(ConsoleEvent)]
	fontFaceListeners  []listenerEntry[func(FontFacePayload)]
}

// LocalVMLMockHost is a thread-safe VML 2.0 + VSS 1.0 Core host backed by the
// shared Zig `crane-mock` engine (`libcrane_mock.a`) via cgo.
type LocalVMLMockHost struct {
	core *mockHostCore
}

// NewLocalVMLMockHost constructs a ready-to-use LocalVMLMockHost backed by the
// shared Zig `crane-mock` engine with default Bubble Tea client profile and
// built-in VML §5 lifecycle template store.
func NewLocalVMLMockHost() *LocalVMLMockHost {
	core := &mockHostCore{
		nextDialogID:       1,
		nextListenerID:     1,
		tabs:               make(map[TabID]*mockTabMeta),
		routes:             make(map[string]func(ClientProfile) string),
		staticRoutes:       make(map[string]string),
		failingRoutes:      make(map[string]failingRouteSpec),
		pwaCachedRoutes:    make(map[string]string),
		onlineStylesheets:  make(map[string]registeredStylesheet),
		cachedStylesheets:  make(map[string]registeredStylesheet),
		failingStylesheets: make(map[string]failingRouteSpec),
		profile:            DefaultClientProfile(),
		supportsCache:      NewSupportsCache(),
		lifecycleStore:     NewLifecycleTemplateStore(""),
		pendingDialogs:     make(map[uint64]DialogRequest),
		dialogResponses:    make(map[uint64]DialogResponse),
	}

	cHost, evHandle := craneHostCreate(0, Dialect, core.onCraneEvent)
	core.cHost = cHost
	core.eventHandle = evHandle
	if cHost != nil {
		craneHostStart(cHost)
		craneHostSetClientProfile(cHost, clientProfileToWire(core.profile))
		craneHostSetInputHook(cHost, core.onCraneInput)
		craneHostSetDialogHook(cHost, core.onCraneDialog)
	}

	h := &LocalVMLMockHost{core: core}
	runtime.SetFinalizer(h, (*LocalVMLMockHost).Close)
	return h
}

// Close shuts down and releases the underlying Zig `crane-mock` host and all
// registered cgo callback handles. Close is safe to call multiple times and
// never holds hostMu across Zig Shutdown/Destroy calls.
func (h *LocalVMLMockHost) Close() {
	if h == nil || h.core == nil {
		return
	}
	runtime.SetFinalizer(h, nil)
	h.core.closeOnce.Do(func() {
		h.core.hostMu.Lock()
		h.core.closed = true
		ch, evHandle := h.core.cHost, h.core.eventHandle
		h.core.cHost, h.core.eventHandle = nil, 0
		h.core.hostMu.Unlock()

		// Drain any in-flight cgo calls without holding hostMu so callbacks can
		// never deadlock against Close().
		h.core.inFlight.Wait()

		if ch != nil {
			craneHostClearDelegate(ch)
			craneHostSetInputHook(ch, nil)
			craneHostSetDialogHook(ch, nil)
			craneHostSetCapabilityHook(ch, nil)
			craneHostSetNativeFunctionHook(ch, nil)
			craneHostSetDialectCapabilities(ch, wireDialectCapabilities{Dialect: Dialect}, nil)
			craneHostShutdown(ch)
			craneHostDestroy(ch)
		}
		if evHandle != 0 {
			deleteTrackedHandle(evHandle)
		}
	})
}

// LifecycleTemplates returns the host's VML §5 4-tier lifecycle template store.
func (h *LocalVMLMockHost) LifecycleTemplates() *LifecycleTemplateStore {
	defer runtime.KeepAlive(h)
	h.core.mu.RLock()
	defer h.core.mu.RUnlock()
	return h.core.lifecycleStore
}

// SetLifecycleTemplateStore replaces the host's lifecycle template store.
func (h *LocalVMLMockHost) SetLifecycleTemplateStore(store *LifecycleTemplateStore) {
	defer runtime.KeepAlive(h)
	if store == nil {
		return
	}
	h.core.mu.Lock()
	h.core.lifecycleStore = store
	h.core.mu.Unlock()
}

// MARK: - Route, Stylesheet & Offline Simulation Configuration

// RegisterRoute registers a dynamic VML route handler invoked with the active ClientProfile.
func (h *LocalVMLMockHost) RegisterRoute(path string, handler func(ClientProfile) string) {
	defer runtime.KeepAlive(h)
	if handler == nil {
		return
	}
	core := h.core
	core.mu.Lock()
	core.routes[path] = handler
	delete(core.staticRoutes, path)
	delete(core.failingRoutes, path)
	core.mu.Unlock()

	cb := func(rawURL, _ string, parsedProfileWire []byte) string {
		prof := core.decodeOrCurrentProfile(parsedProfileWire)
		vml := handler(prof)

		core.mu.Lock()
		core.lastDynamicRoute, core.hasLastDynamicVML = vml, true
		offline := core.simulatedOffline
		keys := candidateLookupKeys(rawURL)
		if !offline {
			for _, k := range keys {
				core.pwaCachedRoutes[k] = vml
			}
			core.lastDynamicKeys = keys
		} else {
			core.lastDynamicKeys = nil
		}
		core.mu.Unlock()
		return vml
	}

	core.withHost(func(ch craneHostPtr) {
		craneHostRegisterDynamicRoute(ch, path, cb, false)
	})
}

// RegisterStaticRoute registers static VML markup for path.
func (h *LocalVMLMockHost) RegisterStaticRoute(path, vml string) {
	defer runtime.KeepAlive(h)
	core := h.core
	core.mu.Lock()
	core.staticRoutes[path] = vml
	delete(core.routes, path)
	delete(core.failingRoutes, path)
	core.mu.Unlock()

	core.withHost(func(ch craneHostPtr) {
		craneHostRegisterRoute(ch, path, vml, false)
	})
}

// RegisterFailingRoute configures path to deterministically fail with statusCode (e.g., 503, 404).
func (h *LocalVMLMockHost) RegisterFailingRoute(path string, statusCode int, message string) {
	defer runtime.KeepAlive(h)
	if message == "" {
		message = fmt.Sprintf("HTTP %d", statusCode)
	}
	core := h.core
	core.mu.Lock()
	delete(core.routes, path)
	delete(core.staticRoutes, path)
	core.failingRoutes[path] = failingRouteSpec{statusCode: statusCode, message: message}
	core.mu.Unlock()

	core.withHost(func(ch craneHostPtr) {
		craneHostRegisterFailingRoute(ch, path, statusCode > 0, int32(statusCode), message, false)
	})
}

// RegisterStylesheet registers an external VSS stylesheet served for path.
func (h *LocalVMLMockHost) RegisterStylesheet(path, contentType, body string) {
	defer runtime.KeepAlive(h)
	if strings.TrimSpace(contentType) == "" {
		contentType = VSSMediaType
	}
	core := h.core
	core.mu.Lock()
	core.onlineStylesheets[path] = registeredStylesheet{contentType: contentType, body: body}
	delete(core.failingStylesheets, path)
	core.mu.Unlock()

	core.withHost(func(ch craneHostPtr) {
		craneHostRegisterStylesheet(ch, path, contentType, body, false)
	})
}

// RegisterCachedStylesheet registers an offline-available VSS stylesheet for path.
func (h *LocalVMLMockHost) RegisterCachedStylesheet(path, contentType, body string) {
	defer runtime.KeepAlive(h)
	if strings.TrimSpace(contentType) == "" {
		contentType = VSSMediaType
	}
	core := h.core
	core.mu.Lock()
	core.cachedStylesheets[path] = registeredStylesheet{contentType: contentType, body: body}
	core.mu.Unlock()

	core.withHost(func(ch craneHostPtr) {
		craneHostRegisterStylesheet(ch, path, contentType, body, true)
	})
}

// RegisterFailingStylesheet configures an external stylesheet path to fail deterministically.
func (h *LocalVMLMockHost) RegisterFailingStylesheet(path string, statusCode int, message string) {
	defer runtime.KeepAlive(h)
	core := h.core
	core.mu.Lock()
	delete(core.onlineStylesheets, path)
	core.failingStylesheets[path] = failingRouteSpec{statusCode: statusCode, message: message}
	core.mu.Unlock()

	core.withHost(func(ch craneHostPtr) {
		craneHostRegisterFailingStylesheet(ch, path, int32(statusCode), message)
	})
}

// SetSimulatedOffline toggles simulated network offline mode.
func (h *LocalVMLMockHost) SetSimulatedOffline(offline bool) {
	defer runtime.KeepAlive(h)
	h.core.mu.Lock()
	h.core.simulatedOffline = offline
	h.core.mu.Unlock()
	h.core.withHost(func(ch craneHostPtr) { craneHostSetSimulatedOffline(ch, offline) })
}

// IsSimulatedOffline reports whether the host is currently simulating offline mode.
func (h *LocalVMLMockHost) IsSimulatedOffline() bool {
	defer runtime.KeepAlive(h)
	if ch, release := h.core.acquireHost(); ch != nil {
		defer release()
		return craneHostIsSimulatedOffline(ch)
	}
	h.core.mu.RLock()
	defer h.core.mu.RUnlock()
	return h.core.simulatedOffline
}

// MarkCachedRoute explicitly populates the offline PWA route cache for path.
func (h *LocalVMLMockHost) MarkCachedRoute(path string, vml ...string) {
	defer runtime.KeepAlive(h)
	core := h.core
	body, found := "", false

	if len(vml) > 0 {
		body, found = vml[0], true
	} else {
		keys := candidateLookupKeys(path)
		core.mu.RLock()
		profile := core.profile
		var handler func(ClientProfile) string
		for _, k := range keys {
			if fn, ok := core.routes[k]; ok {
				handler = fn
				break
			}
			if s, ok := core.staticRoutes[k]; ok {
				body, found = s, true
				break
			}
		}
		core.mu.RUnlock()
		if !found && handler != nil {
			body, found = handler(profile), true
		}
	}
	if !found {
		return
	}

	keys := candidateLookupKeys(path)
	core.mu.Lock()
	for _, k := range keys {
		core.pwaCachedRoutes[k] = body
	}
	core.mu.Unlock()

	core.withHost(func(ch craneHostPtr) {
		for _, k := range keys {
			craneHostRegisterRoute(ch, k, body, true)
		}
	})
}

// ClearPWACache clears all cached offline routes and cached offline stylesheets.
func (h *LocalVMLMockHost) ClearPWACache() {
	defer runtime.KeepAlive(h)
	core := h.core

	core.mu.Lock()
	cachedKeys := make([]string, 0, len(core.cachedStylesheets))
	restoreOnline := make(map[string]registeredStylesheet)
	restoreFailing := make(map[string]failingRouteSpec)
	for k := range core.cachedStylesheets {
		cachedKeys = append(cachedKeys, k)
		if s, ok := core.onlineStylesheets[k]; ok {
			restoreOnline[k] = s
		}
		if f, ok := core.failingStylesheets[k]; ok {
			restoreFailing[k] = f
		}
	}
	core.pwaCachedRoutes = make(map[string]string)
	core.cachedStylesheets = make(map[string]registeredStylesheet)
	core.pwaCacheInvalidated = true
	core.mu.Unlock()

	core.withHost(func(ch craneHostPtr) {
		for _, k := range cachedKeys {
			craneHostUnregisterStylesheet(ch, k)
			if s, ok := restoreOnline[k]; ok {
				craneHostRegisterStylesheet(ch, k, s.contentType, s.body, false)
			}
			if f, ok := restoreFailing[k]; ok {
				craneHostRegisterFailingStylesheet(ch, k, int32(f.statusCode), f.message)
			}
		}
	})
}

// MARK: - Tab Management

// CreateTab creates a new tab and optionally navigates it to initialURL.
func (h *LocalVMLMockHost) CreateTab(initialURL string) (TabID, error) {
	defer runtime.KeepAlive(h)
	core := h.core
	var id TabID
	var ok bool
	if _, alive := core.withZigCall(func(ch craneHostPtr) {
		id, ok = craneHostCreateTab(ch, "")
	}); !alive || !ok {
		return 0, ErrTabNotFound
	}

	core.mu.Lock()
	core.tabs[id] = &mockTabMeta{
		detached:        make(map[NodeID]*SubtreeNode),
		connectionState: ConnectionState{Kind: ConnectionLaunch},
	}
	core.mu.Unlock()

	if strings.TrimSpace(initialURL) != "" {
		if err := h.Navigate(id, initialURL); err != nil {
			return id, err
		}
	}
	return id, nil
}

// CloseTab closes and removes tabID.
func (h *LocalVMLMockHost) CloseTab(tabID TabID) error {
	defer runtime.KeepAlive(h)
	core := h.core
	core.mu.Lock()
	if _, ok := core.tabs[tabID]; !ok {
		core.mu.Unlock()
		return ErrTabNotFound
	}
	delete(core.tabs, tabID)
	core.mu.Unlock()

	core.withZigCall(func(ch craneHostPtr) { craneHostCloseTab(ch, tabID) })
	return nil
}

// MARK: - Navigation & History

// Navigate navigates tabID to rawURL, pushing a new history entry on success.
func (h *LocalVMLMockHost) Navigate(tabID TabID, rawURL string) error {
	defer runtime.KeepAlive(h)
	core := h.core
	tab, err := core.lookupTab(tabID)
	if err != nil {
		return err
	}

	core.emitNavigation(NavigationEvent{TabID: tabID, Kind: NavigationStarted, URL: rawURL})
	core.setConnectionState(tabID, tab, ConnectionState{Kind: ConnectionConnecting, URL: rawURL})
	if err := core.checkOfflineClearedMiss(tabID, tab, rawURL); err != nil {
		return err
	}

	events, ok := core.runNavigationCall(tabID, tab, rawURL, PresentationPush, true, func(ch craneHostPtr) {
		craneHostNavigate(ch, tabID, rawURL)
	})
	if !ok {
		return ErrTabNotFound
	}
	return core.dispatchNavigationEvents(tabID, tab, rawURL, events)
}

// LoadVML directly loads raw VML markup into tabID (pushing to history) without
// going through route lookup.
func (h *LocalVMLMockHost) LoadVML(tabID TabID, rawURL, vml string) error {
	return h.LoadVMLWithHint(tabID, rawURL, vml, PresentationPush)
}

// LoadVMLWithHint directly loads raw VML markup into tabID with an explicit
// PresentationHint (e.g. PresentationSheet, PresentationFullScreenCover, PresentationReplace).
func (h *LocalVMLMockHost) LoadVMLWithHint(tabID TabID, rawURL, vml string, hint PresentationHint) error {
	defer runtime.KeepAlive(h)
	core := h.core
	tab, err := core.lookupTab(tabID)
	if err != nil {
		return err
	}
	if rawURL == "" {
		rawURL = "about:blank"
	}

	core.emitNavigation(NavigationEvent{TabID: tabID, Kind: NavigationStarted, URL: rawURL, PresentationHint: hint})
	events, ok := core.runNavigationCallWithVML(tabID, tab, rawURL, vml, hint, func(ch craneHostPtr) {
		craneHostLoadVMLEx(ch, tabID, rawURL, vml, presentationHintToWire(hint))
	})
	if !ok {
		return ErrTabNotFound
	}
	return core.dispatchNavigationEvents(tabID, tab, rawURL, events)
}

// SameDocumentReplace performs an in-place same-document URL/title replacement
// without pushing a new history entry or resetting the DOM tree.
func (h *LocalVMLMockHost) SameDocumentReplace(tabID TabID, rawURL, title string) error {
	defer runtime.KeepAlive(h)
	core := h.core
	tab, err := core.lookupTab(tabID)
	if err != nil {
		return err
	}
	hist, ok := core.queryTabHistory(tabID)
	if !ok {
		return ErrTabNotFound
	}
	core.mu.Lock()
	tab.sameDocURL = rawURL
	core.mu.Unlock()
	var titlePtr *string
	if title != "" {
		t := title
		titlePtr = &t
	}
	wnav := wireNavigationEvent{
		TabID:            tabID,
		Kind:             2, // same_document_replace
		URL:              rawURL,
		Title:            titlePtr,
		EntryIndex:       hist.CurrentIndex,
		PresentationHint: wirePresentationReplace,
	}
	events, alive := core.withZigCall(func(ch craneHostPtr) {
		craneHostEmitNavigation(ch, wnav)
	})
	if !alive {
		return ErrTabNotFound
	}
	fired := false
	for _, ev := range events {
		if ev.kind == queuedEventNavigation {
			fired = true
			nav := ev.nav
			nav.Kind = NavigationSameDocumentReplace
			nav.PresentationHint = PresentationReplace
			nav.CanGoBack = hist.CurrentIndex > 0
			nav.CanGoForward = hist.CurrentIndex >= 0 && int(hist.CurrentIndex)+1 < len(hist.URLs)
			core.emitNavigation(nav)
		}
	}
	if !fired {
		core.emitNavigation(NavigationEvent{
			TabID:            tabID,
			Kind:             NavigationSameDocumentReplace,
			URL:              rawURL,
			Title:            title,
			PresentationHint: PresentationReplace,
			EntryIndex:       int(hist.CurrentIndex),
			CanGoBack:        hist.CurrentIndex > 0,
			CanGoForward:     hist.CurrentIndex >= 0 && int(hist.CurrentIndex)+1 < len(hist.URLs),
		})
	}
	return nil
}

// GoBack navigates tabID backward one entry in its history stack.
func (h *LocalVMLMockHost) GoBack(tabID TabID) error {
	defer runtime.KeepAlive(h)
	return h.traverseHistory(tabID, -1)
}

// GoForward navigates tabID forward one entry in its history stack.
func (h *LocalVMLMockHost) GoForward(tabID TabID) error {
	defer runtime.KeepAlive(h)
	return h.traverseHistory(tabID, 1)
}

// GoHistory traverses tabID's history stack by an arbitrary signed delta
// (clamped to [-1024, +1024] per client-spec v1.2.0).
func (h *LocalVMLMockHost) GoHistory(tabID TabID, delta int) error {
	defer runtime.KeepAlive(h)
	if delta == 0 {
		return h.Reload(tabID)
	}
	if delta > 1024 {
		delta = 1024
	} else if delta < -1024 {
		delta = -1024
	}
	return h.traverseHistory(tabID, int64(delta))
}

func (h *LocalVMLMockHost) traverseHistory(tabID TabID, delta int64) error {
	core := h.core
	tab, err := core.lookupTab(tabID)
	if err != nil {
		return err
	}
	hist, ok := core.queryTabHistory(tabID)
	if !ok {
		return ErrTabNotFound
	}

	targetIdx := int(hist.CurrentIndex) + int(delta)
	if delta < 0 {
		if hist.CurrentIndex <= 0 || targetIdx < 0 {
			return ErrCannotGoBack
		}
	} else {
		if hist.CurrentIndex < 0 || targetIdx >= len(hist.URLs) {
			return ErrCannotGoForward
		}
	}
	targetURL := hist.URLs[targetIdx]

	core.emitNavigation(NavigationEvent{TabID: tabID, Kind: NavigationStarted, URL: targetURL})
	events, alive := core.runNavigationCallWithVML(tabID, tab, targetURL, "", PresentationReplace, func(ch craneHostPtr) {
		craneHostGoHistory(ch, tabID, delta)
	})
	if !alive {
		return ErrTabNotFound
	}
	return core.dispatchNavigationEvents(tabID, tab, targetURL, events)
}

// RequestResync requests a full state resynchronization for tabID from the host
// (typically triggered after a commit sequence gap `FYRE-BRIDGE-001`).
func (h *LocalVMLMockHost) RequestResync(tabID TabID) error {
	defer runtime.KeepAlive(h)
	core := h.core
	if _, err := core.lookupTab(tabID); err != nil {
		return err
	}
	events, alive := core.withZigCall(func(ch craneHostPtr) {
		craneHostRequestResync(ch, tabID)
	})
	if !alive {
		return ErrTabNotFound
	}
	core.dispatchReactiveCommits(events)
	return nil
}

// Reload reloads the active history entry of tabID in place.
func (h *LocalVMLMockHost) Reload(tabID TabID) error {
	defer runtime.KeepAlive(h)
	core := h.core
	tab, err := core.lookupTab(tabID)
	if err != nil {
		return err
	}
	hist, ok := core.queryTabHistory(tabID)
	if !ok {
		return ErrTabNotFound
	}
	if hist.CurrentIndex < 0 || int(hist.CurrentIndex) >= len(hist.URLs) {
		return ErrEmptyHistory
	}
	curURL := hist.URLs[hist.CurrentIndex]

	core.emitNavigation(NavigationEvent{TabID: tabID, Kind: NavigationStarted, URL: curURL})
	core.setConnectionState(tabID, tab, ConnectionState{Kind: ConnectionConnecting, URL: curURL})
	if err := core.checkOfflineClearedMiss(tabID, tab, curURL); err != nil {
		return err
	}

	events, alive := core.runNavigationCall(tabID, tab, curURL, PresentationReplace, false, func(ch craneHostPtr) {
		craneHostReload(ch, tabID)
	})
	if !alive {
		return ErrTabNotFound
	}
	return core.dispatchNavigationEvents(tabID, tab, curURL, events)
}

// PopToRoot pops tabID's navigation history back to entry 0, discarding all
// forward entries above root, and re-commits the root document.
func (h *LocalVMLMockHost) PopToRoot(tabID TabID) error {
	defer runtime.KeepAlive(h)
	core := h.core
	tab, err := core.lookupTab(tabID)
	if err != nil {
		return err
	}
	hist, ok := core.queryTabHistory(tabID)
	if !ok {
		return ErrTabNotFound
	}
	if len(hist.URLs) == 0 {
		return ErrEmptyHistory
	}

	rootURL := hist.URLs[0]
	core.mu.RLock()
	rootVML := tab.rootVML
	core.mu.RUnlock()
	if rootVML == "" {
		rootVML = core.lookupStaticOrCachedVML(rootURL, false)
	}

	core.emitNavigation(NavigationEvent{
		TabID:            tabID,
		Kind:             NavigationStarted,
		URL:              rootURL,
		PresentationHint: PresentationPopToRoot,
	})
	events, alive := core.runNavigationCallWithVML(tabID, tab, rootURL, rootVML, PresentationPopToRoot, func(ch craneHostPtr) {
		craneHostLoadVMLEx(ch, tabID, rootURL, rootVML, wirePresentationPopToRoot)
	})
	if !alive {
		return ErrTabNotFound
	}
	return core.dispatchNavigationEvents(tabID, tab, rootURL, events)
}

// MARK: - Live Mutations & Atomic EmitOps

// EmitOps atomically applies ops to tabID's live DOM tree, incrementally
// recomputes VSS styles when classes/attributes/structure/focus change, and
// dispatches a single atomic RenderCommit to all registered commit listeners.
func (h *LocalVMLMockHost) EmitOps(tabID TabID, ops []RenderOp) (RenderCommit, error) {
	return h.emitOpsInternal(tabID, ops, false, 0)
}

// EmitOpsWithSequence applies ops with an explicit commit sequence number
// (useful for testing commit sequence-gap detection and resync flows).
func (h *LocalVMLMockHost) EmitOpsWithSequence(tabID TabID, ops []RenderOp, sequence uint64) (RenderCommit, error) {
	return h.emitOpsInternal(tabID, ops, true, sequence)
}

func (h *LocalVMLMockHost) emitOpsInternal(tabID TabID, ops []RenderOp, hasSeq bool, explicitSeq uint64) (RenderCommit, error) {
	defer runtime.KeepAlive(h)
	core := h.core
	tab, err := core.lookupTab(tabID)
	if err != nil {
		return RenderCommit{}, err
	}

	var (
		outWire        []byte
		emitStatus     int
		passthroughOps []RenderOp
		pureDetached   bool
		tabMissing     bool
	)
	events, alive := core.withZigCall(func(ch craneHostPtr) {
		core.mu.RLock()
		_, stillOpen := core.tabs[tabID]
		hasDetached := len(tab.detached) > 0
		core.mu.RUnlock()
		if !stillOpen {
			tabMissing = true
			return
		}

		var shadowTree *SubtreeNode
		if hasDetached || opsNeedTreeSnapshot(ops) {
			shadowTree = core.queryTabTreeLocked(ch, tabID)
		}
		var wireOps []wireRenderOp
		wireOps, passthroughOps = core.translateGoOpsToWireLocked(ch, tabID, tab, shadowTree, ops)
		if len(wireOps) == 0 {
			pureDetached = true
			return
		}
		var st int32
		raw, cStatus := craneHostEmitOpsEx(ch, tabID, wireOps, hasSeq, explicitSeq)
		st = int32(cStatus)
		outWire, emitStatus = raw, int(st)
	})
	if !alive || tabMissing || emitStatus != 0 {
		return RenderCommit{}, ErrTabNotFound
	}
	if pureDetached {
		commit := RenderCommit{TabID: tabID, Ops: passthroughOps}
		core.emitCommit(commit)
		return commit, nil
	}

	merged, hasMerged := mergeCommitEvents(tabID, events)
	emittedCommit := false
	var pendingDiags []Diagnostic
	for _, ev := range events {
		switch ev.kind {
		case queuedEventConsole:
			if ev.hasDiag {
				pendingDiags = append(pendingDiags, ev.diag)
			}
		case queuedEventCommit:
			c := ev.commit
			if len(pendingDiags) > 0 {
				c.Diagnostics = append(c.Diagnostics, pendingDiags...)
				pendingDiags = nil
			}
			emittedCommit = true
			core.emitCommit(c)
		case queuedEventFontFace:
			core.emitFontFace(ev.fontFace)
		}
	}
	if !hasMerged && len(outWire) > 0 {
		if wc, decErr := newWireDecoder(outWire).readRenderCommit(); decErr == nil {
			merged, hasMerged = renderCommitFromWire(wc), true
		}
	}
	if !hasMerged {
		merged = RenderCommit{TabID: tabID}
	}
	if !emittedCommit {
		core.emitCommit(merged)
	}
	return merged, nil
}

// MARK: - Input, Dialog & Profile Reactivity

// DispatchInput handles a UI interaction event, reflecting focus, hover, and
// control edits into the live DOM and notifying all registered OnInput listeners.
func (h *LocalVMLMockHost) DispatchInput(tabID TabID, event InputEvent) error {
	defer runtime.KeepAlive(h)
	core := h.core
	if _, err := core.lookupTab(tabID); err != nil {
		return err
	}

	switch ev := event.(type) {
	case FocusChangedEvent:
		if _, err := h.EmitOps(tabID, []RenderOp{SetFocusOp{NodeID: ev.NodeID}}); err != nil {
			return err
		}
	case HoverEvent:
		if snap := h.NodeSnapshot(tabID); snap != nil {
			if n := snap.FindByID(ev.NodeID); n != nil {
				next := n.InteractionStates.Without(InteractionHover)
				if ev.Hovering {
					next = n.InteractionStates.With(InteractionHover)
				}
				if _, err := h.EmitOps(tabID, []RenderOp{SetInteractionStatesOp{NodeID: ev.NodeID, States: next}}); err != nil {
					return err
				}
			}
		}
	}

	wev, ok := inputEventToWire(event)
	if !ok {
		core.emitInput(tabID, event)
		return nil
	}
	events, alive := core.withZigCall(func(ch craneHostPtr) {
		craneHostDispatchInput(ch, tabID, wev)
	})
	if !alive {
		return ErrTabNotFound
	}

	for _, ev := range events {
		switch ev.kind {
		case queuedEventCommit:
			core.emitCommit(ev.commit)
		case queuedEventFontFace:
			core.emitFontFace(ev.fontFace)
		}
	}
	dispatched := false
	for _, ev := range events {
		if ev.kind == queuedEventInput && ev.inputEv != nil {
			dispatched = true
			core.emitInput(ev.tabID, ev.inputEv)
		}
	}
	if !dispatched {
		core.emitInput(tabID, event)
	}
	return nil
}

// RequestDialog issues a modal dialog request for tabID and notifies all
// OnDialogRequest listeners. Returns the assigned request ID.
func (h *LocalVMLMockHost) RequestDialog(tabID TabID, req DialogRequest) uint64 {
	defer runtime.KeepAlive(h)
	core := h.core

	core.mu.Lock()
	if req.ID == 0 {
		req.ID = core.nextDialogID
		core.nextDialogID++
	} else if req.ID >= core.nextDialogID {
		core.nextDialogID = req.ID + 1
	}
	req.TabID = tabID
	core.pendingDialogs[req.ID] = req
	core.mu.Unlock()

	wreq := wireDialogRequest{
		ID:          req.ID,
		TabID:       tabID,
		Kind:        dialogKindToWire(req.Kind),
		Message:     req.Message,
		DefaultText: req.DefaultValue,
	}
	events, _ := core.withZigCall(func(ch craneHostPtr) { craneHostEmitDialog(ch, wreq) })

	fired := false
	for _, ev := range events {
		if ev.kind == queuedEventDialogRequest {
			fired = true
			dlg := ev.dialogReq
			dlg.Title = req.Title
			core.emitDialogRequest(dlg)
		}
	}
	if !fired {
		core.emitDialogRequest(req)
	}
	return req.ID
}

// RespondDialog resolves a pending DialogRequest and notifies all
// OnDialogResponse listeners.
func (h *LocalVMLMockHost) RespondDialog(resp DialogResponse) error {
	defer runtime.KeepAlive(h)
	core := h.core

	core.mu.Lock()
	if _, ok := core.pendingDialogs[resp.RequestID]; !ok {
		core.mu.Unlock()
		return ErrDialogNotFound
	}
	delete(core.pendingDialogs, resp.RequestID)
	core.dialogResponses[resp.RequestID] = resp
	core.mu.Unlock()

	var textPtr *string
	if resp.Value != "" {
		v := resp.Value
		textPtr = &v
	}
	wresp := wireDialogResponse{Accepted: resp.Accepted, Text: textPtr}
	events, _ := core.withZigCall(func(ch craneHostPtr) {
		craneHostRespondDialog(ch, resp.RequestID, wresp)
	})

	fired := false
	for _, ev := range events {
		if ev.kind == queuedEventDialogResponse {
			fired = true
			core.emitDialogResponse(ev.dialogResp)
		}
	}
	if !fired {
		core.emitDialogResponse(resp)
	}
	return nil
}

// DialogResponseFor returns the recorded response for requestID, if any.
func (h *LocalVMLMockHost) DialogResponseFor(requestID uint64) (DialogResponse, bool) {
	defer runtime.KeepAlive(h)
	h.core.mu.RLock()
	defer h.core.mu.RUnlock()
	r, ok := h.core.dialogResponses[requestID]
	return r, ok
}

// SyncClientProfile updates the active terminal ClientProfile and re-evaluates
// `@media` VSS rules across all open tabs, emitting minimal interned RenderCommits
// for tabs whose resolved styles changed.
func (h *LocalVMLMockHost) SyncClientProfile(profile ClientProfile) error {
	defer runtime.KeepAlive(h)
	if strings.TrimSpace(profile.Dialect) == "" {
		profile.Dialect = Dialect
	}
	core := h.core
	core.mu.Lock()
	changed := core.profile != profile
	core.profile = profile
	core.mu.Unlock()
	if !changed {
		return nil
	}

	events, _ := core.withZigCall(func(ch craneHostPtr) {
		craneHostSetClientProfile(ch, clientProfileToWire(profile))
	})
	core.dispatchReactiveCommits(events)
	return nil
}

// SetDialectCapabilities publishes the native renderer's dialect capabilities,
// invalidates the `@supports` memoization cache, and re-evaluates VSS rules across
// open tabs.
func (h *LocalVMLMockHost) SetDialectCapabilities(caps *DialectCapabilities) error {
	defer runtime.KeepAlive(h)
	core := h.core

	activeDialect := Dialect
	if caps != nil && strings.TrimSpace(caps.Dialect) != "" {
		activeDialect = strings.ToLower(strings.TrimSpace(caps.Dialect))
	}

	core.mu.Lock()
	core.capabilities = caps
	cache := NewSupportsCache()
	core.supportsCache = cache
	core.mu.Unlock()

	wireCaps := caps.toWire(activeDialect)
	probe := cache.wrapProbe(caps)
	events, _ := core.withZigCall(func(ch craneHostPtr) {
		craneHostSetDialectCapabilities(ch, wireCaps, probe)
	})
	core.dispatchReactiveCommits(events)
	return nil
}

// MARK: - v0.2.0 Manifest, Capabilities, Native Functions, DevTools & Maintenance

// RegisterDialectManifest publishes the dialect's full element, modifier,
// native function, and capability manifest via `crane_mock_host_register_dialect_manifest`.
func (h *LocalVMLMockHost) RegisterDialectManifest(manifest DialectManifest) error {
	defer runtime.KeepAlive(h)
	if strings.TrimSpace(manifest.Dialect) == "" {
		manifest.Dialect = Dialect
	}
	if strings.TrimSpace(manifest.ContentType) == "" {
		manifest.ContentType = VMLMediaType
	}
	if strings.TrimSpace(manifest.VSSMediaType) == "" {
		manifest.VSSMediaType = VSSMediaType
	}
	ch, release := h.core.acquireHost()
	if ch == nil {
		return ErrHostShutdown
	}
	st := int(craneHostRegisterDialectManifest(ch, manifest))
	release()
	if st != 0 {
		return fmt.Errorf("%w: crane_mock_host_register_dialect_manifest status=%d", ErrInvalidArgument, st)
	}
	return nil
}

// QueryDialectManifest queries the currently registered DialectManifest from `crane-mock`
// via `CRANE_QUERY_DIALECT_MANIFEST` (14).
func (h *LocalVMLMockHost) QueryDialectManifest() (DialectManifest, error) {
	defer runtime.KeepAlive(h)
	ch, release := h.core.acquireHost()
	if ch == nil {
		return DialectManifest{}, ErrHostShutdown
	}
	raw, st := craneHostQuery(ch, craneQueryDialectManifest, 0)
	release()
	if st != 0 || len(raw) == 0 {
		return DialectManifest{}, fmt.Errorf("fyrebridge: query dialect manifest failed (status=%d)", st)
	}
	return DecodeDialectManifest(raw)
}

// QueryDialectManifestJSON queries the registered DialectManifest and formats it
// as JSON via `crane_wire_to_json(CRANE_WIRE_KIND_DIALECT_MANIFEST, ...)`.
func (h *LocalVMLMockHost) QueryDialectManifestJSON() (string, error) {
	defer runtime.KeepAlive(h)
	ch, release := h.core.acquireHost()
	if ch == nil {
		return "", ErrHostShutdown
	}
	raw, st := craneHostQuery(ch, craneQueryDialectManifest, 0)
	release()
	if st != 0 || len(raw) == 0 {
		return "", fmt.Errorf("fyrebridge: query dialect manifest failed (status=%d)", st)
	}
	js, ok := WireToJSON(WireKindDialectManifest, raw)
	if !ok {
		return "", fmt.Errorf("fyrebridge: wire_to_json(DialectManifest) failed")
	}
	return js, nil
}

// RegisterCapabilityID registers a native capability identifier on the host.
func (h *LocalVMLMockHost) RegisterCapabilityID(id string) error {
	defer runtime.KeepAlive(h)
	id = strings.TrimSpace(id)
	if id == "" {
		return ErrInvalidArgument
	}
	ch, release := h.core.acquireHost()
	if ch == nil {
		return ErrHostShutdown
	}
	craneHostRegisterCapabilityID(ch, id)
	release()
	return nil
}

// UnregisterCapabilityID unregisters a native capability identifier from the host.
func (h *LocalVMLMockHost) UnregisterCapabilityID(id string) error {
	defer runtime.KeepAlive(h)
	id = strings.TrimSpace(id)
	if id == "" {
		return ErrInvalidArgument
	}
	ch, release := h.core.acquireHost()
	if ch == nil {
		return ErrHostShutdown
	}
	craneHostUnregisterCapabilityID(ch, id)
	release()
	return nil
}

// QueryCapabilityIDs returns the sorted list of capability IDs registered on the host.
func (h *LocalVMLMockHost) QueryCapabilityIDs() ([]string, error) {
	defer runtime.KeepAlive(h)
	ch, release := h.core.acquireHost()
	if ch == nil {
		return nil, ErrHostShutdown
	}
	raw, st := craneHostQuery(ch, craneQueryCapabilityIDs, 0)
	release()
	if st != 0 {
		return nil, fmt.Errorf("fyrebridge: query capability IDs failed (status=%d)", st)
	}
	dec := newWireDecoder(raw)
	ids := dec.strList()
	dec.expectEOF()
	return ids, dec.err
}

// SetCapabilityHook installs the JS->Native capability invocation handler via `cgo.Handle`.
func (h *LocalVMLMockHost) SetCapabilityHook(fn func(capID, method, payloadJSON string) string) {
	defer runtime.KeepAlive(h)
	h.core.withHost(func(ch craneHostPtr) {
		craneHostSetCapabilityHook(ch, fn)
	})
}

// InvokeCapability dispatches a JS->Native capability call through `crane_mock_host_invoke_capability`.
func (h *LocalVMLMockHost) InvokeCapability(capID, method, payloadJSON string) (string, error) {
	defer runtime.KeepAlive(h)
	ch, release := h.core.acquireHost()
	if ch == nil {
		return "", ErrHostShutdown
	}
	res, st := craneHostInvokeCapability(ch, capID, method, payloadJSON)
	release()
	if st != 0 {
		return "", fmt.Errorf("%w: capability=%q method=%q status=%d", ErrCapabilityFailed, capID, method, st)
	}
	return res, nil
}

// SetNativeFunctionHook installs the JS->Native element function invocation handler via `cgo.Handle`.
func (h *LocalVMLMockHost) SetNativeFunctionHook(fn func(tabID TabID, nodeID NodeID, fnName, argJSON string) string) {
	defer runtime.KeepAlive(h)
	h.core.withHost(func(ch craneHostPtr) {
		craneHostSetNativeFunctionHook(ch, fn)
	})
}

// InvokeNativeFunction dispatches a JS->Native function call through `crane_mock_host_invoke_native_function`.
func (h *LocalVMLMockHost) InvokeNativeFunction(tabID TabID, nodeID NodeID, fnName, argJSON string) (string, error) {
	defer runtime.KeepAlive(h)
	ch, release := h.core.acquireHost()
	if ch == nil {
		return "", ErrHostShutdown
	}
	res, st := craneHostInvokeNativeFunction(ch, tabID, nodeID, fnName, argJSON)
	release()
	if st != 0 {
		if st == 2 {
			return "", ErrTabNotFound
		}
		return "", fmt.Errorf("%w: fn=%q status=%d", ErrNativeFunctionFailed, fnName, st)
	}
	return res, nil
}

// StartDevTools starts the host-side mock DevTools & MCP metadata registry.
func (h *LocalVMLMockHost) StartDevTools(opts DevToolsOptions) (DevToolsInfo, error) {
	defer runtime.KeepAlive(h)
	if strings.TrimSpace(opts.Host) == "" {
		opts.Host = "127.0.0.1"
	}
	ch, release := h.core.acquireHost()
	if ch == nil {
		return DevToolsInfo{}, ErrHostShutdown
	}
	info, st := craneHostStartDevTools(ch, opts)
	release()
	if st != 0 {
		return DevToolsInfo{}, fmt.Errorf("%w: status=%d", ErrDevToolsFailed, st)
	}
	return info, nil
}

// StopDevTools stops the host-side mock DevTools session.
func (h *LocalVMLMockHost) StopDevTools() {
	defer runtime.KeepAlive(h)
	h.core.withHost(func(ch craneHostPtr) {
		craneHostStopDevTools(ch)
	})
}

// QueryDevToolsInfo queries the current DevToolsInfo via `CRANE_QUERY_DEVTOOLS_INFO` (15).
func (h *LocalVMLMockHost) QueryDevToolsInfo() (DevToolsInfo, error) {
	defer runtime.KeepAlive(h)
	ch, release := h.core.acquireHost()
	if ch == nil {
		return DevToolsInfo{}, ErrHostShutdown
	}
	raw, st := craneHostQuery(ch, craneQueryDevToolsInfo, 0)
	release()
	if st != 0 {
		return DevToolsInfo{}, fmt.Errorf("%w: query status=%d", ErrDevToolsFailed, st)
	}
	return newWireDecoder(raw).readDevToolsInfo()
}

// SetPreferences propagates user accessibility/appearance preferences to the host.
func (h *LocalVMLMockHost) SetPreferences(prefs UserPreferences) error {
	defer runtime.KeepAlive(h)
	core := h.core
	events, alive := core.withZigCall(func(ch craneHostPtr) {
		craneHostSetPreferences(ch, prefs)
	})
	if !alive {
		return ErrHostShutdown
	}
	core.dispatchReactiveCommits(events)
	return nil
}

// SetNetworkReachability reports live network reachability to the host.
func (h *LocalVMLMockHost) SetNetworkReachability(state ReachabilityState) error {
	defer runtime.KeepAlive(h)
	ch, release := h.core.acquireHost()
	if ch == nil {
		return ErrHostShutdown
	}
	craneHostSetNetworkReachability(ch, state)
	release()
	return nil
}

// SetViewport informs the host of tabID's active viewport metrics.
func (h *LocalVMLMockHost) SetViewport(tabID TabID, metrics ViewportMetrics) error {
	defer runtime.KeepAlive(h)
	if _, err := h.core.lookupTab(tabID); err != nil {
		return err
	}
	events, alive := h.core.withZigCall(func(ch craneHostPtr) {
		craneHostSetViewport(ch, tabID, metrics)
	})
	if !alive {
		return ErrHostShutdown
	}
	h.core.dispatchReactiveCommits(events)
	return nil
}

// SetCSSEnv informs the host of tabID's physical TRBL safe-area insets and keyboard height.
func (h *LocalVMLMockHost) SetCSSEnv(tabID TabID, env CSSEnv) error {
	defer runtime.KeepAlive(h)
	if _, err := h.core.lookupTab(tabID); err != nil {
		return err
	}
	events, alive := h.core.withZigCall(func(ch craneHostPtr) {
		craneHostSetCSSEnv(ch, tabID, env)
	})
	if !alive {
		return ErrHostShutdown
	}
	h.core.dispatchReactiveCommits(events)
	return nil
}

// SetVisibility informs the host whether tabID is currently visible.
func (h *LocalVMLMockHost) SetVisibility(tabID TabID, visible bool) error {
	defer runtime.KeepAlive(h)
	if _, err := h.core.lookupTab(tabID); err != nil {
		return err
	}
	h.core.withHost(func(ch craneHostPtr) {
		craneHostSetVisibility(ch, tabID, visible)
	})
	return nil
}

// NotifyMemoryPressure notifies the host of OS/runtime memory pressure.
func (h *LocalVMLMockHost) NotifyMemoryPressure(level MemoryPressureLevel) error {
	defer runtime.KeepAlive(h)
	ch, release := h.core.acquireHost()
	if ch == nil {
		return ErrHostShutdown
	}
	craneHostNotifyMemoryPressure(ch, level)
	release()
	return nil
}

// FlushStorage triggers persistent storage flushing on the host.
func (h *LocalVMLMockHost) FlushStorage() error {
	defer runtime.KeepAlive(h)
	ch, release := h.core.acquireHost()
	if ch == nil {
		return ErrHostShutdown
	}
	craneHostFlushStorage(ch)
	release()
	return nil
}

// EmitConsole emits a `CRANE_EVENT_CONSOLE` message through the host.
func (h *LocalVMLMockHost) EmitConsole(level ConsoleLevel, message string) {
	defer runtime.KeepAlive(h)
	events, alive := h.core.withZigCall(func(ch craneHostPtr) {
		craneHostEmitConsole(ch, level, message)
	})
	if !alive {
		return
	}
	for _, ev := range events {
		if ev.kind == queuedEventConsole && ev.hasConsole {
			h.core.emitConsole(ev.consoleEv)
		}
	}
}

// EmitFontFace emits a `CRANE_EVENT_FONT_FACE` (kind=7) event through the host.
func (h *LocalVMLMockHost) EmitFontFace(ff FontFacePayload) {
	defer runtime.KeepAlive(h)
	events, alive := h.core.withZigCall(func(ch craneHostPtr) {
		craneHostEmitFontFace(ch, ff)
	})
	if !alive {
		return
	}
	for _, ev := range events {
		if ev.kind == queuedEventFontFace {
			h.core.emitFontFace(ev.fontFace)
		}
	}
}

// HostSummary captures introspection counters from `CRANE_QUERY_SUMMARY`.
type HostSummary struct {
	IsStarted          bool
	IsShutdown         bool
	IsOffline          bool
	OpenTabs           int
	RecordedInputs     int
	RecordedNavs       int
	RecordedDialogs    int
	RecordedProfiles   int
	RecordedReach      int
	RecordedPrefs      int
	RecordedMemory     int
	CapabilityIDsCount int
	LayoutUpdateCount  uint64
	FlushStorageCount  uint64
	ResyncRequestCount uint64
}

// QuerySummary queries live host telemetry via `CRANE_QUERY_SUMMARY` (1).
func (h *LocalVMLMockHost) QuerySummary() (HostSummary, error) {
	defer runtime.KeepAlive(h)
	ch, release := h.core.acquireHost()
	if ch == nil {
		return HostSummary{}, ErrHostShutdown
	}
	raw, st := craneHostQuery(ch, craneQuerySummary, 0)
	release()
	if st != 0 {
		return HostSummary{}, fmt.Errorf("fyrebridge: query summary failed (status=%d)", st)
	}
	d := newWireDecoder(raw)
	d.checkMagic()
	s := HostSummary{
		IsStarted:          d.bool(),
		IsShutdown:         d.bool(),
		IsOffline:          d.bool(),
		OpenTabs:           int(d.u32()),
		RecordedInputs:     int(d.u32()),
		RecordedNavs:       int(d.u32()),
		RecordedDialogs:    int(d.u32()),
		RecordedProfiles:   int(d.u32()),
		RecordedReach:      int(d.u32()),
		RecordedPrefs:      int(d.u32()),
		RecordedMemory:     int(d.u32()),
		CapabilityIDsCount: int(d.u32()),
		LayoutUpdateCount:  d.u64(),
		FlushStorageCount:  d.u64(),
		ResyncRequestCount: d.u64(),
	}
	return s, d.err
}

// MARK: - Snapshots & Inspection Helpers

// NodeSnapshot returns an independent deep copy of tabID's live DOM tree.
func (h *LocalVMLMockHost) NodeSnapshot(tabID TabID) *SubtreeNode {
	defer runtime.KeepAlive(h)
	ch, release := h.core.acquireHost()
	if ch == nil {
		return nil
	}
	defer release()
	return h.core.queryTabTreeLocked(ch, tabID)
}

// CurrentURL returns the current URL loaded in tabID.
func (h *LocalVMLMockHost) CurrentURL(tabID TabID) string {
	defer runtime.KeepAlive(h)
	h.core.mu.RLock()
	if tab, ok := h.core.tabs[tabID]; ok && tab.sameDocURL != "" {
		u := tab.sameDocURL
		h.core.mu.RUnlock()
		return u
	}
	h.core.mu.RUnlock()
	hist, ok := h.core.queryTabHistory(tabID)
	if !ok || hist.CurrentIndex < 0 || int(hist.CurrentIndex) >= len(hist.URLs) {
		return ""
	}
	return hist.URLs[hist.CurrentIndex]
}

// CanGoBack reports whether tabID can navigate backward in history.
func (h *LocalVMLMockHost) CanGoBack(tabID TabID) bool {
	defer runtime.KeepAlive(h)
	hist, ok := h.core.queryTabHistory(tabID)
	return ok && hist.CurrentIndex > 0
}

// CanGoForward reports whether tabID can navigate forward in history.
func (h *LocalVMLMockHost) CanGoForward(tabID TabID) bool {
	defer runtime.KeepAlive(h)
	hist, ok := h.core.queryTabHistory(tabID)
	return ok && hist.CurrentIndex >= 0 && int(hist.CurrentIndex)+1 < len(hist.URLs)
}

// HistoryLength returns the number of entries in tabID's history stack.
func (h *LocalVMLMockHost) HistoryLength(tabID TabID) int {
	defer runtime.KeepAlive(h)
	hist, ok := h.core.queryTabHistory(tabID)
	if !ok {
		return 0
	}
	return len(hist.URLs)
}

// LastAcceptHeader returns the exact RFC 9110 Accept header sent on tabID's last route fetch.
func (h *LocalVMLMockHost) LastAcceptHeader(tabID TabID) string {
	defer runtime.KeepAlive(h)
	ch, release := h.core.acquireHost()
	if ch == nil {
		return ""
	}
	defer release()
	raw, st := craneHostQuery(ch, craneQueryLastAcceptHeader, tabID)
	if st != 0 || len(raw) == 0 {
		return ""
	}
	return string(raw)
}

// ClientProfile returns the host's current ClientProfile.
func (h *LocalVMLMockHost) ClientProfile() ClientProfile {
	defer runtime.KeepAlive(h)
	h.core.mu.RLock()
	defer h.core.mu.RUnlock()
	return h.core.profile
}

// ConnectionStateFor returns tabID's current ConnectionState.
func (h *LocalVMLMockHost) ConnectionStateFor(tabID TabID) (ConnectionState, bool) {
	defer runtime.KeepAlive(h)
	h.core.mu.RLock()
	defer h.core.mu.RUnlock()
	tab, ok := h.core.tabs[tabID]
	if !ok {
		return ConnectionState{}, false
	}
	return tab.connectionState, true
}

// MARK: - Event Subscriptions

func addListener[T any](mu *sync.RWMutex, nextID *uint64, list *[]listenerEntry[T], fn T) func() {
	mu.Lock()
	id := *nextID
	*nextID++
	*list = append(*list, listenerEntry[T]{id: id, fn: fn})
	mu.Unlock()
	return func() {
		mu.Lock()
		for i := range *list {
			if (*list)[i].id == id {
				copy((*list)[i:], (*list)[i+1:])
				var zero listenerEntry[T]
				(*list)[len(*list)-1] = zero
				*list = (*list)[:len(*list)-1]
				break
			}
		}
		mu.Unlock()
	}
}

func snapshotListeners[T any](mu *sync.RWMutex, list []listenerEntry[T]) []listenerEntry[T] {
	mu.RLock()
	cp := append([]listenerEntry[T](nil), list...)
	mu.RUnlock()
	return cp
}

// OnCommit registers a listener invoked whenever a RenderCommit is emitted.
func (h *LocalVMLMockHost) OnCommit(fn func(RenderCommit)) func() {
	defer runtime.KeepAlive(h)
	return addListener(&h.core.mu, &h.core.nextListenerID, &h.core.commitListeners, fn)
}

// OnNavigation registers a listener invoked on navigation lifecycle transitions.
func (h *LocalVMLMockHost) OnNavigation(fn func(NavigationEvent)) func() {
	defer runtime.KeepAlive(h)
	return addListener(&h.core.mu, &h.core.nextListenerID, &h.core.navListeners, fn)
}

// OnConnectionState registers a listener invoked on connection state changes.
func (h *LocalVMLMockHost) OnConnectionState(fn func(TabID, ConnectionState)) func() {
	defer runtime.KeepAlive(h)
	return addListener(&h.core.mu, &h.core.nextListenerID, &h.core.connListeners, fn)
}

// OnDialogRequest registers a listener invoked when a modal dialog is requested.
func (h *LocalVMLMockHost) OnDialogRequest(fn func(DialogRequest)) func() {
	defer runtime.KeepAlive(h)
	return addListener(&h.core.mu, &h.core.nextListenerID, &h.core.dialogReqListeners, fn)
}

// OnInput registers a listener invoked when UI input events are dispatched.
func (h *LocalVMLMockHost) OnInput(fn func(TabID, InputEvent)) func() {
	defer runtime.KeepAlive(h)
	return addListener(&h.core.mu, &h.core.nextListenerID, &h.core.inputListeners, fn)
}

// OnDialogResponse registers a listener invoked when a dialog response arrives.
func (h *LocalVMLMockHost) OnDialogResponse(fn func(DialogResponse)) func() {
	defer runtime.KeepAlive(h)
	return addListener(&h.core.mu, &h.core.nextListenerID, &h.core.dialogResListeners, fn)
}

// OnConsole registers a listener invoked when `CRANE_EVENT_CONSOLE` fires.
func (h *LocalVMLMockHost) OnConsole(fn func(ConsoleEvent)) func() {
	defer runtime.KeepAlive(h)
	return addListener(&h.core.mu, &h.core.nextListenerID, &h.core.consoleListeners, fn)
}

// OnFontFace registers a listener invoked when `CRANE_EVENT_FONT_FACE` (kind=7) fires.
func (h *LocalVMLMockHost) OnFontFace(fn func(FontFacePayload)) func() {
	defer runtime.KeepAlive(h)
	return addListener(&h.core.mu, &h.core.nextListenerID, &h.core.fontFaceListeners, fn)
}

// MARK: - Core Locking, Callbacks & Dispatch

func (c *mockHostCore) acquireHost() (craneHostPtr, func()) {
	c.hostMu.Lock()
	if c.closed || c.cHost == nil {
		c.hostMu.Unlock()
		return nil, nil
	}
	ch := c.cHost
	c.inFlight.Add(1)
	c.hostMu.Unlock()
	return ch, c.inFlight.Done
}

func (c *mockHostCore) withHost(fn func(ch craneHostPtr)) {
	ch, release := c.acquireHost()
	if ch == nil {
		return
	}
	defer release()
	fn(ch)
}

func (c *mockHostCore) withZigCall(fn func(ch craneHostPtr)) ([]queuedHostEvent, bool) {
	ch, release := c.acquireHost()
	if ch == nil {
		return nil, false
	}
	defer release()

	c.zigCallMu.Lock()
	c.mu.Lock()
	c.pendingEvents = c.pendingEvents[:0]
	c.lastDynamicRoute, c.lastDynamicKeys, c.hasLastDynamicVML = "", nil, false
	c.mu.Unlock()

	fn(ch)

	c.mu.Lock()
	events := append([]queuedHostEvent(nil), c.pendingEvents...)
	c.pendingEvents = c.pendingEvents[:0]
	c.mu.Unlock()

	c.zigCallMu.Unlock()
	return events, true
}

func (c *mockHostCore) runNavigationCall(
	tabID TabID,
	tab *mockTabMeta,
	rawURL string,
	hint PresentationHint,
	autoCacheStatic bool,
	fn func(ch craneHostPtr),
) ([]queuedHostEvent, bool) {
	var events []queuedHostEvent
	ch, release := c.acquireHost()
	if ch == nil {
		return nil, false
	}
	defer release()

	c.zigCallMu.Lock()
	c.mu.Lock()
	c.pendingEvents = c.pendingEvents[:0]
	c.lastDynamicRoute, c.lastDynamicKeys, c.hasLastDynamicVML = "", nil, false
	c.mu.Unlock()

	fn(ch)

	c.mu.Lock()
	events = append([]queuedHostEvent(nil), c.pendingEvents...)
	c.pendingEvents = c.pendingEvents[:0]
	dynVML, dynKeys, hadDyn := c.lastDynamicRoute, c.lastDynamicKeys, c.hasLastDynamicVML
	c.lastDynamicRoute, c.lastDynamicKeys, c.hasLastDynamicVML = "", nil, false
	c.mu.Unlock()

	hist, hasHist := c.queryTabHistoryLocked(ch, tabID)
	offlineNow := craneHostIsSimulatedOffline(ch)

	// Register offline cache entries for dynamic routes outside the Zig callback
	// (never re-entering crane_mock_host_register_route from goCraneDynamicRoute).
	if hadDyn && !offlineNow && dynVML != "" && !eventsHaveFailure(events) {
		for _, k := range dynKeys {
			craneHostRegisterRoute(ch, k, dynVML, true)
		}
	}

	vmlUsed := dynVML
	if !hadDyn {
		vmlUsed = c.lookupStaticOrCachedVML(rawURL, offlineNow)
	}
	if autoCacheStatic && !offlineNow && !hadDyn && vmlUsed != "" && !eventsHaveFailure(events) {
		keys := candidateLookupKeys(rawURL)
		c.mu.Lock()
		for _, k := range keys {
			c.pwaCachedRoutes[k] = vmlUsed
		}
		c.mu.Unlock()
		for _, k := range keys {
			craneHostRegisterRoute(ch, k, vmlUsed, true)
		}
	}
	c.postProcessNavigationEventsLocked(ch, tab, rawURL, vmlUsed, offlineNow, hint, hist, hasHist, events)

	c.zigCallMu.Unlock()
	return events, true
}

func (c *mockHostCore) runNavigationCallWithVML(
	tabID TabID,
	tab *mockTabMeta,
	rawURL string,
	vml string,
	hint PresentationHint,
	fn func(ch craneHostPtr),
) ([]queuedHostEvent, bool) {
	var events []queuedHostEvent
	ch, release := c.acquireHost()
	if ch == nil {
		return nil, false
	}
	defer release()

	c.zigCallMu.Lock()
	c.mu.Lock()
	c.pendingEvents = c.pendingEvents[:0]
	c.mu.Unlock()

	fn(ch)

	c.mu.Lock()
	events = append([]queuedHostEvent(nil), c.pendingEvents...)
	c.pendingEvents = c.pendingEvents[:0]
	c.mu.Unlock()

	hist, hasHist := c.queryTabHistoryLocked(ch, tabID)
	offlineNow := craneHostIsSimulatedOffline(ch)
	c.postProcessNavigationEventsLocked(ch, tab, rawURL, vml, offlineNow, hint, hist, hasHist, events)

	c.zigCallMu.Unlock()
	return events, true
}

func (c *mockHostCore) decodeOrCurrentProfile(wireBytes []byte) ClientProfile {
	if len(wireBytes) > 0 {
		if wp, err := newWireDecoder(wireBytes).readClientProfile(); err == nil {
			return clientProfileFromWire(wp)
		}
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.profile
}

func (c *mockHostCore) onCraneEvent(kind uint32, tabID TabID, payload []byte) {
	switch kind {
	case craneEventRenderCommit:
		if wc, err := newWireDecoder(payload).readRenderCommit(); err == nil {
			commit := renderCommitFromWire(wc)
			c.appendEvent(queuedHostEvent{kind: queuedEventCommit, tabID: commit.TabID, commit: commit})
		}
	case craneEventNavigation:
		if wn, err := newWireDecoder(payload).readNavigationEvent(); err == nil {
			ev := navigationEventFromWire(wn)
			c.appendEvent(queuedHostEvent{kind: queuedEventNavigation, tabID: ev.TabID, nav: ev})
		}
	case craneEventNavigationFailure:
		if wf, err := newWireDecoder(payload).readNavigationFailure(); err == nil {
			if wf.TabID == 0 {
				wf.TabID = tabID
			}
			c.appendEvent(queuedHostEvent{kind: queuedEventNavFailure, tabID: wf.TabID, navFailure: wf})
		}
	case craneEventDialogRequest:
		if wd, err := newWireDecoder(payload).readDialogRequest(); err == nil {
			c.appendEvent(queuedHostEvent{kind: queuedEventDialogRequest, tabID: wd.TabID, dialogReq: dialogRequestFromWire(wd)})
		}
	case craneEventConsole:
		if wc, err := newWireDecoder(payload).readConsoleEvent(); err == nil {
			cev := ConsoleEvent{Level: ConsoleLevel(wc.Level), Message: wc.Message}
			var diag Diagnostic
			hasDiag := false
			if wc.Level == wireConsoleWarning || wc.Level == wireConsoleError {
				sev := uint8(0)
				if wc.Level == wireConsoleError {
					sev = 1
				}
				diag = classifySingleVSSDiagnostic(sev, wc.Message)
				if diag.Code == "VSS_DIAGNOSTIC" {
					diag.Code = DiagConsole
				}
				hasDiag = true
			}
			c.appendEvent(queuedHostEvent{
				kind:       queuedEventConsole,
				consoleEv:  cev,
				hasConsole: true,
				diag:       diag,
				hasDiag:    hasDiag,
			})
		}
	case craneEventFontFace:
		if ff, err := DecodeFontFacePayloadWire(payload); err == nil {
			c.appendEvent(queuedHostEvent{
				kind:     queuedEventFontFace,
				tabID:    tabID,
				fontFace: ff,
			})
		}
	}
}

func (c *mockHostCore) onCraneInput(tabID TabID, inputWire []byte) {
	if wev, err := newWireDecoder(inputWire).readInputEvent(); err == nil {
		if ev, ok := inputEventFromWire(wev); ok {
			c.appendEvent(queuedHostEvent{kind: queuedEventInput, tabID: tabID, inputEv: ev})
		}
	}
}

func (c *mockHostCore) onCraneDialog(requestID uint64, responseWire []byte) {
	if wr, err := newWireDecoder(responseWire).readDialogResponse(); err == nil {
		val := ""
		if wr.Text != nil {
			val = *wr.Text
		}
		c.appendEvent(queuedHostEvent{
			kind:       queuedEventDialogResponse,
			dialogResp: DialogResponse{RequestID: requestID, Accepted: wr.Accepted, Value: val},
		})
	}
}

func (c *mockHostCore) appendEvent(ev queuedHostEvent) {
	c.mu.Lock()
	c.pendingEvents = append(c.pendingEvents, ev)
	c.mu.Unlock()
}

func (c *mockHostCore) postProcessNavigationEventsLocked(
	ch craneHostPtr,
	tab *mockTabMeta,
	docURL, vmlUsed string,
	offline bool,
	hint PresentationHint,
	hist wireTabHistory,
	hasHist bool,
	events []queuedHostEvent,
) {
	c.mu.RLock()
	activeDialect := Dialect
	if c.capabilities != nil && strings.TrimSpace(c.capabilities.Dialect) != "" {
		activeDialect = strings.ToLower(strings.TrimSpace(c.capabilities.Dialect))
	}
	lifecycleStore := c.lifecycleStore
	c.mu.RUnlock()

	var pendingDiags []Diagnostic
	for i := range events {
		switch events[i].kind {
		case queuedEventConsole:
			if events[i].hasDiag {
				pendingDiags = append(pendingDiags, events[i].diag)
			}
		case queuedEventCommit:
			if len(pendingDiags) > 0 {
				events[i].commit.Diagnostics = append(events[i].commit.Diagnostics, pendingDiags...)
				pendingDiags = nil
			}
			for _, op := range events[i].commit.Ops {
				rr, ok := op.(ReplaceRootOp)
				if !ok || rr.Root == nil {
					continue
				}
				c.mu.Lock()
				tab.detached = make(map[NodeID]*SubtreeNode)
				if hasHist && (hist.CurrentIndex == 0 || len(hist.URLs) == 1) && (tab.rootURL == "" || hint == PresentationPopToRoot || len(hist.URLs) == 1) {
					tab.rootURL = docURL
					if vmlUsed != "" {
						tab.rootVML = vmlUsed
					}
				}
				c.mu.Unlock()

				ingestedFromRoot := false
				if rr.Root.Kind == NodeKindElement && rr.Root.Tag == "vml" {
					for _, child := range rr.Root.Children {
						if child != nil && child.Kind == NodeKindElement && child.Tag == "head" {
							ingestedFromRoot = true
							var syntheticID NodeID = 1
							head := extractHeadMetadata(child, func() NodeID { id := syntheticID; syntheticID++; return id })
							if lifecycleStore != nil && len(head.Templates) > 0 {
								lifecycleStore.IngestHead(docURL, head)
							}
							break
						}
					}
				}
				// In crane-mock v0.3.0, LoadVML/Navigate extracts <head> into envelope
				// metadata and emits <body> as the rendered root. Inspect vmlUsed's
				// <head> so lifecycle templates, stylesheet PWA caching, and dialect
				// mismatch diagnostics stay authoritative.
				if !ingestedFromRoot && vmlUsed != "" {
					if parsedDoc, err := ParseVML(vmlUsed); err == nil && parsedDoc.IsFullDocument {
						if lifecycleStore != nil && len(parsedDoc.Head.Templates) > 0 {
							lifecycleStore.IngestHead(docURL, parsedDoc.Head)
						}
						if extra := c.inspectHeadStylesheetsLocked(ch, parsedDoc.Head.Stylesheets, docURL, activeDialect, offline); len(extra) > 0 {
							events[i].commit.Diagnostics = append(events[i].commit.Diagnostics, extra...)
						}
					}
				}
				if extra := c.inspectDocumentLinksLocked(ch, rr.Root, docURL, activeDialect, offline); len(extra) > 0 {
					events[i].commit.Diagnostics = append(events[i].commit.Diagnostics, extra...)
				}
			}
		case queuedEventNavigation:
			events[i].nav.PresentationHint = hint
			if hasHist {
				events[i].nav.EntryIndex = int(hist.CurrentIndex)
				events[i].nav.CanGoBack = hist.CurrentIndex > 0
				events[i].nav.CanGoForward = hist.CurrentIndex >= 0 && int(hist.CurrentIndex)+1 < len(hist.URLs)
			}
		}
	}
}

func (c *mockHostCore) inspectHeadStylesheetsLocked(ch craneHostPtr, links []StylesheetLink, docURL, activeDialect string, offline bool) []Diagnostic {
	if len(links) == 0 {
		return nil
	}
	var diags []Diagnostic
	for _, ln := range links {
		href := strings.TrimSpace(ln.Href)
		if href == "" {
			continue
		}
		linkType := strings.TrimSpace(ln.Type)
		if linkType != "" && !IsVSSContentTypeCompatible(linkType, activeDialect) {
			diags = append(diags, Diagnostic{
				Severity: DiagnosticInfo,
				Code:     "VSS_DIALECT_MISMATCH",
				Message:  fmt.Sprintf("skipped <link> stylesheet '%s' with foreign dialect type '%s' (active dialect: '%s')", href, linkType, activeDialect),
			})
		} else if !offline {
			if resolved, safe := SanitizeVSSURL(href, docURL); safe {
				c.autoCacheOnlineStylesheetLocked(ch, resolved, href)
			}
		}
	}
	return diags
}

func (c *mockHostCore) inspectDocumentLinksLocked(ch craneHostPtr, root *SubtreeNode, docURL, activeDialect string, offline bool) []Diagnostic {
	if root == nil {
		return nil
	}
	var diags []Diagnostic
	stack := []*SubtreeNode{root}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur == nil {
			continue
		}
		if cur.Kind == NodeKindElement {
			if cur.Tag == "template" {
				continue
			}
			if cur.Tag == "link" {
				relTokens := strings.Fields(strings.ToLower(cur.Attributes["rel"]))
				isStylesheet, isAlternate := false, false
				for _, tok := range relTokens {
					isStylesheet = isStylesheet || tok == "stylesheet"
					isAlternate = isAlternate || tok == "alternate"
				}
				href := strings.TrimSpace(cur.Attributes["href"])
				if isStylesheet && !isAlternate && href != "" {
					linkType := strings.TrimSpace(cur.Attributes["type"])
					if linkType != "" && !IsVSSContentTypeCompatible(linkType, activeDialect) {
						diags = append(diags, Diagnostic{
							Severity: DiagnosticInfo,
							Code:     "VSS_DIALECT_MISMATCH",
							Message:  fmt.Sprintf("skipped <link> stylesheet '%s' with foreign dialect type '%s' (active dialect: '%s')", href, linkType, activeDialect),
							NodeID:   cur.ID,
						})
					} else if !offline {
						if resolved, safe := SanitizeVSSURL(href, docURL); safe {
							c.autoCacheOnlineStylesheetLocked(ch, resolved, href)
						}
					}
				}
			}
		}
		for i := len(cur.Children) - 1; i >= 0; i-- {
			if cur.Children[i] != nil {
				stack = append(stack, cur.Children[i])
			}
		}
	}
	return diags
}

func (c *mockHostCore) autoCacheOnlineStylesheetLocked(ch craneHostPtr, resolvedURL, rawHref string) {
	keys := candidateLookupKeys(resolvedURL)
	if rawHref != "" {
		keys = append(keys, rawHref)
	}
	c.mu.RLock()
	var sheet registeredStylesheet
	found := false
	for _, k := range keys {
		if s, ok := c.onlineStylesheets[k]; ok {
			sheet, found = s, true
			break
		}
	}
	c.mu.RUnlock()
	if !found {
		return
	}
	c.mu.Lock()
	for _, k := range keys {
		c.cachedStylesheets[k] = sheet
	}
	c.mu.Unlock()
	if ch != nil {
		for _, k := range keys {
			craneHostRegisterStylesheet(ch, k, sheet.contentType, sheet.body, true)
		}
	}
}

func (c *mockHostCore) checkOfflineClearedMiss(tabID TabID, tab *mockTabMeta, rawURL string) error {
	c.mu.RLock()
	miss := c.simulatedOffline && c.pwaCacheInvalidated
	if miss {
		for _, k := range candidateLookupKeys(rawURL) {
			if _, ok := c.pwaCachedRoutes[k]; ok {
				miss = false
				break
			}
		}
	}
	c.mu.RUnlock()
	if !miss {
		return nil
	}
	navErr := &HostNavigationError{
		URL:       rawURL,
		IsOffline: true,
		Message:   "network offline and route not found in PWA cache",
	}
	c.handleNavigationFailure(tabID, tab, navErr)
	return navErr
}

func (c *mockHostCore) dispatchNavigationEvents(tabID TabID, tab *mockTabMeta, rawURL string, events []queuedHostEvent) error {
	var navErr *HostNavigationError
	committed, committedURL := false, rawURL

	for _, ev := range events {
		switch ev.kind {
		case queuedEventCommit:
			c.emitCommit(ev.commit)
		case queuedEventFontFace:
			c.emitFontFace(ev.fontFace)
		case queuedEventNavigation:
			committed = true
			if ev.nav.URL != "" {
				committedURL = ev.nav.URL
			}
			c.emitNavigation(ev.nav)
		case queuedEventNavFailure:
			statusCode := 0
			if ev.navFailure.StatusCode != nil {
				statusCode = int(*ev.navFailure.StatusCode)
			} else if !ev.navFailure.IsOffline && strings.HasPrefix(ev.navFailure.Message, "No VML route registered") {
				statusCode = 404
			}
			failURL := ev.navFailure.URL
			if failURL == "" {
				failURL = rawURL
			}
			navErr = &HostNavigationError{
				URL:        failURL,
				StatusCode: statusCode,
				IsOffline:  ev.navFailure.IsOffline,
				Message:    ev.navFailure.Message,
			}
		}
	}

	if navErr != nil {
		c.handleNavigationFailure(tabID, tab, navErr)
		return navErr
	}
	if committed {
		c.mu.Lock()
		tab.sameDocURL = ""
		c.mu.Unlock()
		c.setConnectionState(tabID, tab, ConnectionState{Kind: ConnectionConnected, URL: committedURL})
	}
	return nil
}

func (c *mockHostCore) dispatchReactiveCommits(events []queuedHostEvent) {
	var pendingDiags []Diagnostic
	for _, ev := range events {
		switch ev.kind {
		case queuedEventConsole:
			if ev.hasDiag {
				pendingDiags = append(pendingDiags, ev.diag)
			}
		case queuedEventCommit:
			commit := ev.commit
			if len(pendingDiags) > 0 {
				commit.Diagnostics = append(commit.Diagnostics, pendingDiags...)
				pendingDiags = nil
			}
			c.emitCommit(commit)
		case queuedEventFontFace:
			c.emitFontFace(ev.fontFace)
		}
	}
}

func (c *mockHostCore) handleNavigationFailure(tabID TabID, tab *mockTabMeta, navErr *HostNavigationError) {
	c.emitNavigation(NavigationEvent{
		TabID:      tabID,
		Kind:       NavigationFailed,
		URL:        navErr.URL,
		StatusCode: navErr.StatusCode,
		Error:      navErr.Message,
		IsOffline:  navErr.IsOffline,
	})
	if navErr.IsOffline {
		c.setConnectionState(tabID, tab, ConnectionState{
			Kind:      ConnectionDisconnected,
			Reason:    navErr.Message,
			URL:       navErr.URL,
			IsOffline: true,
		})
	} else {
		c.setConnectionState(tabID, tab, ConnectionState{
			Kind:       ConnectionError,
			Reason:     navErr.Message,
			URL:        navErr.URL,
			StatusCode: navErr.StatusCode,
		})
	}
}

func (c *mockHostCore) emitCommit(commit RenderCommit) {
	for _, l := range snapshotListeners(&c.mu, c.commitListeners) {
		l.fn(commit)
	}
}

func (c *mockHostCore) emitNavigation(ev NavigationEvent) {
	for _, l := range snapshotListeners(&c.mu, c.navListeners) {
		l.fn(ev)
	}
}

func (c *mockHostCore) setConnectionState(tabID TabID, tab *mockTabMeta, state ConnectionState) {
	c.mu.Lock()
	tab.connectionState = state
	listeners := append([]listenerEntry[func(TabID, ConnectionState)](nil), c.connListeners...)
	c.mu.Unlock()
	for _, l := range listeners {
		l.fn(tabID, state)
	}
}

func (c *mockHostCore) emitDialogRequest(req DialogRequest) {
	for _, l := range snapshotListeners(&c.mu, c.dialogReqListeners) {
		l.fn(req)
	}
}

func (c *mockHostCore) emitInput(tabID TabID, ev InputEvent) {
	for _, l := range snapshotListeners(&c.mu, c.inputListeners) {
		l.fn(tabID, ev)
	}
}

func (c *mockHostCore) emitDialogResponse(resp DialogResponse) {
	for _, l := range snapshotListeners(&c.mu, c.dialogResListeners) {
		l.fn(resp)
	}
}

func (c *mockHostCore) emitConsole(ev ConsoleEvent) {
	for _, l := range snapshotListeners(&c.mu, c.consoleListeners) {
		l.fn(ev)
	}
}

func (c *mockHostCore) emitFontFace(ff FontFacePayload) {
	for _, l := range snapshotListeners(&c.mu, c.fontFaceListeners) {
		l.fn(ff)
	}
}

// MARK: - Query & Lookup Helpers

func (c *mockHostCore) lookupTab(tabID TabID) (*mockTabMeta, error) {
	c.mu.RLock()
	tab, ok := c.tabs[tabID]
	c.mu.RUnlock()
	if !ok {
		return nil, ErrTabNotFound
	}
	return tab, nil
}

func (c *mockHostCore) queryTabTreeLocked(ch craneHostPtr, tabID TabID) *SubtreeNode {
	if ch == nil {
		return nil
	}
	raw, st := craneHostQuery(ch, craneQueryTabTree, tabID)
	if st != 0 || len(raw) == 0 {
		return nil
	}
	wroot, err := newWireDecoder(raw).readSubtreeNode()
	if err != nil {
		return nil
	}
	return subtreeFromWire(wroot)
}

func (c *mockHostCore) queryTabHistory(tabID TabID) (wireTabHistory, bool) {
	ch, release := c.acquireHost()
	if ch == nil {
		return wireTabHistory{}, false
	}
	defer release()
	return c.queryTabHistoryLocked(ch, tabID)
}

func (c *mockHostCore) queryTabHistoryLocked(ch craneHostPtr, tabID TabID) (wireTabHistory, bool) {
	if ch == nil {
		return wireTabHistory{}, false
	}
	raw, st := craneHostQuery(ch, craneQueryTabHistory, tabID)
	if st != 0 || len(raw) == 0 {
		return wireTabHistory{}, false
	}
	h, err := newWireDecoder(raw).readTabHistory()
	return h, err == nil
}

func (c *mockHostCore) lookupStaticOrCachedVML(rawURL string, offline bool) string {
	keys := candidateLookupKeys(rawURL)
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !offline {
		for _, k := range keys {
			if v, ok := c.staticRoutes[k]; ok {
				return v
			}
		}
	}
	for _, k := range keys {
		if v, ok := c.pwaCachedRoutes[k]; ok {
			return v
		}
	}
	return ""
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

// MARK: - Go <-> Wire RenderOp & Event Translation

func opsNeedTreeSnapshot(ops []RenderOp) bool {
	for _, op := range ops {
		if _, ok := op.(InsertChildOp); ok {
			return true
		}
	}
	return false
}

func (c *mockHostCore) allocateSubtreeIDsLocked(ch craneHostPtr, tabID TabID, node *SubtreeNode) {
	if node == nil || ch == nil {
		return
	}
	var missing []*SubtreeNode
	stack := []*SubtreeNode{node}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur == nil {
			continue
		}
		if cur.ID == 0 {
			missing = append(missing, cur)
		}
		for i := len(cur.Children) - 1; i >= 0; i-- {
			if cur.Children[i] != nil {
				stack = append(stack, cur.Children[i])
			}
		}
	}
	if len(missing) == 0 {
		return
	}
	if base, ok := craneHostAllocateNodeIDs(ch, tabID, uint64(len(missing))); ok {
		for i, n := range missing {
			n.ID = base + NodeID(i)
		}
	}
}

func (c *mockHostCore) translateGoOpsToWireLocked(
	ch craneHostPtr,
	tabID TabID,
	tab *mockTabMeta,
	shadowTree *SubtreeNode,
	ops []RenderOp,
) ([]wireRenderOp, []RenderOp) {
	var wireOps []wireRenderOp
	var passthrough []RenderOp

	for _, op := range ops {
		switch o := op.(type) {
		case ReplaceRootOp:
			cloned := o.Root.Clone()
			c.allocateSubtreeIDsLocked(ch, tabID, cloned)
			c.mu.Lock()
			tab.detached = make(map[NodeID]*SubtreeNode)
			c.mu.Unlock()
			shadowTree = cloned.Clone()
			wireOps = append(wireOps, wireRenderOp{Tag: wireOpResetDocument, Root: subtreeToWire(cloned)})

		case CreateNodeOp:
			if o.Node != nil {
				cloned := o.Node.Clone()
				c.allocateSubtreeIDsLocked(ch, tabID, cloned)
				c.mu.Lock()
				tab.detached[cloned.ID] = cloned
				c.mu.Unlock()
				passthrough = append(passthrough, CreateNodeOp{Node: cloned.Clone()})
			}

		case InsertChildOp:
			if shadowTree == nil {
				continue
			}
			parent := shadowTree.FindByID(o.ParentID)
			if parent == nil {
				continue
			}
			child := c.resolveInsertChildLocked(ch, tabID, tab, shadowTree, parent, o)
			if child == nil {
				continue
			}
			insertPos := resolveInsertIndex(parent.Children, o)
			var prevSib *NodeID
			if insertPos > 0 && insertPos-1 < len(parent.Children) && parent.Children[insertPos-1] != nil {
				pid := parent.Children[insertPos-1].ID
				prevSib = &pid
			}
			wireOps = append(wireOps, wireRenderOp{
				Tag:               wireOpInsertSubtree,
				ParentID:          o.ParentID,
				PreviousSiblingID: prevSib,
				Node:              subtreeToWire(child),
			})
			shadowInsertChild(shadowTree, parent, child, insertPos)

		case RemoveNodeOp:
			c.mu.Lock()
			delete(tab.detached, o.NodeID)
			c.mu.Unlock()
			if shadowTree != nil {
				if shadowTree.ID == o.NodeID {
					shadowTree = nil
				} else {
					detachFromShadow(shadowTree, o.NodeID)
				}
			}
			wireOps = append(wireOps, wireRenderOp{Tag: wireOpRemoveNode, NodeID: o.NodeID})

		case SetAttributeOp:
			if c.mutateDetached(tab, o.NodeID, func(n *SubtreeNode) {
				if n.Attributes == nil {
					n.Attributes = make(map[string]string)
				}
				n.Attributes[o.Name] = o.Value
			}) {
				passthrough = append(passthrough, o)
				continue
			}
			wireOps = append(wireOps, wireRenderOp{Tag: wireOpSetAttribute, NodeID: o.NodeID, Name: o.Name, Value: o.Value})

		case RemoveAttributeOp:
			if c.mutateDetached(tab, o.NodeID, func(n *SubtreeNode) { delete(n.Attributes, o.Name) }) {
				passthrough = append(passthrough, o)
				continue
			}
			wireOps = append(wireOps, wireRenderOp{Tag: wireOpRemoveAttribute, NodeID: o.NodeID, Name: o.Name})

		case SetTextOp:
			if c.mutateDetached(tab, o.NodeID, func(n *SubtreeNode) { n.Text = o.Text }) {
				passthrough = append(passthrough, o)
				continue
			}
			wireOps = append(wireOps, wireRenderOp{Tag: wireOpSetText, NodeID: o.NodeID, Text: o.Text})

		case SetControlStateOp:
			if c.mutateDetached(tab, o.NodeID, func(n *SubtreeNode) { cp := o.State.Clone(); n.ControlState = &cp }) {
				passthrough = append(passthrough, o)
				continue
			}
			cp := o.State
			wireOps = append(wireOps, wireRenderOp{
				Tag:                      wireOpSetControlState,
				NodeID:                   o.NodeID,
				ControlState:             controlStateToWire(&cp),
				AcknowledgedEditRevision: o.AcknowledgedEditRevision,
			})

		case SetFocusOp:
			var focusID *NodeID
			if o.NodeID != 0 {
				id := o.NodeID
				focusID = &id
			}
			wireOps = append(wireOps, wireRenderOp{Tag: wireOpSetFocus, FocusNodeID: focusID})

		case SetInteractionStatesOp:
			if c.mutateDetached(tab, o.NodeID, func(n *SubtreeNode) { n.InteractionStates = o.States }) {
				passthrough = append(passthrough, o)
				continue
			}
			wireOps = append(wireOps, wireRenderOp{Tag: wireOpSetInteractionStates, NodeID: o.NodeID, InteractionStates: uint32(o.States)})

		case ClearStylesOp:
			wireOps = append(wireOps, wireRenderOp{Tag: wireOpSetResolvedStyles, NodeID: o.NodeID, HasResolvedStyles: false})

		case SetInternedStylesOp:
			indices := make([]uint32, len(o.Indices))
			for i, idx := range o.Indices {
				indices[i] = uint32(idx)
			}
			wireOps = append(wireOps, wireRenderOp{Tag: wireOpSetInternedStyles, NodeID: o.NodeID, StyleIndices: indices})

		case ScrollToOp:
			wireOps = append(wireOps, wireRenderOp{
				Tag:      wireOpScrollTo,
				NodeID:   o.NodeID,
				ScrollX:  o.X,
				ScrollY:  o.Y,
				Animated: o.Animated,
			})

		case ScrollIntoViewOp:
			wireOps = append(wireOps, wireRenderOp{
				Tag:          wireOpScrollIntoView,
				NodeID:       o.NodeID,
				ScrollAnchor: uint8(o.Anchor),
				Animated:     o.Animated,
			})
		}
	}
	return wireOps, passthrough
}

func (c *mockHostCore) resolveInsertChildLocked(ch craneHostPtr, tabID TabID, tab *mockTabMeta, shadowTree, parent *SubtreeNode, o InsertChildOp) *SubtreeNode {
	if o.Node != nil {
		child := o.Node.Clone()
		c.allocateSubtreeIDsLocked(ch, tabID, child)
		c.mu.Lock()
		delete(tab.detached, child.ID)
		c.mu.Unlock()
		return child
	}
	if o.ChildID == 0 {
		return nil
	}
	c.mu.Lock()
	staged, ok := tab.detached[o.ChildID]
	if ok {
		delete(tab.detached, o.ChildID)
	}
	c.mu.Unlock()
	if ok {
		return staged
	}
	if existing := shadowTree.FindByID(o.ChildID); existing != nil && existing.FindByID(parent.ID) == nil {
		return existing.Clone()
	}
	return nil
}

func (c *mockHostCore) mutateDetached(tab *mockTabMeta, id NodeID, fn func(*SubtreeNode)) bool {
	if id == 0 {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(tab.detached) == 0 {
		return false
	}
	if n, ok := tab.detached[id]; ok {
		fn(n)
		return true
	}
	for _, root := range tab.detached {
		if n := root.FindByID(id); n != nil {
			fn(n)
			return true
		}
	}
	return false
}

func resolveInsertIndex(children []*SubtreeNode, o InsertChildOp) int {
	switch {
	case o.BeforeID != 0:
		for i, ch := range children {
			if ch != nil && ch.ID == o.BeforeID {
				return i
			}
		}
	case o.AfterID != 0:
		for i, ch := range children {
			if ch != nil && ch.ID == o.AfterID {
				return i + 1
			}
		}
	case o.Index != nil:
		idx := *o.Index
		if idx < 0 {
			return 0
		}
		if idx > len(children) {
			return len(children)
		}
		return idx
	}
	return len(children)
}

func shadowInsertChild(root, parent, child *SubtreeNode, insertPos int) {
	if existing := root.FindByID(child.ID); existing != nil {
		if existing.FindByID(parent.ID) != nil {
			return
		}
		detachFromShadow(root, child.ID)
	}
	if insertPos < 0 {
		insertPos = 0
	}
	if insertPos > len(parent.Children) {
		insertPos = len(parent.Children)
	}
	parent.Children = append(parent.Children, nil)
	copy(parent.Children[insertPos+1:], parent.Children[insertPos:])
	parent.Children[insertPos] = child
}

func detachFromShadow(root *SubtreeNode, targetID NodeID) {
	if root == nil || targetID == 0 {
		return
	}
	stack := []*SubtreeNode{root}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for i, ch := range cur.Children {
			if ch == nil {
				continue
			}
			if ch.ID == targetID {
				cur.Children = append(cur.Children[:i], cur.Children[i+1:]...)
				return
			}
			stack = append(stack, ch)
		}
	}
}

func renderCommitFromWire(wc wireRenderCommit) RenderCommit {
	styleTable := append([]string(nil), wc.StyleTable...)
	indexByStmt := make(map[string]int, len(styleTable))
	for i, s := range styleTable {
		indexByStmt[s] = i
	}

	ops := make([]RenderOp, 0, len(wc.Ops))
	for _, wop := range wc.Ops {
		switch wop.Tag {
		case wireOpResetDocument:
			ops = append(ops, ReplaceRootOp{Root: subtreeFromWire(wop.Root)})
		case wireOpInsertSubtree:
			node := subtreeFromWire(wop.Node)
			if wop.PreviousSiblingID != nil {
				ops = append(ops, InsertChildOp{ParentID: wop.ParentID, AfterID: *wop.PreviousSiblingID, Node: node})
			} else {
				ops = append(ops, InsertChildOp{ParentID: wop.ParentID, Index: IntPtr(0), Node: node})
			}
		case wireOpRemoveNode:
			ops = append(ops, RemoveNodeOp{NodeID: wop.NodeID})
		case wireOpSetAttribute:
			ops = append(ops, SetAttributeOp{NodeID: wop.NodeID, Name: wop.Name, Value: wop.Value})
		case wireOpRemoveAttribute:
			ops = append(ops, RemoveAttributeOp{NodeID: wop.NodeID, Name: wop.Name})
		case wireOpSetText:
			ops = append(ops, SetTextOp{NodeID: wop.NodeID, Text: wop.Text})
		case wireOpSetControlState:
			if cs := controlStateFromWire(wop.ControlState); cs != nil {
				ops = append(ops, SetControlStateOp{
					NodeID:                   wop.NodeID,
					State:                    *cs,
					AcknowledgedEditRevision: wop.AcknowledgedEditRevision,
				})
			} else {
				ops = append(ops, SetControlStateOp{
					NodeID:                   wop.NodeID,
					AcknowledgedEditRevision: wop.AcknowledgedEditRevision,
				})
			}
		case wireOpSetFocus:
			var nid NodeID
			if wop.FocusNodeID != nil {
				nid = *wop.FocusNodeID
			}
			ops = append(ops, SetFocusOp{NodeID: nid})
		case wireOpSetInteractionStates:
			ops = append(ops, SetInteractionStatesOp{NodeID: wop.NodeID, States: InteractionStates(wop.InteractionStates)})
		case wireOpSetResolvedStyles:
			if !wop.HasResolvedStyles || len(wop.ResolvedStyles) == 0 {
				ops = append(ops, ClearStylesOp{NodeID: wop.NodeID})
			} else {
				indices := make([]int, len(wop.ResolvedStyles))
				for i, stmt := range wop.ResolvedStyles {
					idx, ok := indexByStmt[stmt]
					if !ok {
						idx = len(styleTable)
						styleTable = append(styleTable, stmt)
						indexByStmt[stmt] = idx
					}
					indices[i] = idx
				}
				ops = append(ops, SetInternedStylesOp{NodeID: wop.NodeID, Indices: indices})
			}
		case wireOpSetInternedStyles:
			if len(wop.StyleIndices) == 0 {
				ops = append(ops, ClearStylesOp{NodeID: wop.NodeID})
			} else {
				indices := make([]int, len(wop.StyleIndices))
				for i, idx := range wop.StyleIndices {
					indices[i] = int(idx)
				}
				ops = append(ops, SetInternedStylesOp{NodeID: wop.NodeID, Indices: indices})
			}
		case wireOpScrollTo:
			ops = append(ops, ScrollToOp{
				NodeID:   wop.NodeID,
				X:        wop.ScrollX,
				Y:        wop.ScrollY,
				Animated: wop.Animated,
			})
		case wireOpScrollIntoView:
			ops = append(ops, ScrollIntoViewOp{
				NodeID:   wop.NodeID,
				Anchor:   ScrollAnchor(wop.ScrollAnchor),
				Animated: wop.Animated,
			})
		}
	}
	return RenderCommit{TabID: wc.TabID, Revision: wc.Sequence, Ops: ops, StyleTable: styleTable}
}

func mergeCommitEvents(tabID TabID, events []queuedHostEvent) (RenderCommit, bool) {
	var commits []RenderCommit
	var diags []Diagnostic
	for _, ev := range events {
		switch ev.kind {
		case queuedEventConsole:
			if ev.hasDiag {
				diags = append(diags, ev.diag)
			}
		case queuedEventCommit:
			if ev.tabID == tabID || ev.commit.TabID == tabID {
				commits = append(commits, ev.commit)
			}
		}
	}
	if len(commits) == 0 {
		return RenderCommit{}, false
	}
	if len(commits) == 1 {
		out := commits[0]
		if len(diags) > 0 {
			out.Diagnostics = append(out.Diagnostics, diags...)
		}
		return out, true
	}

	merged := RenderCommit{TabID: tabID, Diagnostics: diags}
	indexByStmt := make(map[string]int)
	for _, c := range commits {
		if c.Revision > merged.Revision {
			merged.Revision = c.Revision
		}
		merged.Diagnostics = append(merged.Diagnostics, c.Diagnostics...)
		for _, op := range c.Ops {
			iso, ok := op.(SetInternedStylesOp)
			if !ok {
				merged.Ops = append(merged.Ops, op)
				continue
			}
			remapped := make([]int, 0, len(iso.Indices))
			for _, oldIdx := range iso.Indices {
				if oldIdx < 0 || oldIdx >= len(c.StyleTable) {
					continue
				}
				stmt := c.StyleTable[oldIdx]
				newIdx, exists := indexByStmt[stmt]
				if !exists {
					newIdx = len(merged.StyleTable)
					merged.StyleTable = append(merged.StyleTable, stmt)
					indexByStmt[stmt] = newIdx
				}
				remapped = append(remapped, newIdx)
			}
			merged.Ops = append(merged.Ops, SetInternedStylesOp{NodeID: iso.NodeID, Indices: remapped})
		}
	}
	return merged, true
}

func eventsHaveFailure(events []queuedHostEvent) bool {
	for _, ev := range events {
		if ev.kind == queuedEventNavFailure {
			return true
		}
	}
	return false
}

func presentationHintToWire(h PresentationHint) uint8 {
	switch h {
	case PresentationReplace:
		return wirePresentationReplace
	case PresentationModal, PresentationSheet:
		return wirePresentationSheet
	case PresentationFullScreenCover:
		return wirePresentationFullScreenCover
	case PresentationPopToRoot:
		return wirePresentationPopToRoot
	default:
		return wirePresentationPush
	}
}

func navigationEventFromWire(w wireNavigationEvent) NavigationEvent {
	kind := NavigationCommitted
	switch w.Kind {
	case 0:
		kind = NavigationCommitted
	case 1:
		kind = NavigationSameDocumentPush
	case 2:
		kind = NavigationSameDocumentReplace
	case 3:
		kind = NavigationSameDocumentTraverse
	}
	title := ""
	if w.Title != nil {
		title = *w.Title
	}
	hint := PresentationPush
	switch w.PresentationHint {
	case wirePresentationReplace:
		hint = PresentationReplace
	case wirePresentationSheet:
		hint = PresentationSheet
	case wirePresentationFullScreenCover:
		hint = PresentationFullScreenCover
	case wirePresentationPopToRoot:
		hint = PresentationPopToRoot
	}
	return NavigationEvent{
		TabID:            w.TabID,
		Kind:             kind,
		URL:              w.URL,
		Title:            title,
		PresentationHint: hint,
		EntryIndex:       int(w.EntryIndex),
	}
}

func dialogKindToWire(k DialogKind) uint8 {
	switch k {
	case DialogConfirm:
		return 1
	case DialogPrompt:
		return 2
	default:
		return 0
	}
}

func dialogRequestFromWire(w wireDialogRequest) DialogRequest {
	kind := DialogAlert
	switch w.Kind {
	case 1:
		kind = DialogConfirm
	case 2:
		kind = DialogPrompt
	}
	return DialogRequest{
		ID:           w.ID,
		TabID:        w.TabID,
		Kind:         kind,
		Message:      w.Message,
		DefaultValue: w.DefaultText,
	}
}

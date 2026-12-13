package fyrebubbletea

import (
	"math"
	"strconv"
	"strings"
	"sync"

	"dev.fyre.bubbletea/pkg/fyrebridge"
)

type historyLenProvider interface {
	HistoryLength(fyrebridge.TabID) int
}

type lifecycleStoreProvider interface {
	LifecycleTemplates() *fyrebridge.LifecycleTemplateStore
}

// TabSession holds the live reactive state for a single Fyre Bubble Tea tab.
type TabSession struct {
	ID    fyrebridge.TabID
	Store *Store

	mu                 sync.RWMutex
	currentURL         string
	title              string
	connectionState    fyrebridge.ConnectionState
	canGoBack          bool
	canGoForward       bool
	historyDepth       int
	activeDialog       *fyrebridge.DialogRequest
	dialogPromptValue  string
	scrollOffset       int
	focusableIDs       []fyrebridge.NodeID
	focusedNodeID      fyrebridge.NodeID
	selectedRows       map[fyrebridge.NodeID]int
	overlayActions     map[fyrebridge.NodeID]string
	activeOverlayTier  fyrebridge.LifecycleTemplateTier
	lastNavError       string
	lastNavStatusCode  int
	lastNavFailedURL   string
	lastNavIsOffline   bool
}

func newTabSession(id fyrebridge.TabID) *TabSession {
	return &TabSession{
		ID:           id,
		Store:        NewStore(),
		selectedRows: make(map[fyrebridge.NodeID]int),
		overlayActions: make(map[fyrebridge.NodeID]string),
		connectionState: fyrebridge.ConnectionState{
			Kind: fyrebridge.ConnectionDisconnected,
		},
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
// client profile synchronization, and Bubble Tea input dispatch.
type Engine struct {
	Host           fyrebridge.Host
	LifecycleStore *fyrebridge.LifecycleTemplateStore

	mu          sync.RWMutex
	profile     fyrebridge.ClientProfile
	tabs        map[fyrebridge.TabID]*TabSession
	activeTabID fyrebridge.TabID
	unsubs      []func()
}

// NewEngine constructs an Engine wired to host and publishes Bubble Tea dialect
// capabilities and the initial terminal ClientProfile.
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
		profile:        profile,
		tabs:           make(map[fyrebridge.TabID]*TabSession),
	}

	if host != nil {
		_ = host.SetDialectCapabilities(DialectCapabilities())
		_ = host.SyncClientProfile(profile)

		e.unsubs = append(e.unsubs,
			host.OnCommit(e.handleCommit),
			host.OnNavigation(e.handleNavigation),
			host.OnConnectionState(e.handleConnectionState),
			host.OnDialogRequest(e.handleDialogRequest),
			host.OnDialogResponse(e.handleDialogResponse),
		)
	}
	return e
}

// Close detaches all host event subscriptions.
func (e *Engine) Close() {
	e.mu.Lock()
	unsubs := e.unsubs
	e.unsubs = nil
	e.mu.Unlock()
	for _, fn := range unsubs {
		if fn != nil {
			fn()
		}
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
	delete(e.tabs, tabID)
	if e.activeTabID == tabID {
		e.activeTabID = 0
		for id := range e.tabs {
			e.activeTabID = id
			break
		}
	}
	e.mu.Unlock()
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

// Navigate navigates tabID to rawURL, resetting scroll offset on transition.
func (e *Engine) Navigate(tabID fyrebridge.TabID, rawURL string) error {
	if s := e.Session(tabID); s != nil {
		s.SetScrollOffset(0)
	}
	if e.Host == nil {
		return fyrebridge.ErrTabNotFound
	}
	return e.Host.Navigate(tabID, rawURL)
}

// GoBack navigates tabID backward one history entry.
func (e *Engine) GoBack(tabID fyrebridge.TabID) error {
	if s := e.Session(tabID); s != nil {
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
		s.SetScrollOffset(0)
	}
	if e.Host == nil {
		return fyrebridge.ErrTabNotFound
	}
	return e.Host.GoForward(tabID)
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

// DispatchInput dispatches an InputEvent to the underlying Host.
func (e *Engine) DispatchInput(tabID fyrebridge.TabID, event fyrebridge.InputEvent) error {
	if e.Host == nil {
		return fyrebridge.ErrTabNotFound
	}
	return e.Host.DispatchInput(tabID, event)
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

	case "button", "checkbox", "toggle", "radio", "tab", "link", "modal-close":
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

	case "slider", "stepper":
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
	if node == nil || node.InteractionStates.Has(fyrebridge.InteractionDisabled) {
		return nil
	}

	switch node.Tag {
	case "Checkbox", "Toggle":
		nextVal := true
		if node.ControlState != nil && node.ControlState.Kind == fyrebridge.ControlStateBool {
			nextVal = !node.ControlState.Bool
		} else if v, ok := node.Attr("checked"); ok {
			nextVal = !isTruthyAttr(v)
		}
		if err := e.DispatchInput(tabID, fyrebridge.EditControlEvent{
			NodeID: nodeID,
			State:  fyrebridge.BoolControlState(nextVal),
		}); err != nil {
			return err
		}
		return e.DispatchInput(tabID, fyrebridge.ActivateEvent{NodeID: nodeID})

	case "RadioItem":
		val, _ := node.Attr("value")
		if val == "" {
			val = strings.TrimSpace(node.TextContent())
		}
		parentID := s.Store.ParentID(nodeID)
		if parentID != 0 {
			if parent := s.Store.Node(parentID); parent != nil && parent.Tag == "RadioGroup" {
				_ = e.DispatchInput(tabID, fyrebridge.EditControlEvent{
					NodeID: parentID,
					State:  fyrebridge.SelectionControlState(val),
				})
			}
		}
		return e.DispatchInput(tabID, fyrebridge.ActivateEvent{NodeID: nodeID})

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
				_ = e.DispatchInput(tabID, fyrebridge.EditControlEvent{
					NodeID: parentID,
					State:  fyrebridge.SelectionControlState(val),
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
				_ = e.DispatchInput(tabID, fyrebridge.EditControlEvent{
					NodeID: parentID,
					State:  fyrebridge.SelectionControlState(val),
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
			_ = e.DispatchInput(tabID, fyrebridge.EditControlEvent{
				NodeID: nodeID,
				State:  fyrebridge.SelectionControlState(val),
			})
			return e.DispatchInput(tabID, fyrebridge.ActivateEvent{NodeID: item.ID})
		}
		return e.DispatchInput(tabID, fyrebridge.ActivateEvent{NodeID: nodeID})

	case "Slider", "Stepper":
		return e.AdjustFocusedRange(tabID, +1)

	case "Link":
		if href, ok := node.Attr("href"); ok && strings.TrimSpace(href) != "" {
			_ = e.DispatchInput(tabID, fyrebridge.ActivateEvent{NodeID: nodeID})
			return e.Navigate(tabID, strings.TrimSpace(href))
		}
		return e.DispatchInput(tabID, fyrebridge.ActivateEvent{NodeID: nodeID})

	default:
		return e.DispatchInput(tabID, fyrebridge.ActivateEvent{NodeID: nodeID})
	}
}

// IsFocusedTextInput reports whether the currently focused control in tabID is a TextInput.
func (e *Engine) IsFocusedTextInput(tabID fyrebridge.TabID) bool {
	s := e.Session(tabID)
	if s == nil {
		return false
	}
	n := s.Store.Node(s.FocusedNodeID())
	return n != nil && n.Tag == "TextInput" && !n.InteractionStates.Has(fyrebridge.InteractionDisabled)
}

// EditFocusedText applies a character insertion, backspace, or clear to a focused TextInput.
func (e *Engine) EditFocusedText(tabID fyrebridge.TabID, action string, text string) (bool, error) {
	s := e.Session(tabID)
	if s == nil {
		return false, fyrebridge.ErrTabNotFound
	}
	nodeID := s.FocusedNodeID()
	n := s.Store.Node(nodeID)
	if n == nil || n.Tag != "TextInput" || n.InteractionStates.Has(fyrebridge.InteractionDisabled) {
		return false, nil
	}

	cur := ""
	if n.ControlState != nil && n.ControlState.Kind == fyrebridge.ControlStateText {
		cur = n.ControlState.Text
	} else if v, ok := n.Attr("value"); ok {
		cur = v
	}

	next := cur
	switch action {
	case "insert":
		if text == "" {
			return false, nil
		}
		next = cur + text
	case "backspace":
		runes := []rune(cur)
		if len(runes) > 0 {
			next = string(runes[:len(runes)-1])
		}
	case "clear":
		next = ""
	default:
		return false, nil
	}

	if next == cur {
		return true, nil
	}
	err := e.DispatchInput(tabID, fyrebridge.EditControlEvent{
		NodeID: nodeID,
		State:  fyrebridge.TextControlState(next),
	})
	return true, err
}

// AdjustFocusedRange increments or decrements a focused Slider or Stepper by steps.
func (e *Engine) AdjustFocusedRange(tabID fyrebridge.TabID, steps int) error {
	s := e.Session(tabID)
	if s == nil {
		return fyrebridge.ErrTabNotFound
	}
	nodeID := s.FocusedNodeID()
	n := s.Store.Node(nodeID)
	if n == nil || (n.Tag != "Slider" && n.Tag != "Stepper") || n.InteractionStates.Has(fyrebridge.InteractionDisabled) {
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

	return e.DispatchInput(tabID, fyrebridge.EditControlEvent{
		NodeID: nodeID,
		State:  fyrebridge.NumberControlState(next, minPtr, maxPtr, stepPtr),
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
		_ = e.DispatchInput(tabID, fyrebridge.EditControlEvent{
			NodeID: nodeID,
			State:  fyrebridge.SelectionControlState(val),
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
	s.Store.ApplyCommit(commit)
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
	case fyrebridge.NavigationCommitted:
		s.currentURL = ev.URL
		if ev.Title != "" {
			s.title = ev.Title
		}
		s.canGoBack = ev.CanGoBack
		s.canGoForward = ev.CanGoForward
		if ev.EntryIndex >= 0 {
			if ev.PresentationHint == fyrebridge.PresentationPopToRoot {
				s.historyDepth = 1
			} else if ev.EntryIndex+1 > s.historyDepth {
				s.historyDepth = ev.EntryIndex + 1
			} else if ev.PresentationHint == fyrebridge.PresentationPush {
				s.historyDepth = ev.EntryIndex + 1
			}
		}
		s.lastNavError = ""
		s.lastNavStatusCode = 0
		s.lastNavFailedURL = ""
		s.lastNavIsOffline = false
		s.focusedNodeID = 0
		s.selectedRows = make(map[fyrebridge.NodeID]int)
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

package fyrebubbletea

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"charm.land/bubbles/v2/filepicker"
	tea "charm.land/bubbletea/v2"
)

const (
	// Canonical cross-client capability identifiers (client-spec v1.2.0 §8.2).
	ClipboardCapabilityID     = "fyre.clipboard"
	FilePickerCapabilityID    = "fyre.filePicker"
	ShareCapabilityID         = "fyre.share"
	HapticsCapabilityID       = "fyre.haptics"
	GeolocationCapabilityID   = "fyre.geolocation"
	MotionCapabilityID        = "fyre.motion"
	NotificationsCapabilityID = "fyre.notifications"
)

// CanonicalCapabilityIDs returns all 7 canonical client-spec v1.2.0 capability IDs.
func CanonicalCapabilityIDs() []string {
	return []string{
		ClipboardCapabilityID,
		FilePickerCapabilityID,
		ShareCapabilityID,
		HapticsCapabilityID,
		GeolocationCapabilityID,
		MotionCapabilityID,
		NotificationsCapabilityID,
	}
}

// IsCanonicalCapabilityID reports whether id is one of the 7 canonical Fyre capability IDs.
func IsCanonicalCapabilityID(id string) bool {
	switch strings.TrimSpace(id) {
	case ClipboardCapabilityID,
		FilePickerCapabilityID,
		ShareCapabilityID,
		HapticsCapabilityID,
		GeolocationCapabilityID,
		MotionCapabilityID,
		NotificationsCapabilityID:
		return true
	default:
		return false
	}
}

// truncateUTF8Bytes caps s to at most maxBytes bytes without splitting a multi-byte UTF-8 rune.
func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	n := maxBytes
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// TerminalCommandQueue is a thread-safe io.Writer adapter that collects terminal
// escape sequences (e.g. BEL `\x07`, OSC-9/777/99 notifications, OSC-52) and
// drains them as Bubble Tea v2 `tea.Raw` commands so escape output is always
// synchronized with Bubble Tea's alt-screen renderer.
type TerminalCommandQueue struct {
	mu      sync.Mutex
	pending []string
}

// NewTerminalCommandQueue constructs an empty TerminalCommandQueue.
func NewTerminalCommandQueue() *TerminalCommandQueue {
	return &TerminalCommandQueue{}
}

// Write appends p as a pending raw terminal escape sequence.
func (q *TerminalCommandQueue) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	q.mu.Lock()
	q.pending = append(q.pending, string(p))
	q.mu.Unlock()
	return len(p), nil
}

// Drain returns and clears all queued escape sequences.
func (q *TerminalCommandQueue) Drain() []string {
	if q == nil {
		return nil
	}
	q.mu.Lock()
	if len(q.pending) == 0 {
		q.mu.Unlock()
		return nil
	}
	out := q.pending
	q.pending = nil
	q.mu.Unlock()
	return out
}

// DrainCmd drains all queued escape sequences into a Bubble Tea v2 `tea.Cmd`
// emitting `tea.Raw` messages, or nil when nothing is queued.
func (q *TerminalCommandQueue) DrainCmd() tea.Cmd {
	seqs := q.Drain()
	if len(seqs) == 0 {
		return nil
	}
	if len(seqs) == 1 {
		return tea.Raw(seqs[0])
	}
	cmds := make([]tea.Cmd, len(seqs))
	for i, s := range seqs {
		cmds[i] = tea.Raw(s)
	}
	return tea.Batch(cmds...)
}

// Capability is a native terminal capability exposed to Fyre documents and JS
// via `crane_mock_host_register_capability_id` + `crane_mock_host_invoke_capability`.
type Capability interface {
	ID() string
	Invoke(method string, payloadJSON string) (string, error)
}

// ClipboardCapability abstracts clipboard read/write operations.
type ClipboardCapability interface {
	Capability
	WriteText(text string) (string, error)
	ReadText() string
}

// HapticsCapability abstracts terminal tactile/visual feedback.
type HapticsCapability interface {
	Capability
	Trigger(style string) error
	VisualFlashActive() bool
	ConsumeVisualFlash() bool
}

// NotificationCapability abstracts terminal OSC desktop notifications.
type NotificationCapability interface {
	Capability
	Notify(title, body, protocol string) (string, error)
}

// FilePickerCapability abstracts user-initiated TUI file selection.
type FilePickerCapability interface {
	Capability
	Select(path string) (string, error)
	View() string
}

// MARK: - 1. OSC52Clipboard (`fyre.clipboard`)

// OSC52Clipboard implements terminal clipboard integration via OSC-52 escape
// sequences (`\x1b]52;c;<base64>\x07`) alongside an in-memory buffer for tests
// and terminals that disallow OSC-52 reads.
type OSC52Clipboard struct {
	mu       sync.RWMutex
	buffer   string
	hasValue bool
	lastSeq  string
	writer   io.Writer
	maxBytes int
}

// NewOSC52Clipboard creates an OSC52Clipboard optionally writing escape sequences to w.
func NewOSC52Clipboard(w io.Writer) *OSC52Clipboard {
	return &OSC52Clipboard{
		writer:   w,
		maxBytes: 100 * 1024, // 100 KiB terminal OSC-52 safety cap
	}
}

// ID returns the canonical capability ID "fyre.clipboard".
func (c *OSC52Clipboard) ID() string { return ClipboardCapabilityID }

// SetWriter sets or clears the output writer receiving OSC-52 escape sequences.
func (c *OSC52Clipboard) SetWriter(w io.Writer) {
	c.mu.Lock()
	c.writer = w
	c.mu.Unlock()
}

// HasWriter reports whether an output writer is attached to emit OSC-52 bytes.
func (c *OSC52Clipboard) HasWriter() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.writer != nil
}

// OSC52Sequence returns the OSC-52 escape sequence encoding text for the system clipboard.
func OSC52Sequence(text string) string {
	encoded := base64.StdEncoding.EncodeToString([]byte(text))
	return "\x1b]52;c;" + encoded + "\x07"
}

// WriteText stores text in the in-memory buffer and emits an OSC-52 sequence.
func (c *OSC52Clipboard) WriteText(text string) (string, error) {
	if c.maxBytes > 0 && len(text) > c.maxBytes {
		text = truncateUTF8Bytes(text, c.maxBytes)
	}
	seq := OSC52Sequence(text)
	c.mu.Lock()
	c.buffer = text
	c.hasValue = true
	c.lastSeq = seq
	w := c.writer
	c.mu.Unlock()

	if w != nil {
		if _, err := io.WriteString(w, seq); err != nil {
			return seq, err
		}
	}
	return seq, nil
}

// ReadText returns the current in-memory clipboard buffer.
func (c *OSC52Clipboard) ReadText() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.buffer
}

// LastSequence returns the most recently emitted OSC-52 escape sequence.
func (c *OSC52Clipboard) LastSequence() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.lastSeq
}

// Invoke handles canonical `fyre.clipboard` methods: "read", "write", and "clear".
func (c *OSC52Clipboard) Invoke(method string, payloadJSON string) (string, error) {
	switch strings.TrimSpace(method) {
	case "write":
		var req struct {
			Text *string `json:"text"`
		}
		if strings.TrimSpace(payloadJSON) == "" {
			return "", fmt.Errorf("%s.write: missing required \"text\" field", ClipboardCapabilityID)
		}
		if err := json.Unmarshal([]byte(payloadJSON), &req); err != nil {
			return "", fmt.Errorf("%s.write: invalid JSON payload: %w", ClipboardCapabilityID, err)
		}
		if req.Text == nil {
			return "", fmt.Errorf("%s.write: missing required \"text\" string field", ClipboardCapabilityID)
		}
		seq, err := c.WriteText(*req.Text)
		if err != nil {
			return "", err
		}
		out, _ := json.Marshal(map[string]any{
			"ok":       true,
			"bytes":    len(*req.Text),
			"sequence": seq,
			"emitted":  c.HasWriter(),
		})
		return string(out), nil

	case "read":
		if strings.TrimSpace(payloadJSON) != "" {
			var obj map[string]any
			if err := json.Unmarshal([]byte(payloadJSON), &obj); err != nil {
				return "", fmt.Errorf("%s.read: invalid JSON payload: %w", ClipboardCapabilityID, err)
			}
		}
		c.mu.RLock()
		hasVal := c.hasValue
		val := c.buffer
		c.mu.RUnlock()
		var textVal any
		if hasVal {
			textVal = val
		} else {
			textVal = nil
		}
		out, _ := json.Marshal(map[string]any{
			"text": textVal,
		})
		return string(out), nil

	case "clear":
		c.mu.Lock()
		c.buffer = ""
		c.hasValue = false
		c.mu.Unlock()
		return `{"ok":true}`, nil

	default:
		return "", fmt.Errorf("%s: unknown method %q", ClipboardCapabilityID, method)
	}
}

// MARK: - 2. BellHaptics (`fyre.haptics`)

var allowedHapticStyles = map[string]bool{
	"light":     true,
	"medium":    true,
	"heavy":     true,
	"selection": true,
	"success":   true,
	"warning":   true,
	"error":     true,
}

// BellHaptics implements terminal haptic feedback via ASCII BEL (`\x07`) and an
// inspectable visual flash flag for silent/visual-bell terminal modes.
type BellHaptics struct {
	mu          sync.Mutex
	writer      io.Writer
	visualFlash bool
	bellCount   int
	lastStyle   string
}

// NewBellHaptics creates a BellHaptics capability optionally writing `\x07` to w.
func NewBellHaptics(w io.Writer) *BellHaptics {
	return &BellHaptics{writer: w}
}

// ID returns the canonical capability ID "fyre.haptics".
func (h *BellHaptics) ID() string { return HapticsCapabilityID }

// SetWriter sets or clears the output writer receiving BEL (`\x07`) bytes.
func (h *BellHaptics) SetWriter(w io.Writer) {
	h.mu.Lock()
	h.writer = w
	h.mu.Unlock()
}

// HasWriter reports whether an output writer is attached to emit BEL (`\x07`) bytes.
func (h *BellHaptics) HasWriter() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.writer != nil
}

// Trigger emits BEL (`\x07`) if a writer is configured and activates VisualFlash.
func (h *BellHaptics) Trigger(style string) error {
	style = strings.ToLower(strings.TrimSpace(style))
	if style == "" {
		style = "light"
	}
	if !allowedHapticStyles[style] {
		return fmt.Errorf("%s: unsupported style %q", HapticsCapabilityID, style)
	}
	h.mu.Lock()
	h.bellCount++
	h.visualFlash = true
	h.lastStyle = style
	w := h.writer
	h.mu.Unlock()

	if w != nil {
		if _, err := io.WriteString(w, "\x07"); err != nil {
			return err
		}
	}
	return nil
}

// VisualFlashActive reports whether a visual flash indicator is pending.
func (h *BellHaptics) VisualFlashActive() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.visualFlash
}

// ConsumeVisualFlash returns the visual flash flag and resets it to false.
func (h *BellHaptics) ConsumeVisualFlash() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	was := h.visualFlash
	h.visualFlash = false
	return was
}

// BellCount returns the total number of haptic triggers recorded.
func (h *BellHaptics) BellCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.bellCount
}

// LastStyle returns the most recently triggered haptic style.
func (h *BellHaptics) LastStyle() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.lastStyle
}

// Invoke handles canonical `fyre.haptics` method "trigger".
func (h *BellHaptics) Invoke(method string, payloadJSON string) (string, error) {
	if strings.TrimSpace(method) != "trigger" {
		return "", fmt.Errorf("%s: unknown method %q", HapticsCapabilityID, method)
	}
	if strings.TrimSpace(payloadJSON) == "" {
		return "", fmt.Errorf("%s.trigger: missing required \"style\" field", HapticsCapabilityID)
	}
	var req struct {
		Style *string `json:"style"`
	}
	if err := json.Unmarshal([]byte(payloadJSON), &req); err != nil {
		return "", fmt.Errorf("%s.trigger: invalid JSON payload: %w", HapticsCapabilityID, err)
	}
	if req.Style == nil || !allowedHapticStyles[strings.TrimSpace(*req.Style)] {
		return "", fmt.Errorf("%s.trigger: invalid or missing haptic style", HapticsCapabilityID)
	}
	style := strings.TrimSpace(*req.Style)
	if err := h.Trigger(style); err != nil {
		return "", err
	}
	out, _ := json.Marshal(map[string]any{
		"ok":          true,
		"style":       style,
		"visualFlash": true,
		"bellCount":   h.BellCount(),
	})
	return string(out), nil
}

// MARK: - 3. OSCNotifications (`fyre.notifications`)

// SentNotification records a terminal notification emitted by OSCNotifications.
type SentNotification struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Body     string `json:"body"`
	Protocol string `json:"protocol"`
	Sequence string `json:"sequence"`
}

// OSCNotifications emits desktop notifications using terminal OSC escape
// sequences: OSC-9 (iTerm2/ConEmu), OSC-777 (rxvt/VTE/WezTerm), and OSC-99 (Kitty).
type OSCNotifications struct {
	mu              sync.RWMutex
	writer          io.Writer
	defaultProtocol string
	history         []SentNotification
	seqCounter      atomic.Uint64
}

// NewOSCNotifications creates an OSCNotifications capability defaulting to "osc777".
func NewOSCNotifications(w io.Writer) *OSCNotifications {
	return &OSCNotifications{
		writer:          w,
		defaultProtocol: "osc777",
	}
}

// ID returns the canonical capability ID "fyre.notifications".
func (n *OSCNotifications) ID() string { return NotificationsCapabilityID }

// SetWriter sets or clears the output writer receiving OSC notification sequences.
func (n *OSCNotifications) SetWriter(w io.Writer) {
	n.mu.Lock()
	n.writer = w
	n.mu.Unlock()
}

// HasWriter reports whether an output writer is attached to emit OSC notification bytes.
func (n *OSCNotifications) HasWriter() bool {
	n.mu.RLock()
	defer n.mu.RUnlock()
	return n.writer != nil
}

// FormatOSCNotification builds an OSC-9, OSC-777, or OSC-99 escape sequence with
// all C0/C1 control sequences, ESC/BEL/ST bytes, newlines, and OSC delimiters sanitized.
func FormatOSCNotification(title, body, protocol string) string {
	clean := func(s string) string {
		s = SanitizeTerminalText(s, true)
		s = strings.ReplaceAll(s, ";", ":")
		return strings.TrimSpace(s)
	}
	t := clean(title)
	b := clean(body)
	switch strings.ToLower(strings.TrimSpace(protocol)) {
	case "osc9", "9":
		msg := t
		if b != "" {
			if msg != "" {
				msg += ": " + b
			} else {
				msg = b
			}
		}
		return "\x1b]9;" + msg + "\x07"
	case "osc99", "99", "kitty":
		if t != "" && b != "" {
			return fmt.Sprintf("\x1b]99;i=1:d=0:p=title;%s\x1b\\\x1b]99;i=1:d=1:p=body;%s\x1b\\", t, b)
		}
		msg := t
		if msg == "" {
			msg = b
		}
		return fmt.Sprintf("\x1b]99;i=1:d=1;%s\x1b\\", msg)
	default: // osc777
		return fmt.Sprintf("\x1b]777;notify;%s;%s\x07", t, b)
	}
}

// Notify emits and records a terminal notification.
func (n *OSCNotifications) Notify(title, body, protocol string) (string, error) {
	id := fmt.Sprintf("notif-%d", n.seqCounter.Add(1))
	return n.notifyWithID(id, title, body, protocol)
}

func (n *OSCNotifications) notifyWithID(id, title, body, protocol string) (string, error) {
	n.mu.RLock()
	defProto := n.defaultProtocol
	n.mu.RUnlock()
	if strings.TrimSpace(protocol) == "" {
		protocol = defProto
	}
	seq := FormatOSCNotification(title, body, protocol)
	rec := SentNotification{
		ID:       id,
		Title:    SanitizeTerminalText(title, true),
		Body:     SanitizeTerminalText(body, true),
		Protocol: strings.ToLower(strings.TrimSpace(protocol)),
		Sequence: seq,
	}

	n.mu.Lock()
	n.history = append(n.history, rec)
	if len(n.history) > 64 {
		n.history = n.history[len(n.history)-64:]
	}
	w := n.writer
	n.mu.Unlock()

	if w != nil {
		if _, err := io.WriteString(w, seq); err != nil {
			return seq, err
		}
	}
	return seq, nil
}

// History returns a snapshot of emitted notifications.
func (n *OSCNotifications) History() []SentNotification {
	n.mu.RLock()
	defer n.mu.RUnlock()
	out := make([]SentNotification, len(n.history))
	copy(out, n.history)
	return out
}

// Invoke handles canonical `fyre.notifications` methods: "requestPermission", "post", and "history".
func (n *OSCNotifications) Invoke(method string, payloadJSON string) (string, error) {
	switch strings.TrimSpace(method) {
	case "requestPermission":
		if strings.TrimSpace(payloadJSON) != "" {
			var obj map[string]any
			if err := json.Unmarshal([]byte(payloadJSON), &obj); err != nil {
				return "", fmt.Errorf("%s.requestPermission: invalid JSON: %w", NotificationsCapabilityID, err)
			}
		}
		// Terminal OSC notifications require zero OS permissions (SPEC §8.2 TUI exception).
		return `{"status":"granted"}`, nil

	case "post":
		if strings.TrimSpace(payloadJSON) == "" {
			return "", fmt.Errorf("%s.post: missing required \"title\" field", NotificationsCapabilityID)
		}
		var req struct {
			ID       string  `json:"id"`
			Title    *string `json:"title"`
			Body     string  `json:"body"`
			Protocol string  `json:"protocol"`
		}
		if err := json.Unmarshal([]byte(payloadJSON), &req); err != nil {
			return "", fmt.Errorf("%s.post: invalid JSON: %w", NotificationsCapabilityID, err)
		}
		if req.Title == nil || strings.TrimSpace(*req.Title) == "" {
			return "", fmt.Errorf("%s.post: missing required non-empty \"title\" field", NotificationsCapabilityID)
		}
		notifID := strings.TrimSpace(req.ID)
		if notifID == "" {
			notifID = fmt.Sprintf("notif-%d", n.seqCounter.Add(1))
		}
		seq, err := n.notifyWithID(notifID, *req.Title, req.Body, req.Protocol)
		if err != nil {
			return "", err
		}
		out, _ := json.Marshal(map[string]any{
			"delivered": true,
			"id":        notifID,
			"sequence":  seq,
		})
		return string(out), nil

	case "history":
		out, _ := json.Marshal(map[string]any{
			"notifications": n.History(),
		})
		return string(out), nil

	default:
		return "", fmt.Errorf("%s: unknown method %q", NotificationsCapabilityID, method)
	}
}

// MARK: - 4. TUIFilePicker (`fyre.filePicker`)

// FileEntry describes a file or directory entry displayed inside the interactive TUI modal.
type FileEntry struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	IsDir bool   `json:"isDir"`
	Size  int64  `json:"size"`
}

// PickedFile describes a user-selected file returned by `fyre.filePicker.pick`.
type PickedFile struct {
	Name     string `json:"name"`
	URI      string `json:"uri"`
	MIMEType string `json:"mimeType,omitempty"`
	Size     int64  `json:"size,omitempty"`
}

// FilePickHandler handles a user-initiated `fyre.filePicker.pick` gesture when wired.
type FilePickHandler func(accept []string, multiple bool) (files []PickedFile, cancelled bool, err error)

// TUIFilePicker provides an interactive, strictly user-initiated terminal file
// browser backed by `charm.land/bubbles/v2/filepicker`. Arbitrary server-driven
// directory enumeration (`list`, `listDirectory`, `readdir`, `scan`) is forbidden.
type TUIFilePicker struct {
	mu              sync.Mutex
	model           filepicker.Model
	currentDir      string
	allowedTypes    []string
	showHidden      bool
	selectedPath    string
	queuedSelection []PickedFile
	entries         []FileEntry
	cursor          int
	open            bool
	title           string
	cancelled       bool
	onSelect        func(path string)
	onCancel        func()
	pickHandler     FilePickHandler
}

// NewTUIFilePicker creates a TUIFilePicker initialized to initialDir (or os.Getwd()).
func NewTUIFilePicker(initialDir string) *TUIFilePicker {
	if strings.TrimSpace(initialDir) == "" {
		if wd, err := os.Getwd(); err == nil {
			initialDir = wd
		} else {
			initialDir = "."
		}
	}
	fp := filepicker.New()
	fp.CurrentDirectory = initialDir
	fp.ShowHidden = false
	fp.DirAllowed = true
	fp.FileAllowed = true
	fp.SetHeight(12)

	p := &TUIFilePicker{
		model:      fp,
		currentDir: initialDir,
		title:      "Select File",
	}
	_ = p.refreshDir(initialDir)
	return p
}

// ID returns the canonical capability ID "fyre.filePicker".
func (p *TUIFilePicker) ID() string { return FilePickerCapabilityID }

// SetCallbacks registers optional callbacks fired when the user confirms a file
// or cancels the interactive TUI file picker modal.
func (p *TUIFilePicker) SetCallbacks(onSelect func(path string), onCancel func()) {
	p.mu.Lock()
	p.onSelect = onSelect
	p.onCancel = onCancel
	p.mu.Unlock()
}

// SetPickHandler installs a handler invoked on `fyre.filePicker.pick` (for tests or
// custom user-initiated pickers).
func (p *TUIFilePicker) SetPickHandler(fn FilePickHandler) {
	p.mu.Lock()
	p.pickHandler = fn
	p.mu.Unlock()
}

// QueueUserSelection stages user-confirmed file(s) to be returned by the next
// `fyre.filePicker.pick` invocation.
func (p *TUIFilePicker) QueueUserSelection(paths ...string) error {
	picked := make([]PickedFile, 0, len(paths))
	for _, raw := range paths {
		pf, err := buildPickedFile(raw)
		if err != nil {
			return err
		}
		picked = append(picked, pf)
	}
	p.mu.Lock()
	p.queuedSelection = picked
	p.mu.Unlock()
	return nil
}

// Open activates the interactive user-driven TUI file picker modal at dir.
func (p *TUIFilePicker) Open(dir string) error {
	if err := p.refreshDir(dir); err != nil {
		return err
	}
	p.mu.Lock()
	p.open = true
	p.cancelled = false
	p.cursor = 0
	p.mu.Unlock()
	return nil
}

// Close dismisses the interactive TUI file picker modal without selecting a file.
func (p *TUIFilePicker) Close() {
	p.mu.Lock()
	wasOpen := p.open
	p.open = false
	p.cancelled = true
	cb := p.onCancel
	p.mu.Unlock()
	if wasOpen && cb != nil {
		cb()
	}
}

// IsOpen reports whether the interactive TUI file picker modal is currently visible.
func (p *TUIFilePicker) IsOpen() bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.open
}

// Title returns the modal header title.
func (p *TUIFilePicker) Title() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if strings.TrimSpace(p.title) == "" {
		return "Select File"
	}
	return p.title
}

// CurrentDir returns the currently displayed directory path.
func (p *TUIFilePicker) CurrentDir() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.currentDir
}

// Cursor returns the currently highlighted entry index.
func (p *TUIFilePicker) Cursor() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cursor
}

// Entries returns a snapshot of the current directory entries for interactive TUI rendering.
func (p *TUIFilePicker) Entries() []FileEntry {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]FileEntry, len(p.entries))
	copy(out, p.entries)
	return out
}

// ParentDir navigates the interactive file picker up one directory level.
func (p *TUIFilePicker) ParentDir() error {
	p.mu.Lock()
	cur := p.currentDir
	p.mu.Unlock()
	parent := filepath.Dir(cur)
	if parent == "" || parent == cur {
		return nil
	}
	return p.refreshDir(parent)
}

// ActivateCursor enters the highlighted directory or selects the highlighted file
// (closing the modal and invoking onSelect).
func (p *TUIFilePicker) ActivateCursor() (string, bool, error) {
	p.mu.Lock()
	if len(p.entries) == 0 || p.cursor < 0 || p.cursor >= len(p.entries) {
		p.mu.Unlock()
		return "", false, nil
	}
	ent := p.entries[p.cursor]
	p.mu.Unlock()

	if ent.IsDir {
		return "", false, p.refreshDir(ent.Path)
	}
	abs, err := p.Select(ent.Path)
	if err != nil {
		return "", false, err
	}
	pf, _ := buildPickedFile(abs)
	p.mu.Lock()
	p.open = false
	p.cancelled = false
	if pf.URI != "" {
		p.queuedSelection = []PickedFile{pf}
	}
	cb := p.onSelect
	p.mu.Unlock()
	if cb != nil {
		cb(abs)
	}
	return abs, true, nil
}

// SelectIndex sets the cursor to idx and activates that entry (for mouse clicks).
func (p *TUIFilePicker) SelectIndex(idx int) (string, bool, error) {
	p.mu.Lock()
	if idx < 0 || idx >= len(p.entries) {
		p.mu.Unlock()
		return "", false, nil
	}
	p.cursor = idx
	p.mu.Unlock()
	return p.ActivateCursor()
}

// Model returns a copy of the underlying Bubbles v2 filepicker.Model for embedding
// inside interactive Bubble Tea programs.
func (p *TUIFilePicker) Model() filepicker.Model {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.model
}

// SetAllowedTypes restricts selectable file extensions (e.g. ".vml", ".vss").
func (p *TUIFilePicker) SetAllowedTypes(exts []string) {
	p.mu.Lock()
	p.allowedTypes = append([]string(nil), exts...)
	p.model.AllowedTypes = append([]string(nil), exts...)
	p.mu.Unlock()
}

func (p *TUIFilePicker) refreshDir(dir string) error {
	p.mu.Lock()
	if strings.TrimSpace(dir) == "" {
		dir = p.currentDir
	}
	showHidden := p.showHidden
	allowed := append([]string(nil), p.allowedTypes...)
	p.mu.Unlock()

	absDir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	dirEntries, err := os.ReadDir(absDir)
	if err != nil {
		return err
	}

	entries := make([]FileEntry, 0, len(dirEntries))
	for _, de := range dirEntries {
		name := de.Name()
		if !showHidden && strings.HasPrefix(name, ".") {
			continue
		}
		isDir := de.IsDir()
		if !isDir && len(allowed) > 0 && !matchesAllowedExt(name, allowed) {
			continue
		}
		var sz int64
		if info, err := de.Info(); err == nil {
			sz = info.Size()
		}
		entries = append(entries, FileEntry{
			Name:  name,
			Path:  filepath.Join(absDir, name),
			IsDir: isDir,
			Size:  sz,
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})

	p.mu.Lock()
	p.currentDir = absDir
	p.model.CurrentDirectory = absDir
	p.entries = entries
	if p.cursor >= len(entries) {
		p.cursor = 0
	}
	p.mu.Unlock()
	return nil
}

// Select validates and records a user-chosen file or directory path.
func (p *TUIFilePicker) Select(target string) (string, error) {
	if strings.TrimSpace(target) == "" {
		return "", fmt.Errorf("%s: empty path", FilePickerCapabilityID)
	}
	p.mu.Lock()
	base := p.currentDir
	allowed := append([]string(nil), p.allowedTypes...)
	p.mu.Unlock()

	resolved := target
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Join(base, resolved)
	}
	abs, err := filepath.Abs(resolved)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if !info.IsDir() && len(allowed) > 0 && !matchesAllowedExt(info.Name(), allowed) {
		return "", fmt.Errorf("%s: file %q does not match allowed types %v", FilePickerCapabilityID, info.Name(), allowed)
	}

	p.mu.Lock()
	p.selectedPath = abs
	p.model.Path = abs
	p.mu.Unlock()
	return abs, nil
}

// SelectedPath returns the most recently selected file path.
func (p *TUIFilePicker) SelectedPath() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.selectedPath
}

// MoveCursor moves the interactive browser highlight up or down by delta.
func (p *TUIFilePicker) MoveCursor(delta int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.entries) == 0 {
		p.cursor = 0
		return
	}
	p.cursor += delta
	if p.cursor < 0 {
		p.cursor = 0
	}
	if p.cursor >= len(p.entries) {
		p.cursor = len(p.entries) - 1
	}
}

// View renders a crisp TUI directory listing view for interactive user browsing.
func (p *TUIFilePicker) View() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var sb strings.Builder
	fmt.Fprintf(&sb, "File Picker: %s\n", SanitizeTerminalText(p.currentDir, true))
	if len(p.entries) == 0 {
		sb.WriteString("  (empty directory)")
		return sb.String()
	}
	limit := len(p.entries)
	if limit > 12 {
		limit = 12
	}
	for i := 0; i < limit; i++ {
		e := p.entries[i]
		marker := "  "
		if i == p.cursor {
			marker = "▸ "
		}
		suffix := ""
		if e.IsDir {
			suffix = "/"
		}
		fmt.Fprintf(&sb, "%s%s%s\n", marker, SanitizeTerminalText(e.Name, true), suffix)
	}
	return strings.TrimRight(sb.String(), "\n")
}

// Invoke handles the canonical `fyre.filePicker` JSON capability contract.
// Only user-initiated `"pick"` is permitted; arbitrary directory enumeration
// methods (`list`, `listDirectory`, `readdir`, `scan`, `navigate`) are strictly forbidden.
func (p *TUIFilePicker) Invoke(method string, payloadJSON string) (string, error) {
	m := strings.TrimSpace(method)
	switch strings.ToLower(m) {
	case "list", "listdirectory", "readdir", "scan", "navigate", "ls", "dir":
		return "", fmt.Errorf("%s: method %q forbidden: user-initiated pick only", FilePickerCapabilityID, method)
	}
	if m != "pick" {
		return "", fmt.Errorf("%s: unknown method %q", FilePickerCapabilityID, method)
	}

	var req struct {
		Accept   []string `json:"accept"`
		Multiple bool     `json:"multiple"`
	}
	if strings.TrimSpace(payloadJSON) != "" {
		if err := json.Unmarshal([]byte(payloadJSON), &req); err != nil {
			return "", fmt.Errorf("%s.pick: invalid JSON: %w", FilePickerCapabilityID, err)
		}
	}

	// Filter optional extension hints for interactive UI without exposing directory entries.
	if len(req.Accept) > 0 {
		exts := make([]string, 0, len(req.Accept))
		for _, a := range req.Accept {
			a = strings.TrimSpace(a)
			if strings.HasPrefix(a, ".") {
				exts = append(exts, a)
			}
		}
		if len(exts) > 0 {
			p.SetAllowedTypes(exts)
		}
	}

	p.mu.Lock()
	handler := p.pickHandler
	queued := p.queuedSelection
	p.queuedSelection = nil
	p.mu.Unlock()

	if handler != nil {
		files, cancelled, err := handler(req.Accept, req.Multiple)
		if err != nil {
			return "", err
		}
		if files == nil {
			files = []PickedFile{}
		}
		if !req.Multiple && len(files) > 1 {
			files = files[:1]
		}
		out, _ := json.Marshal(map[string]any{
			"files":     files,
			"cancelled": cancelled,
		})
		return string(out), nil
	}

	if len(queued) > 0 {
		if !req.Multiple && len(queued) > 1 {
			queued = queued[:1]
		}
		out, _ := json.Marshal(map[string]any{
			"files":     queued,
			"cancelled": false,
		})
		return string(out), nil
	}

	// Without a confirmed user gesture, never leak filesystem contents.
	out, _ := json.Marshal(map[string]any{
		"files":     []PickedFile{},
		"cancelled": true,
	})
	return string(out), nil
}

func buildPickedFile(target string) (PickedFile, error) {
	abs, err := filepath.Abs(target)
	if err != nil {
		return PickedFile{}, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return PickedFile{}, err
	}
	if info.IsDir() {
		return PickedFile{}, fmt.Errorf("%s: cannot pick directory %q", FilePickerCapabilityID, abs)
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(abs)}
	mt := mime.TypeByExtension(filepath.Ext(info.Name()))
	return PickedFile{
		Name:     info.Name(),
		URI:      u.String(),
		MIMEType: mt,
		Size:     info.Size(),
	}, nil
}

func matchesAllowedExt(name string, allowed []string) bool {
	lower := strings.ToLower(name)
	for _, ext := range allowed {
		e := strings.ToLower(strings.TrimSpace(ext))
		if e == "" {
			continue
		}
		if !strings.HasPrefix(e, ".") {
			e = "." + e
		}
		if strings.HasSuffix(lower, e) {
			return true
		}
	}
	return false
}

// MARK: - 5. TUIShare (`fyre.share`)

// SharePayload is the canonical request schema for `fyre.share.share`.
type SharePayload struct {
	Title string `json:"title,omitempty"`
	Text  string `json:"text,omitempty"`
	URL   string `json:"url,omitempty"`
}

// ShareHandler handles a validated `fyre.share.share` invocation.
type ShareHandler func(payload SharePayload) (shared bool, cancelled bool, err error)

// TUIShare implements the canonical `fyre.share` capability, enforcing strict
// http/https URL validation (rejecting `file://`, `javascript:`, `data:`, etc.).
type TUIShare struct {
	mu      sync.Mutex
	handler ShareHandler
}

// NewTUIShare creates a TUIShare capability.
func NewTUIShare(handler ShareHandler) *TUIShare {
	return &TUIShare{handler: handler}
}

// ID returns the canonical capability ID "fyre.share".
func (s *TUIShare) ID() string { return ShareCapabilityID }

// SetHandler sets an optional share handler.
func (s *TUIShare) SetHandler(fn ShareHandler) {
	s.mu.Lock()
	s.handler = fn
	s.mu.Unlock()
}

// Invoke handles canonical `fyre.share` method "share".
func (s *TUIShare) Invoke(method string, payloadJSON string) (string, error) {
	if strings.TrimSpace(method) != "share" {
		return "", fmt.Errorf("%s: unknown method %q", ShareCapabilityID, method)
	}
	var req SharePayload
	if strings.TrimSpace(payloadJSON) != "" {
		if err := json.Unmarshal([]byte(payloadJSON), &req); err != nil {
			return "", fmt.Errorf("%s.share: invalid JSON payload: %w", ShareCapabilityID, err)
		}
	}
	if strings.TrimSpace(req.URL) != "" {
		cleanURL, ok := SanitizeURL(req.URL, "", URLContextShare)
		if !ok {
			return "", fmt.Errorf("%s.share: URL rejected by share security policy (only http/https allowed)", ShareCapabilityID)
		}
		req.URL = cleanURL
	}
	req.Title = SanitizeTerminalText(req.Title, true)
	req.Text = SanitizeTerminalText(req.Text, false)

	s.mu.Lock()
	h := s.handler
	s.mu.Unlock()
	if h != nil {
		shared, cancelled, err := h(req)
		if err != nil {
			return "", err
		}
		out, _ := json.Marshal(map[string]any{
			"shared":    shared,
			"cancelled": cancelled,
		})
		return string(out), nil
	}
	out, _ := json.Marshal(map[string]any{
		"shared":    false,
		"cancelled": true,
	})
	return string(out), nil
}

// MARK: - 6 & 7. Honest Unavailable TUI Stubs (`fyre.geolocation`, `fyre.motion`)

// UnsupportedGeolocationCapability implements `fyre.geolocation` for TUI environments
// without GPS hardware, always returning honest `{"error":"unavailable"}` (NEVER fake coordinates).
type UnsupportedGeolocationCapability struct{}

// NewUnsupportedGeolocationCapability creates an UnsupportedGeolocationCapability.
func NewUnsupportedGeolocationCapability() *UnsupportedGeolocationCapability {
	return &UnsupportedGeolocationCapability{}
}

// ID returns the canonical capability ID "fyre.geolocation".
func (g *UnsupportedGeolocationCapability) ID() string { return GeolocationCapabilityID }

// Invoke handles `getCurrentPosition` by returning `{"error":"unavailable"}`.
func (g *UnsupportedGeolocationCapability) Invoke(method string, payloadJSON string) (string, error) {
	if strings.TrimSpace(method) != "getCurrentPosition" {
		return "", fmt.Errorf("%s: unknown method %q", GeolocationCapabilityID, method)
	}
	if strings.TrimSpace(payloadJSON) != "" {
		var obj map[string]any
		if err := json.Unmarshal([]byte(payloadJSON), &obj); err != nil {
			return "", fmt.Errorf("%s.getCurrentPosition: invalid JSON payload: %w", GeolocationCapabilityID, err)
		}
	}
	return `{"error":"unavailable"}`, nil
}

// UnsupportedMotionCapability implements `fyre.motion` for TUI environments
// without IMU hardware, always returning honest `{"error":"unavailable"}`.
type UnsupportedMotionCapability struct{}

// NewUnsupportedMotionCapability creates an UnsupportedMotionCapability.
func NewUnsupportedMotionCapability() *UnsupportedMotionCapability {
	return &UnsupportedMotionCapability{}
}

// ID returns the canonical capability ID "fyre.motion".
func (m *UnsupportedMotionCapability) ID() string { return MotionCapabilityID }

// Invoke handles `requestCurrentMotion` by returning `{"error":"unavailable"}`.
func (m *UnsupportedMotionCapability) Invoke(method string, payloadJSON string) (string, error) {
	if strings.TrimSpace(method) != "requestCurrentMotion" {
		return "", fmt.Errorf("%s: unknown method %q", MotionCapabilityID, method)
	}
	if strings.TrimSpace(payloadJSON) != "" {
		var obj map[string]any
		if err := json.Unmarshal([]byte(payloadJSON), &obj); err != nil {
			return "", fmt.Errorf("%s.requestCurrentMotion: invalid JSON payload: %w", MotionCapabilityID, err)
		}
	}
	return `{"error":"unavailable"}`, nil
}

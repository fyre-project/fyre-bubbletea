package fyrebubbletea

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"charm.land/bubbles/v2/filepicker"
	tea "charm.land/bubbletea/v2"
)

const (
	// FilePickerCapabilityID is the canonical cross-client capability identifier
	// for the native TUI file picker.
	FilePickerCapabilityID = "fyre.filePicker"
	// FilePickerLegacyAliasID is retained as a backwards-compatible alias.
	FilePickerLegacyAliasID = "file-picker"
)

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

// FilePickerCapability abstracts TUI directory/file selection.
type FilePickerCapability interface {
	Capability
	ListDirectory(dir string) ([]FileEntry, error)
	Select(path string) (string, error)
	View() string
}

// MARK: - 1. OSC52Clipboard

// OSC52Clipboard implements terminal clipboard integration via OSC-52 escape
// sequences (`\x1b]52;c;<base64>\x07`) alongside an in-memory buffer for tests
// and terminals that disallow OSC-52 reads.
type OSC52Clipboard struct {
	mu       sync.RWMutex
	buffer   string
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

// ID returns "clipboard".
func (c *OSC52Clipboard) ID() string { return "clipboard" }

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
		text = text[:c.maxBytes]
	}
	seq := OSC52Sequence(text)
	c.mu.Lock()
	c.buffer = text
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

// Invoke handles JSON capability methods: "write"/"copy", "read"/"paste", "clear".
func (c *OSC52Clipboard) Invoke(method string, payloadJSON string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(method)) {
	case "write", "copy", "set":
		var req struct {
			Text string `json:"text"`
		}
		if strings.TrimSpace(payloadJSON) != "" {
			if err := json.Unmarshal([]byte(payloadJSON), &req); err != nil {
				return "", fmt.Errorf("clipboard.%s: invalid JSON payload: %w", method, err)
			}
		}
		seq, err := c.WriteText(req.Text)
		if err != nil {
			return "", err
		}
		out, _ := json.Marshal(map[string]any{
			"ok":       true,
			"bytes":    len(req.Text),
			"sequence": seq,
			"emitted":  c.HasWriter(),
		})
		return string(out), nil

	case "read", "paste", "get":
		out, _ := json.Marshal(map[string]any{
			"text": c.ReadText(),
		})
		return string(out), nil

	case "clear":
		_, _ = c.WriteText("")
		return `{"ok":true}`, nil

	default:
		return "", fmt.Errorf("clipboard: unknown method %q", method)
	}
}

// MARK: - 2. BellHaptics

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

// ID returns "haptics".
func (h *BellHaptics) ID() string { return "haptics" }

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
	if strings.TrimSpace(style) == "" {
		style = "impact"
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

// Invoke handles JSON capability methods: "impact", "notification", "selection", "vibrate", "bell".
func (h *BellHaptics) Invoke(method string, payloadJSON string) (string, error) {
	style := strings.ToLower(strings.TrimSpace(method))
	if strings.TrimSpace(payloadJSON) != "" {
		var req struct {
			Style string `json:"style"`
		}
		if err := json.Unmarshal([]byte(payloadJSON), &req); err == nil && req.Style != "" {
			style = req.Style
		}
	}
	switch strings.ToLower(strings.TrimSpace(method)) {
	case "impact", "notification", "selection", "vibrate", "bell", "trigger":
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
	default:
		return "", fmt.Errorf("haptics: unknown method %q", method)
	}
}

// MARK: - 3. OSCNotifications

// SentNotification records a terminal notification emitted by OSCNotifications.
type SentNotification struct {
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
}

// NewOSCNotifications creates an OSCNotifications capability defaulting to "osc777".
func NewOSCNotifications(w io.Writer) *OSCNotifications {
	return &OSCNotifications{
		writer:          w,
		defaultProtocol: "osc777",
	}
}

// ID returns "notifications".
func (n *OSCNotifications) ID() string { return "notifications" }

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
// control bytes sanitized out of title and body.
func FormatOSCNotification(title, body, protocol string) string {
	clean := func(s string) string {
		s = strings.ReplaceAll(s, "\x1b", "")
		s = strings.ReplaceAll(s, "\x07", "")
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
	n.mu.RLock()
	defProto := n.defaultProtocol
	n.mu.RUnlock()
	if strings.TrimSpace(protocol) == "" {
		protocol = defProto
	}
	seq := FormatOSCNotification(title, body, protocol)
	rec := SentNotification{
		Title:    title,
		Body:     body,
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

// Invoke handles JSON capability methods: "show", "notify", "history".
func (n *OSCNotifications) Invoke(method string, payloadJSON string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(method)) {
	case "show", "notify", "send":
		var req struct {
			Title    string `json:"title"`
			Body     string `json:"body"`
			Protocol string `json:"protocol"`
		}
		if strings.TrimSpace(payloadJSON) != "" {
			if err := json.Unmarshal([]byte(payloadJSON), &req); err != nil {
				return "", fmt.Errorf("notifications.%s: invalid JSON: %w", method, err)
			}
		}
		seq, err := n.Notify(req.Title, req.Body, req.Protocol)
		if err != nil {
			return "", err
		}
		out, _ := json.Marshal(map[string]any{
			"ok":       true,
			"sequence": seq,
		})
		return string(out), nil
	case "history":
		out, _ := json.Marshal(map[string]any{
			"notifications": n.History(),
		})
		return string(out), nil
	default:
		return "", fmt.Errorf("notifications: unknown method %q", method)
	}
}

// MARK: - 4. TUIFilePicker

// FileEntry describes a file or directory entry returned by TUIFilePicker.
type FileEntry struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	IsDir bool   `json:"isDir"`
	Size  int64  `json:"size"`
}

// TUIFilePicker provides an interactive terminal file/directory browser backed
// by `charm.land/bubbles/v2/filepicker` alongside deterministic directory
// listing and selection APIs for headless and automated usage.
type TUIFilePicker struct {
	mu           sync.Mutex
	model        filepicker.Model
	currentDir   string
	allowedTypes []string
	showHidden   bool
	selectedPath string
	entries      []FileEntry
	cursor       int
	open         bool
	title        string
	cancelled    bool
	onSelect     func(path string)
	onCancel     func()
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
	_, _ = p.ListDirectory(initialDir)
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

// Open activates the interactive TUI file picker modal at dir (or currentDir if empty).
func (p *TUIFilePicker) Open(dir string) error {
	if _, err := p.ListDirectory(dir); err != nil {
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

// Entries returns a snapshot of the current directory entries.
func (p *TUIFilePicker) Entries() []FileEntry {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]FileEntry, len(p.entries))
	copy(out, p.entries)
	return out
}

// ParentDir navigates the file picker up one directory level.
func (p *TUIFilePicker) ParentDir() error {
	p.mu.Lock()
	cur := p.currentDir
	p.mu.Unlock()
	parent := filepath.Dir(cur)
	if parent == "" || parent == cur {
		return nil
	}
	_, err := p.ListDirectory(parent)
	return err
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
		_, err := p.ListDirectory(ent.Path)
		return "", false, err
	}
	abs, err := p.Select(ent.Path)
	if err != nil {
		return "", false, err
	}
	p.mu.Lock()
	p.open = false
	p.cancelled = false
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

// ListDirectory reads dir, applies hidden/extension filters, updates the picker
// state, and returns sorted entries (directories first, then files).
func (p *TUIFilePicker) ListDirectory(dir string) ([]FileEntry, error) {
	p.mu.Lock()
	if strings.TrimSpace(dir) == "" {
		dir = p.currentDir
	}
	showHidden := p.showHidden
	allowed := append([]string(nil), p.allowedTypes...)
	p.mu.Unlock()

	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	dirEntries, err := os.ReadDir(absDir)
	if err != nil {
		return nil, err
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

	cp := make([]FileEntry, len(entries))
	copy(cp, entries)
	return cp, nil
}

// Select validates and records a chosen file or directory path.
func (p *TUIFilePicker) Select(target string) (string, error) {
	if strings.TrimSpace(target) == "" {
		return "", fmt.Errorf("file-picker: empty path")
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
		return "", fmt.Errorf("file-picker: file %q does not match allowed types %v", info.Name(), allowed)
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

// View renders a crisp TUI directory listing view.
func (p *TUIFilePicker) View() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var sb strings.Builder
	fmt.Fprintf(&sb, "File Picker: %s\n", p.currentDir)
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
		fmt.Fprintf(&sb, "%s%s%s\n", marker, e.Name, suffix)
	}
	return strings.TrimRight(sb.String(), "\n")
}

// Invoke handles JSON capability methods: "list", "open"/"present"/"browse",
// "close"/"dismiss", "navigate", "select", "view".
func (p *TUIFilePicker) Invoke(method string, payloadJSON string) (string, error) {
	m := strings.ToLower(strings.TrimSpace(method))
	switch m {
	case "list", "open", "present", "show", "browse":
		var req struct {
			Dir          string   `json:"dir"`
			Title        string   `json:"title"`
			AllowedTypes []string `json:"allowedTypes"`
			ShowHidden   *bool    `json:"showHidden"`
			Modal        *bool    `json:"modal"`
		}
		if strings.TrimSpace(payloadJSON) != "" {
			if err := json.Unmarshal([]byte(payloadJSON), &req); err != nil {
				return "", fmt.Errorf("fyre.filePicker.%s: invalid JSON: %w", method, err)
			}
		}
		if len(req.AllowedTypes) > 0 {
			p.SetAllowedTypes(req.AllowedTypes)
		}
		if req.ShowHidden != nil {
			p.mu.Lock()
			p.showHidden = *req.ShowHidden
			p.model.ShowHidden = *req.ShowHidden
			p.mu.Unlock()
		}
		entries, err := p.ListDirectory(req.Dir)
		if err != nil {
			return "", err
		}
		shouldOpen := m == "open" || m == "present" || m == "show" || m == "browse"
		if req.Modal != nil {
			shouldOpen = *req.Modal
		}
		p.mu.Lock()
		if strings.TrimSpace(req.Title) != "" {
			p.title = strings.TrimSpace(req.Title)
		}
		if shouldOpen {
			p.open = true
			p.cancelled = false
		}
		curDir := p.currentDir
		isOpen := p.open
		p.mu.Unlock()
		out, _ := json.Marshal(map[string]any{
			"dir":     curDir,
			"open":    isOpen,
			"entries": entries,
		})
		return string(out), nil

	case "close", "dismiss":
		p.Close()
		return `{"ok":true,"open":false}`, nil

	case "navigate":
		var req struct {
			Path string `json:"path"`
		}
		if err := json.Unmarshal([]byte(payloadJSON), &req); err != nil {
			return "", fmt.Errorf("fyre.filePicker.navigate: invalid JSON: %w", err)
		}
		p.mu.Lock()
		cur := p.currentDir
		p.mu.Unlock()
		nextDir := req.Path
		if !filepath.IsAbs(nextDir) {
			nextDir = filepath.Join(cur, nextDir)
		}
		entries, err := p.ListDirectory(nextDir)
		if err != nil {
			return "", err
		}
		out, _ := json.Marshal(map[string]any{
			"dir":     p.CurrentDir(),
			"entries": entries,
		})
		return string(out), nil

	case "select":
		var req struct {
			Path string `json:"path"`
		}
		if err := json.Unmarshal([]byte(payloadJSON), &req); err != nil {
			return "", fmt.Errorf("fyre.filePicker.select: invalid JSON: %w", err)
		}
		sel, err := p.Select(req.Path)
		if err != nil {
			return "", err
		}
		p.mu.Lock()
		p.open = false
		p.mu.Unlock()
		out, _ := json.Marshal(map[string]any{
			"ok":   true,
			"path": sel,
		})
		return string(out), nil

	case "view":
		out, _ := json.Marshal(map[string]any{
			"view": p.View(),
		})
		return string(out), nil

	default:
		return "", fmt.Errorf("fyre.filePicker: unknown method %q", method)
	}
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

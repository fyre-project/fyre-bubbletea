package fyrebubbletea

import (
	"container/list"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/fyre-project/fyre-bubbletea/pkg/fyrebridge"
)

// MaxRestorableStateBytes bounds RestorableSessionState JSON serialization to 64 KiB.
const MaxRestorableStateBytes = 64 * 1024

// FrozenSnapshotCapacity caps per-tab LRU frozen back-stack snapshots to 16 entries.
const FrozenSnapshotCapacity = 16

var (
	ErrSessionStateTooLarge = errors.New("fyrebubbletea: restorable session state exceeds 64 KB limit")
	ErrSessionStateInvalid  = errors.New("fyrebubbletea: invalid restorable session state")
)

// RestorableTabState captures serializable state for one tab session.
type RestorableTabState struct {
	URL          string            `json:"url"`
	Title        string            `json:"title,omitempty"`
	ScrollOffset int               `json:"scrollOffset,omitempty"`
	FocusedDOMID string            `json:"focusedDomId,omitempty"`
	History      []string          `json:"history,omitempty"`
	FormValues   map[string]string `json:"formValues,omitempty"`
}

// RestorableSessionState is the bounded 64 KB JSON snapshot persisted across
// app suspension/restart.
type RestorableSessionState struct {
	Version      int                  `json:"version"`
	ActiveTabIdx int                  `json:"activeTabIndex"`
	Tabs         []RestorableTabState `json:"tabs"`
	Metadata     map[string]string    `json:"metadata,omitempty"`
}

// MarshalBounded serializes s to JSON while enforcing the strict 64 KB bound.
// If optional metadata/history causes the payload to exceed 64 KB, it trims
// non-essential metadata/history first and returns ErrSessionStateTooLarge if
// the core state still exceeds 64 KB.
func (s RestorableSessionState) MarshalBounded() ([]byte, error) {
	if s.Version <= 0 {
		s.Version = 1
	}
	data, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	if len(data) <= MaxRestorableStateBytes {
		return data, nil
	}

	// Best-effort trim: drop Metadata, then History, then FormValues before failing.
	trimmed := s
	trimmed.Metadata = nil
	if data, err = json.Marshal(trimmed); err == nil && len(data) <= MaxRestorableStateBytes {
		return data, nil
	}
	trimmed.Tabs = append([]RestorableTabState(nil), s.Tabs...)
	for i := range trimmed.Tabs {
		trimmed.Tabs[i].History = nil
	}
	if data, err = json.Marshal(trimmed); err == nil && len(data) <= MaxRestorableStateBytes {
		return data, nil
	}
	for i := range trimmed.Tabs {
		trimmed.Tabs[i].FormValues = nil
	}
	if data, err = json.Marshal(trimmed); err == nil && len(data) <= MaxRestorableStateBytes {
		return data, nil
	}
	return nil, fmt.Errorf("%w (%d bytes > %d)", ErrSessionStateTooLarge, len(data), MaxRestorableStateBytes)
}

// UnmarshalRestorableSessionState parses a bounded 64 KB JSON session state payload.
func UnmarshalRestorableSessionState(data []byte) (RestorableSessionState, error) {
	if len(data) == 0 {
		return RestorableSessionState{}, fmt.Errorf("%w: empty payload", ErrSessionStateInvalid)
	}
	if len(data) > MaxRestorableStateBytes {
		return RestorableSessionState{}, fmt.Errorf("%w (%d bytes > %d)", ErrSessionStateTooLarge, len(data), MaxRestorableStateBytes)
	}
	var st RestorableSessionState
	if err := json.Unmarshal(data, &st); err != nil {
		return RestorableSessionState{}, fmt.Errorf("%w: %v", ErrSessionStateInvalid, err)
	}
	if st.Version <= 0 {
		st.Version = 1
	}
	return st, nil
}

// MARK: - 16-Entry LRU Frozen Back-Stack Snapshots

// FrozenSnapshot stores an immutable DOM snapshot for instant back/forward display
// while suppressing interactive input events (`FYRE-EVT-002`) until live commit resumes.
type FrozenSnapshot struct {
	URL          string
	Title        string
	ScrollOffset int
	Root         *fyrebridge.SubtreeNode
}

// FrozenSnapshotCache is a bounded thread-safe 16-entry LRU cache of back-stack snapshots.
type FrozenSnapshotCache struct {
	mu       sync.Mutex
	capacity int
	items    map[string]*list.Element
	order    *list.List
}

// NewFrozenSnapshotCache constructs a FrozenSnapshotCache with capacity (default 16).
func NewFrozenSnapshotCache(capacity int) *FrozenSnapshotCache {
	if capacity <= 0 {
		capacity = FrozenSnapshotCapacity
	}
	return &FrozenSnapshotCache{
		capacity: capacity,
		items:    make(map[string]*list.Element, capacity),
		order:    list.New(),
	}
}

// Put stores a deep-cloned FrozenSnapshot for snap.URL, evicting LRU entries above capacity.
func (c *FrozenSnapshotCache) Put(snap FrozenSnapshot) {
	if c == nil || snap.URL == "" || snap.Root == nil {
		return
	}
	cloned := FrozenSnapshot{
		URL:          snap.URL,
		Title:        snap.Title,
		ScrollOffset: snap.ScrollOffset,
		Root:         snap.Root.Clone(),
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	if el, ok := c.items[cloned.URL]; ok {
		el.Value = &cloned
		c.order.MoveToFront(el)
		return
	}
	if c.order.Len() >= c.capacity {
		if back := c.order.Back(); back != nil {
			old := back.Value.(*FrozenSnapshot)
			delete(c.items, old.URL)
			c.order.Remove(back)
		}
	}
	c.items[cloned.URL] = c.order.PushFront(&cloned)
}

// Get retrieves a deep-cloned FrozenSnapshot for url and refreshes its LRU recency.
func (c *FrozenSnapshotCache) Get(url string) (FrozenSnapshot, bool) {
	if c == nil || url == "" {
		return FrozenSnapshot{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[url]
	if !ok {
		return FrozenSnapshot{}, false
	}
	c.order.MoveToFront(el)
	s := el.Value.(*FrozenSnapshot)
	return FrozenSnapshot{
		URL:          s.URL,
		Title:        s.Title,
		ScrollOffset: s.ScrollOffset,
		Root:         s.Root.Clone(),
	}, true
}

// Len returns the number of cached frozen snapshots.
func (c *FrozenSnapshotCache) Len() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.order.Len()
}

// EvictHalf drops the oldest half of frozen snapshots (used on warning memory pressure).
func (c *FrozenSnapshotCache) EvictHalf() {
	if c == nil {
		return
	}
	c.mu.Lock()
	target := c.order.Len() / 2
	for c.order.Len() > target {
		back := c.order.Back()
		if back == nil {
			break
		}
		old := back.Value.(*FrozenSnapshot)
		delete(c.items, old.URL)
		c.order.Remove(back)
	}
	c.mu.Unlock()
}

// Clear drops all cached frozen snapshots (used on critical memory pressure).
func (c *FrozenSnapshotCache) Clear() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.items = make(map[string]*list.Element, c.capacity)
	c.order.Init()
	c.mu.Unlock()
}

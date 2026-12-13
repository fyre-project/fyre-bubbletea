package fyrebridge

import (
	"runtime"
	"sync"
)

// Rect represents a 2D bounding box in terminal cell coordinates (matching `crane_rect_t`).
type Rect struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// ScrollMetrics describes a scrollable container's offset, content extent, and
// viewport dimensions (matching `crane_scroll_metrics_t`).
type ScrollMetrics struct {
	OffsetX        float64 `json:"offsetX"`
	OffsetY        float64 `json:"offsetY"`
	ContentWidth   float64 `json:"contentWidth"`
	ContentHeight  float64 `json:"contentHeight"`
	ViewportWidth  float64 `json:"viewportWidth"`
	ViewportHeight float64 `json:"viewportHeight"`
}

// ViewportMetrics describes a tab's terminal viewport dimensions and display
// metadata (matching `crane_viewport_metrics_t`).
type ViewportMetrics struct {
	Width         float64 `json:"width"`
	Height        float64 `json:"height"`
	ScaleFactor   float64 `json:"scaleFactor"`
	RefreshRateHz float64 `json:"refreshRateHz"`
}

type geometryCore struct {
	mu        sync.RWMutex
	ptr       craneGeometryPtr
	closeOnce sync.Once
}

// GeometrySnapshot is a thread-safe Go wrapper over the Zig `crane_geometry_t`
// layout, hit-testing, scroll metrics, and rendered text engine, binding all 14
// `crane_geometry_*` C ABI functions.
type GeometrySnapshot struct {
	core *geometryCore
}

// NewGeometrySnapshot allocates a new native `crane_geometry_t` instance.
func NewGeometrySnapshot() *GeometrySnapshot {
	core := &geometryCore{
		ptr: craneGeometryCreate(),
	}
	g := &GeometrySnapshot{core: core}
	runtime.SetFinalizer(g, (*GeometrySnapshot).Close)
	return g
}

// Close destroys the underlying `crane_geometry_t` instance. Safe to call repeatedly.
func (g *GeometrySnapshot) Close() {
	if g == nil || g.core == nil {
		return
	}
	runtime.SetFinalizer(g, nil)
	g.core.closeOnce.Do(func() {
		g.core.mu.Lock()
		p := g.core.ptr
		g.core.ptr = nil
		if p != nil {
			craneGeometryDestroy(p)
		}
		g.core.mu.Unlock()
	})
}

// Reset clears all tracked node layout boxes, scroll metrics, and rendered text.
func (g *GeometrySnapshot) Reset() {
	if g == nil || g.core == nil {
		return
	}
	defer runtime.KeepAlive(g)
	g.core.mu.Lock()
	if g.core.ptr != nil {
		craneGeometryReset(g.core.ptr)
	}
	g.core.mu.Unlock()
}

// UpdateNode records or replaces a node's layout box, visibility, z-order,
// optional scroll metrics, and optional rendered text.
func (g *GeometrySnapshot) UpdateNode(
	nodeID NodeID,
	frame Rect,
	isRendered bool,
	zOrder int64,
	scroll *ScrollMetrics,
	renderedText *string,
) {
	if g == nil || g.core == nil || nodeID == 0 {
		return
	}
	defer runtime.KeepAlive(g)
	var sm ScrollMetrics
	hasScroll := scroll != nil
	if hasScroll {
		sm = *scroll
	}
	txt := ""
	hasText := renderedText != nil
	if hasText {
		txt = *renderedText
	}
	g.core.mu.Lock()
	if g.core.ptr != nil {
		craneGeometryUpdateNode(g.core.ptr, nodeID, frame, isRendered, zOrder, hasScroll, sm, hasText, txt)
	}
	g.core.mu.Unlock()
}

// UpdateScroll updates scroll metrics for nodeID.
func (g *GeometrySnapshot) UpdateScroll(nodeID NodeID, metrics ScrollMetrics) {
	if g == nil || g.core == nil || nodeID == 0 {
		return
	}
	defer runtime.KeepAlive(g)
	g.core.mu.Lock()
	if g.core.ptr != nil {
		craneGeometryUpdateScroll(g.core.ptr, nodeID, metrics)
	}
	g.core.mu.Unlock()
}

// RemoveNode removes nodeID from the geometry snapshot.
func (g *GeometrySnapshot) RemoveNode(nodeID NodeID) {
	if g == nil || g.core == nil || nodeID == 0 {
		return
	}
	defer runtime.KeepAlive(g)
	g.core.mu.Lock()
	if g.core.ptr != nil {
		craneGeometryRemoveNode(g.core.ptr, nodeID)
	}
	g.core.mu.Unlock()
}

// UpdateViewport stores the active terminal viewport metrics.
func (g *GeometrySnapshot) UpdateViewport(viewport ViewportMetrics) {
	if g == nil || g.core == nil {
		return
	}
	defer runtime.KeepAlive(g)
	g.core.mu.Lock()
	if g.core.ptr != nil {
		craneGeometryUpdateViewport(g.core.ptr, viewport)
	}
	g.core.mu.Unlock()
}

// Viewport returns the currently recorded viewport metrics.
func (g *GeometrySnapshot) Viewport() ViewportMetrics {
	if g == nil || g.core == nil {
		return ViewportMetrics{}
	}
	defer runtime.KeepAlive(g)
	g.core.mu.RLock()
	defer g.core.mu.RUnlock()
	if g.core.ptr == nil {
		return ViewportMetrics{}
	}
	return craneGeometryGetViewport(g.core.ptr)
}

// HitTest returns the topmost rendered NodeID containing cell point (x, y).
func (g *GeometrySnapshot) HitTest(x, y float64) (NodeID, bool) {
	if g == nil || g.core == nil {
		return 0, false
	}
	defer runtime.KeepAlive(g)
	g.core.mu.RLock()
	defer g.core.mu.RUnlock()
	if g.core.ptr == nil {
		return 0, false
	}
	return craneGeometryHitTest(g.core.ptr, x, y)
}

// LayoutBox returns the recorded cell-space layout Rect for nodeID.
func (g *GeometrySnapshot) LayoutBox(nodeID NodeID) (Rect, bool) {
	if g == nil || g.core == nil || nodeID == 0 {
		return Rect{}, false
	}
	defer runtime.KeepAlive(g)
	g.core.mu.RLock()
	defer g.core.mu.RUnlock()
	if g.core.ptr == nil {
		return Rect{}, false
	}
	return craneGeometryGetLayoutBox(g.core.ptr, nodeID)
}

// IsRendered reports whether nodeID is currently marked rendered in this frame.
func (g *GeometrySnapshot) IsRendered(nodeID NodeID) bool {
	if g == nil || g.core == nil || nodeID == 0 {
		return false
	}
	defer runtime.KeepAlive(g)
	g.core.mu.RLock()
	defer g.core.mu.RUnlock()
	if g.core.ptr == nil {
		return false
	}
	return craneGeometryIsRendered(g.core.ptr, nodeID)
}

// Scroll returns the recorded ScrollMetrics for nodeID.
func (g *GeometrySnapshot) Scroll(nodeID NodeID) (ScrollMetrics, bool) {
	if g == nil || g.core == nil || nodeID == 0 {
		return ScrollMetrics{}, false
	}
	defer runtime.KeepAlive(g)
	g.core.mu.RLock()
	defer g.core.mu.RUnlock()
	if g.core.ptr == nil {
		return ScrollMetrics{}, false
	}
	return craneGeometryGetScroll(g.core.ptr, nodeID)
}

// RenderedText returns the rendered text captured for nodeID, if any.
func (g *GeometrySnapshot) RenderedText(nodeID NodeID) (string, bool) {
	if g == nil || g.core == nil || nodeID == 0 {
		return "", false
	}
	defer runtime.KeepAlive(g)
	g.core.mu.RLock()
	defer g.core.mu.RUnlock()
	if g.core.ptr == nil {
		return "", false
	}
	return craneGeometryGetRenderedText(g.core.ptr, nodeID)
}

// TrackedCount returns the number of nodes currently tracked in this snapshot.
func (g *GeometrySnapshot) TrackedCount() int {
	if g == nil || g.core == nil {
		return 0
	}
	defer runtime.KeepAlive(g)
	g.core.mu.RLock()
	defer g.core.mu.RUnlock()
	if g.core.ptr == nil {
		return 0
	}
	return craneGeometryTrackedCount(g.core.ptr)
}

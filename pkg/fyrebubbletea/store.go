// Package fyrebubbletea implements the native Bubble Tea v2 + Lip Gloss v2 +
// Bubbles v2 renderer, reactive DOM store, Lip Gloss modifier parser, and tab
// session engine for Fyre (`text/bubbletea+vml`, `text/bubbletea+vss`).
package fyrebubbletea

import (
	"strings"
	"sync"
	"time"

	"dev.fyre.bubbletea/pkg/fyrebridge"
)

// ScrollPosition records the target scroll offset set by a ScrollToOp.
type ScrollPosition struct {
	X        float64
	Y        float64
	Animated bool
}

// PendingScrollIntoView records an unconsumed ScrollIntoViewOp for the next render pass.
type PendingScrollIntoView struct {
	NodeID   fyrebridge.NodeID
	Anchor   fyrebridge.ScrollAnchor
	Animated bool
}

// Store maintains a tab's live VML DOM tree, O(1) node index, interned VSS
// style table, scroll targets, revision metrics, and structured diagnostics.
type Store struct {
	mu                    sync.RWMutex
	root                  *fyrebridge.SubtreeNode
	nodesByID             map[fyrebridge.NodeID]*fyrebridge.SubtreeNode
	parentByID            map[fyrebridge.NodeID]fyrebridge.NodeID
	detached              map[fyrebridge.NodeID]*fyrebridge.SubtreeNode
	scrollPositions       map[fyrebridge.NodeID]ScrollPosition
	pendingDocScroll      *ScrollPosition
	pendingScrollIntoView *PendingScrollIntoView
	styleTable            []string
	focusedNodeID         fyrebridge.NodeID
	revision              uint64
	commitCount           uint64
	lastOpCount           int
	lastApplyDuration     time.Duration
	commitDiagnostics     []fyrebridge.Diagnostic
	renderDiagnostics     []fyrebridge.Diagnostic
}

// NewStore creates an empty reactive DOM Store.
func NewStore() *Store {
	return &Store{
		nodesByID:       make(map[fyrebridge.NodeID]*fyrebridge.SubtreeNode),
		parentByID:      make(map[fyrebridge.NodeID]fyrebridge.NodeID),
		detached:        make(map[fyrebridge.NodeID]*fyrebridge.SubtreeNode),
		scrollPositions: make(map[fyrebridge.NodeID]ScrollPosition),
	}
}

// ApplyCommit atomically applies every RenderOp in commit, updates the interned
// style table, revision counter, timing metrics, and commit diagnostics.
func (s *Store) ApplyCommit(commit fyrebridge.RenderCommit) {
	start := time.Now()

	s.mu.Lock()
	defer s.mu.Unlock()

	if len(commit.StyleTable) > 0 {
		s.styleTable = make([]string, len(commit.StyleTable))
		copy(s.styleTable, commit.StyleTable)
	}

	styleLookup := commit.StyleTable
	if len(styleLookup) == 0 {
		styleLookup = s.styleTable
	}

	replacedRoot := false
	for _, op := range commit.Ops {
		switch o := op.(type) {
		case fyrebridge.ReplaceRootOp:
			replacedRoot = true
			s.applyReplaceRootLocked(o)
		case fyrebridge.CreateNodeOp:
			s.applyCreateNodeLocked(o)
		case fyrebridge.InsertChildOp:
			s.applyInsertChildLocked(o)
		case fyrebridge.RemoveNodeOp:
			s.applyRemoveNodeLocked(o)
		case fyrebridge.SetAttributeOp:
			s.applySetAttributeLocked(o)
		case fyrebridge.RemoveAttributeOp:
			s.applyRemoveAttributeLocked(o)
		case fyrebridge.SetTextOp:
			s.applySetTextLocked(o)
		case fyrebridge.SetControlStateOp:
			s.applySetControlStateLocked(o)
		case fyrebridge.SetFocusOp:
			s.applySetFocusLocked(o)
		case fyrebridge.SetInteractionStatesOp:
			s.applySetInteractionStatesLocked(o)
		case fyrebridge.SetInternedStylesOp:
			s.applySetInternedStylesLocked(o, styleLookup)
		case fyrebridge.ClearStylesOp:
			s.applyClearStylesLocked(o)
		case fyrebridge.ScrollToOp:
			s.applyScrollToLocked(o)
		case fyrebridge.ScrollIntoViewOp:
			s.applyScrollIntoViewLocked(o)
		}
	}

	if replacedRoot {
		s.commitDiagnostics = append([]fyrebridge.Diagnostic(nil), commit.Diagnostics...)
		s.renderDiagnostics = nil
	} else if len(commit.Diagnostics) > 0 {
		s.commitDiagnostics = append(s.commitDiagnostics, commit.Diagnostics...)
	}

	if commit.Revision > 0 {
		s.revision = commit.Revision
	} else {
		s.revision++
	}
	s.commitCount++
	s.lastOpCount = len(commit.Ops)
	s.lastApplyDuration = time.Since(start)
}

func (s *Store) applyReplaceRootLocked(op fyrebridge.ReplaceRootOp) {
	s.nodesByID = make(map[fyrebridge.NodeID]*fyrebridge.SubtreeNode)
	s.parentByID = make(map[fyrebridge.NodeID]fyrebridge.NodeID)
	s.detached = make(map[fyrebridge.NodeID]*fyrebridge.SubtreeNode)
	s.scrollPositions = make(map[fyrebridge.NodeID]ScrollPosition)
	s.pendingDocScroll = nil
	s.pendingScrollIntoView = nil
	s.focusedNodeID = 0

	if op.Root == nil {
		s.root = nil
		return
	}
	s.root = op.Root.Clone()
	s.indexSubtreeLocked(s.root, 0)
}

func (s *Store) applyCreateNodeLocked(op fyrebridge.CreateNodeOp) {
	if op.Node == nil || op.Node.ID == 0 {
		return
	}
	s.detached[op.Node.ID] = op.Node.Clone()
}

func (s *Store) applyInsertChildLocked(op fyrebridge.InsertChildOp) {
	parent := s.nodesByID[op.ParentID]
	if parent == nil {
		parent = s.detached[op.ParentID]
	}
	if parent == nil {
		return
	}

	var child *fyrebridge.SubtreeNode
	if op.Node != nil {
		child = op.Node.Clone()
		if existing := s.nodesByID[child.ID]; existing != nil {
			if s.isAncestorOrSelfLocked(existing.ID, parent.ID) {
				return
			}
			s.detachFromParentLocked(existing.ID)
			s.unindexSubtreeLocked(existing)
		}
		delete(s.detached, child.ID)
	} else if op.ChildID != 0 {
		if staged, ok := s.detached[op.ChildID]; ok {
			child = staged
			delete(s.detached, op.ChildID)
		} else if existing := s.nodesByID[op.ChildID]; existing != nil {
			if s.isAncestorOrSelfLocked(existing.ID, parent.ID) {
				return
			}
			s.detachFromParentLocked(existing.ID)
			child = existing
		}
	}
	if child == nil {
		return
	}

	pos := len(parent.Children)
	switch {
	case op.BeforeID != 0:
		for i, c := range parent.Children {
			if c != nil && c.ID == op.BeforeID {
				pos = i
				break
			}
		}
	case op.AfterID != 0:
		for i, c := range parent.Children {
			if c != nil && c.ID == op.AfterID {
				pos = i + 1
				break
			}
		}
	case op.Index != nil:
		idx := *op.Index
		if idx < 0 {
			idx = 0
		}
		if idx > len(parent.Children) {
			idx = len(parent.Children)
		}
		pos = idx
	}

	parent.Children = append(parent.Children, nil)
	copy(parent.Children[pos+1:], parent.Children[pos:])
	parent.Children[pos] = child

	if _, inTree := s.nodesByID[parent.ID]; inTree {
		s.indexSubtreeLocked(child, parent.ID)
	}
}

func (s *Store) applyRemoveNodeLocked(op fyrebridge.RemoveNodeOp) {
	if op.NodeID == 0 {
		return
	}
	delete(s.detached, op.NodeID)
	node := s.nodesByID[op.NodeID]
	if node == nil {
		return
	}
	if s.root != nil && s.root.ID == op.NodeID {
		s.root = nil
		s.nodesByID = make(map[fyrebridge.NodeID]*fyrebridge.SubtreeNode)
		s.parentByID = make(map[fyrebridge.NodeID]fyrebridge.NodeID)
		s.focusedNodeID = 0
		return
	}
	s.detachFromParentLocked(op.NodeID)
	s.unindexSubtreeLocked(node)
}

func (s *Store) applySetAttributeLocked(op fyrebridge.SetAttributeOp) {
	n := s.lookupNodeLocked(op.NodeID)
	if n == nil {
		return
	}
	if n.Attributes == nil {
		n.Attributes = make(map[string]string)
	}
	n.Attributes[op.Name] = op.Value
	syncDerivedAttributes(n, op.Name, false)
}

func (s *Store) applyRemoveAttributeLocked(op fyrebridge.RemoveAttributeOp) {
	n := s.lookupNodeLocked(op.NodeID)
	if n == nil || n.Attributes == nil {
		return
	}
	delete(n.Attributes, op.Name)
	syncDerivedAttributes(n, op.Name, true)
}

func (s *Store) applySetTextLocked(op fyrebridge.SetTextOp) {
	n := s.lookupNodeLocked(op.NodeID)
	if n == nil {
		return
	}
	n.Text = op.Text
}

func (s *Store) applySetControlStateLocked(op fyrebridge.SetControlStateOp) {
	n := s.lookupNodeLocked(op.NodeID)
	if n == nil {
		return
	}
	cp := op.State.Clone()
	n.ControlState = &cp
	if cp.Kind == fyrebridge.ControlStateBool {
		if cp.Bool {
			n.InteractionStates = n.InteractionStates.With(fyrebridge.InteractionChecked)
		} else {
			n.InteractionStates = n.InteractionStates.Without(fyrebridge.InteractionChecked)
		}
	}
}

func (s *Store) applySetFocusLocked(op fyrebridge.SetFocusOp) {
	if s.focusedNodeID != 0 && s.focusedNodeID != op.NodeID {
		if prev := s.nodesByID[s.focusedNodeID]; prev != nil {
			prev.InteractionStates = prev.InteractionStates.Without(fyrebridge.InteractionFocus)
		}
	}
	if op.NodeID == 0 {
		s.focusedNodeID = 0
		return
	}
	if target := s.nodesByID[op.NodeID]; target != nil {
		target.InteractionStates = target.InteractionStates.With(fyrebridge.InteractionFocus)
		s.focusedNodeID = op.NodeID
	} else {
		s.focusedNodeID = 0
	}
}

func (s *Store) applySetInteractionStatesLocked(op fyrebridge.SetInteractionStatesOp) {
	n := s.lookupNodeLocked(op.NodeID)
	if n == nil {
		return
	}
	n.InteractionStates = op.States
	if op.States.Has(fyrebridge.InteractionFocus) {
		s.focusedNodeID = op.NodeID
	} else if s.focusedNodeID == op.NodeID {
		s.focusedNodeID = 0
	}
}

func (s *Store) applySetInternedStylesLocked(op fyrebridge.SetInternedStylesOp, styleTable []string) {
	n := s.lookupNodeLocked(op.NodeID)
	if n == nil {
		return
	}
	if len(op.Indices) == 0 {
		n.ResolvedStyles = nil
		return
	}
	resolved := make([]string, 0, len(op.Indices))
	for _, idx := range op.Indices {
		if idx >= 0 && idx < len(styleTable) {
			resolved = append(resolved, styleTable[idx])
		}
	}
	n.ResolvedStyles = resolved
}

func (s *Store) applyClearStylesLocked(op fyrebridge.ClearStylesOp) {
	n := s.lookupNodeLocked(op.NodeID)
	if n == nil {
		return
	}
	n.ResolvedStyles = nil
}

func (s *Store) applyScrollToLocked(op fyrebridge.ScrollToOp) {
	pos := ScrollPosition{X: op.X, Y: op.Y, Animated: op.Animated}
	if pos.X < 0 {
		pos.X = 0
	}
	if pos.Y < 0 {
		pos.Y = 0
	}
	if op.NodeID == 0 || (s.root != nil && op.NodeID == s.root.ID) {
		s.pendingDocScroll = &pos
		return
	}
	if n := s.nodesByID[op.NodeID]; n != nil && (n.Tag == "body" || n.Tag == "vml") {
		s.pendingDocScroll = &pos
		return
	}
	s.scrollPositions[op.NodeID] = pos
}

func (s *Store) applyScrollIntoViewLocked(op fyrebridge.ScrollIntoViewOp) {
	if op.NodeID == 0 {
		return
	}
	s.pendingScrollIntoView = &PendingScrollIntoView{
		NodeID:   op.NodeID,
		Anchor:   op.Anchor,
		Animated: op.Animated,
	}
}

// OptimisticSetAttribute mutates an attribute locally on nodeID immediately
// (used for two-way `$binding` optimistic updates prior to host round-trip).
func (s *Store) OptimisticSetAttribute(nodeID fyrebridge.NodeID, name string, value *string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.lookupNodeLocked(nodeID)
	if n == nil {
		return false
	}
	if value == nil {
		if n.Attributes != nil {
			delete(n.Attributes, name)
		}
		syncDerivedAttributes(n, name, true)
		return true
	}
	if n.Attributes == nil {
		n.Attributes = make(map[string]string)
	}
	n.Attributes[name] = *value
	syncDerivedAttributes(n, name, false)
	return true
}

// ScrollPosition returns the last ScrollToOp position recorded for nodeID.
func (s *Store) ScrollPosition(nodeID fyrebridge.NodeID) (ScrollPosition, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	pos, ok := s.scrollPositions[nodeID]
	return pos, ok
}

// ConsumePendingDocScroll returns and clears any pending document-level ScrollToOp.
func (s *Store) ConsumePendingDocScroll() (ScrollPosition, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pendingDocScroll == nil {
		return ScrollPosition{}, false
	}
	pos := *s.pendingDocScroll
	s.pendingDocScroll = nil
	return pos, true
}

// ConsumePendingScrollIntoView returns and clears any pending ScrollIntoViewOp.
func (s *Store) ConsumePendingScrollIntoView() (PendingScrollIntoView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pendingScrollIntoView == nil {
		return PendingScrollIntoView{}, false
	}
	req := *s.pendingScrollIntoView
	s.pendingScrollIntoView = nil
	return req, true
}

// ShrinkIfNeeded compacts internal O(1) index maps and clears detached staging
// buffers to reclaim memory during memory-pressure notifications.
func (s *Store) ShrinkIfNeeded() {
	s.mu.Lock()
	defer s.mu.Unlock()

	compactedNodes := make(map[fyrebridge.NodeID]*fyrebridge.SubtreeNode, len(s.nodesByID))
	for k, v := range s.nodesByID {
		compactedNodes[k] = v
	}
	s.nodesByID = compactedNodes

	compactedParents := make(map[fyrebridge.NodeID]fyrebridge.NodeID, len(s.parentByID))
	for k, v := range s.parentByID {
		compactedParents[k] = v
	}
	s.parentByID = compactedParents

	if len(s.detached) == 0 {
		s.detached = make(map[fyrebridge.NodeID]*fyrebridge.SubtreeNode)
	}
	if len(s.scrollPositions) == 0 {
		s.scrollPositions = make(map[fyrebridge.NodeID]ScrollPosition)
	}
	if cap(s.commitDiagnostics) > len(s.commitDiagnostics)*2+16 {
		s.commitDiagnostics = append([]fyrebridge.Diagnostic(nil), s.commitDiagnostics...)
	}
	if cap(s.renderDiagnostics) > len(s.renderDiagnostics)*2+16 {
		s.renderDiagnostics = append([]fyrebridge.Diagnostic(nil), s.renderDiagnostics...)
	}
}

func (s *Store) lookupNodeLocked(id fyrebridge.NodeID) *fyrebridge.SubtreeNode {
	if id == 0 {
		return nil
	}
	if n, ok := s.nodesByID[id]; ok {
		return n
	}
	if n, ok := s.detached[id]; ok {
		return n
	}
	return nil
}

func (s *Store) indexSubtreeLocked(root *fyrebridge.SubtreeNode, parentID fyrebridge.NodeID) {
	if root == nil {
		return
	}
	type frame struct {
		node   *fyrebridge.SubtreeNode
		parent fyrebridge.NodeID
	}
	stack := []frame{{node: root, parent: parentID}}
	for len(stack) > 0 {
		top := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n := top.node
		if n == nil {
			continue
		}
		if n.ID != 0 {
			s.nodesByID[n.ID] = n
			if top.parent != 0 {
				s.parentByID[n.ID] = top.parent
			} else {
				delete(s.parentByID, n.ID)
			}
			if n.InteractionStates.Has(fyrebridge.InteractionFocus) {
				s.focusedNodeID = n.ID
			}
		}
		for i := len(n.Children) - 1; i >= 0; i-- {
			if n.Children[i] != nil {
				stack = append(stack, frame{node: n.Children[i], parent: n.ID})
			}
		}
	}
}

func (s *Store) unindexSubtreeLocked(root *fyrebridge.SubtreeNode) {
	if root == nil {
		return
	}
	stack := []*fyrebridge.SubtreeNode{root}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n == nil {
			continue
		}
		delete(s.nodesByID, n.ID)
		delete(s.parentByID, n.ID)
		if s.focusedNodeID == n.ID {
			s.focusedNodeID = 0
		}
		for _, ch := range n.Children {
			if ch != nil {
				stack = append(stack, ch)
			}
		}
	}
}

func (s *Store) detachFromParentLocked(childID fyrebridge.NodeID) {
	parentID, ok := s.parentByID[childID]
	if !ok {
		return
	}
	parent := s.nodesByID[parentID]
	if parent != nil {
		for i, c := range parent.Children {
			if c != nil && c.ID == childID {
				parent.Children = append(parent.Children[:i], parent.Children[i+1:]...)
				break
			}
		}
	}
	delete(s.parentByID, childID)
}

func (s *Store) isAncestorOrSelfLocked(candidate, target fyrebridge.NodeID) bool {
	cur := target
	for cur != 0 {
		if cur == candidate {
			return true
		}
		cur = s.parentByID[cur]
	}
	return false
}

func syncDerivedAttributes(n *fyrebridge.SubtreeNode, attrName string, removed bool) {
	if attrName == "disabled" || attrName == "enabled" {
		disabled := false
		if v, ok := n.Attributes["disabled"]; ok && isTruthyAttr(v) {
			disabled = true
		}
		if v, ok := n.Attributes["enabled"]; ok && !isTruthyAttr(v) {
			disabled = true
		}
		if disabled {
			n.InteractionStates = n.InteractionStates.With(fyrebridge.InteractionDisabled)
		} else {
			n.InteractionStates = n.InteractionStates.Without(fyrebridge.InteractionDisabled)
		}
	}
	if attrName == "checked" || attrName == "selected" || attrName == "isOn" {
		checked := false
		if !removed {
			if v, ok := n.Attributes[attrName]; ok {
				checked = isTruthyAttr(v)
			}
		} else {
			for _, k := range []string{"checked", "selected", "isOn"} {
				if v, ok := n.Attributes[k]; ok {
					checked = isTruthyAttr(v)
					break
				}
			}
		}
		if n.ControlState != nil && n.ControlState.Kind == fyrebridge.ControlStateBool {
			n.ControlState.Bool = checked
		}
		if checked {
			n.InteractionStates = n.InteractionStates.With(fyrebridge.InteractionChecked)
		} else {
			n.InteractionStates = n.InteractionStates.Without(fyrebridge.InteractionChecked)
		}
	}
}

func isTruthyAttr(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "false", "0", "no", "off":
		return false
	default:
		return true
	}
}

// Root returns a thread-safe deep snapshot of the root node.
func (s *Store) Root() *fyrebridge.SubtreeNode {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.root.Clone()
}

// Body returns a thread-safe snapshot of the rendered body subtree
// (unwrapping `<vml><body>` when in full-document mode).
func (s *Store) Body() *fyrebridge.SubtreeNode {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.root == nil {
		return nil
	}
	if s.root.Kind == fyrebridge.NodeKindElement && s.root.Tag == "vml" {
		for _, ch := range s.root.Children {
			if ch != nil && ch.Kind == fyrebridge.NodeKindElement && ch.Tag == "body" {
				return ch.Clone()
			}
		}
	}
	return s.root.Clone()
}

// Node returns a snapshot of the node with the given NodeID via O(1) index lookup.
func (s *Store) Node(id fyrebridge.NodeID) *fyrebridge.SubtreeNode {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := s.nodesByID[id]
	if n == nil {
		return nil
	}
	return n.Clone()
}

// ParentID returns the parent NodeID for childID (0 if root or absent).
func (s *Store) ParentID(childID fyrebridge.NodeID) fyrebridge.NodeID {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.parentByID[childID]
}

// FindByAttrID finds the first node whose `id` attribute matches domID.
func (s *Store) FindByAttrID(domID string) *fyrebridge.SubtreeNode {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.root == nil {
		return nil
	}
	return s.root.FindByAttrID(domID).Clone()
}

// NodeCount returns the total number of live indexed nodes in the tree.
func (s *Store) NodeCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.nodesByID)
}

// Revision returns the latest applied RenderCommit revision.
func (s *Store) Revision() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.revision
}

// CommitCount returns the number of RenderCommits applied to this store.
func (s *Store) CommitCount() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.commitCount
}

// LastOpCount returns the number of ops in the most recent RenderCommit.
func (s *Store) LastOpCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastOpCount
}

// LastApplyDuration returns the execution time of the most recent ApplyCommit call.
func (s *Store) LastApplyDuration() time.Duration {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastApplyDuration
}

// FocusedNodeID returns the currently focused node ID (0 if none).
func (s *Store) FocusedNodeID() fyrebridge.NodeID {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.focusedNodeID
}

// StyleTable returns a copy of the latest interned VSS style table.
func (s *Store) StyleTable() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, len(s.styleTable))
	copy(out, s.styleTable)
	return out
}

// SetRenderDiagnostics replaces the renderer-pass diagnostics without
// disturbing commit-level diagnostics.
func (s *Store) SetRenderDiagnostics(diags []fyrebridge.Diagnostic) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(diags) == 0 {
		s.renderDiagnostics = nil
		return
	}
	s.renderDiagnostics = make([]fyrebridge.Diagnostic, len(diags))
	copy(s.renderDiagnostics, diags)
}

// RecordDiagnostic appends a structured diagnostic to the render diagnostics list.
func (s *Store) RecordDiagnostic(d fyrebridge.Diagnostic) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.renderDiagnostics = append(s.renderDiagnostics, d)
}

// Diagnostics returns all commit + render diagnostics currently active on the store.
func (s *Store) Diagnostics() []fyrebridge.Diagnostic {
	s.mu.RLock()
	defer s.mu.RUnlock()
	total := len(s.commitDiagnostics) + len(s.renderDiagnostics)
	if total == 0 {
		return nil
	}
	out := make([]fyrebridge.Diagnostic, 0, total)
	out = append(out, s.commitDiagnostics...)
	out = append(out, s.renderDiagnostics...)
	return out
}

// DiagnosticCount returns the total count of active commit + render diagnostics.
func (s *Store) DiagnosticCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.commitDiagnostics) + len(s.renderDiagnostics)
}

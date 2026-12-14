// Package fyrebubbletea implements the native Bubble Tea v2 + Lip Gloss v2 +
// Bubbles v2 renderer, reactive DOM store, Lip Gloss modifier parser, and tab
// session engine for Fyre (`text/bubbletea+vml`, `text/bubbletea+vss`).
package fyrebubbletea

import (
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/fyre-project/fyre-bubbletea/pkg/fyrebridge"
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

// CommitApplyStatus classifies the outcome of Store.ApplyCommit.
type CommitApplyStatus uint8

const (
	// CommitApplied indicates the commit passed validation and atomically mutated the store.
	CommitApplied CommitApplyStatus = iota
	// CommitIgnoredDuplicate indicates a duplicate sequence number was idempotently ignored.
	CommitIgnoredDuplicate
	// CommitRejected indicates a sequence error (0 or gap) or structural violation rolled back the batch.
	CommitRejected
)

// CommitApplyResult reports the structured outcome of Store.ApplyCommit.
type CommitApplyResult struct {
	Status        CommitApplyStatus
	RequestResync bool
	Diagnostic    *fyrebridge.Diagnostic
}

// Store maintains a tab's live VML DOM tree, O(1) node index, interned VSS
// style table, scroll targets, monotonic sequence tracking, unidirectional
// control edit reconciliation, cached read-only body snapshot, and diagnostics.
type Store struct {
	mu                    sync.RWMutex
	root                  *fyrebridge.SubtreeNode
	cachedBody            *fyrebridge.SubtreeNode
	nodesByID             map[fyrebridge.NodeID]*fyrebridge.SubtreeNode
	parentByID            map[fyrebridge.NodeID]fyrebridge.NodeID
	detached              map[fyrebridge.NodeID]*fyrebridge.SubtreeNode
	scrollPositions       map[fyrebridge.NodeID]ScrollPosition
	pendingDocScroll      *ScrollPosition
	pendingScrollIntoView *PendingScrollIntoView
	localEditRevs         map[fyrebridge.NodeID]uint64
	localDrafts           map[fyrebridge.NodeID]fyrebridge.ControlState
	styleTable            []string
	focusedNodeID         fyrebridge.NodeID
	lastAppliedSeq        uint64
	awaitingResync        bool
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
		localEditRevs:   make(map[fyrebridge.NodeID]uint64),
		localDrafts:     make(map[fyrebridge.NodeID]fyrebridge.ControlState),
	}
}

// NextCommitSequence computes the next expected commit sequence number with
// u64 wraparound (`math.MaxUint64 -> 1`, skipping reserved sequence `0`).
func NextCommitSequence(last uint64) uint64 {
	if last == math.MaxUint64 {
		return 1
	}
	return last + 1
}

// RuneIndexToUTF16 converts a rune cursor offset in s to a UTF-16 code unit offset.
func RuneIndexToUTF16(s string, runeIdx int) int32 {
	if runeIdx <= 0 {
		return 0
	}
	var units int32
	i := 0
	for _, r := range s {
		if i >= runeIdx {
			break
		}
		if r >= 0x10000 {
			r1, r2 := utf16.EncodeRune(r)
			if r1 != 0xFFFD || r2 != 0xFFFD {
				units += 2
			} else {
				units++
			}
		} else {
			units++
		}
		i++
	}
	return units
}

// MarkAwaitingResync allows the next ResetDocument commit with any non-zero
// sequence number to resynchronize the store after a sequence gap.
func (s *Store) MarkAwaitingResync() {
	s.mu.Lock()
	s.awaitingResync = true
	s.mu.Unlock()
}

// SeedSequenceForTest initializes lastAppliedSeq and root for deterministic
// wraparound and sequence conformance testing (only for non-zero seq).
func (s *Store) SeedState(lastSeq uint64, root *fyrebridge.SubtreeNode) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.applyReplaceRootLocked(fyrebridge.ReplaceRootOp{Root: root})
	s.lastAppliedSeq = lastSeq
	s.awaitingResync = false
	s.cachedBody = nil
}

// ApplyCommit atomically validates and applies every RenderOp in commit.
//
// Sequencing invariants (client-spec v1.2.0):
//   - Sequence == 0 is ALWAYS rejected with FYRE-BRIDGE-001 + RequestResync and zero mutation.
//   - Duplicate sequence == lastAppliedSeq is idempotently ignored with zero mutation.
//   - Expected next sequence wraps math.MaxUint64 -> 1 (never 0).
//   - Sequence gaps are rejected WITHOUT mutating the live store, emitting FYRE-BRIDGE-001
//     and requesting resync (unless awaitingResync and commit contains ReplaceRootOp).
//   - Structural errors (duplicate node ID, missing parent, ancestor cycle) roll back the
//     ENTIRE commit batch with zero mutation, leaving lastAppliedSeq unchanged.
func (s *Store) ApplyCommit(commit fyrebridge.RenderCommit) CommitApplyResult {
	start := time.Now()

	s.mu.Lock()
	defer s.mu.Unlock()

	if commit.Revision == 0 {
		diag := fyrebridge.Diagnostic{
			Severity: fyrebridge.DiagnosticError,
			Code:     fyrebridge.DiagBridgeSeqGap,
			Message:  fmt.Sprintf("commit sequence 0 is reserved/invalid on tab %d; requesting resync", commit.TabID),
		}
		s.renderDiagnostics = append(s.renderDiagnostics, diag)
		return CommitApplyResult{
			Status:        CommitRejected,
			RequestResync: true,
			Diagnostic:    &diag,
		}
	}

	hasReset := false
	hasStructural := false
	for _, op := range commit.Ops {
		switch op.(type) {
		case fyrebridge.ReplaceRootOp:
			hasReset = true
			hasStructural = true
		case fyrebridge.CreateNodeOp, fyrebridge.InsertChildOp, fyrebridge.RemoveNodeOp:
			hasStructural = true
		}
	}

	if s.lastAppliedSeq > 0 {
		if commit.Revision == s.lastAppliedSeq {
			return CommitApplyResult{Status: CommitIgnoredDuplicate}
		}
		expected := NextCommitSequence(s.lastAppliedSeq)
		if commit.Revision != expected {
			if !(s.awaitingResync && hasReset) {
				diag := fyrebridge.Diagnostic{
					Severity: fyrebridge.DiagnosticError,
					Code:     fyrebridge.DiagBridgeSeqGap,
					Message:  fmt.Sprintf("commit sequence discontinuity on tab %d: expected %d, got %d; rejecting commit and requesting resync", commit.TabID, expected, commit.Revision),
				}
				s.renderDiagnostics = append(s.renderDiagnostics, diag)
				return CommitApplyResult{
					Status:        CommitRejected,
					RequestResync: true,
					Diagnostic:    &diag,
				}
			}
		}
	}

	if hasStructural {
		if err := s.applyStructuralBatchAtomicallyLocked(commit); err != nil {
			diag := fyrebridge.Diagnostic{
				Severity: fyrebridge.DiagnosticError,
				Code:     fyrebridge.DiagBridgeSeqGap,
				Message:  fmt.Sprintf("atomic commit batch rejected on tab %d (seq=%d): %v", commit.TabID, commit.Revision, err),
			}
			s.renderDiagnostics = append(s.renderDiagnostics, diag)
			return CommitApplyResult{
				Status:        CommitRejected,
				RequestResync: true,
				Diagnostic:    &diag,
			}
		}
	} else {
		// Fast path: non-structural ops cannot create duplicate IDs, missing parents, or cycles.
		if len(commit.StyleTable) > 0 {
			s.styleTable = make([]string, len(commit.StyleTable))
			copy(s.styleTable, commit.StyleTable)
		}
		styleLookup := commit.StyleTable
		if len(styleLookup) == 0 {
			styleLookup = s.styleTable
		}
		for _, op := range commit.Ops {
			s.applyNonStructuralOpLocked(op, styleLookup)
		}
	}

	if hasReset {
		s.commitDiagnostics = append([]fyrebridge.Diagnostic(nil), commit.Diagnostics...)
		s.renderDiagnostics = nil
	} else if len(commit.Diagnostics) > 0 {
		s.commitDiagnostics = append(s.commitDiagnostics, commit.Diagnostics...)
	}

	s.lastAppliedSeq = commit.Revision
	s.awaitingResync = false
	s.cachedBody = nil
	s.commitCount++
	s.lastOpCount = len(commit.Ops)
	s.lastApplyDuration = time.Since(start)
	return CommitApplyResult{Status: CommitApplied}
}

func (s *Store) applyNonStructuralOpLocked(op fyrebridge.RenderOp, styleLookup []string) {
	switch o := op.(type) {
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

// applyStructuralBatchAtomicallyLocked executes a commit containing structural ops
// against an isolated staged Store copy so ANY failure (duplicate ID, missing parent,
// ancestor/cycle reference) leaves the live Store 100% untouched.
func (s *Store) applyStructuralBatchAtomicallyLocked(commit fyrebridge.RenderCommit) error {
	// Optimization: if the first op is ReplaceRootOp, we don't need to clone the old tree!
	startsWithReset := len(commit.Ops) > 0
	if startsWithReset {
		_, startsWithReset = commit.Ops[0].(fyrebridge.ReplaceRootOp)
	}

	staged := &Store{
		nodesByID:       make(map[fyrebridge.NodeID]*fyrebridge.SubtreeNode),
		parentByID:      make(map[fyrebridge.NodeID]fyrebridge.NodeID),
		detached:        make(map[fyrebridge.NodeID]*fyrebridge.SubtreeNode),
		scrollPositions: make(map[fyrebridge.NodeID]ScrollPosition),
		localEditRevs:   make(map[fyrebridge.NodeID]uint64),
		localDrafts:     make(map[fyrebridge.NodeID]fyrebridge.ControlState),
	}

	if !startsWithReset {
		if s.root != nil {
			staged.root = s.root.Clone()
			staged.indexSubtreeLocked(staged.root, 0)
		}
		for id, n := range s.detached {
			staged.detached[id] = n.Clone()
		}
		for id, pos := range s.scrollPositions {
			staged.scrollPositions[id] = pos
		}
		if s.pendingDocScroll != nil {
			cp := *s.pendingDocScroll
			staged.pendingDocScroll = &cp
		}
		if s.pendingScrollIntoView != nil {
			cp := *s.pendingScrollIntoView
			staged.pendingScrollIntoView = &cp
		}
		for id, rev := range s.localEditRevs {
			staged.localEditRevs[id] = rev
		}
		for id, draft := range s.localDrafts {
			staged.localDrafts[id] = draft.Clone()
		}
		staged.focusedNodeID = s.focusedNodeID
	}

	if len(commit.StyleTable) > 0 {
		staged.styleTable = make([]string, len(commit.StyleTable))
		copy(staged.styleTable, commit.StyleTable)
	} else if len(s.styleTable) > 0 {
		staged.styleTable = make([]string, len(s.styleTable))
		copy(staged.styleTable, s.styleTable)
	}
	styleLookup := staged.styleTable

	for _, op := range commit.Ops {
		switch o := op.(type) {
		case fyrebridge.ReplaceRootOp:
			if err := validateSubtreeUniqueIDs(o.Root, nil); err != nil {
				return err
			}
			staged.applyReplaceRootLocked(o)
		case fyrebridge.CreateNodeOp:
			if o.Node == nil || o.Node.ID == 0 {
				return fmt.Errorf("CreateNodeOp missing non-zero node ID")
			}
			if err := validateSubtreeUniqueIDs(o.Node, staged.nodesByID); err != nil {
				return err
			}
			staged.applyCreateNodeLocked(o)
		case fyrebridge.InsertChildOp:
			if err := staged.applyInsertChildValidatedLocked(o); err != nil {
				return err
			}
		case fyrebridge.RemoveNodeOp:
			staged.applyRemoveNodeLocked(o)
		default:
			staged.applyNonStructuralOpLocked(op, styleLookup)
		}
	}

	// Commit staged state atomically into live store.
	s.root = staged.root
	s.nodesByID = staged.nodesByID
	s.parentByID = staged.parentByID
	s.detached = staged.detached
	s.scrollPositions = staged.scrollPositions
	s.pendingDocScroll = staged.pendingDocScroll
	s.pendingScrollIntoView = staged.pendingScrollIntoView
	s.localEditRevs = staged.localEditRevs
	s.localDrafts = staged.localDrafts
	s.styleTable = staged.styleTable
	s.focusedNodeID = staged.focusedNodeID
	return nil
}

func validateSubtreeUniqueIDs(root *fyrebridge.SubtreeNode, existing map[fyrebridge.NodeID]*fyrebridge.SubtreeNode) error {
	if root == nil {
		return nil
	}
	seen := make(map[fyrebridge.NodeID]struct{})
	stack := []*fyrebridge.SubtreeNode{root}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if n == nil {
			continue
		}
		if n.ID != 0 {
			if _, dup := seen[n.ID]; dup {
				return fmt.Errorf("duplicate node ID %d within subtree", n.ID)
			}
			if existing != nil {
				if _, exists := existing[n.ID]; exists {
					return fmt.Errorf("node ID %d already exists in live tree", n.ID)
				}
			}
			seen[n.ID] = struct{}{}
		}
		for i := len(n.Children) - 1; i >= 0; i-- {
			if n.Children[i] != nil {
				stack = append(stack, n.Children[i])
			}
		}
	}
	return nil
}

func (s *Store) applyReplaceRootLocked(op fyrebridge.ReplaceRootOp) {
	s.nodesByID = make(map[fyrebridge.NodeID]*fyrebridge.SubtreeNode)
	s.parentByID = make(map[fyrebridge.NodeID]fyrebridge.NodeID)
	s.detached = make(map[fyrebridge.NodeID]*fyrebridge.SubtreeNode)
	s.scrollPositions = make(map[fyrebridge.NodeID]ScrollPosition)
	s.localEditRevs = make(map[fyrebridge.NodeID]uint64)
	s.localDrafts = make(map[fyrebridge.NodeID]fyrebridge.ControlState)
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

func (s *Store) applyInsertChildValidatedLocked(op fyrebridge.InsertChildOp) error {
	parent := s.nodesByID[op.ParentID]
	parentInTree := parent != nil
	if parent == nil {
		parent = s.detached[op.ParentID]
	}
	if parent == nil {
		return fmt.Errorf("InsertChildOp missing parent node %d", op.ParentID)
	}

	var child *fyrebridge.SubtreeNode
	if op.Node != nil {
		if err := validateSubtreeUniqueIDs(op.Node, s.nodesByID); err != nil {
			return err
		}
		child = op.Node.Clone()
		delete(s.detached, child.ID)
	} else if op.ChildID != 0 {
		if staged, ok := s.detached[op.ChildID]; ok {
			if err := validateSubtreeUniqueIDs(staged, s.nodesByID); err != nil {
				return err
			}
			child = staged
			delete(s.detached, op.ChildID)
		} else if existing := s.nodesByID[op.ChildID]; existing != nil {
			if s.isAncestorOrSelfLocked(existing.ID, parent.ID) {
				return fmt.Errorf("InsertChildOp cycle: node %d is ancestor or self of parent %d", existing.ID, parent.ID)
			}
			s.detachFromParentLocked(existing.ID)
			child = existing
		} else {
			return fmt.Errorf("InsertChildOp missing child node %d", op.ChildID)
		}
	} else {
		return fmt.Errorf("InsertChildOp missing both Node and ChildID")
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

	if parentInTree {
		s.indexSubtreeLocked(child, parent.ID)
	}
	return nil
}

func (s *Store) applyRemoveNodeLocked(op fyrebridge.RemoveNodeOp) {
	if op.NodeID == 0 {
		return
	}
	delete(s.detached, op.NodeID)
	delete(s.localEditRevs, op.NodeID)
	delete(s.localDrafts, op.NodeID)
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

// RecordLocalEdit records an in-flight unidirectional control edit for nodeID,
// returning the monotonically increasing per-control edit_revision to send in
// InputEvent.EditControl. It NEVER mutates DOM attributes on nodeID.
func (s *Store) RecordLocalEdit(nodeID fyrebridge.NodeID, state fyrebridge.ControlState) uint64 {
	if nodeID == 0 {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rev := s.localEditRevs[nodeID] + 1
	s.localEditRevs[nodeID] = rev
	cp := state.Clone()
	s.localDrafts[nodeID] = cp

	// Reflect the in-flight draft control state for immediate TUI rendering
	// without touching node.Attributes (strict unidirectional data flow).
	if n := s.lookupNodeLocked(nodeID); n != nil {
		n.ControlState = &cp
		if cp.Kind == fyrebridge.ControlStateBool {
			if cp.Bool {
				n.InteractionStates = n.InteractionStates.With(fyrebridge.InteractionChecked)
			} else {
				n.InteractionStates = n.InteractionStates.Without(fyrebridge.InteractionChecked)
			}
		}
		s.cachedBody = nil
	}
	return rev
}

// LocalEditRevision returns the latest local edit_revision issued for nodeID.
func (s *Store) LocalEditRevision(nodeID fyrebridge.NodeID) uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.localEditRevs[nodeID]
}

// applySetControlStateLocked reconciles an incoming SetControlStateOp against
// in-flight local edits using AcknowledgedEditRevision (client-spec v1.2.0):
//   - ack == 0: authoritative server override -> ALWAYS applies & clears draft.
//   - 0 < ack < localEditRev: stale echo -> ignored so in-flight typing isn't clobbered.
//   - ack >= localEditRev: confirmed echo -> applies & clears draft.
func (s *Store) applySetControlStateLocked(op fyrebridge.SetControlStateOp) {
	n := s.lookupNodeLocked(op.NodeID)
	if n == nil {
		return
	}
	localRev := s.localEditRevs[op.NodeID]
	if op.AcknowledgedEditRevision != 0 && op.AcknowledgedEditRevision < localRev {
		// Stale echo behind newer local in-flight edits; preserve local draft.
		return
	}
	delete(s.localDrafts, op.NodeID)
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

// ShrinkIfNeeded compacts internal O(1) index maps, drops cached render
// snapshots, and clears empty detached staging buffers under memory pressure.
func (s *Store) ShrinkIfNeeded() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.cachedBody = nil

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
		delete(s.localEditRevs, n.ID)
		delete(s.localDrafts, n.ID)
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

// Body returns a thread-safe deep snapshot of the rendered body subtree
// (unwrapping `<vml><body>` when in full-document mode).
func (s *Store) Body() *fyrebridge.SubtreeNode {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.extractBodyLocked().Clone()
}

// BodySnapshot returns a cached read-only snapshot of the rendered body subtree
// without cloning on repeated render ticks when the DOM has not changed.
// Callers MUST NOT mutate the returned tree.
func (s *Store) BodySnapshot() *fyrebridge.SubtreeNode {
	s.mu.RLock()
	if s.cachedBody != nil {
		snap := s.cachedBody
		s.mu.RUnlock()
		return snap
	}
	if s.root == nil {
		s.mu.RUnlock()
		return nil
	}
	s.mu.RUnlock()

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cachedBody != nil {
		return s.cachedBody
	}
	body := s.extractBodyLocked()
	if body == nil {
		return nil
	}
	s.cachedBody = body.Clone()
	return s.cachedBody
}

func (s *Store) extractBodyLocked() *fyrebridge.SubtreeNode {
	if s.root == nil {
		return nil
	}
	if s.root.Kind == fyrebridge.NodeKindElement && s.root.Tag == "vml" {
		for _, ch := range s.root.Children {
			if ch != nil && ch.Kind == fyrebridge.NodeKindElement && ch.Tag == "body" {
				return ch
			}
		}
	}
	return s.root
}

// NodeTextContent returns the trimmed descendant text content of node id
// without allocating a deep SubtreeNode clone.
func (s *Store) NodeTextContent(id fyrebridge.NodeID) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := s.nodesByID[id]
	if n == nil {
		return ""
	}
	return strings.TrimSpace(n.TextContent())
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

// Revision returns the latest applied RenderCommit sequence number.
func (s *Store) Revision() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastAppliedSeq
}

// LastAppliedSequence returns the latest applied RenderCommit sequence number.
func (s *Store) LastAppliedSequence() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastAppliedSeq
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

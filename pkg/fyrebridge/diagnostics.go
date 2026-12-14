package fyrebridge

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
)

// Unified Fyre Client Diagnostic Taxonomy (`FYRE-*`, client-spec v1.2.0 §11.1).
const (
	DiagTagUnknown          = "FYRE-TAG-001"
	DiagTagCasing           = "FYRE-TAG-002"
	DiagTagMissingSlot      = "FYRE-TAG-003"
	DiagTagReserved         = "FYRE-TAG-004"
	DiagModUnknown          = "FYRE-MOD-001"
	DiagModInvalidArg       = "FYRE-MOD-002"
	DiagModContextMismatch  = "FYRE-MOD-003"
	DiagModLimitExceeded    = "FYRE-MOD-004"
	DiagModDisallowedSyntax = "FYRE-MOD-004"
	DiagAttrSanitized       = "FYRE-ATTR-001"
	DiagViewPanic           = "FYRE-VIEW-001"
	DiagEventInvalidJSON    = "FYRE-EVT-001"
	DiagEventDropped        = "FYRE-EVT-002"
	DiagNavInvalid          = "FYRE-NAV-003"
	DiagBridgeSeqGap        = "FYRE-BRIDGE-001"
	DiagConsole             = "FYRE-CONSOLE-001"
	DiagDevTools            = "FYRE-DEVTOOLS-001"
	DiagFontLoad            = "FYRE-FONT-001"
	DiagFontFormat          = "FYRE-FONT-002"
	DiagLifecycle           = "FYRE-LIFECYCLE-001"
)

// DefaultDiagnosticDedupeCapacity is the bounded ring capacity of the
// diagnostic deduplication ring buffer (1024 keys).
const DefaultDiagnosticDedupeCapacity = 1024

// DiagnosticSink collects structured FYRE-* diagnostics with a bounded 1024-key
// FIFO deduplication ring and an optional stderr (or custom io.Writer) sink.
type DiagnosticSink struct {
	mu           sync.Mutex
	capacity     int
	ring         []string
	ringIdx      int
	seen         map[string]struct{}
	records      []Diagnostic
	maxRecords   int
	stderrWriter io.Writer
	stderrOn     bool
}

// NewDiagnosticSink creates a DiagnosticSink with the canonical 1024-key dedupe ring.
// If the environment variable FYRE_DIAGNOSTICS_STDERR is truthy ("1" or "true"),
// diagnostics are mirrored to os.Stderr automatically.
func NewDiagnosticSink() *DiagnosticSink {
	stderrOn := false
	if v := strings.ToLower(strings.TrimSpace(os.Getenv("FYRE_DIAGNOSTICS_STDERR"))); v == "1" || v == "true" {
		stderrOn = true
	}
	return NewDiagnosticSinkWithCapacity(DefaultDiagnosticDedupeCapacity, os.Stderr, stderrOn)
}

// NewDiagnosticSinkWithCapacity constructs a DiagnosticSink with custom ring
// capacity and optional writer mirroring.
func NewDiagnosticSinkWithCapacity(capacity int, w io.Writer, enableStderr bool) *DiagnosticSink {
	if capacity <= 0 {
		capacity = DefaultDiagnosticDedupeCapacity
	}
	return &DiagnosticSink{
		capacity:     capacity,
		ring:         make([]string, capacity),
		seen:         make(map[string]struct{}, capacity),
		maxRecords:   capacity,
		stderrWriter: w,
		stderrOn:     enableStderr && w != nil,
	}
}

// SetStderrSink enables or disables mirroring deduplicated diagnostics to w.
func (s *DiagnosticSink) SetStderrSink(w io.Writer, enabled bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.stderrWriter = w
	s.stderrOn = enabled && w != nil
	s.mu.Unlock()
}

// Emit records d if its deduplication key (code|nodeID|message) is not already
// present in the 1024-key dedupe ring. Returns true if d was newly emitted.
func (s *DiagnosticSink) Emit(d Diagnostic) bool {
	if s == nil {
		return false
	}
	key := d.Code + "|" + strconv.FormatUint(uint64(d.NodeID), 10) + "|" + d.Message

	s.mu.Lock()
	if _, exists := s.seen[key]; exists {
		s.mu.Unlock()
		return false
	}
	// Evict oldest key at ringIdx if occupied.
	if old := s.ring[s.ringIdx]; old != "" {
		delete(s.seen, old)
	}
	s.ring[s.ringIdx] = key
	s.ringIdx = (s.ringIdx + 1) % s.capacity
	s.seen[key] = struct{}{}

	if len(s.records) >= s.maxRecords {
		copy(s.records, s.records[1:])
		s.records[len(s.records)-1] = d
	} else {
		s.records = append(s.records, d)
	}

	w := s.stderrWriter
	writeStderr := s.stderrOn && w != nil
	s.mu.Unlock()

	if writeStderr {
		_, _ = fmt.Fprintf(w, "[%s] (%s) node=%d: %s\n", d.Code, d.Severity.String(), d.NodeID, d.Message)
	}
	return true
}

// Records returns a copy of all emitted deduplicated diagnostics.
func (s *DiagnosticSink) Records() []Diagnostic {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.records) == 0 {
		return nil
	}
	out := make([]Diagnostic, len(s.records))
	copy(out, s.records)
	return out
}

// Count returns the number of recorded diagnostics currently retained.
func (s *DiagnosticSink) Count() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.records)
}

// Clear resets the dedupe ring and recorded diagnostics.
func (s *DiagnosticSink) Clear() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.ring = make([]string, s.capacity)
	s.ringIdx = 0
	s.seen = make(map[string]struct{}, s.capacity)
	s.records = nil
	s.mu.Unlock()
}

// DedupeKeyCount returns the number of unique keys currently resident in the ring.
func (s *DiagnosticSink) DedupeKeyCount() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.seen)
}

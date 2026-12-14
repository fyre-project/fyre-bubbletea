package fyrebubbletea

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/fyre-project/fyre-bubbletea/pkg/fyrebridge"
)

func resolveTCKDir(t *testing.T) string {
	t.Helper()
	if env := strings.TrimSpace(os.Getenv("FYRE_TCK_DIR")); env != "" {
		if st, err := os.Stat(filepath.Join(env, "fixtures", "wire", "manifest.json")); err == nil && !st.IsDir() {
			return env
		}
		t.Fatalf("FYRE_TCK_DIR=%q does not contain fixtures/wire/manifest.json", env)
	}
	candidates := []string{
		filepath.Join("..", "..", "..", "fyre-tck"),
		filepath.Join("..", "..", "fyre-tck"),
		filepath.Join("..", "fyre-tck"),
	}
	for _, c := range candidates {
		if st, err := os.Stat(filepath.Join(c, "fixtures", "wire", "manifest.json")); err == nil && !st.IsDir() {
			abs, err := filepath.Abs(c)
			if err == nil {
				return abs
			}
			return c
		}
	}
	t.Skip("FYRE_TCK_DIR not set and sibling fyre-tck checkout not found")
	return ""
}

func wireErrorCode(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, fyrebridge.ErrWireInvalidMagic):
		return "InvalidMagic"
	case errors.Is(err, fyrebridge.ErrWireInvalidTag):
		return "InvalidTag"
	case errors.Is(err, fyrebridge.ErrWireInvalidUTF8):
		return "InvalidUtf8"
	case errors.Is(err, fyrebridge.ErrWireLimitExceeded):
		return "LimitExceeded"
	case errors.Is(err, fyrebridge.ErrWireTrailingBytes):
		return "TrailingBytes"
	case errors.Is(err, fyrebridge.ErrWireUnexpectedEOF):
		return "UnexpectedEof"
	default:
		return err.Error()
	}
}

func TestTCKWireFixtures(t *testing.T) {
	tckDir := resolveTCKDir(t)
	wireDir := filepath.Join(tckDir, "fixtures", "wire")

	manifestRaw, err := os.ReadFile(filepath.Join(wireDir, "manifest.json"))
	if err != nil {
		t.Fatalf("read manifest.json: %v", err)
	}
	var manifest struct {
		Valid []struct {
			Name       string `json:"name"`
			Bin        string `json:"bin"`
			JSON       string `json:"json"`
			RecordKind string `json:"record_kind"`
			ByteLength int    `json:"byte_length"`
			SHA256     string `json:"sha256"`
		} `json:"valid"`
		Invalid []struct {
			Name           string   `json:"name"`
			Bin            string   `json:"bin"`
			RecordKind     string   `json:"record_kind"`
			ExpectedErrors []string `json:"expected_errors"`
		} `json:"invalid"`
	}
	if err := json.Unmarshal(manifestRaw, &manifest); err != nil {
		t.Fatalf("unmarshal manifest.json: %v", err)
	}
	if len(manifest.Valid) < 7 || len(manifest.Invalid) < 8 {
		t.Fatalf("unexpected fixture counts: valid=%d invalid=%d", len(manifest.Valid), len(manifest.Invalid))
	}

	// 1. Valid wire fixtures
	for _, entry := range manifest.Valid {
		entry := entry
		t.Run("valid/"+entry.Name, func(t *testing.T) {
			binBytes, err := os.ReadFile(filepath.Join(wireDir, entry.Bin))
			if err != nil {
				t.Fatalf("read %s: %v", entry.Bin, err)
			}
			if len(binBytes) != entry.ByteLength {
				t.Fatalf("%s byte_length=%d, want %d", entry.Bin, len(binBytes), entry.ByteLength)
			}
			sum := sha256.Sum256(binBytes)
			if got := hex.EncodeToString(sum[:]); got != entry.SHA256 {
				t.Fatalf("%s sha256=%s, want %s", entry.Bin, got, entry.SHA256)
			}
			jsonRaw, err := os.ReadFile(filepath.Join(wireDir, entry.JSON))
			if err != nil {
				t.Fatalf("read %s: %v", entry.JSON, err)
			}

			switch entry.RecordKind {
			case "RenderCommit":
				commit, err := fyrebridge.DecodeRenderCommitWire(binBytes)
				if err != nil {
					t.Fatalf("DecodeRenderCommitWire(%s): %v", entry.Name, err)
				}
				switch entry.Name {
				case "render_commit_basic":
					var exp struct {
						TabID      uint64   `json:"tab_id"`
						Sequence   uint64   `json:"sequence"`
						StyleTable []string `json:"style_table"`
						Ops        []any    `json:"ops"`
					}
					if err := json.Unmarshal(jsonRaw, &exp); err != nil {
						t.Fatal(err)
					}
					if uint64(commit.TabID) != exp.TabID || commit.Revision != exp.Sequence {
						t.Fatalf("tab/seq mismatch: got (%d,%d), want (%d,%d)", commit.TabID, commit.Revision, exp.TabID, exp.Sequence)
					}
					if len(commit.StyleTable) != len(exp.StyleTable) {
						t.Fatalf("style_table len=%d, want %d", len(commit.StyleTable), len(exp.StyleTable))
					}
					if len(commit.Ops) != len(exp.Ops) {
						t.Fatalf("ops len=%d, want %d", len(commit.Ops), len(exp.Ops))
					}
					cs1, ok := commit.Ops[2].(fyrebridge.SetControlStateOp)
					if !ok || cs1.AcknowledgedEditRevision != 42 || cs1.State.Text != "Fyre 🚀" {
						t.Fatalf("unexpected op[2]: %+v", commit.Ops[2])
					}
					if cs1.State.SelectionStart == nil || *cs1.State.SelectionStart != 7 {
						t.Fatalf("expected UTF-16 selection start 7, got %+v", cs1.State.SelectionStart)
					}
					cs2, ok := commit.Ops[3].(fyrebridge.SetControlStateOp)
					if !ok || cs2.AcknowledgedEditRevision != 0 || !cs2.State.Bool {
						t.Fatalf("unexpected op[3]: %+v", commit.Ops[3])
					}

				case "render_commit_u64_max":
					if uint64(commit.TabID) != math.MaxUint64 || commit.Revision != math.MaxUint64 {
						t.Fatalf("u64_max tab/seq mismatch: (%d, %d)", commit.TabID, commit.Revision)
					}
					resetOp, ok := commit.Ops[0].(fyrebridge.ReplaceRootOp)
					if !ok || uint64(resetOp.Root.ID) != math.MaxUint64 {
						t.Fatalf("expected root ID u64::MAX, got %+v", commit.Ops[0])
					}
					csOp, ok := commit.Ops[1].(fyrebridge.SetControlStateOp)
					if !ok || csOp.AcknowledgedEditRevision != math.MaxUint64 || csOp.State.Number != 99.5 {
						t.Fatalf("unexpected u64_max SetControlStateOp: %+v", commit.Ops[1])
					}

				case "deep_tree_2000":
					var exp struct {
						Depth    int    `json:"depth"`
						LeafID   uint64 `json:"leaf_id"`
						LeafText string `json:"leaf_text"`
					}
					if err := json.Unmarshal(jsonRaw, &exp); err != nil {
						t.Fatal(err)
					}
					resetOp, ok := commit.Ops[0].(fyrebridge.ReplaceRootOp)
					if !ok || resetOp.Root == nil {
						t.Fatalf("expected ReplaceRootOp in deep_tree_2000")
					}
					cur := resetOp.Root
					steps := 0
					for len(cur.Children) > 0 {
						cur = cur.Children[0]
						steps++
					}
					if steps != exp.Depth || uint64(cur.ID) != exp.LeafID || cur.Text != exp.LeafText {
						t.Fatalf("deep_tree_2000 mismatch: steps=%d id=%d text=%q", steps, cur.ID, cur.Text)
					}
				}

			case "InputEventBundle":
				var exp struct {
					Count  int `json:"count"`
					Events []struct {
						Tag  int    `json:"tag"`
						Kind string `json:"kind"`
						Hex  string `json:"hex"`
					} `json:"events"`
				}
				if err := json.Unmarshal(jsonRaw, &exp); err != nil {
					t.Fatal(err)
				}
				events, err := fyrebridge.DecodeInputEventBundleWire(binBytes)
				if err != nil {
					t.Fatalf("DecodeInputEventBundleWire: %v", err)
				}
				if len(events) != exp.Count {
					t.Fatalf("event count=%d, want %d", len(events), exp.Count)
				}
				for i, ev := range events {
					reencoded, err := fyrebridge.EncodeInputEventWire(ev)
					if err != nil {
						t.Fatalf("EncodeInputEventWire[%d]: %v", i, err)
					}
					wantBytes, err := hex.DecodeString(exp.Events[i].Hex)
					if err != nil {
						t.Fatal(err)
					}
					if !bytes.Equal(reencoded, wantBytes) {
						t.Fatalf("InputEvent[%d] (%s) wire round-trip mismatch:\n got: %x\nwant: %x", i, exp.Events[i].Kind, reencoded, wantBytes)
					}
				}

			case "FontFacePayload":
				var exp struct {
					NodeID       uint64 `json:"node_id"`
					Family       string `json:"family"`
					Weight       uint16 `json:"weight"`
					Style        uint8  `json:"style"`
					Display      uint8  `json:"display"`
					SrcURL       string `json:"src_url"`
					FontBytesHex string `json:"font_bytes_hex"`
				}
				if err := json.Unmarshal(jsonRaw, &exp); err != nil {
					t.Fatal(err)
				}
				ff, err := fyrebridge.DecodeFontFacePayloadWire(binBytes)
				if err != nil {
					t.Fatalf("DecodeFontFacePayloadWire: %v", err)
				}
				wantFontBytes, _ := hex.DecodeString(exp.FontBytesHex)
				if uint64(ff.NodeID) != exp.NodeID || ff.Family != exp.Family || ff.Weight != exp.Weight ||
					uint8(ff.Style) != exp.Style || uint8(ff.Display) != exp.Display ||
					ff.SrcURL == nil || *ff.SrcURL != exp.SrcURL || !bytes.Equal(ff.FontBytes, wantFontBytes) {
					t.Fatalf("FontFacePayload mismatch: got %+v", ff)
				}
				reenc := fyrebridge.EncodeFontFacePayloadWire(ff)
				if !bytes.Equal(reenc, binBytes) {
					t.Fatalf("FontFacePayload wire round-trip mismatch:\n got: %x\nwant: %x", reenc, binBytes)
				}

			case "CSSEnv":
				var exp struct {
					SafeAreaTop    float64 `json:"safe_area_top"`
					SafeAreaRight  float64 `json:"safe_area_right"`
					SafeAreaBottom float64 `json:"safe_area_bottom"`
					SafeAreaLeft   float64 `json:"safe_area_left"`
					KeyboardHeight float64 `json:"keyboard_height"`
				}
				if err := json.Unmarshal(jsonRaw, &exp); err != nil {
					t.Fatal(err)
				}
				env, err := fyrebridge.DecodeCSSEnvWire(binBytes)
				if err != nil {
					t.Fatalf("DecodeCSSEnvWire: %v", err)
				}
				if env.SafeAreaTop != exp.SafeAreaTop || env.SafeAreaRight != exp.SafeAreaRight ||
					env.SafeAreaBottom != exp.SafeAreaBottom || env.SafeAreaLeft != exp.SafeAreaLeft ||
					env.KeyboardHeight != exp.KeyboardHeight {
					t.Fatalf("CSSEnv mismatch: got %+v, want %+v", env, exp)
				}
				reenc := fyrebridge.EncodeCSSEnvWire(env)
				if !bytes.Equal(reenc, binBytes) {
					t.Fatalf("CSSEnv round-trip mismatch")
				}

			case "DialectManifest":
				var exp struct {
					Dialect         string   `json:"dialect"`
					ContentType     string   `json:"content_type"`
					VSSMediaType    string   `json:"vss_media_type"`
					Elements        []any    `json:"elements"`
					Modifiers       []string `json:"modifiers"`
					NativeFunctions []string `json:"native_functions"`
					CapabilityIDs   []string `json:"capability_ids"`
				}
				if err := json.Unmarshal(jsonRaw, &exp); err != nil {
					t.Fatal(err)
				}
				m, err := fyrebridge.DecodeDialectManifest(binBytes)
				if err != nil {
					t.Fatalf("DecodeDialectManifest: %v", err)
				}
				if m.Dialect != exp.Dialect || m.ContentType != exp.ContentType || m.VSSMediaType != exp.VSSMediaType ||
					len(m.Elements) != len(exp.Elements) || len(m.CapabilityIDs) != len(exp.CapabilityIDs) {
					t.Fatalf("DialectManifest mismatch: got %+v", m)
				}
				reenc := fyrebridge.EncodeDialectManifest(m)
				if !bytes.Equal(reenc, binBytes) {
					t.Fatalf("DialectManifest wire round-trip mismatch")
				}

			default:
				t.Fatalf("unsupported wire record_kind %q", entry.RecordKind)
			}
		})
	}

	// 2. Invalid wire fixtures (all MUST be cleanly rejected with expected error code)
	for _, entry := range manifest.Invalid {
		entry := entry
		t.Run("invalid/"+entry.Name, func(t *testing.T) {
			binBytes, err := os.ReadFile(filepath.Join(wireDir, entry.Bin))
			if err != nil {
				t.Fatalf("read %s: %v", entry.Bin, err)
			}
			var decErr error
			switch entry.RecordKind {
			case "RenderCommit":
				_, decErr = fyrebridge.DecodeRenderCommitWire(binBytes)
			case "InputEvent":
				_, decErr = fyrebridge.DecodeInputEventWire(binBytes)
			default:
				t.Fatalf("unsupported invalid record_kind %q", entry.RecordKind)
			}
			if decErr == nil {
				t.Fatalf("%s: expected error in %v, but decoded cleanly!", entry.Name, entry.ExpectedErrors)
			}
			gotCode := wireErrorCode(decErr)
			matched := false
			for _, want := range entry.ExpectedErrors {
				if gotCode == want {
					matched = true
					break
				}
			}
			if !matched {
				t.Fatalf("%s: got error code %q (%v), want one of %v", entry.Name, gotCode, decErr, entry.ExpectedErrors)
			}
		})
	}
}

type tckNodeJSON struct {
	ID         uint64 `json:"id"`
	Kind       uint8  `json:"kind"`
	TagName    string `json:"tag_name"`
	TextValue  string `json:"text_value"`
	Attributes []struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	} `json:"attributes"`
	Children []tckNodeJSON `json:"children"`
}

func (n tckNodeJSON) toSubtreeNode() *fyrebridge.SubtreeNode {
	attrs := make(map[string]string, len(n.Attributes))
	for _, a := range n.Attributes {
		attrs[a.Key] = a.Value
	}
	kind := fyrebridge.NodeKindElement
	if n.Kind == 2 {
		kind = fyrebridge.NodeKindText
	} else if n.Kind == 0 || n.Kind == 3 {
		kind = fyrebridge.NodeKindFragment
	}
	children := make([]*fyrebridge.SubtreeNode, len(n.Children))
	for i, ch := range n.Children {
		children[i] = ch.toSubtreeNode()
	}
	return &fyrebridge.SubtreeNode{
		ID:         fyrebridge.NodeID(n.ID),
		Kind:       kind,
		Tag:        n.TagName,
		Text:       n.TextValue,
		Attributes: attrs,
		Children:   children,
	}
}

type tckOpJSON struct {
	Op                string       `json:"op"`
	Root              *tckNodeJSON `json:"root"`
	ParentID          uint64       `json:"parent_id"`
	PreviousSiblingID *uint64      `json:"previous_sibling_id"`
	Node              *tckNodeJSON `json:"node"`
	NodeID            uint64       `json:"node_id"`
	Name              string       `json:"name"`
	Value             string       `json:"value"`
	State             *struct {
		Kind           string `json:"kind"`
		Value          string `json:"value"`
		SelectionStart *int32 `json:"selection_start"`
		SelectionEnd   *int32 `json:"selection_end"`
	} `json:"state"`
	AcknowledgedEditRevision uint64 `json:"acknowledged_edit_revision"`
}

func convertTCKOps(raw []tckOpJSON) []fyrebridge.RenderOp {
	var ops []fyrebridge.RenderOp
	for _, o := range raw {
		switch o.Op {
		case "reset_document":
			ops = append(ops, fyrebridge.ReplaceRootOp{Root: o.Root.toSubtreeNode()})
		case "set_attribute":
			ops = append(ops, fyrebridge.SetAttributeOp{
				NodeID: fyrebridge.NodeID(o.NodeID),
				Name:   o.Name,
				Value:  o.Value,
			})
		case "insert_subtree":
			sub := o.Node.toSubtreeNode()
			var afterID fyrebridge.NodeID
			if o.PreviousSiblingID != nil {
				afterID = fyrebridge.NodeID(*o.PreviousSiblingID)
			}
			ops = append(ops,
				fyrebridge.CreateNodeOp{Node: sub},
				fyrebridge.InsertChildOp{
					ParentID: fyrebridge.NodeID(o.ParentID),
					ChildID:  sub.ID,
					AfterID:  afterID,
				},
			)
		case "set_control_state":
			st := fyrebridge.TextControlState(o.State.Value)
			st.SelectionStart = o.State.SelectionStart
			st.SelectionEnd = o.State.SelectionEnd
			ops = append(ops, fyrebridge.SetControlStateOp{
				NodeID:                   fyrebridge.NodeID(o.NodeID),
				State:                    st,
				AcknowledgedEditRevision: o.AcknowledgedEditRevision,
			})
		}
	}
	return ops
}

type tckCommitJSON struct {
	Sequence    uint64      `json:"sequence"`
	SequenceStr string      `json:"sequence_str"`
	Ops         []tckOpJSON `json:"ops"`
}

func (c tckCommitJSON) seq() uint64 {
	if c.SequenceStr != "" {
		v, err := strconv.ParseUint(c.SequenceStr, 10, 64)
		if err == nil {
			return v
		}
	}
	return c.Sequence
}

func TestTCKStoreSequenceAndAtomicity(t *testing.T) {
	tckDir := resolveTCKDir(t)
	raw, err := os.ReadFile(filepath.Join(tckDir, "fixtures", "store", "sequence_and_atomicity.json"))
	if err != nil {
		t.Fatalf("read sequence_and_atomicity.json: %v", err)
	}
	var suite struct {
		Cases []json.RawMessage `json:"cases"`
	}
	if err := json.Unmarshal(raw, &suite); err != nil {
		t.Fatalf("unmarshal sequence_and_atomicity.json: %v", err)
	}
	if len(suite.Cases) != 7 {
		t.Fatalf("expected 7 store conformance cases, got %d", len(suite.Cases))
	}

	for _, caseRaw := range suite.Cases {
		var hdr struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(caseRaw, &hdr); err != nil {
			t.Fatal(err)
		}
		t.Run(hdr.ID, func(t *testing.T) {
			switch hdr.ID {
			case "seq_zero_rejected":
				var tc struct {
					Commits []tckCommitJSON `json:"commits"`
				}
				_ = json.Unmarshal(caseRaw, &tc)
				store := NewStore()
				res := store.ApplyCommit(fyrebridge.RenderCommit{TabID: 1, Revision: tc.Commits[0].seq(), Ops: convertTCKOps(tc.Commits[0].Ops)})
				if res.Status != CommitRejected || !res.RequestResync || res.Diagnostic == nil || res.Diagnostic.Code != fyrebridge.DiagBridgeSeqGap {
					t.Fatalf("seq 0 must be rejected with FYRE-BRIDGE-001 + RequestResync, got %+v", res)
				}
				if store.Revision() != 0 || store.Root() != nil || store.NodeCount() != 0 {
					t.Fatalf("seq 0 mutated store: rev=%d count=%d", store.Revision(), store.NodeCount())
				}

			case "seq_duplicate_ignored":
				var tc struct {
					Commits []tckCommitJSON `json:"commits"`
				}
				_ = json.Unmarshal(caseRaw, &tc)
				store := NewStore()
				r1 := store.ApplyCommit(fyrebridge.RenderCommit{TabID: 1, Revision: tc.Commits[0].seq(), Ops: convertTCKOps(tc.Commits[0].Ops)})
				r2 := store.ApplyCommit(fyrebridge.RenderCommit{TabID: 1, Revision: tc.Commits[1].seq(), Ops: convertTCKOps(tc.Commits[1].Ops)})
				if r1.Status != CommitApplied || r2.Status != CommitIgnoredDuplicate {
					t.Fatalf("expected (Applied, IgnoredDuplicate), got (%v, %v)", r1.Status, r2.Status)
				}
				if store.Revision() != 1 || store.Node(1).Attributes["title"] != "first" {
					t.Fatalf("duplicate seq mutated store: rev=%d attrs=%v", store.Revision(), store.Node(1).Attributes)
				}

			case "seq_gap_rejected_no_mutation":
				var tc struct {
					Commits []tckCommitJSON `json:"commits"`
				}
				_ = json.Unmarshal(caseRaw, &tc)
				store := NewStore()
				r1 := store.ApplyCommit(fyrebridge.RenderCommit{TabID: 1, Revision: tc.Commits[0].seq(), Ops: convertTCKOps(tc.Commits[0].Ops)})
				r2 := store.ApplyCommit(fyrebridge.RenderCommit{TabID: 1, Revision: tc.Commits[1].seq(), Ops: convertTCKOps(tc.Commits[1].Ops)})
				if r1.Status != CommitApplied || r2.Status != CommitRejected || !r2.RequestResync || r2.Diagnostic == nil || r2.Diagnostic.Code != fyrebridge.DiagBridgeSeqGap {
					t.Fatalf("unexpected gap results: r1=%+v r2=%+v", r1, r2)
				}
				if store.Revision() != 1 || store.Node(1).Attributes["state"] != "clean" {
					t.Fatalf("gap commit mutated store: rev=%d attrs=%v", store.Revision(), store.Node(1).Attributes)
				}

			case "seq_u64_max_wraps_to_1":
				var tc struct {
					InitialLastSeqStr string      `json:"initial_last_sequence_str"`
					InitialTree       tckNodeJSON `json:"initial_tree"`
					Steps             []struct {
						Name             string        `json:"name"`
						Commit           tckCommitJSON `json:"commit"`
						ExpectedAccepted bool          `json:"expected_accepted"`
						ExpectedLastStr  string        `json:"expected_last_sequence_str"`
						ExpectedAttrStep string        `json:"expected_attr_step"`
					} `json:"steps"`
				}
				_ = json.Unmarshal(caseRaw, &tc)
				initSeq, _ := strconv.ParseUint(tc.InitialLastSeqStr, 10, 64)
				store := NewStore()
				store.SeedState(initSeq, tc.InitialTree.toSubtreeNode())
				for _, step := range tc.Steps {
					res := store.ApplyCommit(fyrebridge.RenderCommit{
						TabID:    1,
						Revision: step.Commit.seq(),
						Ops:      convertTCKOps(step.Commit.Ops),
					})
					if (res.Status == CommitApplied) != step.ExpectedAccepted {
						t.Fatalf("step %s: applied=%v, want %v (res=%+v)", step.Name, res.Status == CommitApplied, step.ExpectedAccepted, res)
					}
					wantSeq, _ := strconv.ParseUint(step.ExpectedLastStr, 10, 64)
					if store.Revision() != wantSeq {
						t.Fatalf("step %s: rev=%d, want %d", step.Name, store.Revision(), wantSeq)
					}
					if got := store.Node(1).Attributes["step"]; got != step.ExpectedAttrStep {
						t.Fatalf("step %s: attr step=%q, want %q", step.Name, got, step.ExpectedAttrStep)
					}
				}

			case "atomic_batch_rollback_duplicate_id":
				var tc struct {
					SetupCommit   tckCommitJSON `json:"setup_commit"`
					FailingCommit tckCommitJSON `json:"failing_commit"`
				}
				_ = json.Unmarshal(caseRaw, &tc)
				store := NewStore()
				r1 := store.ApplyCommit(fyrebridge.RenderCommit{TabID: 1, Revision: tc.SetupCommit.seq(), Ops: convertTCKOps(tc.SetupCommit.Ops)})
				r2 := store.ApplyCommit(fyrebridge.RenderCommit{TabID: 1, Revision: tc.FailingCommit.seq(), Ops: convertTCKOps(tc.FailingCommit.Ops)})
				if r1.Status != CommitApplied || r2.Status != CommitRejected || !r2.RequestResync || r2.Diagnostic == nil || r2.Diagnostic.Code != fyrebridge.DiagBridgeSeqGap {
					t.Fatalf("duplicate ID batch must roll back with FYRE-BRIDGE-001: r2=%+v", r2)
				}
				if store.Revision() != 1 {
					t.Fatalf("failed batch advanced rev to %d", store.Revision())
				}
				n1 := store.Node(1)
				if _, ok := n1.Attr("k"); ok || len(n1.Children) != 0 {
					t.Fatalf("failed batch leaked partial mutation: attrs=%v children=%d", n1.Attributes, len(n1.Children))
				}

			case "atomic_batch_rollback_cycle":
				var tc struct {
					SetupCommit tckCommitJSON `json:"setup_commit"`
					Subcases    []struct {
						Name          string        `json:"name"`
						FailingCommit tckCommitJSON `json:"failing_commit"`
					} `json:"subcases"`
				}
				_ = json.Unmarshal(caseRaw, &tc)
				for _, sub := range tc.Subcases {
					store := NewStore()
					store.ApplyCommit(fyrebridge.RenderCommit{TabID: 1, Revision: tc.SetupCommit.seq(), Ops: convertTCKOps(tc.SetupCommit.Ops)})
					res := store.ApplyCommit(fyrebridge.RenderCommit{TabID: 1, Revision: sub.FailingCommit.seq(), Ops: convertTCKOps(sub.FailingCommit.Ops)})
					if res.Status != CommitRejected || res.Diagnostic == nil || res.Diagnostic.Code != fyrebridge.DiagBridgeSeqGap {
						t.Fatalf("subcase %s: expected rollback with FYRE-BRIDGE-001, got %+v", sub.Name, res)
					}
					if store.Revision() != 1 {
						t.Fatalf("subcase %s: rev=%d, want 1", sub.Name, store.Revision())
					}
					if _, hasMut := store.Node(2).Attr("mutated"); hasMut {
						t.Fatalf("subcase %s: leaked mutated attr on node 2", sub.Name)
					}
					if store.Node(3) != nil || store.Node(10) != nil {
						t.Fatalf("subcase %s: leaked inserted node into store", sub.Name)
					}
				}

			case "unidirectional_no_local_attr_mutation":
				var tc struct {
					NodeID            uint64            `json:"node_id"`
					InitialAttributes map[string]string `json:"initial_attributes"`
					LocalEdits        []struct {
						EditRevision   uint64  `json:"edit_revision"`
						Text           string  `json:"text"`
						SelectionUTF16 []int32 `json:"selection_utf16"`
					} `json:"local_edits"`
					ReconciliationSteps []struct {
						Name                   string    `json:"name"`
						IncomingOp             tckOpJSON `json:"incoming_op"`
						ExpectedDisplayedText  string    `json:"expected_displayed_text"`
						ExpectedSelectionUTF16 []int32   `json:"expected_selection_utf16"`
					} `json:"reconciliation_steps"`
				}
				_ = json.Unmarshal(caseRaw, &tc)

				store := NewStore()
				attrsCopy := make(map[string]string, len(tc.InitialAttributes))
				for k, v := range tc.InitialAttributes {
					attrsCopy[k] = v
				}
				store.ApplyCommit(fyrebridge.RenderCommit{
					TabID:    1,
					Revision: 1,
					Ops: []fyrebridge.RenderOp{
						fyrebridge.ReplaceRootOp{Root: &fyrebridge.SubtreeNode{
							ID:         fyrebridge.NodeID(tc.NodeID),
							Kind:       fyrebridge.NodeKindElement,
							Tag:        "TextField",
							Attributes: attrsCopy,
						}},
					},
				})

				for _, ed := range tc.LocalEdits {
					s0, s1 := ed.SelectionUTF16[0], ed.SelectionUTF16[1]
					st := fyrebridge.TextControlState(ed.Text)
					st.SelectionStart = &s0
					st.SelectionEnd = &s1
					rev := store.RecordLocalEdit(fyrebridge.NodeID(tc.NodeID), st)
					if rev != ed.EditRevision {
						t.Fatalf("RecordLocalEdit rev=%d, want %d", rev, ed.EditRevision)
					}
					encoded, err := fyrebridge.EncodeInputEventWire(fyrebridge.EditControlEvent{
						NodeID:       fyrebridge.NodeID(tc.NodeID),
						State:        st,
						EditRevision: rev,
					})
					if err != nil || len(encoded) == 0 || encoded[0] != 1 {
						t.Fatalf("expected wire tag 1 (EditControl), got %v err=%v", encoded, err)
					}
				}
				// Verify DOM attributes remain 100% untouched!
				n := store.Node(fyrebridge.NodeID(tc.NodeID))
				for k, want := range tc.InitialAttributes {
					if n.Attributes[k] != want {
						t.Fatalf("DOM attr %q mutated locally to %q, want %q", k, n.Attributes[k], want)
					}
				}

				// Verify acknowledged_edit_revision reconciliation steps!
				seq := uint64(2)
				for _, step := range tc.ReconciliationSteps {
					ops := convertTCKOps([]tckOpJSON{step.IncomingOp})
					res := store.ApplyCommit(fyrebridge.RenderCommit{TabID: 1, Revision: seq, Ops: ops})
					seq++
					if res.Status != CommitApplied {
						t.Fatalf("step %s: ApplyCommit failed: %+v", step.Name, res)
					}
					cur := store.Node(fyrebridge.NodeID(tc.NodeID))
					if cur.ControlState == nil || cur.ControlState.Text != step.ExpectedDisplayedText {
						t.Fatalf("step %s: displayed text = %+v, want %q", step.Name, cur.ControlState, step.ExpectedDisplayedText)
					}
					if cur.ControlState.SelectionStart == nil || cur.ControlState.SelectionEnd == nil ||
						*cur.ControlState.SelectionStart != step.ExpectedSelectionUTF16[0] ||
						*cur.ControlState.SelectionEnd != step.ExpectedSelectionUTF16[1] {
						t.Fatalf("step %s: selection mismatch: got (%v,%v), want %v",
							step.Name, cur.ControlState.SelectionStart, cur.ControlState.SelectionEnd, step.ExpectedSelectionUTF16)
					}
				}

			default:
				t.Fatalf("unhandled store TCK case %q", hdr.ID)
			}
		})
	}
}

func TestTCKSecurityURLAndInjection(t *testing.T) {
	tckDir := resolveTCKDir(t)
	raw, err := os.ReadFile(filepath.Join(tckDir, "fixtures", "security", "url_and_injection.json"))
	if err != nil {
		t.Fatalf("read url_and_injection.json: %v", err)
	}
	var suite struct {
		URLVectors []struct {
			URL             string   `json:"url"`
			AllowedContexts []string `json:"allowed_contexts"`
			DeniedContexts  []string `json:"denied_contexts"`
			Category        string   `json:"category"`
		} `json:"url_vectors"`
		FontExtensionAllowlist struct {
			Allowed []string `json:"allowed"`
			Denied  []string `json:"denied"`
		} `json:"font_extension_allowlist"`
	}
	if err := json.Unmarshal(raw, &suite); err != nil {
		t.Fatalf("unmarshal url_and_injection.json: %v", err)
	}
	if len(suite.URLVectors) != 26 {
		t.Fatalf("expected 26 URL vectors, got %d", len(suite.URLVectors))
	}

	for _, vec := range suite.URLVectors {
		for _, ctxName := range vec.AllowedContexts {
			if _, ok := SanitizeURL(vec.URL, "https://example.com/", URLContext(ctxName)); !ok {
				t.Errorf("[%s] URL %q MUST be ALLOWED in context %q", vec.Category, vec.URL, ctxName)
			}
		}
		for _, ctxName := range vec.DeniedContexts {
			if resolved, ok := SanitizeURL(vec.URL, "https://example.com/", URLContext(ctxName)); ok {
				t.Errorf("[%s] URL %q MUST be DENIED in context %q (resolved=%q)", vec.Category, vec.URL, ctxName, resolved)
			}
		}
	}

	for _, ext := range suite.FontExtensionAllowlist.Allowed {
		if !ValidateFontExtension(ext) {
			t.Errorf("font extension %q MUST be allowed", ext)
		}
	}
	for _, ext := range suite.FontExtensionAllowlist.Denied {
		if ValidateFontExtension(ext) {
			t.Errorf("font extension %q MUST be denied", ext)
		}
	}
}

func TestTCKCapabilitiesSchemas(t *testing.T) {
	tckDir := resolveTCKDir(t)
	raw, err := os.ReadFile(filepath.Join(tckDir, "fixtures", "capabilities", "schemas.json"))
	if err != nil {
		t.Fatalf("read schemas.json: %v", err)
	}
	var suite struct {
		CanonicalIDs      []string `json:"canonical_ids"`
		ForbiddenAliasIDs []string `json:"forbidden_alias_ids"`
		Capabilities      struct {
			FilePicker struct {
				ForbiddenMethods []string `json:"forbidden_methods"`
			} `json:"fyre.filePicker"`
			Share struct {
				URLForbiddenSchemes []string `json:"url_forbidden_schemes"`
			} `json:"fyre.share"`
			Haptics struct {
				Methods struct {
					Trigger struct {
						AllowedStyles []string `json:"allowed_styles"`
					} `json:"trigger"`
				} `json:"methods"`
			} `json:"fyre.haptics"`
			Notifications struct {
				Methods struct {
					RequestPermission struct {
						AllowedStatuses []string `json:"allowed_statuses"`
					} `json:"requestPermission"`
				} `json:"methods"`
			} `json:"fyre.notifications"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(raw, &suite); err != nil {
		t.Fatalf("unmarshal schemas.json: %v", err)
	}

	// 1. Canonical IDs check
	canonSet := make(map[string]bool, len(suite.CanonicalIDs))
	for _, id := range suite.CanonicalIDs {
		canonSet[id] = true
		if !IsCanonicalCapabilityID(id) {
			t.Fatalf("IsCanonicalCapabilityID(%q) == false", id)
		}
	}
	forbiddenSet := make(map[string]bool, len(suite.ForbiddenAliasIDs))
	for _, id := range suite.ForbiddenAliasIDs {
		forbiddenSet[id] = true
		if IsCanonicalCapabilityID(id) {
			t.Fatalf("forbidden alias %q falsely accepted as canonical", id)
		}
	}

	_, eng := newParityEngine(t)
	manifest := eng.BuildDialectManifest()
	for _, id := range manifest.CapabilityIDs {
		if forbiddenSet[id] || !canonSet[id] {
			t.Fatalf("DialectManifest advertised non-canonical or forbidden capability ID %q", id)
		}
	}
	for _, alias := range suite.ForbiddenAliasIDs {
		if _, ok := eng.Capability(alias); ok {
			t.Fatalf("Engine.Capability(%q) resolved forbidden alias", alias)
		}
	}

	// 2. fyre.clipboard
	read0, err := eng.InvokeCapability(ClipboardCapabilityID, "read", `{}`)
	if err != nil {
		t.Fatalf("fyre.clipboard.read: %v", err)
	}
	var clipRead map[string]any
	if err := json.Unmarshal([]byte(read0), &clipRead); err != nil {
		t.Fatal(err)
	}
	if _, exists := clipRead["text"]; !exists || clipRead["text"] != nil {
		t.Fatalf("initial fyre.clipboard.read = %s, want {\"text\":null}", read0)
	}
	writeRes, err := eng.InvokeCapability(ClipboardCapabilityID, "write", `{"text":"hello"}`)
	if err != nil || !strings.Contains(writeRes, `"ok":true`) {
		t.Fatalf("fyre.clipboard.write = %q, err = %v", writeRes, err)
	}
	if _, err := eng.InvokeCapability(ClipboardCapabilityID, "write", `{}`); err == nil {
		t.Fatalf("fyre.clipboard.write missing text must fail")
	}

	// 3. fyre.filePicker (reject ALL forbidden_methods; pick conforms to {files, cancelled})
	for _, m := range suite.Capabilities.FilePicker.ForbiddenMethods {
		if _, err := eng.InvokeCapability(FilePickerCapabilityID, m, `{}`); err == nil {
			t.Fatalf("fyre.filePicker.%s MUST be rejected", m)
		}
	}
	pickRes, err := eng.InvokeCapability(FilePickerCapabilityID, "pick", `{"accept":[".vml"],"multiple":false}`)
	if err != nil {
		t.Fatalf("fyre.filePicker.pick: %v", err)
	}
	var pickObj struct {
		Files     []PickedFile `json:"files"`
		Cancelled *bool        `json:"cancelled"`
	}
	if err := json.Unmarshal([]byte(pickRes), &pickObj); err != nil || pickObj.Cancelled == nil || pickObj.Files == nil {
		t.Fatalf("fyre.filePicker.pick schema violation: %s", pickRes)
	}

	// 4. fyre.share (allow http/https, reject ALL url_forbidden_schemes)
	shareCap := NewTUIShare(nil)
	shareOK, err := shareCap.Invoke("share", `{"title":"Doc","url":"https://example.com/doc"}`)
	if err != nil || !strings.Contains(shareOK, `"shared":`) {
		t.Fatalf("fyre.share valid https failed: %q err=%v", shareOK, err)
	}
	for _, scheme := range suite.Capabilities.Share.URLForbiddenSchemes {
		payload, _ := json.Marshal(map[string]string{"url": scheme + ":///etc/passwd"})
		if _, err := shareCap.Invoke("share", string(payload)); err == nil {
			t.Fatalf("fyre.share MUST reject scheme %q", scheme)
		}
	}

	// 5. fyre.haptics (all 7 allowed_styles succeed, bogus rejected)
	for _, st := range suite.Capabilities.Haptics.Methods.Trigger.AllowedStyles {
		payload, _ := json.Marshal(map[string]string{"style": st})
		res, err := eng.InvokeCapability(HapticsCapabilityID, "trigger", string(payload))
		if err != nil || !strings.Contains(res, `"ok":true`) {
			t.Fatalf("fyre.haptics.trigger(%s) failed: %q err=%v", st, res, err)
		}
	}
	if _, err := eng.InvokeCapability(HapticsCapabilityID, "trigger", `{"style":"invalid"}`); err == nil {
		t.Fatalf("fyre.haptics.trigger must reject invalid style")
	}

	// 6 & 7. fyre.geolocation & fyre.motion (honest {"error":"unavailable"}, NEVER fake coords!)
	geoCap := NewUnsupportedGeolocationCapability()
	geoRes, err := geoCap.Invoke("getCurrentPosition", `{}`)
	if err != nil || geoRes != `{"error":"unavailable"}` {
		t.Fatalf("fyre.geolocation = %q err=%v, want {\"error\":\"unavailable\"}", geoRes, err)
	}
	motCap := NewUnsupportedMotionCapability()
	motRes, err := motCap.Invoke("requestCurrentMotion", `{}`)
	if err != nil || motRes != `{"error":"unavailable"}` {
		t.Fatalf("fyre.motion = %q err=%v, want {\"error\":\"unavailable\"}", motRes, err)
	}

	// 8. fyre.notifications (requestPermission + post)
	permRes, err := eng.InvokeCapability(NotificationsCapabilityID, "requestPermission", `{}`)
	if err != nil {
		t.Fatalf("fyre.notifications.requestPermission: %v", err)
	}
	var permObj struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal([]byte(permRes), &permObj); err != nil {
		t.Fatal(err)
	}
	statusOK := false
	for _, allowed := range suite.Capabilities.Notifications.Methods.RequestPermission.AllowedStatuses {
		if permObj.Status == allowed {
			statusOK = true
			break
		}
	}
	if !statusOK {
		t.Fatalf("fyre.notifications.requestPermission status=%q not in %v", permObj.Status, suite.Capabilities.Notifications.Methods.RequestPermission.AllowedStatuses)
	}
	postRes, err := eng.InvokeCapability(NotificationsCapabilityID, "post", `{"title":"Hello","body":"World"}`)
	if err != nil || !strings.Contains(postRes, `"delivered":true`) || !strings.Contains(postRes, `"id":`) {
		t.Fatalf("fyre.notifications.post = %q err=%v", postRes, err)
	}
}

package fyrebubbletea

import (
	"strconv"
	"strings"

	"github.com/fyre-project/fyre-bubbletea/pkg/fyrebridge"
)

// ARIAInfo captures parsed WAI-ARIA accessibility metadata for a VML node.
type ARIAInfo struct {
	Role           string   `json:"role,omitempty"`
	Label          string   `json:"label,omitempty"`
	LabelledBy     string   `json:"labelledBy,omitempty"`
	DescribedBy    string   `json:"describedBy,omitempty"`
	Hidden         bool     `json:"hidden,omitempty"`
	Disabled       bool     `json:"disabled,omitempty"`
	Live           string   `json:"live,omitempty"` // "polite", "assertive", "off"
	Checked        *bool    `json:"checked,omitempty"`
	Expanded       *bool    `json:"expanded,omitempty"`
	Selected       *bool    `json:"selected,omitempty"`
	ValueMin       *float64 `json:"valueMin,omitempty"`
	ValueMax       *float64 `json:"valueMax,omitempty"`
	ValueNow       *float64 `json:"valueNow,omitempty"`
	ValueText      string   `json:"valueText,omitempty"`
}

// ParseARIA extracts WAI-ARIA attributes from node, falling back to the
// ElementRegistry's DefaultARIARole when `role` is omitted.
func ParseARIA(node *fyrebridge.SubtreeNode, reg *ElementRegistry) ARIAInfo {
	var info ARIAInfo
	if node == nil || node.Kind != fyrebridge.NodeKindElement {
		return info
	}

	if role, ok := node.Attr("role"); ok && strings.TrimSpace(role) != "" {
		info.Role = strings.ToLower(strings.TrimSpace(role))
	} else if reg != nil {
		if desc, found := reg.Descriptor(node.Tag); found && desc.DefaultARIARole != "" {
			info.Role = desc.DefaultARIARole
		}
	}

	info.Label = strings.TrimSpace(attrOr(node, "aria-label", ""))
	info.LabelledBy = strings.TrimSpace(attrOr(node, "aria-labelledby", ""))
	info.DescribedBy = strings.TrimSpace(attrOr(node, "aria-describedby", ""))

	if v, ok := node.Attr("aria-hidden"); ok {
		info.Hidden = isTruthyAttr(v)
	}
	if v, ok := node.Attr("aria-disabled"); ok {
		info.Disabled = isTruthyAttr(v)
	}
	if v, ok := node.Attr("aria-live"); ok {
		lv := strings.ToLower(strings.TrimSpace(v))
		switch lv {
		case "polite", "assertive", "off":
			info.Live = lv
		}
	}
	if v, ok := node.Attr("aria-checked"); ok && strings.TrimSpace(v) != "" {
		b := isTruthyAttr(v)
		info.Checked = &b
	}
	if v, ok := node.Attr("aria-expanded"); ok && strings.TrimSpace(v) != "" {
		b := isTruthyAttr(v)
		info.Expanded = &b
	}
	if v, ok := node.Attr("aria-selected"); ok && strings.TrimSpace(v) != "" {
		b := isTruthyAttr(v)
		info.Selected = &b
	}
	if v, ok := node.Attr("aria-valuemin"); ok {
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
			info.ValueMin = &f
		}
	}
	if v, ok := node.Attr("aria-valuemax"); ok {
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
			info.ValueMax = &f
		}
	}
	if v, ok := node.Attr("aria-valuenow"); ok {
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
			info.ValueNow = &f
		}
	}
	info.ValueText = strings.TrimSpace(attrOr(node, "aria-valuetext", ""))

	return info
}

// LiveAnnouncement records an `aria-live` status bar announcement collected during render.
type LiveAnnouncement struct {
	NodeID   fyrebridge.NodeID `json:"nodeId"`
	Politeness string          `json:"politeness"` // "polite" or "assertive"
	Text     string            `json:"text"`
}

func isARIADisabled(node *fyrebridge.SubtreeNode) bool {
	if node == nil {
		return false
	}
	if v, ok := node.Attr("aria-disabled"); ok && isTruthyAttr(v) {
		return true
	}
	return node.InteractionStates.Has(fyrebridge.InteractionDisabled)
}

func isARIAHidden(node *fyrebridge.SubtreeNode) bool {
	if node == nil {
		return false
	}
	if v, ok := node.Attr("aria-hidden"); ok && isTruthyAttr(v) {
		return true
	}
	return false
}

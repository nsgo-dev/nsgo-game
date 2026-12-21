package gamewidget

import "strings"

// AccessibleRole identifies the semantic role exposed by a game UI node.
type AccessibleRole uint8

const (
	AccessibleGroup AccessibleRole = iota
	AccessibleLabel
	AccessibleButton
	AccessibleCheckbox
	AccessibleSlider
	AccessibleListItem
)

// AccessibleNode is the platform-neutral accessibility description for a widget.
// Bounds and focus state are supplied by the host when it publishes the node.
type AccessibleNode struct {
	Role                      AccessibleRole
	Name, Description, Value  string
	Checked, Selected, Hidden bool
}

// Accessible reports whether the node should be exposed to accessibility clients.
func (n AccessibleNode) Accessible() bool {
	return !n.Hidden && (n.Role == AccessibleLabel || n.Role == AccessibleGroup || n.Name != "")
}

// RequiresName reports whether the node is exposed but has no accessible name.
func (n AccessibleNode) RequiresName() bool {
	return !n.Hidden && n.Role != AccessibleLabel && n.Name == ""
}

// AccessibleNodeForScreenNode maps a screen-file node to its semantic role.
// localizedText is the resolved value of TextKey when available and is used as
// the fallback name when a11yName is omitted.
func AccessibleNodeForScreenNode(n ScreenNodeDoc, localizedText string) AccessibleNode {
	role := AccessibleGroup
	switch n.Type {
	case NodeLabel:
		role = AccessibleLabel
	case NodeButton, NodeTouchButton, NodeColorButton:
		role = AccessibleButton
	case NodeToggle:
		role = AccessibleCheckbox
	case NodeSlider, NodeProgressBar, NodeImageProgress, NodeSpinBox:
		role = AccessibleSlider
	case NodeList:
		role = AccessibleListItem
	}
	name := strings.TrimSpace(n.AccessibleName)
	if name == "" {
		name = strings.TrimSpace(localizedText)
	}
	return AccessibleNode{
		Role:        role,
		Name:        name,
		Description: strings.TrimSpace(n.AccessibleDescription),
		Checked:     n.Checked,
		Hidden:      n.AccessibleHidden,
	}
}

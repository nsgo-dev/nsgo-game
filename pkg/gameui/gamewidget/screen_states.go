package gamewidget

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo/core"
)

// ScreenStateSetDoc defines one named state set on a screen node (for example "read" with values "unread" and "read").
// Each value maps node IDs inside the declaring node's subtree (including the declaring node itself) to per-node overrides.
type ScreenStateSetDoc struct {
	// Default names the initial state value applied when the screen is built; it must be a key in Values.
	Default string `yaml:"default" schema:"required,minLength=1"`
	// Transition optionally names a screen animation clip declared in ScreenDoc.Animations to play when this state changes.
	Transition string `yaml:"transition,omitempty" schema:"minLength=1"`
	// Values maps each state name to per-node field overrides keyed by node ID within the declaring node's subtree.
	Values map[string]map[string]ScreenNodeOverrideDoc `yaml:"values" schema:"required"`
}

// ScreenNodeOverrideDoc overrides a bounded set of visual and layout properties on a single screen node while a state value is active.
type ScreenNodeOverrideDoc struct {
	// Visible overrides whether the node is shown (true) or hidden (false).
	Visible *bool `yaml:"visible,omitempty"`
	// TextKey overrides the node's localization key (label, button, touch_button, progress_bar, slider, toggle).
	TextKey *string `yaml:"textKey,omitempty" schema:"minLength=1"`
	// TextColor overrides the node's CSS text (or thumbstick knob) color.
	TextColor *string `yaml:"textColor,omitempty" schema:"minLength=1"`
	// Background overrides the node's CSS background (or fallback sprite tint / touch_stick ring) color.
	Background *string `yaml:"background,omitempty" schema:"minLength=1"`
	// Variation overrides the theme variation a styled widget or container node draws with (an empty string uses the widget type's own style, or leaves a container unframed).
	Variation *string `yaml:"variation,omitempty"`
	// Sprite overrides the node's project-relative sprite image or atlas path (sprite_row, image).
	Sprite *string `yaml:"sprite,omitempty" schema:"minLength=1"`
	// SpriteFrame overrides the node's atlas frame name (sprite_row, image).
	SpriteFrame *string `yaml:"spriteFrame,omitempty" schema:"minLength=1"`
	// Offset overrides the node's anchor offset in virtual points (or visual translation offset for box children).
	Offset *ScreenOffsetDoc `yaml:"offset,omitempty"`
	// Width overrides the node's fixed width in virtual points (0 uses intrinsic or container-determined width).
	Width *float32 `yaml:"width,omitempty" schema:"minimum=0"`
	// Height overrides the node's fixed height in virtual points (0 uses intrinsic or container-determined height).
	Height *float32 `yaml:"height,omitempty" schema:"minimum=0"`
}

// ScreenStateSetInfo summarizes one declared state set in a ScreenDoc, in deterministic document and set-name order.
type ScreenStateSetInfo struct {
	// NodeID is the ScreenNodeDoc.ID that declares this state set.
	NodeID string
	// Set is the name of the state set (for example "read").
	Set string
	// Default is the initial state value name.
	Default string
	// Values lists the state value names in sorted order.
	Values []string
	// Transition is the optional animation clip name played when this state changes.
	Transition string
}

// StateSets returns all named state sets declared across doc's node tree in document order,
// with state sets on the same node and values within each set sorted by name.
func (doc *ScreenDoc) StateSets() []ScreenStateSetInfo {
	if doc == nil {
		return nil
	}
	var out []ScreenStateSetInfo
	var walkOne func(n *ScreenNodeDoc)
	walkList := func(nodes []ScreenNodeDoc) {
		for i := range nodes {
			walkOne(&nodes[i])
		}
	}
	walkOne = func(n *ScreenNodeDoc) {
		if len(n.States) > 0 {
			for _, setName := range slices.Sorted(maps.Keys(n.States)) {
				set := n.States[setName]
				out = append(out, ScreenStateSetInfo{
					NodeID:     n.ID,
					Set:        setName,
					Default:    set.Default,
					Values:     slices.Sorted(maps.Keys(set.Values)),
					Transition: set.Transition,
				})
			}
		}
		if len(n.Children) > 0 {
			walkList(n.Children)
		}
		if n.Child != nil {
			walkOne(n.Child)
		}
		for ti := range n.Tabs {
			if n.Tabs[ti].Child != nil {
				walkOne(n.Tabs[ti].Child)
			}
		}
	}
	walkList(doc.Nodes)
	return out
}

type overrideFieldMask uint16

const (
	ovFieldVisible overrideFieldMask = 1 << iota
	ovFieldTextKey
	ovFieldTextColor
	ovFieldBackground
	ovFieldSprite
	ovFieldSpriteFrame
	ovFieldOffset
	ovFieldWidth
	ovFieldHeight
	ovFieldVariation
)

func (ov ScreenNodeOverrideDoc) mask() overrideFieldMask {
	var m overrideFieldMask
	if ov.Visible != nil {
		m |= ovFieldVisible
	}
	if ov.TextKey != nil {
		m |= ovFieldTextKey
	}
	if ov.TextColor != nil {
		m |= ovFieldTextColor
	}
	if ov.Background != nil {
		m |= ovFieldBackground
	}
	if ov.Sprite != nil {
		m |= ovFieldSprite
	}
	if ov.SpriteFrame != nil {
		m |= ovFieldSpriteFrame
	}
	if ov.Offset != nil {
		m |= ovFieldOffset
	}
	if ov.Width != nil {
		m |= ovFieldWidth
	}
	if ov.Height != nil {
		m |= ovFieldHeight
	}
	if ov.Variation != nil {
		m |= ovFieldVariation
	}
	return m
}

func cloneScreenNodeOverride(ov ScreenNodeOverrideDoc) ScreenNodeOverrideDoc {
	out := ov
	if ov.Visible != nil {
		v := *ov.Visible
		out.Visible = &v
	}
	if ov.TextKey != nil {
		v := *ov.TextKey
		out.TextKey = &v
	}
	if ov.TextColor != nil {
		v := *ov.TextColor
		out.TextColor = &v
	}
	if ov.Background != nil {
		v := *ov.Background
		out.Background = &v
	}
	if ov.Sprite != nil {
		v := *ov.Sprite
		out.Sprite = &v
	}
	if ov.SpriteFrame != nil {
		v := *ov.SpriteFrame
		out.SpriteFrame = &v
	}
	if ov.Offset != nil {
		v := *ov.Offset
		out.Offset = &v
	}
	if ov.Width != nil {
		v := *ov.Width
		out.Width = &v
	}
	if ov.Height != nil {
		v := *ov.Height
		out.Height = &v
	}
	if ov.Variation != nil {
		v := *ov.Variation
		out.Variation = &v
	}
	return out
}

func cloneScreenStates(states map[string]ScreenStateSetDoc) map[string]ScreenStateSetDoc {
	if len(states) == 0 {
		return nil
	}
	out := make(map[string]ScreenStateSetDoc, len(states))
	for setName, set := range states {
		clonedSet := ScreenStateSetDoc{
			Default:    set.Default,
			Transition: set.Transition,
		}
		if set.Values != nil {
			clonedSet.Values = make(map[string]map[string]ScreenNodeOverrideDoc, len(set.Values))
			for valName, targets := range set.Values {
				if targets == nil {
					clonedSet.Values[valName] = map[string]ScreenNodeOverrideDoc{}
					continue
				}
				clonedTargets := make(map[string]ScreenNodeOverrideDoc, len(targets))
				for targetID, ov := range targets {
					clonedTargets[targetID] = cloneScreenNodeOverride(ov)
				}
				clonedSet.Values[valName] = clonedTargets
			}
		}
		out[setName] = clonedSet
	}
	return out
}

func canonicalizeScreenStates(states map[string]ScreenStateSetDoc) map[string]ScreenStateSetDoc {
	if len(states) == 0 {
		return nil
	}
	return cloneScreenStates(states)
}

type stateFieldOwner struct {
	ownerNodeID string
	setName     string
}

type screenStateKey struct {
	nodeID string
	set    string
}

func collectSubtreeNodes(n *ScreenNodeDoc, out map[string]*ScreenNodeDoc) {
	out[n.ID] = n
	for i := range n.Children {
		collectSubtreeNodes(&n.Children[i], out)
	}
	if n.Child != nil {
		collectSubtreeNodes(n.Child, out)
	}
	for ti := range n.Tabs {
		if n.Tabs[ti].Child != nil {
			collectSubtreeNodes(n.Tabs[ti].Child, out)
		}
	}
}

func validStateIdent(s string) bool {
	return s != "" && strings.TrimSpace(s) == s && strings.IndexFunc(s, unicode.IsControl) < 0
}

func validateScreenStates(doc *ScreenDoc, allNodes map[string]*ScreenNodeDoc) error {
	// Track which state set owns each (targetNodeID, fieldName) pair across the whole screen
	// so two different state sets never override the same field on one node.
	owners := make(map[string]map[string]stateFieldOwner)

	var walkOne func(n *ScreenNodeDoc, nodePath []any) error
	walkList := func(nodes []ScreenNodeDoc, prefix []any) error {
		for i := range nodes {
			nodePath := make([]any, 0, len(prefix)+1)
			nodePath = append(nodePath, prefix...)
			nodePath = append(nodePath, i)
			if err := walkOne(&nodes[i], nodePath); err != nil {
				return err
			}
		}
		return nil
	}
	walkOne = func(n *ScreenNodeDoc, nodePath []any) error {
		fieldPath := func(sub ...any) string {
			all := make([]any, 0, len(nodePath)+len(sub))
			all = append(all, nodePath...)
			all = append(all, sub...)
			return loaderr.Path(all...)
		}

		if len(n.States) > 0 {
			if n.Type == NodeControllerReconnect {
				return loaderr.Errorf(fieldPath("states"), "remove states; controller_reconnect overlays do not support states", "gameui: controller_reconnect node %q does not support states", n.ID)
			}
			subtree := make(map[string]*ScreenNodeDoc)
			collectSubtreeNodes(n, subtree)

			for _, setName := range slices.Sorted(maps.Keys(n.States)) {
				if !validStateIdent(setName) {
					return loaderr.Errorf(fieldPath("states"), "give each state set a non-empty name without surrounding spaces or control characters", "gameui: node %q has invalid state set name %q", n.ID, setName)
				}
				set := n.States[setName]
				if len(set.Values) == 0 {
					return loaderr.Errorf(fieldPath("states", setName, "values"), "define at least one named state value under values", "gameui: node %q state set %q has no values", n.ID, setName)
				}
				if !validStateIdent(set.Default) {
					return loaderr.Errorf(fieldPath("states", setName, "default"), "set default to one of the state names defined under values", "gameui: node %q state set %q has invalid or missing default %q", n.ID, setName, set.Default)
				}
				if _, ok := set.Values[set.Default]; !ok {
					return loaderr.Errorf(fieldPath("states", setName, "default"), "set default to one of the state names defined under values", "gameui: node %q state set %q default %q is not defined in values", n.ID, setName, set.Default)
				}
				if set.Transition != "" {
					if !validStateIdent(set.Transition) {
						return loaderr.Errorf(fieldPath("states", setName, "transition"), "set transition to a clip name declared under top-level animations", "gameui: node %q state set %q has invalid transition %q", n.ID, setName, set.Transition)
					}
					if _, ok := doc.Animations[set.Transition]; !ok {
						return loaderr.Errorf(fieldPath("states", setName, "transition"), "declare the transition clip under top-level animations or remove transition", "gameui: node %q state set %q transition %q is not declared in animations", n.ID, setName, set.Transition)
					}
				}

				thisOwner := stateFieldOwner{ownerNodeID: n.ID, setName: setName}
				for _, valName := range slices.Sorted(maps.Keys(set.Values)) {
					if !validStateIdent(valName) {
						return loaderr.Errorf(fieldPath("states", setName, "values"), "give each state value a non-empty name without surrounding spaces or control characters", "gameui: node %q state set %q has invalid state value name %q", n.ID, setName, valName)
					}
					targets := set.Values[valName]
					for _, targetID := range slices.Sorted(maps.Keys(targets)) {
						target := subtree[targetID]
						if target == nil {
							if allNodes[targetID] != nil {
								return loaderr.Errorf(
									fieldPath("states", setName, "values", valName, targetID),
									"target a node inside "+n.ID+"'s subtree or move the state set to a common ancestor",
									"gameui: node %q state %s=%s targets node %q outside its subtree",
									n.ID, setName, valName, targetID,
								)
							}
							return loaderr.Errorf(
								fieldPath("states", setName, "values", valName, targetID),
								"target a node ID declared in "+n.ID+"'s subtree",
								"gameui: node %q state %s=%s targets unknown node id %q",
								n.ID, setName, valName, targetID,
							)
						}
						ov := targets[targetID]
						ovBase := func(field ...any) string {
							sub := make([]any, 0, 5+len(field))
							sub = append(sub, "states", setName, "values", valName, targetID)
							sub = append(sub, field...)
							return fieldPath(sub...)
						}
						if err := validateScreenNodeOverride(n.ID, setName, valName, target, ov, ovBase, owners, thisOwner); err != nil {
							return err
						}
					}
				}
			}
		}

		if len(n.Children) > 0 {
			childPrefix := make([]any, 0, len(nodePath)+1)
			childPrefix = append(childPrefix, nodePath...)
			childPrefix = append(childPrefix, "children")
			if err := walkList(n.Children, childPrefix); err != nil {
				return err
			}
		}
		if n.Child != nil {
			childPath := make([]any, 0, len(nodePath)+1)
			childPath = append(childPath, nodePath...)
			childPath = append(childPath, "child")
			if err := walkOne(n.Child, childPath); err != nil {
				return err
			}
		}
		for ti := range n.Tabs {
			if n.Tabs[ti].Child != nil {
				tabChildPath := make([]any, 0, len(nodePath)+3)
				tabChildPath = append(tabChildPath, nodePath...)
				tabChildPath = append(tabChildPath, "tabs", ti, "child")
				if err := walkOne(n.Tabs[ti].Child, tabChildPath); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return walkList(doc.Nodes, []any{"nodes"})
}

func validateScreenNodeOverride(
	ownerID, setName, valName string,
	target *ScreenNodeDoc,
	ov ScreenNodeOverrideDoc,
	ovPath func(field ...any) string,
	owners map[string]map[string]stateFieldOwner,
	thisOwner stateFieldOwner,
) error {
	claim := func(fieldName string) error {
		byField := owners[target.ID]
		if byField == nil {
			byField = make(map[string]stateFieldOwner)
			owners[target.ID] = byField
		}
		if prev, exists := byField[fieldName]; exists && prev != thisOwner {
			return loaderr.Errorf(
				ovPath(fieldName),
				fmt.Sprintf("keep %s overrides on node %q in a single state set", fieldName, target.ID),
				"gameui: state set %s.%s conflicts with %s.%s: both override %s on node %q",
				ownerID, setName, prev.ownerNodeID, prev.setName, fieldName, target.ID,
			)
		}
		byField[fieldName] = thisOwner
		return nil
	}

	if ov.Visible != nil {
		if err := claim("visible"); err != nil {
			return err
		}
	}
	if ov.TextKey != nil {
		if !nodeSupportsText(target.Type) {
			return loaderr.Errorf(ovPath("textKey"), "remove textKey; only label, button, touch_button, progress_bar, slider, and toggle nodes support textKey", "gameui: state %s.%s=%s: node %q of type %q does not support textKey", ownerID, setName, valName, target.ID, target.Type)
		}
		if !validStateIdent(*ov.TextKey) {
			return loaderr.Errorf(ovPath("textKey"), "set textKey to a non-empty localization key without surrounding spaces or control characters", "gameui: state %s.%s=%s: node %q has invalid textKey %q", ownerID, setName, valName, target.ID, *ov.TextKey)
		}
		if err := claim("textKey"); err != nil {
			return err
		}
	}
	if ov.TextColor != nil {
		if !nodeSupportsTextColor(target.Type) {
			return loaderr.Errorf(ovPath("textColor"), "remove textColor; this node does not display styled text or a thumbstick", "gameui: state %s.%s=%s: node %q of type %q does not support textColor", ownerID, setName, valName, target.ID, target.Type)
		}
		if _, err := csscolor.Parse(*ov.TextColor); err != nil {
			return loaderr.Errorf(ovPath("textColor"), "write textColor as a CSS color such as #8a8a8a or rgba(255,255,255,0.9)", "gameui: state %s.%s=%s: node %q invalid textColor %q: %v", ownerID, setName, valName, target.ID, *ov.TextColor, err)
		}
		if err := claim("textColor"); err != nil {
			return err
		}
	}
	if ov.Background != nil {
		if !nodeSupportsBackground(target.Type) {
			return loaderr.Errorf(ovPath("background"), "remove background; image_progress uses under, progress, and over image layers instead of background", "gameui: state %s.%s=%s: node %q of type %q does not support background", ownerID, setName, valName, target.ID, target.Type)
		}
		if _, err := csscolor.Parse(*ov.Background); err != nil {
			return loaderr.Errorf(ovPath("background"), "write background as a CSS color such as #101216 or rgba(16,18,22,0.78)", "gameui: state %s.%s=%s: node %q invalid background %q: %v", ownerID, setName, valName, target.ID, *ov.Background, err)
		}
		if err := claim("background"); err != nil {
			return err
		}
	}
	if ov.Variation != nil {
		if !nodeSupportsVariation(target.Type) {
			return loaderr.Errorf(ovPath("variation"), "remove variation; only styled widget and container nodes support variation", "gameui: state %s.%s=%s: node %q of type %q does not support variation", ownerID, setName, valName, target.ID, target.Type)
		}
		if *ov.Variation != "" && !validVariationName(*ov.Variation) {
			return loaderr.Errorf(ovPath("variation"), "set variation to a theme variation name without surrounding spaces or control characters", "gameui: state %s.%s=%s: node %q has invalid variation %q", ownerID, setName, valName, target.ID, *ov.Variation)
		}
		if err := claim("variation"); err != nil {
			return err
		}
	}
	if ov.Sprite != nil {
		if !nodeSupportsSprite(target.Type) {
			return loaderr.Errorf(ovPath("sprite"), "remove sprite; only sprite_row and image nodes support sprite", "gameui: state %s.%s=%s: node %q of type %q does not support sprite", ownerID, setName, valName, target.ID, target.Type)
		}
		if !validStateIdent(*ov.Sprite) {
			return loaderr.Errorf(ovPath("sprite"), "set sprite to a project-relative path such as art/ui/heart.png", "gameui: state %s.%s=%s: node %q has invalid sprite path %q", ownerID, setName, valName, target.ID, *ov.Sprite)
		}
		if err := claim("sprite"); err != nil {
			return err
		}
	}
	if ov.SpriteFrame != nil {
		if !nodeSupportsSprite(target.Type) {
			return loaderr.Errorf(ovPath("spriteFrame"), "remove spriteFrame; only sprite_row and image nodes support spriteFrame", "gameui: state %s.%s=%s: node %q of type %q does not support spriteFrame", ownerID, setName, valName, target.ID, target.Type)
		}
		if !validStateIdent(*ov.SpriteFrame) {
			return loaderr.Errorf(ovPath("spriteFrame"), "set spriteFrame to a non-empty atlas frame name without surrounding spaces or control characters", "gameui: state %s.%s=%s: node %q has invalid spriteFrame %q", ownerID, setName, valName, target.ID, *ov.SpriteFrame)
		}
		if target.Sprite == "" && (ov.Sprite == nil || *ov.Sprite == "") {
			return loaderr.Errorf(ovPath("spriteFrame"), "set sprite to the atlas path on the node or override when spriteFrame is specified", "gameui: state %s.%s=%s: node %q sets spriteFrame %q without sprite", ownerID, setName, valName, target.ID, *ov.SpriteFrame)
		}
		if err := claim("spriteFrame"); err != nil {
			return err
		}
	}
	if ov.Offset != nil {
		if !isFinite32(ov.Offset.X) {
			return loaderr.Errorf(ovPath("offset", "x"), "set offset.x to a finite number", "gameui: state %s.%s=%s: node %q offset.x must be finite", ownerID, setName, valName, target.ID)
		}
		if !isFinite32(ov.Offset.Y) {
			return loaderr.Errorf(ovPath("offset", "y"), "set offset.y to a finite number", "gameui: state %s.%s=%s: node %q offset.y must be finite", ownerID, setName, valName, target.ID)
		}
		if err := claim("offset"); err != nil {
			return err
		}
	}
	if ov.Width != nil {
		if !isNonNegFinite32(*ov.Width) {
			return loaderr.Errorf(ovPath("width"), "set width to a non-negative finite number", "gameui: state %s.%s=%s: node %q width must be non-negative, got %v", ownerID, setName, valName, target.ID, *ov.Width)
		}
		if err := claim("width"); err != nil {
			return err
		}
	}
	if ov.Height != nil {
		if !isNonNegFinite32(*ov.Height) {
			return loaderr.Errorf(ovPath("height"), "set height to a non-negative finite number", "gameui: state %s.%s=%s: node %q height must be non-negative, got %v", ownerID, setName, valName, target.ID, *ov.Height)
		}
		if err := claim("height"); err != nil {
			return err
		}
	}
	return nil
}

// --- Runtime State Switching on BuiltScreen ---

type builtStateSet struct {
	ownerID        string
	setName        string
	def            ScreenStateSetDoc
	current        string
	affectedNodes  []string
	affectedFields map[string]overrideFieldMask
}

func (s *BuiltScreen) initStates() {
	if s == nil || s.Doc == nil {
		return
	}
	var sets []*builtStateSet
	var walkOne func(n *ScreenNodeDoc)
	walkList := func(nodes []ScreenNodeDoc) {
		for i := range nodes {
			walkOne(&nodes[i])
		}
	}
	walkOne = func(n *ScreenNodeDoc) {
		if len(n.States) > 0 {
			for _, setName := range slices.Sorted(maps.Keys(n.States)) {
				def := n.States[setName]
				fields := make(map[string]overrideFieldMask)
				for _, targets := range def.Values {
					for targetID, ov := range targets {
						if m := ov.mask(); m != 0 {
							fields[targetID] |= m
						}
					}
				}
				bs := &builtStateSet{
					ownerID:        n.ID,
					setName:        setName,
					def:            def,
					current:        def.Default,
					affectedNodes:  slices.Sorted(maps.Keys(fields)),
					affectedFields: fields,
				}
				sets = append(sets, bs)
			}
		}
		if len(n.Children) > 0 {
			walkList(n.Children)
		}
		if n.Child != nil {
			walkOne(n.Child)
		}
		for ti := range n.Tabs {
			if n.Tabs[ti].Child != nil {
				walkOne(n.Tabs[ti].Child)
			}
		}
	}
	walkList(s.Doc.Nodes)
	if len(sets) == 0 {
		return
	}
	s.stateSets = make(map[screenStateKey]*builtStateSet, len(sets))
	s.nodeStates = make(map[string][]*builtStateSet)
	for _, bs := range sets {
		s.stateSets[screenStateKey{nodeID: bs.ownerID, set: bs.setName}] = bs
		for _, targetID := range bs.affectedNodes {
			s.nodeStates[targetID] = append(s.nodeStates[targetID], bs)
		}
	}
	// Apply initial default state values (without playing transitions).
	for _, bs := range sets {
		s.applyStateSetNodes(bs)
	}
}

// SetState switches the named state set on nodeID to value, applying that state's per-node overrides
// and reverting any overridden field not set by value back to its base screen definition.
// Overrides from distinct state sets combine independently. Visibility overrides never unhide a node
// filtered out by SetDeviceClass. If the state set names a transition clip registered on s and the
// value changed, SetState plays that clip via Play; otherwise the switch is immediate.
func (s *BuiltScreen) SetState(nodeID, set, value string) error {
	if s == nil {
		return errors.New("gameui: nil screen")
	}
	if s.stateSets == nil {
		return fmt.Errorf("gameui: screen has no node %q with states", nodeID)
	}
	bs := s.stateSets[screenStateKey{nodeID: nodeID, set: set}]
	if bs == nil {
		if _, hasNode := s.Nodes[nodeID]; hasNode {
			return fmt.Errorf("gameui: node %q has no state set %q", nodeID, set)
		}
		return fmt.Errorf("gameui: screen has no node %q with states", nodeID)
	}
	if _, ok := bs.def.Values[value]; !ok {
		return fmt.Errorf("gameui: node %q state set %q has no value %q", nodeID, set, value)
	}
	changed := bs.current != value
	bs.current = value
	s.applyStateSetNodes(bs)
	if changed && bs.def.Transition != "" {
		s.Play(bs.def.Transition)
	}
	return nil
}

// State returns the active state value for the named state set on nodeID,
// or "" if s is nil or no such node or state set is declared.
func (s *BuiltScreen) State(nodeID, set string) string {
	if s == nil || s.stateSets == nil {
		return ""
	}
	if bs := s.stateSets[screenStateKey{nodeID: nodeID, set: set}]; bs != nil {
		return bs.current
	}
	return ""
}

func (s *BuiltScreen) applyStateSetNodes(bs *builtStateSet) {
	for _, targetID := range bs.affectedNodes {
		mask := bs.affectedFields[targetID]
		if mask == 0 {
			continue
		}
		s.applyNodeStateFields(targetID, mask)
	}
}

func (s *BuiltScreen) combinedOverrideFor(targetID string) ScreenNodeOverrideDoc {
	var combined ScreenNodeOverrideDoc
	for _, bs := range s.nodeStates[targetID] {
		targets := bs.def.Values[bs.current]
		ov, ok := targets[targetID]
		if !ok {
			continue
		}
		if ov.Visible != nil {
			combined.Visible = ov.Visible
		}
		if ov.TextKey != nil {
			combined.TextKey = ov.TextKey
		}
		if ov.TextColor != nil {
			combined.TextColor = ov.TextColor
		}
		if ov.Background != nil {
			combined.Background = ov.Background
		}
		if ov.Sprite != nil {
			combined.Sprite = ov.Sprite
		}
		if ov.SpriteFrame != nil {
			combined.SpriteFrame = ov.SpriteFrame
		}
		if ov.Offset != nil {
			combined.Offset = ov.Offset
		}
		if ov.Width != nil {
			combined.Width = ov.Width
		}
		if ov.Height != nil {
			combined.Height = ov.Height
		}
		if ov.Variation != nil {
			combined.Variation = ov.Variation
		}
	}
	return combined
}

func (s *BuiltScreen) resolveTextKey(key string) string {
	if key == "" {
		return ""
	}
	if s.textLookup != nil {
		return s.textLookup(key)
	}
	return key
}

func (s *BuiltScreen) applyNodeStateFields(targetID string, mask overrideFieldMask) {
	idx, ok := s.recordByID[targetID]
	if !ok {
		return
	}
	rec := &s.records[idx]
	ov := s.combinedOverrideFor(targetID)

	if mask&ovFieldVisible != 0 {
		visible := true
		if ov.Visible != nil {
			visible = *ov.Visible
		}
		rec.appHidden = !visible
		setWidgetHidden(rec.widget, rec.appHidden || rec.deviceHidden)
	}

	if mask&ovFieldTextKey != 0 {
		key := rec.doc.TextKey
		if ov.TextKey != nil {
			key = *ov.TextKey
			rec.activeTextKey = key
		} else {
			rec.activeTextKey = ""
		}
		txt := s.resolveTextKey(key)
		switch w := rec.widget.(type) {
		case *Label:
			w.Text = txt
		case *Button:
			w.Text = txt
		case *TouchButton:
			w.Text = txt
		case *ProgressBar:
			w.Label = txt
		case *Slider:
			w.Label = txt
		case *Toggle:
			w.Label = txt
		case *ColorButton:
			w.Text = txt
		}
	}

	if mask&ovFieldTextColor != 0 {
		col := rec.baseTextColor
		if ov.TextColor != nil {
			if parsed, err := csscolor.Parse(*ov.TextColor); err == nil {
				col = parsed
			}
		}
		applyWidgetTextColor(rec, col)
	}

	if mask&ovFieldBackground != 0 {
		col := rec.baseBG
		if ov.Background != nil {
			if parsed, err := csscolor.Parse(*ov.Background); err == nil {
				col = parsed
			}
		}
		applyWidgetBackground(rec, col)
	}

	if mask&ovFieldVariation != 0 {
		variation := rec.doc.Variation
		if ov.Variation != nil {
			variation = *ov.Variation
		}
		switch w := rec.widget.(type) {
		case *Label:
			w.Variation = variation
		case *RichLabel:
			w.Variation = variation
		case *Button:
			w.Variation = variation
		case *Toggle:
			w.Variation = variation
		case *Slider:
			w.Variation = variation
		case *ProgressBar:
			w.Variation = variation
		case *TextField:
			w.Variation = variation
		case *ScrollList:
			w.Variation = variation
		case *VBox:
			w.Variation = variation
		case *HBox:
			w.Variation = variation
		case *Grid:
			w.Variation = variation
		case *Flow:
			w.Variation = variation
		case *AspectBox:
			w.Variation = variation
		case *Scroll:
			w.Variation = variation
		case *Tabs:
			w.Variation = variation
		case *ScreenCanvas:
			w.Variation = variation
		case *SplitContainer:
			w.Variation = variation
		case *SpinBox:
			w.Variation = variation
		case *ColorButton:
			w.Variation = variation
		}
	}

	if mask&(ovFieldSprite|ovFieldSpriteFrame) != 0 {
		spritePath := rec.doc.Sprite
		if ov.Sprite != nil {
			spritePath = *ov.Sprite
		}
		spriteFrame := rec.doc.SpriteFrame
		if ov.SpriteFrame != nil {
			spriteFrame = *ov.SpriteFrame
		}
		s.applyWidgetSprite(rec.widget, spritePath, spriteFrame)
	}

	if mask&(ovFieldOffset|ovFieldWidth|ovFieldHeight) != 0 {
		effOffset := ScreenOffsetDoc{}
		if rec.doc.Offset != nil {
			effOffset = *rec.doc.Offset
		}
		if ov.Offset != nil {
			effOffset = *ov.Offset
		}
		effWidth := rec.doc.Width
		if ov.Width != nil {
			effWidth = *ov.Width
		}
		effHeight := rec.doc.Height
		if ov.Height != nil {
			effHeight = *ov.Height
		}
		effSizeMode := rec.doc.SizeMode
		widgetW := effWidth
		if effSizeMode == SizeFitText {
			if ov.Width != nil && *ov.Width > 0 {
				effSizeMode = SizeFixed
			} else {
				widgetW = 0
			}
		}

		if mask&(ovFieldWidth|ovFieldHeight) != 0 {
			setWidgetSize(rec.widget, widgetW, effHeight)
		}
		if rec.parentCanvas != nil && rec.itemIndex >= 0 && rec.itemIndex < len(rec.parentCanvas.Items) {
			it := &rec.parentCanvas.Items[rec.itemIndex]
			if mask&ovFieldOffset != 0 {
				it.Offset = effOffset
			}
			if mask&ovFieldWidth != 0 {
				it.FixedWidth = effWidth
				it.SizeMode = effSizeMode
			}
			if mask&ovFieldHeight != 0 {
				it.FixedHeight = effHeight
			}
			it.PassThrough = rec.doc.Type == NodeContainer && effWidth == 0 && effHeight == 0 && (rec.doc.Anchor == "" || rec.doc.Anchor == AnchorFill) && effOffset == (ScreenOffsetDoc{})
		} else if mask&ovFieldOffset != 0 {
			if tr := WidgetTransform(rec.widget); tr != nil {
				tr.X = effOffset.X
				tr.Y = effOffset.Y
			}
		}
	}
}

func applyWidgetTextColor(rec *builtNodeRecord, col core.Color) {
	switch w := rec.widget.(type) {
	case *Label:
		w.Color = col
	case *Button:
		w.TextColor = col
	case *TouchButton:
		w.TextColor = col
	case *TouchStick:
		w.KnobColor = col
	case *TextField:
		w.TextColor = col
	case *ProgressBar:
		w.TextColor = col
	case *Slider:
		w.TextColor = col
	case *Toggle:
		w.TextColor = col
	case *SpinBox:
		w.TextColor = col
	case *ColorButton:
		w.TextColor = col
	case *HBox:
		for _, pr := range rec.nodePrompts {
			if pr.text != nil {
				pr.text.Color = col
			}
		}
	}
}

func applyWidgetBackground(rec *builtNodeRecord, col core.Color) {
	cr := max(0, rec.doc.CornerRadius)
	switch w := rec.widget.(type) {
	case *VBox:
		if col != 0 {
			w.DrawBackground = func(d *core.Drawing, b core.Bounds) {
				d.SetFillColor(col).FillPath(rectPath(float32(b.Origin.X), float32(b.Origin.Y), float32(b.Size.Width), float32(b.Size.Height), cr), core.NonZero)
			}
		} else {
			w.DrawBackground = nil
		}
	case *HBox:
		if col != 0 {
			w.DrawBackground = func(d *core.Drawing, b core.Bounds) {
				d.SetFillColor(col).FillPath(rectPath(float32(b.Origin.X), float32(b.Origin.Y), float32(b.Size.Width), float32(b.Size.Height), cr), core.NonZero)
			}
		} else {
			w.DrawBackground = nil
		}
	case *ScreenCanvas:
		w.Background = col
	case *Label:
		w.Background = col
	case *Button:
		w.Background = col
	case *SpriteRow:
		w.Color = col
	case *Image:
		w.Color = col
	case *ColorRect:
		w.Color = col
	case *TouchStick:
		w.BaseColor = col
	case *TouchButton:
		w.Background = col
	case *TextField:
		w.Background = col
	case *ProgressBar:
		w.TrackColor = col
	case *Slider:
		w.Background = col
	case *Toggle:
		w.Background = col
	case *ScrollList:
		w.Background = col
	case *Grid:
		w.Background = col
	case *Flow:
		w.Background = col
	case *AspectBox:
		w.Background = col
	case *Scroll:
		w.Background = col
	case *Tabs:
		w.Background = col
	case *SubViewport3D:
		w.Background = col
	case *SplitContainer:
		w.Background = col
	case *SpinBox:
		w.Background = col
	case *ColorButton:
		w.Color = col
	}
}

func (s *BuiltScreen) applyWidgetSprite(w Widget, spritePath, spriteFrame string) {
	switch v := w.(type) {
	case *SpriteRow:
		v.SpritePath = spritePath
		v.SpriteFrame = spriteFrame
		v.Image = core.ImageSource{}
		v.Src = core.Bounds{}
		v.HasImage = false
		if spritePath != "" && s.sprites != nil {
			if img, src, ok := s.sprites(spritePath, spriteFrame); ok {
				v.Image = img
				v.Src = src
				v.HasImage = true
			}
		}
	case *Image:
		v.SpritePath = spritePath
		v.SpriteFrame = spriteFrame
		v.Image = core.ImageSource{}
		v.Src = core.Bounds{}
		v.HasImage = false
		v.Insets = NineSliceInsets{}
		if spritePath != "" && s.sprites != nil {
			if img, src, ok := s.sprites(spritePath, spriteFrame); ok {
				v.Image = img
				v.Src = src
				v.HasImage = true
			}
		}
		if spritePath != "" && s.spriteInsets != nil {
			if ins, ok := s.spriteInsets(spritePath, spriteFrame); ok {
				v.Insets = ins
			}
		}
	}
}

func setWidgetSize(w Widget, width, height float32) {
	switch v := w.(type) {
	case *VBox:
		v.Width = width
		v.Height = height
	case *HBox:
		v.Width = width
		v.Height = height
	case *ScreenCanvas:
		v.Width = width
		v.Height = height
	case *Label:
		v.Width = width
		v.Height = height
	case *Button:
		v.Width = width
		v.Height = height
	case *SpriteRow:
		v.Width = width
		v.Height = height
	case *Image:
		v.Width = width
		v.Height = height
	case *ColorRect:
		v.Width = width
		v.Height = height
	case *ImageProgress:
		v.Width = width
		v.Height = height
	case *TouchStick:
		v.Width = width
		v.Height = height
	case *TouchButton:
		v.Width = width
		v.Height = height
	case *TextField:
		v.Width = width
		v.Height = height
	case *ProgressBar:
		v.Width = width
		v.Height = height
	case *Slider:
		v.Width = width
		v.Height = height
	case *Toggle:
		v.Width = width
		v.Height = height
	case *ScrollList:
		v.Width = width
		v.Height = height
	case *Grid:
		v.Width = width
		v.Height = height
	case *Flow:
		v.Width = width
		v.Height = height
	case *AspectBox:
		v.Width = width
		v.Height = height
	case *Scroll:
		v.Width = width
		v.Height = height
	case *Tabs:
		v.Width = width
		v.Height = height
	case *Custom:
		v.Width = width
		v.Height = height
	case *SubViewport3D:
		v.Width = width
		v.Height = height
	case *SplitContainer:
		v.Width = width
		v.Height = height
	case *SpinBox:
		v.Width = width
		v.Height = height
	case *ColorButton:
		v.Width = width
		v.Height = height
	}
}

package gamewidget

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// MaxScreenNesting is how many screen files deep ResolveScreen follows fragment instances.
const MaxScreenNesting = 64

// MaxResolvedScreenNodes is the most nodes ResolveScreen creates for one screen, counting each copy of an instanced node.
const MaxResolvedScreenNodes = 1 << 14

// RefersToScreens reports whether doc contains any unresolved node that references another *.screen.yaml
// fragment (either a fragment instance via screen: or a list node's item: template not yet loaded by ResolveScreen).
func (doc *ScreenDoc) RefersToScreens() bool {
	if doc == nil {
		return false
	}
	return nodesReferToScreens(doc.Nodes, doc.itemDocs)
}

func nodesReferToScreens(nodes []ScreenNodeDoc, itemDocs map[string]*ScreenDoc) bool {
	for i := range nodes {
		if nodes[i].Screen != "" || (nodes[i].Item != "" && itemDocs[nodes[i].Item] == nil) || nodesReferToScreens(nodes[i].Children, itemDocs) {
			return true
		}
		if nodes[i].Child != nil && nodesReferToScreens([]ScreenNodeDoc{*nodes[i].Child}, itemDocs) {
			return true
		}
		for j := range nodes[i].Tabs {
			if nodes[i].Tabs[j].Child != nil && nodesReferToScreens([]ScreenNodeDoc{*nodes[i].Tabs[j].Child}, itemDocs) {
				return true
			}
		}
	}
	return false
}

// ResolveScreen validates doc and returns a self-contained copy with every instanced screen fragment
// loaded from fsys, overrides applied, and instanced node IDs prefixed with "<instanceID>/"
// (nested instances are prefixed recursively, such as "dialog/play/label").
//
// ResolveScreen refuses cycles, chains deeper than MaxScreenNesting, results exceeding MaxResolvedScreenNodes,
// missing or invalid fragment files, controller_reconnect nodes inside instanced fragments,
// overrides targeting unknown node IDs, and any resolved tree that fails screen validation.
//
// ResolveScreen never mutates doc, and fsys may be nil when doc refers to no other screen files.
func ResolveScreen(doc *ScreenDoc, fsys fs.FS) (*ScreenDoc, error) {
	if err := ValidateScreen(doc); err != nil {
		return nil, err
	}
	if !doc.RefersToScreens() {
		out := doc.Clone()
		out.resolved = true
		return out, nil
	}
	r := &screenResolver{
		fsys: fsys,
		done: make(map[string]*ScreenDoc),
	}
	return r.resolve(doc, "")
}

type screenResolver struct {
	fsys  fs.FS
	done  map[string]*ScreenDoc
	stack []string
	nodes int
}

func (r *screenResolver) spend(n int, fieldPath string) error {
	r.nodes += n
	if r.nodes > MaxResolvedScreenNodes {
		return loaderr.Errorf(fieldPath, "reduce the number of repeated fragment instances in this screen", "gameui: resolving screen creates more than %d nodes", MaxResolvedScreenNodes)
	}
	return nil
}

func (r *screenResolver) file(fragPath, refFieldPath string) (*ScreenDoc, error) {
	if d, ok := r.done[fragPath]; ok {
		return d, nil
	}
	if i := slices.Index(r.stack, fragPath); i >= 0 {
		chain := append(slices.Clone(r.stack[i:]), fragPath)
		quoted := make([]string, len(chain))
		for j, s := range chain {
			quoted[j] = fmt.Sprintf("%q", s)
		}
		return nil, loaderr.Errorf(refFieldPath, "break the recursive screen reference cycle", "gameui: screen cycle %s", strings.Join(quoted, " -> "))
	}
	if len(r.stack) >= MaxScreenNesting {
		return nil, loaderr.Errorf(refFieldPath, "flatten nested screen fragment references", "gameui: screen %q nests screen fragments deeper than %d levels", fragPath, MaxScreenNesting)
	}
	if r.fsys == nil {
		return nil, loaderr.Errorf(refFieldPath, "pass a non-nil fs.FS containing referenced screen fragments to ResolveScreen", "gameui: screen %q requires a file system", fragPath)
	}
	data, err := fs.ReadFile(r.fsys, fragPath)
	if err != nil {
		return nil, loaderr.Errorf(refFieldPath, "create the referenced screen file or fix the screen path", "gameui: load screen %q: %w", fragPath, err)
	}
	raw, err := ParseScreen(data)
	if err != nil {
		withFile := loaderr.WithFile(err, fragPath)
		return nil, loaderr.Errorf(refFieldPath, "fix the referenced screen file", "gameui: screen %q: %w", fragPath, withFile)
	}
	r.stack = append(r.stack, fragPath)
	res, err := r.resolve(raw, fragPath)
	r.stack = r.stack[:len(r.stack)-1]
	if err != nil {
		if len(r.stack) == 0 {
			if le, ok := loaderr.As(err); ok {
				cp := *le
				cp.Field = refFieldPath
				return nil, &cp
			}
		}
		return nil, err
	}
	r.done[fragPath] = res
	return res, nil
}

func (r *screenResolver) resolve(doc *ScreenDoc, sourcePath string) (*ScreenDoc, error) {
	out := doc.Clone()
	out.Nodes = make([]ScreenNodeDoc, len(doc.Nodes))
	itemDocs := make(map[string]*ScreenDoc)
	if len(doc.itemDocs) > 0 {
		for k, v := range doc.itemDocs {
			itemDocs[k] = v.Clone()
		}
	}
	for i := range doc.Nodes {
		expanded, err := r.expandNode(&doc.Nodes[i], []any{"nodes", i}, itemDocs)
		if err != nil {
			return nil, err
		}
		out.Nodes[i] = expanded
	}
	if len(itemDocs) > 0 {
		out.itemDocs = itemDocs
	} else {
		out.itemDocs = nil
	}
	out.resolved = true
	if err := validateScreen(out, true); err != nil {
		if sourcePath == "" {
			return nil, err
		}
		return nil, fmt.Errorf("gameui: screen %q resolves to an invalid screen: %w", sourcePath, err)
	}
	return out, nil
}

func (r *screenResolver) expandNode(n *ScreenNodeDoc, path []any, itemDocs map[string]*ScreenDoc) (ScreenNodeDoc, error) {
	fieldPath := func(sub ...any) string {
		all := make([]any, 0, len(path)+len(sub))
		all = append(all, path...)
		all = append(all, sub...)
		return loaderr.Path(all...)
	}
	if err := r.spend(1, loaderr.Path(path...)); err != nil {
		return ScreenNodeDoc{}, err
	}

	out := cloneScreenNode(*n)
	out.Screen = ""
	out.Overrides = nil
	out.Children = nil

	var kids []ScreenNodeDoc
	if n.Screen != "" {
		out.Type = NodeContainer
		inst, err := r.file(n.Screen, fieldPath("screen"))
		if err != nil {
			return ScreenNodeDoc{}, err
		}
		if hasReconnectNode(inst.Nodes) {
			return ScreenNodeDoc{}, loaderr.Errorf(fieldPath("screen"), "move controller_reconnect out of the instanced fragment into the top-level screen", "gameui: node %q cannot instance screen %q containing a controller_reconnect overlay", n.ID, n.Screen)
		}
		count := countResolvedScreenNodes(inst.Nodes)
		if err := r.spend(count, fieldPath("screen")); err != nil {
			return ScreenNodeDoc{}, err
		}
		for k, v := range inst.itemDocs {
			itemDocs[k] = v.Clone()
		}
		instNodes := make([]ScreenNodeDoc, len(inst.Nodes))
		for i := range inst.Nodes {
			instNodes[i] = cloneScreenNode(inst.Nodes[i])
		}
		prefixScreenNodeGroups(instNodes, n.ID+"/")
		if len(n.Overrides) > 0 {
			byID := make(map[string]*ScreenNodeDoc, count)
			indexScreenNodes(instNodes, byID)
			for _, targetID := range slices.Sorted(maps.Keys(n.Overrides)) {
				target, ok := byID[targetID]
				if !ok {
					return ScreenNodeDoc{}, loaderr.Errorf(fieldPath("overrides", targetID), "use an existing node id from the instanced screen fragment or remove this override", "gameui: node %q overrides unknown node %q in screen %q", n.ID, targetID, n.Screen)
				}
				ov := n.Overrides[targetID]
				ovPath := func(sub ...any) string {
					all := make([]any, 0, len(path)+2+len(sub))
					all = append(all, path...)
					all = append(all, "overrides", targetID)
					all = append(all, sub...)
					return loaderr.Path(all...)
				}
				if err := validateScreenOverrideForType(n.ID, targetID, target.Type, ov, ovPath); err != nil {
					return ScreenNodeDoc{}, err
				}
				prevMin, prevMax := target.Min, target.Max
				ov.applyTo(target)
				if nodeSupportsRange(target.Type) && target.Min == 0 && target.Max == 0 && ((ov.Max != nil && prevMax != 0) || (ov.Min != nil && prevMin != 0)) {
					badField := "max"
					if ov.Max == nil {
						badField = "min"
					}
					return ScreenNodeDoc{}, loaderr.Errorf(ovPath(badField), "set max greater than min", "gameui: node %q override %q range [%v, %v] requires min < max", n.ID, targetID, target.Min, target.Max)
				}
				if _, err := validateScreenNodeFields(target, target.Type, ovPath, 1, deviceClassFilter{}, nil, nil); err != nil {
					return ScreenNodeDoc{}, err
				}
			}
		}
		prefixScreenNodeIDs(instNodes, n.ID+"/")
		kids = append(kids, instNodes...)
	}

	if n.Type == NodeList && n.Item != "" {
		inst, err := r.file(n.Item, fieldPath("item"))
		if err != nil {
			return ScreenNodeDoc{}, err
		}
		if hasReconnectNode(inst.Nodes) {
			return ScreenNodeDoc{}, loaderr.Errorf(fieldPath("item"), "move controller_reconnect out of the list item fragment into the top-level screen", "gameui: list node %q cannot use item fragment %q containing a controller_reconnect overlay", n.ID, n.Item)
		}
		itemDocs[n.Item] = inst.Clone()
	}

	if n.Child != nil {
		childPath := make([]any, 0, len(path)+1)
		childPath = append(childPath, path...)
		childPath = append(childPath, "child")
		ch, err := r.expandNode(n.Child, childPath, itemDocs)
		if err != nil {
			return ScreenNodeDoc{}, err
		}
		out.Child = &ch
	}
	for ti := range n.Tabs {
		if n.Tabs[ti].Child != nil {
			tabChildPath := make([]any, 0, len(path)+3)
			tabChildPath = append(tabChildPath, path...)
			tabChildPath = append(tabChildPath, "tabs", ti, "child")
			ch, err := r.expandNode(n.Tabs[ti].Child, tabChildPath, itemDocs)
			if err != nil {
				return ScreenNodeDoc{}, err
			}
			out.Tabs[ti].Child = &ch
		}
	}

	for i := range n.Children {
		childPath := make([]any, 0, len(path)+2)
		childPath = append(childPath, path...)
		childPath = append(childPath, "children", i)
		child, err := r.expandNode(&n.Children[i], childPath, itemDocs)
		if err != nil {
			return ScreenNodeDoc{}, err
		}
		kids = append(kids, child)
	}
	out.Children = kids
	return out, nil
}

func validateScreenOverrideForType(nodeID, targetID string, effType ScreenNodeType, ov ScreenNodeOverride, ovPath func(...any) string) error {
	if ov.SizeMode != nil && !nodeSupportsSizeMode(effType) {
		return loaderr.Errorf(ovPath("sizeMode"), "remove sizeMode; only label and button nodes support sizeMode", "gameui: node %q override %q of type %q does not support sizeMode", nodeID, targetID, effType)
	}
	if ov.Padding != nil && !nodeSupportsPadding(effType) {
		return loaderr.Errorf(ovPath("padding"), "remove padding; only vbox, hbox, label, button, prompt, action_bar, text_field, and list nodes support padding", "gameui: node %q override %q of type %q does not support padding", nodeID, targetID, effType)
	}
	if ov.Spacing != nil && !nodeSupportsSpacing(effType) {
		return loaderr.Errorf(ovPath("spacing"), "remove spacing; only vbox, hbox, sprite_row, prompt, action_bar, and list nodes support spacing", "gameui: node %q override %q of type %q does not support spacing", nodeID, targetID, effType)
	}
	if ov.TextKey != nil && !nodeSupportsText(effType) {
		return loaderr.Errorf(ovPath("textKey"), "remove textKey; only label, button, touch_button, progress_bar, slider, and toggle nodes support textKey", "gameui: node %q override %q of type %q does not support textKey", nodeID, targetID, effType)
	}
	if ov.PlaceholderKey != nil && effType != NodeTextField {
		return loaderr.Errorf(ovPath("placeholderKey"), "remove placeholderKey; only text_field nodes support placeholderKey", "gameui: node %q override %q of type %q does not support placeholderKey", nodeID, targetID, effType)
	}
	if ov.Label != nil && effType != NodePrompt {
		return loaderr.Errorf(ovPath("label"), "use label on prompt nodes", "gameui: node %q override %q of type %q does not support label", nodeID, targetID, effType)
	}
	if ov.TitleKey != nil && effType != NodeControllerReconnect {
		return loaderr.Errorf(ovPath("titleKey"), "remove titleKey; it belongs on controller_reconnect nodes", "gameui: node %q override %q of type %q does not support titleKey", nodeID, targetID, effType)
	}
	if ov.MessageKey != nil && effType != NodeControllerReconnect {
		return loaderr.Errorf(ovPath("messageKey"), "remove messageKey; it belongs on controller_reconnect nodes", "gameui: node %q override %q of type %q does not support messageKey", nodeID, targetID, effType)
	}
	if ov.FocusOrder != nil && !nodeSupportsFocusOrder(effType) {
		return loaderr.Errorf(ovPath("focusOrder"), "remove focusOrder; only button, touch_button, text_field, slider, toggle, list, and custom nodes support focusOrder", "gameui: node %q override %q of type %q does not support focusOrder", nodeID, targetID, effType)
	}
	if ov.TouchHitSize != nil && !nodeSupportsTouchHitSize(effType) {
		return loaderr.Errorf(ovPath("touchHitSize"), "remove touchHitSize; only button, touch_stick, touch_button, slider, and toggle nodes support touchHitSize", "gameui: node %q override %q of type %q does not support touchHitSize", nodeID, targetID, effType)
	}
	if ov.Sprite != nil && !nodeSupportsSprite(effType) {
		return loaderr.Errorf(ovPath("sprite"), "remove sprite; only sprite_row and image nodes support sprite", "gameui: node %q override %q of type %q does not support sprite", nodeID, targetID, effType)
	}
	if ov.SpriteFrame != nil && !nodeSupportsSprite(effType) {
		return loaderr.Errorf(ovPath("spriteFrame"), "remove spriteFrame; only sprite_row and image nodes support spriteFrame", "gameui: node %q override %q of type %q does not support spriteFrame", nodeID, targetID, effType)
	}
	if ov.Scale != nil && effType != NodeImage {
		return loaderr.Errorf(ovPath("scale"), "remove scale; only image nodes support scale", "gameui: node %q override %q of type %q does not support scale", nodeID, targetID, effType)
	}
	if ov.SpriteCount != nil && effType != NodeSpriteRow {
		return loaderr.Errorf(ovPath("spriteCount"), "remove spriteCount; only sprite_row nodes support spriteCount", "gameui: node %q override %q of type %q does not support spriteCount", nodeID, targetID, effType)
	}
	for _, layer := range []struct {
		name string
		set  bool
	}{
		{"under", ov.Under != nil},
		{"progress", ov.Progress != nil},
		{"over", ov.Over != nil},
	} {
		if layer.set && !nodeSupportsImageProgress(effType) {
			return loaderr.Errorf(ovPath(layer.name), fmt.Sprintf("remove %s; only image_progress nodes support %s", layer.name, layer.name), "gameui: node %q override %q of type %q does not support %s", nodeID, targetID, effType, layer.name)
		}
	}
	for _, rf := range []struct {
		name string
		set  bool
	}{
		{"min", ov.Min != nil},
		{"max", ov.Max != nil},
		{"value", ov.Value != nil},
	} {
		if rf.set && !nodeSupportsRange(effType) {
			return loaderr.Errorf(ovPath(rf.name), fmt.Sprintf("remove %s; only image_progress, progress_bar, slider, and spin_box nodes support %s", rf.name, rf.name), "gameui: node %q override %q of type %q does not support %s", nodeID, targetID, effType, rf.name)
		}
	}
	if ov.Step != nil && effType != NodeSlider && effType != NodeSpinBox {
		return loaderr.Errorf(ovPath("step"), "remove step; only slider and spin_box nodes support step", "gameui: node %q override %q of type %q does not support step", nodeID, targetID, effType)
	}
	if ov.Variation != nil && !nodeSupportsVariation(effType) {
		return loaderr.Errorf(ovPath("variation"), "remove variation; only styled widget and container nodes support variation", "gameui: node %q override %q of type %q does not support variation", nodeID, targetID, effType)
	}
	if ov.FillColor != nil && effType != NodeProgressBar {
		return loaderr.Errorf(ovPath("fillColor"), "remove fillColor; only progress_bar nodes support fillColor", "gameui: node %q override %q of type %q does not support fillColor", nodeID, targetID, effType)
	}
	for _, tf := range []struct {
		name string
		set  bool
	}{
		{"style", ov.Style != nil},
		{"checked", ov.Checked != nil},
		{"group", ov.Group != nil},
	} {
		if tf.set && effType != NodeToggle {
			return loaderr.Errorf(ovPath(tf.name), fmt.Sprintf("remove %s; only toggle nodes support %s", tf.name, tf.name), "gameui: node %q override %q of type %q does not support %s", nodeID, targetID, effType, tf.name)
		}
	}
	for _, ts := range []struct {
		name string
		set  bool
	}{
		{"fontSize", ov.FontSize != nil},
		{"outline", ov.Outline != nil},
		{"outlineColor", ov.OutlineColor != nil},
		{"shadow", ov.Shadow != nil},
		{"shadowColor", ov.ShadowColor != nil},
		{"shadowBlur", ov.ShadowBlur != nil},
		{"underline", ov.Underline != nil},
		{"strike", ov.Strike != nil},
	} {
		if ts.set && !nodeSupportsTextStyle(effType) && (ts.name != "fontSize" || !nodeSupportsFontSize(effType)) {
			return loaderr.Errorf(ovPath(ts.name), fmt.Sprintf("remove %s; this node does not display styled text", ts.name), "gameui: node %q override %q of type %q does not support %s", nodeID, targetID, effType, ts.name)
		}
	}
	for _, tw := range []struct {
		name string
		set  bool
	}{
		{"wrap", ov.Wrap != nil},
		{"overrun", ov.Overrun != nil},
		{"maxLines", ov.MaxLines != nil},
	} {
		if tw.set && !nodeSupportsTextWrap(effType) {
			return loaderr.Errorf(ovPath(tw.name), fmt.Sprintf("remove %s; only label and button nodes support %s", tw.name, tw.name), "gameui: node %q override %q of type %q does not support %s", nodeID, targetID, effType, tw.name)
		}
	}
	if ov.TextColor != nil && !nodeSupportsTextColor(effType) {
		return loaderr.Errorf(ovPath("textColor"), "remove textColor; this node does not display styled text or a thumbstick", "gameui: node %q override %q of type %q does not support textColor", nodeID, targetID, effType)
	}
	if ov.Background != nil && !nodeSupportsBackground(effType) {
		return loaderr.Errorf(ovPath("background"), "remove background; image_progress draws its under, progress, and over layers and rich_label draws only its text", "gameui: node %q override %q of type %q does not support background", nodeID, targetID, effType)
	}
	if ov.CornerRadius != nil && !nodeSupportsCornerRadius(effType) {
		return loaderr.Errorf(ovPath("cornerRadius"), "remove cornerRadius; this node does not draw a rounded background", "gameui: node %q override %q of type %q does not support cornerRadius", nodeID, targetID, effType)
	}
	if ov.Material != nil && !nodeSupportsMaterial(effType) {
		return loaderr.Errorf(ovPath("material"), "remove material; only container, vbox, hbox, button, progress_bar, image_progress, image, and color_rect nodes support material", "gameui: node %q override %q of type %q does not support material", nodeID, targetID, effType)
	}
	if ov.Backdrop != nil && !nodeSupportsBackdrop(effType) {
		return loaderr.Errorf(ovPath("backdrop"), "remove backdrop; only container, vbox, hbox, grid, flow, aspect_box, scroll, tabs, button, and color_rect nodes support backdrop", "gameui: node %q override %q of type %q does not support backdrop", nodeID, targetID, effType)
	}
	if effType != NodeViewport3D {
		for _, vf := range []struct {
			name string
			set  bool
		}{
			{"scene", ov.Scene != nil},
			{"camera", ov.Camera != nil},
			{"renderMode", ov.RenderMode != nil},
			{"updateMode", ov.UpdateMode != nil},
			{"refreshRate", ov.RefreshRate != nil},
			{"interaction", ov.Interaction != nil},
			{"transparentBackground", ov.TransparentBackground != nil},
			{"msaa", ov.MSAA != nil},
		} {
			if vf.set {
				return loaderr.Errorf(ovPath(vf.name), fmt.Sprintf("remove %s; only viewport3d nodes support %s", vf.name, vf.name), "gameui: node %q override %q of type %q does not support %s", nodeID, targetID, effType, vf.name)
			}
		}
	}
	if ov.ClipContents != nil && !nodeSupportsClipContents(effType) {
		return loaderr.Errorf(ovPath("clipContents"), "remove clipContents; only vbox, hbox, grid, flow, container, and split_container nodes support clipContents", "gameui: node %q override %q of type %q does not support clipContents", nodeID, targetID, effType)
	}
	return nil
}

func (ov *ScreenNodeOverride) applyTo(n *ScreenNodeDoc) {
	if ov == nil || n == nil {
		return
	}
	if ov.SizeMode != nil {
		n.SizeMode = *ov.SizeMode
	}
	if ov.Width != nil {
		n.Width = *ov.Width
	}
	if ov.Height != nil {
		n.Height = *ov.Height
	}
	if ov.Padding != nil {
		pad := *ov.Padding
		n.Padding = &pad
	}
	if ov.Spacing != nil {
		n.Spacing = *ov.Spacing
	}
	if ov.TextKey != nil {
		n.TextKey = *ov.TextKey
	}
	if ov.PlaceholderKey != nil {
		n.PlaceholderKey = *ov.PlaceholderKey
	}
	if ov.Label != nil {
		n.Label = *ov.Label
	}
	if ov.TitleKey != nil {
		n.TitleKey = *ov.TitleKey
	}
	if ov.MessageKey != nil {
		n.MessageKey = *ov.MessageKey
	}
	if ov.FocusOrder != nil {
		n.FocusOrder = *ov.FocusOrder
	}
	if ov.TouchHitSize != nil {
		n.TouchHitSize = *ov.TouchHitSize
	}
	if ov.DeviceClasses != nil {
		n.DeviceClasses = slices.Clone(*ov.DeviceClasses)
	}
	if ov.Sprite != nil {
		n.Sprite = *ov.Sprite
	}
	if ov.SpriteFrame != nil {
		n.SpriteFrame = *ov.SpriteFrame
	}
	if ov.Scale != nil {
		n.Scale = *ov.Scale
	}
	if ov.SpriteCount != nil {
		n.SpriteCount = *ov.SpriteCount
	}
	if ov.Under != nil {
		n.Under = *ov.Under
	}
	if ov.Progress != nil {
		n.Progress = *ov.Progress
	}
	if ov.Over != nil {
		n.Over = *ov.Over
	}
	if ov.Min != nil {
		n.Min = *ov.Min
	}
	if ov.Max != nil {
		n.Max = *ov.Max
	}
	if ov.Step != nil {
		n.Step = *ov.Step
	}
	if ov.Value != nil {
		n.Value = *ov.Value
	}
	if ov.FillColor != nil {
		n.FillColor = *ov.FillColor
	}
	if ov.Style != nil {
		n.Style = *ov.Style
	}
	if ov.Variation != nil {
		n.Variation = *ov.Variation
	}
	if ov.Checked != nil {
		n.Checked = *ov.Checked
	}
	if ov.Group != nil {
		n.Group = *ov.Group
	}
	if ov.FontSize != nil {
		n.FontSize = *ov.FontSize
	}
	if ov.TextColor != nil {
		n.TextColor = *ov.TextColor
	}
	if ov.Outline != nil {
		n.Outline = *ov.Outline
	}
	if ov.OutlineColor != nil {
		n.OutlineColor = *ov.OutlineColor
	}
	if ov.Shadow != nil {
		sh := *ov.Shadow
		n.Shadow = &sh
	}
	if ov.ShadowColor != nil {
		n.ShadowColor = *ov.ShadowColor
	}
	if ov.ShadowBlur != nil {
		n.ShadowBlur = *ov.ShadowBlur
	}
	if ov.Underline != nil {
		n.Underline = *ov.Underline
	}
	if ov.Strike != nil {
		n.Strike = *ov.Strike
	}
	if ov.Wrap != nil {
		n.Wrap = *ov.Wrap
	}
	if ov.Overrun != nil {
		n.Overrun = *ov.Overrun
	}
	if ov.MaxLines != nil {
		n.MaxLines = *ov.MaxLines
	}
	if ov.Background != nil {
		n.Background = *ov.Background
	}
	if ov.CornerRadius != nil {
		n.CornerRadius = *ov.CornerRadius
	}
	if ov.Alpha != nil {
		v := *ov.Alpha
		n.Alpha = &v
	}
	if ov.ScaleX != nil {
		v := *ov.ScaleX
		n.ScaleX = &v
	}
	if ov.ScaleY != nil {
		v := *ov.ScaleY
		n.ScaleY = &v
	}
	if ov.Rotation != nil {
		n.Rotation = *ov.Rotation
	}
	if ov.Pivot != nil {
		p := *ov.Pivot
		n.Pivot = &p
	}
	if ov.Material != nil {
		n.Material = cloneScreenMaterial(ov.Material)
	}
	if ov.Backdrop != nil {
		n.Backdrop = cloneScreenBackdrop(ov.Backdrop)
	}
	if ov.Scene != nil {
		n.Scene = *ov.Scene
	}
	if ov.Camera != nil {
		n.Camera = cloneScreenCamera3D(ov.Camera)
	}
	if ov.RenderMode != nil {
		n.RenderMode = *ov.RenderMode
	}
	if ov.UpdateMode != nil {
		n.UpdateMode = *ov.UpdateMode
	}
	if ov.RefreshRate != nil {
		n.RefreshRate = *ov.RefreshRate
	}
	if ov.Interaction != nil {
		n.Interaction = *ov.Interaction
	}
	if ov.TransparentBackground != nil {
		n.TransparentBackground = *ov.TransparentBackground
	}
	if ov.ClipContents != nil {
		n.ClipContents = *ov.ClipContents
	}
	if ov.MSAA != nil {
		n.MSAA = *ov.MSAA
	}
}

func indexScreenNodes(nodes []ScreenNodeDoc, byID map[string]*ScreenNodeDoc) {
	for i := range nodes {
		byID[nodes[i].ID] = &nodes[i]
		if len(nodes[i].Children) > 0 {
			indexScreenNodes(nodes[i].Children, byID)
		}
		if nodes[i].Child != nil {
			indexScreenNodePtr(nodes[i].Child, byID)
		}
		for j := range nodes[i].Tabs {
			if nodes[i].Tabs[j].Child != nil {
				indexScreenNodePtr(nodes[i].Tabs[j].Child, byID)
			}
		}
	}
}

func indexScreenNodePtr(n *ScreenNodeDoc, byID map[string]*ScreenNodeDoc) {
	if n == nil {
		return
	}
	byID[n.ID] = n
	if len(n.Children) > 0 {
		indexScreenNodes(n.Children, byID)
	}
	if n.Child != nil {
		indexScreenNodePtr(n.Child, byID)
	}
	for j := range n.Tabs {
		if n.Tabs[j].Child != nil {
			indexScreenNodePtr(n.Tabs[j].Child, byID)
		}
	}
}

func prefixScreenNodeIDs(nodes []ScreenNodeDoc, prefix string) {
	for i := range nodes {
		prefixScreenNodeIDPtr(&nodes[i], prefix)
	}
}

func prefixScreenNodeIDPtr(n *ScreenNodeDoc, prefix string) {
	if n == nil {
		return
	}
	n.ID = prefix + n.ID
	// State sets inside the fragment target node IDs in that fragment, so their target keys take the same prefix as the nodes they name.
	for setName, set := range n.States {
		values := make(map[string]map[string]ScreenNodeOverrideDoc, len(set.Values))
		for valName, targets := range set.Values {
			prefixed := make(map[string]ScreenNodeOverrideDoc, len(targets))
			for targetID, ov := range targets {
				prefixed[prefix+targetID] = ov
			}
			values[valName] = prefixed
		}
		set.Values = values
		n.States[setName] = set
	}
	if len(n.Children) > 0 {
		prefixScreenNodeIDs(n.Children, prefix)
	}
	if n.Child != nil {
		prefixScreenNodeIDPtr(n.Child, prefix)
	}
	for j := range n.Tabs {
		if n.Tabs[j].Child != nil {
			prefixScreenNodeIDPtr(n.Tabs[j].Child, prefix)
		}
	}
}

func prefixScreenNodeGroups(nodes []ScreenNodeDoc, prefix string) {
	for i := range nodes {
		prefixScreenNodeGroupPtr(&nodes[i], prefix)
	}
}

func prefixScreenNodeGroupPtr(n *ScreenNodeDoc, prefix string) {
	if n == nil {
		return
	}
	if n.Group != "" {
		n.Group = prefix + n.Group
	}
	if len(n.Children) > 0 {
		prefixScreenNodeGroups(n.Children, prefix)
	}
	if n.Child != nil {
		prefixScreenNodeGroupPtr(n.Child, prefix)
	}
	for j := range n.Tabs {
		if n.Tabs[j].Child != nil {
			prefixScreenNodeGroupPtr(n.Tabs[j].Child, prefix)
		}
	}
}

func countResolvedScreenNodes(nodes []ScreenNodeDoc) int {
	n := 0
	for i := range nodes {
		n++
		n += countResolvedScreenNodes(nodes[i].Children)
		if nodes[i].Child != nil {
			n += countResolvedScreenNodes([]ScreenNodeDoc{*nodes[i].Child})
		}
		for j := range nodes[i].Tabs {
			if nodes[i].Tabs[j].Child != nil {
				n += countResolvedScreenNodes([]ScreenNodeDoc{*nodes[i].Tabs[j].Child})
			}
		}
	}
	return n
}

func hasReconnectNode(nodes []ScreenNodeDoc) bool {
	for i := range nodes {
		if nodes[i].Type == NodeControllerReconnect || hasReconnectNode(nodes[i].Children) {
			return true
		}
		if nodes[i].Child != nil && hasReconnectNode([]ScreenNodeDoc{*nodes[i].Child}) {
			return true
		}
		for j := range nodes[i].Tabs {
			if nodes[i].Tabs[j].Child != nil && hasReconnectNode([]ScreenNodeDoc{*nodes[i].Tabs[j].Child}) {
				return true
			}
		}
	}
	return false
}

// ErrUnresolvedScreen is returned by BuildScreen when doc still contains unresolved screen fragment references.
var ErrUnresolvedScreen = errors.New("gameui: screen contains unresolved fragment references; call ResolveScreen first")

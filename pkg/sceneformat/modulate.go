package sceneformat

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
	"go.yaml.in/yaml/v3"
)

const opaqueWhite = core.Color(0xffffffff)

// StringSlice returns a pointer to a cloned string slice for optional override fields such as ObjectOverride.VisibilityLayers and LayerOverride.VisibilityLayers.
// Calling StringSlice() with no arguments returns a non-nil pointer to an empty slice, which clears an inherited layer list when applied.
func StringSlice(v ...string) *[]string {
	out := make([]string, len(v))
	copy(out, v)
	return &out
}

// parseHexColor parses a strict "#rrggbb" or "#rrggbbaa" hex color string into a core.Color.
func parseHexColor(s string) (core.Color, error) {
	if len(s) != 7 && len(s) != 9 || s[0] != '#' {
		return 0, fmt.Errorf("color %q must be #rrggbb or #rrggbbaa", s)
	}
	var vals [4]byte
	vals[3] = 0xff
	pairs := (len(s) - 1) / 2
	for i := range pairs {
		hi, ok1 := hexNibble(s[1+i*2])
		lo, ok2 := hexNibble(s[2+i*2])
		if !ok1 || !ok2 {
			return 0, fmt.Errorf("color %q must be #rrggbb or #rrggbbaa", s)
		}
		vals[i] = hi<<4 | lo
	}
	return core.Color(uint32(vals[0])<<24 | uint32(vals[1])<<16 | uint32(vals[2])<<8 | uint32(vals[3])), nil
}

func hexNibble(b byte) (byte, bool) {
	switch {
	case b >= '0' && b <= '9':
		return b - '0', true
	case b >= 'a' && b <= 'f':
		return b - 'a' + 10, true
	case b >= 'A' && b <= 'F':
		return b - 'A' + 10, true
	default:
		return 0, false
	}
}

func parseColorOrWhite(s string) core.Color {
	if s == "" {
		return opaqueWhite
	}
	c, err := parseHexColor(s)
	if err != nil {
		return opaqueWhite
	}
	return c
}

func multiplyColor(a, b core.Color) core.Color {
	if a == opaqueWhite {
		return b
	}
	if b == opaqueWhite {
		return a
	}
	ar, ag, ab, aa := uint32(a>>24&0xff), uint32(a>>16&0xff), uint32(a>>8&0xff), uint32(a&0xff)
	br, bg, bb, ba := uint32(b>>24&0xff), uint32(b>>16&0xff), uint32(b>>8&0xff), uint32(b&0xff)
	return core.Color(((ar*br+127)/255)<<24 | ((ag*bg+127)/255)<<16 | ((ab*bb+127)/255)<<8 | (aa*ba+127)/255)
}

func visibilityMatches(mask, cullMask uint32) bool {
	return cullMask == 0 || mask == 0 || (mask&cullMask) != 0
}

// VisibilityLayerDef assigns a human-readable visibility layer name to a bit index in [0, 31].
type VisibilityLayerDef struct {
	Name string
	Bit  int
}

// VisibilityLayerTable resolves human-readable visibility layer names (such as "p1", "p2", or "minimap")
// to 32-bit visibility bitmasks matched against viewport cull masks.
type VisibilityLayerTable struct {
	bits  map[string]uint
	names []string
}

// NewVisibilityLayerTable builds a validated visibility layer table from defs.
// It refuses empty/whitespace names, duplicate names, bits outside [0, 31], and duplicate bit indices.
func NewVisibilityLayerTable(defs []VisibilityLayerDef) (*VisibilityLayerTable, error) {
	bits := make(map[string]uint, len(defs))
	usedBits := make(map[int]string, len(defs))
	names := make([]string, 0, len(defs))
	for i, d := range defs {
		if strings.TrimSpace(d.Name) == "" || strings.TrimSpace(d.Name) != d.Name {
			return nil, fmt.Errorf("sceneformat: visibility layer %d has invalid name %q", i, d.Name)
		}
		if _, dup := bits[d.Name]; dup {
			return nil, fmt.Errorf("sceneformat: duplicate visibility layer %q", d.Name)
		}
		if d.Bit < 0 || d.Bit > 31 {
			return nil, fmt.Errorf("sceneformat: visibility layer %q bit %d must be in [0, 31]", d.Name, d.Bit)
		}
		if prev, dup := usedBits[d.Bit]; dup {
			return nil, fmt.Errorf("sceneformat: visibility layer %q reuses bit %d (already assigned to %q)", d.Name, d.Bit, prev)
		}
		bits[d.Name] = uint(d.Bit)
		usedBits[d.Bit] = d.Name
		names = append(names, d.Name)
	}
	slices.Sort(names)
	return &VisibilityLayerTable{bits: bits, names: names}, nil
}

// MustVisibilityLayerTable is NewVisibilityLayerTable for tests and setup code; it panics on error.
func MustVisibilityLayerTable(defs []VisibilityLayerDef) *VisibilityLayerTable {
	t, err := NewVisibilityLayerTable(defs)
	if err != nil {
		panic(err)
	}
	return t
}

// Bit returns the bit index in [0, 31] assigned to name and whether name is declared.
func (t *VisibilityLayerTable) Bit(name string) (uint, bool) {
	if t == nil {
		return 0, false
	}
	b, ok := t.bits[name]
	return b, ok
}

// Names returns all declared visibility layer names in ascending order.
func (t *VisibilityLayerTable) Names() []string {
	if t == nil {
		return nil
	}
	return slices.Clone(t.names)
}

func (t *VisibilityLayerTable) expectedList() string {
	if t == nil || len(t.names) == 0 {
		return "a layer declared under visibilityLayers in game.yaml"
	}
	return "one of " + strings.Join(t.names, ", ")
}

// Mask resolves names into a 32-bit visibility bitmask. Empty names returns 0 (visible in all viewports).
func (t *VisibilityLayerTable) Mask(names ...string) (uint32, error) {
	var mask uint32
	for _, n := range names {
		if n == "" {
			continue
		}
		bit, ok := t.Bit(n)
		if !ok {
			return 0, fmt.Errorf("unknown visibility layer %q (expected %s)", n, t.expectedList())
		}
		mask |= uint32(1) << bit
	}
	return mask, nil
}

// VisibilityLayerResolver may optionally be implemented by an AssetResolver to resolve named visibility layers
// (LayerDoc.VisibilityLayers, ObjectDoc.VisibilityLayers) into 32-bit bitmasks when Build builds a BuiltScene.
type VisibilityLayerResolver interface {
	VisibilityLayers() *VisibilityLayerTable
}

const fixVisibilityLayer = "check the visibility layer name spelling or declare it under visibilityLayers in game.yaml"

func unknownVisibilityLayerErr(line, col int, field, where, layerName string, layers *VisibilityLayerTable) *loaderr.Error {
	return &loaderr.Error{
		Line:     line,
		Column:   col,
		Field:    field,
		Problem:  fmt.Sprintf("sceneformat: %s: unknown visibility layer %q", where, layerName),
		Expected: layers.expectedList(),
		Fix:      fixVisibilityLayer,
	}
}

func validateVisibilityLayerSlice(path []string, where string, names []string) error {
	if len(names) > 32 {
		return fieldErr(path, "sceneformat: %s has %d visibilityLayers, at most 32 allowed", where, len(names))
	}
	seen := make(map[string]struct{}, len(names))
	for i, name := range names {
		if strings.TrimSpace(name) == "" || strings.TrimSpace(name) != name {
			return fieldErr(at(path, strconv.Itoa(i)), "sceneformat: %s visibilityLayers[%d] %q must be a non-empty name without surrounding whitespace", where, i, name)
		}
		if _, dup := seen[name]; dup {
			return fieldErr(at(path, strconv.Itoa(i)), "sceneformat: %s has duplicate visibility layer %q", where, name)
		}
		seen[name] = struct{}{}
	}
	return nil
}

// ValidateVisibilityLayers checks every named visibility layer in doc (layers, layerOverrides, objects, and overrides)
// against layers. Unknown or misspelled layer names return a *loaderr.Error naming the field path.
// Prefer ParseWith with ParseOptions.VisibilityLayers when loading files so errors also carry exact 1-based line and column numbers.
func ValidateVisibilityLayers(doc *SceneDoc, layers *VisibilityLayerTable) error {
	if doc == nil || layers == nil {
		return nil
	}
	for _, name := range slices.Sorted(maps.Keys(doc.LayerOverrides)) {
		lo := doc.LayerOverrides[name]
		if lo.VisibilityLayers != nil {
			for i, vn := range *lo.VisibilityLayers {
				if _, ok := layers.Bit(vn); !ok {
					return unknownVisibilityLayerErr(0, 0, loaderr.Path("layerOverrides", name, "visibilityLayers", i), fmt.Sprintf("layerOverrides %q", name), vn, layers)
				}
			}
		}
	}
	for _, id := range slices.Sorted(maps.Keys(doc.Overrides)) {
		ov := doc.Overrides[id]
		if ov.VisibilityLayers != nil {
			for i, vn := range *ov.VisibilityLayers {
				if _, ok := layers.Bit(vn); !ok {
					return unknownVisibilityLayerErr(0, 0, loaderr.Path("overrides", id, "visibilityLayers", i), fmt.Sprintf("overrides %q", id), vn, layers)
				}
			}
		}
	}
	for li := range doc.Layers {
		l := &doc.Layers[li]
		for i, vn := range l.VisibilityLayers {
			if _, ok := layers.Bit(vn); !ok {
				return unknownVisibilityLayerErr(0, 0, loaderr.Path("layers", li, "visibilityLayers", i), fmt.Sprintf("layer %q", l.Name), vn, layers)
			}
		}
		if len(l.Objects) > 0 {
			if err := validateObjectsVisibilityLayersFast(l.Name, l.Objects, li, nil, layers); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateObjectsVisibilityLayersFast(layer string, objs []ObjectDoc, layerIdx int, objPath []int, layers *VisibilityLayerTable) error {
	for oi := range objs {
		o := &objs[oi]
		for i, vn := range o.VisibilityLayers {
			if _, ok := layers.Bit(vn); !ok {
				op := buildObjectLoaderrPath(layerIdx, objPath, oi)
				return unknownVisibilityLayerErr(0, 0, loaderr.Join(op, "visibilityLayers", i), fmt.Sprintf("layer %q object %q", layer, o.ID), vn, layers)
			}
		}
		if len(o.Overrides) > 0 {
			bad := false
			for _, ov := range o.Overrides {
				if ov.VisibilityLayers != nil {
					for _, vn := range *ov.VisibilityLayers {
						if _, ok := layers.Bit(vn); !ok {
							bad = true
							break
						}
					}
					if bad {
						break
					}
				}
			}
			if bad {
				op := buildObjectLoaderrPath(layerIdx, objPath, oi)
				where := fmt.Sprintf("layer %q object %q", layer, o.ID)
				for _, id := range slices.Sorted(maps.Keys(o.Overrides)) {
					ov := o.Overrides[id]
					if ov.VisibilityLayers != nil {
						for i, vn := range *ov.VisibilityLayers {
							if _, ok := layers.Bit(vn); !ok {
								return unknownVisibilityLayerErr(0, 0, loaderr.Join(op, "overrides", id, "visibilityLayers", i), fmt.Sprintf("%s overrides %q", where, id), vn, layers)
							}
						}
					}
				}
			}
		}
		if len(o.Children) > 0 {
			if err := validateObjectsVisibilityLayersFast(layer, o.Children, layerIdx, append(objPath, oi), layers); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateObjectsVisibilityLayers(layer string, objs []ObjectDoc, base string, layers *VisibilityLayerTable) error {
	for oi := range objs {
		o := &objs[oi]
		for i, vn := range o.VisibilityLayers {
			if _, ok := layers.Bit(vn); !ok {
				op := loaderr.Join(base, oi)
				return unknownVisibilityLayerErr(0, 0, loaderr.Join(op, "visibilityLayers", i), fmt.Sprintf("layer %q object %q", layer, o.ID), vn, layers)
			}
		}
		if len(o.Overrides) > 0 {
			bad := false
			for _, ov := range o.Overrides {
				if ov.VisibilityLayers != nil {
					for _, vn := range *ov.VisibilityLayers {
						if _, ok := layers.Bit(vn); !ok {
							bad = true
							break
						}
					}
					if bad {
						break
					}
				}
			}
			if bad {
				op := loaderr.Join(base, oi)
				where := fmt.Sprintf("layer %q object %q", layer, o.ID)
				for _, id := range slices.Sorted(maps.Keys(o.Overrides)) {
					ov := o.Overrides[id]
					if ov.VisibilityLayers != nil {
						for i, vn := range *ov.VisibilityLayers {
							if _, ok := layers.Bit(vn); !ok {
								return unknownVisibilityLayerErr(0, 0, loaderr.Join(op, "overrides", id, "visibilityLayers", i), fmt.Sprintf("%s overrides %q", where, id), vn, layers)
							}
						}
					}
				}
			}
		}
		if len(o.Children) > 0 {
			op := loaderr.Join(base, oi)
			if err := validateObjectsVisibilityLayers(layer, o.Children, loaderr.Join(op, "children"), layers); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkVisibilityLayerNodes(root *yaml.Node, doc *SceneDoc, layers *VisibilityLayerTable) error {
	m := resolveAlias(root)
	if m != nil && m.Kind == yaml.DocumentNode && len(m.Content) > 0 {
		m = resolveAlias(m.Content[0])
	}
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	if loNode := mappingValue(m, "layerOverrides"); loNode != nil {
		lm := resolveAlias(loNode)
		if lm != nil && lm.Kind == yaml.MappingNode {
			for i := 0; i+1 < len(lm.Content); i += 2 {
				name := lm.Content[i].Value
				lo, ok := doc.LayerOverrides[name]
				if !ok || lo.VisibilityLayers == nil {
					continue
				}
				if err := checkVisSeqNode(mappingValue(resolveAlias(lm.Content[i+1]), "visibilityLayers"), *lo.VisibilityLayers, loaderr.Path("layerOverrides", name, "visibilityLayers"), fmt.Sprintf("layerOverrides %q", name), layers); err != nil {
					return err
				}
			}
		}
	}
	if ovsNode := mappingValue(m, "overrides"); ovsNode != nil {
		if err := checkOverridesVisNodes(ovsNode, doc.Overrides, "overrides", "overrides", layers); err != nil {
			return err
		}
	}
	if layersNode := mappingValue(m, "layers"); layersNode != nil {
		ls := resolveAlias(layersNode)
		if ls != nil && ls.Kind == yaml.SequenceNode {
			for li := 0; li < len(ls.Content) && li < len(doc.Layers); li++ {
				l := &doc.Layers[li]
				ln := resolveAlias(ls.Content[li])
				if len(l.VisibilityLayers) > 0 {
					if err := checkVisSeqNode(mappingValue(ln, "visibilityLayers"), l.VisibilityLayers, loaderr.Path("layers", li, "visibilityLayers"), fmt.Sprintf("layer %q", l.Name), layers); err != nil {
						return err
					}
				}
				if objsNode := mappingValue(ln, "objects"); objsNode != nil {
					if err := checkObjectsVisNodes(objsNode, l.Name, l.Objects, loaderr.Path("layers", li, "objects"), layers); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

func checkOverridesVisNodes(ovsNode *yaml.Node, ovs map[string]ObjectOverride, wherePrefix, base string, layers *VisibilityLayerTable) error {
	om := resolveAlias(ovsNode)
	if om == nil || om.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(om.Content); i += 2 {
		id := om.Content[i].Value
		ov, ok := ovs[id]
		if !ok || ov.VisibilityLayers == nil {
			continue
		}
		if err := checkVisSeqNode(mappingValue(resolveAlias(om.Content[i+1]), "visibilityLayers"), *ov.VisibilityLayers, loaderr.Join(base, id, "visibilityLayers"), fmt.Sprintf("%s %q", wherePrefix, id), layers); err != nil {
			return err
		}
	}
	return nil
}

func checkObjectsVisNodes(seq *yaml.Node, layer string, objs []ObjectDoc, base string, layers *VisibilityLayerTable) error {
	s := resolveAlias(seq)
	if s == nil || s.Kind != yaml.SequenceNode {
		return nil
	}
	for oi := 0; oi < len(s.Content) && oi < len(objs); oi++ {
		o := &objs[oi]
		on := resolveAlias(s.Content[oi])
		op := loaderr.Join(base, oi)
		where := fmt.Sprintf("layer %q object %q", layer, o.ID)
		if len(o.VisibilityLayers) > 0 {
			if err := checkVisSeqNode(mappingValue(on, "visibilityLayers"), o.VisibilityLayers, loaderr.Join(op, "visibilityLayers"), where, layers); err != nil {
				return err
			}
		}
		if ovsNode := mappingValue(on, "overrides"); ovsNode != nil {
			if err := checkOverridesVisNodes(ovsNode, o.Overrides, where+" overrides", loaderr.Join(op, "overrides"), layers); err != nil {
				return err
			}
		}
		if kidsNode := mappingValue(on, "children"); kidsNode != nil {
			if err := checkObjectsVisNodes(kidsNode, layer, o.Children, loaderr.Join(op, "children"), layers); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkVisSeqNode(seqNode *yaml.Node, names []string, fieldBase, where string, layers *VisibilityLayerTable) error {
	sn := resolveAlias(seqNode)
	for i, name := range names {
		if _, ok := layers.Bit(name); ok {
			continue
		}
		var line, col int
		if sn != nil && sn.Kind == yaml.SequenceNode && i < len(sn.Content) {
			line, col = sn.Content[i].Line, sn.Content[i].Column
		} else if sn != nil {
			line, col = sn.Line, sn.Column
		}
		return unknownVisibilityLayerErr(line, col, loaderr.Join(fieldBase, i), where, name, layers)
	}
	return nil
}

// Step advances the built layer's OffsetX and OffsetY by AutoscrollX and AutoscrollY over dt.
// When RepeatX (or RepeatY) is enabled with a positive finite RepeatWidth (or RepeatHeight),
// the scrolled offset wraps cleanly into [0, period). Non-positive dt and non-finite speeds or offsets are ignored.
func (l *BuiltLayer) Step(dt time.Duration) {
	if l == nil || dt <= 0 {
		return
	}
	sec := dt.Seconds()
	if l.AutoscrollX != 0 && isFinite(l.AutoscrollX) && isFinite(l.OffsetX) {
		next := float64(l.OffsetX) + float64(l.AutoscrollX)*sec
		if isFinite64(next) {
			if l.RepeatX && isFinite(l.RepeatWidth) && l.RepeatWidth > 0 {
				l.OffsetX = wrapScrollOffset(next, float64(l.RepeatWidth))
			} else if isFinite(float32(next)) {
				l.OffsetX = float32(next)
			}
		}
	}
	if l.AutoscrollY != 0 && isFinite(l.AutoscrollY) && isFinite(l.OffsetY) {
		next := float64(l.OffsetY) + float64(l.AutoscrollY)*sec
		if isFinite64(next) {
			if l.RepeatY && isFinite(l.RepeatHeight) && l.RepeatHeight > 0 {
				l.OffsetY = wrapScrollOffset(next, float64(l.RepeatHeight))
			} else if isFinite(float32(next)) {
				l.OffsetY = float32(next)
			}
		}
	}
}

func wrapScrollOffset(v, period float64) float32 {
	w := math.Mod(v, period)
	if w < 0 {
		w += period
	}
	out := float32(w)
	if out >= float32(period) || out < 0 {
		out = 0
	}
	return out
}

func clamp01f32(v float32) float32 {
	if !isFinite(v) || v <= 0 {
		return 0
	}
	if v >= 1 {
		return 1
	}
	return v
}

func combineSceneLayerModulate(sceneMod, layerTint core.Color, layerOpacity float32) (tintRGB core.Color, alpha float32, tinted bool, hidden bool) {
	if !isFinite(layerOpacity) {
		return 0, 0, false, true
	}
	alpha = clamp01f32(layerOpacity)
	if alpha <= 0 {
		return 0, 0, false, true
	}
	c := opaqueWhite
	if sceneMod != 0 {
		if sceneMod&0xff == 0 {
			return 0, 0, false, true
		}
		c = multiplyColor(c, sceneMod)
	}
	if layerTint != 0 {
		if layerTint&0xff == 0 {
			return 0, 0, false, true
		}
		c = multiplyColor(c, layerTint)
	}
	alpha *= float32(c&0xff) / 255
	if alpha <= 0 {
		return 0, 0, false, true
	}
	rgb := c | 0xff
	return rgb, alpha, rgb != opaqueWhite, false
}

// EffectiveScale returns l.Scale, defaulting to 1 when l is nil or unset on a hand-built layer without Doc.
func (l *BuiltLayer) effectiveScale() float32 {
	if l == nil {
		return 1
	}
	if l.Scale == 0 && (l.Doc == nil || l.Doc.Scale == nil) {
		return 1
	}
	return l.Scale
}

// EffectiveOpacity returns l.Opacity, defaulting to 1 when l is nil or unset on a hand-built layer without Doc.
func (l *BuiltLayer) effectiveOpacity() float32 {
	if l == nil {
		return 1
	}
	if l.Opacity == 0 && (l.Doc == nil || l.Doc.Opacity == nil) {
		return 1
	}
	return l.Opacity
}

// LightPart selects which content of a layer a draw call renders when 2D lighting splits the layer by light mask (BuiltScene.DrawLayerPart, BuiltScene.DrawLayersLit).
type LightPart uint8

const (
	// LightPartAll draws all of the layer's content.
	LightPartAll LightPart = iota
	// LightPartLit draws the layer's tilemaps and the objects whose LightMask is non-zero.
	LightPartLit
	// LightPartUnlit draws only the layer's objects whose LightMask is zero.
	LightPartUnlit
)

type objectLightFilter = LightPart

const (
	lightFilterAll       = LightPartAll
	lightFilterLitOnly   = LightPartLit
	lightFilterUnlitOnly = LightPartUnlit
)

func objectMatchesLightFilter(bo *BuiltObject, f objectLightFilter) bool {
	if bo == nil {
		return false
	}
	switch f {
	case lightFilterLitOnly:
		return bo.LightMask != 0
	case lightFilterUnlitOnly:
		return bo.LightMask == 0
	default:
		return true
	}
}

func (l *BuiltLayer) hasUnlitObjects() bool {
	if l == nil {
		return false
	}
	var walk func(objs []*BuiltObject) bool
	walk = func(objs []*BuiltObject) bool {
		for _, bo := range objs {
			if bo == nil {
				continue
			}
			if bo.LightMask == 0 {
				return true
			}
			if walk(bo.Children) {
				return true
			}
		}
		return false
	}
	return walk(l.Objects)
}

func (l *BuiltLayer) distinctZs() []int {
	if l == nil {
		return nil
	}
	var zs []int
	if l.Tilemap != nil {
		zs = append(zs, 0)
	}
	if l.Map != nil {
		if l.Map.HasAltZ() {
			zs = append(zs, l.Map.DistinctZs()...)
		} else {
			zs = append(zs, 0)
		}
	}
	for _, dr := range l.drawables {
		zs = append(zs, dr.z)
	}
	if len(zs) <= 1 {
		return zs
	}
	slices.Sort(zs)
	return slices.Compact(zs)
}

func drawableObject(dr layerDrawable) *BuiltObject {
	switch {
	case dr.sprite != nil:
		return dr.sprite
	case dr.emitter != nil:
		return dr.emitter
	case dr.effect != nil:
		return dr.effect
	case dr.skel != nil:
		return dr.skel
	case dr.line != nil:
		return dr.line
	case dr.poly != nil:
		return dr.poly
	case dr.tiling != nil:
		return dr.tiling
	case dr.nineSlice != nil:
		return dr.nineSlice
	case dr.graphics != nil:
		return dr.graphics
	case dr.clipChildren != nil:
		return dr.clipChildren
	case dr.canvasGroup != nil:
		return dr.canvasGroup
	case dr.backBuffer != nil:
		return dr.backBuffer
	case dr.customDraw != nil:
		return dr.customDraw
	default:
		return nil
	}
}

func (l *BuiltLayer) hasLitOrUnlitAtZ(targetZ int) (hasLit, hasUnlit bool) {
	if l == nil {
		return false, false
	}
	if l.LightMask != 0 {
		if l.Tilemap != nil && targetZ == 0 {
			hasLit = true
		}
		if l.Map != nil {
			if l.Map.HasAltZ() {
				if slices.Contains(l.Map.DistinctZs(), targetZ) {
					hasLit = true
				}
			} else if targetZ == 0 {
				hasLit = true
			}
		}
	}
	for _, dr := range l.drawables {
		if dr.z != targetZ {
			continue
		}
		bo := drawableObject(dr)
		if bo == nil {
			continue
		}
		if bo.LightMask == 0 {
			hasUnlit = true
		} else {
			hasLit = true
		}
	}
	return hasLit, hasUnlit
}

func (l *BuiltLayer) drawWithModulate(d *core.Drawing, view *tilemap.Camera, sceneMod core.Color, cullMask uint32) {
	l.drawWithModulateFiltered(d, view, sceneMod, cullMask, lightFilterAll)
}

func (l *BuiltLayer) drawWithModulateFiltered(d *core.Drawing, view *tilemap.Camera, sceneMod core.Color, cullMask uint32, lightFilter objectLightFilter) {
	l.drawWithModulateFilteredZ(d, view, sceneMod, cullMask, lightFilter, false, 0)
}

func (l *BuiltLayer) drawWithModulateFilteredZ(d *core.Drawing, view *tilemap.Camera, sceneMod core.Color, cullMask uint32, lightFilter objectLightFilter, hasZ bool, targetZ int) {
	l.drawWithModulateScopeFilteredZ(d, view, nil, sceneMod, cullMask, lightFilter, hasZ, targetZ)
}

func (l *BuiltLayer) drawWithModulateScopeFilteredZ(d *core.Drawing, view *tilemap.Camera, sceneScope *core.Scope, sceneMod core.Color, cullMask uint32, lightFilter objectLightFilter, hasZ bool, targetZ int) {
	if l == nil || d == nil {
		return
	}
	if !hasZ && (l.CacheAsTexture || l.Isolate) {
		if l.drawCachedOrIsolated(d, view, sceneScope, sceneMod, cullMask, lightFilter) {
			return
		}
	}
	tintRGB, alpha, tinted, hidden := combineSceneLayerModulate(sceneMod, l.Tint, l.effectiveOpacity())
	if hidden {
		return
	}
	modActive := tinted || alpha < 1

	if l.needsYSort() {
		l.drawYSorted(d, view, sceneScope, cullMask, lightFilter, tintRGB, alpha, tinted, modActive, lightFilter != lightFilterUnlitOnly, hasZ, targetZ)
		return
	}

	if hasZ {
		drawTilemaps := lightFilter != lightFilterUnlitOnly
		if drawTilemaps {
			if l.Tilemap != nil && targetZ == 0 {
				if !modActive {
					l.Tilemap.Draw(d)
				} else {
					drawBatchWithModulate(l.Tilemap, d, tintRGB, alpha, tinted)
				}
			}
			if l.Map != nil {
				if l.Map.HasAltZ() {
					if slices.Contains(l.Map.DistinctZs(), targetZ) {
						if !modActive {
							l.Map.DrawZ(d, view, targetZ)
						} else {
							drawTilemapZWithModulate(l.Map, d, view, targetZ, tintRGB, alpha, tinted)
						}
					}
				} else if targetZ == 0 {
					if !modActive {
						l.Map.Draw(d, view)
					} else {
						drawTilemapWithModulate(l.Map, d, view, tintRGB, alpha, tinted)
					}
				}
			}
		}
		for _, dr := range l.drawables {
			if dr.z != targetZ {
				continue
			}
			switch {
			case dr.sprite != nil:
				bo := dr.sprite
				if bo.Sprite == nil || bo.Atlas == nil || !bo.WorldVisible || !visibilityMatches(bo.VisibilityLayers, cullMask) || !objectMatchesLightFilter(bo, lightFilter) {
					continue
				}
				b := sprite.Batch{Atlas: bo.Atlas, Sprites: []*sprite.Sprite{bo.Sprite}}
				if !modActive {
					b.Draw(d)
				} else {
					drawBatchWithModulate(&b, d, tintRGB, alpha, tinted)
				}
			case dr.emitter != nil:
				drawEmitterWithModulate(dr.emitter, d, cullMask, lightFilter, tintRGB, alpha, modActive)
			case dr.effect != nil:
				drawEffectWithModulate(dr.effect, dr.effectSlot, d, cullMask, lightFilter, tintRGB, alpha, modActive)
			case dr.skel != nil:
				drawSkeletonWithModulate(dr.skel, d, cullMask, lightFilter, tintRGB, alpha, tinted, modActive)
			case dr.poly != nil:
				if dr.poly.Polygon != nil && dr.poly.WorldVisible && visibilityMatches(dr.poly.VisibilityLayers, cullMask) && objectMatchesLightFilter(dr.poly, lightFilter) {
					drawMesh2DObject(d, dr.poly, &dr.poly.Polygon.Tint, dr.poly.Polygon.Draw, tintRGB, alpha, tinted)
				}
			case dr.line != nil:
				if dr.line.Line != nil && dr.line.WorldVisible && visibilityMatches(dr.line.VisibilityLayers, cullMask) && objectMatchesLightFilter(dr.line, lightFilter) {
					drawMesh2DObject(d, dr.line, &dr.line.Line.Tint, dr.line.Line.Draw, tintRGB, alpha, tinted)
				}
			case dr.tiling != nil:
				drawTilingSpriteWithModulate(dr.tiling, d, cullMask, lightFilter, tintRGB, alpha, tinted, modActive)
			case dr.nineSlice != nil:
				drawNineSliceWithModulate(dr.nineSlice, d, cullMask, lightFilter, tintRGB, alpha, tinted, modActive)
			case dr.graphics != nil:
				drawGraphicsWithModulate(dr.graphics, d, cullMask, lightFilter, tintRGB, alpha, tinted, modActive)
			case dr.clipChildren != nil:
				dr.clipChildren.drawClipChildren(d, sceneScope, cullMask, lightFilter, tintRGB, alpha, tinted)
			case dr.canvasGroup != nil:
				dr.canvasGroup.drawCanvasGroup(d, sceneScope, cullMask, lightFilter, tintRGB, alpha, tinted)
			case dr.customDraw != nil:
				drawCustomObjectHook(dr.customDraw, d, cullMask, lightFilter, tintRGB, alpha, tinted, modActive)
			}
		}
		return
	}

	// Suppress objects culled by cullMask or excluded by lightFilter for this draw call.
	if restore := suppressCulledSprites(l.Objects, cullMask, lightFilter); restore != nil {
		defer restore()
	}

	drawTilemaps := lightFilter != lightFilterUnlitOnly
	if l.Map != nil && l.Map.HasAltZ() {
		if drawTilemaps && l.Tilemap != nil {
			if !modActive {
				l.Tilemap.Draw(d)
			} else {
				drawBatchWithModulate(l.Tilemap, d, tintRGB, alpha, tinted)
			}
		}
		l.drawInterleavedMapAndObjectsScope(d, view, sceneScope, cullMask, lightFilter, tintRGB, alpha, tinted, modActive, drawTilemaps)
		return
	}
	if !modActive {
		if drawTilemaps {
			if l.Tilemap != nil {
				l.Tilemap.Draw(d)
			}
			if l.Map != nil {
				l.Map.Draw(d, view)
			}
		}
		l.drawObjectsWithCullScopeFiltered(d, sceneScope, cullMask, lightFilter, 0, 1, false)
		return
	}

	if drawTilemaps {
		// Modulate tilemap batch if present.
		if l.Tilemap != nil {
			drawBatchWithModulate(l.Tilemap, d, tintRGB, alpha, tinted)
		}
		// Modulate layered/external tilemap if present.
		if l.Map != nil {
			drawTilemapWithModulate(l.Map, d, view, tintRGB, alpha, tinted)
		}
	}
	l.drawObjectsWithCullScopeFiltered(d, sceneScope, cullMask, lightFilter, tintRGB, alpha, tinted)
}

func suppressCulledSprites(objs []*BuiltObject, cullMask uint32, lightFilter objectLightFilter) func() {
	if (cullMask == 0 && lightFilter == lightFilterAll) || len(objs) == 0 {
		return nil
	}
	type savedSprite struct {
		sp    *sprite.Sprite
		alpha float32
		tint  core.Color
	}
	var savedSprites []savedSprite
	var walk func(list []*BuiltObject)
	walk = func(list []*BuiltObject) {
		for _, bo := range list {
			if bo == nil {
				continue
			}
			if bo.Sprite != nil && (!visibilityMatches(bo.VisibilityLayers, cullMask) || !objectMatchesLightFilter(bo, lightFilter)) {
				savedSprites = append(savedSprites, savedSprite{sp: bo.Sprite, alpha: bo.Sprite.Alpha, tint: bo.Sprite.Tint})
				bo.Sprite.Alpha = 0
			}
			walk(bo.Children)
		}
	}
	walk(objs)
	if len(savedSprites) == 0 {
		return nil
	}
	return func() {
		for i := len(savedSprites) - 1; i >= 0; i-- {
			s := savedSprites[i]
			s.sp.Alpha = s.alpha
			s.sp.Tint = s.tint
		}
	}
}

func (l *BuiltLayer) drawUnmodulatedContent(d *core.Drawing, view *tilemap.Camera, sceneScope *core.Scope, cullMask uint32, lightFilter objectLightFilter) {
	if l.needsYSort() {
		l.drawYSorted(d, view, sceneScope, cullMask, lightFilter, 0, 1, false, false, lightFilter != lightFilterUnlitOnly, false, 0)
		return
	}
	if restore := suppressCulledSprites(l.Objects, cullMask, lightFilter); restore != nil {
		defer restore()
	}
	drawTilemaps := lightFilter != lightFilterUnlitOnly
	if l.Map != nil && l.Map.HasAltZ() {
		if drawTilemaps && l.Tilemap != nil {
			l.Tilemap.Draw(d)
		}
		l.drawInterleavedMapAndObjectsScope(d, view, sceneScope, cullMask, lightFilter, 0, 1, false, false, drawTilemaps)
		return
	}
	if drawTilemaps {
		if l.Tilemap != nil {
			l.Tilemap.Draw(d)
		}
		if l.Map != nil {
			l.Map.Draw(d, view)
		}
	}
	l.drawObjectsWithCullScopeFiltered(d, sceneScope, cullMask, lightFilter, 0, 1, false)
}

func (l *BuiltLayer) drawInterleavedMapAndObjectsScope(d *core.Drawing, view *tilemap.Camera, sceneScope *core.Scope, cullMask uint32, lightFilter objectLightFilter, tintRGB core.Color, alpha float32, tinted, modActive, drawTilemaps bool) {
	drawMapAtZ := func(z int) {
		if !drawTilemaps {
			return
		}
		if !modActive {
			l.Map.DrawZ(d, view, z)
			return
		}
		drawTilemapZWithModulate(l.Map, d, view, z, tintRGB, alpha, tinted)
	}
	drawOne := func(dr layerDrawable) {
		switch {
		case dr.sprite != nil:
			if dr.sprite.Sprite == nil || dr.sprite.Atlas == nil || !objectMatchesLightFilter(dr.sprite, lightFilter) {
				return
			}
			b := sprite.Batch{Atlas: dr.sprite.Atlas, Sprites: []*sprite.Sprite{dr.sprite.Sprite}}
			if !modActive {
				b.Draw(d)
			} else {
				drawBatchWithModulate(&b, d, tintRGB, alpha, tinted)
			}
		case dr.emitter != nil:
			drawEmitterWithModulate(dr.emitter, d, cullMask, lightFilter, tintRGB, alpha, modActive)
		case dr.effect != nil:
			drawEffectWithModulate(dr.effect, dr.effectSlot, d, cullMask, lightFilter, tintRGB, alpha, modActive)
		case dr.skel != nil:
			drawSkeletonWithModulate(dr.skel, d, cullMask, lightFilter, tintRGB, alpha, tinted, modActive)
		case dr.poly != nil:
			if dr.poly.Polygon != nil && dr.poly.WorldVisible && visibilityMatches(dr.poly.VisibilityLayers, cullMask) && objectMatchesLightFilter(dr.poly, lightFilter) {
				drawMesh2DObject(d, dr.poly, &dr.poly.Polygon.Tint, dr.poly.Polygon.Draw, tintRGB, alpha, tinted)
			}
		case dr.line != nil:
			if dr.line.Line != nil && dr.line.WorldVisible && visibilityMatches(dr.line.VisibilityLayers, cullMask) && objectMatchesLightFilter(dr.line, lightFilter) {
				drawMesh2DObject(d, dr.line, &dr.line.Line.Tint, dr.line.Line.Draw, tintRGB, alpha, tinted)
			}
		case dr.tiling != nil:
			drawTilingSpriteWithModulate(dr.tiling, d, cullMask, lightFilter, tintRGB, alpha, tinted, modActive)
		case dr.nineSlice != nil:
			drawNineSliceWithModulate(dr.nineSlice, d, cullMask, lightFilter, tintRGB, alpha, tinted, modActive)
		case dr.graphics != nil:
			drawGraphicsWithModulate(dr.graphics, d, cullMask, lightFilter, tintRGB, alpha, tinted, modActive)
		case dr.clipChildren != nil:
			dr.clipChildren.drawClipChildren(d, sceneScope, cullMask, lightFilter, tintRGB, alpha, tinted)
		case dr.canvasGroup != nil:
			dr.canvasGroup.drawCanvasGroup(d, sceneScope, cullMask, lightFilter, tintRGB, alpha, tinted)
		case dr.customDraw != nil:
			drawCustomObjectHook(dr.customDraw, d, cullMask, lightFilter, tintRGB, alpha, tinted, modActive)
		}
	}
	if !drawTilemaps {
		for _, dr := range l.drawables {
			drawOne(dr)
		}
		return
	}
	zs := l.Map.DistinctZs()
	di := 0
	for _, z := range zs {
		for di < len(l.drawables) && l.drawables[di].z < z {
			drawOne(l.drawables[di])
			di++
		}
		drawMapAtZ(z)
	}
	for di < len(l.drawables) {
		drawOne(l.drawables[di])
		di++
	}
}

func drawEmitterWithModulate(bo *BuiltObject, d *core.Drawing, cullMask uint32, lightFilter objectLightFilter, tintRGB core.Color, alpha float32, modActive bool) {
	if bo == nil || bo.Emitter == nil || !bo.WorldVisible || !visibilityMatches(bo.VisibilityLayers, cullMask) || !objectMatchesLightFilter(bo, lightFilter) {
		return
	}
	blend := core.CompositeSourceOver
	if bo.Material != nil {
		blend = bo.Material.BlendOp()
	}
	drawEm := func(dst *core.Drawing) {
		if blend != core.CompositeSourceOver {
			dst.Save()
			dst.SetComposite(blend)
			bo.Emitter.Draw(dst)
			dst.Restore()
			return
		}
		bo.Emitter.Draw(dst)
	}
	if !modActive {
		drawEm(d)
		return
	}
	prev := bo.Emitter.Tint
	combined := modulateParticleTint(prev, tintRGB, alpha)
	if combined&0xff == 0 {
		return
	}
	bo.Emitter.Tint = combined
	drawEm(d)
	bo.Emitter.Tint = prev
}

// drawEffectSlot draws one emitter slot of fx, or the whole effect when slot is negative.
func drawEffectSlot(fx *particles.EffectPlayer, slot int, d *core.Drawing) {
	if slot < 0 {
		fx.Draw(d)
		return
	}
	fx.DrawSlot(slot, d)
}

// drawEffectWithModulate draws an effect object (one slot, or all of it when slot is negative) with its material blend, multiplying the layer and object modulate into the effect's Tint while it draws.
func drawEffectWithModulate(bo *BuiltObject, slot int, d *core.Drawing, cullMask uint32, lightFilter objectLightFilter, tintRGB core.Color, alpha float32, modActive bool) {
	if bo == nil || bo.Effect == nil || !bo.WorldVisible || !visibilityMatches(bo.VisibilityLayers, cullMask) || !objectMatchesLightFilter(bo, lightFilter) {
		return
	}
	blend := core.CompositeSourceOver
	if bo.Material != nil {
		blend = bo.Material.BlendOp()
	}
	drawFx := func(dst *core.Drawing) {
		if blend != core.CompositeSourceOver {
			dst.Save()
			dst.SetComposite(blend)
			drawEffectSlot(bo.Effect, slot, dst)
			dst.Restore()
			return
		}
		drawEffectSlot(bo.Effect, slot, dst)
	}
	if !modActive {
		drawFx(d)
		return
	}
	prev := bo.Effect.Tint
	combined := modulateParticleTint(prev, tintRGB, alpha)
	if combined&0xff == 0 {
		return
	}
	bo.Effect.Tint = combined
	drawFx(d)
	bo.Effect.Tint = prev
}

// modulateParticleTint multiplies a particle tint (0 meaning untinted) by a layer modulate's RGB and alpha.
func modulateParticleTint(tint, tintRGB core.Color, alpha float32) core.Color {
	if tint == 0 {
		tint = opaqueWhite
	}
	aByte := uint32(math.Round(float64(clamp01f32(alpha) * 255)))
	modColor := core.Color(uint32(tintRGB&0xffffff00) | aByte)
	return multiplyColor(tint, modColor)
}

func drawSkeletonWithModulate(bo *BuiltObject, d *core.Drawing, cullMask uint32, lightFilter objectLightFilter, tintRGB core.Color, alpha float32, tinted, modActive bool) {
	if bo == nil || bo.Skeleton == nil || !bo.WorldVisible || !visibilityMatches(bo.VisibilityLayers, cullMask) || !objectMatchesLightFilter(bo, lightFilter) {
		return
	}
	blend := core.CompositeSourceOver
	if bo.Material != nil {
		blend = bo.Material.BlendOp()
	}
	drawSk := func(dst *core.Drawing) {
		if blend != core.CompositeSourceOver || bo.skeletonSheared {
			dst.Save()
			if blend != core.CompositeSourceOver {
				dst.SetComposite(blend)
			}
			if bo.skeletonSheared {
				m := bo.World
				dst.Transform(m.A, m.B, m.C, m.D, m.Tx, m.Ty)
			}
			bo.Skeleton.Draw(dst)
			dst.Restore()
			return
		}
		bo.Skeleton.Draw(dst)
	}
	if !modActive {
		drawSk(d)
		return
	}
	prevAlpha, prevTint := bo.Skeleton.Alpha, bo.Skeleton.Tint
	bo.Skeleton.Alpha *= alpha
	if tinted {
		if bo.Skeleton.Tint == 0 {
			bo.Skeleton.Tint = tintRGB
		} else if bo.Skeleton.Tint&0xff == 0 {
			bo.Skeleton.Alpha = 0
		} else {
			bo.Skeleton.Tint = multiplyColor(bo.Skeleton.Tint, tintRGB)
		}
	}
	drawSk(d)
	bo.Skeleton.Alpha = prevAlpha
	bo.Skeleton.Tint = prevTint
}

func drawCustomObjectHook(bo *BuiltObject, d *core.Drawing, cullMask uint32, lightFilter objectLightFilter, tintRGB core.Color, alpha float32, tinted, modActive bool) {
	if bo == nil || bo.customDraw == nil || !bo.Active() || !bo.WorldVisible || !visibilityMatches(bo.VisibilityLayers, cullMask) || !objectMatchesLightFilter(bo, lightFilter) {
		return
	}
	d.Save()
	if modActive && alpha < 1 {
		d.SetAlpha(alpha)
	}
	bo.customDraw(d)
	d.Restore()
}

func (l *BuiltLayer) drawObjectsWithCull(d *core.Drawing, cullMask uint32, tintRGB core.Color, alpha float32, tinted bool) {
	l.drawObjectsWithCullScopeFiltered(d, nil, cullMask, lightFilterAll, tintRGB, alpha, tinted)
}

func (l *BuiltLayer) drawObjectsWithCullFiltered(d *core.Drawing, cullMask uint32, lightFilter objectLightFilter, tintRGB core.Color, alpha float32, tinted bool) {
	l.drawObjectsWithCullScopeFiltered(d, nil, cullMask, lightFilter, tintRGB, alpha, tinted)
}

func (l *BuiltLayer) drawObjectsWithCullScopeFiltered(d *core.Drawing, sceneScope *core.Scope, cullMask uint32, lightFilter objectLightFilter, tintRGB core.Color, alpha float32, tinted bool) {
	if l.needsYSort() {
		l.drawYSorted(d, nil, sceneScope, cullMask, lightFilter, tintRGB, alpha, tinted, tinted || alpha < 1, false, false, 0)
		return
	}
	if len(l.drawItems) > 0 {
		drawBuiltItems(d, l.drawItems, sceneScope, cullMask, lightFilter, tintRGB, alpha, tinted)
		return
	}
	modActive := tinted || alpha < 1
	drawBatch := func(b *sprite.Batch) {
		if !modActive {
			b.Draw(d)
			return
		}
		drawBatchWithModulate(b, d, tintRGB, alpha, tinted)
	}
	for _, b := range l.Batches {
		drawBatch(b)
	}
	for _, bo := range l.Emitters {
		drawEmitterWithModulate(bo, d, cullMask, lightFilter, tintRGB, alpha, modActive)
	}
	for _, bo := range l.Effects {
		drawEffectWithModulate(bo, -1, d, cullMask, lightFilter, tintRGB, alpha, modActive)
	}
	for _, bo := range l.Skeletons {
		drawSkeletonWithModulate(bo, d, cullMask, lightFilter, tintRGB, alpha, tinted, modActive)
	}
	for _, bo := range l.Polygons {
		if bo != nil && bo.Polygon != nil && bo.WorldVisible && visibilityMatches(bo.VisibilityLayers, cullMask) && objectMatchesLightFilter(bo, lightFilter) {
			drawMesh2DObject(d, bo, &bo.Polygon.Tint, bo.Polygon.Draw, tintRGB, alpha, tinted)
		}
	}
	for _, bo := range l.Lines {
		if bo != nil && bo.Line != nil && bo.WorldVisible && visibilityMatches(bo.VisibilityLayers, cullMask) && objectMatchesLightFilter(bo, lightFilter) {
			drawMesh2DObject(d, bo, &bo.Line.Tint, bo.Line.Draw, tintRGB, alpha, tinted)
		}
	}
	for _, bo := range l.TilingSprites {
		drawTilingSpriteWithModulate(bo, d, cullMask, lightFilter, tintRGB, alpha, tinted, modActive)
	}
	for _, bo := range l.NineSlices {
		drawNineSliceWithModulate(bo, d, cullMask, lightFilter, tintRGB, alpha, tinted, modActive)
	}
	for _, bo := range l.Graphics {
		drawGraphicsWithModulate(bo, d, cullMask, lightFilter, tintRGB, alpha, tinted, modActive)
	}
}

func drawBuiltItems(d *core.Drawing, items []layerDrawItem, sceneScope *core.Scope, cullMask uint32, lightFilter objectLightFilter, tintRGB core.Color, alpha float32, tinted bool) {
	modActive := tinted || alpha < 1
	for _, item := range items {
		switch {
		case item.batch != nil:
			if !modActive {
				item.batch.Draw(d)
			} else {
				drawBatchWithModulate(item.batch, d, tintRGB, alpha, tinted)
			}
		case item.emitter != nil:
			drawEmitterWithModulate(item.emitter, d, cullMask, lightFilter, tintRGB, alpha, modActive)
		case item.effect != nil:
			drawEffectWithModulate(item.effect, item.effectSlot, d, cullMask, lightFilter, tintRGB, alpha, modActive)
		case item.skel != nil:
			drawSkeletonWithModulate(item.skel, d, cullMask, lightFilter, tintRGB, alpha, tinted, modActive)
		case item.poly != nil:
			if item.poly.Polygon != nil && item.poly.WorldVisible && visibilityMatches(item.poly.VisibilityLayers, cullMask) && objectMatchesLightFilter(item.poly, lightFilter) {
				drawMesh2DObject(d, item.poly, &item.poly.Polygon.Tint, item.poly.Polygon.Draw, tintRGB, alpha, tinted)
			}
		case item.line != nil:
			if item.line.Line != nil && item.line.WorldVisible && visibilityMatches(item.line.VisibilityLayers, cullMask) && objectMatchesLightFilter(item.line, lightFilter) {
				drawMesh2DObject(d, item.line, &item.line.Line.Tint, item.line.Line.Draw, tintRGB, alpha, tinted)
			}
		case item.tiling != nil:
			drawTilingSpriteWithModulate(item.tiling, d, cullMask, lightFilter, tintRGB, alpha, tinted, modActive)
		case item.nineSlice != nil:
			drawNineSliceWithModulate(item.nineSlice, d, cullMask, lightFilter, tintRGB, alpha, tinted, modActive)
		case item.graphics != nil:
			drawGraphicsWithModulate(item.graphics, d, cullMask, lightFilter, tintRGB, alpha, tinted, modActive)
		case item.clipChildren != nil:
			item.clipChildren.drawClipChildren(d, sceneScope, cullMask, lightFilter, tintRGB, alpha, tinted)
		case item.canvasGroup != nil:
			item.canvasGroup.drawCanvasGroup(d, sceneScope, cullMask, lightFilter, tintRGB, alpha, tinted)
		case item.customDraw != nil:
			drawCustomObjectHook(item.customDraw, d, cullMask, lightFilter, tintRGB, alpha, tinted, modActive)
		}
	}
}

func drawBatchWithModulate(b *sprite.Batch, d *core.Drawing, tintRGB core.Color, alpha float32, tinted bool) {
	if b == nil {
		return
	}
	type saved struct {
		sp    *sprite.Sprite
		alpha float32
		tint  core.Color
	}
	prev := make([]saved, 0, len(b.Sprites))
	for _, sp := range b.Sprites {
		if sp == nil {
			continue
		}
		prev = append(prev, saved{sp: sp, alpha: sp.Alpha, tint: sp.Tint})
		sp.Alpha *= alpha
		if tinted {
			if sp.Tint == 0 {
				sp.Tint = tintRGB
			} else if sp.Tint&0xff == 0 {
				sp.Alpha = 0
			} else {
				sp.Tint = multiplyColor(sp.Tint, tintRGB)
			}
		}
	}
	b.Draw(d)
	for i := len(prev) - 1; i >= 0; i-- {
		prev[i].sp.Alpha = prev[i].alpha
		prev[i].sp.Tint = prev[i].tint
	}
}

func drawTilemapWithModulate(m *tilemap.Tilemap, d *core.Drawing, view *tilemap.Camera, tintRGB core.Color, alpha float32, tinted bool) {
	drawTilemapModulated(m, tintRGB, alpha, tinted, func() {
		m.Draw(d, view)
	})
}

func drawTilemapZWithModulate(m *tilemap.Tilemap, d *core.Drawing, view *tilemap.Camera, z int, tintRGB core.Color, alpha float32, tinted bool) {
	drawTilemapModulated(m, tintRGB, alpha, tinted, func() {
		m.DrawZ(d, view, z)
	})
}

func drawTilemapModulated(m *tilemap.Tilemap, tintRGB core.Color, alpha float32, tinted bool, drawFn func()) {
	type savedTL struct {
		opacity float32
		tint    core.Color
		tinted  bool
	}
	tlSaved := make([]savedTL, len(m.Layers))
	for i := range m.Layers {
		tl := &m.Layers[i]
		tlSaved[i] = savedTL{opacity: tl.Opacity, tint: tl.TintColor, tinted: tl.Tinted}
		tl.Opacity *= alpha
		if tinted {
			if !tl.Tinted && tl.TintColor == 0 {
				tl.TintColor = tintRGB
			} else {
				tl.TintColor = multiplyColor(tl.TintColor, tintRGB)
			}
			tl.Tinted = true
		}
	}
	ilSaved := make([]savedTL, len(m.ImageLayers))
	for i := range m.ImageLayers {
		il := &m.ImageLayers[i]
		ilSaved[i] = savedTL{opacity: il.Opacity, tint: il.TintColor, tinted: il.Tinted}
		il.Opacity *= alpha
		if tinted {
			if !il.Tinted && il.TintColor == 0 {
				il.TintColor = tintRGB
			} else {
				il.TintColor = multiplyColor(il.TintColor, tintRGB)
			}
			il.Tinted = true
		}
	}
	olSaved := make([]savedTL, len(m.Objects))
	for i := range m.Objects {
		ol := &m.Objects[i]
		olSaved[i] = savedTL{opacity: ol.Opacity, tint: ol.TintColor, tinted: ol.Tinted}
		ol.Opacity *= alpha
		if tinted {
			if !ol.Tinted && ol.TintColor == 0 {
				ol.TintColor = tintRGB
			} else {
				ol.TintColor = multiplyColor(ol.TintColor, tintRGB)
			}
			ol.Tinted = true
		}
	}
	drawFn()
	for i := range m.Layers {
		m.Layers[i].Opacity = tlSaved[i].opacity
		m.Layers[i].TintColor = tlSaved[i].tint
		m.Layers[i].Tinted = tlSaved[i].tinted
	}
	for i := range m.ImageLayers {
		m.ImageLayers[i].Opacity = ilSaved[i].opacity
		m.ImageLayers[i].TintColor = ilSaved[i].tint
		m.ImageLayers[i].Tinted = ilSaved[i].tinted
	}
	for i := range m.Objects {
		m.Objects[i].Opacity = olSaved[i].opacity
		m.Objects[i].TintColor = olSaved[i].tint
		m.Objects[i].Tinted = olSaved[i].tinted
	}
}

// HitTest returns the topmost visible BuiltObject hit by canvas/virtual-viewport point (x, y), or nil if none hits.
// Hidden layers, layers/objects excluded by BuiltScene.CullMask, EventNone subtrees, EventPassive objects, and objects with WorldVisible == false (along with their entire subtrees) are skipped.
func (s *BuiltScene) HitTest(x, y float32) *BuiltObject {
	hits := s.hitTestDetailed(x, y)
	if len(hits) == 0 {
		return nil
	}
	return hits[0].obj
}

// HitTestAll returns all visible BuiltObjects hit by canvas/virtual-viewport point (x, y), ordered topmost to bottommost.
// Hidden layers, layers/objects excluded by BuiltScene.CullMask, EventNone subtrees, EventPassive objects, and objects with WorldVisible == false (along with their entire subtrees) are skipped.
func (s *BuiltScene) HitTestAll(x, y float32) []*BuiltObject {
	detailed := s.hitTestDetailed(x, y)
	if len(detailed) == 0 {
		return nil
	}
	out := make([]*BuiltObject, len(detailed))
	for i, h := range detailed {
		out[i] = h.obj
	}
	return out
}

type builtHit struct {
	obj   *BuiltObject
	layer *BuiltLayer
	lx    float32
	ly    float32
}

func (s *BuiltScene) hitTestDetailed(x, y float32) []builtHit {
	if s == nil || !isFinite(x) || !isFinite(y) {
		return nil
	}
	var vw, vh float32
	if s.Doc != nil {
		vw, vh = s.Doc.VirtualWidth, s.Doc.VirtualHeight
	}
	var out []builtHit
	for li := len(s.Layers) - 1; li >= 0; li-- {
		layer := s.Layers[li]
		if layer == nil || !layer.Visible || !visibilityMatches(layer.VisibilityLayers, s.CullMask) {
			continue
		}
		scale := layer.effectiveScale()
		if !isFinite(scale) || scale == 0 || !isFinite(layer.Rotation) {
			continue
		}
		lx, ly := s.viewToLayerContent(layer, vw, vh, scale, x, y)
		if !isFinite(lx) || !isFinite(ly) {
			continue
		}

		minCol, maxCol, minRow, maxRow, rx, ry := s.layerHitRepeatRanges(layer, vw, vh, scale, lx, ly)
		var seenInLayer map[*BuiltObject]bool
		if rx || ry {
			seenInLayer = make(map[*BuiltObject]bool)
		}

		testAt := func(tileLX, tileLY float32) {
			type indexed struct {
				bo  *BuiltObject
				idx int
				key ysortKey
			}
			useYSort := layer.needsYSort()
			var orderByObj map[*BuiltObject]int
			if useYSort {
				orderByObj = layer.indexTreeOrder()
			}
			var layerHits []indexed
			var visitedBuf [32]*BuiltObject
			visitedLen := 0
			var visitedMap map[*BuiltObject]bool
			markVisited := func(bo *BuiltObject) bool {
				if visitedMap != nil {
					if visitedMap[bo] {
						return false
					}
					visitedMap[bo] = true
					return true
				}
				for i := 0; i < visitedLen; i++ {
					if visitedBuf[i] == bo {
						return false
					}
				}
				if visitedLen < len(visitedBuf) {
					visitedBuf[visitedLen] = bo
					visitedLen++
					return true
				}
				visitedMap = make(map[*BuiltObject]bool, len(visitedBuf)*2)
				for i := 0; i < visitedLen; i++ {
					visitedMap[visitedBuf[i]] = true
				}
				visitedMap[bo] = true
				return true
			}
			orderIdx := 0
			var walk func(objs []*BuiltObject)
			walk = func(objs []*BuiltObject) {
				for _, bo := range objs {
					if bo == nil || bo.isDead() || !bo.WorldVisible || !markVisited(bo) {
						continue
					}
					if bo.EventMode == scene.EventNone {
						continue
					}
					idx := orderIdx
					orderIdx++
					clipMode := bo.effectiveClipChildren()
					if clipMode == ClipChildrenOnly || clipMode == ClipChildrenAndDraw {
						parentHit := visibilityMatches(bo.VisibilityLayers, s.CullMask) &&
							builtObjectContainsWithScene(s, bo, tileLX, tileLY)
						if clipMode == ClipChildrenAndDraw && bo.EventMode != scene.EventPassive && (seenInLayer == nil || !seenInLayer[bo]) && parentHit {
							var k ysortKey
							if useYSort {
								k = layer.objectYSortKey(bo, idx, orderByObj)
							}
							layerHits = append(layerHits, indexed{bo: bo, idx: idx, key: k})
						}
						if parentHit {
							walk(bo.Children)
						}
						continue
					}
					if bo.EventMode != scene.EventPassive && (seenInLayer == nil || !seenInLayer[bo]) &&
						visibilityMatches(bo.VisibilityLayers, s.CullMask) &&
						builtObjectContainsWithScene(s, bo, tileLX, tileLY) {
						var k ysortKey
						if useYSort {
							k = layer.objectYSortKey(bo, idx, orderByObj)
						}
						layerHits = append(layerHits, indexed{bo: bo, idx: idx, key: k})
					}
					walk(bo.Children)
				}
			}
			walk(layer.Objects)
			if len(layerHits) > 1 {
				// Sort topmost first: exact reverse of the layer's draw order.
				if useYSort {
					slices.SortFunc(layerHits, func(a, b indexed) int {
						return -compareYSortKey(a.key, b.key)
					})
				} else {
					slices.SortFunc(layerHits, func(a, b indexed) int {
						az, bz := a.bo.WorldZ, b.bo.WorldZ
						if az != bz {
							if az > bz {
								return -1
							}
							return 1
						}
						if a.idx > b.idx {
							return -1
						}
						return 1
					})
				}
			}
			for _, it := range layerHits {
				if seenInLayer != nil {
					if seenInLayer[it.bo] {
						continue
					}
					seenInLayer[it.bo] = true
				}
				out = append(out, builtHit{
					obj:   it.bo,
					layer: layer,
					lx:    tileLX,
					ly:    tileLY,
				})
			}
		}

		if !rx && !ry {
			testAt(lx, ly)
			continue
		}
		for row := maxRow; row >= minRow; row-- {
			var ty float32
			if ry {
				ty = float32(row) * layer.RepeatHeight
			}
			for col := maxCol; col >= minCol; col-- {
				var tx float32
				if rx {
					tx = float32(col) * layer.RepeatWidth
				}
				testAt(lx-tx, ly-ty)
			}
		}
	}
	return out
}

func (s *BuiltScene) layerHitRepeatRanges(layer *BuiltLayer, vw, vh, scale, lx, ly float32) (minCol, maxCol, minRow, maxRow int, rx, ry bool) {
	// Match BuiltScene.Draw: non-camera layers never repeat.
	if layer == nil || !layer.usesCamera(s.Camera) {
		return 0, 0, 0, 0, false, false
	}
	wantX := layer.RepeatX && isFinite(layer.RepeatWidth) && layer.RepeatWidth > 0
	wantY := layer.RepeatY && isFinite(layer.RepeatHeight) && layer.RepeatHeight > 0
	if !wantX && !wantY {
		return 0, 0, 0, 0, false, false
	}
	lc := s.layerCameraParams(layer, vw, vh)
	contentX, contentY := lc.pcamX, lc.pcamY
	contentZoom := lc.zoom
	contentRot := lc.rot
	if layer.Rotation != 0 || scale != 1 {
		cx, cy := float64(lc.pcamX), float64(lc.pcamY)
		if layer.Rotation != 0 {
			sn, cs := math.Sincos(float64(-layer.Rotation))
			cx, cy = cx*cs-cy*sn, cx*sn+cy*cs
		}
		contentX = float32(cx / float64(scale))
		contentY = float32(cy / float64(scale))
		contentZoom = lc.zoom * float32(math.Abs(float64(scale)))
		contentRot = lc.rot - layer.Rotation
	}
	minCol, maxCol, minRow, maxRow, rx, ry = layer.RepeatTileRanges(contentX, contentY, vw, vh, contentZoom, contentRot)
	if wantX {
		cf := math.Floor(float64(lx) / float64(layer.RepeatWidth))
		if isFinite64(cf) && cf >= -maxRepeatIndex && cf <= maxRepeatIndex {
			c := int(cf)
			lo := max(-maxRepeatIndex, c-1)
			hi := min(maxRepeatIndex, c+1)
			if !rx {
				minCol, maxCol, rx = lo, hi, true
			} else if c < minCol || c > maxCol {
				minCol, maxCol = lo, hi
			} else {
				if lo < minCol {
					minCol = lo
				}
				if hi > maxCol {
					maxCol = hi
				}
			}
		}
	}
	if wantY {
		rf := math.Floor(float64(ly) / float64(layer.RepeatHeight))
		if isFinite64(rf) && rf >= -maxRepeatIndex && rf <= maxRepeatIndex {
			r := int(rf)
			lo := max(-maxRepeatIndex, r-1)
			hi := min(maxRepeatIndex, r+1)
			if !ry {
				minRow, maxRow, ry = lo, hi, true
			} else if r < minRow || r > maxRow {
				minRow, maxRow = lo, hi
			} else {
				if lo < minRow {
					minRow = lo
				}
				if hi > maxRow {
					maxRow = hi
				}
			}
		}
	}
	return minCol, maxCol, minRow, maxRow, rx, ry
}

func (s *BuiltScene) viewToLayerContent(layer *BuiltLayer, vw, vh, scale, x, y float32) (float32, float32) {
	wx, wy := x, y
	if layer.usesCamera(s.Camera) {
		lc := s.layerCameraParams(layer, vw, vh)
		zoom := lc.zoom
		if zoom <= 0 {
			zoom = 1
		}
		cx, cy := vw/2, vh/2
		rx := float64(x-cx) / float64(zoom)
		ry := float64(y-cy) / float64(zoom)
		if lc.rot != 0 {
			sn, cs := math.Sincos(float64(lc.rot))
			rx, ry = rx*cs-ry*sn, rx*sn+ry*cs
		}
		wx = float32(rx) + lc.pcamX
		wy = float32(ry) + lc.pcamY
	} else {
		wx -= layer.OffsetX
		wy -= layer.OffsetY
	}
	if layer.Rotation != 0 || scale != 1 {
		rx, ry := float64(wx), float64(wy)
		if layer.Rotation != 0 {
			sn, cs := math.Sincos(float64(-layer.Rotation))
			rx, ry = rx*cs-ry*sn, rx*sn+ry*cs
		}
		wx = float32(rx / float64(scale))
		wy = float32(ry / float64(scale))
	}
	return wx, wy
}

func builtObjectContains(bo *BuiltObject, lx, ly float32) bool {
	return builtObjectContainsWithScene(nil, bo, lx, ly)
}

func builtObjectContainsWithScene(s *BuiltScene, bo *BuiltObject, lx, ly float32) bool {
	if bo == nil || bo.isDead() || !bo.WorldVisible || !isFinite(lx) || !isFinite(ly) {
		return false
	}
	if bo.Skeleton != nil {
		if bo.skeletonSheared {
			if inv, ok := bo.World.Invert(); ok {
				lp := inv.TransformPoint(math2d.Vec2{X: lx, Y: ly})
				if isFinite(lp.X) && isFinite(lp.Y) {
					if _, hit := bo.Skeleton.HitTest(lp.X, lp.Y); hit {
						return true
					}
				}
			}
		} else if _, hit := bo.Skeleton.HitTest(lx, ly); hit {
			return true
		}
	}
	if bo.Sprite != nil && builtSpriteContains(s, bo, lx, ly) {
		return true
	}
	if bo.Graphics != nil && builtGraphicsContains(bo, lx, ly) {
		return true
	}
	inv, ok := bo.World.Invert()
	if !ok {
		return false
	}
	p := inv.TransformPoint(math2d.Vec2{X: lx, Y: ly})
	if !isFinite(p.X) || !isFinite(p.Y) {
		return false
	}
	if bo.Polygon != nil && polygonContainsPoint(bo.Polygon, p) {
		return true
	}
	if bo.Line != nil && lineContainsPoint(bo.Line, p) {
		return true
	}
	var ox, oy float32
	if bo.Doc != nil {
		ox, oy = bo.Doc.OriginX, bo.Doc.OriginY
	}
	u := p.X + ox
	v := p.Y + oy
	if bo.TilingSprite != nil && bo.TilingSprite.Width > 0 && bo.TilingSprite.Height > 0 {
		if u >= 0 && u <= bo.TilingSprite.Width && v >= 0 && v <= bo.TilingSprite.Height {
			return true
		}
	}
	if bo.NineSlice != nil && bo.NineSliceWidth > 0 && bo.NineSliceHeight > 0 {
		if u >= 0 && u <= bo.NineSliceWidth && v >= 0 && v <= bo.NineSliceHeight {
			return true
		}
	}
	return false
}

func builtSpriteToLocal(bo *BuiltObject, lx, ly float32) (math2d.Vec2, float32, float32, bool) {
	sp := bo.Sprite
	if sp == nil {
		return math2d.Vec2{}, 0, 0, false
	}
	f := sp.Frame
	if !isFinite(f.W) || !isFinite(f.H) || !(f.W > 0) || !(f.H > 0) {
		return math2d.Vec2{}, 0, 0, false
	}
	fw, fh := f.Width, f.Height
	if fw <= 0 {
		fw = f.W
	}
	if fh <= 0 {
		fh = f.H
	}
	if !isFinite(fw) || !isFinite(fh) || !(fw > 0) || !(fh > 0) {
		return math2d.Vec2{}, 0, 0, false
	}

	ox, oy := sp.OriginX, sp.OriginY
	if f.FlipX {
		ox = fw - ox
	}
	if f.FlipY {
		oy = fh - oy
	}
	var fx, tx float32 = 1, 0
	if sp.FlipX != f.FlipX {
		fx, tx = -1, fw
	}
	var fy, ty float32 = 1, 0
	if sp.FlipY != f.FlipY {
		fy, ty = -1, fh
	}
	localMat := math2d.Affine{A: fx, D: fy, Tx: tx - ox, Ty: ty - oy}

	var spriteWorld math2d.Affine
	if bo.World.A != 0 || bo.World.B != 0 || bo.World.C != 0 || bo.World.D != 0 {
		spriteWorld = bo.World.Mul(localMat)
	} else {
		spriteWorld = sp.Transform()
	}
	a, b := float64(spriteWorld.A), float64(spriteWorld.B)
	c, dd := float64(spriteWorld.C), float64(spriteWorld.D)
	det := a*dd - b*c
	norm := math.Hypot(a, b) * math.Hypot(c, dd)
	if det == 0 || math.IsNaN(det) || math.IsInf(det, 0) || math.Abs(det) <= 1e-6*norm {
		return math2d.Vec2{}, 0, 0, false
	}
	inv, ok := spriteWorld.Invert()
	if !ok {
		return math2d.Vec2{}, 0, 0, false
	}
	lp := inv.TransformPoint(math2d.Vec2{X: lx, Y: ly})
	if !isFinite(lp.X) || !isFinite(lp.Y) {
		return math2d.Vec2{}, 0, 0, false
	}
	return lp, fw, fh, true
}

func builtSpriteContains(s *BuiltScene, bo *BuiltObject, lx, ly float32) bool {
	if bo.Sprite == nil || bo.Sprite.Alpha <= 0 || !isFinite(bo.Sprite.Alpha) || bo.Sprite.ScaleX == 0 || bo.Sprite.ScaleY == 0 {
		return false
	}
	lp, fw, fh, ok := builtSpriteToLocal(bo, lx, ly)
	if !ok {
		return false
	}
	f := bo.Sprite.Frame
	inBounds := lp.X >= 0 && lp.X <= fw && lp.Y >= 0 && lp.Y <= fh

	effThresh := bo.AlphaHitThreshold
	if effThresh == 0 && s != nil {
		effThresh = s.AlphaHitThreshold
	}

	switch bo.HitMode {
	case HitBounds:
		return inBounds
	case HitAlpha:
		if !inBounds {
			return false
		}
		return scene.FrameAlphaAt(bo.Atlas, f, core.Point{X: core.Points(lp.X), Y: core.Points(lp.Y)}, effThresh)
	case HitShapes:
		if len(f.Shapes) > 0 {
			return pointInAnyPolygon(lp, f.Shapes)
		}
		return inBounds
	default: // HitAuto
		if effThresh > 0 && bo.Atlas != nil && (bo.Atlas.Image.Pixels != nil || len(bo.Atlas.Image.Data) > 0) {
			if !inBounds {
				return false
			}
			return scene.FrameAlphaAt(bo.Atlas, f, core.Point{X: core.Points(lp.X), Y: core.Points(lp.Y)}, effThresh)
		}
		if len(f.Shapes) > 0 {
			return pointInAnyPolygon(lp, f.Shapes)
		}
		return inBounds
	}
}

func pointInAnyPolygon(p math2d.Vec2, shapes [][]math2d.Vec2) bool {
	for _, poly := range shapes {
		if pointInPolygonRing(p, poly) {
			return true
		}
	}
	return false
}

func polygonRingValidAndNonZeroArea(pts []math2d.Vec2) bool {
	n := len(pts)
	if n < 3 {
		return false
	}
	var area2 float64
	for i := 0; i < n; i++ {
		if !isFinite(pts[i].X) || !isFinite(pts[i].Y) {
			return false
		}
		next := pts[(i+1)%n]
		area2 += float64(pts[i].X)*float64(next.Y) - float64(next.X)*float64(pts[i].Y)
	}
	return isFinite64(area2) && math.Abs(area2) > 1e-6
}

func pointInPolygonRing(p math2d.Vec2, pts []math2d.Vec2) bool {
	if !polygonRingValidAndNonZeroArea(pts) {
		return false
	}
	n := len(pts)
	px, py := float64(p.X), float64(p.Y)
	inside := false
	j := n - 1
	for i := 0; i < n; i++ {
		xi, yi := float64(pts[i].X), float64(pts[i].Y)
		xj, yj := float64(pts[j].X), float64(pts[j].Y)
		if hitPointOnSegment(px, py, xi, yi, xj, yj) {
			return true
		}
		if (yi > py) != (yj > py) {
			xIntersect := (xj-xi)*(py-yi)/(yj-yi) + xi
			if px < xIntersect {
				inside = !inside
			}
		}
		j = i
	}
	return inside
}

func hitPointOnSegment(px, py, ax, ay, bx, by float64) bool {
	const eps = 1e-5
	dx, dy := bx-ax, by-ay
	cross := (px-ax)*dy - (py-ay)*dx
	if math.Abs(cross) > eps*math.Hypot(dx, dy)+eps {
		return false
	}
	minX, maxX := min(ax, bx)-eps, max(ax, bx)+eps
	minY, maxY := min(ay, by)-eps, max(ay, by)+eps
	return px >= minX && px <= maxX && py >= minY && py <= maxY
}

func polygonContainsPoint(poly *sprite.Polygon, p math2d.Vec2) bool {
	if poly == nil {
		return false
	}
	return poly.Contains(p)
}

// lineContainsPoint hit-tests p against line's cached core triangle mesh,
// giving exact geometric parity with sprite.Line.Draw across sharp miters, bevels,
// round joints, 180-degree foldbacks, end caps, closed loops, width curves, and dash gaps
// while excluding alpha-0 Antialiased outer feather strips with zero steady-state allocations.
func lineContainsPoint(line *sprite.Line, p math2d.Vec2) bool {
	if line == nil {
		return false
	}
	return line.Contains(p)
}

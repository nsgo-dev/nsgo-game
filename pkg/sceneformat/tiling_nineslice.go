package sceneformat

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

// Schema versions of the built-in 2D tiling sprite and nine-slice components.
const (
	// TilingSpriteComponentVersion is the schema version of the built-in "tiling_sprite" component.
	TilingSpriteComponentVersion = 1
	// NineSliceComponentVersion is the schema version of the built-in "nineslice" component.
	NineSliceComponentVersion = 1
)

// Built-in 2D tiling sprite and nine-slice component type names in scene YAML files.
const (
	// TilingSpriteComponentName is the built-in bounded repeating sprite component rendered by sprite.TilingSprite.
	TilingSpriteComponentName = "tiling_sprite"
	// NineSliceComponentName is the built-in nine-slice panel component rendered by sprite.NineSlice.
	NineSliceComponentName = "nineslice"
)

var nineSliceStretchModes = []string{"stretch", "tile", "tile_fit"}

// SpriteComponentNames returns the names of the built-in 2D tiling sprite and nine-slice components in canonical order.
func SpriteComponentNames() []string {
	return []string{TilingSpriteComponentName, NineSliceComponentName}
}

// IsTilingSpriteComponent reports whether name is the built-in "tiling_sprite" component type.
func IsTilingSpriteComponent(name string) bool { return name == TilingSpriteComponentName }

// IsNineSliceComponent reports whether name is the built-in "nineslice" component type.
func IsNineSliceComponent(name string) bool { return name == NineSliceComponentName }

// TilingSpriteComponent returns the ComponentType schema for the built-in "tiling_sprite" component.
func TilingSpriteComponent() ComponentType {
	return ComponentType{
		Name: TilingSpriteComponentName,
		Doc:  "Bounded repeating 2D sprite tiling a standalone image or packed atlas frame with scroll offset, scale, and rotation rendered by sprite.TilingSprite.",
		Fields: []Field{
			{Name: "version", Kind: FieldInt, Default: TilingSpriteComponentVersion, Min: Float64(TilingSpriteComponentVersion), Max: Float64(TilingSpriteComponentVersion), Step: 1, Doc: "Component schema version (1)."},
			{Name: "image", Kind: FieldResource, ResourceKind: "image", Default: "", Doc: "Project-relative path to a standalone image to tile (mutually exclusive with atlas and frame)."},
			{Name: "atlas", Kind: FieldString, Default: "", Doc: "Name of the sprite.Atlas supplying frame to tile (requires frame; mutually exclusive with image)."},
			{Name: "frame", Kind: FieldString, Default: "", Doc: "Name of the frame in atlas to tile (requires atlas)."},
			{Name: "width", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1, Doc: "Width of the bounded tiled region in local points (>= 0)."},
			{Name: "height", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1, Doc: "Height of the bounded tiled region in local points (>= 0)."},
			{Name: "tileOffsetX", Kind: FieldFloat, Default: 0.0, Step: 1, Doc: "Horizontal tile scroll offset in local points."},
			{Name: "tileOffsetY", Kind: FieldFloat, Default: 0.0, Step: 1, Doc: "Vertical tile scroll offset in local points."},
			{Name: "tileScaleX", Kind: FieldFloat, Default: 1.0, ExclusiveMin: Float64(0), Step: 0.1, Doc: "Horizontal tile scale multiplier (> 0)."},
			{Name: "tileScaleY", Kind: FieldFloat, Default: 1.0, ExclusiveMin: Float64(0), Step: 0.1, Doc: "Vertical tile scale multiplier (> 0)."},
			{Name: "tileRotation", Kind: FieldFloat, Default: 0.0, Step: 0.05, Doc: "Clockwise rotation of the tiled pattern inside the bounded box, in radians."},
			{Name: "alpha", Kind: FieldFloat, Default: 1.0, Min: Float64(0), Max: Float64(1), Step: 0.05, Doc: "Component opacity in [0, 1], multiplied with the object's composed world alpha."},
			{Name: "tint", Kind: FieldColor, Default: "", Doc: "Optional CSS color multiplying the tiled pixels."},
			{Name: "blend", Kind: FieldString, Default: "sourceOver", Enum: resource.BlendModes(), Doc: `Canvas composite blend mode (default "sourceOver").`},
		},
	}
}

// NineSliceComponent returns the ComponentType schema for the built-in "nineslice" component.
func NineSliceComponent() ComponentType {
	return ComponentType{
		Name: NineSliceComponentName,
		Doc:  "2D nine-slice panel with independent horizontal/vertical stretch, tile, or tile_fit modes rendered by sprite.NineSlice.",
		Fields: []Field{
			{Name: "version", Kind: FieldInt, Default: NineSliceComponentVersion, Min: Float64(NineSliceComponentVersion), Max: Float64(NineSliceComponentVersion), Step: 1, Doc: "Component schema version (1)."},
			{Name: "image", Kind: FieldResource, ResourceKind: "image", Default: "", Doc: "Project-relative path to a standalone image to slice (mutually exclusive with atlas and frame)."},
			{Name: "atlas", Kind: FieldString, Default: "", Doc: "Name of the sprite.Atlas supplying frame to slice (requires frame; mutually exclusive with image)."},
			{Name: "frame", Kind: FieldString, Default: "", Doc: "Name of the frame in atlas to slice (requires atlas)."},
			{Name: "slice", Kind: FieldString, Default: "", Doc: "Optional named nine-slice entry in Atlas.Slices supplying insets (requires atlas; mutually exclusive with inline left/top/right/bottom)."},
			{Name: "width", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1, Doc: "Destination width of the nine-slice panel in local points (>= 0)."},
			{Name: "height", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1, Doc: "Destination height of the nine-slice panel in local points (>= 0)."},
			{Name: "left", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1, Doc: "Left unscaled margin inset in frame points (>= 0; mutually exclusive with slice)."},
			{Name: "top", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1, Doc: "Top unscaled margin inset in frame points (>= 0; mutually exclusive with slice)."},
			{Name: "right", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1, Doc: "Right unscaled margin inset in frame points (>= 0; mutually exclusive with slice)."},
			{Name: "bottom", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1, Doc: "Bottom unscaled margin inset in frame points (>= 0; mutually exclusive with slice)."},
			{Name: "horizontalStretch", Kind: FieldString, Default: "stretch", Enum: nineSliceStretchModes, Doc: `Horizontal edge and center fill mode: "stretch", "tile", or "tile_fit".`},
			{Name: "verticalStretch", Kind: FieldString, Default: "stretch", Enum: nineSliceStretchModes, Doc: `Vertical edge and center fill mode: "stretch", "tile", or "tile_fit".`},
			{Name: "tileCenter", Kind: FieldBool, Default: false, Doc: "Repeats the center cell at its natural size when horizontalStretch or verticalStretch is stretch."},
			{Name: "hideCenter", Kind: FieldBool, Default: false, Doc: "Omits the center cell when true, drawing only the border corners and edges."},
			{Name: "alpha", Kind: FieldFloat, Default: 1.0, Min: Float64(0), Max: Float64(1), Step: 0.05, Doc: "Component opacity in [0, 1], multiplied with the object's composed world alpha."},
			{Name: "tint", Kind: FieldColor, Default: "", Doc: "Optional CSS color multiplying the nine-slice pixels."},
			{Name: "blend", Kind: FieldString, Default: "sourceOver", Enum: resource.BlendModes(), Doc: `Canvas composite blend mode (default "sourceOver").`},
		},
	}
}

// RegisterTilingSpriteComponent registers the built-in "tiling_sprite" component type on reg.
func RegisterTilingSpriteComponent(reg *ComponentRegistry) error {
	return reg.Register(TilingSpriteComponent())
}

// RegisterNineSliceComponent registers the built-in "nineslice" component type on reg.
func RegisterNineSliceComponent(reg *ComponentRegistry) error {
	return reg.Register(NineSliceComponent())
}

// RegisterSpriteComponents registers both "tiling_sprite" and "nineslice" component types on reg.
func RegisterSpriteComponents(reg *ComponentRegistry) error {
	if err := reg.Register(TilingSpriteComponent()); err != nil {
		return err
	}
	return reg.Register(NineSliceComponent())
}

// SpriteComponentRegistry returns a new ComponentRegistry pre-populated with "tiling_sprite" and "nineslice".
func SpriteComponentRegistry() *ComponentRegistry {
	reg := NewComponentRegistry()
	if err := RegisterSpriteComponents(reg); err != nil {
		panic(err)
	}
	return reg
}

var (
	builtinSpriteCompOnce sync.Once
	builtinSpriteCompReg  *ComponentRegistry
)

func getBuiltinSpriteCompReg() *ComponentRegistry {
	builtinSpriteCompOnce.Do(func() {
		builtinSpriteCompReg = SpriteComponentRegistry()
	})
	return builtinSpriteCompReg
}

func resolveSpriteComponent(objID, compName string, raw any) (map[string]any, map[string]any, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, nil, &ComponentError{
			Object:    objID,
			Component: compName,
			Msg:       fmt.Sprintf("must be a mapping of fields, got %s", describeValue(raw)),
		}
	}
	res, err := getBuiltinSpriteCompReg().Resolve(compName, m)
	if err != nil {
		var ce *ComponentError
		if errors.As(err, &ce) {
			ce.Object = objID
		}
		return nil, nil, err
	}
	if img, _ := res["image"].(string); img != "" && !validFilePath(img) {
		return nil, nil, fmt.Errorf("sceneformat: object %q component %q field \"image\" %q must be a slash-separated path relative to the project root", objID, compName, img)
	}
	return res, m, nil
}

func parseStretchMode(s string) sprite.StretchMode {
	switch s {
	case "tile":
		return sprite.StretchModeTile
	case "tile_fit":
		return sprite.StretchModeTileFit
	default:
		return sprite.StretchModeStretch
	}
}

func parseBlendOp(s string) core.CompositeOp {
	if s == "" || s == "sourceOver" {
		return core.CompositeSourceOver
	}
	return (&resource.Material{Blend: s}).BlendOp()
}

func standaloneImageFrame(img core.ImageSource) sprite.Frame {
	var w, h float32
	switch {
	case img.Size.Width > 0 && img.Size.Height > 0:
		w, h = float32(img.Size.Width), float32(img.Size.Height)
	case img.Pixels != nil:
		b := img.Pixels.Bounds()
		w, h = float32(b.Dx()), float32(b.Dy())
	case img.Offscreen != nil && img.Offscreen.Size.Width > 0 && img.Offscreen.Size.Height > 0:
		w, h = float32(img.Offscreen.Size.Width), float32(img.Offscreen.Size.Height)
	case len(img.Data) > 0:
		if cfg, _, err := image.DecodeConfig(bytes.NewReader(img.Data)); err == nil && cfg.Width > 0 && cfg.Height > 0 {
			density := img.Density()
			if !(density > 0) || !isFinite(density) {
				density = 1
			}
			w, h = float32(cfg.Width)/density, float32(cfg.Height)/density
		}
	}
	if !(w > 0) || !(h > 0) || !isFinite(w) || !isFinite(h) {
		return sprite.Frame{}
	}
	return sprite.Frame{X: 0, Y: 0, W: w, H: h, Width: w, Height: h}
}

func resolveSpriteComponentSource(
	objID, compName string,
	imagePath, atlasName, frameName string,
	resolver AssetResolver,
	getAtlas func(string) (*sprite.Atlas, error),
) (img core.ImageSource, frame sprite.Frame, atlas *sprite.Atlas, field string, err error) {
	if imagePath != "" && (atlasName != "" || frameName != "") {
		return core.ImageSource{}, sprite.Frame{}, nil, "image", fmt.Errorf("sceneformat: object %q component %q cannot combine \"image\" with \"atlas\" or \"frame\"", objID, compName)
	}
	if atlasName != "" && frameName == "" {
		return core.ImageSource{}, sprite.Frame{}, nil, "frame", fmt.Errorf("sceneformat: object %q component %q sets \"atlas\" without \"frame\"", objID, compName)
	}
	if frameName != "" && atlasName == "" {
		return core.ImageSource{}, sprite.Frame{}, nil, "atlas", fmt.Errorf("sceneformat: object %q component %q sets \"frame\" without \"atlas\"", objID, compName)
	}
	if atlasName != "" {
		if getAtlas != nil {
			atlas, err = getAtlas(atlasName)
		} else if resolver == nil {
			err = fmt.Errorf("sceneformat: cannot resolve atlas %q with nil resolver", atlasName)
		} else {
			atlas, err = resolver.Atlas(atlasName)
			if err == nil && atlas == nil {
				err = fmt.Errorf("sceneformat: resolver returned nil atlas for %q", atlasName)
			}
		}
		if err != nil {
			return core.ImageSource{}, sprite.Frame{}, nil, "atlas", err
		}
		f, ok := atlas.Frames[frameName]
		if !ok {
			return core.ImageSource{}, sprite.Frame{}, nil, "frame", &missingFrameError{atlas: atlasName, frame: frameName}
		}
		return atlas.Image, f, atlas, "", nil
	}
	if imagePath != "" {
		if ir, ok := resolver.(ImageResolver); ok {
			img, err = ir.Image(imagePath)
			if err != nil {
				return core.ImageSource{}, sprite.Frame{}, nil, "image", fmt.Errorf("sceneformat: object %q component %q image %q: %w", objID, compName, imagePath, err)
			}
			return img, sprite.Frame{}, nil, "", nil
		}
		if fr, ok := resolver.(FileResolver); ok {
			data, err := fr.ReadFile(imagePath)
			if err != nil {
				return core.ImageSource{}, sprite.Frame{}, nil, "image", fmt.Errorf("sceneformat: object %q component %q image %q: %w", objID, compName, imagePath, err)
			}
			return core.ImageSource{URI: imagePath, Data: data}, sprite.Frame{}, nil, "", nil
		}
		return core.ImageSource{URI: imagePath}, sprite.Frame{}, nil, "", nil
	}
	return core.ImageSource{}, sprite.Frame{}, nil, "", nil
}

// ExtractTilingSprite resolves a built-in "tiling_sprite" component from o into a ready-to-draw *sprite.TilingSprite.
// It returns (nil, false, nil) when o has no "tiling_sprite" component.
func ExtractTilingSprite(o *ObjectDoc, resolver AssetResolver) (*sprite.TilingSprite, bool, error) {
	ts, _, _, ok, err := extractTilingSpriteInternal(o, resolver, nil)
	return ts, ok, err
}

func extractTilingSpriteInternal(
	o *ObjectDoc,
	resolver AssetResolver,
	getAtlas func(string) (*sprite.Atlas, error),
) (*sprite.TilingSprite, core.Color, string, bool, error) {
	if o == nil || len(o.Components) == 0 {
		return nil, 0, "", false, nil
	}
	raw, ok := o.Components[TilingSpriteComponentName]
	if !ok {
		return nil, 0, "", false, nil
	}
	res, _, err := resolveSpriteComponent(o.ID, TilingSpriteComponentName, raw)
	if err != nil {
		return nil, 0, "", false, err
	}
	img, frame, _, errField, err := resolveSpriteComponentSource(
		o.ID, TilingSpriteComponentName,
		res["image"].(string), res["atlas"].(string), res["frame"].(string),
		resolver, getAtlas,
	)
	if err != nil {
		return nil, 0, errField, false, err
	}
	width := float32(res["width"].(float64))
	height := float32(res["height"].(float64))
	offX := float32(res["tileOffsetX"].(float64))
	offY := float32(res["tileOffsetY"].(float64))
	scaleX := float32(res["tileScaleX"].(float64))
	scaleY := float32(res["tileScaleY"].(float64))
	rot := float32(res["tileRotation"].(float64))
	alpha := float32(res["alpha"].(float64))
	if !isFinite64(float64(width)) || !isFinite64(float64(height)) ||
		!isFinite64(float64(offX)) || !isFinite64(float64(offY)) ||
		!isFinite64(float64(scaleX)) || !isFinite64(float64(scaleY)) ||
		!isFinite64(float64(rot)) || !isFinite64(float64(alpha)) {
		return nil, 0, "", false, fmt.Errorf("sceneformat: object %q component %q numeric field overflows float32", o.ID, TilingSpriteComponentName)
	}
	var tint core.Color
	if tintStr := res["tint"].(string); tintStr != "" {
		c, err := csscolor.Parse(tintStr)
		if err != nil {
			return nil, 0, "tint", false, fmt.Errorf("sceneformat: object %q component %q field \"tint\" %q: %w", o.ID, TilingSpriteComponentName, tintStr, err)
		}
		if c&0xff == 0 {
			alpha = 0
		} else {
			tint = c
		}
	}
	ts := sprite.NewTilingSprite(img, frame, width, height)
	ts.TileOffsetX = offX
	ts.TileOffsetY = offY
	ts.TileScaleX = scaleX
	ts.TileScaleY = scaleY
	ts.TileRotation = rot
	ts.Alpha = alpha
	ts.Tint = tint
	ts.Blend = parseBlendOp(res["blend"].(string))
	return &ts, tint, "", true, nil
}

// ExtractNineSlice resolves a built-in "nineslice" component from o into a ready-to-draw *sprite.NineSlice
// together with its authored destination width and height. It returns (nil, 0, 0, false, nil) when o has no "nineslice" component.
func ExtractNineSlice(o *ObjectDoc, resolver AssetResolver) (*sprite.NineSlice, float32, float32, bool, error) {
	ns, w, h, _, _, _, ok, err := extractNineSliceInternal(o, resolver, nil)
	return ns, w, h, ok, err
}

func extractNineSliceInternal(
	o *ObjectDoc,
	resolver AssetResolver,
	getAtlas func(string) (*sprite.Atlas, error),
) (*sprite.NineSlice, float32, float32, float32, core.Color, string, bool, error) {
	if o == nil || len(o.Components) == 0 {
		return nil, 0, 0, 0, 0, "", false, nil
	}
	raw, ok := o.Components[NineSliceComponentName]
	if !ok {
		return nil, 0, 0, 0, 0, "", false, nil
	}
	res, rawMap, err := resolveSpriteComponent(o.ID, NineSliceComponentName, raw)
	if err != nil {
		return nil, 0, 0, 0, 0, "", false, err
	}
	imagePath := res["image"].(string)
	atlasName := res["atlas"].(string)
	frameName := res["frame"].(string)
	sliceName := res["slice"].(string)

	if sliceName != "" {
		if atlasName == "" {
			return nil, 0, 0, 0, 0, "slice", false, fmt.Errorf("sceneformat: object %q component %q sets \"slice\" without \"atlas\"", o.ID, NineSliceComponentName)
		}
		for _, k := range []string{"left", "top", "right", "bottom"} {
			if _, present := rawMap[k]; present {
				return nil, 0, 0, 0, 0, k, false, fmt.Errorf("sceneformat: object %q component %q cannot combine \"slice\" with inline inset field %q", o.ID, NineSliceComponentName, k)
			}
		}
	}

	img, frame, atlas, errField, err := resolveSpriteComponentSource(
		o.ID, NineSliceComponentName,
		imagePath, atlasName, frameName,
		resolver, getAtlas,
	)
	if err != nil {
		return nil, 0, 0, 0, 0, errField, false, err
	}
	if imagePath != "" {
		frame = standaloneImageFrame(img)
	}

	var insets sprite.Insets
	if sliceName != "" {
		ins, exists := atlas.Slices[sliceName]
		if !exists {
			return nil, 0, 0, 0, 0, "slice", false, fmt.Errorf("sceneformat: object %q component %q atlas %q has no slice %q", o.ID, NineSliceComponentName, atlasName, sliceName)
		}
		insets = ins
	} else {
		left := float32(res["left"].(float64))
		top := float32(res["top"].(float64))
		right := float32(res["right"].(float64))
		bottom := float32(res["bottom"].(float64))
		if !isFinite64(float64(left)) || !isFinite64(float64(top)) || !isFinite64(float64(right)) || !isFinite64(float64(bottom)) {
			return nil, 0, 0, 0, 0, "", false, fmt.Errorf("sceneformat: object %q component %q inset overflows float32", o.ID, NineSliceComponentName)
		}
		insets = sprite.Insets{Left: left, Top: top, Right: right, Bottom: bottom}
	}

	width := float32(res["width"].(float64))
	height := float32(res["height"].(float64))
	alpha := float32(res["alpha"].(float64))
	if !isFinite64(float64(width)) || !isFinite64(float64(height)) || !isFinite64(float64(alpha)) {
		return nil, 0, 0, 0, 0, "", false, fmt.Errorf("sceneformat: object %q component %q numeric field overflows float32", o.ID, NineSliceComponentName)
	}

	var tint core.Color
	if tintStr := res["tint"].(string); tintStr != "" {
		c, err := csscolor.Parse(tintStr)
		if err != nil {
			return nil, 0, 0, 0, 0, "tint", false, fmt.Errorf("sceneformat: object %q component %q field \"tint\" %q: %w", o.ID, NineSliceComponentName, tintStr, err)
		}
		if c&0xff == 0 {
			alpha = 0
		} else {
			tint = c
		}
	}

	ns := &sprite.NineSlice{
		Image:             img,
		Frame:             frame,
		Insets:            insets,
		TileCenter:        res["tileCenter"].(bool),
		HorizontalStretch: parseStretchMode(res["horizontalStretch"].(string)),
		VerticalStretch:   parseStretchMode(res["verticalStretch"].(string)),
		HideCenter:        res["hideCenter"].(bool),
		Tint:              tint,
		Blend:             parseBlendOp(res["blend"].(string)),
	}
	ns.SetAlpha(alpha)
	return ns, width, height, alpha, tint, "", true, nil
}

func buildObjectTilingAndNineSlice(
	bl *BuiltLayer,
	bo *BuiltObject,
	resolver AssetResolver,
	getAtlas func(string) (*sprite.Atlas, error),
) error {
	if bo == nil || bo.Doc == nil || len(bo.Doc.Components) == 0 {
		return nil
	}
	if _, hasTiling := bo.Doc.Components[TilingSpriteComponentName]; hasTiling {
		ts, baseTint, errField, ok, err := extractTilingSpriteInternal(bo.Doc, resolver, getAtlas)
		if err != nil {
			if errField != "" {
				return objectFieldErr(bl.Name, bo.ID, err, "components", TilingSpriteComponentName, errField)
			}
			return objectErr(bl.Name, bo.ID, err)
		}
		if ok {
			bo.TilingSprite = ts
			bo.tilingBaseAlpha = ts.Alpha
			bo.tilingBaseTint = baseTint
			bo.tilingBaseBlend = ts.Blend
			bo.syncTilingSprite()
		}
	}
	if _, hasNine := bo.Doc.Components[NineSliceComponentName]; hasNine {
		ns, w, h, baseAlpha, baseTint, errField, ok, err := extractNineSliceInternal(bo.Doc, resolver, getAtlas)
		if err != nil {
			if errField != "" {
				return objectFieldErr(bl.Name, bo.ID, err, "components", NineSliceComponentName, errField)
			}
			return objectErr(bl.Name, bo.ID, err)
		}
		if ok {
			bo.NineSlice = ns
			bo.NineSliceWidth = w
			bo.NineSliceHeight = h
			bo.nineSliceBaseAlpha = baseAlpha
			bo.nineSliceBaseTint = baseTint
			bo.nineSliceBaseBlend = ns.Blend
			bo.syncNineSlice()
		}
	}
	return nil
}

func composeComponentAppearance(visible bool, worldAlpha float32, worldMod core.Color, baseAlpha float32, baseTint core.Color) (alpha float32, tint core.Color) {
	if !visible {
		return 0, 0
	}
	combined := worldMod
	hasBaseTint := baseTint != 0
	if hasBaseTint {
		combined = multiplyColor(combined, baseTint)
	}
	modAlpha := float32(combined&0xff) / 255
	alpha = worldAlpha * baseAlpha * modAlpha
	if alpha <= 0 || math.IsNaN(float64(alpha)) {
		return 0, 0
	}
	rgb := combined | 0xff
	if rgb == opaqueWhite {
		return alpha, 0
	}
	return alpha, rgb
}

func (bo *BuiltObject) syncTilingSprite() {
	if bo.TilingSprite == nil || bo.Doc == nil {
		return
	}
	od := bo.Doc
	ts := bo.TilingSprite
	if (bo.Parent == nil || od.TopLevel) && od.SkewX == 0 && od.SkewY == 0 {
		ts.X, ts.Y, ts.Rotation, ts.ScaleX, ts.ScaleY = od.clampedTransform2D()
		bo.tilingSheared = false
	} else if x, y, rot, sx, sy, drawable := decomposeTRS(bo.World); drawable {
		ts.X, ts.Y, ts.Rotation, ts.ScaleX, ts.ScaleY = x, y, rot, sx, sy
		bo.tilingSheared = false
	} else {
		ts.X, ts.Y, ts.Rotation, ts.ScaleX, ts.ScaleY = 0, 0, 0, 1, 1
		bo.tilingSheared = true
	}
	ts.OriginX = od.OriginX
	ts.OriginY = od.OriginY
	ts.Z = bo.WorldZ
	ts.Alpha, ts.Tint = composeComponentAppearance(bo.WorldVisible, bo.WorldAlpha, bo.WorldModulate, bo.tilingBaseAlpha, bo.tilingBaseTint)
	if bo.Material != nil {
		ts.Alpha *= bo.Material.EffectiveOpacity()
		if bo.Material.Blend != "" {
			ts.Blend = bo.Material.BlendOp()
		} else {
			ts.Blend = bo.tilingBaseBlend
		}
	} else {
		ts.Blend = bo.tilingBaseBlend
	}
}

func (bo *BuiltObject) syncNineSlice() {
	if bo.NineSlice == nil {
		return
	}
	alpha, tint := composeComponentAppearance(bo.WorldVisible, bo.WorldAlpha, bo.WorldModulate, bo.nineSliceBaseAlpha, bo.nineSliceBaseTint)
	if bo.Material != nil {
		alpha *= bo.Material.EffectiveOpacity()
		if bo.Material.Blend != "" {
			bo.NineSlice.Blend = bo.Material.BlendOp()
		} else {
			bo.NineSlice.Blend = bo.nineSliceBaseBlend
		}
	} else {
		bo.NineSlice.Blend = bo.nineSliceBaseBlend
	}
	bo.NineSlice.SetAlpha(alpha)
	bo.NineSlice.Tint = tint
}

func drawTilingSpriteWithModulate(bo *BuiltObject, d *core.Drawing, cullMask uint32, lightFilter objectLightFilter, tintRGB core.Color, alpha float32, tinted, modActive bool) {
	if bo == nil || bo.TilingSprite == nil || !bo.WorldVisible || !visibilityMatches(bo.VisibilityLayers, cullMask) || !objectMatchesLightFilter(bo, lightFilter) {
		return
	}
	drawOne := func(dst *core.Drawing) {
		if !bo.tilingSheared {
			bo.TilingSprite.Draw(dst)
			return
		}
		m := bo.World
		dst.Save()
		dst.Transform(m.A, m.B, m.C, m.D, m.Tx, m.Ty)
		bo.TilingSprite.Draw(dst)
		dst.Restore()
	}
	if !modActive {
		drawOne(d)
		return
	}
	prevAlpha, prevTint := bo.TilingSprite.Alpha, bo.TilingSprite.Tint
	bo.TilingSprite.Alpha *= alpha
	if tinted {
		if bo.TilingSprite.Tint == 0 {
			bo.TilingSprite.Tint = tintRGB
		} else if bo.TilingSprite.Tint&0xff == 0 {
			bo.TilingSprite.Alpha = 0
		} else {
			bo.TilingSprite.Tint = multiplyColor(bo.TilingSprite.Tint, tintRGB)
		}
	}
	drawOne(d)
	bo.TilingSprite.Alpha = prevAlpha
	bo.TilingSprite.Tint = prevTint
}

func drawNineSliceWithModulate(bo *BuiltObject, d *core.Drawing, cullMask uint32, lightFilter objectLightFilter, tintRGB core.Color, alpha float32, tinted, modActive bool) {
	if bo == nil || bo.NineSlice == nil || !bo.WorldVisible || !visibilityMatches(bo.VisibilityLayers, cullMask) || !objectMatchesLightFilter(bo, lightFilter) {
		return
	}
	var ox, oy float32
	if bo.Doc != nil {
		ox, oy = bo.Doc.OriginX, bo.Doc.OriginY
	}
	drawNS := func(dst *core.Drawing) {
		m := bo.World
		identity := m.A == 1 && m.B == 0 && m.C == 0 && m.D == 1 && m.Tx == 0 && m.Ty == 0
		if identity {
			bo.NineSlice.Draw(dst, -ox, -oy, bo.NineSliceWidth, bo.NineSliceHeight)
			return
		}
		dst.Save()
		dst.Transform(m.A, m.B, m.C, m.D, m.Tx, m.Ty)
		bo.NineSlice.Draw(dst, -ox, -oy, bo.NineSliceWidth, bo.NineSliceHeight)
		dst.Restore()
	}
	if !modActive {
		drawNS(d)
		return
	}
	prevAlpha, prevTint := bo.NineSlice.EffectiveAlpha(), bo.NineSlice.Tint
	nextAlpha := prevAlpha * alpha
	nextTint := prevTint
	if tinted {
		if nextTint == 0 {
			nextTint = tintRGB
		} else if nextTint&0xff == 0 {
			nextAlpha = 0
		} else {
			nextTint = multiplyColor(nextTint, tintRGB)
		}
	}
	bo.NineSlice.SetAlpha(nextAlpha)
	bo.NineSlice.Tint = nextTint
	drawNS(d)
	bo.NineSlice.SetAlpha(prevAlpha)
	bo.NineSlice.Tint = prevTint
}

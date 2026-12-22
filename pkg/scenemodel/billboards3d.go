package scenemodel

import (
	"fmt"
	"image"
	"math"
	"path"
	"strings"
	"time"
	"unicode"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
	"golang.org/x/image/font/gofont/goregular"
)

const (
	// DefaultLabel3DSize is the em height in world units of a label3d whose size is 0.
	DefaultLabel3DSize float32 = 0.25
	// Label3DOutlineWidth is the width, in ems, of the outline a label3d draws when it sets outline.
	Label3DOutlineWidth float32 = 0.1

	// label3DFontPixels is the em size, in atlas pixels, Build rasterizes a .ttf or .otf label font at.
	label3DFontPixels = 64
	// label3DFontSpread is how far, in atlas pixels, the generated distance field reaches on each side of a glyph's outline: wider than Label3DOutlineWidth at label3DFontPixels, so the outline is never cut short.
	label3DFontSpread = 8
	// label3DMinPageSize is the side, in pixels, of the smallest atlas page Build sizes a label3d font to: the smallest power of two whose page count for the edit area (see label3DEditPageSize) stays within text.MaxDynamicSDFMaxPages.
	label3DMinPageSize = 256
	// label3DCellSize estimates the side, in pixels, of one character's packed cell at label3DFontPixels: the em plus the spread on both sides and the packer's gutter.
	label3DCellSize = label3DFontPixels + 2*label3DFontSpread + 1
	// label3DEditPageSize and label3DMaxPages give the atlas area a label3d font may grow to when its text changes after Build: label3DMaxPages pages of label3DEditPageSize pixels a side. A font on smaller pages may grow to as many pages as cover that area, so a label built from short text keeps room for a longer edit.
	label3DEditPageSize = 512
	label3DMaxPages     = 8
)

// Label3D is world-space text built from a scene object's label3d record. Renderer draws it each frame at its node's world position with the signed-distance-field text of render3d.Label3D, depth-tested against the scene and alpha-blended in back-to-front order with the scene's transparent parts.
type Label3D struct {
	// Object is the ID of the scene object that declared the label.
	Object string
	// Node is the object's node: the label follows its world transform, visibility and layer.
	Node *scene3d.Node
	// Doc is the label3d record the label was built from. Text and Font are read when Build runs: build again to see them edited.
	Doc sceneformat.Label3DDoc
	// Font is the distance-field font laid out for Doc.Text: generated from the .ttf or .otf file Doc.Font names (Go Regular when empty) for the text's characters, or loaded from a .json or .fnt SDF font.
	Font *text.SDFFont
}

// Sprite3D is a textured quad built from a scene object's sprite3d record. Renderer draws it each frame at its node's world transform with render3d.Sprite3D, depth-tested against the scene and alpha-blended in back-to-front order with the scene's transparent parts.
type Sprite3D struct {
	// Object is the ID of the scene object that declared the sprite.
	Object string
	// Node is the object's node: the sprite follows its world transform, visibility and layer.
	Node *scene3d.Node
	// Doc is the sprite3d record the sprite was built from.
	Doc sceneformat.Sprite3DDoc
	// Texture is the sprite sheet Doc.Texture names.
	Texture *Texture
	// Time is the sprite's animation time: with Doc.FPS above 0 and a frame grid, Renderer draws frame floor(Time*FPS) modulo the grid's cell count. Built.SeekTime sets it.
	Time time.Duration
}

// Frame returns the zero-based cell of the sprite's frame grid that Renderer draws at s.Time.
func (s *Sprite3D) Frame() int {
	if s == nil {
		return 0
	}
	cells := max(s.Doc.Frames[0], 1) * max(s.Doc.Frames[1], 1)
	if cells <= 1 || !(s.Doc.FPS > 0) || s.Time <= 0 {
		return 0
	}
	n := math.Floor(s.Time.Seconds() * float64(s.Doc.FPS))
	if math.IsInf(n, 0) || math.IsNaN(n) {
		return 0
	}
	return int(math.Mod(n, float64(cells)))
}

// Value returns the render3d label Renderer lays out for l now: at its node's world transform, its size scaled by the node's Y scale, in its object's tint, selfModulate, modulate and alpha. It reports false when l has no font or that color leaves it fully transparent.
func (l *Label3D) Value() (render3d.Label3D, bool) {
	if l == nil || l.Font == nil {
		return render3d.Label3D{}, false
	}
	cr, cg, cb, ca := billboardColor(l.Node)
	if !(ca > 0) {
		return render3d.Label3D{}, false
	}
	world := math3d.TransformIdentity()
	if l.Node != nil {
		world = l.Node.WorldTransform()
	}
	size := l.Doc.Size
	if size == 0 {
		size = DefaultLabel3DSize
	}
	lab := render3d.Label3D{
		Font:        l.Font,
		Text:        l.Doc.Text,
		Position:    world.Pos,
		Orientation: world.Rot,
		Size:        size * absf(world.Scale.Y),
		AnchorX:     0.5,
		AnchorY:     0.5,
		Options:     text.SDFOptions{Color: colorFromFloats(cr, cg, cb, 1), Alpha: min(ca, 1), Align: text.AlignCenter},
		AlphaMode:   render3d.BillboardBlend,
		DoubleSided: true,
	}
	if !l.Doc.Billboard {
		lab.Billboard = render3d.BillboardFixed
	}
	if l.Doc.Outline != "" {
		if oc, err := csscolor.Parse(l.Doc.Outline); err == nil {
			lab.Options.Outline = Label3DOutlineWidth
			lab.Options.OutlineColor = oc
		}
	}
	return lab, true
}

// Value returns the render3d sprite Renderer draws for s now: at its node's world transform, showing the frame for s.Time, flipped by its object's flipX and flipY, in its object's tint, selfModulate, modulate and alpha. Texture is left nil, with TextureWidth and TextureHeight set from s.Texture instead. It reports false when s has no texture or that color leaves it fully transparent.
func (s *Sprite3D) Value() (render3d.Sprite3D, bool) {
	if s == nil || s.Texture == nil {
		return render3d.Sprite3D{}, false
	}
	cr, cg, cb, ca := billboardColor(s.Node)
	if !(ca > 0) {
		return render3d.Sprite3D{}, false
	}
	world := math3d.TransformIdentity()
	var flipH, flipV bool
	if s.Node != nil {
		world = s.Node.WorldTransform()
		if o := ownerDoc(s.Node); o != nil {
			flipH, flipV = o.FlipX, o.FlipY
		}
	}
	spr := render3d.Sprite3D{
		HFrames:     s.Doc.Frames[0],
		VFrames:     s.Doc.Frames[1],
		FrameIndex:  s.Frame(),
		Position:    world.Pos,
		Orientation: world.Rot,
		Scale:       math3d.Vec2{X: world.Scale.X, Y: world.Scale.Y},
		PixelSize:   s.Doc.PixelSize,
		FlipH:       flipH,
		FlipV:       flipV,
		AlphaMode:   render3d.BillboardBlend,
		DoubleSided: true,
		Color:       colorFromFloats(cr, cg, cb, ca),
	}
	if img := s.Texture.Image; img != nil {
		b := img.Bounds()
		spr.TextureWidth, spr.TextureHeight = b.Dx(), b.Dy()
	}
	switch s.Doc.Billboard {
	case "axial":
		spr.Billboard = render3d.BillboardAxial
		spr.Axis = world.Rot.RotateVec3(math3d.Vec3Up())
	case "fixed":
		spr.Billboard = render3d.BillboardFixed
	}
	return spr, true
}

// label3D builds o's label3d record on node n.
func (b *builder) label3D(o *sceneformat.ObjectDoc, n *scene3d.Node) error {
	doc := *o.Label3D
	if doc.Text == "" {
		return nil
	}
	f, err := b.loadLabelFont(doc.Font, doc.Text)
	if err != nil {
		return &objectFieldError{field: "label3d", path: []string{"font"}, err: err}
	}
	b.built.Labels3D = append(b.built.Labels3D, &Label3D{Object: o.ID, Node: n, Doc: doc, Font: f})
	return nil
}

// sprite3D builds o's sprite3d record on node n.
func (b *builder) sprite3D(o *sceneformat.ObjectDoc, n *scene3d.Node) error {
	doc := *o.Sprite3D
	tex, err := b.fileTexture(doc.Texture, render3d.SamplerLinearClamp(), false, false)
	if err != nil {
		return &objectFieldError{field: "sprite3d", path: []string{"texture"}, err: fmt.Errorf("sprite3d texture %q: %w", doc.Texture, err)}
	}
	b.built.Sprites3D = append(b.built.Sprites3D, &Sprite3D{Object: o.ID, Node: n, Doc: doc, Texture: tex})
	return nil
}

// loadLabelFont returns the distance-field font a label draws s with: a .json or .fnt SDF font at p loaded as is, with its page images read through the resolver's ImageResolver relative to p's directory; otherwise the .ttf or .otf font at p (Go Regular when p is empty) rasterized into a distance field holding s's characters.
func (b *builder) loadLabelFont(p, s string) (*text.SDFFont, error) {
	switch strings.ToLower(path.Ext(p)) {
	case ".json", ".fnt":
		br, ok := b.models.(BytesResolver)
		if !ok {
			return nil, fmt.Errorf("font %q: an SDF font requires a ModelResolver that is also a BytesResolver", p)
		}
		ir, ok := b.models.(ImageResolver)
		if !ok {
			return nil, fmt.Errorf("font %q: an SDF font requires a ModelResolver that is also an ImageResolver", p)
		}
		data, err := br.Bytes(p)
		if err != nil {
			return nil, fmt.Errorf("font %q: %w", p, err)
		}
		f, err := text.LoadSDFFont(data, func(_ int, file string) (image.Image, error) {
			if file == "" {
				file = strings.TrimSuffix(path.Base(p), path.Ext(p)) + ".png"
			}
			return ir.Image(path.Join(path.Dir(p), file))
		})
		if err != nil {
			return nil, fmt.Errorf("font %q: %w", p, err)
		}
		return f, nil
	}
	var fontData []byte
	if p == "" {
		fontData = goregular.TTF
	} else {
		br, ok := b.models.(BytesResolver)
		if !ok {
			return nil, fmt.Errorf("font %q: %w", p, errNoLabelFontResolver)
		}
		var err error
		fontData, err = br.Bytes(p)
		if err != nil {
			return nil, fmt.Errorf("font %q: %w", p, err)
		}
	}
	df, resolved, err := newLabelFont(fontData, s)
	if err != nil {
		if p == "" {
			return nil, err
		}
		return nil, fmt.Errorf("font %q: %w", p, err)
	}
	if resolved == 0 {
		err := fmt.Errorf("the font has a glyph for none of the label's characters")
		if p == "" {
			return nil, err
		}
		return nil, fmt.Errorf("font %q: %w", p, err)
	}
	return df.SDFFont(), nil
}

// newLabelFont rasterizes s's characters from fontData into a distance-field font whose atlas page is sized to the text, so a short label uploads a small texture and a long one never evicts a glyph its quads still point at. Smaller pages get more of them, so later text edits keep at least label3DMaxPages pages of label3DEditPageSize. It starts from the smallest power-of-two page whose estimated cells hold s's distinct characters and doubles the page until the characters land on one page without an eviction. At text.MaxDynamicSDFPageSize it spreads them over up to text.MaxDynamicSDFMaxPages pages, and fails if they still do not fit. It also returns how many distinct characters resolved to glyphs.
func newLabelFont(fontData []byte, s string) (*text.DynamicSDFFont, int, error) {
	distinct := make(map[rune]struct{})
	for _, r := range s {
		if !unicode.IsControl(r) {
			distinct[r] = struct{}{}
		}
	}
	side := label3DMinPageSize
	for side < text.MaxDynamicSDFPageSize && (side/label3DCellSize)*(side/label3DCellSize) < len(distinct) {
		side *= 2
	}
	for {
		last := side >= text.MaxDynamicSDFPageSize
		maxPages := label3DMaxPages
		if side < label3DEditPageSize {
			maxPages *= (label3DEditPageSize / side) * (label3DEditPageSize / side)
		}
		if last {
			maxPages = text.MaxDynamicSDFMaxPages
		}
		df, err := text.NewDynamicSDFFont(fontData, text.DynamicSDFConfig{
			Face:      "label3d",
			GlyphSize: label3DFontPixels,
			Spread:    label3DFontSpread,
			PageSize:  side,
			MaxPages:  maxPages,
		})
		if err != nil {
			return nil, 0, err
		}
		resolved := df.EnsureString(s)
		if df.EvictionCount() == 0 && (last || df.PageCount() <= 1) {
			return df, resolved, nil
		}
		if last {
			return nil, 0, fmt.Errorf("the label's %d distinct characters do not fit in the label font atlas", len(distinct))
		}
		side *= 2
	}
}

// errNoLabelFontResolver is why Build cannot load a label3d font file without a BytesResolver.
var errNoLabelFontResolver = fmt.Errorf("a label3d font file requires a ModelResolver that is also a BytesResolver")

// billboardColor returns the sRGB color, with alpha, that the object owning node n multiplies its label or sprite by, read from the live documents so an edit or animation shows on the next PrepareScene: the modulate of the owner and every ancestor object, times the owner's selfModulate and tint (RGB only) and its alpha. It returns opaque white when n has no owning object.
func billboardColor(n *scene3d.Node) (r, g, b, a float32) {
	r, g, b, a = 1, 1, 1, 1
	for n != nil {
		if _, ok := n.UserData.(*sceneformat.ObjectDoc); ok {
			break
		}
		n = n.Parent()
	}
	if n == nil {
		return r, g, b, a
	}
	mul := func(c core.Color, withAlpha bool) {
		cr, cg, cb, ca := c.Components()
		r, g, b = r*float32(cr), g*float32(cg), b*float32(cb)
		if withAlpha {
			a *= float32(ca)
		}
	}
	owner := n.UserData.(*sceneformat.ObjectDoc)
	mul(owner.EffectiveSelfModulate(), true)
	if t := owner.EffectiveTint(); t != 0 {
		mul(t, false)
	}
	if owner.Alpha != nil {
		a *= min(max(*owner.Alpha, 0), 1)
	}
	for ; n != nil; n = n.Parent() {
		if o, ok := n.UserData.(*sceneformat.ObjectDoc); ok {
			mul(o.EffectiveModulate(), true)
		}
	}
	return r, g, b, a
}

// seekSprites3D sets the animation time of every sprite3d in b to t.
func (b *Built) seekSprites3D(t time.Duration) {
	for _, s := range b.Sprites3D {
		if s != nil {
			s.Time = t
		}
	}
}

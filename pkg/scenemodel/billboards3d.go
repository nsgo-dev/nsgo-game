package scenemodel

import (
	"fmt"
	"image"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d/csg"
	"github.com/nsgo-dev/nsgo/core"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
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
	// label3DAtlasWidth is the widest a generated label font atlas grows before starting another row.
	label3DAtlasWidth = 1024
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
		if oc, err := core.ParseColor(l.Doc.Outline); err == nil {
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
	var sf *sfnt.Font
	if p == "" {
		sf = csg.DefaultFont()
	} else {
		br, ok := b.models.(BytesResolver)
		if !ok {
			return nil, fmt.Errorf("font %q: %w", p, errNoLabelFontResolver)
		}
		data, err := br.Bytes(p)
		if err != nil {
			return nil, fmt.Errorf("font %q: %w", p, err)
		}
		if sf, err = sfnt.Parse(data); err != nil {
			return nil, fmt.Errorf("font %q: %w", p, err)
		}
	}
	f, err := generateSDFFont(sf, s)
	if err != nil {
		if p == "" {
			return nil, err
		}
		return nil, fmt.Errorf("font %q: %w", p, err)
	}
	return f, nil
}

// errNoLabelFontResolver is why Build cannot load a label3d font file without a BytesResolver.
var errNoLabelFontResolver = fmt.Errorf("a label3d font file requires a ModelResolver that is also a BytesResolver")

// sdfGlyph is one character rasterized for a generated label font.
type sdfGlyph struct {
	r                  rune
	mask               *image.Alpha
	x, y               int
	xoffset, yoffset   int
	xadvance           int
	width, height      int
	hasInk, hasAdvance bool
}

// generateSDFFont rasterizes the characters of s from f at label3DFontPixels, packs them into one atlas row by row with a label3DFontSpread margin, turns the atlas into a single-channel signed distance field with text.GenerateSDF, and loads it as a text.SDFFont with the font's kerning between those characters. Characters the font lacks are left out, so they draw nothing.
func generateSDFFont(f *sfnt.Font, s string) (*text.SDFFont, error) {
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: label3DFontPixels, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		return nil, err
	}
	defer func() { _ = face.Close() }()
	m := face.Metrics()
	ascent := m.Ascent.Ceil()
	lineHeight := m.Height.Ceil()
	if lineHeight <= 0 {
		lineHeight = (m.Ascent + m.Descent).Ceil()
	}

	runes := []rune(strings.ReplaceAll(s, "\n", ""))
	slices.Sort(runes)
	runes = slices.Compact(runes)
	var buf sfnt.Buffer
	glyphs := make([]sdfGlyph, 0, len(runes))
	indices := make(map[rune]sfnt.GlyphIndex, len(runes))
	const pad = label3DFontSpread
	x, y, rowH, atlasW := pad, pad, 0, 0
	for _, r := range runes {
		gi, err := f.GlyphIndex(&buf, r)
		if err != nil || gi == 0 {
			continue
		}
		dr, mask, maskp, adv, ok := face.Glyph(fixed.P(0, ascent), r)
		if !ok {
			continue
		}
		g := sdfGlyph{r: r, xadvance: adv.Round(), hasAdvance: true}
		if w, h := dr.Dx(), dr.Dy(); w > 0 && h > 0 {
			// The mask is valid only until the next Glyph call, so copy it now.
			a := image.NewAlpha(image.Rect(0, 0, w, h))
			for yy := range h {
				for xx := range w {
					_, _, _, av := mask.At(maskp.X+xx, maskp.Y+yy).RGBA()
					a.Pix[yy*a.Stride+xx] = uint8(av >> 8)
				}
			}
			if x+w+pad > label3DAtlasWidth && x > pad {
				x, y, rowH = pad, y+rowH+2*pad, 0
			}
			g.mask, g.hasInk = a, true
			g.x, g.y = x-pad, y-pad
			g.width, g.height = w+2*pad, h+2*pad
			g.xoffset, g.yoffset = dr.Min.X-pad, dr.Min.Y-pad
			x += w + 2*pad
			rowH = max(rowH, h)
			atlasW = max(atlasW, x)
		}
		indices[r] = gi
		glyphs = append(glyphs, g)
	}
	if len(glyphs) == 0 {
		return nil, fmt.Errorf("the font has a glyph for none of the label's characters")
	}
	atlasW = max(atlasW, 1)
	atlasH := max(y+rowH+pad, 1)
	alpha := make([]uint8, atlasW*atlasH)
	for _, g := range glyphs {
		if !g.hasInk {
			continue
		}
		b := g.mask.Bounds()
		for yy := range b.Dy() {
			copy(alpha[(g.y+pad+yy)*atlasW+g.x+pad:], g.mask.Pix[yy*g.mask.Stride:yy*g.mask.Stride+b.Dx()])
		}
	}
	page := &image.Gray{Pix: text.GenerateSDF(alpha, atlasW, atlasH, label3DFontSpread), Stride: atlasW, Rect: image.Rect(0, 0, atlasW, atlasH)}

	var sb strings.Builder
	fmt.Fprintf(&sb, "info face=\"label3d\" size=%d\n", label3DFontPixels)
	fmt.Fprintf(&sb, "common lineHeight=%d base=%d scaleW=%d scaleH=%d pages=1\n", lineHeight, ascent, atlasW, atlasH)
	sb.WriteString("page id=0 file=\"\"\n")
	fmt.Fprintf(&sb, "distanceField fieldType=sdf distanceRange=%d\n", 2*label3DFontSpread)
	fmt.Fprintf(&sb, "chars count=%d\n", len(glyphs))
	for _, g := range glyphs {
		fmt.Fprintf(&sb, "char id=%d x=%d y=%d width=%d height=%d xoffset=%d yoffset=%d xadvance=%d page=0 chnl=15\n", g.r, g.x, g.y, g.width, g.height, g.xoffset, g.yoffset, g.xadvance)
	}
	ppem := fixed.I(label3DFontPixels)
	var kerns []string
	for _, a := range glyphs {
		for _, c := range glyphs {
			k, err := f.Kern(&buf, indices[a.r], indices[c.r], ppem, font.HintingNone)
			if err != nil {
				continue
			}
			if k := k.Round(); k != 0 {
				kerns = append(kerns, "kerning first="+strconv.Itoa(int(a.r))+" second="+strconv.Itoa(int(c.r))+" amount="+strconv.Itoa(k)+"\n")
			}
		}
	}
	if len(kerns) > 0 {
		fmt.Fprintf(&sb, "kernings count=%d\n", len(kerns))
		for _, k := range kerns {
			sb.WriteString(k)
		}
	}
	return text.LoadSDFFontImage(page, []byte(sb.String()))
}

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

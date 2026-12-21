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
	// Rays is how the label takes part in a path-traced image.
	Rays RayFlags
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
	// Rays is how the sprite takes part in a path-traced image.
	Rays RayFlags
	// Doc is the sprite3d record the sprite was built from.
	Doc sceneformat.Sprite3DDoc
	// Texture is the sprite sheet Doc.Texture names.
	Texture *Texture
	// Time is the sprite's animation time: with Doc.FPS above 0 and a frame grid, Renderer draws the clip's frame floor(Time*FPS), wrapped or held on its last cell as the clip loops or not, counting from the Time of the last Play call (0 before any). Built.SeekTime sets it.
	Time time.Duration

	// clip is the clip the last Play call chose; nil plays Doc.Range and Doc.Loop from Time 0.
	clip *sprite3DClip
}

// sprite3DClip is a clip Sprite3D.Play started: count cells from first, looping or not, from animation time start.
type sprite3DClip struct {
	first, count int
	loop         bool
	start        time.Duration
}

// Play switches the animation to count cells from cell first, numbered in reading order within each view direction's part of the sheet as Doc.Range numbers them, and restarts it at the current Time; with loop false it holds the last of those cells once reached. first is clamped into the cells of one direction, and a count of 0 or less, or one that runs past the last cell, plays through the last cell. Doc is left unchanged.
func (s *Sprite3D) Play(first, count int, loop bool) {
	if s == nil {
		return
	}
	first, count = clampSpriteClip(first, count, s.directionCells())
	s.clip = &sprite3DClip{first: first, count: count, loop: loop, start: s.Time}
}

// directionCells returns the number of cells in each stored view direction's band of the sheet: the whole grid without directions, and at least 1.
func (s *Sprite3D) directionCells() int {
	w, h := s.bandSize()
	return w * h
}

// bandSize returns the columns and rows of each stored view direction's band of the sheet, each at least 1.
func (s *Sprite3D) bandSize() (w, h int) {
	cols, rows := max(s.Doc.Frames[0], 1), max(s.Doc.Frames[1], 1)
	bands := s.Doc.StoredDirections()
	if s.Doc.DirectionAxis == "columns" {
		return max(cols/bands, 1), rows
	}
	return cols, max(rows/bands, 1)
}

// clampSpriteClip clamps first into [0, cells) and count into [1, cells-first], with count 0 or less meaning through the last cell.
func clampSpriteClip(first, count, cells int) (int, int) {
	first = min(max(first, 0), cells-1)
	if count <= 0 || count > cells-first {
		count = cells - first
	}
	return first, count
}

// step returns the cell, counted in reading order within one view direction's band, that the clip shows at s.Time: Doc.Range and Doc.Loop from Time 0, or the clip the last Play call started.
func (s *Sprite3D) step() int {
	cells := s.directionCells()
	first, count := 0, cells
	loop, start := s.Doc.Loop == nil || *s.Doc.Loop, time.Duration(0)
	if r := s.Doc.Range; r != nil {
		first, count = clampSpriteClip(r[0], r[1], cells)
	}
	if c := s.clip; c != nil {
		first, count = clampSpriteClip(c.first, c.count, cells)
		loop, start = c.loop, c.start
	}
	t := s.Time - start
	if count <= 1 || !(s.Doc.FPS > 0) || t <= 0 {
		return first
	}
	n := math.Floor(t.Seconds() * float64(s.Doc.FPS))
	if math.IsInf(n, 0) || math.IsNaN(n) {
		return first
	}
	if !loop {
		return first + int(min(n, float64(count-1)))
	}
	return first + int(math.Mod(n, float64(count)))
}

// Frame returns the zero-based cell of the sprite's frame grid, in reading order, that Renderer draws at s.Time for view direction 0, the only direction of a sheet without Doc.Directions.
func (s *Sprite3D) Frame() int {
	if s == nil {
		return 0
	}
	return s.Cell(0)
}

// Cell returns the zero-based cell of the sprite's frame grid, in reading order, that Renderer draws at s.Time for view direction dir (taken modulo Doc.Directions): the clip's current cell within the band of rows or columns that holds dir, or with Doc.Mirror the band of the direction it mirrors. A sheet without directions ignores dir.
func (s *Sprite3D) Cell(dir int) int {
	if s == nil {
		return 0
	}
	band, _ := s.band(dir)
	f := s.step()
	cols, rows := max(s.Doc.Frames[0], 1), max(s.Doc.Frames[1], 1)
	w, h := s.bandSize()
	if s.Doc.DirectionAxis == "columns" {
		return (f/w)*cols + min(band*w, cols-w) + f%w
	}
	return min(band*h, rows-h)*cols + f
}

// band returns the band of the sheet that holds view direction dir, and whether Doc.Mirror draws it flipped horizontally.
func (s *Sprite3D) band(dir int) (int, bool) {
	n := s.Doc.Directions
	if n < 2 {
		return 0, false
	}
	dir %= n
	if dir < 0 {
		dir += n
	}
	if s.Doc.Mirror && dir > n/2 {
		return n - dir, true
	}
	return dir, false
}

// Direction returns the view direction, from 0 to Doc.Directions-1, in which cam sees the sprite: the camera's yaw around the node's own Y axis, measured from the node's local +Z side toward its local +X side, less Doc.DirectionOffset, rounded to the nearest of Doc.Directions equal steps. A perspective camera's yaw is that of its position relative to the node, and an orthographic camera's that of its view direction reversed; seen from straight above or below, the camera's up vector reversed decides. It returns 0 when the sheet has no directions or cam is nil.
func (s *Sprite3D) Direction(cam *scene3d.Camera) int {
	if s == nil || cam == nil || s.Doc.Directions < 2 {
		return 0
	}
	world := math3d.TransformIdentity()
	if s.Node != nil {
		world = s.Node.WorldTransform()
	}
	toCam := cam.Forward().Neg()
	if cam.Projection.Kind != scene3d.ProjectionOrthographic {
		toCam = cam.Pos.Sub(world.Pos)
	}
	inv := world.Rot
	if inv.LenSq() > 1e-12 {
		inv = inv.Norm().Conj()
	} else {
		inv = math3d.QuatIdentity()
	}
	v := inv.RotateVec3(toCam)
	if v.X*v.X+v.Z*v.Z <= 1e-12*max(v.LenSq(), 1e-12) {
		v = inv.RotateVec3(cam.Up().Neg())
		if v.X*v.X+v.Z*v.Z <= 1e-12 {
			return 0
		}
	}
	n := s.Doc.Directions
	yaw := math.Atan2(float64(v.X), float64(v.Z)) - float64(s.Doc.DirectionOffset)
	d := int(math.Floor(yaw/(2*math.Pi/float64(n)) + 0.5))
	if d %= n; d < 0 {
		d += n
	}
	return d
}

// Value returns the render3d label Renderer lays out for l now: at its node's world transform, its size and box height scaled by the node's Y scale and its box width by its X scale, wrapped, aligned, spaced and shrunk to fit as Doc asks, in its object's tint, selfModulate, modulate and alpha. It reports false when l has no font or that color leaves it fully transparent.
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
	switch l.Doc.Align {
	case "left":
		lab.Options.Align = text.AlignLeft
	case "right":
		lab.Options.Align = text.AlignRight
	}
	if l.Doc.Width > 0 {
		lab.Options.MaxWidth = l.Doc.Width * absf(world.Scale.X)
	}
	if l.Doc.Fit == "shrink" {
		lab.Options.FitToBox = true
		lab.Options.MaxHeight = l.Doc.Height * absf(world.Scale.Y)
	}
	// text.SDFOptions.LineSpacing is extra space in ems on top of the font's line height, which lineSpacing multiplies.
	if m := l.Doc.LineSpacing; m > 0 && m != 1 && l.Font.Size > 0 {
		lab.Options.LineSpacing = (m - 1) * l.Font.LineHeight / l.Font.Size
	}
	return lab, true
}

// Value returns the render3d sprite Renderer draws for s now as seen from view direction 0, as ValueFor does with a nil camera.
func (s *Sprite3D) Value() (render3d.Sprite3D, bool) {
	return s.ValueFor(nil)
}

// ValueFor returns the render3d sprite Renderer draws for s now as cam sees it: at its node's world transform, showing the cell Cell gives for the view direction Direction picks for cam, flipped by its object's flipX and flipY and, for a direction Doc.Mirror reuses, flipped horizontally once more, in its object's tint, selfModulate, modulate and alpha. Texture is left nil, with TextureWidth and TextureHeight set from s.Texture instead. It reports false when s has no texture or that color leaves it fully transparent.
func (s *Sprite3D) ValueFor(cam *scene3d.Camera) (render3d.Sprite3D, bool) {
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
	dir := s.Direction(cam)
	if _, mirrored := s.band(dir); mirrored {
		flipH = !flipH
	}
	spr := render3d.Sprite3D{
		HFrames:     s.Doc.Frames[0],
		VFrames:     s.Doc.Frames[1],
		FrameIndex:  s.Cell(dir),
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
	b.built.Labels3D = append(b.built.Labels3D, &Label3D{Object: o.ID, Node: n, Rays: rayFlagsFromDoc(o), Doc: doc, Font: f})
	return nil
}

// sprite3D builds o's sprite3d record on node n.
func (b *builder) sprite3D(o *sceneformat.ObjectDoc, n *scene3d.Node) error {
	doc := *o.Sprite3D
	tex, err := b.fileTexture(doc.Texture, render3d.SamplerLinearClamp(), false, false)
	if err != nil {
		return &objectFieldError{field: "sprite3d", path: []string{"texture"}, err: fmt.Errorf("sprite3d texture %q: %w", doc.Texture, err)}
	}
	b.built.Sprites3D = append(b.built.Sprites3D, &Sprite3D{Object: o.ID, Node: n, Rays: rayFlagsFromDoc(o), Doc: doc, Texture: tex})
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

package sprite

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"image"
	"math"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo/core"
)

// Atlas is an image that packs many pictures, and the frames that say where each one is.
//
// LoadAtlas reads the JSON a sprite packer exports with the image. A game can also write the table by hand as an Atlas literal.
type Atlas struct {
	// Image is the packed image, which sprites draw parts of.
	Image core.ImageSource
	// PageWidth and PageHeight are the packed image's pixel dimensions from meta.size, or 0 when the export omits them.
	PageWidth, PageHeight int
	// Frames are the atlas's pictures by name.
	Frames map[string]Frame
	// Animations are the atlas's animations by name: an Aseprite export's frame tags. Copy one to play it.
	Animations map[string]Animation
	// Slices are the atlas's nine-slice insets by name: an Aseprite export's nine-slice entries in meta.slices.
	Slices map[string]Insets

	// decoded caches Image.Data decoded into premultiplied RGBA for per-sprite effects.
	decoded    *image.RGBA
	decodedSrc []byte
	decodedVer uint64

	// refreshImage, when set by DynamicAtlas, keeps Image synchronized with the page's retained OffscreenImage
	// without referencing (*core.OffscreenImage).Source from Batch.Draw when DynamicAtlas is unused.
	refreshImage func() core.ImageSource
}

// imageSource returns a's current ImageSource, refreshing it from a's retained
// offscreen page when a is backed by a DynamicAtlas.
func (a *Atlas) imageSource() core.ImageSource {
	if a.refreshImage != nil {
		src := a.refreshImage()
		a.Image = src
		return src
	}
	return a.Image
}

// Frame is one picture in an atlas: a part of its image, which a packer may have trimmed of the transparent border the picture had.
type Frame struct {
	// Name is the frame's name in the atlas.
	Name string
	// X, Y, W and H are the part of the atlas's image the frame draws, in the image's points: W wide and H high from X, Y, or H wide and W high for a Rotated frame.
	X, Y, W, H float32
	// OffsetX and OffsetY are where that part sits in the untrimmed picture, 0 for a frame packed untrimmed.
	OffsetX, OffsetY float32
	// Width and Height are the untrimmed picture's size, which sprites place and flip the frame in: W and H for a frame packed untrimmed.
	Width, Height float32
	// PivotX and PivotY are the frame's pivot in the untrimmed picture, in points from its top left: TexturePacker's per-frame pivot, or 0 when the export gives none. NewSprite puts the sprite's origin here.
	PivotX, PivotY float32
	// Shapes are the frame's convex collision polygons in untrimmed frame points from the top left, wound clockwise on screen (positive signed area in Y-down space), each with 3 to MaxShapeVertices vertices; LoadAtlas refuses a shape CheckShape refuses.
	Shapes [][]math2d.Vec2
	// Points are the frame's named image points (such as "muzzle", "hand", or "feet") in untrimmed frame points from the top left.
	Points map[string]math2d.Vec2
	// FlipX and FlipY draw the stored picture mirrored left to right and top to bottom, so a frame can reuse another's pixels, such as a west-facing frame that shares an east-facing one's rectangle. Every other field describes the stored, unmirrored picture: a sprite mirrors the pivot, the shapes, the points and its own origin with the picture, which is the same as mirroring the whole frame about the sprite's origin. A sprite's own FlipX and FlipY mirror on top, so setting one on a flipped frame draws it unmirrored.
	FlipX, FlipY bool
	// Rotated says the packer stored the picture turned a quarter turn clockwise to fit it in, as TexturePacker does: its part of the image is H points wide and W high from X, Y, the picture's top left at that part's top right, and sprites turn it back as they draw it. W, H and every other field describe the upright picture.
	Rotated bool
	// Mesh, when not nil, is the outline a polygon packer cut the picture to. Sprites then draw only its triangles, so the rest of the frame's rectangle, which in a polygon-packed image may hold parts of neighbouring frames, never shows. Copies of the frame share it, so treat it as read-only.
	Mesh *FrameMesh
}

// FrameMesh is the triangle mesh a polygon packer (TexturePacker's Polygon algorithm) cuts a frame's picture to.
type FrameMesh struct {
	// Vertices are the mesh's corners in untrimmed frame points from the top left, as the frame's Shapes and Points are.
	Vertices []math2d.Vec2
	// UV are where each vertex is in the atlas's image, in its points; a rotated frame's UV point into its turned part of the image.
	UV []math2d.Vec2
	// Triangles are the mesh's triangles as indices into Vertices and UV.
	Triangles [][3]int
}

// Point returns the named image point in untrimmed frame coordinates, or false when the frame has no point with that name.
func (f Frame) Point(name string) (math2d.Vec2, bool) {
	if f.Points == nil {
		return math2d.Vec2{}, false
	}
	p, ok := f.Points[name]
	return p, ok
}

// Rect returns the part of the atlas image the frame draws: W wide and H high, or H wide and W high for a Rotated frame.
func (f Frame) Rect() math2d.Rect {
	if f.Rotated {
		return math2d.Rect{X: f.X, Y: f.Y, W: f.H, H: f.W}
	}
	return math2d.Rect{X: f.X, Y: f.Y, W: f.W, H: f.H}
}

// Offset returns the trimmed frame's offset inside the untrimmed picture.
func (f Frame) Offset() math2d.Vec2 {
	return math2d.Vec2{X: f.OffsetX, Y: f.OffsetY}
}

// Size returns the untrimmed picture's size.
func (f Frame) Size() math2d.Vec2 {
	return math2d.Vec2{X: f.Width, Y: f.Height}
}

// SubRect returns a sub-frame cropped to the rectangle (x, y, w, h) in f's untrimmed coordinate space
// ([0, Width] × [0, Height], or [0, W] × [0, H] when Width and Height are both 0).
//
// The requested rectangle is clamped to the untrimmed bounds and intersected with f's trimmed pixel
// rectangle ([OffsetX, OffsetX+W] × [OffsetY, OffsetY+H]), adjusting X, Y, W, H, OffsetX, OffsetY,
// Width, and Height accordingly while preserving Name, FlipX, FlipY, and Rotated; a Rotated frame's X and Y
// point at the sub-rectangle's turned part of the image, and a Mesh is clipped to the sub-rectangle. Non-finite
// inputs, non-positive dimensions, or sub-rectangles completely outside the untrimmed bounds return an empty
// frame (W=0, H=0, Width=0, Height=0). A clamped sub-rectangle that lies wholly within the transparent trimmed
// margin, or outside every triangle of a Mesh, returns W=0, H=0 with the clamped Width and Height.
func (f Frame) SubRect(x, y, w, h float32) Frame {
	if !finite(x) || !finite(y) || !finite(w) || !finite(h) || !(w > 0) || !(h > 0) {
		return Frame{}
	}
	if !finite(f.X) || !finite(f.Y) || !finite(f.W) || !finite(f.H) || !finite(f.OffsetX) || !finite(f.OffsetY) || !finite(f.Width) || !finite(f.Height) {
		return Frame{}
	}
	origW, origH := f.Width, f.Height
	if origW == 0 && origH == 0 {
		origW, origH = f.W, f.H
	}
	if !(origW > 0) || !(origH > 0) {
		return Frame{}
	}

	rx0 := math.Max(0, float64(x))
	ry0 := math.Max(0, float64(y))
	rx1 := math.Min(float64(origW), float64(x)+float64(w))
	ry1 := math.Min(float64(origH), float64(y)+float64(h))
	rw := float32(rx1 - rx0)
	rh := float32(ry1 - ry0)
	if !(rw > 0) || !(rh > 0) {
		return Frame{}
	}

	out := Frame{
		Name:   f.Name,
		Width:  rw,
		Height: rh,
		FlipX:  f.FlipX,
		FlipY:  f.FlipY,
	}
	if !(f.W > 0) || !(f.H > 0) {
		return out
	}

	trimX0 := float64(f.OffsetX)
	trimY0 := float64(f.OffsetY)
	trimX1 := trimX0 + float64(f.W)
	trimY1 := trimY0 + float64(f.H)

	px0 := math.Max(rx0, trimX0)
	py0 := math.Max(ry0, trimY0)
	px1 := math.Min(rx1, trimX1)
	py1 := math.Min(ry1, trimY1)
	pw := float32(px1 - px0)
	ph := float32(py1 - py0)
	if !(pw > 0) || !(ph > 0) {
		return out
	}

	var mesh *FrameMesh
	if f.Mesh != nil {
		if mesh = f.Mesh.clip(rx0, ry0, rx1, ry1); mesh == nil {
			return out
		}
	}
	if f.Rotated {
		// The stored part holds the picture turned a quarter turn clockwise: upright columns are its rows from the top, and upright rows its columns from the right.
		out.X = float32(float64(f.X) + float64(f.H) - (py1 - trimY0))
		out.Y = float32(float64(f.Y) + (px0 - trimX0))
		out.Rotated = true
	} else {
		out.X = float32(float64(f.X) + (px0 - trimX0))
		out.Y = float32(float64(f.Y) + (py0 - trimY0))
	}
	out.W = pw
	out.H = ph
	out.OffsetX = float32(px0 - rx0)
	out.OffsetY = float32(py0 - ry0)
	out.Mesh = mesh
	return out
}

// clip returns the part of m inside the rectangle x0, y0, x1, y1 of its vertex space, moved so that the rectangle's top left is the origin, or nil when no triangle reaches into it. A cut triangle's new corners take UVs interpolated along its edges, and it is split into a fan of triangles.
func (m *FrameMesh) clip(x0, y0, x1, y1 float64) *FrameMesh {
	type corner struct{ x, y, u, v float64 }
	// inside returns how far c is inside edge e of the rectangle: left, right, top, then bottom.
	inside := func(c corner, e int) float64 {
		switch e {
		case 0:
			return c.x - x0
		case 1:
			return x1 - c.x
		case 2:
			return c.y - y0
		default:
			return y1 - c.y
		}
	}
	out := &FrameMesh{}
	n := min(len(m.Vertices), len(m.UV))
	// A triangle cut by four edges has at most seven corners.
	var bufA, bufB [7]corner
	for _, t := range m.Triangles {
		if uint(t[0]) >= uint(n) || uint(t[1]) >= uint(n) || uint(t[2]) >= uint(n) {
			continue
		}
		poly, spare := bufA[:0], bufB[:0]
		for _, i := range t {
			poly = append(poly, corner{float64(m.Vertices[i].X), float64(m.Vertices[i].Y), float64(m.UV[i].X), float64(m.UV[i].Y)})
		}
		for e := 0; e < 4 && len(poly) >= 3; e++ {
			next := spare[:0]
			for k, p := range poly {
				q := poly[(k+1)%len(poly)]
				dp, dq := inside(p, e), inside(q, e)
				if dp >= 0 {
					next = append(next, p)
				}
				if (dp >= 0) != (dq >= 0) {
					s := dp / (dp - dq)
					next = append(next, corner{p.x + s*(q.x-p.x), p.y + s*(q.y-p.y), p.u + s*(q.u-p.u), p.v + s*(q.v-p.v)})
				}
			}
			poly, spare = next, poly[:0]
		}
		if len(poly) < 3 {
			continue
		}
		base := len(out.Vertices)
		for _, c := range poly {
			out.Vertices = append(out.Vertices, math2d.Vec2{X: float32(c.x - x0), Y: float32(c.y - y0)})
			out.UV = append(out.UV, math2d.Vec2{X: float32(c.u), Y: float32(c.v)})
		}
		for k := 1; k+1 < len(poly); k++ {
			out.Triangles = append(out.Triangles, [3]int{base, base + k, base + k + 1})
		}
	}
	if len(out.Triangles) == 0 {
		return nil
	}
	return out
}

// LoadAtlas reads the JSON atlas data that TexturePacker ("JSON (Hash)" and "JSON (Array)") or Aseprite (json-hash and json-array) exports for img, the image it packed.
//
// Its rectangles are in the image's pixels, which it divides by the export's meta.scale, so img measures its points as a 1x image does. TexturePacker's per-frame pivot, or the anchor free-tex-packer and Pixi.js write in its place, becomes the frame's PivotX and PivotY, in points of the untrimmed picture, and a frame's flipX and flipY become its FlipX and FlipY. A frame the packer rotated, which TexturePacker stores turned a quarter turn clockwise, becomes a Rotated frame, and the vertices, verticesUV and triangles of TexturePacker's Polygon algorithm become its Mesh. Aseprite's frame tags become Animations, each frame for the duration the export gives it, in the tag's direction, looping unless the tag has a repeat count; nine-slice entries in meta.slices become Slices. It refuses a frame's collision shape that CheckShape refuses, such as a concave polygon or one of more than MaxShapeVertices vertices, naming the frame and the shape's index.
//
// Its errors are *loaderr.Error values that give the line and field of the problem and how to fix it; a caller that read data from a file names it with loaderr.WithFile.
func LoadAtlas(img core.ImageSource, data []byte) (*Atlas, error) {
	a, err := loadAtlas(img, data)
	return a, loaderr.LocateJSON(err, "", data, "export the atlas again from TexturePacker (JSON Hash or Array) or Aseprite (json-hash or json-array)")
}

func loadAtlas(img core.ImageSource, data []byte) (*Atlas, error) {
	var file struct {
		Frames json.RawMessage `json:"frames"`
		Meta   struct {
			Scale json.RawMessage `json:"scale"`
			Size  struct {
				W int `json:"w"`
				H int `json:"h"`
			} `json:"size"`
			FrameTags []struct {
				Name      string          `json:"name"`
				From      int             `json:"from"`
				To        int             `json:"to"`
				Direction string          `json:"direction"`
				Repeat    json.RawMessage `json:"repeat"`
			} `json:"frameTags"`
			Slices []struct {
				Name string `json:"name"`
				Keys []struct {
					Frame  int    `json:"frame"`
					Bounds rect   `json:"bounds"`
					Center *rect  `json:"center"`
					Pivot  *point `json:"pivot"`
				} `json:"keys"`
			} `json:"slices"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, err
	}
	frames, byName, err := atlasFrames(file.Frames)
	if err != nil {
		return nil, err
	}
	scale := float32(1)
	if len(file.Meta.Scale) > 0 {
		s, err := looseNumber(file.Meta.Scale)
		if err != nil || math.IsNaN(s) || math.IsInf(s, 0) || s <= 0 {
			return nil, loaderr.Errorf("meta.scale", `write the scale as a number above 0, such as 1 or "0.5"`, "meta.scale %s is not a positive number", file.Meta.Scale)
		}
		scale = float32(s)
	}

	a := &Atlas{Image: img, PageWidth: file.Meta.Size.W, PageHeight: file.Meta.Size.H, Frames: make(map[string]Frame, len(frames))}
	var ordered []Frame
	needOrdered := len(file.Meta.Slices) > 0 || len(file.Meta.FrameTags) > 0
	if needOrdered {
		ordered = make([]Frame, len(frames))
	}
	for i, f := range frames {
		if _, ok := a.Frames[f.Name]; ok {
			return nil, loaderr.Errorf(framePath(frames, i, byName), "give each frame a unique name; packers name frames after their image files", "two frames are named %q", f.Name)
		}
		fr := Frame{
			Name: f.Name,
			X:    f.Frame.X / scale, Y: f.Frame.Y / scale, W: f.Frame.W / scale, H: f.Frame.H / scale,
			Width: f.Frame.W / scale, Height: f.Frame.H / scale,
			FlipX: f.FlipX, FlipY: f.FlipY,
			Rotated: f.Rotated,
		}
		if f.Trimmed {
			fr.OffsetX, fr.OffsetY = f.SpriteSourceSize.X/scale, f.SpriteSourceSize.Y/scale
			fr.Width, fr.Height = f.SourceSize.W/scale, f.SourceSize.H/scale
		}
		if pivot := cmp.Or(f.Pivot, f.Anchor); pivot != nil {
			fr.PivotX, fr.PivotY = pivot.X*fr.Width, pivot.Y*fr.Height
		}
		if len(f.Shapes) > 0 {
			fr.Shapes = make([][]math2d.Vec2, len(f.Shapes))
			for si, poly := range f.Shapes {
				if len(poly) < 3 {
					return nil, loaderr.Errorf(loaderr.Join(framePath(frames, i, byName), loaderr.Path("shapes", si)), "give each collision polygon at least 3 vertices", "frame %q shape %d has %d vertices", f.Name, si, len(poly))
				}
				pts := make([]math2d.Vec2, len(poly))
				for vi, p := range poly {
					if !finite(p.X) || !finite(p.Y) {
						return nil, loaderr.Errorf(loaderr.Join(framePath(frames, i, byName), loaderr.Path("shapes", si, vi)), "write polygon vertices as finite numbers", "frame %q shape %d vertex %d is not finite", f.Name, si, vi)
					}
					pts[vi] = math2d.Vec2{X: p.X / scale, Y: p.Y / scale}
				}
				if issue := shapeProblem(pts); issue != nil {
					return nil, loaderr.Errorf(loaderr.Join(framePath(frames, i, byName), loaderr.Path("shapes", si)), issue.fix, "frame %q shape %d %s", f.Name, si, issue.msg)
				}
				fr.Shapes[si] = pts
			}
		}
		if len(f.Points) > 0 {
			fr.Points = make(map[string]math2d.Vec2, len(f.Points))
			for name, p := range f.Points {
				if name == "" {
					return nil, loaderr.Errorf(loaderr.Join(framePath(frames, i, byName), "points"), "give each named point a non-empty name", "frame %q has a point with an empty name", f.Name)
				}
				if !finite(p.X) || !finite(p.Y) {
					return nil, loaderr.Errorf(loaderr.Join(framePath(frames, i, byName), loaderr.Path("points", name)), "write point coordinates as finite numbers", "frame %q point %q is not finite", f.Name, name)
				}
				fr.Points[name] = math2d.Vec2{X: p.X / scale, Y: p.Y / scale}
			}
		}
		mesh, err := frameMesh(&f, scale, framePath(frames, i, byName))
		if err != nil {
			return nil, err
		}
		fr.Mesh = mesh
		a.Frames[f.Name] = fr
		if needOrdered {
			ordered[i] = fr
		}
	}

	// Process Aseprite meta.slices before building Animations so AnimationFrame copies inherit slice pivot points.
	for si, sl := range file.Meta.Slices {
		if len(sl.Keys) == 0 {
			continue
		}
		if sl.Keys[0].Center != nil {
			b, c := sl.Keys[0].Bounds, sl.Keys[0].Center
			if c.X < 0 || c.Y < 0 || c.W < 0 || c.H < 0 || c.X+c.W > b.W || c.Y+c.H > b.H {
				return nil, loaderr.Errorf(loaderr.Path("meta", "slices", si, "keys", 0, "center"), "redraw the slice in Aseprite so its center lies inside its bounds", "slice %q center falls outside its bounds", sl.Name)
			}
			if a.Slices == nil {
				a.Slices = make(map[string]Insets)
			}
			a.Slices[sl.Name] = Insets{
				Left:   c.X / scale,
				Top:    c.Y / scale,
				Right:  (b.W - c.X - c.W) / scale,
				Bottom: (b.H - c.Y - c.H) / scale,
			}
		}
		if sl.Name == "" {
			continue
		}
		// Aseprite slice keys with a pivot define named image points from key.frame until the next key's frame.
		for ki, key := range sl.Keys {
			if key.Pivot == nil {
				continue
			}
			if key.Frame < 0 || key.Frame >= len(ordered) {
				return nil, loaderr.Errorf(loaderr.Path("meta", "slices", si, "keys", ki, "frame"), fmt.Sprintf("use a frame number with 0 <= frame < %d, the atlas's frame count", len(ordered)), "slice %q key %d names frame %d of %d", sl.Name, ki, key.Frame, len(ordered))
			}
			end := len(ordered)
			if ki+1 < len(sl.Keys) && sl.Keys[ki+1].Frame > key.Frame && sl.Keys[ki+1].Frame < end {
				end = sl.Keys[ki+1].Frame
			}
			pt := math2d.Vec2{
				X: (key.Bounds.X + key.Pivot.X) / scale,
				Y: (key.Bounds.Y + key.Pivot.Y) / scale,
			}
			for fi := key.Frame; fi < end; fi++ {
				if ordered[fi].Points == nil {
					ordered[fi].Points = make(map[string]math2d.Vec2)
				}
				if _, exists := ordered[fi].Points[sl.Name]; !exists {
					ordered[fi].Points[sl.Name] = pt
				}
				a.Frames[ordered[fi].Name] = ordered[fi]
			}
		}
	}

	if len(file.Meta.FrameTags) > 0 {
		a.Animations = make(map[string]Animation, len(file.Meta.FrameTags))
	}
	for ti, tag := range file.Meta.FrameTags {
		if tag.From < 0 || tag.To < tag.From || tag.To >= len(frames) {
			return nil, loaderr.Errorf(loaderr.Path("meta", "frameTags", ti), fmt.Sprintf("make from and to frame numbers with 0 <= from <= to < %d, the atlas's frame count", len(frames)), "tag %q runs from frame %d to %d of %d", tag.Name, tag.From, tag.To, len(frames))
		}
		repeat := 0
		if len(tag.Repeat) > 0 {
			r, err := looseNumber(tag.Repeat)
			if err != nil || math.IsNaN(r) || math.IsInf(r, 0) || r < 0 || r > 100000 || r != float64(int(r)) {
				return nil, loaderr.Errorf(loaderr.Path("meta", "frameTags", ti, "repeat"), "use a whole number of repeats from 0 (loop) to 100000", "tag %q repeats %s times", tag.Name, tag.Repeat)
			}
			repeat = int(r)
		}
		order, err := tagOrder(tag.From, tag.To, tag.Direction, repeat)
		if err != nil {
			return nil, &loaderr.Error{Field: loaderr.Path("meta", "frameTags", ti, "direction"), Problem: fmt.Sprintf("tag %q: %v", tag.Name, err), Expected: `"forward", "reverse", "pingpong" or "pingpong_reverse"`, Fix: "use one of Aseprite's tag directions", Err: err}
		}
		anim := Animation{Loop: repeat == 0, Frames: make([]AnimationFrame, len(order))}
		for i, n := range order {
			if frames[n].Duration <= 0 || int64(frames[n].Duration) > math.MaxInt64/int64(time.Millisecond) {
				return nil, loaderr.Errorf(loaderr.Join(framePath(frames, n, byName), "duration"), "give the frame a duration in milliseconds above 0, as Aseprite exports it", "tag %q: frame %q has no duration", tag.Name, frames[n].Name)
			}
			anim.Frames[i] = AnimationFrame{Frame: ordered[n], Duration: time.Duration(frames[n].Duration) * time.Millisecond}
		}
		a.Animations[tag.Name] = anim
	}
	return a, nil
}

// packedFrame is a frame as the JSON of TexturePacker and Aseprite writes it.
type packedFrame struct {
	Name             string `json:"filename"`
	Frame            rect   `json:"frame"`
	Rotated          bool   `json:"rotated"`
	Trimmed          bool   `json:"trimmed"`
	SpriteSourceSize rect   `json:"spriteSourceSize"`
	SourceSize       rect   `json:"sourceSize"`
	// Pivot is TexturePacker's, as a fraction of the untrimmed picture's size.
	Pivot *point `json:"pivot"`
	// Anchor is the same fraction as free-tex-packer and Pixi.js write it; Pivot wins when a frame has both.
	Anchor *point `json:"anchor"`
	// Duration is Aseprite's, in milliseconds.
	Duration int `json:"duration"`
	// Shapes are convex collision polygons in untrimmed frame pixels, written by game assets / game pack.
	Shapes [][]point `json:"shapes"`
	// Points are named image points in untrimmed frame pixels, written by game assets / game pack.
	Points map[string]point `json:"points"`
	// FlipX and FlipY say the frame draws its picture mirrored, the rest of the entry describing the stored, unmirrored picture, written by sprite bakers that render one side of a symmetric subject.
	FlipX bool `json:"flipX"`
	FlipY bool `json:"flipY"`
	// Vertices, VerticesUV and Triangles are the mesh of TexturePacker's Polygon algorithm: vertices in untrimmed frame pixels, the same vertices in the image's pixels, and triangles of vertex indices.
	Vertices   [][]float32 `json:"vertices"`
	VerticesUV [][]float32 `json:"verticesUV"`
	Triangles  [][]int     `json:"triangles"`
}

// frameMesh reads the polygon mesh of f, at path in the export, dividing its pixels by scale, or returns nil when f has none.
func frameMesh(f *packedFrame, scale float32, path string) (*FrameMesh, error) {
	if f.Vertices == nil && f.VerticesUV == nil && f.Triangles == nil {
		return nil, nil
	}
	const fix = "export the atlas again from TexturePacker with the Polygon algorithm, which writes vertices, verticesUV and triangles together"
	switch {
	case len(f.Vertices) < 3:
		return nil, loaderr.Errorf(loaderr.Join(path, "vertices"), fix, "frame %q has a mesh of %d vertices", f.Name, len(f.Vertices))
	case len(f.VerticesUV) != len(f.Vertices):
		return nil, loaderr.Errorf(loaderr.Join(path, "verticesUV"), fix, "frame %q has %d verticesUV for %d vertices", f.Name, len(f.VerticesUV), len(f.Vertices))
	case len(f.Triangles) == 0:
		return nil, loaderr.Errorf(loaderr.Join(path, "triangles"), fix, "frame %q has a mesh with no triangles", f.Name)
	}
	m := &FrameMesh{
		Vertices:  make([]math2d.Vec2, len(f.Vertices)),
		UV:        make([]math2d.Vec2, len(f.VerticesUV)),
		Triangles: make([][3]int, len(f.Triangles)),
	}
	read := func(field string, src [][]float32, dst []math2d.Vec2) error {
		for vi, p := range src {
			if len(p) != 2 || !finite(p[0]) || !finite(p[1]) {
				return loaderr.Errorf(loaderr.Join(path, field, vi), "write each vertex as a pair of finite numbers, [x, y]", "frame %q %s %d is not an [x, y] pair", f.Name, field, vi)
			}
			dst[vi] = math2d.Vec2{X: p[0] / scale, Y: p[1] / scale}
		}
		return nil
	}
	if err := read("vertices", f.Vertices, m.Vertices); err != nil {
		return nil, err
	}
	if err := read("verticesUV", f.VerticesUV, m.UV); err != nil {
		return nil, err
	}
	for ti, t := range f.Triangles {
		if len(t) != 3 {
			return nil, loaderr.Errorf(loaderr.Join(path, "triangles", ti), "write each triangle as three vertex indices, [a, b, c]", "frame %q triangle %d has %d indices", f.Name, ti, len(t))
		}
		for k, v := range t {
			if v < 0 || v >= len(f.Vertices) {
				return nil, loaderr.Errorf(loaderr.Join(path, "triangles", ti, k), fmt.Sprintf("use vertex indices with 0 <= index < %d, the frame's vertex count", len(f.Vertices)), "frame %q triangle %d names vertex %d of %d", f.Name, ti, v, len(f.Vertices))
			}
			m.Triangles[ti][k] = v
		}
	}
	return m, nil
}

// framePath is where frame i of frames is in the export, for errors: "frames[3]" in an array, `frames["hero.png"]` in an object of frames by name.
func framePath(frames []packedFrame, i int, byName bool) string {
	if byName {
		return loaderr.Path("frames", frames[i].Name)
	}
	return loaderr.Path("frames", i)
}

type rect struct {
	X, Y, W, H float32
}

type point struct {
	X, Y float32
}

// atlasFrames reads the frames of an export, an array of frames with a filename each or an object of frames by name, in the order the export lists them, which Aseprite's tags count frames in. It reports whether the export is an object of frames by name.
func atlasFrames(raw json.RawMessage) ([]packedFrame, bool, error) {
	const fixFrames = "export the atlas again; frames is an array of frames with a filename each (JSON Array) or an object of frames by name (JSON Hash)"
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return nil, false, loaderr.Errorf("", fixFrames, "no frames")
	}
	if raw[0] == '[' {
		var frames []packedFrame
		if err := json.Unmarshal(raw, &frames); err != nil {
			// The offsets are within frames, so name the field rather than pass the error through.
			return nil, false, loaderr.Errorf("frames", fixFrames, "%w", err)
		}
		for i := range frames {
			if frames[i].Name == "" {
				return nil, false, loaderr.Errorf(loaderr.Path("frames", i), `give the frame a "filename"`, "frame %d has no filename", i)
			}
		}
		return frames, false, nil
	}
	// A map would lose the order, so the object is read key by key.
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, false, loaderr.Errorf("frames", fixFrames, "frames are neither an array nor an object")
	}
	est := bytes.Count(raw, []byte(`"frame"`))
	if est < 4 {
		est = 4
	}
	frames := make([]packedFrame, 0, est)
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, false, loaderr.Errorf("frames", fixFrames, "%w", err)
		}
		// A JSON object's keys are strings, so Token returns one here.
		name, _ := t.(string)
		var f packedFrame
		if err := dec.Decode(&f); err != nil {
			return nil, false, loaderr.Errorf(loaderr.Path("frames", name), fixFrames, "%w", err)
		}
		f.Name = name
		frames = append(frames, f)
	}
	return frames, true, nil
}

// tagOrder returns the frames, from and to included, that an Aseprite tag plays, in order: once round for a tag that loops (repeat 0), or all of it for one that plays repeat times. A ping-pong tag counts each way through as a repeat, as Aseprite does, and never shows the frame it turns at twice in a row.
func tagOrder(from, to int, direction string, repeat int) ([]int, error) {
	var startDir, secondDir int
	pingPong := false
	switch direction {
	case "", "forward":
		startDir, secondDir = 1, 1
	case "reverse":
		startDir, secondDir = -1, -1
	case "pingpong":
		startDir, secondDir = 1, -1
		pingPong = true
	case "pingpong_reverse":
		startDir, secondDir = -1, 1
		pingPong = true
	default:
		return nil, fmt.Errorf("unknown direction %q", direction)
	}
	appendPass := func(dst []int, dir, skip, dropEnd int) []int {
		if dir > 0 {
			for n := from + skip; n <= to-dropEnd; n++ {
				dst = append(dst, n)
			}
		} else {
			for n := to - skip; n >= from+dropEnd; n-- {
				dst = append(dst, n)
			}
		}
		return dst
	}
	span := to - from + 1
	if repeat == 0 {
		if !pingPong || from == to {
			order := make([]int, 0, span)
			return appendPass(order, startDir, 0, 0), nil
		}
		// The way back leaves out both ends: the loop starts over on the first.
		order := make([]int, 0, span+max(0, span-2))
		order = appendPass(order, startDir, 0, 0)
		return appendPass(order, secondDir, 1, 1), nil
	}
	totalCap := span
	if repeat > 1 {
		if pingPong {
			if from < to {
				totalCap += (repeat - 1) * (span - 1)
			}
		} else {
			totalCap *= repeat
		}
	}
	order := make([]int, 0, totalCap)
	order = appendPass(order, startDir, 0, 0)
	for i := 1; i < repeat; i++ {
		if pingPong {
			if from < to {
				dir := startDir
				if i%2 == 1 {
					dir = secondDir
				}
				order = appendPass(order, dir, 1, 0)
			}
		} else {
			order = appendPass(order, startDir, 0, 0)
		}
	}
	return order, nil
}

// looseNumber reads a number that an export may write as a JSON number or a string, as meta.scale and a tag's repeat are.
func looseNumber(raw json.RawMessage) (float64, error) {
	b := bytes.TrimSpace(raw)
	if len(b) >= 2 && b[0] == '"' && b[len(b)-1] == '"' {
		inner := b[1 : len(b)-1]
		if bytes.IndexByte(inner, '\\') < 0 {
			return strconv.ParseFloat(string(inner), 64)
		}
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return 0, err
		}
		return strconv.ParseFloat(s, 64)
	}
	if len(b) > 0 && (b[0] == '-' || (b[0] >= '0' && b[0] <= '9')) {
		if n, err := strconv.ParseFloat(string(b), 64); err == nil {
			return n, nil
		}
	}
	var n float64
	err := json.Unmarshal(b, &n)
	return n, err
}

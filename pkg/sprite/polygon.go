package sprite

import (
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo/core"
)

// Polygon draws a filled 2D polygon (convex, concave, or inverted) as a cached
// triangle mesh through Drawing.DrawVertices.
//
// It supports solid color fills (Color), per-vertex color gradients (VertexColors),
// and textured fills with either explicit per-vertex UVs (UV, in texture points) or
// derived UVs transformed by TextureOffset, TextureRotation, and TextureScale.
// Derived and repeating UVs are tiled cleanly across texture boundaries so repeating
// terrain fills render identically on every NSGo target.
//
// The mesh is rebuilt lazily only when points or styling fields change. When nothing
// changes, Vertices and Bounds allocate nothing and Draw submits the cached triangle
// list in one DrawVertices call.
type Polygon struct {
	// Points are the polygon outline vertices in drawing coordinates.
	Points []math2d.Vec2
	// Color fills the polygon (when Texture is empty) or tints Texture and VertexColors.
	// Zero draws opaque white.
	Color core.Color
	// VertexColors optionally sets a per-vertex color matching Points order.
	// When shorter than Points, the last entry repeats for remaining vertices.
	VertexColors []core.Color
	// Texture is an optional image mapped onto the polygon.
	Texture core.ImageSource
	// UV optionally specifies explicit texture coordinates (in image points) per vertex.
	// When nil or shorter than Points, UVs are derived from Points using TextureOffset,
	// TextureRotation, and TextureScale.
	UV []math2d.Vec2
	// TextureOffset shifts derived UVs in texture points.
	TextureOffset math2d.Vec2
	// TextureRotation rotates the texture clockwise in radians when deriving UVs.
	TextureRotation float32
	// TextureScale scales the texture in canvas points when deriving UVs (2 draws the
	// texture twice as large). Non-positive defaults to 1.
	TextureScale float32
	// Invert fills the region outside Points up to Points' bounding box expanded by
	// InvertBorder instead of filling the interior.
	Invert bool
	// InvertBorder is the padding around Points' bounding box when Invert is true.
	// Non-positive defaults to 100.
	InvertBorder float32

	cache polygonMeshCache
}

type polygonMeshCache struct {
	valid           bool
	rebuilds        int
	points          []math2d.Vec2
	color           core.Color
	vertexColors    []core.Color
	tex             core.ImageSource
	uv              []math2d.Vec2
	textureOffset   math2d.Vec2
	textureRotation float32
	textureScale    float32
	invert          bool
	invertBorder    float32

	triScratch []int

	drawImg  core.ImageSource
	vertices []core.CanvasVertex
	bounds   core.Bounds
}

// Draw draws the polygon into d using Drawing.DrawVertices.
// A nil receiver, nil drawing, fewer than three points, or non-finite inputs draw nothing.
func (p *Polygon) Draw(d *core.Drawing) {
	if p == nil || d == nil {
		return
	}
	p.ensureMesh()
	if len(p.cache.vertices) < 3 {
		return
	}
	d.DrawVertices(p.cache.drawImg, p.cache.vertices)
}

// Vertices returns the cached triangle list for p, rebuilding only when inputs changed.
// The returned slice aliases the cache and must not be modified by the caller.
func (p *Polygon) Vertices() []core.CanvasVertex {
	if p == nil {
		return nil
	}
	p.ensureMesh()
	return p.cache.vertices
}

// Bounds returns the axis-aligned bounding box of p's cached triangle mesh.
func (p *Polygon) Bounds() core.Bounds {
	if p == nil {
		return core.Bounds{}
	}
	p.ensureMesh()
	return p.cache.bounds
}

func (p *Polygon) cacheMatches() bool {
	c := &p.cache
	return c.valid &&
		c.color == p.Color &&
		c.textureOffset == p.TextureOffset &&
		c.textureRotation == p.TextureRotation &&
		c.textureScale == p.TextureScale &&
		c.invert == p.Invert &&
		c.invertBorder == p.InvertBorder &&
		c.tex.Same(p.Texture) &&
		slices.Equal(c.points, p.Points) &&
		slices.Equal(c.vertexColors, p.VertexColors) &&
		slices.Equal(c.uv, p.UV)
}

func (p *Polygon) ensureMesh() {
	if p.cacheMatches() {
		return
	}
	p.rebuildMesh()
}

func (p *Polygon) rebuildMesh() {
	c := &p.cache
	c.rebuilds++
	c.vertices = c.vertices[:0]
	c.bounds = core.Bounds{}
	if len(p.Points) > maxMeshPoints || len(p.VertexColors) > maxMeshPoints || len(p.UV) > maxMeshPoints {
		c.valid = false
		return
	}
	c.points = append(c.points[:0], p.Points...)
	c.color = p.Color
	c.vertexColors = append(c.vertexColors[:0], p.VertexColors...)
	c.tex = p.Texture
	c.uv = append(c.uv[:0], p.UV...)
	c.textureOffset = p.TextureOffset
	c.textureRotation = p.TextureRotation
	c.textureScale = p.TextureScale
	c.invert = p.Invert
	c.invertBorder = p.InvertBorder
	c.valid = true

	if len(p.Points) < 3 {
		return
	}
	for _, pt := range p.Points {
		if !finite(pt.X) || !finite(pt.Y) {
			return
		}
	}
	if !finite(p.TextureOffset.X) || !finite(p.TextureOffset.Y) || !finite(p.TextureRotation) || !finite(p.TextureScale) {
		return
	}

	useTex := !p.Texture.Empty()
	var texW, texH float32 = 1, 1
	hasTexSize := false
	if useTex {
		c.drawImg = p.Texture
		if tw, th, ok := meshTextureSize(p.Texture); ok {
			texW, texH = tw, th
			hasTexSize = true
		}
	} else {
		c.drawImg = whiteMeshTexture()
	}

	scale := float64(p.TextureScale)
	if !(scale > 0) || math.IsInf(scale, 0) {
		scale = 1
	}
	invScale := 1.0 / scale
	// Rotate by -TextureRotation so positive TextureRotation turns the texture clockwise on screen.
	sinR, cosR := math.Sincos(-float64(p.TextureRotation))
	offX, offY := float64(p.TextureOffset.X), float64(p.TextureOffset.Y)

	explicitUV := useTex && len(p.UV) >= len(p.Points)
	if explicitUV {
		for i := range p.Points {
			if !finite(p.UV[i].X) || !finite(p.UV[i].Y) {
				return
			}
		}
	}

	deriveUV := func(pt math2d.Vec2) math2d.Vec2 {
		if !useTex {
			return math2d.Vec2{X: 0.5, Y: 0.5}
		}
		x := float64(pt.X)
		y := float64(pt.Y)
		rx := float64(x*cosR) - float64(y*sinR)
		ry := float64(x*sinR) + float64(y*cosR)
		u := float32(float64(rx*invScale) + offX)
		v := float32(float64(ry*invScale) + offY)
		if !finite(u) {
			u = 0
		}
		if !finite(v) {
			v = 0
		}
		return math2d.Vec2{X: u, Y: v}
	}

	baseColor := normalizeVertexColor(p.Color)
	vertexColorAt := func(origIdx int) core.Color {
		if origIdx < 0 || len(p.VertexColors) == 0 {
			return baseColor
		}
		idx := origIdx
		if idx >= len(p.VertexColors) {
			idx = len(p.VertexColors) - 1
		}
		return multiplyMeshColor(normalizeVertexColor(p.VertexColors[idx]), p.Color)
	}

	var ringPts []math2d.Vec2
	var origMap []int
	if p.Invert {
		ringPts, origMap = buildInvertedRing(p.Points, p.InvertBorder)
		if len(ringPts) < 3 {
			return
		}
	} else {
		ringPts = p.Points
	}

	tris := triangulatePolygon(ringPts, c.triScratch)
	c.triScratch = tris
	if len(tris) < 3 {
		return
	}

	verts := c.vertices[:0]
	for i := 0; i+2 < len(tris) && len(verts) < maxMeshVertices; i += 3 {
		var pv [3]polyVert
		for k := 0; k < 3; k++ {
			ri := tris[i+k]
			pt := ringPts[ri]
			origIdx := ri
			if origMap != nil {
				origIdx = origMap[ri]
			}
			var uv math2d.Vec2
			if explicitUV && origIdx >= 0 {
				uv = p.UV[origIdx]
			} else {
				uv = deriveUV(pt)
			}
			pv[k] = makePolyVert(pt, uv, vertexColorAt(origIdx))
		}
		if useTex && hasTexSize {
			verts = appendTiledTriangle(verts, pv[0], pv[1], pv[2], texW, texH, maxMeshVertices)
		} else {
			if len(verts)+3 > maxMeshVertices {
				break
			}
			verts = append(verts,
				pv[0].toCanvasVertex(0, 0),
				pv[1].toCanvasVertex(0, 0),
				pv[2].toCanvasVertex(0, 0),
			)
		}
	}

	c.vertices = verts
	c.bounds = meshBounds(verts)
}

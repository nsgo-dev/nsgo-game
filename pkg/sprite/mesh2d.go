package sprite

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo/core"
)

// Mesh2D draws a deformable indexed 2D triangle mesh in one Drawing.DrawVertices call.
//
// Vertices are local 2D positions, UVs are normalized texture coordinates in [0, 1] × [0, 1]
// (scaled by the texture's point dimensions when submitting to DrawVertices), Colors are
// optional per-vertex multipliers, and Indices are triangle index triples into Vertices.
// Callers may mutate Vertices, UVs, or Colors in place every frame: Mesh2D reuses an internal
// []core.CanvasVertex scratch buffer so steady-state draws perform zero heap allocations.
//
// Its zero value draws nothing (ScaleX, ScaleY, and Alpha are 0). Start with NewMesh2D for
// unit scale and full opacity.
type Mesh2D struct {
	// Vertices are the local 2D vertex positions of the mesh.
	Vertices []math2d.Vec2
	// UVs are optional normalized texture coordinates in [0, 1] × [0, 1] matching Vertices order.
	UVs []math2d.Vec2
	// Colors are optional per-vertex colors matching Vertices order. Empty leaves vertices opaque white.
	Colors []core.Color
	// Indices are triangle index triples into Vertices. Trailing indices past a multiple of 3
	// and triangles referencing out-of-range vertices are ignored.
	Indices []uint16
	// Texture is the optional image sampled by UVs. Empty draws untextured vertex colors through an internal 1x1 white texture.
	Texture core.ImageSource
	// X and Y place the mesh's origin in drawing coordinates.
	X, Y float32
	// OriginX and OriginY are the local pivot placed at (X, Y) about which Rotation and Scale apply.
	OriginX, OriginY float32
	// Rotation turns the mesh clockwise in radians about its origin.
	Rotation float32
	// ScaleX and ScaleY scale the mesh about its origin; negative values mirror, 0 draws nothing.
	ScaleX, ScaleY float32
	// Alpha is the mesh opacity in [0, 1]; <= 0 or non-finite draws nothing.
	Alpha float32
	// Tint multiplies texture and vertex colors before compositing; zero and opaque white leave colors unchanged,
	// and any other tint with alpha 0 draws nothing.
	Tint core.Color
	// Blend selects how the mesh composites with existing pixels; zero is CompositeSourceOver.
	Blend core.CompositeOp
	// Mask, if set, clips the mesh to a shape in drawing coordinates before drawing.
	Mask *Mask
	// Z orders the mesh alongside Sprite values.
	Z int

	scratch []core.CanvasVertex
}

// NewMesh2D returns a Mesh2D referencing vertices, uvs, and indices directly at unit scale and full opacity.
func NewMesh2D(vertices, uvs []math2d.Vec2, indices []uint16) *Mesh2D {
	return &Mesh2D{
		Vertices: vertices,
		UVs:      uvs,
		Indices:  indices,
		ScaleX:   1,
		ScaleY:   1,
		Alpha:    1,
	}
}

// Pos returns m's position (X, Y) in drawing coordinates.
func (m *Mesh2D) Pos() math2d.Vec2 {
	if m == nil {
		return math2d.Vec2{}
	}
	return math2d.Vec2{X: m.X, Y: m.Y}
}

// Origin returns m's local pivot (OriginX, OriginY).
func (m *Mesh2D) Origin() math2d.Vec2 {
	if m == nil {
		return math2d.Vec2{}
	}
	return math2d.Vec2{X: m.OriginX, Y: m.OriginY}
}

// Scale returns m's scale (ScaleX, ScaleY).
func (m *Mesh2D) Scale() math2d.Vec2 {
	if m == nil {
		return math2d.Vec2{}
	}
	return math2d.Vec2{X: m.ScaleX, Y: m.ScaleY}
}

// Transform returns the 2D affine matrix mapping local mesh coordinates to drawing coordinates.
func (m *Mesh2D) Transform() math2d.Affine {
	if m == nil {
		return math2d.Identity()
	}
	return meshAffine(m.X, m.Y, m.OriginX, m.OriginY, m.Rotation, m.ScaleX, m.ScaleY)
}

func meshAffine(x, y, ox, oy, rot, sx, sy float32) math2d.Affine {
	if rot == 0 {
		if ox == 0 && oy == 0 {
			return math2d.Affine{A: sx, D: sy, Tx: x, Ty: y}
		}
		return math2d.Affine{
			A:  sx,
			D:  sy,
			Tx: sx*(-ox) + x,
			Ty: sy*(-oy) + y,
		}
	}
	sn, cs := math.Sincos(float64(rot))
	a := float32(cs * float64(sx))
	b := float32(sn * float64(sx))
	c := float32(-sn * float64(sy))
	d := float32(cs * float64(sy))
	return math2d.Affine{
		A:  a,
		B:  b,
		C:  c,
		D:  d,
		Tx: a*(-ox) + c*(-oy) + x,
		Ty: b*(-ox) + d*(-oy) + y,
	}
}

func meshTransformFinite(x, y, ox, oy, rot, sx, sy float32) bool {
	if !finite(x) || !finite(y) || !finite(ox) || !finite(oy) || !finite(rot) || !finite(sx) || !finite(sy) {
		return false
	}
	mat := meshAffine(x, y, ox, oy, rot, sx, sy)
	return finite(mat.A) && finite(mat.B) && finite(mat.C) && finite(mat.D) && finite(mat.Tx) && finite(mat.Ty)
}

func (m *Mesh2D) hidden() bool {
	if m == nil || len(m.Vertices) == 0 || len(m.Indices) < 3 {
		return true
	}
	if !(m.Alpha > 0) || !finite(m.Alpha) || m.ScaleX == 0 || m.ScaleY == 0 {
		return true
	}
	if !meshTransformFinite(m.X, m.Y, m.OriginX, m.OriginY, m.Rotation, m.ScaleX, m.ScaleY) {
		return true
	}
	if m.Tint != 0 && m.Tint != untinted && m.Tint&0xff == 0 {
		return true
	}
	if m.Mask != nil && m.Mask.state() == maskEmpty {
		return true
	}
	return false
}

// Draw submits m's triangles to d in one Drawing.DrawVertices call, reusing m's internal
// vertex buffer so mutating Vertices in place performs zero steady-state allocations.
func (m *Mesh2D) Draw(d *core.Drawing) {
	if d == nil || m.hidden() {
		return
	}

	useTex := !m.Texture.Empty()
	var drawImg core.ImageSource
	var texW, texH float32 = 1, 1
	if useTex {
		drawImg = m.Texture
		if tw, th, ok := meshTextureSize(m.Texture); ok {
			texW, texH = tw, th
		}
	} else {
		drawImg = whiteMeshTexture()
	}

	tinted := m.Tint != 0 && m.Tint != untinted
	hasColors := len(m.Colors) > 0
	hasUVs := useTex && len(m.UVs) > 0
	nVerts := len(m.Vertices)

	triCount := len(m.Indices) / 3
	if triCount > maxMeshTriangles {
		triCount = maxMeshTriangles
	}
	need := triCount * 3
	if cap(m.scratch) < need {
		m.scratch = make([]core.CanvasVertex, 0, need)
	}
	buf := m.scratch[:0]

	vertexColor := func(idx int) core.Color {
		var c core.Color
		if hasColors && idx < len(m.Colors) {
			c = normalizeVertexColor(m.Colors[idx])
		} else {
			c = untinted
		}
		if tinted {
			return multiplyMeshColor(c, m.Tint)
		}
		return c
	}

	makeCV := func(idx int) (core.CanvasVertex, bool) {
		pos := m.Vertices[idx]
		if !finite(pos.X) || !finite(pos.Y) {
			return core.CanvasVertex{}, false
		}
		var u, v float32 = 0.5, 0.5
		if useTex {
			if hasUVs && idx < len(m.UVs) {
				uv := m.UVs[idx]
				if !finite(uv.X) || !finite(uv.Y) {
					return core.CanvasVertex{}, false
				}
				u = uv.X * texW
				v = uv.Y * texH
				if !finite(u) || !finite(v) {
					return core.CanvasVertex{}, false
				}
			} else {
				u, v = 0, 0
			}
		}
		return core.CanvasVertex{
			Position: core.Point{X: core.Points(pos.X), Y: core.Points(pos.Y)},
			TexCoord: core.Point{X: core.Points(u), Y: core.Points(v)},
			Color:    vertexColor(idx),
		}, true
	}

	for t := 0; t < triCount; t++ {
		i0 := int(m.Indices[t*3])
		i1 := int(m.Indices[t*3+1])
		i2 := int(m.Indices[t*3+2])
		if i0 >= nVerts || i1 >= nVerts || i2 >= nVerts {
			continue
		}
		v0, ok0 := makeCV(i0)
		if !ok0 {
			continue
		}
		v1, ok1 := makeCV(i1)
		if !ok1 {
			continue
		}
		v2, ok2 := makeCV(i2)
		if !ok2 {
			continue
		}
		buf = append(buf, v0, v1, v2)
	}
	m.scratch = buf
	if len(buf) < 3 {
		return
	}

	submitMeshVertices(d, drawImg, buf, m.Transform(), m.Alpha, m.Blend, m.Mask)
}

func submitMeshVertices(d *core.Drawing, img core.ImageSource, verts []core.CanvasVertex, mat math2d.Affine, alpha float32, blend core.CompositeOp, mask *Mask) {
	masked := mask != nil && mask.state() == maskActive
	blended := blend != core.CompositeSourceOver
	faded := alpha < 1
	identity := mat.A == 1 && mat.B == 0 && mat.C == 0 && mat.D == 1 && mat.Tx == 0 && mat.Ty == 0

	if masked && mask.needsOffscreen() {
		outerSaved := blended || faded
		if outerSaved {
			d.Save()
			if blended {
				d.SetComposite(blend)
			}
			if faded {
				d.SetAlpha(alpha)
			}
		}
		mask.drawOffscreen(d, func(md *core.Drawing) {
			if !identity {
				md.Save()
				md.Transform(mat.A, mat.B, mat.C, mat.D, mat.Tx, mat.Ty)
			}
			md.DrawVertices(img, verts)
			if !identity {
				md.Restore()
			}
		})
		if outerSaved {
			d.Restore()
		}
		return
	}

	saved := masked || blended || faded || !identity
	if saved {
		d.Save()
	}
	if masked {
		mask.clip(d)
	}
	if blended {
		d.SetComposite(blend)
	}
	if faded {
		d.SetAlpha(alpha)
	}
	if !identity {
		d.Transform(mat.A, mat.B, mat.C, mat.D, mat.Tx, mat.Ty)
	}
	d.DrawVertices(img, verts)
	if saved {
		d.Restore()
	}
}

// Bounds returns the axis-aligned bounding rectangle of m's valid indexed triangles
// in drawing coordinates, or the zero Rect when m is empty or has a non-finite or zero-scale transform.
func (m *Mesh2D) Bounds() math2d.Rect {
	if m == nil || len(m.Vertices) == 0 || len(m.Indices) < 3 || m.ScaleX == 0 || m.ScaleY == 0 {
		return math2d.Rect{}
	}
	if !meshTransformFinite(m.X, m.Y, m.OriginX, m.OriginY, m.Rotation, m.ScaleX, m.ScaleY) {
		return math2d.Rect{}
	}
	mat := m.Transform()
	nVerts := len(m.Vertices)
	triCount := min(len(m.Indices)/3, maxMeshTriangles)
	var minX, minY, maxX, maxY float64
	have := false
	for t := 0; t < triCount; t++ {
		i0 := int(m.Indices[t*3])
		i1 := int(m.Indices[t*3+1])
		i2 := int(m.Indices[t*3+2])
		if i0 >= nVerts || i1 >= nVerts || i2 >= nVerts {
			continue
		}
		p0, p1, p2 := m.Vertices[i0], m.Vertices[i1], m.Vertices[i2]
		if !finite(p0.X) || !finite(p0.Y) || !finite(p1.X) || !finite(p1.Y) || !finite(p2.X) || !finite(p2.Y) {
			continue
		}
		for _, lp := range [3]math2d.Vec2{p0, p1, p2} {
			wp := mat.TransformPoint(lp)
			if !finite(wp.X) || !finite(wp.Y) {
				continue
			}
			x, y := float64(wp.X), float64(wp.Y)
			if !have {
				minX, minY, maxX, maxY = x, y, x, y
				have = true
			} else {
				if x < minX {
					minX = x
				}
				if y < minY {
					minY = y
				}
				if x > maxX {
					maxX = x
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	if !have {
		return math2d.Rect{}
	}
	return math2d.Rect{
		X: float32(minX),
		Y: float32(minY),
		W: float32(maxX - minX),
		H: float32(maxY - minY),
	}
}

// Contains reports whether drawing-space point p lies inside any valid non-degenerate triangle
// of m (respecting m's transform and optional Mask).
func (m *Mesh2D) Contains(p math2d.Vec2) bool {
	if m == nil || m.hidden() || !finite(p.X) || !finite(p.Y) {
		return false
	}
	if m.Mask != nil && !m.Mask.Contains(p) {
		return false
	}
	inv, ok := m.Transform().Invert()
	if !ok {
		return false
	}
	lp := inv.TransformPoint(p)
	if !finite(lp.X) || !finite(lp.Y) {
		return false
	}
	px, py := float64(lp.X), float64(lp.Y)
	nVerts := len(m.Vertices)
	triCount := min(len(m.Indices)/3, maxMeshTriangles)
	for t := 0; t < triCount; t++ {
		i0 := int(m.Indices[t*3])
		i1 := int(m.Indices[t*3+1])
		i2 := int(m.Indices[t*3+2])
		if i0 >= nVerts || i1 >= nVerts || i2 >= nVerts {
			continue
		}
		a, b, c := m.Vertices[i0], m.Vertices[i1], m.Vertices[i2]
		if !finite(a.X) || !finite(a.Y) || !finite(b.X) || !finite(b.Y) || !finite(c.X) || !finite(c.Y) {
			continue
		}
		if pointInMeshTri64(px, py, float64(a.X), float64(a.Y), float64(b.X), float64(b.Y), float64(c.X), float64(c.Y)) {
			return true
		}
	}
	return false
}

func pointInMeshTri64(px, py, ax, ay, bx, by, cx, cy float64) bool {
	area := (bx-ax)*(cy-ay) - (by-ay)*(cx-ax)
	if math.Abs(area) <= 1e-12 {
		return false
	}
	return pointInTri64(px, py, ax, ay, bx, by, cx, cy)
}

// MeshPlane is a subdivided deformable textured grid built on Mesh2D (for waving flags,
// water ripples, jelly/squash deformation, and 2D cloth effects).
//
// NewMeshPlane allocates (Cols+1)*(Rows+1) vertices, uniform [0..1] UVs, and Cols*Rows*2
// triangles. Mutate Vertices directly or via VertexAt(col, row) and call Draw(d) for one
// DrawVertices submission with zero steady-state heap allocations.
type MeshPlane struct {
	Mesh2D
	// Width and Height are the undeformed grid dimensions in local points.
	Width, Height float32
	// Cols and Rows are the subdivision cell counts along X and Y.
	Cols, Rows int
}

// NewMeshPlane builds a width × height subdivided textured grid with cols × rows quads
// ((cols+1)*(rows+1) vertices, cols*rows*2 triangles, uniform [0..1] UVs) at unit scale
// and full opacity. Invalid dimensions, non-positive counts, or counts exceeding uint16
// indexing or maxMeshTriangles return an empty MeshPlane that safely draws nothing.
func NewMeshPlane(width, height float32, cols, rows int) *MeshPlane {
	p := &MeshPlane{
		Mesh2D: Mesh2D{
			ScaleX: 1,
			ScaleY: 1,
			Alpha:  1,
		},
		Width:  width,
		Height: height,
		Cols:   cols,
		Rows:   rows,
	}
	if !finite(width) || !finite(height) || !(width > 0) || !(height > 0) || cols < 1 || rows < 1 {
		return p
	}
	// Guard against 32-bit int overflow, uint16 vertex index overflow, and maxMeshTriangles.
	if cols > 65534 || rows > 65534 {
		return p
	}
	vertCount64 := int64(cols+1) * int64(rows+1)
	triCount64 := int64(cols) * int64(rows) * 2
	if vertCount64 > 65535 || triCount64 > int64(maxMeshTriangles) {
		return p
	}
	vertCount := int(vertCount64)
	triCount := int(triCount64)

	verts := make([]math2d.Vec2, vertCount)
	uvs := make([]math2d.Vec2, vertCount)
	indices := make([]uint16, 0, triCount*3)

	invCols := 1.0 / float64(cols)
	invRows := 1.0 / float64(rows)
	for r := 0; r <= rows; r++ {
		v := float64(r) * invRows
		y := float32(float64(height) * v)
		for c := 0; c <= cols; c++ {
			u := float64(c) * invCols
			x := float32(float64(width) * u)
			idx := r*(cols+1) + c
			verts[idx] = math2d.Vec2{X: x, Y: y}
			uvs[idx] = math2d.Vec2{X: float32(u), Y: float32(v)}
		}
	}
	stride := cols + 1
	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			tl := uint16(r*stride + c)
			tr := uint16(r*stride + c + 1)
			bl := uint16((r+1)*stride + c)
			br := uint16((r+1)*stride + c + 1)
			indices = append(indices, tl, tr, br, tl, br, bl)
		}
	}

	p.Vertices = verts
	p.UVs = uvs
	p.Indices = indices
	return p
}

// VertexAt returns a pointer to the grid vertex at (col, row) for in-place deformation,
// or nil if col or row is outside [0, Cols] × [0, Rows] or Vertices was resized smaller.
func (p *MeshPlane) VertexAt(col, row int) *math2d.Vec2 {
	if p == nil || p.Cols < 1 || p.Rows < 1 || col < 0 || col > p.Cols || row < 0 || row > p.Rows {
		return nil
	}
	idx64 := int64(row)*int64(p.Cols+1) + int64(col)
	if idx64 < 0 || idx64 >= int64(len(p.Vertices)) {
		return nil
	}
	return &p.Vertices[int(idx64)]
}

// ResetVertices restores Vertices in place to the undeformed uniform grid over
// [0, Width] × [0, Height] without allocating when Vertices already has the expected length.
func (p *MeshPlane) ResetVertices() {
	if p == nil || !finite(p.Width) || !finite(p.Height) || !(p.Width > 0) || !(p.Height > 0) || p.Cols < 1 || p.Rows < 1 {
		return
	}
	if p.Cols > 65534 || p.Rows > 65534 {
		return
	}
	vertCount64 := int64(p.Cols+1) * int64(p.Rows+1)
	triCount64 := int64(p.Cols) * int64(p.Rows) * 2
	if vertCount64 > 65535 || triCount64 > int64(maxMeshTriangles) {
		return
	}
	vertCount := int(vertCount64)
	if len(p.Vertices) != vertCount {
		p.Vertices = make([]math2d.Vec2, vertCount)
	}
	invCols := 1.0 / float64(p.Cols)
	invRows := 1.0 / float64(p.Rows)
	for r := 0; r <= p.Rows; r++ {
		y := float32(float64(p.Height) * float64(r) * invRows)
		for c := 0; c <= p.Cols; c++ {
			x := float32(float64(p.Width) * float64(c) * invCols)
			p.Vertices[r*(p.Cols+1)+c] = math2d.Vec2{X: x, Y: y}
		}
	}
}

// MeshRope draws a mutable spine-driven textured ribbon (tentacles, whips, snakes, trails)
// in one Drawing.DrawVertices call with zero steady-state heap allocations when mutating
// Points in place.
//
// Each interior spine vertex computes a smooth miter-clamped perpendicular normal (handling
// coincident points and 180-degree foldbacks without NaN). TextureMode selects stretched
// [0..1] UVs (LineTextureStretch, default in NewMeshRope), arc-length tiled UVs
// (LineTextureTile), or untextured colors (LineTextureNone). TextureOffset scrolls U
// coordinates continuously along arc length in local points.
type MeshRope struct {
	// Points are the mutable spine vertices in local coordinates.
	Points []math2d.Vec2
	// Width is the base ribbon width in local points. Non-positive or non-finite draws nothing
	// unless positive per-point Widths are supplied.
	Width float32
	// Widths optionally overrides Width per spine point (matching Points order).
	// When shorter than Points, remaining points fall back to Width.
	Widths []float32
	// Colors optionally sets a per-spine-point color matching Points order.
	// When empty, opaque white is used (multiplied by Tint).
	Colors []core.Color
	// Texture is the optional image mapped along the ribbon.
	Texture core.ImageSource
	// TextureMode controls UV mapping along the spine: LineTextureStretch (default in NewMeshRope),
	// LineTextureTile (tiled by arc length), or LineTextureNone (untextured vertex colors).
	TextureMode LineTextureMode
	// TextureOffset shifts texture U coordinates along the spine's arc length in local points.
	TextureOffset float32
	// X and Y place the rope's origin in drawing coordinates.
	X, Y float32
	// OriginX and OriginY are the local pivot placed at (X, Y) about which Rotation and Scale apply.
	OriginX, OriginY float32
	// Rotation turns the rope clockwise in radians about its origin.
	Rotation float32
	// ScaleX and ScaleY scale the rope about its origin; negative values mirror, 0 draws nothing.
	ScaleX, ScaleY float32
	// Alpha is the rope opacity in [0, 1]; <= 0 or non-finite draws nothing.
	Alpha float32
	// Tint multiplies texture and vertex colors before compositing; zero and opaque white leave colors unchanged,
	// and any other tint with alpha 0 draws nothing.
	Tint core.Color
	// Blend selects how the rope composites with existing pixels; zero is CompositeSourceOver.
	Blend core.CompositeOp
	// Mask, if set, clips the rope to a shape in drawing coordinates before drawing.
	Mask *Mask
	// Z orders the rope alongside Sprite values.
	Z int

	// Scratch buffers reused across frames for zero-alloc spine updates.
	cleanPts    []math2d.Vec2
	cleanHalfW  []float64
	cleanColors []core.Color
	cumDist     []float64
	segDirX     []float64
	segDirY     []float64
	leftPts     []math2d.Vec2
	rightPts    []math2d.Vec2
	splitBuf    []float64
	verts       []core.CanvasVertex
}

// NewMeshRope returns a MeshRope referencing points directly with the given base width,
// stretched UV mode, unit scale, and full opacity.
func NewMeshRope(points []math2d.Vec2, width float32) *MeshRope {
	return &MeshRope{
		Points:      points,
		Width:       width,
		TextureMode: LineTextureStretch,
		ScaleX:      1,
		ScaleY:      1,
		Alpha:       1,
	}
}

// Pos returns r's position (X, Y) in drawing coordinates.
func (r *MeshRope) Pos() math2d.Vec2 {
	if r == nil {
		return math2d.Vec2{}
	}
	return math2d.Vec2{X: r.X, Y: r.Y}
}

// Origin returns r's local pivot (OriginX, OriginY).
func (r *MeshRope) Origin() math2d.Vec2 {
	if r == nil {
		return math2d.Vec2{}
	}
	return math2d.Vec2{X: r.OriginX, Y: r.OriginY}
}

// Scale returns r's scale (ScaleX, ScaleY).
func (r *MeshRope) Scale() math2d.Vec2 {
	if r == nil {
		return math2d.Vec2{}
	}
	return math2d.Vec2{X: r.ScaleX, Y: r.ScaleY}
}

// Transform returns the 2D affine matrix mapping local rope coordinates to drawing coordinates.
func (r *MeshRope) Transform() math2d.Affine {
	if r == nil {
		return math2d.Identity()
	}
	return meshAffine(r.X, r.Y, r.OriginX, r.OriginY, r.Rotation, r.ScaleX, r.ScaleY)
}

func (r *MeshRope) hidden() bool {
	if r == nil || len(r.Points) < 2 || len(r.Points) > maxMeshPoints {
		return true
	}
	if !(r.Alpha > 0) || !finite(r.Alpha) || r.ScaleX == 0 || r.ScaleY == 0 {
		return true
	}
	if !finite(r.TextureOffset) {
		return true
	}
	if !meshTransformFinite(r.X, r.Y, r.OriginX, r.OriginY, r.Rotation, r.ScaleX, r.ScaleY) {
		return true
	}
	if r.Tint != 0 && r.Tint != untinted && r.Tint&0xff == 0 {
		return true
	}
	if r.Mask != nil && r.Mask.state() == maskEmpty {
		return true
	}
	return false
}

// buildRibbon recomputes r's ribbon triangle list in r.verts using reused scratch slices.
func (r *MeshRope) buildRibbon() (core.ImageSource, bool) {
	if r == nil {
		return core.ImageSource{}, false
	}
	r.verts = r.verts[:0]
	if len(r.Points) < 2 || len(r.Points) > maxMeshPoints || !finite(r.TextureOffset) {
		return core.ImageSource{}, false
	}

	tinted := r.Tint != 0 && r.Tint != untinted
	hasWidths := len(r.Widths) > 0
	hasColors := len(r.Colors) > 0
	baseW := float64(r.Width)
	if !finite(r.Width) || baseW < 0 {
		baseW = 0
	}

	widthAt := func(i int) (float64, bool) {
		if hasWidths && i < len(r.Widths) {
			w := r.Widths[i]
			if !finite(w) {
				return 0, false
			}
			if w < 0 {
				return 0, true
			}
			return float64(w), true
		}
		if !finite(r.Width) {
			return 0, false
		}
		return baseW, true
	}
	colorAt := func(i int) core.Color {
		var c core.Color = untinted
		if hasColors && i < len(r.Colors) {
			c = normalizeVertexColor(r.Colors[i])
		}
		if tinted {
			return multiplyMeshColor(c, r.Tint)
		}
		return c
	}

	// Clean consecutive coincident spine points while keeping matching widths and colors.
	pts := r.cleanPts[:0]
	halfWs := r.cleanHalfW[:0]
	cols := r.cleanColors[:0]
	const dupEps2 = 1e-10
	maxWidth := 0.0
	for i, p := range r.Points {
		if !finite(p.X) || !finite(p.Y) {
			return core.ImageSource{}, false
		}
		w, ok := widthAt(i)
		if !ok {
			return core.ImageSource{}, false
		}
		if w > maxWidth {
			maxWidth = w
		}
		if len(pts) > 0 {
			dx := float64(p.X) - float64(pts[len(pts)-1].X)
			dy := float64(p.Y) - float64(pts[len(pts)-1].Y)
			if dx*dx+dy*dy <= dupEps2 {
				continue
			}
		}
		pts = append(pts, p)
		halfWs = append(halfWs, w*0.5)
		cols = append(cols, colorAt(i))
	}
	r.cleanPts = pts
	r.cleanHalfW = halfWs
	r.cleanColors = cols
	if len(pts) < 2 || !(maxWidth > 0) {
		return core.ImageSource{}, false
	}

	n := len(pts)
	segCount := n - 1
	cumDist := r.cumDist[:0]
	dirX := r.segDirX[:0]
	dirY := r.segDirY[:0]
	cumDist = append(cumDist, 0)
	totalLen := 0.0
	for i := 0; i < segCount; i++ {
		dx := float64(pts[i+1].X) - float64(pts[i].X)
		dy := float64(pts[i+1].Y) - float64(pts[i].Y)
		sl := math.Hypot(dx, dy)
		if sl > 0 && !math.IsInf(sl, 0) && !math.IsNaN(sl) {
			totalLen += sl
			dirX = append(dirX, dx/sl)
			dirY = append(dirY, dy/sl)
		} else {
			dirX = append(dirX, 1)
			dirY = append(dirY, 0)
		}
		cumDist = append(cumDist, totalLen)
	}
	r.cumDist = cumDist
	r.segDirX = dirX
	r.segDirY = dirY
	if !(totalLen > 0) || math.IsInf(totalLen, 0) {
		return core.ImageSource{}, false
	}

	// Compute smooth miter-clamped perpendicular ribbon edges at each spine vertex.
	leftPts := r.leftPts[:0]
	rightPts := r.rightPts[:0]
	const maxMiterRatio = 2.0
	for i := 0; i < n; i++ {
		var nx, ny float64
		switch {
		case i == 0:
			nx, ny = dirY[0], -dirX[0]
		case i == n-1:
			nx, ny = dirY[segCount-1], -dirX[segCount-1]
		default:
			n0x, n0y := dirY[i-1], -dirX[i-1]
			n1x, n1y := dirY[i], -dirX[i]
			bx, by := n0x+n1x, n0y+n1y
			blen := math.Hypot(bx, by)
			if blen > 1e-5 {
				ux, uy := bx/blen, by/blen
				cosHalf := ux*n0x + uy*n0y
				scale := 1.0
				if cosHalf > 1.0/maxMiterRatio {
					scale = 1.0 / cosHalf
				} else {
					scale = maxMiterRatio
				}
				nx, ny = ux*scale, uy*scale
			} else {
				// 180-degree foldback: fall back cleanly to incoming normal without NaN.
				nx, ny = n0x, n0y
			}
		}
		hw := halfWs[i]
		px, py := float64(pts[i].X), float64(pts[i].Y)
		lx, ly := float32(px+nx*hw), float32(py+ny*hw)
		rx, ry := float32(px-nx*hw), float32(py-ny*hw)
		if !finite(lx) || !finite(ly) || !finite(rx) || !finite(ry) {
			return core.ImageSource{}, false
		}
		leftPts = append(leftPts, math2d.Vec2{X: lx, Y: ly})
		rightPts = append(rightPts, math2d.Vec2{X: rx, Y: ry})
	}
	r.leftPts = leftPts
	r.rightPts = rightPts

	useTex := r.TextureMode != LineTextureNone && !r.Texture.Empty()
	var drawImg core.ImageSource
	var texW, texH float32 = 1, 1
	if useTex {
		drawImg = r.Texture
		if tw, th, ok := meshTextureSize(r.Texture); ok {
			texW, texH = tw, th
		} else {
			texW, texH = float32(maxWidth), float32(maxWidth)
		}
	} else {
		drawImg = whiteMeshTexture()
	}

	refWidth := baseW
	if !(refWidth > 0) {
		refWidth = maxWidth
	}
	tileLen := refWidth * float64(texW) / float64(texH)
	if !(tileLen > 1e-4) || math.IsInf(tileLen, 0) {
		tileLen = refWidth
	}

	vTop := float32(0)
	vBot := texH
	if !useTex {
		vTop, vBot = 0.5, 0.5
	}

	texOff := float64(r.TextureOffset)
	stretchWrapped := useTex && r.TextureMode == LineTextureStretch && texOff != 0
	var tilePeriod, offMod float64
	if useTex {
		if r.TextureMode == LineTextureTile {
			tilePeriod = tileLen
		} else if stretchWrapped {
			tilePeriod = totalLen
		}
		if tilePeriod > 0 {
			offMod = math.Mod(texOff, tilePeriod)
			if offMod < 0 {
				offMod += tilePeriod
			}
		}
	}

	verts := r.verts[:0]
	splits := r.splitBuf[:0]
	makeV := func(p math2d.Vec2, u, v float32, col core.Color) core.CanvasVertex {
		return core.CanvasVertex{
			Position: core.Point{X: core.Points(p.X), Y: core.Points(p.Y)},
			TexCoord: core.Point{X: core.Points(u), Y: core.Points(v)},
			Color:    col,
		}
	}
	lerpVec := func(a, b math2d.Vec2, t float64) math2d.Vec2 {
		return math2d.Vec2{
			X: float32(float64(a.X) + (float64(b.X)-float64(a.X))*t),
			Y: float32(float64(a.Y) + (float64(b.Y)-float64(a.Y))*t),
		}
	}

	for i := 0; i < segCount && len(verts) < maxMeshVertices; i++ {
		d0 := cumDist[i]
		d1 := cumDist[i+1]
		segLen := d1 - d0
		if segLen <= 0 {
			continue
		}
		l0, l1 := leftPts[i], leftPts[i+1]
		r0, r1 := rightPts[i], rightPts[i+1]
		c0, c1 := cols[i], cols[i+1]

		splits = splits[:0]
		splits = append(splits, d0, d1)
		if tilePeriod > 0 {
			firstTile := math.Floor((d0+offMod)/tilePeriod) + 1
			lastTile := math.Ceil((d1+offMod)/tilePeriod) - 1
			span := lastTile - firstTile + 1
			if span > 0 && !math.IsInf(span, 0) && !math.IsNaN(span) && math.Abs(firstTile) < (1<<50) {
				nSplits := maxLineTileSplits
				if span < float64(nSplits) {
					nSplits = int(span)
				}
				for j := 0; j < nSplits; j++ {
					td := (firstTile+float64(j))*tilePeriod - offMod
					if td > d0+1e-6 && td < d1-1e-6 {
						splits = append(splits, td)
					}
				}
			}
		}

		// splits has d0, d1, and monotonically increasing interior tile cuts; move d1 to end.
		if len(splits) > 2 {
			endVal := splits[1]
			copy(splits[1:], splits[2:])
			splits[len(splits)-1] = endVal
		}

		for k := 0; k+1 < len(splits) && len(verts)+6 <= maxMeshVertices; k++ {
			s0, s1 := splits[k], splits[k+1]
			if s1-s0 <= 1e-7 {
				continue
			}
			f0 := (s0 - d0) / segLen
			f1 := (s1 - d0) / segLen
			sl0 := lerpVec(l0, l1, f0)
			sr0 := lerpVec(r0, r1, f0)
			sl1 := lerpVec(l0, l1, f1)
			sr1 := lerpVec(r0, r1, f1)

			sc0 := c0
			sc1 := c1
			if c0 != c1 {
				if f0 > 0 {
					sc0 = lerpMeshColor(c0, c1, float32(f0))
				}
				if f1 < 1 {
					sc1 = lerpMeshColor(c0, c1, float32(f1))
				}
			}

			var u0, u1 float32
			switch {
			case !useTex:
				u0, u1 = 0.5, 0.5
			case tilePeriod > 0:
				mid := s0 + offMod + min(tilePeriod, s1-s0)*0.5
				tileIdx := math.Floor(mid / tilePeriod)
				base := tileIdx * tilePeriod
				u0 = float32((s0+offMod-base)/tilePeriod) * texW
				u1 = float32((s1+offMod-base)/tilePeriod) * texW
				if !finite(u0) || u0 < 0 {
					u0 = 0
				} else if u0 > texW {
					u0 = texW
				}
				if !finite(u1) || u1 < 0 {
					u1 = 0
				} else if u1 > texW {
					u1 = texW
				}
			default: // LineTextureStretch with TextureOffset == 0
				u0 = float32(s0/totalLen) * texW
				u1 = float32(s1/totalLen) * texW
			}

			vl0 := makeV(sl0, u0, vTop, sc0)
			vr0 := makeV(sr0, u0, vBot, sc0)
			vl1 := makeV(sl1, u1, vTop, sc1)
			vr1 := makeV(sr1, u1, vBot, sc1)
			verts = append(verts, vl0, vl1, vr1, vl0, vr1, vr0)
		}
	}

	r.splitBuf = splits
	r.verts = verts
	return drawImg, len(verts) >= 3
}

// Draw submits r's spine ribbon in one Drawing.DrawVertices call, reusing internal buffers
// so mutating Points in place performs zero steady-state allocations.
func (r *MeshRope) Draw(d *core.Drawing) {
	if d == nil || r.hidden() {
		return
	}
	img, ok := r.buildRibbon()
	if !ok {
		return
	}
	submitMeshVertices(d, img, r.verts, r.Transform(), r.Alpha, r.Blend, r.Mask)
}

// Bounds returns the axis-aligned bounding rectangle of r's ribbon in drawing coordinates,
// or the zero Rect when r is empty or has a non-finite or zero-scale transform.
func (r *MeshRope) Bounds() math2d.Rect {
	if r == nil || r.ScaleX == 0 || r.ScaleY == 0 ||
		!meshTransformFinite(r.X, r.Y, r.OriginX, r.OriginY, r.Rotation, r.ScaleX, r.ScaleY) {
		return math2d.Rect{}
	}
	if _, ok := r.buildRibbon(); !ok {
		return math2d.Rect{}
	}
	mat := r.Transform()
	var minX, minY, maxX, maxY float64
	have := false
	for _, v := range r.verts {
		wp := mat.TransformPoint(math2d.Vec2{X: float32(v.Position.X), Y: float32(v.Position.Y)})
		if !finite(wp.X) || !finite(wp.Y) {
			continue
		}
		x, y := float64(wp.X), float64(wp.Y)
		if !have {
			minX, minY, maxX, maxY = x, y, x, y
			have = true
		} else {
			if x < minX {
				minX = x
			}
			if y < minY {
				minY = y
			}
			if x > maxX {
				maxX = x
			}
			if y > maxY {
				maxY = y
			}
		}
	}
	if !have {
		return math2d.Rect{}
	}
	return math2d.Rect{
		X: float32(minX),
		Y: float32(minY),
		W: float32(maxX - minX),
		H: float32(maxY - minY),
	}
}

// Contains reports whether drawing-space point p lies inside r's ribbon (respecting
// r's transform and optional Mask).
func (r *MeshRope) Contains(p math2d.Vec2) bool {
	if r == nil || r.hidden() || !finite(p.X) || !finite(p.Y) {
		return false
	}
	if r.Mask != nil && !r.Mask.Contains(p) {
		return false
	}
	inv, ok := r.Transform().Invert()
	if !ok {
		return false
	}
	lp := inv.TransformPoint(p)
	if !finite(lp.X) || !finite(lp.Y) {
		return false
	}
	if _, ok := r.buildRibbon(); !ok {
		return false
	}
	px, py := float64(lp.X), float64(lp.Y)
	for i := 0; i+2 < len(r.verts); i += 3 {
		a, b, c := r.verts[i].Position, r.verts[i+1].Position, r.verts[i+2].Position
		if pointInMeshTri64(px, py, float64(a.X), float64(a.Y), float64(b.X), float64(b.Y), float64(c.X), float64(c.Y)) {
			return true
		}
	}
	return false
}

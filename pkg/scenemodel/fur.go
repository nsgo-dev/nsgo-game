package scenemodel

import (
	"math"
	"sort"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// FurAttachmentKey is the scene3d.Node attachment under which Build stores the *Fur of each node that carries static fur strands, so callers holding a node can inspect its generated strands with scene3d.AttachmentAs.
const FurAttachmentKey = "scenemodel.fur"

// Fur holds the static fur or hair strands scattered over a scene object's mesh at Build time.
// Strands live in Node's local space and are transformed by Node's current world matrix on every Renderer.Prepare / PrepareScene call, so object transforms and cutscene actor tracks move the fur rigidly with the object.
type Fur struct {
	// Node is the scene3d node the fur is attached to; the fur is hidden while Node or an ancestor is hidden or disabled.
	Node *scene3d.Node
	// Object is the ID of the scene object that declares the fur.
	Object string
	// Doc is the fur configuration as written in the scene file.
	Doc sceneformat.FurDoc
	// Strands holds the local-space polylines, root normals, segment count and ribbon widths.
	Strands render3d.StrandSet
	// RootColor and TipColor are the linear RGB colors interpolated along each strand from root (t=0) to tip (t=1).
	RootColor math3d.Vec3
	TipColor  math3d.Vec3
	// LocalBounds is the local-space AABB enclosing every strand polyline and its ribbon half-width.
	LocalBounds math3d.AABB
	// Shadow controls how the fur participates in shadow and main passes, matching the object's CastShadow mode.
	Shadow render3d.ShadowMode
	// Rays is how the fur takes part in a path-traced image, matching the object.
	Rays RayFlags
	// VisibilityRange configures distance culling and screen-door dithering, matching the object.
	VisibilityRange render3d.VisibilityRange
	// ExtraCullMargin expands the world-space AABB for frustum culling, matching the object.
	ExtraCullMargin float32
	// SkipOcclusion mirrors the object's skipOcclusion flag.
	SkipOcclusion bool

	// visObject and visParent link the fur to its object's HLOD hand-off as they link the object's drawables (#4086).
	visObject, visParent *visibilityObject
}

// ObjectColor returns the linear color Renderer multiplies the fur's root-to-tip gradient by, from its object as [Drawable.ObjectColor] composes it, and whether that differs from white.
func (f *Fur) ObjectColor() (math3d.Vec3, bool) {
	if f == nil {
		return math3d.Vec3{}, false
	}
	return objectColor(f.Node)
}

type furSurfaceTri struct {
	a, b, c    math3d.Vec3
	na, nb, nc math3d.Vec3
	fn         math3d.Vec3
}

// buildFur generates deterministic local-space strands scattered over drawables (all belonging to rootNode's object or array copy) and attaches the resulting *Fur to rootNode and Built.Furs.
func (b *builder) buildFur(o *sceneformat.ObjectDoc, rootNode *scene3d.Node, drawables []*Drawable) {
	if o.Fur == nil || len(drawables) == 0 {
		return
	}
	strands, bounds := scatterFurStrands(drawables, rootNode, o.Fur)
	if strands.Count() == 0 {
		return
	}
	f := &Fur{
		Node:            rootNode,
		Object:          o.ID,
		Doc:             *o.Fur,
		Strands:         strands,
		RootColor:       parseCSSLinearRGB(o.Fur.EffectiveRootColor()),
		TipColor:        parseCSSLinearRGB(o.Fur.EffectiveTipColor()),
		LocalBounds:     bounds,
		Shadow:          shadowModeFromDoc(o.CastShadow),
		Rays:            rayFlagsFromDoc(o),
		VisibilityRange: visibilityRangeFromDoc(o.VisibilityRange),
		ExtraCullMargin: o.ExtraCullMargin,
		SkipOcclusion:   o.SkipOcclusion,
	}
	rootNode.SetAttachment(FurAttachmentKey, f)
	b.built.Furs = append(b.built.Furs, f)
}

// scatterFurStrands samples doc.Count strands by triangle area over drawables in rootNode's local space using FMA-free arithmetic so amd64 and arm64 produce bit-for-bit identical roots and polylines.
func scatterFurStrands(drawables []*Drawable, rootNode *scene3d.Node, doc *sceneformat.FurDoc) (render3d.StrandSet, math3d.AABB) {
	if !furDocValidForScatter(doc) {
		return render3d.StrandSet{}, math3d.AABBEmpty()
	}
	var tris []furSurfaceTri
	var cdf []float64
	var totalArea2 float64

	addTri := func(a, b, c, na, nb, nc math3d.Vec3, hasVertNormals bool) {
		if !a.IsFinite() || !b.IsFinite() || !c.IsFinite() {
			return
		}
		abX := float64(b.X) - float64(a.X)
		abY := float64(b.Y) - float64(a.Y)
		abZ := float64(b.Z) - float64(a.Z)
		acX := float64(c.X) - float64(a.X)
		acY := float64(c.Y) - float64(a.Y)
		acZ := float64(c.Z) - float64(a.Z)

		cx := detmath.MulSub64(abY, acZ, float64(abZ*acY))
		cy := detmath.MulSub64(abZ, acX, float64(abX*acZ))
		cz := detmath.MulSub64(abX, acY, float64(abY*acX))
		area2Sq := float64(float64(cx*cx)+float64(cy*cy)) + float64(cz*cz)
		if !(area2Sq > 1e-24) || math.IsNaN(area2Sq) || math.IsInf(area2Sq, 0) {
			return
		}
		area2 := math.Sqrt(area2Sq)
		if !(area2 > 0) || math.IsNaN(area2) || math.IsInf(area2, 0) {
			return
		}
		fn := math3d.Vec3{
			X: float32(cx / area2),
			Y: float32(cy / area2),
			Z: float32(cz / area2),
		}
		if !hasVertNormals || !na.IsFinite() || !nb.IsFinite() || !nc.IsFinite() {
			na, nb, nc = fn, fn, fn
		} else {
			if n, ok := detNorm3(na); ok {
				na = n
			} else {
				na = fn
			}
			if n, ok := detNorm3(nb); ok {
				nb = n
			} else {
				nb = fn
			}
			if n, ok := detNorm3(nc); ok {
				nc = n
			} else {
				nc = fn
			}
		}
		if math.IsInf(totalArea2+area2, 0) {
			return
		}
		totalArea2 += area2
		tris = append(tris, furSurfaceTri{a: a, b: b, c: c, na: na, nb: nb, nc: nc, fn: fn})
		cdf = append(cdf, totalArea2)
	}

	for _, d := range drawables {
		if d == nil {
			continue
		}
		rel, hasRel := relativeLocalMatrix(d.Node, rootNode)
		var nm [9]float32
		if hasRel {
			if m, ok := math3d.NormalMatrix(rel); ok {
				nm = m
			} else {
				nm = math3d.Mat3Identity()
			}
		}
		for pi := range d.Parts {
			m := &d.Parts[pi].Mesh
			pos := m.Positions
			nrms := m.Normals
			hasN := len(nrms) == len(pos)
			xformPos := func(idx uint32) math3d.Vec3 {
				p := pos[idx]
				if !hasRel {
					return p
				}
				return detTransformPoint(rel, p)
			}
			xformNrm := func(idx uint32) math3d.Vec3 {
				if !hasN {
					return math3d.Vec3{}
				}
				n := nrms[idx]
				if !hasRel {
					return n
				}
				return detTransformMat3(nm, n)
			}
			if len(m.Indices) == 0 {
				for i := 0; i+2 < len(pos); i += 3 {
					i0, i1, i2 := uint32(i), uint32(i+1), uint32(i+2)
					addTri(xformPos(i0), xformPos(i1), xformPos(i2), xformNrm(i0), xformNrm(i1), xformNrm(i2), hasN)
				}
			} else {
				nPos := uint32(len(pos))
				for i := 0; i+2 < len(m.Indices); i += 3 {
					i0, i1, i2 := m.Indices[i], m.Indices[i+1], m.Indices[i+2]
					if i0 >= nPos || i1 >= nPos || i2 >= nPos {
						continue
					}
					addTri(xformPos(i0), xformPos(i1), xformPos(i2), xformNrm(i0), xformNrm(i1), xformNrm(i2), hasN)
				}
			}
		}
	}

	if len(tris) == 0 || !(totalArea2 > 0) || math.IsNaN(totalArea2) || math.IsInf(totalArea2, 0) {
		return render3d.StrandSet{}, math3d.AABBEmpty()
	}

	count := doc.Count
	segs := doc.EffectiveSegments()
	nPts := segs + 1
	rootW := doc.EffectiveRootWidth()
	tipW := doc.TipWidth

	points := make([]math3d.Vec3, count*nPts)
	normals := make([]math3d.Vec3, count)
	bounds := math3d.AABBEmpty()

	rng := random.New(doc.Seed)
	invSegs := float32(1) / float32(segs)

	for s := range count {
		u := rng.Float64() * totalArea2
		idx := sort.SearchFloat64s(cdf, u)
		if idx >= len(tris) {
			idx = len(tris) - 1
		}
		tri := tris[idx]

		r1 := math.Sqrt(rng.Float64())
		r2 := rng.Float64()
		wA := float32(1.0 - r1)
		wB := float32(r1 * (1.0 - r2))
		wC := float32(r1 * r2)

		root := detBary3(tri.a, tri.b, tri.c, wA, wB, wC)
		surfN, okN := detNorm3(detBary3(tri.na, tri.nb, tri.nc, wA, wB, wC))
		if !okN {
			surfN = tri.fn
		}

		uLen := rng.Float32()
		uAz := rng.Float64()
		uTilt := rng.Float64()

		lenScale := float32(1.0) - float32(doc.LengthVariation*uLen)
		strandLen := float32(doc.Length * lenScale)

		dir := surfN
		if doc.NormalJitter > 0 {
			t1, t2 := detTangentBasis(surfN)
			angle := float64(doc.NormalJitter) * (math.Pi * 0.5) * math.Sqrt(uTilt)
			az := 2.0 * math.Pi * uAz
			sinA := float32(detmath.Sin(angle))
			cosA := float32(detmath.Cos(angle))
			sinAz := float32(detmath.Sin(az))
			cosAz := float32(detmath.Cos(az))

			tx := detmath.MulAdd32(t1.X, cosAz, float32(t2.X*sinAz))
			ty := detmath.MulAdd32(t1.Y, cosAz, float32(t2.Y*sinAz))
			tz := detmath.MulAdd32(t1.Z, cosAz, float32(t2.Z*sinAz))

			dx := detmath.MulAdd32(surfN.X, cosA, float32(tx*sinA))
			dy := detmath.MulAdd32(surfN.Y, cosA, float32(ty*sinA))
			dz := detmath.MulAdd32(surfN.Z, cosA, float32(tz*sinA))
			if jDir, ok := detNorm3(math3d.Vec3{X: dx, Y: dy, Z: dz}); ok {
				dir = jDir
			}
		}

		normals[s] = surfN
		base := s * nPts
		droopLen := float32(doc.Droop * strandLen)
		for k := range nPts {
			t := float32(k) * invSegs
			if k == segs {
				t = 1
			}
			dist := float32(strandLen * t)
			drop := float32(droopLen * float32(t*t))
			p := math3d.Vec3{
				X: root.X + float32(dir.X*dist),
				Y: float32(root.Y+float32(dir.Y*dist)) - drop,
				Z: root.Z + float32(dir.Z*dist),
			}
			points[base+k] = p
			bounds = bounds.ExpandPoint(p)
		}
	}

	pad := max(rootW, tipW) * 0.5
	if pad > 0 && !bounds.Empty() {
		padV := math3d.Vec3{X: pad, Y: pad, Z: pad}
		bounds.Min = bounds.Min.Sub(padV)
		bounds.Max = bounds.Max.Add(padV)
	}

	return render3d.StrandSet{
		Points:    points,
		Normals:   normals,
		Segments:  segs,
		RootWidth: rootW,
		TipWidth:  tipW,
	}, bounds
}

// relativeLocalMatrix computes the transform from node n into ancestor rootNode's local space.
// It returns (identity, false) when n == rootNode or n is nil.
func relativeLocalMatrix(n, rootNode *scene3d.Node) (math3d.Mat4, bool) {
	if n == nil || n == rootNode {
		return math3d.Mat4Identity(), false
	}
	var chain []*scene3d.Node
	for cur := n; cur != nil && cur != rootNode; cur = cur.Parent() {
		chain = append(chain, cur)
	}
	m := math3d.Mat4Identity()
	for i := len(chain) - 1; i >= 0; i-- {
		m = m.Mul(chain[i].Local.ToMat4())
	}
	return m, true
}

func detBary3(a, b, c math3d.Vec3, wA, wB, wC float32) math3d.Vec3 {
	return math3d.Vec3{
		X: float32(float32(a.X*wA)+float32(b.X*wB)) + float32(c.X*wC),
		Y: float32(float32(a.Y*wA)+float32(b.Y*wB)) + float32(c.Y*wC),
		Z: float32(float32(a.Z*wA)+float32(b.Z*wB)) + float32(c.Z*wC),
	}
}

func detNorm3(v math3d.Vec3) (math3d.Vec3, bool) {
	lsq := float64(float64(float64(v.X)*float64(v.X))+float64(float64(v.Y)*float64(v.Y))) + float64(float64(v.Z)*float64(v.Z))
	if !(lsq > 1e-24) || math.IsNaN(lsq) || math.IsInf(lsq, 0) {
		return math3d.Vec3{}, false
	}
	l := math.Sqrt(lsq)
	return math3d.Vec3{
		X: float32(float64(v.X) / l),
		Y: float32(float64(v.Y) / l),
		Z: float32(float64(v.Z) / l),
	}, true
}

func detCross3(a, b math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{
		X: detmath.MulSub32(a.Y, b.Z, float32(a.Z*b.Y)),
		Y: detmath.MulSub32(a.Z, b.X, float32(a.X*b.Z)),
		Z: detmath.MulSub32(a.X, b.Y, float32(a.Y*b.X)),
	}
}

func detTangentBasis(n math3d.Vec3) (t1, t2 math3d.Vec3) {
	ref := math3d.Vec3{Y: 1}
	if math.Abs(float64(n.Y)) > 0.9 {
		ref = math3d.Vec3{X: 1}
	}
	var ok bool
	t1, ok = detNorm3(detCross3(ref, n))
	if !ok {
		t1 = math3d.Vec3{X: 1}
	}
	t2, ok = detNorm3(detCross3(n, t1))
	if !ok {
		t2 = math3d.Vec3{Z: 1}
	}
	return t1, t2
}

func detTransformPoint(m math3d.Mat4, p math3d.Vec3) math3d.Vec3 {
	x := float32(float32(float32(m[0]*p.X)+float32(m[4]*p.Y))+float32(m[8]*p.Z)) + m[12]
	y := float32(float32(float32(m[1]*p.X)+float32(m[5]*p.Y))+float32(m[9]*p.Z)) + m[13]
	z := float32(float32(float32(m[2]*p.X)+float32(m[6]*p.Y))+float32(m[10]*p.Z)) + m[14]
	return math3d.Vec3{X: x, Y: y, Z: z}
}

func detTransformMat3(m [9]float32, v math3d.Vec3) math3d.Vec3 {
	x := float32(float32(m[0]*v.X)+float32(m[3]*v.Y)) + float32(m[6]*v.Z)
	y := float32(float32(m[1]*v.X)+float32(m[4]*v.Y)) + float32(m[7]*v.Z)
	z := float32(float32(m[2]*v.X)+float32(m[5]*v.Y)) + float32(m[8]*v.Z)
	return math3d.Vec3{X: x, Y: y, Z: z}
}

func furDocValidForScatter(doc *sceneformat.FurDoc) bool {
	if doc == nil || doc.Count < 1 || doc.Count > sceneformat.MaxFurCount {
		return false
	}
	if doc.Segments < 0 || doc.Segments > sceneformat.MaxFurSegments {
		return false
	}
	finite := func(v float32) bool {
		return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
	}
	if !finite(doc.Length) || doc.Length <= 0 {
		return false
	}
	if !finite(doc.LengthVariation) || doc.LengthVariation < 0 || doc.LengthVariation > 1 {
		return false
	}
	if !finite(doc.RootWidth) || doc.RootWidth < 0 {
		return false
	}
	if !finite(doc.TipWidth) || doc.TipWidth < 0 {
		return false
	}
	if !finite(doc.Droop) || doc.Droop < 0 || doc.Droop > 1 {
		return false
	}
	if !finite(doc.NormalJitter) || doc.NormalJitter < 0 || doc.NormalJitter > 1 {
		return false
	}
	return true
}

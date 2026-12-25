package scenemodel

import (
	"cmp"
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"sort"
	"strings"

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
	// VisibilityRange configures distance culling and screen-door dithering: the fur's own visibilityRange when it sets one, otherwise the object's.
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
	attrs      furTriAttrs
	// tangent and bitangent are the triangle's unit UV tangent (the way U grows) and bitangent (the way V grows) in the fur node's space, valid when hasTangent.
	tangent, bitangent math3d.Vec3
	hasTangent         bool
}

// furTriAttrs holds the per-corner values a groomed fur reads at a triangle's corners: first-set UVs and the vertex-color channels of the density and length masks.
type furTriAttrs struct {
	uv      [3]math3d.Vec2
	density [3]float32
	length  [3]float32
}

// furMask is a resolved sceneformat.FurMaskDoc: one channel of the mesh's vertex colors, or one channel of an image decoded to 16-bit values.
type furMask struct {
	set     bool
	vertex  bool
	channel int
	w, h    int
	// values holds the image channel row by row, w*h entries, 0 to 65535.
	values []uint16
}

// furGroom holds what a FurDoc's grooming resolves to before strands are scattered: the decoded masks and the scene's down direction in the fur node's space.
type furGroom struct {
	density, length furMask
	// down is the unit direction of the scene's -Y in the fur node's local space, valid when hasDown.
	down    math3d.Vec3
	hasDown bool
}

// newFurImageMask decodes channel (0 to 3 for r, g, b, a) of img, unpremultiplied, into a furMask.
func newFurImageMask(img image.Image, channel int) (furMask, error) {
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return furMask{}, fmt.Errorf("mask image is empty")
	}
	values := make([]uint16, w*h)
	for y := range h {
		for x := range w {
			c := color.NRGBA64Model.Convert(img.At(bounds.Min.X+x, bounds.Min.Y+y)).(color.NRGBA64)
			var v uint16
			switch channel {
			case 0:
				v = c.R
			case 1:
				v = c.G
			case 2:
				v = c.B
			default:
				v = c.A
			}
			values[y*w+x] = v
		}
	}
	return furMask{set: true, channel: channel, w: w, h: h, values: values}, nil
}

// furMaskChannel returns the index, 0 to 3, of the r, g, b or a channel a validated mask channel names, ignoring a "vertex." prefix; an empty channel is r.
func furMaskChannel(channel string) int {
	switch strings.TrimPrefix(channel, "vertex.") {
	case "g":
		return 1
	case "b":
		return 2
	case "a":
		return 3
	default:
		return 0
	}
}

// sampleImage returns m's image channel at uv, from 0 to 1, filtered bilinearly with the image repeating in both directions; UV (0, 0) is the image's top-left corner as in glTF.
func (m *furMask) sampleImage(uv math3d.Vec2) float32 {
	u, v := float64(uv.X), float64(uv.Y)
	if math.IsNaN(u) || math.IsInf(u, 0) || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	u -= math.Floor(u)
	v -= math.Floor(v)
	x := float64(u*float64(m.w)) - 0.5
	y := float64(v*float64(m.h)) - 0.5
	x0, y0 := math.Floor(x), math.Floor(y)
	fx, fy := x-x0, y-y0
	wrap := func(i, n int) int { return ((i % n) + n) % n }
	ix0, iy0 := wrap(int(x0), m.w), wrap(int(y0), m.h)
	ix1, iy1 := wrap(ix0+1, m.w), wrap(iy0+1, m.h)
	v00 := float64(m.values[iy0*m.w+ix0])
	v10 := float64(m.values[iy0*m.w+ix1])
	v01 := float64(m.values[iy1*m.w+ix0])
	v11 := float64(m.values[iy1*m.w+ix1])
	top := v00 + float64(fx*(v10-v00))
	bottom := v01 + float64(fx*(v11-v01))
	val := float64(top+float64(fy*(bottom-top))) / 65535
	return float32(min(max(val, 0), 1))
}

// sample returns m's value, from 0 to 1, for a root at barycentric weights wA, wB, wC of a triangle whose corners hold the vertex-color values corners and whose interpolated UV is uv.
func (m *furMask) sample(corners [3]float32, uv math3d.Vec2, wA, wB, wC float32) float32 {
	if m.vertex {
		v := float32(float32(corners[0]*wA)+float32(corners[1]*wB)) + float32(corners[2]*wC)
		return min(max(v, 0), 1)
	}
	return m.sampleImage(uv)
}

// loadFurMask resolves the fur mask m, the FurDoc field named field such as "densityMap", decoding its image through the builder's ImageResolver.
func (b *builder) loadFurMask(field string, m sceneformat.FurMaskDoc) (furMask, error) {
	if !m.IsSet() {
		return furMask{}, nil
	}
	channel := furMaskChannel(m.Channel)
	if strings.HasPrefix(m.Channel, "vertex.") {
		return furMask{set: true, vertex: true, channel: channel}, nil
	}
	fail := func(err error) (furMask, error) {
		return furMask{}, &objectFieldError{field: "fur", path: []string{field, "image"}, err: err}
	}
	ir, ok := b.models.(ImageResolver)
	if !ok {
		return fail(fmt.Errorf("fur.%s.image requires a ModelResolver that is also an ImageResolver", field))
	}
	img, err := ir.Image(m.Image)
	if err != nil {
		return fail(err)
	}
	mask, err := newFurImageMask(img, channel)
	if err != nil {
		return fail(fmt.Errorf("fur.%s.image %q: %w", field, m.Image, err))
	}
	return mask, nil
}

// furSceneDown returns the unit direction of the scene's -Y in n's local space, undoing the rotation and scale of n and each of its ancestors with FMA-free float64 arithmetic so amd64 and arm64 agree bit for bit. It reports false when a scale of 0 or a degenerate rotation leaves no direction.
func furSceneDown(n *scene3d.Node) (math3d.Vec3, bool) {
	var chain []*scene3d.Node
	for cur := n; cur != nil; cur = cur.Parent() {
		chain = append(chain, cur)
	}
	x, y, z := 0.0, -1.0, 0.0
	finite := func(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
	for i := len(chain) - 1; i >= 0; i-- {
		tr := chain[i].Local
		qx, qy, qz, qw := float64(tr.Rot.X), float64(tr.Rot.Y), float64(tr.Rot.Z), float64(tr.Rot.W)
		l := math.Sqrt(float64(float64(qx*qx)+float64(qy*qy)) + float64(float64(qz*qz)+float64(qw*qw)))
		if !(l > 0) || !finite(l) {
			return math3d.Vec3{}, false
		}
		// The conjugate of the normalized rotation undoes it.
		qx, qy, qz, qw = -qx/l, -qy/l, -qz/l, qw/l
		tx := 2 * float64(float64(qy*z)-float64(qz*y))
		ty := 2 * float64(float64(qz*x)-float64(qx*z))
		tz := 2 * float64(float64(qx*y)-float64(qy*x))
		rx := float64(x+float64(qw*tx)) + float64(float64(qy*tz)-float64(qz*ty))
		ry := float64(y+float64(qw*ty)) + float64(float64(qz*tx)-float64(qx*tz))
		rz := float64(z+float64(qw*tz)) + float64(float64(qx*ty)-float64(qy*tx))
		sx, sy, sz := float64(tr.Scale.X), float64(tr.Scale.Y), float64(tr.Scale.Z)
		if sx == 0 || sy == 0 || sz == 0 {
			return math3d.Vec3{}, false
		}
		x, y, z = rx/sx, ry/sy, rz/sz
		if !finite(x) || !finite(y) || !finite(z) {
			return math3d.Vec3{}, false
		}
	}
	l := math.Sqrt(float64(float64(x*x)+float64(y*y)) + float64(z*z))
	if !(l > 0) || !finite(l) {
		return math3d.Vec3{}, false
	}
	return math3d.Vec3{X: float32(x / l), Y: float32(y / l), Z: float32(z / l)}, true
}

// buildObjectFurs generates static fur strands after any subdivision and deform have shaped the object's drawables, sharing the generated StrandSet across array copies unless gravity, which depends on each copy's orientation, bends them.
func (b *builder) buildObjectFurs(o *sceneformat.ObjectDoc, copies []furCopyRange) error {
	var groom furGroom
	var err error
	if groom.density, err = b.loadFurMask("densityMap", o.Fur.DensityMap); err != nil {
		return err
	}
	if groom.length, err = b.loadFurMask("lengthMap", o.Fur.LengthMap); err != nil {
		return err
	}
	share := o.Fur.Gravity == 0
	var sharedFur *Fur
	for _, c := range copies {
		if sharedFur == nil || !share {
			before := len(b.built.Furs)
			if err := b.buildFur(o, c.node, b.built.Drawables[c.start:c.end], groom); err != nil {
				return err
			}
			if len(b.built.Furs) > before {
				sharedFur = b.built.Furs[len(b.built.Furs)-1]
			}
			continue
		}
		cp := *sharedFur
		cp.Node = c.node
		c.node.SetAttachment(FurAttachmentKey, &cp)
		b.built.Furs = append(b.built.Furs, &cp)
	}
	return nil
}

// buildFur generates deterministic local-space strands scattered over drawables (all belonging to rootNode's object or array copy) and attaches the resulting *Fur to rootNode and Built.Furs.
func (b *builder) buildFur(o *sceneformat.ObjectDoc, rootNode *scene3d.Node, drawables []*Drawable, groom furGroom) error {
	if o.Fur == nil || len(drawables) == 0 {
		return nil
	}
	if o.Fur.Gravity > 0 {
		groom.down, groom.hasDown = furSceneDown(rootNode)
	}
	strands, bounds, err := scatterFurStrands(drawables, rootNode, o.Fur, &groom)
	if err != nil {
		return err
	}
	if strands.Count() == 0 {
		return nil
	}
	visRange := o.VisibilityRange
	if o.Fur.VisibilityRange != (sceneformat.VisibilityRangeDoc{}) {
		visRange = &o.Fur.VisibilityRange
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
		VisibilityRange: visibilityRangeFromDoc(visRange),
		ExtraCullMargin: o.ExtraCullMargin,
		SkipOcclusion:   o.SkipOcclusion,
	}
	rootNode.SetAttachment(FurAttachmentKey, f)
	b.built.Furs = append(b.built.Furs, f)
	return nil
}

// scatterFurStrands samples doc.Count strands by triangle area over drawables in rootNode's local space using FMA-free arithmetic so amd64 and arm64 produce bit-for-bit identical roots and polylines, then combs, bends, masks and clumps them as doc and groom say. groom may be nil for an ungroomed fur.
func scatterFurStrands(drawables []*Drawable, rootNode *scene3d.Node, doc *sceneformat.FurDoc, groom *furGroom) (render3d.StrandSet, math3d.AABB, error) {
	if !furDocValidForScatter(doc) {
		return render3d.StrandSet{}, math3d.AABBEmpty(), nil
	}
	if groom == nil {
		groom = &furGroom{}
	}
	combed := !doc.Comb.IsZero()
	tangentComb := combed && doc.CombSpace == sceneformat.FurCombSpaceTangent
	density, length := &groom.density, &groom.length
	imageMasks := (density.set && !density.vertex) || (length.set && !length.vertex)
	needUV := tangentComb || imageMasks
	needColors := (density.set && density.vertex) || (length.set && length.vertex)
	// uvField and colorField name the first field that needs UVs or vertex colors, for the error when a mesh part lacks them.
	uvField, colorField := "lengthMap", "lengthMap"
	switch {
	case tangentComb:
		uvField = "combSpace"
	case density.set && !density.vertex:
		uvField = "densityMap"
	}
	if density.set && density.vertex {
		colorField = "densityMap"
	}

	var tris []furSurfaceTri
	var cdf []float64
	var totalArea2 float64

	addTri := func(a, b, c, na, nb, nc math3d.Vec3, hasVertNormals bool, attrs furTriAttrs) {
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
		tri := furSurfaceTri{a: a, b: b, c: c, na: na, nb: nb, nc: nc, fn: fn, attrs: attrs}
		if tangentComb {
			tri.tangent, tri.bitangent, tri.hasTangent = detUVTangents(abX, abY, abZ, acX, acY, acZ, attrs.uv)
		}
		totalArea2 += area2
		tris = append(tris, tri)
		cdf = append(cdf, totalArea2)
	}

	for _, d := range drawables {
		if d == nil || d.LODLevel() > 0 {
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
			part := &d.Parts[pi]
			m := &part.Mesh
			pos := m.Positions
			nrms := m.Normals
			hasN := len(nrms) == len(pos)
			if needUV && len(m.UVs) != len(pos) {
				return render3d.StrandSet{}, math3d.AABBEmpty(), furNeedsError(uvField, "UVs")
			}
			colors := part.VertexColors
			if len(colors) != len(pos) {
				colors = m.LinearColors
			}
			if needColors && len(colors) != len(pos) {
				return render3d.StrandSet{}, math3d.AABBEmpty(), furNeedsError(colorField, "vertex colors (glTF COLOR_0)")
			}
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
			attrsOf := func(i0, i1, i2 uint32) furTriAttrs {
				var at furTriAttrs
				for ci, idx := range [3]uint32{i0, i1, i2} {
					if needUV {
						at.uv[ci] = m.UVs[idx]
					}
					if density.vertex {
						at.density[ci] = furColorChannel(colors[idx], density.channel)
					}
					if length.vertex {
						at.length[ci] = furColorChannel(colors[idx], length.channel)
					}
				}
				return at
			}
			if len(m.Indices) == 0 {
				for i := 0; i+2 < len(pos); i += 3 {
					i0, i1, i2 := uint32(i), uint32(i+1), uint32(i+2)
					addTri(xformPos(i0), xformPos(i1), xformPos(i2), xformNrm(i0), xformNrm(i1), xformNrm(i2), hasN, attrsOf(i0, i1, i2))
				}
			} else {
				nPos := uint32(len(pos))
				for i := 0; i+2 < len(m.Indices); i += 3 {
					i0, i1, i2 := m.Indices[i], m.Indices[i+1], m.Indices[i+2]
					if i0 >= nPos || i1 >= nPos || i2 >= nPos {
						continue
					}
					addTri(xformPos(i0), xformPos(i1), xformPos(i2), xformNrm(i0), xformNrm(i1), xformNrm(i2), hasN, attrsOf(i0, i1, i2))
				}
			}
		}
	}

	if len(tris) == 0 || !(totalArea2 > 0) || math.IsNaN(totalArea2) || math.IsInf(totalArea2, 0) {
		return render3d.StrandSet{}, math3d.AABBEmpty(), nil
	}

	count := doc.Count
	segs := doc.EffectiveSegments()
	nPts := segs + 1
	rootW := doc.EffectiveRootWidth()
	tipW := doc.TipWidth
	comb := math3d.Vec3{X: doc.Comb[0], Y: doc.Comb[1], Z: doc.Comb[2]}
	gravity := doc.Gravity > 0 && groom.hasDown

	points := make([]math3d.Vec3, 0, count*nPts)
	normals := make([]math3d.Vec3, 0, count)

	rng := random.New(doc.Seed)
	invSegs := float32(1) / float32(segs)

	for range count {
		u := rng.Float64() * totalArea2
		idx := sort.SearchFloat64s(cdf, u)
		if idx >= len(tris) {
			idx = len(tris) - 1
		}
		tri := &tris[idx]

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

		var uv math3d.Vec2
		if needUV {
			uv = math3d.Vec2{
				X: float32(float32(tri.attrs.uv[0].X*wA)+float32(tri.attrs.uv[1].X*wB)) + float32(tri.attrs.uv[2].X*wC),
				Y: float32(float32(tri.attrs.uv[0].Y*wA)+float32(tri.attrs.uv[1].Y*wB)) + float32(tri.attrs.uv[2].Y*wC),
			}
		}
		if density.set {
			// The keep draw is taken only when a density map is set, so every other fur keeps its strands bit for bit.
			uKeep := rng.Float32()
			if !(uKeep < density.sample(tri.attrs.density, uv, wA, wB, wC)) {
				continue
			}
		}

		lenScale := float32(1.0) - float32(doc.LengthVariation*uLen)
		strandLen := float32(doc.Length * lenScale)
		if length.set {
			scale := length.sample(tri.attrs.length, uv, wA, wB, wC)
			if !(scale > 0) {
				continue
			}
			strandLen = float32(strandLen * scale)
		}

		dir := surfN
		if combed {
			dir = combFurDirection(surfN, comb, tri, tangentComb)
		}
		if doc.NormalJitter > 0 {
			t1, t2 := detTangentBasis(dir)
			angle := float64(doc.NormalJitter) * (math.Pi * 0.5) * math.Sqrt(uTilt)
			az := 2.0 * math.Pi * uAz
			sinA := float32(detmath.Sin(angle))
			cosA := float32(detmath.Cos(angle))
			sinAz := float32(detmath.Sin(az))
			cosAz := float32(detmath.Cos(az))

			tx := detmath.MulAdd32(t1.X, cosAz, float32(t2.X*sinAz))
			ty := detmath.MulAdd32(t1.Y, cosAz, float32(t2.Y*sinAz))
			tz := detmath.MulAdd32(t1.Z, cosAz, float32(t2.Z*sinAz))

			dx := detmath.MulAdd32(dir.X, cosA, float32(tx*sinA))
			dy := detmath.MulAdd32(dir.Y, cosA, float32(ty*sinA))
			dz := detmath.MulAdd32(dir.Z, cosA, float32(tz*sinA))
			if jDir, ok := detNorm3(math3d.Vec3{X: dx, Y: dy, Z: dz}); ok {
				dir = jDir
			}
		}

		normals = append(normals, surfN)
		droopLen := float32(doc.Droop * strandLen)
		gravityLen := float32(doc.Gravity * strandLen)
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
			if gravity {
				fall := float32(gravityLen * float32(t*t))
				p.X += float32(groom.down.X * fall)
				p.Y += float32(groom.down.Y * fall)
				p.Z += float32(groom.down.Z * fall)
			}
			points = append(points, p)
		}
	}

	if len(normals) == 0 {
		return render3d.StrandSet{}, math3d.AABBEmpty(), nil
	}
	if c := doc.Clump; c.Count > 0 && c.Strength > 0 {
		clumpFurStrands(points, nPts, c.Count, c.Strength, invSegs)
	}

	bounds := math3d.AABBEmpty()
	for _, p := range points {
		bounds = bounds.ExpandPoint(p)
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
	}, bounds, nil
}

// furNeedsError reports that the FurDoc field needs mesh data, UVs or vertex colors, that a part of the object's mesh lacks.
func furNeedsError(field, what string) error {
	return &objectFieldError{field: "fur", path: []string{field}, err: fmt.Errorf("fur.%s needs %s on every part of the object's mesh", field, what)}
}

// furColorChannel returns channel 0 to 3 (r, g, b, a) of the linear vertex color c.
func furColorChannel(c math3d.Vec4, channel int) float32 {
	switch channel {
	case 0:
		return c.X
	case 1:
		return c.Y
	case 2:
		return c.Z
	default:
		return c.W
	}
}

// detUVTangents returns the unit UV tangent and bitangent of the triangle with edges ab and ac and corner UVs uv, and false when its UVs are degenerate.
func detUVTangents(abX, abY, abZ, acX, acY, acZ float64, uv [3]math3d.Vec2) (math3d.Vec3, math3d.Vec3, bool) {
	du1 := float64(uv[1].X) - float64(uv[0].X)
	dv1 := float64(uv[1].Y) - float64(uv[0].Y)
	du2 := float64(uv[2].X) - float64(uv[0].X)
	dv2 := float64(uv[2].Y) - float64(uv[0].Y)
	det := detmath.MulSub64(du1, dv2, float64(du2*dv1))
	if !(math.Abs(det) > 1e-20) || math.IsNaN(det) || math.IsInf(det, 0) {
		return math3d.Vec3{}, math3d.Vec3{}, false
	}
	tangent, okT := detNorm3(math3d.Vec3{
		X: float32(detmath.MulSub64(abX, dv2, float64(acX*dv1)) / det),
		Y: float32(detmath.MulSub64(abY, dv2, float64(acY*dv1)) / det),
		Z: float32(detmath.MulSub64(abZ, dv2, float64(acZ*dv1)) / det),
	})
	bitangent, okB := detNorm3(math3d.Vec3{
		X: float32(detmath.MulSub64(acX, du1, float64(abX*du2)) / det),
		Y: float32(detmath.MulSub64(acY, du1, float64(abY*du2)) / det),
		Z: float32(detmath.MulSub64(acZ, du1, float64(abZ*du2)) / det),
	})
	return tangent, bitangent, okT && okB
}

// detDot3 returns the FMA-free dot product of a and b.
func detDot3(a, b math3d.Vec3) float32 {
	return float32(float32(a.X*b.X)+float32(a.Y*b.Y)) + float32(a.Z*b.Z)
}

// detTangentPart returns the part of v perpendicular to the unit normal n.
func detTangentPart(v, n math3d.Vec3) math3d.Vec3 {
	d := detDot3(v, n)
	return math3d.Vec3{
		X: v.X - float32(d*n.X),
		Y: v.Y - float32(d*n.Y),
		Z: v.Z - float32(d*n.Z),
	}
}

// combFurDirection returns the unit growth direction of a strand whose root has unit normal n on tri: n plus the part of comb tangent to the surface, where comb is in object space or, with tangentSpace, in tri's UV tangent frame. A root whose triangle has no usable UV frame keeps n.
func combFurDirection(n, comb math3d.Vec3, tri *furSurfaceTri, tangentSpace bool) math3d.Vec3 {
	var lean math3d.Vec3
	if tangentSpace {
		if !tri.hasTangent {
			return n
		}
		t, okT := detNorm3(detTangentPart(tri.tangent, n))
		b, okB := detNorm3(detTangentPart(tri.bitangent, n))
		if okT {
			lean = math3d.Vec3{X: float32(comb.X * t.X), Y: float32(comb.X * t.Y), Z: float32(comb.X * t.Z)}
		}
		if okB {
			lean = math3d.Vec3{X: lean.X + float32(comb.Y*b.X), Y: lean.Y + float32(comb.Y*b.Y), Z: lean.Z + float32(comb.Y*b.Z)}
		}
	} else {
		lean = detTangentPart(comb, n)
	}
	if dir, ok := detNorm3(math3d.Vec3{X: n.X + lean.X, Y: n.Y + lean.Y, Z: n.Z + lean.Z}); ok {
		return dir
	}
	return n
}

// clumpFurStrands gathers the strands of points (nPts points each) into tufts: the first guides strands are the tufts' guides, and every other strand's point k is pulled toward its nearest-rooted guide's point k by strength times k*invSegs, so roots stay and tips move the most.
func clumpFurStrands(points []math3d.Vec3, nPts, guides int, strength, invSegs float32) {
	n := len(points) / nPts
	if guides >= n {
		return
	}
	tree := newFurGuideTree(points, nPts, guides)
	segs := nPts - 1
	for s := guides; s < n; s++ {
		base := s * nPts
		g := tree.nearest(points[base]) * nPts
		for k := 1; k < nPts; k++ {
			t := float32(k) * invSegs
			if k == segs {
				t = 1
			}
			w := float32(strength * t)
			p, q := points[base+k], points[g+k]
			points[base+k] = math3d.Vec3{
				X: p.X + float32(w*float32(q.X-p.X)),
				Y: p.Y + float32(w*float32(q.Y-p.Y)),
				Z: p.Z + float32(w*float32(q.Z-p.Z)),
			}
		}
	}
}

// furGuideTree is a k-d tree over the roots of the first strands of a fur, its clump guides, for nearest-root queries that break ties toward the lower strand index so the result never depends on the tree's shape.
type furGuideTree struct {
	roots []math3d.Vec3
	order []int32
}

func newFurGuideTree(points []math3d.Vec3, nPts, guides int) *furGuideTree {
	t := &furGuideTree{roots: make([]math3d.Vec3, guides), order: make([]int32, guides)}
	for g := range guides {
		t.roots[g] = points[g*nPts]
		t.order[g] = int32(g)
	}
	t.build(0, guides, 0)
	return t
}

func furAxis(p math3d.Vec3, axis int) float32 {
	switch axis {
	case 0:
		return p.X
	case 1:
		return p.Y
	default:
		return p.Z
	}
}

func (t *furGuideTree) build(lo, hi, depth int) {
	if hi-lo <= 1 {
		return
	}
	axis := depth % 3
	slices.SortFunc(t.order[lo:hi], func(a, b int32) int {
		if c := cmp.Compare(furAxis(t.roots[a], axis), furAxis(t.roots[b], axis)); c != 0 {
			return c
		}
		return cmp.Compare(a, b)
	})
	mid := (lo + hi) / 2
	t.build(lo, mid, depth+1)
	t.build(mid+1, hi, depth+1)
}

// nearest returns the index of the guide whose root is nearest p.
func (t *furGuideTree) nearest(p math3d.Vec3) int {
	best, bestD2 := int32(-1), math.Inf(1)
	var search func(lo, hi, depth int)
	search = func(lo, hi, depth int) {
		if lo >= hi {
			return
		}
		mid := (lo + hi) / 2
		i := t.order[mid]
		r := t.roots[i]
		dx := float64(p.X) - float64(r.X)
		dy := float64(p.Y) - float64(r.Y)
		dz := float64(p.Z) - float64(r.Z)
		d2 := float64(float64(dx*dx)+float64(dy*dy)) + float64(dz*dz)
		if d2 < bestD2 || (d2 == bestD2 && i < best) {
			best, bestD2 = i, d2
		}
		axis := depth % 3
		diff := float64(furAxis(p, axis)) - float64(furAxis(r, axis))
		if diff < 0 {
			search(lo, mid, depth+1)
			if float64(diff*diff) <= bestD2 {
				search(mid+1, hi, depth+1)
			}
		} else {
			search(mid+1, hi, depth+1)
			if float64(diff*diff) <= bestD2 {
				search(lo, mid, depth+1)
			}
		}
	}
	search(0, len(t.order), 0)
	return int(best)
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
	if !finite(doc.Gravity) || doc.Gravity < 0 || doc.Gravity > 1 {
		return false
	}
	for _, c := range doc.Comb {
		if !finite(c) {
			return false
		}
	}
	if c := doc.Clump; c != (sceneformat.FurClumpDoc{}) && (c.Count < 1 || c.Count > sceneformat.MaxFurCount || !finite(c.Strength) || c.Strength <= 0 || c.Strength > 1) {
		return false
	}
	return true
}

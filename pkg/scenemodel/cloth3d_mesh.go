package scenemodel

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// clothMesh is the state of a mesh cloth (cloth3d mesh): the drawing node it took over and, per welded vertex (a run of mesh vertices at the same rest position, one particle), the rest geometry and skin influences its anchors are posed from.
type clothMesh struct {
	// node draws the cloth; a rigid mesh's anchors follow its world transform.
	node *scene3d.Node
	// skin is the skin the mesh was drawn with, or nil for a rigid mesh; joints and weights hold each welded vertex's influences on it.
	skin    *Skin
	joints  [][4]uint16
	weights []math3d.Vec4
	// restPos and restNrm are each welded vertex's rest position and outward normal in the mesh's space (bind space for a skinned mesh).
	restPos, restNrm []math3d.Vec3
	// weld maps each mesh vertex to its welded vertex.
	weld []int
	// tris are the mesh's triangles over welded vertices, without the ones that weld to fewer than three corners.
	tris [][3]int
	// maxDist and backstop are each welded vertex's max distance and backstop distance in meters, nil when the cloth3d component names no attribute for them.
	maxDist, backstop []float32
	// first is the index of the first welded vertex's particle in the SoftWorld, and anchors that of its anchor, or -1 when the cloth has none.
	first, anchors int
	// from is the world pose the anchors moved from during the last steps, and to the pose they move to next.
	from, to clothPose

	matBuf             []math3d.Mat4
	localPos, localNrm []math3d.Vec3
}

// clothPose is a world position and unit normal per welded vertex.
type clothPose struct {
	pos, nrm []math3d.Vec3
}

// takeOverClothMesh resolves pc's cloth3d mesh to the drawable of a drawing node, makes that drawable's one part the cloth's deforming mesh, and returns what the cloth needs to simulate it. The drawable stops being skinned and morphed: the cloth writes its vertices from then on.
func (b *builder) takeOverClothMesh(pc pendingCloth) (*clothMesh, error) {
	c, cfg := pc.cloth, pc.cfg
	fail := func(format string, args ...any) error {
		return fmt.Errorf("scenemodel: object %q cloth3d mesh %q: %s", c.Object, cfg.Mesh, fmt.Sprintf(format, args...))
	}
	n := b.built.Node(cfg.Mesh)
	if n == nil {
		return nil, fail("names no scene object or model node")
	}
	d, _ := scene3d.AttachmentAs[*Drawable](n, AttachmentKey)
	if d == nil || len(d.Parts) == 0 {
		return nil, fail("draws nothing")
	}
	if len(d.Parts) != 1 {
		return nil, fail("draws %d primitives; a mesh cloth needs a node that draws one", len(d.Parts))
	}
	p := &d.Parts[0]
	if p.cloth != nil {
		return nil, fail("is already simulated by the cloth3d of object %q", p.cloth.Object)
	}
	if d.Skin != nil && d.Skin.WorldSpace {
		return nil, fail("is envelope-skinned through skin; point cloth3d at a glTF-skinned or rigid mesh")
	}
	if _, ok := n.WorldMatrix().Inverse(); !ok {
		return nil, fail("has a singular world transform")
	}
	rest := &p.Mesh
	nv := len(rest.Positions)

	m := &clothMesh{node: n, anchors: -1, weld: make([]int, nv)}
	firstVertex := make([]int, 0, nv)
	welded := make(map[math3d.Vec3]int, nv)
	for v, pos := range rest.Positions {
		k, ok := welded[pos]
		if !ok {
			k = len(m.restPos)
			welded[pos] = k
			m.restPos = append(m.restPos, pos)
			firstVertex = append(firstVertex, v)
		}
		m.weld[v] = k
	}
	corners := rest.Indices
	if len(corners) == 0 {
		corners = make([]uint32, nv-nv%3)
		for i := range corners {
			corners[i] = uint32(i)
		}
	}
	for i := 0; i+2 < len(corners); i += 3 {
		t := [3]int{m.weld[corners[i]], m.weld[corners[i+1]], m.weld[corners[i+2]]}
		if t[0] != t[1] && t[1] != t[2] && t[2] != t[0] {
			m.tris = append(m.tris, t)
		}
	}
	if len(m.tris) == 0 {
		return nil, fail("has no triangles")
	}

	nw := len(m.restPos)
	m.restNrm = make([]math3d.Vec3, nw)
	if len(rest.Normals) == nv {
		for v, k := range m.weld {
			m.restNrm[k] = m.restNrm[k].Add(rest.Normals[v])
		}
	}
	faceNrm := make([]math3d.Vec3, nw)
	for _, t := range m.tris {
		fn := m.restPos[t[1]].Sub(m.restPos[t[0]]).Cross(m.restPos[t[2]].Sub(m.restPos[t[0]]))
		for _, k := range t {
			faceNrm[k] = faceNrm[k].Add(fn)
		}
	}
	for k := range m.restNrm {
		if m.restNrm[k].LenSq() <= 1e-12 {
			m.restNrm[k] = faceNrm[k]
		}
		if m.restNrm[k].LenSq() > 1e-12 {
			m.restNrm[k] = m.restNrm[k].Norm()
		}
	}

	if d.Skin != nil && p.Skin != nil && len(p.Skin.Joints) == nv && len(p.Skin.Weights) == nv {
		m.skin = d.Skin
		m.joints = make([][4]uint16, nw)
		m.weights = make([]math3d.Vec4, nw)
		for k, v := range firstVertex {
			m.joints[k], m.weights[k] = p.Skin.Joints[v], p.Skin.Weights[v]
		}
	}

	readsColor := false
	var err error
	if cfg.MaxDistanceAttribute != "" {
		if m.maxDist, err = m.weldedValues(p, cfg.MaxDistanceAttribute, cfg.MaxDistanceScale, &readsColor); err != nil {
			return nil, fail("maxDistanceAttribute: %v", err)
		}
		for k, v := range m.maxDist {
			if v < 0 {
				return nil, fail("maxDistanceAttribute: vertex %d has a negative max distance %v", firstVertex[k], v)
			}
		}
	}
	if cfg.BackstopAttribute != "" {
		if m.backstop, err = m.weldedValues(p, cfg.BackstopAttribute, cfg.BackstopScale, &readsColor); err != nil {
			return nil, fail("backstopAttribute: %v", err)
		}
	}
	m.from = clothPose{pos: make([]math3d.Vec3, nw), nrm: make([]math3d.Vec3, nw)}
	m.to = clothPose{pos: make([]math3d.Vec3, nw), nrm: make([]math3d.Vec3, nw)}
	m.localPos = make([]math3d.Vec3, nw)
	m.localNrm = make([]math3d.Vec3, nw)
	m.pose(m.from)

	// The part keeps its surface but gets an unshared mesh the cloth rewrites in place. Tangents would go stale as the cloth deforms, so it draws without its normal map, as a grid cloth does; COLOR_0 read as constraint data is not drawn.
	mesh := *rest
	mesh.Positions = make([]math3d.Vec3, nv)
	mesh.Normals = make([]math3d.Vec3, nv)
	mesh.Tangents = nil
	vertexColors := p.VertexColors
	if readsColor {
		vertexColors, mesh.Colors, mesh.LinearColors = nil, nil, nil
	}
	mk := meshKey{cloth: c, valid: true}
	// Keeping the glTF material index lets material animation pointers and VRM expressions keep reaching the garment's own material.
	cp := Part{
		Mesh:              mesh,
		VertexColors:      vertexColors,
		MeshID:            b.meshID(mk),
		Material:          p.Material,
		MaterialID:        p.MaterialID,
		meshKey:           mk,
		materialKey:       p.materialKey,
		materialName:      p.materialName,
		gltfMatIndexPlus1: p.gltfMatIndexPlus1,
		cloth:             c,
	}
	if pc.hasMaterial {
		cp.Material, cp.MaterialID, cp.materialKey, cp.materialName, cp.gltfMatIndexPlus1 = pc.material, pc.materialID, pc.materialKey, "", 0
	}
	// A cloth has no inside, so both faces are always drawn and cast shadows.
	cp.Material.DoubleSided = true
	d.Parts[0] = cp
	d.Skin = nil
	d.morphRawNames, d.morphWeights = nil, nil
	if d.Shadow == render3d.ShadowOn {
		d.Shadow = render3d.ShadowDoubleSided
	}
	c.Node, c.Drawable = n, d
	return m, nil
}

// weldedValues returns the values the vertex attribute selector sel (sceneformat.ParseCloth3DVertexAttribute) gives p's vertices, times scale, one per welded vertex: the smallest of its vertices' values. It sets *readsColor when sel reads COLOR_0.
func (m *clothMesh) weldedValues(p *Part, sel string, scale float32, readsColor *bool) ([]float32, error) {
	name, comp, err := sceneformat.ParseCloth3DVertexAttribute(sel)
	if err != nil {
		return nil, err
	}
	nv := len(m.weld)
	var value func(v int) float32
	if name == "COLOR_0" {
		if len(p.VertexColors) != nv {
			return nil, fmt.Errorf("the mesh has no COLOR_0 vertex colors")
		}
		*readsColor = true
		value = func(v int) float32 {
			return [4]float32{p.VertexColors[v].X, p.VertexColors[v].Y, p.VertexColors[v].Z, p.VertexColors[v].W}[comp]
		}
	} else {
		a, ok := p.Mesh.Custom[name]
		if !ok {
			return nil, fmt.Errorf("the mesh has no vertex attribute %q", name)
		}
		if comp >= a.Components || len(a.Data) != a.Components*nv {
			return nil, fmt.Errorf("vertex attribute %q has %d components per vertex, so %q reads none", name, a.Components, sel)
		}
		value = func(v int) float32 { return a.Data[v*a.Components+comp] }
	}
	out := make([]float32, len(m.restPos))
	seen := make([]bool, len(m.restPos))
	for v, k := range m.weld {
		x := value(v) * scale
		if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
			return nil, fmt.Errorf("vertex %d value %v times scale %v is not finite", v, value(v), scale)
		}
		if !seen[k] || x < out[k] {
			out[k], seen[k] = x, true
		}
	}
	return out, nil
}

// addParticles adds a particle per welded vertex of m to sw at its current pose, a distance constraint per edge, a bending constraint per pair of triangles sharing an edge, contact triangles when cfg asks for mesh contact, and an anchor per welded vertex when the cloth reads a max distance or backstop. A welded vertex with max distance 0 is pinned to its anchor.
func (m *clothMesh) addParticles(c *Cloth, sw *physics3d.SoftWorld, cfg sceneformat.Cloth3DConfig) {
	nw := len(m.restPos)
	m.first = len(sw.Particles)
	invMass := float32(nw) / cfg.Mass
	aero := clothAero(cfg)
	for k, pos := range m.from.pos {
		p := physics3d.Particle{
			Pos:      physVec(pos),
			InvMass:  invMass,
			Radius:   cfg.ParticleRadius,
			Friction: cfg.Friction,
			Pinned:   m.maxDist != nil && m.maxDist[k] == 0,
			Layer:    cfg.Layer,
			Mask:     cfg.Mask,
		}
		if c.group != nil {
			if !aero {
				p.Wind = cfg.Wind
			}
			p.Damping = cfg.Damping
		}
		sw.AddParticle(p)
	}
	c.Particles = make([]int, len(m.weld))
	for v, k := range m.weld {
		c.Particles[v] = m.first + k
	}

	// Each edge keeps the orientation and opposite corner of the first triangle that has it, and the opposite corner of the second, in the order the triangles list them.
	type edge struct {
		a, b, opp1, opp2, count int
	}
	var edges []edge
	edgeAt := make(map[[2]int]int, 3*len(m.tris))
	for _, t := range m.tris {
		for e := range 3 {
			a, b, opp := t[e], t[(e+1)%3], t[(e+2)%3]
			key := [2]int{min(a, b), max(a, b)}
			if i, ok := edgeAt[key]; ok {
				if edges[i].count == 1 {
					edges[i].opp2 = opp
				}
				edges[i].count++
				continue
			}
			edgeAt[key] = len(edges)
			edges = append(edges, edge{a: a, b: b, opp1: opp, count: 1})
		}
	}
	for _, e := range edges {
		sw.AddDistance(m.first+e.a, m.first+e.b, -1, cfg.StretchCompliance)
	}
	if !cfg.DisableBending {
		for _, e := range edges {
			if e.count == 2 {
				sw.AddBending(m.first+e.a, m.first+e.b, m.first+e.opp1, m.first+e.opp2, cfg.BendCompliance)
			}
		}
	}
	if aero {
		tris := make([][3]int, len(m.tris))
		for i, t := range m.tris {
			tris[i] = [3]int{m.first + t[0], m.first + t[1], m.first + t[2]}
		}
		sw.AeroSurfaces = append(sw.AeroSurfaces, clothAeroSurface(cfg, tris))
	}
	if cfg.MeshSelfContact || c.group != nil {
		for _, t := range m.tris {
			sw.ContactTriangles = append(sw.ContactTriangles, [3]int{m.first + t[0], m.first + t[1], m.first + t[2]})
		}
	}
	if m.maxDist == nil && m.backstop == nil {
		return
	}
	m.anchors = len(sw.Anchors)
	for k := range nw {
		maxDist := float32(-1)
		if m.maxDist != nil {
			maxDist = m.maxDist[k]
		}
		ai := sw.AddAnchor(m.first+k, physVec(m.from.pos[k]), physVec(m.from.nrm[k]), maxDist)
		if m.backstop != nil {
			sw.Anchors[ai].Backstop = true
			sw.Anchors[ai].BackstopDistance = m.backstop[k]
		}
	}
	// The first step moves the anchors from the build pose; otherwise Step would start them at the first step's target and pinned vertices would jump there in one substep. Nothing has stepped yet, so the anchors of other cloths in the same contact group start from their build pose too.
	sw.SnapAnchors()
}

// pose writes each welded vertex's current world position and unit normal into dst: skinned by the current world transforms of the skin's joints, or placed by the node's world transform for a rigid mesh.
func (m *clothMesh) pose(dst clothPose) {
	if m.skin != nil {
		m.matBuf = m.skin.JointMatrices(m.matBuf, nil)
	} else {
		m.matBuf = append(m.matBuf[:0], m.node.WorldMatrix())
	}
	rigid := math3d.Vec4{X: 1}
	for k, pos := range m.restPos {
		var js [4]uint16
		w := rigid
		if m.joints != nil {
			js, w = m.joints[k], m.weights[k]
		}
		dst.pos[k], dst.nrm[k] = render3d.SkinVertex(pos, m.restNrm[k], js, w, m.matBuf)
	}
}

// poseTarget reads the current pose into m.to, where the anchors move to over the next steps.
func (m *clothMesh) poseTarget() {
	m.pose(m.to)
}

// setAnchors sets m's anchors in sw to fraction frac of the way from m.from to m.to, exactly m.to at frac 1.
func (m *clothMesh) setAnchors(sw *physics3d.SoftWorld, frac float64) {
	f := float32(frac)
	for k := range m.restPos {
		a := &sw.Anchors[m.anchors+k]
		if frac >= 1 {
			a.Anchor, a.Normal = physVec(m.to.pos[k]), physVec(m.to.nrm[k])
			continue
		}
		a.Anchor = physVec(m.from.pos[k].Lerp(m.to.pos[k], f))
		n := m.from.nrm[k].Lerp(m.to.nrm[k], f)
		if n.LenSq() > 1e-12 {
			n = n.Norm()
		} else {
			n = m.to.nrm[k]
		}
		a.Normal = physVec(n)
	}
}

// reseat puts m's particles at rest on the current pose, with their anchors there too, for a reset.
func (m *clothMesh) reseat(sw *physics3d.SoftWorld) {
	m.pose(m.from)
	for k, pos := range m.from.pos {
		p := &sw.Particles[m.first+k]
		p.Pos, p.PrevPos, p.Vel = physVec(pos), physVec(pos), physics3d.Vec3{}
		if m.anchors >= 0 {
			a := &sw.Anchors[m.anchors+k]
			a.Anchor, a.Normal = physVec(pos), physVec(m.from.nrm[k])
		}
	}
}

// sync writes c's particle positions into its mesh in the drawing node's current space, with smooth normals shared across welded vertices, and updates the node's bounds.
func (m *clothMesh) sync(c *Cloth) {
	inv, ok := m.node.WorldMatrix().Inverse()
	if !ok {
		return
	}
	mesh := &c.Drawable.Parts[0].Mesh
	if len(mesh.Positions) != len(m.weld) || len(mesh.Normals) != len(m.weld) {
		return
	}
	particles := c.SoftWorld.Particles
	for k := range m.localPos {
		p := particles[m.first+k].Pos
		m.localPos[k] = inv.TransformPoint(math3d.Vec3{X: p.X, Y: p.Y, Z: p.Z})
	}
	clear(m.localNrm)
	for _, t := range m.tris {
		p0 := m.localPos[t[0]]
		fn := m.localPos[t[1]].Sub(p0).Cross(m.localPos[t[2]].Sub(p0))
		for _, k := range t {
			m.localNrm[k] = m.localNrm[k].Add(fn)
		}
	}
	for k, n := range m.localNrm {
		lenSq := n.LenSq()
		if lenSq <= 1e-12 || math.IsNaN(float64(lenSq)) || math.IsInf(float64(lenSq), 0) {
			m.localNrm[k] = math3d.Vec3{Y: 1}
		} else {
			m.localNrm[k] = n.Norm()
		}
	}
	bounds := math3d.AABBEmpty()
	for v, k := range m.weld {
		mesh.Positions[v] = m.localPos[k]
		mesh.Normals[v] = m.localNrm[k]
		bounds = bounds.ExpandPoint(m.localPos[k])
	}
	m.node.SetLocalBounds(bounds)
}

func physVec(v math3d.Vec3) physics3d.Vec3 {
	return physics3d.Vec3{X: v.X, Y: v.Y, Z: v.Z}
}

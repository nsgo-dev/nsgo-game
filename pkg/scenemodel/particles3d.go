package scenemodel

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// FollowRule controls which transform components an attached 3D particle emitter
// inherits from its target node or socket.
type FollowRule struct {
	Position bool
	Rotation bool
	Scale    bool
}

// DefaultFollowRule returns the default follow rule: follow position and rotation, ignore scale.
func DefaultFollowRule() FollowRule {
	return FollowRule{Position: true, Rotation: true, Scale: false}
}

func followRuleFromDoc(f *sceneformat.ParticlesFollowDoc) FollowRule {
	return FollowRule{
		Position: f.EffectivePosition(),
		Rotation: f.EffectiveRotation(),
		Scale:    f.EffectiveScale(),
	}
}

// Emitter3DMeshPass holds the resolved CPU meshes and material state for one `kind: mesh` draw pass on an [Emitter3D].
type Emitter3DMeshPass struct {
	Pass    particles.DrawPass3D
	Meshes  []particles.MeshData3D
	Texture *Texture
	Unlit   bool
}

// Emitter3D is a scene object's CPU-simulated 3D particle emitter, which runs a "gpu" definition with fallbackMaxParticles, when set, in place of maxParticles ([particles.CPUConfig3D]). The Node's world transform is sampled before each step and before drawing: it moves the emitter origin and composes the node rotation with the file's `rotation`, so world-space particles keep their existing positions while new ones spawn from the new pose, and local-space particles follow the node.
type Emitter3D struct {
	Object         string
	Node           *scene3d.Node
	Emitter        *particles.Emitter3D
	Texture        *Texture
	HasQuadPass    bool
	MeshPasses     []Emitter3DMeshPass
	Autostart      bool
	Running        bool
	OnFinished     string
	Finished       bool
	OnFinishedFunc func()
	// CullMargin pads the emitter's world-space visibility bounds on every side before frustum culling.
	CullMargin float32
	// Offscreen controls whether StepParticles continues simulating while outside the camera frustum: "simulate" (default) or "pause".
	Offscreen string
	// Attach is the optional node or socket path this emitter follows instead of its own Node.
	Attach string
	// Follow controls which transform components this emitter inherits from its node or attach target.
	Follow FollowRule

	started        bool
	offscreen      bool
	position       math3d.Vec3
	rotation       math3d.Quat
	attachNode     *scene3d.Node
	attachSocket   *Socket
	pendingPrewarm time.Duration
	docPath        []string
}

// Effect3D is a scene object's composite 3D particle effect backed by a [particles.EffectPlayer].
// Every 3D slot emitter in the effect follows the object's Node world transform and draws its billboard,
// mesh and trail passes in [Renderer].
type Effect3D struct {
	Object         string
	Node           *scene3d.Node
	Effect         *particles.Effect
	Player         *particles.EffectPlayer
	Slots          []*Emitter3D
	Autostart      bool
	Running        bool
	OnFinished     string
	Finished       bool
	OnFinishedFunc func()

	started bool
}

var errEmitterNotFound = errors.New("scenemodel: 3D particle emitter not found")

func (b *builder) particles3D(o *sceneformat.ObjectDoc, n *scene3d.Node, docPath []string) error {
	if o.Particles3D.Effect != "" {
		return b.particles3DEffect(o, n)
	}
	resolver, ok := b.models.(Particles3DResolver)
	if !ok {
		return &objectFieldError{field: "particles3d", path: []string{"file"}, err: fmt.Errorf("particles3d %q requires a ModelResolver that is also a Particles3DResolver", o.Particles3D.File)}
	}
	cfg, err := resolver.Particles3D(o.Particles3D.File)
	if err != nil {
		return &objectFieldError{field: "particles3d", path: []string{"file"}, err: err}
	}
	hasGeom := o.Mesh != "" || o.Model != "" || o.GridMap != "" || o.Terrain != "" || o.CSG != nil
	var objMat *Material
	if o.Material != "" && !hasGeom {
		mat, _, _, err := b.fileMaterial(o.Material)
		if err != nil {
			return &objectFieldError{field: "material", err: err}
		}
		objMat = &mat
	}
	tex, hasQuad, meshPasses, err := b.resolveParticles3DPasses(cfg, objMat, "file")
	if err != nil {
		return err
	}
	initCfg := cfg
	initCfg.Prewarm = 0
	em := &Emitter3D{
		Object:      o.ID,
		Node:        n,
		Emitter:     particles.NewEmitter3D(particles.CPUConfig3D(initCfg)),
		Texture:     tex,
		HasQuadPass: hasQuad,
		MeshPasses:  meshPasses,
		Autostart:   o.Particles3D.Autostart,
		Running:     o.Particles3D.Autostart,
		OnFinished:  o.Particles3D.OnFinished,
		CullMargin:  o.Particles3D.CullMargin,
		Offscreen:   o.Particles3D.EffectiveOffscreen(),
		Attach:      o.Particles3D.Attach,
		Follow:      followRuleFromDoc(o.Particles3D.Follow),
		started:     o.Particles3D.Autostart,
		position:    cfg.Position,
		rotation:    cfg.Rotation,
		docPath:     slices.Clone(docPath),
	}
	em.Emitter.Prewarm = cfg.Prewarm
	em.Emitter.SetWorldGravity(b.worldGravity3D)
	if em.Attach != "" {
		if cfg.Prewarm > 0 && em.Autostart {
			em.pendingPrewarm = cfg.Prewarm
		}
	} else {
		em.applyTransform()
		if cfg.Prewarm > 0 && em.Autostart {
			em.Emitter.Seek(cfg.Prewarm, particles.DefaultPrewarmStep)
		}
	}
	b.built.Emitters3D = append(b.built.Emitters3D, em)
	return nil
}

func (b *Built) resolveAttachTarget(attach string) (*scene3d.Node, *Socket, bool) {
	if b == nil || attach == "" {
		return nil, nil, false
	}
	if idx := strings.LastIndexByte(attach, '@'); idx >= 0 {
		base, sockName := attach[:idx], attach[idx+1:]
		if sockName == "" {
			return nil, nil, false
		}
		if base == "" {
			if s, ok := b.Socket(sockName); ok {
				return nil, s, true
			}
			return nil, nil, false
		}
		if n := b.Node(base); n != nil {
			if sn := n.Socket(sockName); sn != nil {
				return sn, nil, true
			}
		}
		if s, ok := b.Socket(base + "/" + sockName); ok {
			return nil, s, true
		}
		return nil, nil, false
	}
	if n := b.Node(attach); n != nil {
		return n, nil, true
	}
	if s, ok := b.Socket(attach); ok {
		return nil, s, true
	}
	if idx := strings.LastIndexByte(attach, '/'); idx > 0 && idx < len(attach)-1 {
		if n := b.Node(attach[:idx]); n != nil {
			if sn := n.Socket(attach[idx+1:]); sn != nil {
				return sn, nil, true
			}
		}
	}
	return nil, nil, false
}

func (b *builder) finalizeParticleAttachments() error {
	for _, em := range b.built.Emitters3D {
		if em == nil || em.Attach == "" {
			continue
		}
		node, sock, ok := b.built.resolveAttachTarget(em.Attach)
		if !ok {
			return &sceneformat.FieldError{
				Path: append(slices.Clip(em.docPath), "particles3d", "attach"),
				Err:  fmt.Errorf("scenemodel: object %q particles3d attach %q not found", em.Object, em.Attach),
			}
		}
		em.attachNode = node
		em.attachSocket = sock
		em.applyTransform()
		if em.pendingPrewarm > 0 && em.Emitter != nil {
			em.Emitter.Seek(em.pendingPrewarm, particles.DefaultPrewarmStep)
			em.pendingPrewarm = 0
		}
	}
	return nil
}

func (em *Emitter3D) effectiveCullMargin() float32 {
	if em == nil {
		return 0
	}
	m := em.CullMargin
	if !(m > 0) || math.IsInf(float64(m), 0) {
		return 0
	}
	return m
}

// Bounds returns the emitter's world-space visibility bounding box expanded by CullMargin,
// or (AABBEmpty, false) when the emitter has no fixed bounds and no live particles, trails, or child particles.
func (em *Emitter3D) Bounds() (math3d.AABB, bool) {
	if em == nil || em.Emitter == nil {
		return math3d.AABBEmpty(), false
	}
	b, ok := em.Emitter.Bounds()
	if !ok {
		return math3d.AABBEmpty(), false
	}
	if m := em.effectiveCullMargin(); m > 0 {
		pad := math3d.Vec3{X: m, Y: m, Z: m}
		b.Min = b.Min.Sub(pad)
		b.Max = b.Max.Add(pad)
	}
	return b, true
}

// OffscreenCulled reports whether the emitter was outside the camera frustum during the last visibility update.
func (em *Emitter3D) OffscreenCulled() bool {
	return em != nil && em.offscreen
}

// SetOffscreen overrides the emitter's off-screen culling state (used by offscreen: pause in StepParticles).
func (em *Emitter3D) SetOffscreen(offscreen bool) {
	if em != nil {
		em.offscreen = offscreen
	}
}

func (em *Emitter3D) testVisibility(frustum math3d.Frustum) bool {
	if em == nil || em.Emitter == nil {
		return false
	}
	if em.Node != nil && em.Node.SkipFrustumCull {
		return true
	}
	b, ok := em.Bounds()
	if !ok {
		p := em.Emitter.Position
		m := em.effectiveCullMargin()
		pad := math3d.Vec3{X: m, Y: m, Z: m}
		b = math3d.AABB{Min: p.Sub(pad), Max: p.Add(pad)}
	}
	return frustum.IntersectsAABB(b)
}

// UpdateParticlesVisibility updates each 3D emitter's off-screen state against cam's frustum.
// Renderer.Prepare and PrepareScene update this automatically each frame; headless callers can invoke it directly.
func (b *Built) UpdateParticlesVisibility(cam *scene3d.Camera) {
	if b == nil || cam == nil {
		return
	}
	frustum := cam.Frustum()
	for _, em := range b.Emitters3D {
		if em == nil || em.Emitter == nil {
			continue
		}
		em.applyTransform()
		if em.Offscreen == "pause" {
			em.offscreen = !em.testVisibility(frustum)
		} else {
			em.offscreen = false
		}
	}
}

func (b *builder) particles3DEffect(o *sceneformat.ObjectDoc, n *scene3d.Node) error {
	effResolver, ok := b.models.(EffectResolver)
	if !ok {
		return &objectFieldError{field: "particles3d", path: []string{"effect"}, err: fmt.Errorf("particles3d effect %q requires a ModelResolver that is also an EffectResolver", o.Particles3D.Effect)}
	}
	eff, err := effResolver.Effect(o.Particles3D.Effect)
	if err != nil {
		return &objectFieldError{field: "particles3d", path: []string{"effect"}, err: err}
	}
	objectEffect := *eff
	objectEffect.Params = maps.Clone(eff.Params)
	for _, name := range slices.Sorted(maps.Keys(o.Particles3D.Params)) {
		if err := objectEffect.SetParamValue(name, o.Particles3D.Params[name]); err != nil {
			return &objectFieldError{field: "particles3d", path: []string{"params", name}, err: err}
		}
	}
	var files particles.EffectFiles
	if pr, ok := b.models.(Particles3DResolver); ok {
		files.Particle3D = pr.Particles3D
	}
	if b.models != nil {
		files.MeshSurface3D = func(path string) (*particles.MeshSurface3D, error) {
			doc, err := b.models.Model(path)
			if err != nil {
				return nil, err
			}
			return particles.NewMeshSurface3D(doc.DrawableTriangles()), nil
		}
	}
	if br, ok := b.models.(BytesResolver); ok {
		files.ReadFile = br.Bytes
		files.Particle2D = func(path string) (particles.Config, error) {
			data, err := br.Bytes(path)
			if err != nil {
				return particles.Config{}, err
			}
			return particles.UnmarshalConfigYAML(data)
		}
	}
	player, err := particles.NewEffectPlayer(&objectEffect, files)
	if err != nil {
		return &objectFieldError{field: "particles3d", path: []string{"effect"}, err: err}
	}
	hasGeom := o.Mesh != "" || o.Model != "" || o.GridMap != "" || o.Terrain != "" || o.CSG != nil
	var objMat *Material
	if o.Material != "" && !hasGeom {
		mat, _, _, err := b.fileMaterial(o.Material)
		if err != nil {
			return &objectFieldError{field: "material", err: err}
		}
		objMat = &mat
	}
	rawSlots := player.Emitters3D()
	slots := make([]*Emitter3D, len(rawSlots))
	for i, raw := range rawSlots {
		cfg := raw.Config()
		tex, hasQuad, meshPasses, err := b.resolveParticles3DPasses(cfg, objMat, "effect")
		if err != nil {
			return err
		}
		slots[i] = &Emitter3D{
			Object:      fmt.Sprintf("%s[%d]", o.ID, i),
			Node:        n,
			Emitter:     raw,
			Texture:     tex,
			HasQuadPass: hasQuad,
			MeshPasses:  meshPasses,
			Autostart:   o.Particles3D.Autostart,
			Running:     o.Particles3D.Autostart,
		}
	}
	onFin := o.Particles3D.OnFinished
	if onFin == "" {
		onFin = objectEffect.OnFinished
	}
	ef := &Effect3D{
		Object:     o.ID,
		Node:       n,
		Effect:     &objectEffect,
		Player:     player,
		Slots:      slots,
		Autostart:  o.Particles3D.Autostart,
		Running:    o.Particles3D.Autostart,
		OnFinished: onFin,
		started:    o.Particles3D.Autostart,
	}
	ef.applyTransform()
	if ef.Autostart {
		ef.Player.Play(0, 0)
		ef.applyTransform()
	}
	b.built.Effects3D = append(b.built.Effects3D, ef)
	return nil
}

func (b *builder) resolveParticles3DPasses(cfg particles.Emitter3DConfig, objMat *Material, fieldKey string) (quadTex *Texture, hasQuad bool, meshPasses []Emitter3DMeshPass, err error) {
	if objMat != nil {
		quadTex = objMat.BaseColorTexture
	}
	if len(cfg.DrawPasses) == 0 {
		hasQuad = true
		return quadTex, hasQuad, nil, nil
	}
	for i, dp := range cfg.DrawPasses {
		switch dp.Kind {
		case particles.DrawPass3DQuad:
			hasQuad = true
			if quadTex == nil && dp.Material != "" {
				mat, _, _, err := b.fileMaterial(dp.Material)
				if err != nil {
					return nil, false, nil, &objectFieldError{field: "particles3d", path: []string{fieldKey}, err: err}
				}
				quadTex = mat.BaseColorTexture
			}
		case particles.DrawPass3DMesh:
			paths := dp.EffectiveMeshPaths()
			if len(paths) == 0 {
				return nil, false, nil, &objectFieldError{
					field: "particles3d",
					path:  []string{fieldKey},
					err:   fmt.Errorf("particles3d drawPasses[%d] (mesh) has no meshPath or meshPaths", i),
				}
			}
			if b.models == nil {
				return nil, false, nil, &objectFieldError{
					field: "particles3d",
					path:  []string{fieldKey},
					err:   fmt.Errorf("particles3d mesh pass %q requires a ModelResolver", paths[0]),
				}
			}
			meshes := make([]particles.MeshData3D, len(paths))
			for mi, mp := range paths {
				doc, err := b.models.Model(mp)
				if err != nil {
					return nil, false, nil, &objectFieldError{
						field: "particles3d",
						path:  []string{fieldKey},
						err:   fmt.Errorf("particles3d mesh pass %q: %w", mp, err),
					}
				}
				md := gltfDocToParticleMesh(doc)
				if len(md.Positions) == 0 {
					return nil, false, nil, &objectFieldError{
						field: "particles3d",
						path:  []string{fieldKey},
						err:   fmt.Errorf("particles3d mesh pass %q has no drawable triangles", mp),
					}
				}
				meshes[mi] = md
			}
			var mpTex *Texture
			var unlit bool
			if objMat != nil {
				mpTex = objMat.BaseColorTexture
				unlit = objMat.Unlit
			} else if dp.Material != "" {
				mat, _, _, err := b.fileMaterial(dp.Material)
				if err != nil {
					return nil, false, nil, &objectFieldError{field: "particles3d", path: []string{fieldKey}, err: err}
				}
				mpTex = mat.BaseColorTexture
				unlit = mat.Unlit
			}
			meshPasses = append(meshPasses, Emitter3DMeshPass{
				Pass:    dp,
				Meshes:  meshes,
				Texture: mpTex,
				Unlit:   unlit,
			})
		}
	}
	return quadTex, hasQuad, meshPasses, nil
}

func gltfDocToParticleMesh(doc *gltf.Document) particles.MeshData3D {
	if doc == nil {
		return particles.MeshData3D{}
	}
	var out particles.MeshData3D
	for _, ni := range doc.DrawableNodes() {
		node := &doc.Nodes[ni]
		world := node.WorldMatrix
		flip := world.Det() < 0
		normMat, hasNormMat := math3d.NormalMatrix(world)
		for _, prim := range doc.Meshes[node.Mesh].Primitives {
			count := len(prim.Positions)
			if prim.Indices != nil {
				count = len(prim.Indices)
			}
			at := func(i int) uint32 {
				if prim.Indices != nil {
					return prim.Indices[i]
				}
				return uint32(i)
			}
			base := uint32(len(out.Positions))
			idxStart := len(out.Indices)
			n := uint32(len(prim.Positions))
			added := false
			emit := func(a, b, c uint32) {
				if a >= n || b >= n || c >= n {
					return
				}
				if flip {
					b, c = c, b
				}
				out.Indices = append(out.Indices, base+a, base+b, base+c)
				added = true
			}
			switch prim.Mode {
			case gltf.ModeTriangles:
				for i := 0; i+2 < count; i += 3 {
					emit(at(i), at(i+1), at(i+2))
				}
			case gltf.ModeTriangleStrip:
				for i := 0; i+2 < count; i++ {
					if i%2 == 0 {
						emit(at(i), at(i+1), at(i+2))
					} else {
						emit(at(i+1), at(i), at(i+2))
					}
				}
			case gltf.ModeTriangleFan:
				for i := 1; i+1 < count; i++ {
					emit(at(0), at(i), at(i+1))
				}
			}
			if !added {
				continue
			}
			hasNorms := len(prim.Normals) == len(prim.Positions)
			hasUVs := len(prim.TexCoords0) == len(prim.Positions)
			for i, p := range prim.Positions {
				out.Positions = append(out.Positions, world.TransformPoint(p))
				var nrm math3d.Vec3
				if hasNorms {
					if hasNormMat {
						nrm = normMat.MulVec3(prim.Normals[i])
					} else {
						nrm = prim.Normals[i]
					}
					if l := nrm.Len(); l > 1e-6 {
						nrm = nrm.Scale(1 / l)
					} else {
						nrm = math3d.Vec3Up()
					}
				}
				out.Normals = append(out.Normals, nrm)
				if hasUVs {
					out.UVs = append(out.UVs, prim.TexCoords0[i])
				} else {
					out.UVs = append(out.UVs, math3d.Vec2{})
				}
			}
			if !hasNorms {
				// Accumulate area-weighted face normals for vertices without authored normals.
				for k := idxStart; k+2 < len(out.Indices); k += 3 {
					ia, ib, ic := out.Indices[k], out.Indices[k+1], out.Indices[k+2]
					pa, pb, pc := out.Positions[ia], out.Positions[ib], out.Positions[ic]
					fn := pb.Sub(pa).Cross(pc.Sub(pa))
					out.Normals[ia] = out.Normals[ia].Add(fn)
					out.Normals[ib] = out.Normals[ib].Add(fn)
					out.Normals[ic] = out.Normals[ic].Add(fn)
				}
				for vi := int(base); vi < len(out.Normals); vi++ {
					if l := out.Normals[vi].Len(); l > 1e-6 {
						out.Normals[vi] = out.Normals[vi].Scale(1 / l)
					} else {
						out.Normals[vi] = math3d.Vec3Up()
					}
				}
			}
		}
	}
	return out
}

// StepParticles advances every running emitter and composite effect by dt and ages stopped emitters without emitting.
// Emitters with Offscreen == "pause" that were outside the camera frustum are skipped without changing their particles or RNG state.
func (b *Built) StepParticles(dt time.Duration) {
	if b == nil || dt <= 0 {
		return
	}
	b.stepSceneParticles(dt)
	if b.onStepParticles != nil {
		b.onStepParticles(dt)
	}
}

func stepEmitter3D(em *Emitter3D, dt time.Duration) (keep bool) {
	if em == nil || em.Emitter == nil || em.Finished {
		return true
	}
	em.applyTransform()
	if em.Offscreen == "pause" && em.offscreen {
		return true
	}
	if em.Running {
		em.Emitter.Step(dt)
		return true
	}
	if em.Emitter.Active() {
		em.Emitter.Advance(dt)
	}
	if em.started && !em.Emitter.Active() {
		em.Finished = true
		if em.OnFinishedFunc != nil {
			em.OnFinishedFunc()
		}
		if !em.Finished {
			return true
		}
		switch em.OnFinished {
		case "hide", "disable":
			if em.Node != nil {
				em.Node.Visible = false
			}
		case "destroy":
			if em.Node != nil {
				em.Node.Visible = false
			}
			return false
		}
	}
	return true
}

func (b *Built) stepSceneParticles(dt time.Duration) {
	if b == nil || dt <= 0 {
		return
	}
	write := 0
	for _, em := range b.Emitters3D {
		if !stepEmitter3D(em, dt) {
			continue
		}
		b.Emitters3D[write] = em
		write++
	}
	clear(b.Emitters3D[write:])
	b.Emitters3D = b.Emitters3D[:write]

	writeEff := 0
	for _, ef := range b.Effects3D {
		if ef == nil || ef.Player == nil {
			b.Effects3D[writeEff] = ef
			writeEff++
			continue
		}
		if ef.Finished {
			b.Effects3D[writeEff] = ef
			writeEff++
			continue
		}
		ef.applyTransform()
		if ef.started {
			ef.Player.Update(dt)
			if ef.Player.Finished() {
				ef.Running = false
				ef.Finished = true
				if ef.OnFinishedFunc != nil {
					ef.OnFinishedFunc()
				}
				if !ef.Finished {
					b.Effects3D[writeEff] = ef
					writeEff++
					continue
				}
				switch ef.OnFinished {
				case "hide", "disable":
					if ef.Node != nil {
						ef.Node.Visible = false
					}
				case "destroy":
					if ef.Node != nil {
						ef.Node.Visible = false
					}
					continue
				}
			}
		}
		b.Effects3D[writeEff] = ef
		writeEff++
	}
	clear(b.Effects3D[writeEff:])
	b.Effects3D = b.Effects3D[:writeEff]
}

// SeekParticles resets every emitter and composite effect, restores its run state to Autostart, and replays fixed steps up to t, so the same scene seeked to the same t and step always reaches the same pose. Emitters and effects without autostart stay empty; call StartEmitter after the seek to resume them.
func (b *Built) SeekParticles(t, step time.Duration) {
	if b == nil || t < 0 || step <= 0 {
		return
	}
	for _, em := range b.Emitters3D {
		if em == nil || em.Emitter == nil {
			continue
		}
		em.Emitter.Reset()
		em.Running = em.Autostart
		em.started = em.Autostart
		em.Finished = false
		em.applyTransform()
	}
	for _, ef := range b.Effects3D {
		if ef == nil || ef.Player == nil {
			continue
		}
		ef.Player.Stop()
		ef.Player.Clear()
		ef.Running = ef.Autostart
		ef.started = ef.Autostart
		ef.Finished = false
		ef.applyTransform()
		if ef.Autostart {
			ef.Player.Play(0, 0)
			ef.applyTransform()
		}
	}
	for elapsed := time.Duration(0); elapsed < t; {
		dt := step
		if remaining := t - elapsed; remaining < dt {
			dt = remaining
		}
		b.StepParticles(dt)
		elapsed += dt
	}
}

// Emitter3D returns the 3D particle emitter attached to objectID, or nil when none exists.
func (b *Built) Emitter3D(objectID string) *Emitter3D {
	if b == nil {
		return nil
	}
	for _, em := range b.Emitters3D {
		if em != nil && em.Object == objectID {
			return em
		}
	}
	return nil
}

// Effect3D returns the composite 3D particle effect attached to objectID, or nil when none exists.
func (b *Built) Effect3D(objectID string) *Effect3D {
	if b == nil {
		return nil
	}
	for _, ef := range b.Effects3D {
		if ef != nil && ef.Object == objectID {
			return ef
		}
	}
	return nil
}

// StartEmitter starts the emitter or composite effect attached to objectID. Starting a stopped emitter restarts its scheduled bursts, so they count from the start rather than from when the scene was built and a one-shot burst plays again. It returns an error when the object has no particles3d field.
func (b *Built) StartEmitter(objectID string) error {
	if em := b.Emitter3D(objectID); em != nil {
		if !em.Running && em.Emitter != nil {
			em.Emitter.RestartBursts()
			if em.Emitter.Prewarm > 0 && !em.Emitter.Active() {
				em.applyTransform()
				em.Emitter.Seek(em.Emitter.Prewarm, particles.DefaultPrewarmStep)
			}
		}
		em.Running = true
		em.started = true
		em.Finished = false
		return nil
	}
	if ef := b.Effect3D(objectID); ef != nil {
		ef.applyTransform()
		if ef.Player != nil {
			ef.Player.Play(0, 0)
			ef.applyTransform()
		}
		ef.Running = true
		ef.started = true
		ef.Finished = false
		return nil
	}
	return fmt.Errorf("%w: %q", errEmitterNotFound, objectID)
}

// StopEmitter stops new emission for objectID while allowing live particles to expire.
func (b *Built) StopEmitter(objectID string) error {
	if em := b.Emitter3D(objectID); em != nil {
		em.Running = false
		return nil
	}
	if ef := b.Effect3D(objectID); ef != nil {
		if ef.Player != nil {
			ef.Player.Stop()
		}
		ef.Running = false
		return nil
	}
	return fmt.Errorf("%w: %q", errEmitterNotFound, objectID)
}

// ClearEmitter clears all live particles, sub-emitters, and trails for objectID without changing its Running state.
func (b *Built) ClearEmitter(objectID string) error {
	if em := b.Emitter3D(objectID); em != nil {
		if em.Emitter != nil {
			em.Emitter.Clear()
		}
		return nil
	}
	if ef := b.Effect3D(objectID); ef != nil {
		if ef.Player != nil {
			ef.Player.Clear()
		}
		return nil
	}
	return fmt.Errorf("%w: %q", errEmitterNotFound, objectID)
}

// StopAndClearEmitter stops emission and immediately clears all live particles, sub-emitters, and trails for objectID.
func (b *Built) StopAndClearEmitter(objectID string) error {
	if em := b.Emitter3D(objectID); em != nil {
		em.Running = false
		em.Finished = true
		if em.Emitter != nil {
			em.Emitter.Clear()
		}
		return nil
	}
	if ef := b.Effect3D(objectID); ef != nil {
		ef.Running = false
		ef.Finished = true
		if ef.Player != nil {
			ef.Player.Stop()
			ef.Player.Clear()
		}
		return nil
	}
	return fmt.Errorf("%w: %q", errEmitterNotFound, objectID)
}

func (em *Emitter3D) applyTransform() {
	if em == nil || em.Emitter == nil {
		return
	}
	var target math3d.Transform
	var offset math3d.Transform
	hasOffset := false
	switch {
	case em.attachSocket != nil:
		m := em.attachSocket.WorldTransform(math3d.Mat4{})
		pos, rot, scale, ok := m.Decompose()
		if !ok {
			pos = m.TransformPoint(math3d.Vec3{})
			rot = math3d.QuatIdentity()
			scale = math3d.Vec3{X: 1, Y: 1, Z: 1}
		}
		target = math3d.Transform{Pos: pos, Rot: rot, Scale: scale}
		if em.Node != nil {
			offset = em.Node.Local
			hasOffset = true
		}
	case em.attachNode != nil:
		target = em.attachNode.WorldTransform()
		if em.Node != nil {
			offset = em.Node.Local
			hasOffset = true
		}
	case em.Node != nil:
		target = em.Node.WorldTransform()
	default:
		return
	}
	if !hasOffset {
		offset = math3d.TransformIdentity()
	}
	applyEmitterTransform(em.Emitter, target, offset, em.position, em.rotation, em.Follow)
}

func applyEmitterTransform(em *particles.Emitter3D, target, offset math3d.Transform, cfgPos math3d.Vec3, cfgRot math3d.Quat, follow FollowRule) {
	if em == nil {
		return
	}
	tRot := target.Rot
	if tRot == (math3d.Quat{}) || tRot.LenSq() < 1e-12 {
		tRot = math3d.QuatIdentity()
	} else {
		tRot = tRot.Norm()
	}
	tScale := target.Scale
	if tScale == (math3d.Vec3{}) {
		tScale = math3d.Vec3{X: 1, Y: 1, Z: 1}
	}

	oRot := offset.Rot
	if oRot == (math3d.Quat{}) || oRot.LenSq() < 1e-12 {
		oRot = math3d.QuatIdentity()
	} else {
		oRot = oRot.Norm()
	}
	oScale := offset.Scale
	if oScale == (math3d.Vec3{}) {
		oScale = math3d.Vec3{X: 1, Y: 1, Z: 1}
	}

	cRot := cfgRot
	if cRot == (math3d.Quat{}) || cRot.LenSq() < 1e-12 {
		cRot = math3d.QuatIdentity()
	} else {
		cRot = cRot.Norm()
	}

	var worldRot math3d.Quat
	if follow.Rotation {
		worldRot = tRot.Mul(oRot)
	} else {
		worldRot = oRot
	}
	em.Rotation = worldRot.Mul(cRot)

	var emScale math3d.Vec3
	if follow.Scale {
		emScale = math3d.Vec3{
			X: tScale.X * oScale.X,
			Y: tScale.Y * oScale.Y,
			Z: tScale.Z * oScale.Z,
		}
	} else {
		emScale = oScale
	}
	em.Scale = emScale

	offPos := offset.Pos
	if follow.Scale {
		offPos.X *= tScale.X
		offPos.Y *= tScale.Y
		offPos.Z *= tScale.Z
	}
	if follow.Rotation {
		offPos = tRot.RotateVec3(offPos)
	}

	// Preserve existing behavior for cfg.Position offset when following a node without scale:
	// node scale scales the config position offset; when follow.Scale is true, emScale also scales shape and particle size.
	localCfgPos := cfgPos
	localCfgPos.X *= tScale.X * oScale.X
	localCfgPos.Y *= tScale.Y * oScale.Y
	localCfgPos.Z *= tScale.Z * oScale.Z

	var basePos math3d.Vec3
	if follow.Position {
		basePos = target.Pos.Add(offPos)
	} else {
		basePos = offset.Pos
	}
	em.Position = basePos.Add(worldRot.RotateVec3(localCfgPos))
}

func (ef *Effect3D) applyTransform() {
	if ef == nil || ef.Node == nil || ef.Player == nil {
		return
	}
	world := ef.Node.WorldTransform()
	ef.Player.SetTransform3D(world.Pos, world.Rot, world.Scale)
}

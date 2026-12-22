package scenemodel

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// RayTracingBridgeOptions configures [NewRayTracingBridge].
type RayTracingBridgeOptions struct {
	// Label prefixes GPU debug labels and render3d.Resources() entries.
	Label string
	// MaxInstances sets the initial TLAS instance capacity (defaults to 64 and
	// grows automatically).
	MaxInstances uint32
	// IncludeAlphaBlend includes AlphaBlend transparent parts in the RT scene
	// (default false: only AlphaOpaque and AlphaMask cutout parts enter the TLAS).
	IncludeAlphaBlend bool
	// ForceRasterFallback forces raster-fallback mode even when
	// [render3d.SupportsRayTracing] is true, for deterministic fallback testing.
	ForceRasterFallback bool
	// Retained opts owned GPU resources into automatic restoration across device
	// loss where supported.
	Retained bool
}

// MaterialToRT converts a [Material] into [render3d.RTMaterialMeta], extracting
// a 2D alpha mask from BaseColorTexture.Image when AlphaMode is [render3d.AlphaMask].
func MaterialToRT(m Material) render3d.RTMaterialMeta {
	meta := render3d.RTMaterialMeta{
		BaseColor:   [4]float32{m.BaseColor.X, m.BaseColor.Y, m.BaseColor.Z, m.BaseColor.W},
		Emissive:    [3]float32{m.Emissive.X, m.Emissive.Y, m.Emissive.Z},
		Metallic:    m.Metallic,
		Roughness:   m.Roughness,
		AlphaMode:   m.AlphaMode,
		AlphaCutoff: m.AlphaCutoff,
		DoubleSided: m.DoubleSided,
	}
	if m.AlphaMode == render3d.AlphaMask && m.BaseColorTexture != nil && m.BaseColorTexture.Image != nil {
		meta.AlphaMask = render3d.RTAlphaMaskFromImage(m.BaseColorTexture.Image)
	}
	return meta
}

// RayTracingLights extracts up to [render3d.MaxRTShadowLights] visible
// directional, point, spot, and area lights from built for [render3d.RTShadowPass].
func RayTracingLights(built *Built) []render3d.RTShadowLight {
	if built == nil {
		return nil
	}
	rig := built.LightRig()
	out := make([]render3d.RTShadowLight, 0, render3d.MaxRTShadowLights)
	for _, d := range rig.Directional {
		if len(out) >= render3d.MaxRTShadowLights {
			return out
		}
		out = append(out, render3d.RTShadowLightFromDirectional(d))
	}
	for _, s := range rig.Spot {
		if len(out) >= render3d.MaxRTShadowLights {
			return out
		}
		out = append(out, render3d.RTShadowLightFromSpot(s, 0))
	}
	for _, p := range rig.Point {
		if len(out) >= render3d.MaxRTShadowLights {
			return out
		}
		out = append(out, render3d.RTShadowLightFromPoint(p, 0))
	}
	for _, l := range built.Lights {
		if len(out) >= render3d.MaxRTShadowLights {
			return out
		}
		if l == nil || l.Node == nil || !l.Node.EffectiveVisible() || l.Doc.Kind != sceneformat.LightArea {
			continue
		}
		wt := l.Node.WorldTransform()
		dir := wt.Rot.Norm().RotateVec3(math3d.Vec3{X: 0, Y: 0, Z: -1})
		col := math3d.Vec3{X: 1, Y: 1, Z: 1}
		intensity := float32(1)
		if l.Doc.Intensity != nil {
			intensity = *l.Doc.Intensity
		}
		if al, ok := areaLightAt(l, wt, dir, col, intensity); ok {
			out = append(out, render3d.RTShadowLightFromArea(al))
		}
	}
	return out
}

type rtPartKey struct {
	drawable *Drawable
	partIdx  int
}

type rtStaticMeshKey struct {
	meshKey meshKey
	partPtr *Part
}

type rtBridgeEntry struct {
	blas       render3d.RTBLASHandle
	inst       render3d.RTInstanceID
	dynamic    bool
	morphGen   uint64
	clothRev   uint64
	lastPose   []math3d.Mat4
	alphaCache *render3d.RTAlphaMask
	alphaSrc   *Texture
}

func rtBridgeRunInScope(sc *core.Scope, fn func()) {
	if sc == nil {
		fn()
		return
	}
	sc.Run(fn)
}

func rtBridgeOwnedChildScope(parent *core.Scope) *core.Scope {
	if parent == nil {
		return nil
	}
	var child *core.Scope
	parent.Run(func() {
		child = parent.Child()
	})
	return child
}

// RayTracingBridge synchronizes [Built] / [Drawable] scene geometry into a
// [render3d.RayTracingScene], managing static BLAS caching, dynamic BLAS
// updates for morphed/skinned/cloth parts, and in-place TLAS refitting.
//
// When the active [gpu.Device] does not support [render3d.SupportsRayTracing]
// (or ForceRasterFallback is enabled), RayTracingBridge operates in automatic
// raster-fallback mode ([Active] == false) with zero RT GPU allocations.
type RayTracingBridge struct {
	baseScope         *core.Scope
	backend           render3d.RayTracingBackend
	active            bool
	closed            bool
	includeAlphaBlend bool

	scene       *render3d.RayTracingScene
	staticBLAS  map[rtStaticMeshKey]render3d.RTBLASHandle
	entries     map[rtPartKey]*rtBridgeEntry
	seenThisRun map[rtPartKey]struct{}
	alphaCache  map[*Texture]*render3d.RTAlphaMask
}

// NewRayTracingBridge creates a [RayTracingBridge] on dev scoped to cx.
func NewRayTracingBridge(cx *core.Scope, dev *gpu.Device, opts RayTracingBridgeOptions) (*RayTracingBridge, error) {
	if dev == nil {
		return nil, fmt.Errorf("%w: nil device", render3d.ErrInvalidRayTracing)
	}
	if opts.ForceRasterFallback || !render3d.SupportsRayTracing(dev) {
		return &RayTracingBridge{
			backend:           render3d.RayTracingBackendRasterFallback,
			active:            false,
			includeAlphaBlend: opts.IncludeAlphaBlend,
		}, nil
	}
	label := opts.Label
	if label == "" {
		label = "scenemodel.raytrace"
	}
	b := &RayTracingBridge{
		baseScope:         rtBridgeOwnedChildScope(cx),
		backend:           render3d.SelectRayTracingBackend(dev),
		active:            true,
		includeAlphaBlend: opts.IncludeAlphaBlend,
		staticBLAS:        make(map[rtStaticMeshKey]render3d.RTBLASHandle, 16),
		entries:           make(map[rtPartKey]*rtBridgeEntry, 32),
		seenThisRun:       make(map[rtPartKey]struct{}, 32),
		alphaCache:        make(map[*Texture]*render3d.RTAlphaMask, 8),
	}
	var err error
	rtBridgeRunInScope(b.baseScope, func() {
		b.scene, err = render3d.NewRayTracingScene(b.baseScope, dev, render3d.RayTracingSceneOptions{
			Label:        label,
			MaxInstances: opts.MaxInstances,
			Retained:     opts.Retained,
		})
		if err != nil {
			return
		}
		if b.baseScope != nil {
			b.baseScope.Cleanup(func() {
				b.closeInternal(true)
			})
		}
	})
	if err != nil {
		_ = b.Close()
		return nil, err
	}
	return b, nil
}

// Active reports whether RayQuery ray tracing is active on this bridge.
func (b *RayTracingBridge) Active() bool { return b != nil && !b.closed && b.active }

// Backend returns the active [render3d.RayTracingBackend].
func (b *RayTracingBridge) Backend() render3d.RayTracingBackend {
	if b == nil {
		return render3d.RayTracingBackendRasterFallback
	}
	return b.backend
}

// Scene returns the underlying [render3d.RayTracingScene], or nil in raster
// fallback mode.
func (b *RayTracingBridge) Scene() *render3d.RayTracingScene {
	if b == nil {
		return nil
	}
	return b.scene
}

// RunOrFallback invokes rtFn with the managed [render3d.RayTracingScene] when
// Active, or rasterFallbackFn when running in raster fallback mode.
func (b *RayTracingBridge) RunOrFallback(rtFn func(*render3d.RayTracingScene) error, rasterFallbackFn func() error) error {
	if b.Active() {
		if rtFn == nil {
			return nil
		}
		return rtFn(b.scene)
	}
	if rasterFallbackFn == nil {
		return nil
	}
	return rasterFallbackFn()
}

// Sync updates the underlying [render3d.RayTracingScene] from built.Drawables
// and records BLAS/TLAS build or refit operations onto target (*gpu.Encoder or
// *gpu.Frame) without calling dev.Submit. When running in raster fallback mode,
// Sync is a no-op returning nil.
func (b *RayTracingBridge) Sync(target any, built *Built) error {
	if !b.Active() || built == nil {
		return nil
	}
	return b.SyncDrawables(target, built.Drawables)
}

// SyncDrawables synchronizes drawables into the managed [render3d.RayTracingScene]
// and records BLAS/TLAS build or refit ops onto target (*gpu.Encoder or *gpu.Frame).
func (b *RayTracingBridge) SyncDrawables(target any, drawables []*Drawable) error {
	if !b.Active() {
		return nil
	}
	clear(b.seenThisRun)

	for _, d := range drawables {
		if d == nil || d.Node == nil || !d.Node.EffectiveVisible() {
			continue
		}
		worldMat := d.Node.WorldMatrix()
		layer := d.Node.Layer

		for pi := range d.Parts {
			p := &d.Parts[pi]
			if len(p.Mesh.Positions) == 0 {
				continue
			}
			if p.Material.AlphaMode == render3d.AlphaBlend && !b.includeAlphaBlend {
				continue
			}

			key := rtPartKey{drawable: d, partIdx: pi}
			b.seenThisRun[key] = struct{}{}

			isDynamic := p.morph != nil || p.Skin != nil || p.cloth != nil
			rtMat := b.materialMeta(p.Material)
			instTransform := worldMat

			var posedMesh render3d.Mesh
			hasPosed := false
			if isDynamic {
				posedMesh, instTransform = b.evalDynamicPart(d, p, worldMat)
				hasPosed = true
			}

			entry, exists := b.entries[key]
			if !exists {
				var blasHandle render3d.RTBLASHandle
				var err error
				if isDynamic {
					m := p.Mesh
					if hasPosed {
						m = posedMesh
					}
					blasHandle, err = b.scene.RegisterMesh(m, render3d.RTBLASOptions{
						Label:   fmt.Sprintf("%s.part%d.dyn", d.Object, pi),
						Dynamic: true,
					})
				} else {
					mk := rtStaticMeshKey{meshKey: p.meshKey}
					if p.meshKey == (meshKey{}) {
						mk.partPtr = p
					}
					if cached, ok := b.staticBLAS[mk]; ok {
						blasHandle = cached
					} else {
						blasHandle, err = b.scene.RegisterMesh(p.Mesh, render3d.RTBLASOptions{
							Label: fmt.Sprintf("%s.part%d", d.Object, pi),
						})
						if err == nil {
							b.staticBLAS[mk] = blasHandle
						}
					}
				}
				if err != nil {
					return err
				}
				instID, err := b.scene.AddInstance(render3d.RTInstanceDesc{
					BLAS:       blasHandle,
					Transform:  instTransform,
					Material:   rtMat,
					Layer:      layer,
					ShadowMode: d.Shadow,
				})
				if err != nil {
					return err
				}
				var clothRev uint64
				if p.cloth != nil {
					clothRev = p.cloth.Revision()
				}
				b.entries[key] = &rtBridgeEntry{
					blas:     blasHandle,
					inst:     instID,
					dynamic:  isDynamic,
					morphGen: d.morphGen,
					clothRev: clothRev,
				}
				continue
			}

			// Existing instance: update dynamic mesh vertices if changed, and
			// update transform/material/mask/shadow mode for fast TLAS refit.
			if entry.dynamic && hasPosed {
				changed := false
				if p.morph != nil && entry.morphGen != d.morphGen {
					entry.morphGen = d.morphGen
					changed = true
				}
				if p.cloth != nil && entry.clothRev != p.cloth.Revision() {
					entry.clothRev = p.cloth.Revision()
					changed = true
				}
				if p.Skin != nil {
					changed = true
				}
				if changed {
					if err := b.scene.UpdateBLASMesh(entry.blas, posedMesh); err != nil {
						return err
					}
				}
			}
			if err := b.scene.SetInstanceTransform(entry.inst, instTransform); err != nil {
				return err
			}
			if err := b.scene.SetInstanceMaterial(entry.inst, rtMat); err != nil {
				return err
			}
			if err := b.scene.SetInstanceMask(entry.inst, render3d.RTLayerMaskToRayMask(layer)); err != nil {
				return err
			}
			if err := b.scene.SetInstanceShadowMode(entry.inst, d.Shadow); err != nil {
				return err
			}
		}
	}

	// Remove instances for drawables that were removed or hidden.
	for key, entry := range b.entries {
		if _, alive := b.seenThisRun[key]; !alive {
			b.scene.RemoveInstance(entry.inst)
			if entry.dynamic {
				b.scene.RemoveBLAS(entry.blas)
			}
			delete(b.entries, key)
		}
	}

	return b.scene.Build(target)
}

func (b *RayTracingBridge) materialMeta(m Material) render3d.RTMaterialMeta {
	meta := render3d.RTMaterialMeta{
		BaseColor:   [4]float32{m.BaseColor.X, m.BaseColor.Y, m.BaseColor.Z, m.BaseColor.W},
		Emissive:    [3]float32{m.Emissive.X, m.Emissive.Y, m.Emissive.Z},
		Metallic:    m.Metallic,
		Roughness:   m.Roughness,
		AlphaMode:   m.AlphaMode,
		AlphaCutoff: m.AlphaCutoff,
		DoubleSided: m.DoubleSided,
	}
	if m.AlphaMode == render3d.AlphaMask && m.BaseColorTexture != nil && m.BaseColorTexture.Image != nil {
		if cached, ok := b.alphaCache[m.BaseColorTexture]; ok {
			meta.AlphaMask = cached
		} else {
			mask := render3d.RTAlphaMaskFromImage(m.BaseColorTexture.Image)
			b.alphaCache[m.BaseColorTexture] = mask
			meta.AlphaMask = mask
		}
	}
	return meta
}

func (b *RayTracingBridge) evalDynamicPart(d *Drawable, p *Part, worldMat math3d.Mat4) (render3d.Mesh, math3d.Mat4) {
	mesh := p.Mesh
	tf := worldMat
	if p.morph != nil {
		mesh = blendMorphCPU(p.morph, d.morphWeights)
	}
	if p.Skin != nil && d.Skin != nil {
		if posed, ok := poseSkinCPU(d, p, mesh); ok {
			mesh = posed
			if d.Skin.WorldSpace {
				tf = math3d.Mat4Identity()
			}
		}
	}
	return mesh, tf
}

func blendMorphCPU(m *render3d.MorphMesh, weights []float32) render3d.Mesh {
	if m == nil {
		return render3d.Mesh{}
	}
	nVerts := len(m.Base.Positions)
	out := m.Base
	out.Positions = make([]math3d.Vec3, nVerts)
	copy(out.Positions, m.Base.Positions)
	hasNormals := len(m.Base.Normals) == nVerts
	if hasNormals {
		out.Normals = make([]math3d.Vec3, nVerts)
		copy(out.Normals, m.Base.Normals)
	}
	nTargets := min(len(m.Targets), len(weights))
	for ti := range nTargets {
		w := weights[ti]
		if w == 0 || math.IsNaN(float64(w)) || math.IsInf(float64(w), 0) {
			continue
		}
		tgt := m.Targets[ti]
		if len(tgt.Positions) == nVerts {
			for vi := range nVerts {
				out.Positions[vi] = out.Positions[vi].Add(tgt.Positions[vi].Scale(w))
			}
		}
		if hasNormals && len(tgt.Normals) == nVerts {
			for vi := range nVerts {
				out.Normals[vi] = out.Normals[vi].Add(tgt.Normals[vi].Scale(w))
			}
		}
	}
	if hasNormals {
		for vi := range nVerts {
			if out.Normals[vi].LenSq() > 1e-12 {
				out.Normals[vi] = out.Normals[vi].Norm()
			}
		}
	}
	return out
}

func poseSkinCPU(d *Drawable, p *Part, src render3d.Mesh) (render3d.Mesh, bool) {
	if d == nil || d.Skin == nil || p == nil || p.Skin == nil {
		return src, false
	}
	skin := d.Skin
	nJoints := len(skin.Joints)
	if nJoints == 0 || len(skin.InverseBind) < nJoints {
		return src, false
	}
	var invMesh math3d.Mat4
	if skin.WorldSpace {
		invMesh = math3d.Mat4Identity()
	} else {
		var ok bool
		invMesh, ok = d.Node.WorldMatrix().Inverse()
		if !ok {
			invMesh = math3d.Mat4Identity()
		}
	}
	mats := make([]math3d.Mat4, nJoints)
	for i := range nJoints {
		if skin.Joints[i] == nil {
			mats[i] = math3d.Mat4Identity()
			continue
		}
		mats[i] = invMesh.Mul(skin.Joints[i].WorldMatrix().Mul(skin.InverseBind[i]))
	}
	nVerts := len(src.Positions)
	if len(p.Skin.Joints) < nVerts || len(p.Skin.Weights) < nVerts {
		return src, false
	}
	out := src
	out.Positions = make([]math3d.Vec3, nVerts)
	if len(src.Normals) == nVerts {
		out.Normals = make([]math3d.Vec3, nVerts)
	}
	for vi := range nVerts {
		jIdx := p.Skin.Joints[vi]
		wVec := p.Skin.Weights[vi]
		weights := [4]float32{wVec.X, wVec.Y, wVec.Z, wVec.W}
		pos := src.Positions[vi]
		var accP math3d.Vec3
		var accN math3d.Vec3
		var wSum float32
		for k := range 4 {
			w := weights[k]
			ji := int(jIdx[k])
			if w <= 0 || math.IsNaN(float64(w)) || ji < 0 || ji >= nJoints {
				continue
			}
			m := mats[ji]
			accP = accP.Add(m.TransformPoint(pos).Scale(w))
			if len(out.Normals) == nVerts {
				n := src.Normals[vi]
				rn := math3d.Vec3{
					X: m[0]*n.X + m[4]*n.Y + m[8]*n.Z,
					Y: m[1]*n.X + m[5]*n.Y + m[9]*n.Z,
					Z: m[2]*n.X + m[6]*n.Y + m[10]*n.Z,
				}
				accN = accN.Add(rn.Scale(w))
			}
			wSum += w
		}
		if wSum > 0 {
			out.Positions[vi] = accP
			if len(out.Normals) == nVerts {
				if accN.LenSq() > 1e-12 {
					out.Normals[vi] = accN.Norm()
				} else {
					out.Normals[vi] = src.Normals[vi]
				}
			}
		} else {
			out.Positions[vi] = pos
			if len(out.Normals) == nVerts {
				out.Normals[vi] = src.Normals[vi]
			}
		}
	}
	return out, true
}

// BeginFrame flushes retired GPU resources inside the managed [render3d.RayTracingScene].
func (b *RayTracingBridge) BeginFrame() {
	if !b.Active() || b.scene == nil {
		return
	}
	b.scene.BeginFrame()
}

// Close releases all GPU resources owned by b idempotently.
func (b *RayTracingBridge) Close() error {
	if b == nil {
		return nil
	}
	b.closeInternal(false)
	return nil
}

func (b *RayTracingBridge) closeInternal(fromCleanup bool) {
	if b.closed {
		return
	}
	b.closed = true
	if b.scene != nil {
		_ = b.scene.Close()
		b.scene = nil
	}
	clear(b.staticBLAS)
	clear(b.entries)
	clear(b.seenThisRun)
	clear(b.alphaCache)
	if b.baseScope != nil && !fromCleanup {
		b.baseScope.Dispose()
		b.baseScope = nil
	}
}

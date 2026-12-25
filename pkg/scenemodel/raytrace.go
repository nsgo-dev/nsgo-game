package scenemodel

import (
	"fmt"
	"math"
	"slices"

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
		BaseColor:      [4]float32{m.BaseColor.X, m.BaseColor.Y, m.BaseColor.Z, m.BaseColor.W},
		Emissive:       [3]float32{m.Emissive.X, m.Emissive.Y, m.Emissive.Z},
		Metallic:       m.Metallic,
		Roughness:      m.Roughness,
		AlphaMode:      m.AlphaMode,
		AlphaCutoff:    m.AlphaCutoff,
		HasAlphaCutoff: true,
		DoubleSided:    m.DoubleSided,
	}
	if m.AlphaMode == render3d.AlphaMask && m.BaseColorTexture != nil && m.BaseColorTexture.Image != nil {
		meta.AlphaMask = render3d.RTAlphaMaskFromImage(m.BaseColorTexture.Image)
	}
	return meta
}

// RayTracingLights extracts up to [render3d.MaxRTShadowLights] shadow-casting lights from built for [render3d.RTShadowPass]: visible, enabled light nodes with LightDoc.Shadows set whose LightDoc.Fade (against the active 3D camera) has not faded the light or its shadow out. Slots are filled with directional, then spot, then point, then area lights, each in document order.
func RayTracingLights(built *Built) []render3d.RTShadowLight {
	if built == nil {
		return nil
	}
	cameraPos := built.activeCameraPos()
	var dir, spot, point, area []render3d.RTShadowLight
	for _, l := range built.Lights {
		if l == nil || l.Node == nil || !l.Doc.Shadows || !l.Node.EffectiveVisible() || !l.Node.EffectiveEnabled() {
			continue
		}
		wt := l.Node.WorldTransform()
		lightFade, shadowFade := float32(1), float32(1)
		if l.Doc.Kind == sceneformat.LightPoint || l.Doc.Kind == sceneformat.LightSpot || l.Doc.Kind == sceneformat.LightArea {
			lightFade, shadowFade = LightFade(l.Doc.Fade, wt.Pos.Sub(cameraPos).Len())
			if lightFade <= 0 || shadowFade <= 0 {
				continue
			}
		}
		rot := wt.Rot.Norm()
		fwd := rot.RotateVec3(math3d.Vec3Forward())
		if fwd.LenSq() <= 1e-12 {
			fwd = math3d.Vec3Forward()
		}
		switch l.Doc.Kind {
		case sceneformat.LightDirectional:
			dir = append(dir, render3d.RTShadowLightFromDirectional(render3d.DirectionalLight{
				Direction:  fwd,
				LightMask:  l.Doc.LightMask,
				ShadowMask: l.Doc.ShadowMask,
				Angle:      math3d.DegToRad(l.Doc.Angle),
			}))
		case sceneformat.LightSpot:
			spot = append(spot, render3d.RTShadowLightFromSpot(render3d.SpotLight{
				Position:       wt.Pos,
				Direction:      fwd,
				Range:          l.Doc.Range,
				InnerConeAngle: math3d.DegToRad(l.Doc.InnerCone),
				OuterConeAngle: math3d.DegToRad(l.Doc.EffectiveOuterCone()),
				LightMask:      l.Doc.LightMask,
				ShadowMask:     l.Doc.ShadowMask,
			}, 0))
		case sceneformat.LightPoint:
			point = append(point, render3d.RTShadowLightFromPoint(render3d.PointLight{
				Position:   wt.Pos,
				Range:      l.Doc.Range,
				LightMask:  l.Doc.LightMask,
				ShadowMask: l.Doc.ShadowMask,
			}, 0))
		case sceneformat.LightArea:
			if al, ok := areaLightAt(l, wt, fwd, lightLinearColor(&l.Doc), l.Doc.EffectiveIntensity()*lightFade); ok {
				area = append(area, render3d.RTShadowLightFromArea(al))
			}
		}
	}
	out := make([]render3d.RTShadowLight, 0, render3d.MaxRTShadowLights)
	for _, group := range [][]render3d.RTShadowLight{dir, spot, point, area} {
		for _, sl := range group {
			if len(out) >= render3d.MaxRTShadowLights {
				return out
			}
			out = append(out, sl)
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
	blas      render3d.RTBLASHandle
	staticKey rtStaticMeshKey
	inst      render3d.RTInstanceID
	dynamic   bool
	morphGen  uint64
	clothRev  uint64
	lastPose  []math3d.Mat4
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
	usedStatic  map[rtStaticMeshKey]struct{}
	usedAlpha   map[*Texture]struct{}
	alphaCache  map[*Texture]*render3d.RTAlphaMask
	poseScratch []math3d.Mat4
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
		usedStatic:        make(map[rtStaticMeshKey]struct{}, 16),
		usedAlpha:         make(map[*Texture]struct{}, 8),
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
	clear(b.usedStatic)
	clear(b.usedAlpha)

	for _, d := range drawables {
		if d == nil || d.Node == nil || d.LODLevel() > 0 {
			continue
		}
		visible := d.Node.EffectiveVisible() && d.Node.EffectiveEnabled()
		var worldMat math3d.Mat4
		if visible {
			worldMat = d.Node.WorldMatrix()
		}
		layer := d.EffectiveShadowLayer()

		for pi := range d.Parts {
			p := &d.Parts[pi]
			if len(p.Mesh.Positions) == 0 {
				continue
			}
			if p.Material.AlphaMode == render3d.AlphaBlend && !b.includeAlphaBlend {
				continue
			}
			if p.Material.AlphaMode == render3d.AlphaMask && p.Material.BaseColorTexture != nil && p.Material.BaseColorTexture.Image != nil {
				b.usedAlpha[p.Material.BaseColorTexture] = struct{}{}
			}

			key := rtPartKey{drawable: d, partIdx: pi}
			b.seenThisRun[key] = struct{}{}

			entry, exists := b.entries[key]
			if !visible {
				// Keep any cached dynamic/static BLAS while hiding the TLAS
				// instance so visibility/enable toggles avoid BLAS churn.
				if exists && entry.inst != 0 {
					b.scene.RemoveInstance(entry.inst)
					entry.inst = 0
				}
				continue
			}

			isDynamic := p.morph != nil || p.Skin != nil || p.cloth != nil
			rtMat := b.materialMeta(p.Material)
			instTransform := worldMat
			if isDynamic && p.Skin != nil && d.Skin != nil && d.Skin.WorldSpace {
				instTransform = math3d.Mat4Identity()
			}

			if !exists {
				var (
					blasHandle render3d.RTBLASHandle
					staticKey  rtStaticMeshKey
					poseCopy   []math3d.Mat4
					err        error
				)
				if isDynamic {
					var skinMats []math3d.Mat4
					if p.Skin != nil && d.Skin != nil {
						skinMats, _ = computeSkinMatrices(d, p, b.poseScratch[:0])
						b.poseScratch = skinMats
						if len(skinMats) > 0 {
							poseCopy = make([]math3d.Mat4, len(skinMats))
							copy(poseCopy, skinMats)
						}
					}
					posedMesh := b.evalDynamicMesh(d, p, skinMats)
					blasHandle, err = b.scene.RegisterMesh(posedMesh, render3d.RTBLASOptions{
						Label:   fmt.Sprintf("%s.part%d.dyn", d.Object, pi),
						Dynamic: true,
					})
				} else {
					staticKey = rtStaticMeshKey{meshKey: p.meshKey}
					if p.meshKey == (meshKey{}) {
						staticKey.partPtr = p
					}
					if cached, ok := b.staticBLAS[staticKey]; ok {
						blasHandle = cached
					} else {
						blasHandle, err = b.scene.RegisterMesh(p.Mesh, render3d.RTBLASOptions{
							Label: fmt.Sprintf("%s.part%d", d.Object, pi),
						})
						if err == nil {
							b.staticBLAS[staticKey] = blasHandle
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
					blas:      blasHandle,
					staticKey: staticKey,
					inst:      instID,
					dynamic:   isDynamic,
					morphGen:  d.morphGen,
					clothRev:  clothRev,
					lastPose:  poseCopy,
				}
				continue
			}

			// Existing entry: evaluate dynamic mesh lazily only when morph,
			// cloth, or skinning joint matrices actually changed.
			if entry.dynamic {
				changed := false
				if p.morph != nil && entry.morphGen != d.morphGen {
					changed = true
				}
				var curClothRev uint64
				if p.cloth != nil {
					curClothRev = p.cloth.Revision()
					if entry.clothRev != curClothRev {
						changed = true
					}
				}
				var skinMats []math3d.Mat4
				if p.Skin != nil && d.Skin != nil {
					skinMats, _ = computeSkinMatrices(d, p, b.poseScratch[:0])
					b.poseScratch = skinMats
					if !slices.Equal(entry.lastPose, skinMats) {
						changed = true
					}
				}
				if changed {
					posedMesh := b.evalDynamicMesh(d, p, skinMats)
					if err := b.scene.UpdateBLASMesh(entry.blas, posedMesh); err != nil {
						return err
					}
					entry.morphGen = d.morphGen
					entry.clothRev = curClothRev
					if len(skinMats) > 0 {
						if cap(entry.lastPose) < len(skinMats) {
							entry.lastPose = make([]math3d.Mat4, len(skinMats))
						} else {
							entry.lastPose = entry.lastPose[:len(skinMats)]
						}
						copy(entry.lastPose, skinMats)
					} else {
						entry.lastPose = entry.lastPose[:0]
					}
				}
			}

			if entry.inst == 0 {
				// Re-shown after being hidden/disabled: re-add instance reusing cached BLAS.
				instID, err := b.scene.AddInstance(render3d.RTInstanceDesc{
					BLAS:       entry.blas,
					Transform:  instTransform,
					Material:   rtMat,
					Layer:      layer,
					ShadowMode: d.Shadow,
				})
				if err != nil {
					return err
				}
				entry.inst = instID
				continue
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

	// Remove entries for drawables removed from the drawables list.
	for key, entry := range b.entries {
		if _, alive := b.seenThisRun[key]; !alive {
			if entry.inst != 0 {
				b.scene.RemoveInstance(entry.inst)
			}
			if entry.dynamic {
				b.scene.RemoveBLAS(entry.blas)
			}
			delete(b.entries, key)
		} else if !entry.dynamic {
			b.usedStatic[entry.staticKey] = struct{}{}
		}
	}

	// Prune unreferenced static BLASes and alpha masks to bound cache growth.
	for mk, handle := range b.staticBLAS {
		if _, alive := b.usedStatic[mk]; !alive {
			b.scene.RemoveBLAS(handle)
			delete(b.staticBLAS, mk)
		}
	}
	for tex := range b.alphaCache {
		if _, alive := b.usedAlpha[tex]; !alive {
			delete(b.alphaCache, tex)
		}
	}

	return b.scene.Build(target)
}

func (b *RayTracingBridge) materialMeta(m Material) render3d.RTMaterialMeta {
	meta := render3d.RTMaterialMeta{
		BaseColor:      [4]float32{m.BaseColor.X, m.BaseColor.Y, m.BaseColor.Z, m.BaseColor.W},
		Emissive:       [3]float32{m.Emissive.X, m.Emissive.Y, m.Emissive.Z},
		Metallic:       m.Metallic,
		Roughness:      m.Roughness,
		AlphaMode:      m.AlphaMode,
		AlphaCutoff:    m.AlphaCutoff,
		HasAlphaCutoff: true,
		DoubleSided:    m.DoubleSided,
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

func (b *RayTracingBridge) evalDynamicMesh(d *Drawable, p *Part, skinMats []math3d.Mat4) render3d.Mesh {
	mesh := p.Mesh
	if p.morph != nil {
		mesh = blendMorphCPU(p.morph, d.morphWeights)
	}
	if len(skinMats) > 0 && p.Skin != nil && d.Skin != nil {
		if posed, ok := poseSkinCPUWithMatrices(p, mesh, skinMats); ok {
			mesh = posed
		}
	}
	return mesh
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

type mat3f64 [9]float64 // row-major 3x3

func normalMatrix3f64(m math3d.Mat4) mat3f64 {
	// Upper-left 3x3 of column-major m: a[row][col] = m[col*4 + row].
	a00, a01, a02 := float64(m[0]), float64(m[4]), float64(m[8])
	a10, a11, a12 := float64(m[1]), float64(m[5]), float64(m[9])
	a20, a21, a22 := float64(m[2]), float64(m[6]), float64(m[10])

	c00 := a11*a22 - a12*a21
	c01 := a12*a20 - a10*a22
	c02 := a10*a21 - a11*a20
	c10 := a02*a21 - a01*a22
	c11 := a00*a22 - a02*a20
	c12 := a01*a20 - a00*a21
	c20 := a01*a12 - a02*a11
	c21 := a02*a10 - a00*a12
	c22 := a00*a11 - a01*a10

	det := a00*c00 + a01*c01 + a02*c02
	if math.Abs(det) > 1e-12 && !math.IsNaN(det) && !math.IsInf(det, 0) {
		invDet := 1.0 / det
		return mat3f64{
			c00 * invDet, c01 * invDet, c02 * invDet,
			c10 * invDet, c11 * invDet, c12 * invDet,
			c20 * invDet, c21 * invDet, c22 * invDet,
		}
	}
	return mat3f64{a00, a01, a02, a10, a11, a12, a20, a21, a22}
}

func computeSkinMatrices(d *Drawable, p *Part, dst []math3d.Mat4) ([]math3d.Mat4, bool) {
	if d == nil || d.Skin == nil || p == nil || p.Skin == nil {
		return nil, false
	}
	skin := d.Skin
	nJoints := len(skin.Joints)
	if nJoints == 0 || len(skin.InverseBind) < nJoints {
		return nil, false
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
	if cap(dst) < nJoints {
		dst = make([]math3d.Mat4, nJoints)
	} else {
		dst = dst[:nJoints]
	}
	for i := range nJoints {
		if skin.Joints[i] == nil {
			dst[i] = math3d.Mat4Identity()
			continue
		}
		dst[i] = invMesh.Mul(skin.Joints[i].WorldMatrix().Mul(skin.InverseBind[i]))
	}
	return dst, true
}

func poseSkinCPUWithMatrices(p *Part, src render3d.Mesh, mats []math3d.Mat4) (render3d.Mesh, bool) {
	if p == nil || p.Skin == nil || len(mats) == 0 {
		return src, false
	}
	nJoints := len(mats)
	nVerts := len(src.Positions)
	if len(p.Skin.Joints) < nVerts || len(p.Skin.Weights) < nVerts {
		return src, false
	}
	hasNormals := len(src.Normals) == nVerts
	var normMats []mat3f64
	if hasNormals {
		normMats = make([]mat3f64, nJoints)
		for i := range nJoints {
			normMats[i] = normalMatrix3f64(mats[i])
		}
	}
	out := src
	out.Positions = make([]math3d.Vec3, nVerts)
	if hasNormals {
		out.Normals = make([]math3d.Vec3, nVerts)
	}
	for vi := range nVerts {
		jIdx := p.Skin.Joints[vi]
		wVec := p.Skin.Weights[vi]
		weights := [4]float32{wVec.X, wVec.Y, wVec.Z, wVec.W}
		pos := src.Positions[vi]
		var accP math3d.Vec3
		var accNX, accNY, accNZ float64
		var wSum float32
		for k := range 4 {
			w := weights[k]
			ji := int(jIdx[k])
			if w <= 0 || math.IsNaN(float64(w)) || ji < 0 || ji >= nJoints {
				continue
			}
			m := mats[ji]
			accP = accP.Add(m.TransformPoint(pos).Scale(w))
			if hasNormals {
				n := src.Normals[vi]
				nm := normMats[ji]
				nx, ny, nz := float64(n.X), float64(n.Y), float64(n.Z)
				wf := float64(w)
				accNX += (nm[0]*nx + nm[1]*ny + nm[2]*nz) * wf
				accNY += (nm[3]*nx + nm[4]*ny + nm[5]*nz) * wf
				accNZ += (nm[6]*nx + nm[7]*ny + nm[8]*nz) * wf
			}
			wSum += w
		}
		if wSum > 0 {
			out.Positions[vi] = accP
			if hasNormals {
				lenSq := accNX*accNX + accNY*accNY + accNZ*accNZ
				if lenSq > 1e-24 && !math.IsNaN(lenSq) && !math.IsInf(lenSq, 0) {
					invLen := 1.0 / math.Sqrt(lenSq)
					out.Normals[vi] = math3d.Vec3{
						X: float32(accNX * invLen),
						Y: float32(accNY * invLen),
						Z: float32(accNZ * invLen),
					}
				} else {
					out.Normals[vi] = src.Normals[vi]
				}
			}
		} else {
			out.Positions[vi] = pos
			if hasNormals {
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
	clear(b.usedStatic)
	clear(b.usedAlpha)
	clear(b.alphaCache)
	b.poseScratch = nil
	if b.baseScope != nil && !fromCleanup {
		b.baseScope.Dispose()
		b.baseScope = nil
	}
}

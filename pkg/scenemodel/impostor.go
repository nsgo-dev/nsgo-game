package scenemodel

import (
	"errors"
	"fmt"
	"image"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// BakeImpostor bakes fl.Parts into an octahedral [render3d.ImpostorAtlas], stores it on
// fl.ImpostorAtlas, and returns the baked atlas.
func (fl *TerrainFoliage) BakeImpostor(opts render3d.ImpostorBakeOptions) (*render3d.ImpostorAtlas, error) {
	if fl == nil {
		return nil, fmt.Errorf("scenemodel: nil terrain foliage layer")
	}
	if len(fl.Parts) == 0 {
		return nil, fmt.Errorf("scenemodel: foliage layer %q has no mesh parts to bake", fl.Name)
	}

	parts := make([]render3d.ImpostorBakePart, 0, len(fl.Parts))
	for _, fp := range fl.Parts {
		m := fp.Material
		mesh := withVertexUVs(fp.Mesh, vertexUVSet(&fp.Material))
		if len(fp.VertexColors) == len(mesh.Positions) && len(mesh.LinearColors) == 0 {
			mesh.LinearColors = fp.VertexColors
		}
		bp := render3d.ImpostorBakePart{
			Mesh:              mesh,
			Transform:         fp.LocalMatrix,
			BaseColor:         [4]float32{m.BaseColor.X, m.BaseColor.Y, m.BaseColor.Z, m.BaseColor.W},
			AlbedoTexture:     textureImage(m.BaseColorTexture),
			NormalTexture:     textureImage(m.NormalTexture),
			NormalScale:       m.NormalScale,
			Roughness:         m.Roughness,
			Metallic:          m.Metallic,
			MaterialTexture:   textureImage(m.MetallicRoughnessTexture),
			OcclusionTexture:  textureImage(m.OcclusionTexture),
			OcclusionStrength: m.OcclusionStrength,
			AlphaMode:         m.AlphaMode,
			AlphaCutoff:       m.AlphaCutoff,
			DoubleSided:       m.DoubleSided,
		}
		parts = append(parts, bp)
	}

	atlas, err := render3d.BakeImpostor(parts, opts)
	if err != nil {
		return nil, fmt.Errorf("scenemodel: bake impostor for foliage %q: %w", fl.Name, err)
	}
	fl.ImpostorAtlas = atlas
	return atlas, nil
}

// BuildImpostorInstancesFromFoliage converts distant [world3d.FoliageImpostorInstance] records
// (transformed by worldMat when non-identity) into [render3d.ImpostorInstance] records appended
// to dst[:0], avoiding heap allocations in steady state.
func BuildImpostorInstancesFromFoliage(worldMat math3d.Mat4, src []world3d.FoliageImpostorInstance, dst []render3d.ImpostorInstance) []render3d.ImpostorInstance {
	dst = dst[:0]
	if len(src) == 0 {
		return dst
	}
	hasWorld := worldMat != (math3d.Mat4{}) && worldMat != math3d.Mat4Identity()
	for i := range src {
		inst := &src[i]
		m := inst.Transform
		if hasWorld {
			m = worldMat.Mul(m)
		}
		dst = append(dst, render3d.ImpostorInstanceFromMat4(m, inst.Fade, inst.CrossFadeIn, 0))
	}
	return dst
}

func textureImage(t *Texture) image.Image {
	if t == nil {
		return nil
	}
	return t.Image
}

type gpuFoliageImpostor struct {
	srcAtlas   *render3d.ImpostorAtlas
	upload     render3d.ImpostorAtlasUpload
	gpuAtlas   *render3d.GPUImpostorAtlas
	scratch    []world3d.FoliageImpostorInstance
	instances  []render3d.ImpostorInstance
	drawParams render3d.ImpostorDrawParams
}

func (g *gpuFoliageImpostor) closeAtlas() error {
	g.srcAtlas = nil
	g.upload = render3d.ImpostorAtlasUpload{}
	if g.gpuAtlas != nil {
		err := g.gpuAtlas.Close()
		g.gpuAtlas = nil
		return err
	}
	return nil
}

func (g *gpuFoliageImpostor) close() error {
	g.instances = g.instances[:0]
	g.scratch = g.scratch[:0]
	return g.closeAtlas()
}

type gpuTerrainImpostorState struct {
	renderer    *render3d.ImpostorRenderer
	colorFormat gpu.TextureFormat
	sampleCount int
	linearOut   bool
}

func (s *gpuTerrainImpostorState) close() error {
	if s.renderer != nil {
		err := s.renderer.Close()
		s.renderer = nil
		return err
	}
	return nil
}

func (r *Renderer) ensureTerrainImpostorRenderer(gt *gpuTerrain, ti int) (*render3d.ImpostorRenderer, error) {
	colorFmt := r.colorFormatFor(r.shading)
	sampleCount := r.sampleCountFor(r.shading)
	linearOut := r.opts.LinearOutput && (r.bloomPost == nil || r.shading == ShadingLit)
	if gt.impostor.renderer != nil && gt.impostor.renderer.Valid() &&
		gt.impostor.colorFormat == colorFmt && gt.impostor.sampleCount == sampleCount && gt.impostor.linearOut == linearOut {
		return gt.impostor.renderer, nil
	}
	if gt.impostor.renderer != nil {
		_ = gt.impostor.renderer.Close()
		gt.impostor.renderer = nil
		// Also invalidate atlases created against the previous renderer's layout.
		for fi := range gt.foliage {
			_ = gt.foliage[fi].impostor.closeAtlas()
		}
	}
	depthFmt := r.opts.DepthFormat
	if depthFmt == gpu.FormatUndefined {
		depthFmt = gpu.FormatDepth24Plus
	}
	ir, err := render3d.NewImpostorRenderer(nil, r.dev, render3d.ImpostorRendererOptions{
		Label:        fmt.Sprintf("%s.terrain.%d.impostor", r.label, ti),
		ColorFormat:  colorFmt,
		DepthFormat:  depthFmt,
		LinearOutput: linearOut,
		SampleCount:  sampleCount,
		Retained:     r.opts.Retained,
	})
	if err != nil {
		return nil, err
	}
	gt.impostor.renderer = ir
	gt.impostor.colorFormat = colorFmt
	gt.impostor.sampleCount = sampleCount
	gt.impostor.linearOut = linearOut
	return ir, nil
}

func (r *Renderer) syncFoliageImpostorAtlas(gt *gpuTerrain, gf *gpuTerrainFoliage, ti, fi int) (*render3d.GPUImpostorAtlas, error) {
	if gf.src == nil || gf.src.ImpostorAtlas == nil {
		if r.frameEyeIndex == 0 {
			_ = gf.impostor.closeAtlas()
		}
		return nil, nil
	}
	ir, err := r.ensureTerrainImpostorRenderer(gt, ti)
	if err != nil {
		return nil, err
	}
	if gf.impostor.srcAtlas == gf.src.ImpostorAtlas && gf.impostor.upload == gf.src.ImpostorUpload &&
		gf.impostor.gpuAtlas != nil && gf.impostor.gpuAtlas.Valid() {
		return gf.impostor.gpuAtlas, nil
	}
	_ = gf.impostor.closeAtlas()
	up := gf.src.ImpostorUpload
	if up.Label == "" {
		up.Label = fmt.Sprintf("%s.terrain.%d.foliage.%d.impostor", r.label, ti, fi)
	}
	up.Retained = up.Retained || r.opts.Retained
	ga, err := render3d.NewGPUImpostorAtlas(nil, r.dev, ir.AtlasLayout(), gf.src.ImpostorAtlas, up)
	if err != nil {
		return nil, err
	}
	gf.impostor.srcAtlas = gf.src.ImpostorAtlas
	gf.impostor.upload = gf.src.ImpostorUpload
	gf.impostor.gpuAtlas = ga
	return ga, nil
}

func (r *Renderer) impostorDrawParamsFor(cam *scene3d.Camera) render3d.ImpostorDrawParams {
	if r.shading == ShadingUnlit {
		return render3d.ImpostorDrawParams{
			Camera:   cam,
			Exposure: 1,
			ToneMap:  0,
			Unlit:    true,
		}
	}
	env := r.built.Environment
	tm := env.ToneMap
	var tmMode uint8
	switch tm.Operator {
	case render3d.ToneMapReinhard:
		tmMode = 1
	case render3d.ToneMapACES, render3d.ToneMapNeutral, render3d.ToneMapAgX:
		tmMode = 2
	}
	exposure := tm.Exposure
	if exposure <= 0 {
		exposure = 1
	}
	hemiSky := env.SkyColor
	var hemiInt float32
	if env.IBLIntensity > 0 {
		hemiInt = env.IBLIntensity * 0.25
		if hemiSky == (math3d.Vec3{}) {
			hemiSky = math3d.Vec3{X: 0.6, Y: 0.75, Z: 1.0}
		}
	}
	hemiGround := hemiSky.Scale(0.35)
	return render3d.ImpostorDrawParams{
		Camera:              cam,
		Lights:              r.frameLights,
		Fog:                 env.Fog,
		HemisphereSky:       hemiSky,
		HemisphereGround:    hemiGround,
		HemisphereIntensity: hemiInt,
		IBLIntensity:        env.IBLIntensity * 0.25,
		Exposure:            exposure,
		ToneMap:             tmMode,
		Unlit:               false,
	}
}

func (r *Renderer) beginTerrainImpostorFrame(gt *gpuTerrain) {
	if r.frameEyeIndex == 0 && gt.impostor.renderer != nil && gt.impostor.renderer.Valid() {
		gt.impostor.renderer.BeginFrame()
	}
}

func (r *Renderer) gcTerrainImpostorRenderer(gt *gpuTerrain) {
	if r.frameEyeIndex != 0 || gt.impostor.renderer == nil {
		return
	}
	for fi := range gt.foliage {
		gf := &gt.foliage[fi]
		if gf.src != nil && gf.src.ImpostorAtlas != nil && gf.src.Field != nil && gf.src.Field.Layer.HasImpostor() {
			return
		}
	}
	_ = gt.impostor.close()
}

func (r *Renderer) drawTerrainImpostors(pass *gpu.RenderPass) {
	if len(r.terrains) == 0 || pass == nil {
		return
	}
	if r.shading != ShadingLit && r.shading != ShadingUnlit {
		return
	}
	for ti := range r.terrains {
		gt := &r.terrains[ti]
		ir := gt.impostor.renderer
		if ir == nil || !ir.Valid() {
			continue
		}
		for fi := range gt.foliage {
			gf := &gt.foliage[fi]
			if len(gf.impostor.instances) == 0 || gf.impostor.gpuAtlas == nil || !gf.impostor.gpuAtlas.Valid() {
				continue
			}
			_ = ir.Draw(pass, gf.impostor.gpuAtlas, gf.impostor.instances, gf.impostor.drawParams)
		}
	}
}

func (r *Renderer) closeTerrainImpostors(gt *gpuTerrain) error {
	var err error
	for fi := range gt.foliage {
		err = errors.Join(err, gt.foliage[fi].impostor.close())
	}
	err = errors.Join(err, gt.impostor.close())
	return err
}

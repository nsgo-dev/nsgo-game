package lightbake

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// rqKept is what stays of a geometry on a ray-query device from one render to the next, and the pipelines that traced it. It knows one geometry: closeScenes says that there is another.
type rqKept struct {
	dev       *gpu.Device
	scenes    map[rqSceneMode]*rqScene
	pipelines map[rqPipelineKey]*rqPipeline
	// preparing is set while CameraScene.Prepare runs, which wants the pipeline of a render and not the render.
	preparing bool
}

// rqPipelineKey is what a camera pipeline depends on, the features only for rqSceneCameraFull.
type rqPipelineKey struct {
	mode     rqSceneMode
	features rqCameraFeatures
}

type rqPipeline struct {
	layout *gpu.BindGroupLayout
	pipe   *gpu.ComputePipeline
}

// scene returns rt's scene on dev as buildRayQuerySceneWithMode does, which k closes: the one it has, lit as rt is now, or a new one.
func (k *rqKept) scene(dev *gpu.Device, wait func(), lastErr func() error, rt *rayTracer, mode rqSceneMode) (*rqScene, error) {
	if k.dev != dev {
		k.close()
		k.dev = dev
	}
	if sc := k.scenes[mode]; sc != nil {
		sc.wait, sc.lastErr = wait, lastErr
		ok, err := sc.relight(rt)
		if ok && err == nil {
			return sc, nil
		}
		sc.Close()
		delete(k.scenes, mode)
		if err != nil {
			return nil, err
		}
	}
	sc, err := buildRayQuerySceneWithMode(dev, wait, lastErr, rt, mode)
	if sc == nil || err != nil {
		return nil, err
	}
	if k.scenes == nil {
		k.scenes = make(map[rqSceneMode]*rqScene)
	}
	k.scenes[mode] = sc
	return sc, nil
}

// pipeline returns the pipeline of key on the device of the last scene, which k closes.
func (k *rqKept) pipeline(key rqPipelineKey) (*rqPipeline, error) {
	if p := k.pipelines[key]; p != nil {
		return p, nil
	}
	p, err := newRQCameraPipeline(k.dev, key)
	if err != nil {
		return nil, err
	}
	if k.pipelines == nil {
		k.pipelines = make(map[rqPipelineKey]*rqPipeline)
	}
	k.pipelines[key] = p
	return p, nil
}

// closeScenes frees the geometry and keeps the pipelines.
func (k *rqKept) closeScenes() {
	for _, sc := range k.scenes {
		sc.Close()
	}
	clear(k.scenes)
}

func (k *rqKept) close() {
	k.closeScenes()
	for _, p := range k.pipelines {
		p.close()
	}
	*k = rqKept{preparing: k.preparing}
}

func newRQCameraPipeline(dev *gpu.Device, key rqPipelineKey) (_ *rqPipeline, err error) {
	what, label, entry, source := "camera", "lightbake.rq.camera", "trace_camera_rays", rqCameraBatchWGSL
	if key.mode == rqSceneCameraFull {
		what, label, entry, source = "full camera", "lightbake.rq.camera.full", "render_camera_full", key.features.wgsl()
	}
	mod, err := gpu.CompileWGSL(source)
	if err != nil {
		return nil, fmt.Errorf("lightbake: rayquery %s shader: %w", what, err)
	}
	p := &rqPipeline{}
	if p.layout, err = dev.CreateBindGroupLayout(nil, []gpu.BindGroupLayoutEntry{
		{Binding: 0, Visibility: gpu.StageCompute, Type: gpu.BindingAccelerationStructure},
		{Binding: 1, Visibility: gpu.StageCompute, Type: gpu.BindingUniform},
		{Binding: 2, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
		{Binding: 3, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
		{Binding: 4, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
		{Binding: 5, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
		{Binding: 6, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
		{Binding: 7, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
		{Binding: 8, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
		{Binding: 9, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
	}); err != nil {
		return nil, err
	}
	if p.pipe, err = dev.CreateComputePipeline(nil, gpu.ComputePipelineDesc{
		Label:   label,
		Compute: gpu.ShaderStage{Module: mod, EntryPoint: entry},
		Layouts: []*gpu.BindGroupLayout{p.layout},
	}); err != nil {
		p.close()
		return nil, err
	}
	return p, nil
}

func (p *rqPipeline) close() {
	if p.pipe != nil {
		_ = p.pipe.Close()
	}
	if p.layout != nil {
		_ = p.layout.Close()
	}
}

// rqLit is what the buffers of a scene's lights and sky were filled with.
type rqLit struct {
	lights []byte
	// cubemap, distribution and portals are what the sky's buffer is made of.
	cubemap      *render3d.HDRCubemap
	distribution *skyDistribution
	portals      int
}

// cookieOf returns the cookie of rt's light i as a scene of mode takes it, and its image.
func (rt *rayTracer) cookieOf(i int, mode rqSceneMode) (*spotCookie, image.Image) {
	if mode == rqSceneCameraWavefront || i >= len(rt.spotCookies) {
		return nil, nil
	}
	return rt.spotCookies[i], rt.lights[i].Projector
}

// relight gives a scene whose geometry is rt's the lights and the sky of rt. It returns false when they need a texture or the surfaces' layers, which the scene does not have.
func (sc *rqScene) relight(rt *rayTracer) (bool, error) {
	if sc.mode == rqSceneCameraFull && (rt.links != nil) != (sc.links != nil) {
		return false, nil
	}
	cookies := make([]int32, len(rt.lights))
	for i := range rt.lights {
		var ok bool
		if cookies[i], ok = sc.textures.cookie(rt.cookieOf(i, sc.mode)); !ok {
			return false, nil
		}
	}
	if err := sc.uploadLights(rt, cookies); err != nil {
		return false, err
	}
	return true, sc.uploadSky(rt)
}

// uploadLights fills the buffer of the lights, whose cookies have these indices in the texture table.
func (sc *rqScene) uploadLights(rt *rayTracer, cookies []int32) error {
	data := packRQLights(rt.lights, rt.spotCookies, cookies)
	if sc.links != nil {
		for i := range rt.lights {
			lit, blockers := sc.links.light(rt.links, i)
			at := data[(i+1)*rqLightStride-16:]
			binary.LittleEndian.PutUint32(at, lit)
			binary.LittleEndian.PutUint32(at[4:], blockers)
		}
	}
	if len(data) == 0 {
		data = make([]byte, rqLightStride)
	}
	sc.numLights = uint32(len(rt.lights))
	if sc.lightBuf != nil && bytes.Equal(data, sc.lit.lights) {
		return nil
	}
	sc.lit.lights = data
	return sc.replaceBuffer(&sc.lightBuf, "lightbake.rq.lights", data)
}

// uploadSky fills the buffer of the sky's texels, its distribution and its portals.
func (sc *rqScene) uploadSky(rt *rayTracer) error {
	to := rqLit{lights: sc.lit.lights}
	if rt.sky != nil && rt.sky.Enabled {
		to.cubemap = rt.sky.Cubemap
	}
	if e := rt.environment; e != nil && sc.mode == rqSceneCameraFull {
		to.distribution, to.portals = e.bright, len(e.portals)
	}
	// Portals move with the lights, so their bytes are packed anew each time.
	if sc.skyCubeBuf != nil && to.portals == 0 && sc.lit.portals == 0 && to.cubemap == sc.lit.cubemap && to.distribution == sc.lit.distribution {
		return nil
	}
	sc.lit = to
	data, size := packRQSkyCubemap(rt.sky)
	sc.skyCubeSize = size
	if sc.mode == rqSceneCameraFull {
		data, sc.environment = packRQEnvironment(data, rt.environment)
	}
	return sc.replaceBuffer(&sc.skyCubeBuf, "lightbake.rq.skycube", data)
}

// replaceBuffer makes *buf a storage buffer of data.
func (sc *rqScene) replaceBuffer(buf **gpu.Buffer, label string, data []byte) (err error) {
	if *buf != nil {
		_ = (*buf).Close()
	}
	*buf, err = sc.dev.CreateBuffer(nil, gpu.BufferDesc{Label: label, Usage: gpu.UsageStorage, Data: data})
	return err
}

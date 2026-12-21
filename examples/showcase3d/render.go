package main

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// skyFaceSize is the face size of the sky cubemap baked for each time of day: the physical sky is smooth, so a small cubemap sampled with linear filtering shows no texels.
const skyFaceSize = 96

// skyRebakeHours is how far the clock moves before the sky is baked again.
const skyRebakeHours = 0.04

// How bright the sun and the moon make the light the atmosphere scatters. The skies are baked without the disks, which a cubemap this small would draw as square blocks.
const (
	// skySunStrength scales the atmosphere's single scattering up to the brightness of the lit square, so the sky is not a dim backdrop behind it.
	skySunStrength = 18.0
	skyMoonGlow    = 0.45
)

// skyBake is one sky cubemap baked for an hour of the day.
type skyBake struct {
	hour float64
	cube *render3d.HDRCubemap
	// horizon is the sky's average color just above the horizon, which the distance fog takes so far hills fade into the sky behind them.
	horizon math3d.Vec3
	err     error
}

// horizonColor averages cube's color in a ring of directions just above the horizon.
func horizonColor(cube *render3d.HDRCubemap) math3d.Vec3 {
	const n = 16
	var sum math3d.Vec3
	for i := range n {
		a := 2 * math.Pi * float64(i) / n
		dir := math3d.Vec3{X: float32(math.Cos(a)), Y: 0.06, Z: float32(math.Sin(a))}.Norm()
		face, u, v := render3d.CubeDirectionToFaceUV(dir)
		x := min(int(u*float32(cube.Size)), cube.Size-1)
		y := min(int(v*float32(cube.Size)), cube.Size-1)
		c := cube.Faces[face][y*cube.Size+x]
		sum = sum.Add(math3d.Vec3{X: c[0], Y: c[1], Z: c[2]})
	}
	return sum.Scale(1.0 / n)
}

// bakeSky bakes the sky at the daylight d: the physical sky lit by the sun, plus a faint moonlit sky that fades in as the night comes.
func bakeSky(d daylight, moon *render3d.HDRCubemap) (*render3d.HDRCubemap, error) {
	cube, err := render3d.PhysicalSkyHDRCubemap(render3d.PhysicalSky{
		SunDirection: d.ToSun,
		SunColor:     [3]float32{skySunStrength, skySunStrength, skySunStrength},
		SunDiskScale: 0,
		Rotation:     math3d.QuatIdentity(),
		GroundColor:  [3]float32{0.12, 0.16, 0.08},
	}, skyFaceSize)
	if err != nil {
		return nil, err
	}
	fillBelowHorizon(cube)
	if moon != nil && d.Night > 0 {
		w := d.Night
		for f := range cube.Faces {
			dst, src := cube.Faces[f], moon.Faces[f]
			for i := range dst {
				dst[i][0] += src[i][0] * w
				dst[i][1] += src[i][1] * w
				dst[i][2] += src[i][2] * w
			}
		}
	}
	return cube, nil
}

// horizonLift is the elevation, as the sine of the angle, below which the baked sky repeats its color at that height.
const horizonLift = 0.04

// fillBelowHorizon gives every direction below horizonLift the sky's color at horizonLift in the same compass direction. The single-scattering sky is dark at and below the horizon at dusk, which would show as a black band between the fogged hills and the sky; this way the fog, which takes the sky's color just above the horizon, meets the same color.
func fillBelowHorizon(cube *render3d.HDRCubemap) {
	n := cube.Size
	for face := range cube.Faces {
		dst := cube.Faces[face]
		for py := range n {
			for px := range n {
				dir := render3d.CubeFaceDirection(gpu.CubeFace(face), (float32(px)+0.5)/float32(n), (float32(py)+0.5)/float32(n)).Norm()
				if dir.Y >= horizonLift {
					continue
				}
				flat := math3d.Vec3{X: dir.X, Z: dir.Z}.Norm().Scale(float32(math.Sqrt(1 - horizonLift*horizonLift)))
				f, u, v := render3d.CubeDirectionToFaceUV(math3d.Vec3{X: flat.X, Y: horizonLift, Z: flat.Z})
				x := min(int(u*float32(n)), n-1)
				y := min(int(v*float32(n)), n-1)
				dst[py*n+px] = cube.Faces[f][y*n+x]
			}
		}
	}
}

// bakeMoonSky bakes the night sky the moon lights, once.
func bakeMoonSky() (*render3d.HDRCubemap, error) {
	cube, err := render3d.PhysicalSkyHDRCubemap(render3d.PhysicalSky{
		SunDirection: moonDirection,
		SunColor:     [3]float32{skyMoonGlow * 0.7, skyMoonGlow * 0.85, skyMoonGlow * 1.3},
		SunDiskScale: 0,
		Rotation:     math3d.QuatIdentity(),
		GroundColor:  [3]float32{0.05, 0.06, 0.05},
	}, skyFaceSize)
	if err != nil {
		return nil, err
	}
	fillBelowHorizon(cube)
	return cube, nil
}

// effects are the square's GPU particle effects: fireflies over the grass at night and embers over the fire basket.
type effects struct {
	fireflies, embers         particles.Emitter3DConfig
	fireflyEmitter, emberEmit *particles.SimulatedEmitter3D
}

// loadEffects reads the particle definitions from fsys.
func loadEffects(fsys fs.FS) (effects, error) {
	ff, err := particles.LoadConfig3DFS(fsys, firefliesPath)
	if err != nil {
		return effects{}, err
	}
	em, err := particles.LoadConfig3DFS(fsys, embersPath)
	if err != nil {
		return effects{}, err
	}
	return effects{fireflies: ff, embers: em}, nil
}

// renderer draws the town: scenemodel's Renderer into a linear HDR target, with the time-of-day sky drawn behind it and the particles over it, then bloom and tone mapping into the window.
type renderer struct {
	cx  *core.Scope
	dev *gpu.Device

	scene   *scenemodel.Renderer
	post    *scenemodel.PostTarget
	sky     *render3d.SkyboxPipeline
	camBuf  *render3d.CameraBuffer
	addPipe *gpu.Pipeline

	skyCube  *render3d.GPUCubemap
	skyGroup *gpu.BindGroup
	skyHour  float64
	horizon  math3d.Vec3
	moonSky  *render3d.HDRCubemap
	baking   bool
	baked    chan skyBake

	fx effects

	width, height int
	// frames counts the frames drawn, for tests.
	frames int
}

// setup creates the GPU resources for t on dev, owned by cx, at width x height pixels.
func (rd *renderer) setup(cx *core.Scope, dev *gpu.Device, t *town, fx effects, width, height int) error {
	*rd = renderer{cx: cx, dev: dev, fx: fx, baked: make(chan skyBake, 1), skyHour: math.NaN()}
	width, height = max(width, 1), max(height, 1)
	// The target falls back to one sample on a device without 4x MSAA, and every pipeline follows post.SampleCount.
	const samples = 4
	post, err := scenemodel.NewPostTarget(cx, dev, t.Level, scenemodel.PostTargetOptions{
		Label:       "showcase3d.post",
		Width:       width,
		Height:      height,
		SampleCount: samples,
		DepthFormat: gpu.FormatDepth32Float,
		Retained:    true,
	})
	if err != nil {
		return fmt.Errorf("post target: %w", err)
	}
	rd.post = post
	scene, err := scenemodel.NewRenderer(cx, dev, t.Level, scenemodel.RendererOptions{
		Label:        "showcase3d",
		ColorFormat:  post.ColorFormat(),
		DepthFormat:  post.DepthFormat(),
		SampleCount:  post.SampleCount(),
		LinearOutput: true,
		Retained:     true,
	})
	if err != nil {
		return fmt.Errorf("scene renderer: %w", err)
	}
	rd.scene = scene
	sky, err := render3d.NewSkyboxPipeline(cx, dev, render3d.SkyboxPipelineDesc{
		Label:       "showcase3d.sky",
		ColorFormat: post.ColorFormat(),
		DepthFormat: post.DepthFormat(),
		SampleCount: post.SampleCount(),
		Retained:    true,
	})
	if err != nil {
		return fmt.Errorf("sky pipeline: %w", err)
	}
	rd.sky = sky
	if rd.camBuf, err = render3d.NewCameraBuffer(cx, dev); err != nil {
		return fmt.Errorf("camera buffer: %w", err)
	}
	if rd.addPipe, err = particles.NewParticlePipeline(cx, dev, particles.ParticlePipelineOptions{
		Label:        "showcase3d.particles",
		CameraLayout: rd.camBuf.Layout(),
		ColorFormat:  post.ColorFormat(),
		DepthFormat:  post.DepthFormat(),
		Blend:        particles.BlendAdditive,
		LinearOutput: true,
		SoftCircle:   true,
		SampleCount:  post.SampleCount(),
		Retained:     true,
	}); err != nil {
		return fmt.Errorf("particle pipeline: %w", err)
	}
	if rd.fx.fireflyEmitter, err = particles.NewSimulatedEmitter3D(cx, dev, fx.fireflies, particles.SimulatedEmitter3DOptions{Label: "showcase3d.fireflies"}); err != nil {
		return fmt.Errorf("fireflies: %w", err)
	}
	if rd.fx.emberEmit, err = particles.NewSimulatedEmitter3D(cx, dev, fx.embers, particles.SimulatedEmitter3DOptions{Label: "showcase3d.embers"}); err != nil {
		return fmt.Errorf("embers: %w", err)
	}
	rd.fx.emberEmit.SetTransform(t.fireAt, math3d.QuatIdentity())
	if rd.moonSky, err = bakeMoonSky(); err != nil {
		return fmt.Errorf("moon sky: %w", err)
	}
	// The first sky is baked before the first frame, so the window never shows the square without one.
	cube, err := bakeSky(t.Light, rd.moonSky)
	if err != nil {
		return fmt.Errorf("sky: %w", err)
	}
	if err := rd.uploadSky(skyBake{hour: t.Hour, cube: cube, horizon: horizonColor(cube)}); err != nil {
		return err
	}
	rd.width, rd.height = width, height
	return nil
}

// ready reports whether setup succeeded.
func (rd *renderer) ready() bool { return rd.scene != nil && rd.post != nil }

// uploadSky replaces the sky cubemap with b's.
func (rd *renderer) uploadSky(b skyBake) error {
	if b.err != nil {
		return fmt.Errorf("sky: %w", b.err)
	}
	cube, err := render3d.UploadCubemapHDR(rd.cx, rd.dev, b.cube, render3d.CubemapUpload{Label: "showcase3d.sky"})
	if err != nil {
		return fmt.Errorf("upload sky: %w", err)
	}
	group, err := rd.sky.BindCubemap(rd.cx, cube)
	if err != nil {
		_ = cube.Close()
		return fmt.Errorf("bind sky: %w", err)
	}
	oldCube, oldGroup := rd.skyCube, rd.skyGroup
	rd.skyCube, rd.skyGroup, rd.skyHour, rd.horizon = cube, group, b.hour, b.horizon
	if oldGroup != nil {
		_ = oldGroup.Close()
	}
	if oldCube != nil {
		_ = oldCube.Close()
	}
	return nil
}

// syncSky takes a sky baked in the background, and starts baking the next one once the clock has moved skyRebakeHours from the one on screen: a bake takes tens of milliseconds, longer than a frame.
func (rd *renderer) syncSky(t *town) error {
	select {
	case b := <-rd.baked:
		rd.baking = false
		if err := rd.uploadSky(b); err != nil {
			return err
		}
	default:
	}
	if rd.baking || math.Abs(t.Hour-rd.skyHour) < skyRebakeHours {
		return nil
	}
	d, hour, moon := t.Light, t.Hour, rd.moonSky
	rd.baking = true
	go func() {
		cube, err := bakeSky(d, moon)
		b := skyBake{hour: hour, cube: cube, err: err}
		if err == nil {
			b.horizon = horizonColor(cube)
		}
		rd.baked <- b
	}()
	return nil
}

// stepEffects advances the particles by dt: fireflies come out as the light goes, and the fire basket always smolders.
func (rd *renderer) stepEffects(t *town, dt time.Duration) {
	if rd.fx.fireflyEmitter == nil {
		return
	}
	if t.Light.Night > 0.35 {
		rd.fx.fireflyEmitter.Step(dt)
	} else {
		rd.fx.fireflyEmitter.Advance(dt)
	}
	rd.fx.emberEmit.Step(dt)
}

// draw renders t from cam into frame.
func (rd *renderer) draw(frame *gpu.Frame, t *town, cam scene3d.Camera) error {
	if !rd.ready() {
		return nil
	}
	w, h := frame.Size()
	if w <= 0 || h <= 0 {
		return nil
	}
	if w != rd.width || h != rd.height {
		if err := rd.post.Resize(w, h); err != nil {
			return fmt.Errorf("resize: %w", err)
		}
		rd.width, rd.height = w, h
	}
	t.Level.Environment.Fog.Color = rd.horizon
	cam.SetViewport(float32(w), float32(h))
	rd.scene.SetViewport(float32(w), float32(h))
	if _, err := rd.scene.PrepareScene(&cam); err != nil {
		return fmt.Errorf("prepare: %w", err)
	}
	if err := rd.syncSky(t); err != nil {
		return err
	}
	rd.sky.WriteCamera(&cam)
	rd.camBuf.WriteCamera(&cam)

	fwd, right, up := cam.Forward(), cam.Right(), cam.Up()
	emitters := [...]*particles.SimulatedEmitter3D{rd.fx.fireflyEmitter, rd.fx.emberEmit}
	var cp *gpu.ComputePass
	for _, em := range emitters {
		if em.OnGPU() && cp == nil {
			cp = frame.BeginComputePass()
		}
		if err := em.Prepare(cp, cam.Pos, fwd, right, up); err != nil {
			if cp != nil {
				cp.End()
			}
			return fmt.Errorf("particles: %w", err)
		}
	}
	if cp != nil {
		cp.End()
	}

	rd.scene.RecordShadows(frame)
	pass := frame.BeginRenderPass(rd.post.RenderPassDesc(core.RGB(0x101828)))
	if pass == nil {
		return errors.New("begin scene pass")
	}
	rd.sky.Draw(pass, rd.skyGroup)
	rd.scene.Draw(pass)
	pass.SetPipeline(rd.addPipe)
	pass.SetBindGroup(0, rd.camBuf.BindGroup())
	for _, em := range emitters {
		em.Draw(pass)
	}
	pass.End()

	color, err := rd.post.ApplyBloom(frame, nil)
	if err != nil {
		return fmt.Errorf("bloom: %w", err)
	}
	out := frame.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "showcase3d.resolve",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
	})
	if out == nil {
		return errors.New("begin resolve pass")
	}
	err = rd.post.ResolveTexture(out, color)
	out.End()
	if err != nil {
		return fmt.Errorf("resolve: %w", err)
	}
	frame.Submit()
	rd.frames++
	return nil
}

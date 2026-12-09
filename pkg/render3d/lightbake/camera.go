package lightbake

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"runtime"
	"sync"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/scenemodel"
)

const (
	// MaxCameraImageSize is the largest width or height RenderCamera accepts.
	MaxCameraImageSize = 16384
	// MaxCameraSamples is the largest samples-per-pixel count RenderCamera accepts.
	MaxCameraSamples = 1 << 16
	// MaxCameraBounces is the largest indirect bounce count RenderCamera accepts.
	MaxCameraBounces = 64

	cameraTileSize = 16
)

// CameraRenderOptions configures [RenderCamera] and [RenderCameraImage].
type CameraRenderOptions struct {
	// Width and Height are the output size in pixels; both are required and at most MaxCameraImageSize.
	Width, Height int
	// Samples is the number of jittered primary rays per pixel (default 64, at most MaxCameraSamples).
	Samples int
	// Bounces is the number of indirect diffuse bounces after the first hit (default 3, at most MaxCameraBounces). Set DirectOnly to trace no indirect light.
	Bounces int
	// DirectOnly skips indirect bounces: each hit is lit by lights and emissive surfaces only.
	DirectOnly bool
	// Seed is the deterministic RNG seed (default 1); a different seed changes the noise.
	Seed uint64
	// Workers sets the parallel worker goroutine count; <= 0 uses runtime.GOMAXPROCS(0). The output does not depend on it.
	Workers int
}

func (o CameraRenderOptions) normalized() (CameraRenderOptions, error) {
	if o.Width <= 0 || o.Height <= 0 || o.Width > MaxCameraImageSize || o.Height > MaxCameraImageSize {
		return o, fmt.Errorf("lightbake: camera image size %dx%d must be within 1..%d", o.Width, o.Height, MaxCameraImageSize)
	}
	if o.Samples < 0 || o.Samples > MaxCameraSamples {
		return o, fmt.Errorf("lightbake: camera samples %d must be within 0..%d (0 uses the default)", o.Samples, MaxCameraSamples)
	}
	if o.Samples == 0 {
		o.Samples = 64
	}
	if o.Bounces < 0 || o.Bounces > MaxCameraBounces {
		return o, fmt.Errorf("lightbake: camera bounces %d must be within 0..%d (0 uses the default)", o.Bounces, MaxCameraBounces)
	}
	if o.Bounces == 0 {
		o.Bounces = 3
	}
	if o.DirectOnly {
		o.Bounces = 0
	}
	if o.Seed == 0 {
		o.Seed = 1
	}
	if o.Workers <= 0 {
		o.Workers = runtime.GOMAXPROCS(0)
	}
	return o, nil
}

// CameraImage is the linear HDR radiance [RenderCamera] produces.
type CameraImage struct {
	Width, Height int
	// Pix holds linear RGB radiance per pixel in row-major order, top row first.
	Pix []math3d.Vec3
}

// At returns the linear radiance of pixel (x, y), with (0, 0) at the top left.
func (img *CameraImage) At(x, y int) math3d.Vec3 {
	return img.Pix[y*img.Width+x]
}

// ToneMap converts img into display-referred 8-bit RGBA with [render3d.ApplyToneMap] and opts.
func (img *CameraImage) ToneMap(opts render3d.ToneMapOptions) *image.RGBA {
	if img == nil || img.Width <= 0 || img.Height <= 0 {
		return image.NewRGBA(image.Rectangle{})
	}
	out := image.NewRGBA(image.Rect(0, 0, img.Width, img.Height))
	for y := range img.Height {
		for x := range img.Width {
			c := render3d.ApplyToneMap(img.At(x, y), opts)
			out.SetRGBA(x, y, color.RGBA{R: unorm8(c.X), G: unorm8(c.Y), B: unorm8(c.Z), A: 255})
		}
	}
	return out
}

func unorm8(v float32) uint8 {
	if !(v > 0) {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return uint8(v*255 + 0.5)
}

// RenderCamera path-traces cam's view of built and returns the linear HDR radiance per pixel. It is experimental.
//
// Every visible, enabled drawable takes part regardless of `lightmap.static`, and every visible, enabled light whose `bake` is not "off", area lights included (sampled with a shadow ray per sample, so their shadows are soft); a light kind the tracer cannot evaluate is an error. Emissive surfaces light the scene, and so does the sky, scaled by built.Environment.IBLIntensity as the rasterizer's image-based lighting is, so a sky without image-based lighting lights nothing but still shows behind the scene. Surfaces are Lambertian: a pixel's radiance is the surface's emission plus its diffuse albedo times the irradiance / pi from lights, emissive surfaces and Bounces diffuse bounces, matching the diffuse term of the rasterizer's PBR shading. A primary ray that hits nothing returns the sky without the environment's ambient term. Specular and metallic reflection, transmission and alpha, the environment's LUT and fog, depth of field, motion blur, denoising and skinned or morphed meshes are not modeled.
//
// cam comes from [scenemodel.Camera.SceneCamera] or [scenemodel.Built.ActiveCamera]; perspective and orthographic projections both work. The output is identical for any opts.Workers.
func RenderCamera(built *scenemodel.Built, cam *scene3d.Camera, opts CameraRenderOptions) (*CameraImage, error) {
	if built == nil {
		return nil, errors.New("lightbake: nil built scene")
	}
	scene, err := cameraScene(built)
	if err != nil {
		return nil, err
	}
	return renderSceneCamera(scene, cam, opts)
}

// RenderCameraImage tone-maps [RenderCamera]'s result with built.Environment.ToneMap (exposure, operator and color adjustments) through [render3d.ApplyToneMap]. It is experimental.
func RenderCameraImage(built *scenemodel.Built, cam *scene3d.Camera, opts CameraRenderOptions) (*image.RGBA, error) {
	img, err := RenderCamera(built, cam, opts)
	if err != nil {
		return nil, err
	}
	return img.ToneMap(built.Environment.ToneMap), nil
}

// cameraScene collects every visible, enabled drawable and every visible, enabled light whose bake mode is not "off", without the lightmap filters BakeScene applies. It fails on a light kind the tracer cannot evaluate rather than render without it.
func cameraScene(built *scenemodel.Built) (*Scene, error) {
	scene := &Scene{Sky: buildBakeSky(&built.Environment)}
	// The rasterizer lights with the sky only through image-based lighting, scaled by Environment.IBLIntensity (0 for color, gradient and procedural skies unless iblIntensity is set), so the sky lights the render by the same factor while its background stays visible.
	skyLighting := built.Environment.IBLIntensity
	scene.Sky.Lighting = &skyLighting
	partCounters := make(map[string]int)
	for _, d := range built.Drawables {
		if d == nil || d.Node == nil || !d.Node.EffectiveVisible() || !d.Node.EffectiveEnabled() {
			continue
		}
		world := d.Node.WorldMatrix()
		for pi := range d.Parts {
			p := &d.Parts[pi]
			partIdx := partCounters[d.Object]
			partCounters[d.Object] = partIdx + 1
			scene.Meshes = append(scene.Meshes, StaticMesh{
				Object:   d.Object,
				Part:     partIdx,
				Mesh:     p.Mesh,
				World:    world,
				Material: partMaterial(p),
			})
		}
	}
	for _, l := range built.Lights {
		if l == nil || l.Node == nil || !l.Node.EffectiveVisible() || !l.Node.EffectiveEnabled() || l.Doc.Bake == "off" {
			continue
		}
		sl, ok := staticLightFromScene(l)
		if !ok {
			return nil, fmt.Errorf("lightbake: light %q: kind %q is not supported by RenderCamera", l.Object, l.Doc.Kind)
		}
		scene.Lights = append(scene.Lights, sl)
	}
	return scene, nil
}

// renderSceneCamera path-traces cam's view of scene; see [RenderCamera].
func renderSceneCamera(scene *Scene, cam *scene3d.Camera, opts CameraRenderOptions) (*CameraImage, error) {
	if cam == nil {
		return nil, errors.New("lightbake: nil camera")
	}
	opts, err := opts.normalized()
	if err != nil {
		return nil, err
	}
	invVP, ok := cam.ViewProj().Inverse()
	if !ok {
		return nil, errors.New("lightbake: camera view-projection matrix is not invertible")
	}

	materials := make([]Material, len(scene.Meshes))
	var tris []bvhTriangle
	for i := range scene.Meshes {
		sm := &scene.Meshes[i]
		if err := sm.Mesh.Validate(); err != nil {
			return nil, fmt.Errorf("lightbake: object %q part %d invalid mesh: %w", sm.Object, sm.Part, err)
		}
		materials[i] = sm.Material
		world := sm.World
		if world == (math3d.Mat4{}) {
			world = math3d.Mat4Identity()
		}
		forEachWorldTriangle(sm.Mesh, world, func(_ int, _ [3]uint32, tri bvhTriangle) {
			tri.matIdx = i
			tri.doubleSided = sm.Material.DoubleSided
			tri.origIdx = len(tris)
			tris = append(tris, tri)
		})
	}
	emissives, totalEmissiveFlux := buildEmissiveTable(tris, materials)
	rt := &rayTracer{
		bvh:               buildBVH(tris),
		tris:              tris,
		materials:         materials,
		texs:              decodeMaterialTextures(materials),
		lights:            scene.Lights,
		sky:               &scene.Sky,
		emissives:         emissives,
		totalEmissiveFlux: totalEmissiveFlux,
	}

	w, h := opts.Width, opts.Height
	out := &CameraImage{Width: w, Height: h, Pix: make([]math3d.Vec3, w*h)}
	tilesX := (w + cameraTileSize - 1) / cameraTileSize
	tilesY := (h + cameraTileSize - 1) / cameraTileSize
	tileCh := make(chan int, tilesX*tilesY)
	for i := range tilesX * tilesY {
		tileCh <- i
	}
	close(tileCh)

	var wg sync.WaitGroup
	workers := min(opts.Workers, tilesX*tilesY)
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for tile := range tileCh {
				x0 := (tile % tilesX) * cameraTileSize
				y0 := (tile / tilesX) * cameraTileSize
				for y := y0; y < min(y0+cameraTileSize, h); y++ {
					for x := x0; x < min(x0+cameraTileSize, w); x++ {
						out.Pix[y*w+x] = rt.renderPixel(invVP, x, y, opts)
					}
				}
			}
		}()
	}
	wg.Wait()
	return out, nil
}

// renderPixel averages opts.Samples jittered primary rays through pixel (x, y); each sample's RNG depends only on the seed, the pixel and the sample index.
func (rt *rayTracer) renderPixel(invVP math3d.Mat4, x, y int, opts CameraRenderOptions) math3d.Vec3 {
	var sum math3d.Vec3
	fw, fh := float32(opts.Width), float32(opts.Height)
	for s := range opts.Samples {
		rng := newTexelRNG(opts.Seed, uint64(x), uint64(y), uint64(s))
		sx := float32(x) + rng.float32()
		sy := float32(y) + rng.float32()
		ndcX := 2*sx/fw - 1
		ndcY := 1 - 2*sy/fh
		nearPt := invVP.TransformPoint(math3d.Vec3{X: ndcX, Y: ndcY, Z: 0})
		farPt := invVP.TransformPoint(math3d.Vec3{X: ndcX, Y: ndcY, Z: 1})
		dir := farPt.Sub(nearPt)
		l := dir.Len()
		if !(l > 0) || !isFinite32(l) {
			continue
		}
		sum = sum.Add(rt.cameraRadiance(Ray{Origin: nearPt, Dir: dir.Scale(1 / l)}, opts.Bounces, &rng))
	}
	return sum.Scale(1 / float32(opts.Samples))
}

// cameraRadiance returns the outgoing radiance toward the camera along primary ray r: emission plus diffuse albedo times irradiance / pi, which evalDirectLights, sampleDirectEmissive and traceIndirectPath already estimate.
func (rt *rayTracer) cameraRadiance(r Ray, bounces int, rng *texelRNG) math3d.Vec3 {
	hit, ok := rt.bvh.Intersect(r, 0, float32(math.Inf(1)))
	if !ok {
		return rt.sky.background(r.Dir)
	}
	mat := &rt.materials[hit.MatIdx]
	irr, _, _ := rt.evalDirectLights(hit.Pos, hit.Normal, hit.FaceNormal)
	if len(rt.emissives) > 0 {
		ec, _ := rt.sampleDirectEmissive(hit.Pos, hit.Normal, hit.FaceNormal, rng)
		irr = irr.Add(ec)
	}
	ac, _, _ := rt.sampleAreaLights(hit.Pos, hit.Normal, hit.FaceNormal, rng)
	irr = irr.Add(ac)
	if bounces > 0 {
		dir := sampleCosineHemisphere(hit.Normal, rng.float32(), rng.float32())
		if dir.Dot(hit.FaceNormal) <= 0 {
			dir = sampleCosineHemisphere(hit.FaceNormal, rng.float32(), rng.float32())
		}
		ind := rt.traceIndirectPath(hit.Pos.Add(hit.FaceNormal.Scale(rayNormalBias)), dir, bounces, rng)
		irr = irr.Add(clampRadianceMax(ind, maxIndirectClamp))
	}
	return mat.Emissive.Add(mulVec3(rt.diffuseAlbedo(hit.MatIdx, hit.UV0), irr))
}

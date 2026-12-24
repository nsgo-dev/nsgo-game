package lightbake

import (
	"image"
	"image/color"
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

// shuttered merges a scene posed at steps even moments from 0 to 1, as RenderCamera does, and returns it with the opening camera.
func shuttered(t testing.TB, steps int, pose func(f float32) (*Scene, *scene3d.Camera)) (*Scene, *scene3d.Camera) {
	t.Helper()
	scenes, cams := make([]*Scene, steps), make([]scene3d.Camera, steps)
	for k := range steps {
		scene, cam := pose(float32(k) / float32(steps-1))
		scenes[k], cams[k] = scene, *cam
	}
	scene, err := mergeSteps(scenes, cams, CameraPanorama{})
	if err != nil {
		t.Fatal(err)
	}
	return scene, &cams[0]
}

func mustRender(t testing.TB, scene *Scene, cam *scene3d.Camera, opts CameraRenderOptions) *CameraImage {
	t.Helper()
	img, err := renderSceneCamera(scene, cam, opts)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// assertBlurMatchesFrames checks that a shuttered render is the average of still frames spread evenly over the shutter. It compares both, alpha included, in blocks of pixels against the noise that two seeds of each show there.
func assertBlurMatchesFrames(t *testing.T, scene *Scene, cam *scene3d.Camera, opts CameraRenderOptions, frames int, pose func(f float32) (*Scene, *scene3d.Camera)) {
	t.Helper()
	const block = 4
	coarse := func(img *CameraImage) []math3d.Vec3 {
		w := img.Width / block
		out := make([]math3d.Vec3, w*(img.Height/block))
		for y := range img.Height / block * block {
			for x := range w * block {
				c := img.At(x, y)
				if img.Alpha != nil {
					a := img.Alpha[y*img.Width+x]
					c = c.Add(math3d.Vec3{X: a, Y: a, Z: a})
				}
				out[y/block*w+x/block] = out[y/block*w+x/block].Add(c.Scale(1.0 / (block * block)))
			}
		}
		return out
	}
	var blur, still [2][]math3d.Vec3
	for i := range 2 {
		opts.Seed = uint64(i + 1)
		blur[i] = coarse(mustRender(t, scene, cam, opts))
		still[i] = make([]math3d.Vec3, len(blur[i]))
		o := opts
		o.Samples = max(1, opts.Samples/frames)
		for k := range frames {
			o.Seed = uint64(1000*(i+1) + k)
			s, c := pose((float32(k) + 0.5) / float32(frames))
			for j, v := range coarse(mustRender(t, s, c, o)) {
				still[i][j] = still[i][j].Add(v.Scale(1 / float32(frames)))
			}
		}
	}
	var diff, noise float64
	for j := range blur[0] {
		diff += float64(blur[0][j].Add(blur[1][j]).Sub(still[0][j]).Sub(still[1][j]).Scale(0.5).LenSq())
		noise += float64(blur[0][j].Sub(blur[1][j]).Scale(0.5).LenSq() + still[0][j].Sub(still[1][j]).Scale(0.5).LenSq())
	}
	n := float64(len(blur[0]))
	t.Logf("rms difference %.4g, rms noise %.4g over %v blocks", math.Sqrt(diff/n), math.Sqrt(noise/n), n)
	// Both sums have the same mean without bias; the frames' own spacing adds a little to the first.
	if !(diff <= 1.8*noise+n*1e-7) {
		t.Errorf("the blur differs from the average of still frames by %.4g rms, against noise of %.4g", math.Sqrt(diff/n), math.Sqrt(noise/n))
	}
}

// TestShutterStreak checks that a sphere at constant speed leaves a streak as long as speed times shutter, whose brightness is the share of the shutter it covers each point, rising and falling smoothly at the ends rather than in copies.
func TestShutterStreak(t *testing.T) {
	const r, speed, size = 0.1, 1.2, 64
	mesh := smoothUVSphere(r, 48, 24)
	for _, open := range []float32{0.5, 1} {
		travel := speed * open
		scene, cam := shuttered(t, 2, func(f float32) (*Scene, *scene3d.Camera) {
			return &Scene{Meshes: []StaticMesh{{Mesh: mesh, World: math3d.Translate(math3d.Vec3{X: travel * (f - 0.5)}), Material: Material{Emissive: math3d.Vec3One()}}}}, frontCamera()
		})
		img := mustRender(t, scene, cam, CameraRenderOptions{Width: size, Height: size, Samples: 256, DirectOnly: true})
		plateau := 2 * r / float64(travel)
		profile := make([]float64, size)
		var worst float64
		for x := range size {
			// The rows next to the axis, where the sphere's chord is its diameter.
			profile[x] = float64(img.At(x, size/2).X+img.At(x, size/2-1).X) / 2
			px := (float32(x)+0.5)/size*2 - 1
			want := float64(max(0, min(px+r, travel/2)-max(px-r, -travel/2)) / travel)
			worst = max(worst, math.Abs(profile[x]-want))
		}
		// The profile crosses half its height where the path starts and ends.
		var ends []float64
		for x := range size - 1 {
			a, b := profile[x]-plateau/2, profile[x+1]-plateau/2
			if (a < 0) != (b < 0) {
				ends = append(ends, (float64(x)+0.5+a/(a-b))/size*2-1)
			}
		}
		if len(ends) != 2 {
			t.Fatalf("shutter %v: the profile crosses half its height at %v, want one rise and one fall", open, ends)
		}
		length := ends[1] - ends[0]
		t.Logf("shutter %v: worst error %.3f of the profile, streak %.3f long, want %.3f", open, worst, length, travel)
		// Negated so a NaN, which max propagates, fails the check instead of passing it.
		if !(worst <= 0.035) {
			t.Errorf("shutter %v: streak profile is off by up to %v", open, worst)
		}
		if !(math.Abs(length-float64(travel)) <= 0.03*float64(travel)) {
			t.Errorf("shutter %v: streak is %v long, want %v", open, length, travel)
		}
	}
}

// movingCorner is cornerScene with everything in it moving: the gold sphere turns, stretches and travels, the glass one falls, the lamp travels, turns and grows, the floor buckles, the wall slides, the lights move and dim, and the camera pans.
func movingCorner(f float32) (*Scene, *scene3d.Camera) {
	s := cornerScene()
	floor := s.Meshes[0].Mesh
	floor.Positions = slices.Clone(floor.Positions)
	floor.Positions[0].Z += 0.5 * f
	s.Meshes[0].Mesh = floor
	s.Meshes[1].World = math3d.Translate(math3d.Vec3{Z: 0.4 * f}).Mul(s.Meshes[1].World)
	s.Meshes[2].World = math3d.Translate(math3d.Vec3{X: 0.5 * f, Y: 1.5}).Mul(math3d.RotateX(math.Pi/2 + 0.6*f)).Mul(math3d.Scale(math3d.Vec3{X: 1 + f, Y: 1 + 0.5*f, Z: 1}))
	s.Meshes[3].World = math3d.Translate(math3d.Vec3{X: 0.2 + 0.4*f, Y: 0.3, Z: 0.4}).Mul(math3d.RotateY(1.5 * f)).Mul(math3d.Scale(math3d.Vec3{X: 0.6 - 0.3*f, Y: 0.6, Z: 0.6}))
	s.Meshes[3].Material = Material{BaseColor: math3d.Vec3{X: 1, Y: 0.77, Z: 0.34}, Metallic: 1, Roughness: 0.5}
	s.Meshes[4].World = math3d.Translate(math3d.Vec3{X: -0.4, Y: 0.6 - 0.3*f, Z: 0.6}).Mul(math3d.Scale(math3d.Vec3{X: 0.6, Y: 0.6, Z: 0.6}))
	s.Lights[0].Position.X -= f
	s.Lights[0].Intensity *= 1 - 0.5*f
	s.Lights[1].Position.Z += 0.6 * f
	s.Lights[1].Width += 0.4 * f
	cam := cornerCamera()
	cam.Pos.X += 0.3 * f
	return s, cam
}

// TestShutterMatchesStillFrames checks the whole estimator, light sampling of moving emitters and its weights included, against brute force.
func TestShutterMatchesStillFrames(t *testing.T) {
	scene, cam := shuttered(t, 17, movingCorner)
	for _, sampler := range []CameraSampler{CameraSamplerIndependent, CameraSamplerSobol} {
		opts := CameraRenderOptions{Width: 48, Height: 36, Samples: 128, Bounces: 2, Sampler: sampler}
		assertBlurMatchesFrames(t, scene, cam, opts, 64, movingCorner)
	}
}

// TestShutterWeighsGrowingEmitters lights a floor by a lamp just in front of it whose area grows 25 times while the shutter is open. Light sampling and sampled directions each find much of its light, so the mean is off unless both use the lamp's area at the moment in their densities.
func TestShutterWeighsGrowingEmitters(t *testing.T) {
	pose := func(f float32) (*Scene, *scene3d.Camera) {
		s := 0.2 + 0.8*f
		return &Scene{Meshes: []StaticMesh{
			{Mesh: cameraQuad(2), Material: Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8}, Roughness: 1}},
			// It faces the floor, so the camera sees through its back.
			{Mesh: cameraQuad(0.5), World: math3d.Translate(math3d.Vec3{Z: 0.3}).Mul(math3d.RotateY(math.Pi)).Mul(math3d.Scale(math3d.Vec3{X: s, Y: s, Z: 1})), Material: Material{Emissive: math3d.Vec3One()}},
		}}, frontCamera()
	}
	opts := CameraRenderOptions{Width: 16, Height: 16, Samples: 1024, Bounces: 1, Seed: 1}
	scene, cam := shuttered(t, 2, pose)
	got := avgImageRadiance(mustRender(t, scene, cam, opts)).X
	const frames = 32
	opts.Samples /= frames
	var want float32
	for k := range frames {
		opts.Seed = uint64(k + 100)
		s, c := pose((float32(k) + 0.5) / frames)
		want += avgImageRadiance(mustRender(t, s, c, opts)).X / frames
	}
	t.Logf("mean %v, still frames average %v", got, want)
	if !(want > 0.02) || !(math.Abs(float64(got/want-1)) <= 0.015) {
		t.Errorf("mean %v, want the still frames' %v", got, want)
	}
}

// TestShutterPansFisheyeOutOfFocus turns a fisheye camera with an open lens past three plain boxes while the shutter is open.
func TestShutterPansFisheyeOutOfFocus(t *testing.T) {
	scenery := &Scene{}
	for i, c := range []math3d.Vec3{{X: 1, Y: 0.3, Z: 0.2}, {X: 0.2, Y: 1, Z: 0.3}, {X: 0.3, Y: 0.2, Z: 1}} {
		scenery.Meshes = append(scenery.Meshes, StaticMesh{Mesh: closedBoxMesh(0.25, 0.6, 0.25), World: math3d.Translate(math3d.Vec3{X: float32(i) - 1, Y: 0.4, Z: 0.5 * float32(i)}), Material: Material{BaseColor: c, Unlit: true}})
	}
	pan := func(f float32) (*Scene, *scene3d.Camera) {
		cam := cornerCamera()
		cam.Pos.X -= 0.5 * f
		cam.LookAt(math3d.Vec3{X: f - 0.8, Y: 0.3}, math3d.Vec3Up())
		s := *scenery
		return &s, cam
	}
	scene, cam := shuttered(t, 9, pan)
	dof := render3d.DepthOfFieldConfigFromCamera(cam, 3, 0.5, 2)
	opts := CameraRenderOptions{Width: 48, Height: 36, Samples: 128, DirectOnly: true, DepthOfField: &dof, Panorama: CameraPanorama{Kind: PanoramaFisheyeEquidistant, FieldOfView: 1.6}}
	assertBlurMatchesFrames(t, scene, cam, opts, 64, pan)
	// A camera that stands still halfway through the pan must give something else, or the comparison would prove nothing.
	middle, half := pan(0.5)
	still := mustRender(t, middle, half, opts)
	blur := mustRender(t, scene, cam, opts)
	opts.Seed = 5
	again := mustRender(t, scene, cam, opts)
	var moved, noise float64
	for i, c := range blur.Pix {
		moved += float64(c.Sub(still.Pix[i]).LenSq())
		noise += float64(c.Sub(again.Pix[i]).LenSq())
	}
	t.Logf("the middle frame is %.1f times as far from the blur as another seed", math.Sqrt(moved/noise))
	if !(moved >= 2*noise) {
		t.Error("the pan hardly differs from its middle frame")
	}
}

// shutterSurface is a material that reads more of a triangle than its vertices, or an option that traces rays of its own.
type shutterSurface struct {
	mat  Material
	opts CameraRenderOptions
	// rays and floor are the ray flags of the box and of the floor.
	rays, floor scenemodel.RayFlags
	// dark leaves only the sun to light the scene.
	dark bool
	// shadowMask is the sun's; the box is on layer 2 and the floor on layer 1.
	shadowMask uint32
}

// scene is boxOnFloor with c's box and ray flags.
func (c shutterSurface) scene(world math3d.Mat4) *Scene {
	s := boxOnFloor(c.mat, world)
	s.Meshes[0].Object, s.Meshes[1].Object = "floor", "box"
	s.Meshes[0].rays, s.Meshes[1].rays = c.floor, c.rays
	s.Meshes[0].Layer, s.Meshes[1].Layer = 1, 2
	s.Lights[0].ShadowMask = c.shadowMask
	if c.dark {
		s.Sky = Sky{}
	}
	return s
}

func shutterSurfaces() map[string]shutterSurface {
	gray := math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8}
	return map[string]shutterSurface{
		"normal map": {mat: Material{BaseColor: gray, Roughness: 0.6, NormalTexture: tiltedNormals(), NormalScale: 1}},
		"triplanar":  {mat: Material{BaseColor: gray, Roughness: 0.6, NormalTexture: tiltedNormals(), NormalScale: 1, Triplanar: true}},
		"blended":    {mat: Material{BaseColor: gray, Roughness: 1, Alpha: 0.5, AlphaMode: render3d.AlphaBlend, DoubleSided: true}},
		"anisotropy": {mat: Material{BaseColor: gray, Metallic: 1, Roughness: 0.5, Anisotropy: render3d.AnisotropyFeature{Strength: 0.7}}},
		"glowing":    {mat: Material{BaseColor: gray, Roughness: 0.5, Emissive: math3d.Vec3{X: 3, Y: 2, Z: 1}}},
		"glass shadow": {
			mat:  Material{BaseColor: math3d.Vec3{X: 0.4, Y: 0.9, Z: 0.5}, Roughness: 0.3, Transmission: 1, IOR: 1.5},
			opts: CameraRenderOptions{TransmissiveShadows: true},
		},
		"random walk": {
			mat:  Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.6, Z: 0.4}, Roughness: 0.6, Subsurface: render3d.SubsurfaceFeature{Amount: 1, Color: [3]float32{1, 0.6, 0.4}, Radius: 0.1}},
			opts: CameraRenderOptions{RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{}},
		},
		"bevel": {mat: Material{BaseColor: gray, Metallic: 1, Roughness: 0.4, BevelRadius: 0.1, BevelSamples: 4, AORadius: 0.3, AOStrength: 0.8, AOSamples: 2}},
		"beveled walk": {
			mat:  Material{BaseColor: gray, Roughness: 0.6, BevelRadius: 0.1, BevelSamples: 4, Subsurface: render3d.SubsurfaceFeature{Amount: 1, Color: [3]float32{1, 0.6, 0.4}, Radius: 0.1}},
			opts: CameraRenderOptions{RandomWalkSubsurface: &RandomWalkSubsurfaceOptions{}},
		},
		"pass-through limit": {
			mat:  Material{BaseColor: gray, Roughness: 1, Alpha: 0.4, AlphaMode: render3d.AlphaBlend, DoubleSided: true},
			opts: CameraRenderOptions{TransparentBounces: 1},
		},
		"bounce limits": {
			mat:  Material{BaseColor: gray, Roughness: 0.3, Transmission: 0.6, IOR: 1.5, Emissive: math3d.Vec3{X: 3, Y: 2, Z: 1}},
			opts: CameraRenderOptions{TransmissiveShadows: true, DiffuseBounces: 1, GlossyBounces: 1, TransmissionBounces: 1},
		},
		"hidden from diffuse rays": {mat: Material{BaseColor: gray, Roughness: 0.5, Emissive: math3d.Vec3{X: 3, Y: 2, Z: 1}}, rays: scenemodel.RayFlags{Hidden: scenemodel.RayDiffuse}},
		"hidden from the camera":   {mat: Material{BaseColor: gray, Roughness: 0.5}, rays: scenemodel.RayFlags{Hidden: scenemodel.RayCamera}},
		"glows without shadow":     {mat: Material{BaseColor: gray, Roughness: 0.5, Emissive: math3d.Vec3{X: 3, Y: 2, Z: 1}}, rays: scenemodel.RayFlags{Hidden: scenemodel.RayShadow}},
		"holdout":                  {mat: Material{BaseColor: gray, Roughness: 0.5}, rays: scenemodel.RayFlags{Holdout: true}},
		"over a shadow catcher":    {mat: Material{Roughness: 1}, floor: scenemodel.RayFlags{ShadowCatcher: true}, dark: true},
		"masked shadow":            {mat: Material{BaseColor: gray, Roughness: 1}, shadowMask: 2, dark: true},
		"displaced": {
			mat:  Material{BaseColor: gray, Roughness: 0.6, Triplanar: true, DisplacementTexture: tiltedNormals(), Displacement: render3d.DisplacementFeature{Scale: 0.1}},
			opts: CameraRenderOptions{Displacement: &DisplacementOptions{EdgeLength: 0.1}},
		},
		"dispersive": {mat: Material{BaseColor: gray, Roughness: 0.1, Transmission: 1, IOR: 1.5, Dispersion: 1}},
	}
}

// boxOnFloor is a box of mat, placed by world, over a floor under a sun and a gradient sky.
func boxOnFloor(mat Material, world math3d.Mat4) *Scene {
	return &Scene{
		Meshes: []StaticMesh{
			{Mesh: cameraQuad(1.5), World: math3d.RotateX(-math.Pi / 2), Material: Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8}, Roughness: 1}},
			{Mesh: closedBoxMesh(0.4, 0.25, 0.4), World: world, Material: mat},
		},
		Lights: []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{X: -0.5, Y: -1, Z: -0.4}, Color: math3d.Vec3One(), Intensity: 3}},
		Sky:    Sky{Enabled: true, Gradient: true, Zenith: math3d.Vec3{X: 0.3, Y: 0.4, Z: 0.5}, Horizon: math3d.Vec3{X: 0.4, Y: 0.4, Z: 0.4}, Ground: math3d.Vec3{X: 0.2, Y: 0.2, Z: 0.2}},
	}
}

// TestShutterMatchesStillFramesPerSurface repeats the comparison for each of shutterSurfaces.
func TestShutterMatchesStillFramesPerSurface(t *testing.T) {
	for name, tc := range shutterSurfaces() {
		t.Run(name, func(t *testing.T) {
			pose := func(f float32) (*Scene, *scene3d.Camera) {
				return tc.scene(math3d.Translate(math3d.Vec3{X: 0.6*f - 0.3, Y: 0.5}).Mul(math3d.RotateY(1.2 * f)).Mul(math3d.RotateX(0.5 * f))), cornerCamera()
			}
			scene, cam := shuttered(t, 9, pose)
			opts := tc.opts
			opts.Width, opts.Height, opts.Samples, opts.Bounces = 40, 32, 128, 2
			assertBlurMatchesFrames(t, scene, cam, opts, 64, pose)
		})
	}
}

// TestMovingMeshTracesLikeStillOne traces a mesh that stands still as if it moved, which must give every bit of what the static path gives, for each of shutterSurfaces.
func TestMovingMeshTracesLikeStillOne(t *testing.T) {
	for name, tc := range shutterSurfaces() {
		t.Run(name, func(t *testing.T) {
			// The inverse of a translation is exact, so both paths compute the same normals.
			scene := tc.scene(math3d.Translate(math3d.Vec3{X: 0.25, Y: 0.5}))
			opts := tc.opts
			opts.Width, opts.Height, opts.Samples, opts.Bounces, opts.Seed = 32, 24, 8, 3, 9
			opts.Passes, opts.LightGroups = PassLight|PassData, &CameraLightGroups{{Name: "box", Objects: []string{"box"}}}
			want := mustRender(t, scene, cornerCamera(), opts)
			box := &scene.Meshes[1]
			pose := meshPose{world: box.World, positions: box.Mesh.Positions, normals: box.Mesh.Normals, tangents: box.Mesh.Tangents}
			scene.motion = &sceneMotion{steps: 2, meshes: []*meshMotion{nil, {to: 1, poses: []meshPose{pose, pose}}}}
			got := mustRender(t, scene, cornerCamera(), opts)
			if !slices.Equal(got.Alpha, want.Alpha) {
				t.Error("the alpha differs")
			}
			if name == "displaced" {
				// Its normals point every way, and the compiler may round the two paths' products differently.
				for i, c := range got.Pix {
					if d := c.Sub(want.Pix[i]).Len(); !(d <= 2e-6*(1+want.Pix[i].Len())) {
						t.Fatalf("pixel %d is %v, want %v", i, c, want.Pix[i])
					}
				}
				return
			}
			assertImagesBitIdentical(t, got, want)
			if !reflect.DeepEqual(got.Passes, want.Passes) {
				t.Error("the passes differ")
			}
		})
	}
}

// TestShutterBlursPasses moves the camera and a box while the shutter is open and checks the passes against still frames.
func TestShutterBlursPasses(t *testing.T) {
	pose := func(f float32) (*Scene, *scene3d.Camera) {
		s := shutterSurface{mat: Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.4, Z: 0.2}, Roughness: 0.5}}.scene(math3d.Translate(math3d.Vec3{X: 0.6*f - 0.3, Y: 0.3}))
		s.Meshes[0].World = s.Meshes[0].World.Mul(math3d.Scale(math3d.Vec3{X: 20, Y: 20, Z: 20}))
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 3 + 2*f}, math3d.DegToRad(40), 1, 0.1, 100)
		cam.LookAt(math3d.Vec3{}, math3d.Vec3UnitZ())
		return s, cam
	}
	const size, frames = 24, 32
	opts := CameraRenderOptions{Width: size, Height: size, Samples: 256, Bounces: 1, Seed: 1, Passes: PassLight | PassData, LightGroups: &CameraLightGroups{{Name: "sky", Environment: true}}}
	scene, cam := shuttered(t, 9, pose)
	blur := mustRender(t, scene, cam, opts)
	depth, albedo := make([]float32, size*size), make([]math3d.Vec3, size*size)
	opts.Samples /= frames
	for k := range frames {
		s, c := pose((float32(k) + 0.5) / frames)
		opts.Seed = uint64(k + 100)
		p := mustRender(t, s, c, opts).Passes
		for i := range depth {
			depth[i] += p.Depth[i] / frames
			albedo[i] = albedo[i].Add(p.Albedo[i].Scale(1.0 / frames))
		}
	}
	for i, c := range blur.Pix {
		p := blur.Passes
		if d := p.Depth[i] - depth[i]; !(math.Abs(float64(d)) <= 0.12) {
			t.Fatalf("pixel %d: depth %v, the still frames' average is %v", i, p.Depth[i], depth[i])
		}
		if !(p.Albedo[i].Sub(albedo[i]).Len() <= 0.15) {
			t.Fatalf("pixel %d: albedo %v, the still frames' average is %v", i, p.Albedo[i], albedo[i])
		}
		sum := p.Emission[i].Add(p.Environment[i])
		for _, l := range []CameraLobePass{p.Diffuse, p.Glossy, p.Transmission} {
			sum = sum.Add(mulVec3(l.Direct[i].Add(l.Indirect[i]), l.Color[i]))
		}
		if groups := p.LightGroups[0][i].Add(p.Ungrouped[i]); !(sum.Sub(c).Len() <= 1e-3) || !(groups.Sub(c).Len() <= 1e-3) {
			t.Fatalf("pixel %d: the lobes add up to %v and the light groups to %v, not %v", i, sum, groups, c)
		}
	}
}

// TestShutterTurnsPointCookies turns and moves a point light with a cubemap cookie over a floor.
func TestShutterTurnsPointCookies(t *testing.T) {
	strip := image.NewNRGBA(image.Rect(0, 0, 48, 8))
	for i := range 48 * 8 {
		c := color.NRGBA{R: 30, G: 30, B: 200, A: 255}
		if i%8 < 4 {
			c = color.NRGBA{R: 255, G: 200, B: 20, A: 255}
		}
		strip.SetNRGBA(i%48, i/48, c)
	}
	pose := func(f float32) (*Scene, *scene3d.Camera) {
		s := boxOnFloor(Material{BaseColor: math3d.Vec3One(), Roughness: 1}, math3d.Translate(math3d.Vec3{Y: -5}))
		s.Sky = Sky{}
		s.Lights = []StaticLight{{Kind: LightPoint, Position: math3d.Vec3{X: 0.5 * f, Y: 1}, Color: math3d.Vec3One(), Intensity: 3, Projector: strip, Rotation: math3d.QuatFromAxisAngle(math3d.Vec3Up(), 1.2*f)}}
		return s, cornerCamera()
	}
	scene, cam := shuttered(t, 9, pose)
	opts := CameraRenderOptions{Width: 40, Height: 32, Samples: 128, DirectOnly: true}
	assertBlurMatchesFrames(t, scene, cam, opts, 64, pose)
}

// TestShutterGrowsLightShapes grows a point light from nothing into a sphere and narrows an area light's spread while the shutter is open, and compares the soft shadows of a box.
func TestShutterGrowsLightShapes(t *testing.T) {
	pose := func(f float32) (*Scene, *scene3d.Camera) {
		s := boxOnFloor(Material{BaseColor: math3d.Vec3One(), Roughness: 1}, math3d.Translate(math3d.Vec3{Y: 0.5}))
		s.Sky = Sky{}
		s.Lights = []StaticLight{
			{Kind: LightPoint, Position: math3d.Vec3{X: -0.6, Y: 1.4}, Color: math3d.Vec3{X: 1, Y: 0.5, Z: 0.2}, Intensity: 2, Radius: 0.5 * f},
			{Kind: LightArea, Position: math3d.Vec3{X: 0.6, Y: 1.2}, Direction: math3d.Vec3{Y: -1}, Right: math3d.Vec3UnitX(), Width: 0.5, Height: 0.5, Color: math3d.Vec3{X: 0.2, Y: 0.5, Z: 1}, Intensity: 2, Spread: math.Pi * (1 - 0.7*f)},
		}
		return s, cornerCamera()
	}
	scene, cam := shuttered(t, 2, pose)
	assertBlurMatchesFrames(t, scene, cam, CameraRenderOptions{Width: 40, Height: 32, Samples: 1024, DirectOnly: true}, 256, pose)
}

// TestShutterFindsGrowingLightWithoutBounces grows a point light from nothing into a sphere, alone over a glossy box and floor, between which reflections run out of bounces before they reach it.
func TestShutterFindsGrowingLightWithoutBounces(t *testing.T) {
	pose := func(f float32) (*Scene, *scene3d.Camera) {
		metal := Material{BaseColor: math3d.Vec3One(), Metallic: 1, Roughness: 0.3}
		s := boxOnFloor(metal, math3d.Translate(math3d.Vec3{Y: 0.25}))
		s.Meshes[0].Material = metal
		s.Sky = Sky{}
		s.Lights = []StaticLight{{Kind: LightPoint, Position: math3d.Vec3{X: -0.6, Y: 1.1}, Color: math3d.Vec3One(), Intensity: 1, Radius: 0.6 * f}}
		return s, cornerCamera()
	}
	scene, cam := shuttered(t, 2, pose)
	// A tiny bright sphere gives rare strong samples, so compare whole images rather than blocks.
	opts := CameraRenderOptions{Width: 40, Height: 32, Samples: 1024, Bounces: 2, DiffuseBounces: 1, GlossyBounces: 1, Seed: 1}
	// Little of the image comes from paths that run out, so check too that they still look for the light, a mere point at the first pose.
	rt := rayTracer{lights: scene.Lights, motion: newTracerMotion(scene.motion, nil, &BVH{})}
	if p := rt.newLightPaths(&opts); p == nil || !p.sampledEmitters {
		t.Error("paths out of bounces ignore the light")
	}
	got := avgImageRadiance(mustRender(t, scene, cam, opts)).X
	const frames = 64
	opts.Samples /= frames
	var want float32
	for k := range frames {
		opts.Seed = uint64(k + 100)
		s, c := pose((float32(k) + 0.5) / frames)
		want += avgImageRadiance(mustRender(t, s, c, opts)).X / frames
	}
	t.Logf("mean %v, still frames average %v", got, want)
	if !(want > 0.005) || !(abs32(got-want) <= 0.012*want) {
		t.Errorf("mean %v, want the still frames' %v", got, want)
	}
}

// TestShutterMovesLightsAmongMany raises two sphere lights from under the floor past more still lamps than are sampled one by one, over a glossy box that reflects them.
func TestShutterMovesLightsAmongMany(t *testing.T) {
	pose := func(f float32) (*Scene, *scene3d.Camera) {
		s := boxOnFloor(Material{BaseColor: math3d.Vec3One(), Metallic: 1, Roughness: 0.4}, math3d.Translate(math3d.Vec3{Y: 0.25}))
		s.Sky = Sky{}
		s.Lights = nil
		for i := range 2 * lightTreeThreshold {
			s.Lights = append(s.Lights, StaticLight{Kind: LightPoint, Position: math3d.Vec3{X: float32(i%4) - 1.5, Y: 1.5, Z: float32(i/4) - 1.5}, Color: math3d.Vec3{X: 1, Y: 0.2, Z: 0.2}, Intensity: 0.05})
		}
		for _, x := range []float32{-0.8, 0.8} {
			s.Lights = append(s.Lights, StaticLight{Kind: LightPoint, Position: math3d.Vec3{X: x, Y: 2.4*f - 1.2}, Color: math3d.Vec3{X: 0.2, Y: 0.2, Z: 1}, Intensity: 0.5, Radius: 0.2})
		}
		return s, cornerCamera()
	}
	scene, cam := shuttered(t, 2, pose)
	assertBlurMatchesFrames(t, scene, cam, CameraRenderOptions{Width: 40, Height: 32, Samples: 512, Bounces: 1}, 64, pose)
}

// TestShutterMovesShaderGraphs moves the camera and a box whose shader graph, on the still floor too, cuts holes and mixes colors by the places of the surface and the camera.
func TestShutterMovesShaderGraphs(t *testing.T) {
	graph, err := render3d.ParseShaderGraph([]byte(`version: 1
name: stripes
outputMode: unlit
alphaMode: mask
nodes:
  - {id: world, kind: worldPosition}
  - {id: eye, kind: cameraPosition}
  - {id: sum, kind: add}
  - {id: parts, kind: split}
  - {id: stripe, kind: sin}
  - {id: wide, kind: mul, inputs: {b: [9]}}
  - {id: hole, kind: step, inputs: {edge: [0]}}
  - {id: color, kind: abs}
  - {id: out, kind: outputUnlit}
edges:
  - {fromNode: world, fromSocket: out, toNode: sum, toSocket: a}
  - {fromNode: eye, fromSocket: out, toNode: sum, toSocket: b}
  - {fromNode: sum, fromSocket: out, toNode: parts, toSocket: in}
  - {fromNode: parts, fromSocket: x, toNode: wide, toSocket: a}
  - {fromNode: wide, fromSocket: out, toNode: stripe, toSocket: in}
  - {fromNode: stripe, fromSocket: out, toNode: hole, toSocket: x}
  - {fromNode: sum, fromSocket: out, toNode: color, toSocket: in}
  - {fromNode: color, fromSocket: out, toNode: out, toSocket: color}
  - {fromNode: hole, fromSocket: out, toNode: out, toSocket: opacity}
`))
	if err != nil {
		t.Fatal(err)
	}
	eval, err := render3d.NewShaderGraphEvaluator(graph)
	if err != nil {
		t.Fatal(err)
	}
	mat := Material{BaseColor: math3d.Vec3One(), ShaderGraph: eval, Unlit: true, AlphaMode: eval.AlphaMode(), AlphaCutoff: eval.AlphaCutoff()}
	pose := func(f float32) (*Scene, *scene3d.Camera) {
		s := boxOnFloor(mat, math3d.Translate(math3d.Vec3{X: 0.5*f - 0.25, Y: 0.3}))
		s.Meshes[0].Material = mat
		cam := cornerCamera()
		cam.Pos.X += 0.2 * f
		return s, cam
	}
	scene, cam := shuttered(t, 2, pose)
	assertBlurMatchesFrames(t, scene, cam, CameraRenderOptions{Width: 40, Height: 32, Samples: 256, DirectOnly: true}, 64, pose)
}

// TestShutterGuidesPaths moves every mesh of a scene whose paths are guided by what they learned over the whole shutter, for any number of workers.
func TestShutterGuidesPaths(t *testing.T) {
	pose := func(f float32) (*Scene, *scene3d.Camera) {
		s := boxOnFloor(Material{BaseColor: math3d.Vec3{X: 0.9, Y: 0.6, Z: 0.3}, Roughness: 1}, math3d.Translate(math3d.Vec3{X: 0.8*f - 0.4, Y: 0.3}))
		s.Meshes[0].World = math3d.Translate(math3d.Vec3{Y: 0.05 * f}).Mul(s.Meshes[0].World)
		return s, cornerCamera()
	}
	scene, cam := shuttered(t, 2, pose)
	opts := CameraRenderOptions{Width: 40, Height: 32, Samples: 256, Bounces: 2, PathGuiding: &PathGuidingOptions{TrainingSamples: 8, always: true}}
	assertBlurMatchesFrames(t, scene, cam, opts, 32, pose)
	opts.Samples, opts.Workers = 4, 1
	one := mustRender(t, scene, cam, opts)
	opts.Workers = 7
	assertImagesBitIdentical(t, mustRender(t, scene, cam, opts), one)
	opts.PathGuiding = nil
	if slices.Equal(mustRender(t, scene, cam, opts).Pix, one.Pix) {
		t.Error("the guide changed nothing")
	}
}

// TestShutterMovesGlassThroughFog moves a box of tinted glass through glowing fog that stands still, which the glass colors inside it.
func TestShutterMovesGlassThroughFog(t *testing.T) {
	pose := func(f float32) (*Scene, *scene3d.Camera) {
		glass := Material{BaseColor: math3d.Vec3One(), Transmission: 1, IOR: 1, AttenuationDistance: 0.1, AttenuationColor: math3d.Vec3{X: 0.2, Y: 1, Z: 1}}
		s := boxOnFloor(glass, math3d.Translate(math3d.Vec3{X: 1.2*f - 0.6, Y: 0.4}))
		// Fog that only glows, in the dark, leaves little noise beside the tint.
		s.Sky, s.Lights = Sky{}, nil
		fog := fogBox(3, 2, 3, 1.5)
		fog.Color, fog.Emission = [3]float32{}, [3]float32{1, 1, 1}
		s.volumes = []render3d.FogVolume{fog}
		return s, cornerCamera()
	}
	scene, cam := shuttered(t, 2, pose)
	assertBlurMatchesFrames(t, scene, cam, CameraRenderOptions{Width: 40, Height: 32, Samples: 256, Bounces: 3, Volumes: &VolumeOptions{}}, 64, pose)
}

// TestFreezeVolumes checks that a frozen volume keeps its smoke when the simulation writes on.
func TestFreezeVolumes(t *testing.T) {
	grid := smokeGrid()
	live := func() []render3d.FogVolume {
		return []render3d.FogVolume{fogBox(1, 1, 1, 1), {DensityVolume: &render3d.FogVolumeDensity{Grid: grid}}}
	}
	frozen := freezeVolumes(live())
	if !reflect.DeepEqual(frozen, live()) {
		t.Error("the frozen volumes differ")
	}
	grid.Density[3]++
	if reflect.DeepEqual(frozen, live()) {
		t.Error("the frozen smoke went on")
	}
}

// furOnFloor returns boxOnFloor with every mesh moved by at and a tuft of thick strands, on layer 2, standing still beside the box.
func furOnFloor(at float32, shadowMask uint32) *Scene {
	s := boxOnFloor(Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.4, Z: 0.2}, Roughness: 1}, math3d.Translate(math3d.Vec3{X: at, Y: 0.3}))
	s.Meshes[0].World = math3d.Translate(math3d.Vec3{Y: 0.1 * at}).Mul(s.Meshes[0].World)
	s.Lights[0].ShadowMask = shadowMask
	fur := strandCurves{world: math3d.Mat4Identity(), root: math3d.Vec3{X: 0.5, Y: 0.3, Z: 0.1}, tip: math3d.Vec3One(), layer: 2}
	fur.strands = render3d.StrandSet{Segments: 1, RootWidth: 0.12, TipWidth: 0.08}
	for i := range 6 {
		x := 0.2*float32(i) - 0.5
		fur.strands.Points = append(fur.strands.Points, math3d.Vec3{X: x, Z: 0.5}, math3d.Vec3{X: x + 0.1, Y: 0.9, Z: 0.5})
		fur.strands.Normals = append(fur.strands.Normals, math3d.Vec3UnitZ())
	}
	s.furs = []strandCurves{fur}
	return s
}

// TestShutterMovesMeshesBesideFur moves every mesh of a scene past fur traced as fibers, which alone casts a shadow in the second case.
func TestShutterMovesMeshesBesideFur(t *testing.T) {
	for _, mask := range []uint32{0, 2} {
		pose := func(f float32) (*Scene, *scene3d.Camera) { return furOnFloor(0.8*f-0.4, mask), cornerCamera() }
		scene, cam := shuttered(t, 2, pose)
		opts := CameraRenderOptions{Width: 40, Height: 32, Samples: 256, Bounces: 1, Hair: &HairOptions{}}
		assertBlurMatchesFrames(t, scene, cam, opts, 32, pose)
	}
}

// TestShutterRefusesMovingFibers checks that fur traced as fibers that moves is an error, whether its node does or its strands.
func TestShutterRefusesMovingFibers(t *testing.T) {
	for name, move := range map[string]func(*strandCurves){
		"node":    func(c *strandCurves) { c.world = math3d.Translate(math3d.Vec3{X: 0.1}) },
		"strands": func(c *strandCurves) { c.strands.Points[1].X += 0.1 },
	} {
		scenes := []*Scene{furOnFloor(0, 0), furOnFloor(0, 0)}
		move(&scenes[1].furs[0])
		if _, err := mergeSteps(scenes, []scene3d.Camera{*cornerCamera(), *cornerCamera()}, CameraPanorama{}); err == nil || !strings.Contains(err.Error(), "fur traced as fibers changes") {
			t.Errorf("%s: error %v, want one about the moving fur", name, err)
		}
	}
}

// TestShutterRefusesDeformingDisplacement checks that a displaced mesh whose vertices move is an error rather than a wrong surface.
func TestShutterRefusesDeformingDisplacement(t *testing.T) {
	scene, cam := shuttered(t, 2, func(f float32) (*Scene, *scene3d.Camera) {
		s := boxOnFloor(shutterSurfaces()["displaced"].mat, math3d.Translate(math3d.Vec3{Y: 0.5}))
		s.Meshes[1].Mesh.Positions = slices.Clone(s.Meshes[1].Mesh.Positions)
		s.Meshes[1].Mesh.Positions[0].Y += 0.1 * f
		return s, cornerCamera()
	})
	if _, err := renderSceneCamera(scene, cam, CameraRenderOptions{Width: 4, Height: 4, Samples: 1}); err == nil || !strings.Contains(err.Error(), "deforms while the shutter is open") {
		t.Errorf("error %v, want one about the deforming displaced mesh", err)
	}
}

// TestShutterBlursInstances moves the instances of one drawable apart, which share their source and are told apart by their order.
func TestShutterBlursInstances(t *testing.T) {
	owner := new(int)
	pose := func(f float32) (*Scene, *scene3d.Camera) {
		s := boxOnFloor(Material{BaseColor: math3d.Vec3{X: 1, Y: 0.2, Z: 0.2}, Roughness: 1}, math3d.Translate(math3d.Vec3{X: -0.6 - 0.3*f, Y: 0.4}))
		s.Meshes[1].source = meshSource{owner: owner}
		second := s.Meshes[1]
		second.World = math3d.Translate(math3d.Vec3{X: 0.4 + 0.3*f, Y: 0.4})
		second.Material.BaseColor = math3d.Vec3{X: 0.2, Y: 0.2, Z: 1}
		s.Meshes = append(s.Meshes, second)
		return s, cornerCamera()
	}
	scene, cam := shuttered(t, 3, pose)
	if len(scene.Meshes) != 3 {
		t.Fatalf("%d meshes, want 3", len(scene.Meshes))
	}
	assertBlurMatchesFrames(t, scene, cam, CameraRenderOptions{Width: 40, Height: 32, Samples: 128, DirectOnly: true}, 64, pose)
}

// TestShutterDrawsNothingFromTheStream checks that what stands still renders bit for bit as without a shutter, whether nothing moves or only something out of sight does.
func TestShutterDrawsNothingFromTheStream(t *testing.T) {
	hidden := closedBoxMesh(0.1, 0.1, 0.1)
	for name, still := range samplerScenes() {
		for _, sampler := range []CameraSampler{CameraSamplerIndependent, CameraSamplerSobol} {
			opts := CameraRenderOptions{Width: 20, Height: 16, Samples: 4, Bounces: 3, Seed: 5, Sampler: sampler}
			want := mustRender(t, still, cornerCamera(), opts)
			scene, cam := shuttered(t, 3, func(float32) (*Scene, *scene3d.Camera) {
				s := *still
				return &s, cornerCamera()
			})
			if scene.motion != nil {
				t.Fatalf("%s: a scene that stands still has motion", name)
			}
			assertImagesBitIdentical(t, mustRender(t, scene, cam, opts), want)
			// Too small and far away for any path of these to reach.
			scene, cam = shuttered(t, 3, func(f float32) (*Scene, *scene3d.Camera) {
				s := *still
				s.Meshes = append(slices.Clone(s.Meshes), StaticMesh{Mesh: hidden, World: math3d.Translate(math3d.Vec3{X: f, Y: -4000})})
				return &s, cornerCamera()
			})
			if scene.motion == nil {
				t.Fatalf("%s: the hidden mesh has no motion", name)
			}
			assertImagesBitIdentical(t, mustRender(t, scene, cam, opts), want)
		}
	}
}

func TestShutterIsDeterministicForAnyWorkers(t *testing.T) {
	scene, cam := shuttered(t, 5, movingCorner)
	dof := render3d.DepthOfFieldConfigFromCamera(cam, 3, 0.5, 6)
	for _, sampler := range []CameraSampler{CameraSamplerIndependent, CameraSamplerSobol} {
		opts := CameraRenderOptions{Width: 40, Height: 30, Samples: 3, Bounces: 2, Seed: 7, Sampler: sampler, DepthOfField: &dof, Workers: 1}
		one := mustRender(t, scene, cam, opts)
		for _, workers := range []int{1, 2, 7} {
			opts.Workers = workers
			assertImagesBitIdentical(t, mustRender(t, scene, cam, opts), one)
		}
		opts.Seed++
		if other := mustRender(t, scene, cam, opts); slices.Equal(other.Pix, one.Pix) {
			t.Error("another seed renders the same image")
		}
	}
}

// TestShutterWithAdaptiveSampling checks that an adaptive render's sample plan replays it, and that its mean agrees with an even one's.
func TestShutterWithAdaptiveSampling(t *testing.T) {
	scene, cam := shuttered(t, 5, movingCorner)
	opts := CameraRenderOptions{Width: 24, Height: 18, Samples: 256, Bounces: 2, Seed: 3, AdaptiveError: 0.05}
	adaptive := mustRender(t, scene, cam, opts)
	replay := opts
	replay.AdaptiveError, replay.SamplePlan = 0, adaptive.SamplePlan
	assertImagesBitIdentical(t, mustRender(t, scene, cam, replay), adaptive)
	if lo, hi := slices.Min(adaptive.SamplePlan.Counts), slices.Max(adaptive.SamplePlan.Counts); lo == hi {
		t.Errorf("every pixel took %d samples", lo)
	}
	opts.AdaptiveError, opts.Seed = 0, 4
	even := mustRender(t, scene, cam, opts)
	if got, want := avgImageRadiance(adaptive), avgImageRadiance(even); !(got.Sub(want).Len() <= 0.04*want.Len()) {
		t.Errorf("adaptive mean %v, want %v", got, want)
	}
}

// TestShutterSwitchesHalfway checks that what exists at only some poses is there for the share of the shutter nearest them.
func TestShutterSwitchesHalfway(t *testing.T) {
	for name, tc := range map[string]struct {
		shown func(k int) bool
		want  float32
	}{
		"appears":    {func(k int) bool { return k >= 2 }, 2.5 / 4},
		"disappears": {func(k int) bool { return k < 1 }, 0.5 / 4},
		"flashes":    {func(k int) bool { return k == 2 }, 1.0 / 4},
	} {
		pose := func(light bool) func(f float32) (*Scene, *scene3d.Camera) {
			return func(f float32) (*Scene, *scene3d.Camera) {
				s := &Scene{}
				shown := tc.shown(int(f*4 + 0.5))
				if light {
					s.Meshes = []StaticMesh{{Mesh: cameraQuad(2), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1}}}
					if shown {
						s.Lights = []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{Z: -1}, Color: math3d.Vec3One(), Intensity: 1}}
					}
				} else if shown {
					s.Meshes = []StaticMesh{{Mesh: cameraQuad(2), Material: Material{Emissive: math3d.Vec3One()}}}
				}
				return s, frontCamera()
			}
		}
		opts := CameraRenderOptions{Width: 4, Height: 4, Samples: 1024, DirectOnly: true}
		scene, cam := shuttered(t, 5, pose(false))
		if got := avgImageRadiance(mustRender(t, scene, cam, opts)).X; !(math.Abs(float64(got-tc.want)) <= 0.005) {
			t.Errorf("mesh %s: lit %v of the shutter, want %v", name, got, tc.want)
		}
		full := mustRender(t, &Scene{
			Meshes: []StaticMesh{{Mesh: cameraQuad(2), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1}}},
			Lights: []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{Z: -1}, Color: math3d.Vec3One(), Intensity: 1}},
		}, frontCamera(), opts)
		scene, cam = shuttered(t, 5, pose(true))
		if got := avgImageRadiance(mustRender(t, scene, cam, opts)).X / avgImageRadiance(full).X; !(math.Abs(float64(got-tc.want)) <= 0.005) {
			t.Errorf("light %s: gives %v of its light, want %v", name, got, tc.want)
		}
	}
}

// TestShutterCostDoesNotGrowWithSteps compares render times with 2 and 65 poses, and with a still frame. A cost in proportion to the poses would be 32 times higher.
func TestShutterCostDoesNotGrowWithSteps(t *testing.T) {
	sphere := smoothUVSphere(0.4, 96, 48)
	pose := func(f float32) (*Scene, *scene3d.Camera) {
		s, cam := movingCorner(f)
		mesh := sphere
		mesh.Positions = slices.Clone(sphere.Positions)
		for i := range mesh.Positions {
			mesh.Positions[i].Y *= 1 + 0.3*f
		}
		s.Meshes[3].Mesh = mesh
		return s, cam
	}
	opts := CameraRenderOptions{Width: 48, Height: 36, Samples: 8, Bounces: 2, Workers: 1}
	scenes := map[int]*Scene{}
	scenes[1], _ = pose(0)
	scenes[2], _ = shuttered(t, 2, pose)
	scenes[65], _ = shuttered(t, 65, pose)
	best := map[int]time.Duration{1: time.Hour, 2: time.Hour, 65: time.Hour}
	// The fastest of several interleaved runs leaves out most of what else the machine does.
	for range 5 {
		for steps, scene := range scenes {
			start := time.Now()
			mustRender(t, scene, cornerCamera(), opts)
			best[steps] = min(best[steps], time.Since(start))
		}
	}
	t.Logf("still %v, 2 poses %v, 65 poses %v", best[1], best[2], best[65])
	if best[65] > 4*best[2] {
		t.Errorf("65 poses take %v, 2 poses %v", best[65], best[2])
	}
	if best[65] > 12*best[1] {
		t.Errorf("a blurred render takes %v, a still one %v", best[65], best[1])
	}
}

// TestMovingMeshTraversalMatchesBruteForce traces random rays at random moments through meshes that turn, shear, mirror, flatten and deform far from the origin, and checks that the trees miss nothing testing every triangle finds.
func TestMovingMeshTraversalMatchesBruteForce(t *testing.T) {
	base := smoothUVSphere(0.5, 14, 9)
	for name, tc := range map[string]struct {
		scale  [2]math3d.Vec3
		offset float32
		bend   float32
	}{
		"turning":    {scale: [2]math3d.Vec3{math3d.Vec3One(), math3d.Vec3One()}},
		"stretching": {scale: [2]math3d.Vec3{{X: 0.2, Y: 1, Z: 1}, {X: 2, Y: 0.5, Z: 1}}},
		"mirrored":   {scale: [2]math3d.Vec3{{X: -1, Y: 1, Z: 1}, {X: -0.5, Y: 1, Z: 2}}},
		"flattening": {scale: [2]math3d.Vec3{{X: 1, Y: 1, Z: 1}, {X: 1, Y: 0, Z: 1}}},
		"flat":       {scale: [2]math3d.Vec3{{X: 1, Y: 0, Z: 1}, {X: 1, Y: 0, Z: 1}}},
		"far away":   {scale: [2]math3d.Vec3{math3d.Vec3One(), math3d.Vec3One()}, offset: 800},
		"deforming":  {scale: [2]math3d.Vec3{math3d.Vec3One(), math3d.Vec3One()}, bend: 0.6},
	} {
		t.Run(name, func(t *testing.T) {
			rng := rand.New(rand.NewPCG(1, 2))
			vec := func(s float32) math3d.Vec3 {
				return math3d.Vec3{X: s * (2*rng.Float32() - 1), Y: s * (2*rng.Float32() - 1), Z: s * (2*rng.Float32() - 1)}
			}
			axis := vec(1).Norm()
			shift := vec(1)
			center := math3d.Vec3{X: tc.offset, Z: -tc.offset}
			scene, _ := shuttered(t, 4, func(f float32) (*Scene, *scene3d.Camera) {
				mesh := base
				if tc.bend != 0 {
					mesh.Positions = slices.Clone(base.Positions)
					for i, p := range mesh.Positions {
						mesh.Positions[i].X += tc.bend * f * p.Y * p.Y
					}
				}
				world := math3d.Translate(center.Add(shift.Scale(f))).Mul(math3d.QuatFromAxisAngle(axis, 4*f).ToMat4()).Mul(math3d.Scale(tc.scale[0].Lerp(tc.scale[1], f)))
				return &Scene{Meshes: []StaticMesh{{Mesh: mesh, World: world, Material: Material{DoubleSided: true}}}}, frontCamera()
			})
			tris := []bvhTriangle{}
			mm := scene.motion.meshes[0]
			sm := &scene.Meshes[0]
			mm.build(0, sm.Mesh, sm.World.Mat3().Det() < 0, func(_ int, _ [3]uint32, tri bvhTriangle) {
				tri.origIdx, tri.doubleSided = len(tris), true
				tris = append(tris, tri)
			})
			still := buildBVH(nil)
			rt := (&rayTracer{bvh: still, tris: tris, motion: newTracerMotion(scene.motion, tris, still)}).forWorker()
			opts := CameraRenderOptions{Width: 1, Height: 1}
			hits := 0
			for range 60 {
				rt.motion.moveTo(rt, rng.Float32(), math3d.Mat4Identity(), &cameraLens{}, &opts)
				at := center.Add(shift.Scale(rt.motion.now / 3))
				for range 40 {
					origin := at.Add(vec(3))
					ray := Ray{Origin: origin, Dir: at.Add(vec(0.6)).Sub(origin).Norm()}
					want := float32(math.Inf(1))
					for i := range tris {
						tri := rt.triangle(i)
						for _, p := range [3]math3d.Vec3{tri.v0, tri.v0.Add(tri.e1), tri.v0.Add(tri.e2)} {
							if d := p.Sub(mm.sweep.ClampPoint(p)).Len(); !(d <= 1e-4) {
								t.Fatalf("vertex %v leaves the swept bounds %v by %v", p, mm.sweep, d)
							}
						}
						if d, _, _, ok := intersectTriangle(tri, ray, 1e-3, want); ok && tri.area > 0 {
							want = d
						}
					}
					hit, ok := rt.bvh.Intersect(ray, 1e-3, float32(math.Inf(1)))
					if ok != !math.IsInf(float64(want), 1) || (ok && hit.T != want) {
						t.Fatalf("at step %v the ray %v meets %v at %v, want %v", rt.motion.now, ray, ok, hit.T, want)
					}
					if rt.bvh.Occluded(ray, 1e-3, float32(math.Inf(1))) != ok {
						t.Fatalf("Occluded disagrees with Intersect about %v", ray)
					}
					if ok {
						hits++
					}
				}
			}
			t.Logf("%d of 2400 rays hit", hits)
			if name != "flat" && hits < 200 {
				t.Errorf("only %d rays hit, so the test proves little", hits)
			}
		})
	}
}

// TestAffineFramesInterpolateRotation checks that a mesh that turns keeps its size between poses instead of shrinking as interpolated matrices do.
func TestAffineFramesInterpolateRotation(t *testing.T) {
	world := func(a float32) math3d.Mat4 {
		return math3d.Translate(math3d.Vec3{X: 3 * a}).Mul(math3d.RotateY(a)).Mul(math3d.Scale(math3d.Vec3{X: 2, Y: -0.5, Z: 1}))
	}
	frames := newAffineFrames([]meshPose{{world: world(0)}, {world: world(2)}})
	for _, f := range []float32{0, 0.25, 0.5, 1} {
		got, want := frames[0].at(&frames[1], f), world(2*f)
		for i := range got {
			if !(math.Abs(float64(got[i]-want[i])) <= 2e-5) {
				t.Fatalf("at %v the transform is %v, want %v", f, got, want)
			}
		}
	}
}

// TestShutterOptions checks validation, that a shutter's zero values are its defaults, and that the GPU options give way to the CPU.
func TestShutterOptions(t *testing.T) {
	pose := func(float64) (*scene3d.Camera, error) { return nil, nil }
	nan := math.NaN()
	for name, s := range map[string]CameraShutter{
		"no pose":         {Close: 1},
		"never opens":     {Pose: pose},
		"closes first":    {Open: 1, Close: 0, Pose: pose},
		"NaN":             {Open: nan, Close: 1, Pose: pose},
		"infinite":        {Close: math.Inf(1), Pose: pose},
		"infinitely long": {Open: -math.MaxFloat64, Close: math.MaxFloat64, Pose: pose},
		"one step":        {Close: 1, Steps: 1, Pose: pose},
		"negative steps":  {Close: 1, Steps: -3, Pose: pose},
		"too many steps":  {Close: 1, Steps: MaxShutterSteps + 1, Pose: pose},
	} {
		if _, err := (CameraRenderOptions{Width: 2, Height: 2, Shutter: &s}).normalized(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	good := CameraRenderOptions{Width: 2, Height: 2, Shutter: &CameraShutter{Open: -0.25, Close: 0.25, Pose: pose}}
	if _, err := good.normalized(); err != nil {
		t.Errorf("a valid shutter: %v", err)
	}
	caustics := good
	caustics.Caustics = &CausticsOptions{Photons: 10}
	if _, err := caustics.normalized(); err == nil {
		t.Error("a shutter with caustics is accepted")
	}

	scene, cam := shuttered(t, 3, movingCorner)
	opts := CameraRenderOptions{Width: 8, Height: 8, Samples: 2, Bounces: 1, Shutter: good.Shutter}
	want := mustRender(t, scene, cam, opts)
	// Neither device works, so using one would fail.
	hw := opts
	hw.Hardware, hw.HardwareShadows, hw.HardwareShading = &gpu.HardwareRenderer{}, true, true
	assertImagesBitIdentical(t, mustRender(t, scene, cam, hw), want)
	rq := opts
	rq.GPUDevice = &gpu.Device{}
	assertImagesBitIdentical(t, mustRender(t, scene, cam, rq), want)
}

// TestShutterKeepsDecalOrder checks that a decal that appears partway blends where that step has it, between the ones around it.
func TestShutterKeepsDecalOrder(t *testing.T) {
	nodes := make([]scene3d.Node, 4)
	mesh := cameraQuad(1)
	shown := [][]int{{1, 3}, {0, 1, 2, 3}, {0, 3}}
	scene, _ := shuttered(t, len(shown), func(f float32) (*Scene, *scene3d.Camera) {
		s := &Scene{}
		for _, i := range shown[int(f*2+0.5)] {
			s.decals = append(s.decals, &cameraDecal{node: &nodes[i], opacity: 1, invSize: math3d.Vec3One(), invRot: math3d.QuatIdentity()})
		}
		s.Meshes = []StaticMesh{{Mesh: mesh, decals: s.decals}}
		return s, frontCamera()
	})
	var got []int
	for _, d := range scene.Meshes[0].decals {
		for i := range nodes {
			if d.node == &nodes[i] {
				got = append(got, i)
			}
		}
	}
	if !slices.Equal(got, []int{0, 1, 2, 3}) {
		t.Errorf("the mesh blends decals in order %v", got)
	}
}

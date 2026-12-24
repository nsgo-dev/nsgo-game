package lightbake

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// TestBakeSkyFollowsGradientRotation checks that the tracer's analytic gradient sky turns with environment.sky.rotation like the runtime sky cubemap, so baked lightmaps and probes agree with the skybox and IBL.
func TestBakeSkyFollowsGradientRotation(t *testing.T) {
	build := func(rotation [3]float32) scenemodel.Environment {
		t.Helper()
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Environment: &sceneformat.EnvironmentDoc{
				Sky:              &sceneformat.SkyDoc{Kind: sceneformat.SkyGradient, Zenith: "#ff2010", Horizon: "#404040", Ground: "#1030ff", Rotation: rotation},
				AmbientIntensity: sceneformat.Float32(0),
			},
			Layers: []sceneformat.LayerDoc{{Name: "world"}},
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		return built.Environment
	}
	redder := func(c math3d.Vec3) bool { return c.X > c.Z }
	dirs := []math3d.Vec3{{Y: 1}, {Y: -1}, {X: 1}, {Z: -1}, math3d.Vec3{X: 0.3, Y: 0.8, Z: -0.5}.Norm(), math3d.Vec3{X: -0.6, Y: -0.4, Z: 0.7}.Norm()}

	plain := build([3]float32{})
	plainSky := buildBakeSky(&plain)
	if plainSky.GradientRotation != nil {
		t.Fatal("an unrotated gradient sky set GradientRotation")
	}
	if !redder(plainSky.eval(math3d.Vec3{Y: 1})) || redder(plainSky.eval(math3d.Vec3{Y: -1})) {
		t.Fatal("unrotated bake sky is not red above and blue below")
	}

	for _, rotation := range [][3]float32{{math.Pi, 0, 0}, {math.Pi / 2, 0, 0}, {0.4, 1.1, -0.3}} {
		env := build(rotation)
		sky := buildBakeSky(&env)
		if sky.GradientRotation == nil {
			t.Fatalf("rotation %v: bake sky has no GradientRotation", rotation)
		}
		m, _ := scenemodel.SkyRotationMatrix(rotation)
		inverse := m.Transpose()
		for _, d := range dirs {
			got := sky.eval(d)
			want := plainSky.eval(inverse.TransformDir(d))
			if !got.ApproxEqual(want, 1e-4) {
				t.Fatalf("rotation %v: bake sky at %v = %v, want the unrotated sky at rotation^-1 * d = %v", rotation, d, got, want)
			}
			c := env.SkyCubemap.Sample(d)
			if !(math.Abs(float64(c[0]-c[2])) <= 0.05) && redder(got) != (c[0] > c[2]) {
				t.Fatalf("rotation %v: bake sky at %v = %v disagrees with the runtime cubemap %v", rotation, d, got, c)
			}
		}
	}
}

func TestBakeSkySamplesProceduralCubemap(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Environment: &sceneformat.EnvironmentDoc{
			Sky: &sceneformat.SkyDoc{
				Kind:         sceneformat.SkyProcedural,
				Top:          "#2040d0",
				Horizon:      "#c0c0c0",
				Ground:       "#302010",
				HorizonCurve: 0.15,
				RadianceSize: 32,
				SunDiskScale: 1,
			},
			AmbientIntensity: sceneformat.Float32(0),
			IBLIntensity:     sceneformat.Float32(1.5),
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{{
				ID:    "sun",
				RotX:  -0.5,
				Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Color: "#fff2d8", Intensity: sceneformat.Float32(3)},
			}},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sky := buildBakeSky(&built.Environment)
	if !sky.Enabled || sky.Cubemap != built.Environment.SkyCubemap {
		t.Fatalf("buildBakeSky for SkyProcedural did not wire SkyCubemap: enabled=%v cubemap=%v", sky.Enabled, sky.Cubemap)
	}
	if sky.Intensity != 1.5 {
		t.Fatalf("buildBakeSky intensity = %v, want 1.5", sky.Intensity)
	}
	zenith := sky.eval(math3d.Vec3{Y: 1})
	nadir := sky.eval(math3d.Vec3{Y: -1})
	if !(zenith.Z > zenith.X) || !(nadir.X > nadir.Z) {
		t.Fatalf("procedural bake sky colors unexpected: zenith=%v nadir=%v", zenith, nadir)
	}
}

func makeBenchPostprocessData(w, h int) ([]math3d.Vec3, []texelSample, []math3d.Vec3, []float32, []bool) {
	n := w * h
	src := make([]math3d.Vec3, n)
	gb := make([]texelSample, n)
	dir := make([]math3d.Vec3, n)
	coh := make([]float32, n)
	valid := make([]bool, n)
	for y := range h {
		for x := range w {
			idx := y*w + x
			inside := x >= 8 && x < w-8 && y >= 8 && y < h-8
			if inside {
				src[idx] = math3d.Vec3{X: float32(x) / float32(w), Y: float32(y) / float32(h), Z: 0.5}
				gb[idx] = texelSample{
					worldPos: math3d.Vec3{X: float32(x) * 0.05, Y: 0, Z: float32(y) * 0.05},
					normal:   math3d.Vec3{Y: 1},
					chartID:  1,
					priority: 2,
				}
				dir[idx] = math3d.Vec3{Y: 1}
				coh[idx] = 0.8
				valid[idx] = true
			}
		}
	}
	return src, gb, dir, coh, valid
}

func BenchmarkDenoiseATrous(b *testing.B) {
	src, gb, _, _, _ := makeBenchPostprocessData(128, 128)
	b.ReportAllocs()
	for b.Loop() {
		_ = denoiseATrous(src, gb, 128, 128, 3)
	}
}

func BenchmarkDenoiseBilateral(b *testing.B) {
	src, gb, _, _, _ := makeBenchPostprocessData(128, 128)
	b.ReportAllocs()
	for b.Loop() {
		_ = denoiseBilateral(src, gb, 128, 128)
	}
}

func BenchmarkDilateAtlas(b *testing.B) {
	src, _, dir, coh, valid := makeBenchPostprocessData(256, 256)
	irr := make([]math3d.Vec3, len(src))
	dBuf := make([]math3d.Vec3, len(dir))
	cBuf := make([]float32, len(coh))
	b.ReportAllocs()
	for b.Loop() {
		copy(irr, src)
		copy(dBuf, dir)
		copy(cBuf, coh)
		dilateAtlas(irr, dBuf, cBuf, valid, 256, 256, 6)
	}
}

// TestSkyLightingScalesOnlyLightingRays checks that Sky.Lighting scales the sky on lighting rays while the visible background keeps Intensity, and that nil keeps the bake's Intensity for both.
func TestSkyLightingScalesOnlyLightingRays(t *testing.T) {
	up := math3d.Vec3{Y: 1}
	ambient := math3d.Vec3{X: 0.1, Y: 0.1, Z: 0.1}
	sky := Sky{Enabled: true, SolidColor: math3d.Vec3{X: 0.5, Y: 0.4, Z: 0.3}, Intensity: 2, Ambient: ambient}
	if got, want := sky.eval(up), ambient.Add(sky.SolidColor.Scale(2)); got != want {
		t.Fatalf("nil Lighting eval = %v, want %v", got, want)
	}
	for _, lighting := range []float32{0, 0.5} {
		s := sky
		s.Lighting = &lighting
		if got, want := s.eval(up), ambient.Add(sky.SolidColor.Scale(lighting)); got != want {
			t.Fatalf("Lighting %v: eval = %v, want %v", lighting, got, want)
		}
		if got, want := s.background(up), sky.SolidColor.Scale(2); got != want {
			t.Fatalf("Lighting %v: background = %v, want %v", lighting, got, want)
		}
	}
}

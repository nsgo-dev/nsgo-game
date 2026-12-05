package lightbake

import (
	"math"
	"testing"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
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
			if math.Abs(float64(c[0]-c[2])) > 0.05 && redder(got) != (c[0] > c[2]) {
				t.Fatalf("rotation %v: bake sky at %v = %v disagrees with the runtime cubemap %v", rotation, d, got, c)
			}
		}
	}
}

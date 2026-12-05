package scenemodel_test

import (
	"fmt"
	"math"
	"testing"

	"github.com/nsgo-dev/game/pkg/gametest"
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

// physicalSkyYAML is the #3228 repro scene; the format verbs are the sky's extra fields and the sun's rotX and rotY.
const physicalSkyYAML = `version: 4
name: Physical Sky
environment:
  sky:
    kind: physical
    sunDiskScale: 1
%s  tonemapping: aces
  exposure: 1
layers:
  - name: world
    objects:
      - id: sun
        name: Sun
        rotX: %g
        rotY: %g
        light:
          kind: directional
          color: '#fff4e0'
          intensity: 3
      - id: ball
        name: Ball
        "y": 0.5
        mesh: sphere
      - id: ground
        name: Ground
        mesh: plane
        scaleX: 20
        scaleZ: 20
      - id: main_camera
        name: Main Camera
        "y": 1
        posZ: 4
        rotX: 0.1
        camera:
          projection: perspective
          fov: 60
`

func parsePhysicalSky(t *testing.T, skyExtra string, rotX, rotY float32) *sceneformat.SceneDoc {
	t.Helper()
	doc, err := sceneformat.Parse(fmt.Appendf(nil, physicalSkyYAML, skyExtra, rotX, rotY))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return doc
}

func buildPhysicalSky(t *testing.T, skyExtra string, rotX, rotY float32) *scenemodel.Built {
	t.Helper()
	built, err := scenemodel.Build(parsePhysicalSky(t, skyExtra, rotX, rotY), scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

// brightestSkyDirection returns the direction of the brightest texel of cm, the sun when its disk is drawn.
func brightestSkyDirection(cm *render3d.HDRCubemap) math3d.Vec3 {
	var best float32
	var dir math3d.Vec3
	inv := 1 / float32(cm.Size)
	for face := range 6 {
		for i, c := range cm.Faces[face] {
			if l := c[0] + c[1] + c[2]; l > best {
				best = l
				px, py := i%cm.Size, i/cm.Size
				dir = render3d.CubeFaceDirection(gpu.CubeFace(face), (float32(px)+0.5)*inv, (float32(py)+0.5)*inv)
			}
		}
	}
	return dir
}

// towardSun returns the direction toward the sun of a directional light rotated by rotX then rotY.
func towardSun(rotX, rotY float32) math3d.Vec3 {
	rx := math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, rotX)
	ry := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, rotY)
	return ry.Mul(rx).RotateVec3(math3d.Vec3Forward()).Scale(-1)
}

func assertSunNear(t *testing.T, cm *render3d.HDRCubemap, want math3d.Vec3) {
	t.Helper()
	got := brightestSkyDirection(cm)
	// One texel of a 32-texel face spans under 3 degrees.
	if angle := math.Acos(math.Min(1, float64(got.Dot(want.Norm())))); angle > 4*math.Pi/180 {
		t.Fatalf("sun drawn toward %v, want %v (%.1f degrees off)", got, want, angle*180/math.Pi)
	}
}

func TestBuildPhysicalSkyBakesSkyAndIBL(t *testing.T) {
	built := buildPhysicalSky(t, "", -0.35, 0.6)
	env := built.Environment
	if env.SkyCubemap == nil {
		t.Fatal("physical sky has no SkyCubemap")
	}
	if env.SkyCubemap.Size != 32 {
		t.Fatalf("SkyCubemap.Size = %d, want the default 32", env.SkyCubemap.Size)
	}
	if env.IBLIntensity != 1 {
		t.Fatalf("IBLIntensity = %v, want the physical sky default 1", env.IBLIntensity)
	}
	up := env.IBLIrradiance.Evaluate(math3d.Vec3{Y: 1})
	if up[0] <= 0 || up[1] <= 0 || up[2] <= up[0] {
		t.Fatalf("sky irradiance from above %v is not a non-zero blue-tinted light", up)
	}
	if env.IBLPrefilter == nil {
		t.Fatal("physical sky has no prefiltered specular cubemap")
	}
	assertSunNear(t, env.SkyCubemap, towardSun(-0.35, 0.6))
}

func TestBuildPhysicalSkyFollowsTheSunLight(t *testing.T) {
	built := buildPhysicalSky(t, "", -0.5, -1.4)
	assertSunNear(t, built.Environment.SkyCubemap, towardSun(-0.5, -1.4))
}

func TestBuildPhysicalSkyRotationRotatesTheSky(t *testing.T) {
	built := buildPhysicalSky(t, "    rotation: [0, 1.5707964, 0]\n", -0.35, 0.6)
	want := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, math.Pi/2).RotateVec3(towardSun(-0.35, 0.6))
	assertSunNear(t, built.Environment.SkyCubemap, want)
}

func TestBuildPhysicalSkyRadianceSizeAndExplicitIBL(t *testing.T) {
	built := buildPhysicalSky(t, "    radianceSize: 64\n  iblIntensity: 0\n", -0.35, 0.6)
	env := built.Environment
	if env.SkyCubemap == nil || env.SkyCubemap.Size != 64 {
		t.Fatalf("SkyCubemap = %v, want a 64-texel face", env.SkyCubemap)
	}
	if env.IBLIntensity != 0 || env.IBLPrefilter != nil || env.IBLIrradiance != (render3d.IrradianceSH{}) {
		t.Fatalf("iblIntensity: 0 still computed image-based lighting (intensity %v)", env.IBLIntensity)
	}
}

func TestBuildPhysicalSkyWithoutSunLightUsesDefaultSun(t *testing.T) {
	doc := parsePhysicalSky(t, "", -0.35, 0.6)
	objs := doc.Layers[0].Objects
	doc.Layers[0].Objects = objs[1:]
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	assertSunNear(t, built.Environment.SkyCubemap, math3d.Vec3{Y: 1, Z: -1})
}

// TestPhysicalSkyGolden renders the #3228 repro scene at noon and at sunset and compares them with testdata/golden/physical_sky_noon.png and physical_sky_sunset.png. UPDATE_GOLDEN=1 rewrites the references.
func TestPhysicalSkyGolden(t *testing.T) {
	for _, tc := range []struct {
		name string
		rotX float32
	}{
		{"physical_sky_noon", -1.1},
		{"physical_sky_sunset", -0.05},
	} {
		t.Run(tc.name, func(t *testing.T) {
			img, err := scenemodel.RenderImage(parsePhysicalSky(t, "", tc.rotX, 0.6), nil, scenemodel.RenderImageOptions{Width: 320, Height: 200})
			if err != nil {
				t.Fatalf("RenderImage: %v", err)
			}
			assertReference(t, gametest.GoldenPath("", tc.name), img)
		})
	}
}

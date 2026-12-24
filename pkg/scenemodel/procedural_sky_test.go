package scenemodel_test

import (
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// proceduralSkyReproYAML is the minimal repro scene from #3229.
const proceduralSkyReproYAML = `version: 4
name: ProceduralSky
environment:
  sky:
    kind: procedural
    top: "#2f5fa8"
    horizonCurve: 0.15
    sunDiskScale: 1
  tonemapping: aces
layers:
  - name: main
    objects:
      - id: cam
        "y": 1
        posZ: 4
        rotX: 0.15
        camera:
          fov: 60
          current: true
      - id: sun
        "y": 3
        rotX: -0.35
        rotY: 0.6
        light:
          kind: directional
          color: "#fff2d8"
          intensity: 3
      - id: ground
        scaleX: 10
        scaleZ: 10
        mesh: plane
`

// proceduralSkyGoldenYAML adapts the repro scene by turning the sun's yaw (rotY: 2.8) so -SunDir faces the camera above the ground plane and the sun disk sits in view.
const proceduralSkyGoldenYAML = `version: 4
name: ProceduralSkyGolden
environment:
  sky:
    kind: procedural
    top: "#2f5fa8"
    horizonCurve: 0.15
    sunDiskScale: 1
  tonemapping: aces
layers:
  - name: main
    objects:
      - id: cam
        "y": 1
        posZ: 4
        rotX: 0.15
        camera:
          fov: 60
          current: true
      - id: sun
        "y": 3
        rotX: -0.35
        rotY: 2.8
        light:
          kind: directional
          color: "#fff2d8"
          intensity: 3
      - id: ground
        scaleX: 10
        scaleZ: 10
        mesh: plane
`

func brightestCubemapTexel(cm *render3d.HDRCubemap) (dir math3d.Vec3, col [3]float32) {
	bestLum := float32(-1)
	invSize := 1.0 / float64(cm.Size)
	for face := range gpu.CubeFace(6) {
		pix := cm.Faces[face]
		for py := range cm.Size {
			v := float32((float64(py) + 0.5) * invSize)
			for px := range cm.Size {
				u := float32((float64(px) + 0.5) * invSize)
				c := pix[py*cm.Size+px]
				lum := c[0] + c[1] + c[2]
				if lum > bestLum {
					bestLum = lum
					col = c
					dir = render3d.CubeFaceDirection(face, u, v)
				}
			}
		}
	}
	return dir, col
}

func TestProceduralSkyReproSceneBuildAndIBL(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(proceduralSkyReproYAML))
	if err != nil {
		t.Fatalf("Parse repro scene: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build repro scene: %v", err)
	}
	if built.Environment.SkyCubemap == nil {
		t.Fatal("Environment.SkyCubemap is nil for procedural sky")
	}
	if got := built.Environment.SkyCubemap.Size; got != 128 {
		t.Errorf("default procedural sky face size = %d, want 128", got)
	}
	if built.Environment.IBLIntensity != 0 || built.Environment.IBLPrefilter != nil {
		t.Errorf("expected no IBL by default for procedural sky: intensity=%v prefilter=%v", built.Environment.IBLIntensity, built.Environment.IBLPrefilter)
	}

	// Brightest texel in SkyCubemap must align with -sunDir (opposite of the directional light's world -Z).
	rig := built.LightRig()
	if len(rig.Directional) != 1 {
		t.Fatalf("expected 1 directional light, got %d", len(rig.Directional))
	}
	wantSunTo := rig.Directional[0].Direction.Norm().Neg()
	gotDir, gotCol := brightestCubemapTexel(built.Environment.SkyCubemap)
	angleDeg := math3d.RadToDeg(float32(math.Acos(math.Max(-1, math.Min(1, float64(gotDir.Dot(wantSunTo)))))))
	if !(angleDeg <= 2.5) {
		t.Errorf("brightest sky texel dir %v differs from -SunDir %v by %.2f deg (want <= 2.5 deg)", gotDir, wantSunTo, angleDeg)
	}
	if !(gotCol[0] > 2.0) {
		t.Errorf("expected HDR sun disk radiance > 2.0, got %v", gotCol)
	}

	// Explicit radianceSize overrides the default face size.
	sized := doc.Clone()
	sized.Environment.Sky.RadianceSize = 64
	builtSized, err := scenemodel.Build(sized, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build sized procedural sky: %v", err)
	}
	if got := builtSized.Environment.SkyCubemap.Size; got != 64 {
		t.Errorf("requested procedural sky face size = %d, want 64", got)
	}

	// With iblIntensity: 1, Build computes spherical-harmonic irradiance and a prefiltered specular cubemap that lights a sphere with zero ambient and no punctual lights.
	iblDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Environment: &sceneformat.EnvironmentDoc{
			Sky: &sceneformat.SkyDoc{
				Kind:         sceneformat.SkyProcedural,
				Top:          "#2f5fa8",
				Horizon:      "#d0d8e0",
				Ground:       "#302820",
				HorizonCurve: 0.15,
				RadianceSize: 32,
			},
			AmbientIntensity: sceneformat.Float32(0),
			IBLIntensity:     sceneformat.Float32(1),
			Tonemapping:      sceneformat.TonemapACES,
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{ID: "sphere", Mesh: sceneformat.MeshSphere},
				{ID: "cam", PosZ: 3, Camera: &sceneformat.Camera3DDoc{Current: true}},
			},
		}},
	}
	builtIBL, err := scenemodel.Build(iblDoc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build procedural sky with IBL: %v", err)
	}
	if builtIBL.Environment.SkyCubemap == nil || builtIBL.Environment.IBLPrefilter == nil || builtIBL.Environment.IBLIntensity != 1 {
		t.Fatalf("procedural sky with iblIntensity: 1 did not build IBL: %+v", builtIBL.Environment)
	}
	if !(builtIBL.Environment.IBLIrradiance.Coeff[0][2] > 0) {
		t.Errorf("expected positive blue SH irradiance DC coefficient, got %v", builtIBL.Environment.IBLIrradiance.Coeff[0])
	}
	cam, _ := builtIBL.ActiveCamera(4.0 / 3.0)
	img := renderSceneWithCamera(t, builtIBL, 64, 48, cam)
	center := img.RGBAAt(32, 24)
	if center.R == 0 && center.G == 0 && center.B == 0 {
		t.Errorf("sphere center is black %v, expected procedural sky IBL illumination", center)
	}
}

func TestProceduralSkySkipsHiddenDirectionalLight(t *testing.T) {
	hide := false
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Environment: &sceneformat.EnvironmentDoc{
			Sky: &sceneformat.SkyDoc{
				Kind:         sceneformat.SkyProcedural,
				Top:          "#2f5fa8",
				RadianceSize: 64,
				SunDiskScale: 1,
			},
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:      "hidden_sun",
					Visible: &hide,
					RotX:    -0.5,
					RotY:    0.2,
					Light:   &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Color: "#ff0000", Intensity: sceneformat.Float32(4)},
				},
				{
					ID:    "visible_sun",
					RotX:  -0.35,
					RotY:  2.8,
					Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Color: "#fff2d8", Intensity: sceneformat.Float32(4)},
				},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	rig := built.LightRig()
	if len(rig.Directional) != 1 {
		t.Fatalf("expected 1 visible directional light, got %d", len(rig.Directional))
	}
	wantSunTo := rig.Directional[0].Direction.Norm().Neg()
	gotDir, gotCol := brightestCubemapTexel(built.Environment.SkyCubemap)
	angleDeg := math3d.RadToDeg(float32(math.Acos(math.Max(-1, math.Min(1, float64(gotDir.Dot(wantSunTo)))))))
	if !(angleDeg <= 3.0) {
		t.Errorf("sun disk dir %v did not follow visible_sun (-SunDir %v, angle %.2f deg)", gotDir, wantSunTo, angleDeg)
	}
	if !(gotCol[1] > 2.0) {
		t.Errorf("expected warm visible_sun color (high G channel), got %v", gotCol)
	}
}

// TestProceduralSkyGoldenRender renders the procedural sky with its horizon curve and sun disk above the ground plane on the software GPU and compares it with testdata/golden/procedural_sky.png. UPDATE_GOLDEN=1 rewrites the reference.
func TestProceduralSkyGoldenRender(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(proceduralSkyGoldenYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	const w, h = 160, 120
	cam, ok := built.ActiveCamera(float32(w) / h)
	if !ok {
		t.Fatal("no active camera")
	}
	img := renderSceneWithCamera(t, built, w, h, cam)
	assertReference(t, gametest.GoldenPath("", "procedural_sky"), img)

	// Project the sun direction (-SunDir at infinity) into screen pixels and check that the disk is much brighter than nearby sky.
	rig := built.LightRig()
	sunTo := rig.Directional[0].Direction.Norm().Neg()
	sunFar := cam.Pos.Add(sunTo.Scale(100))
	clip := cam.ViewProj().MulVec4(sunFar.Vec4(1))
	sx := int((clip.X/clip.W + 1) / 2 * w)
	sy := int((1 - clip.Y/clip.W) / 2 * h)
	if sx < 4 || sx >= w-4 || sy < 4 || sy >= h-4 {
		t.Fatalf("projected sun (%d,%d) is outside the %dx%d frame", sx, sy, w, h)
	}
	// Sample a 3x3 neighborhood around projected sun for peak brightness (accounts for half-pixel centering).
	var peakR, peakG, peakB uint8
	for dy := -1; dy <= 1; dy++ {
		for dx := -1; dx <= 1; dx++ {
			c := img.RGBAAt(sx+dx, sy+dy)
			if int(c.R)+int(c.G)+int(c.B) > int(peakR)+int(peakG)+int(peakB) {
				peakR, peakG, peakB = c.R, c.G, c.B
			}
		}
	}
	skyNeighbor := img.RGBAAt(sx-20, sy)
	if int(peakR) < int(skyNeighbor.R)+80 {
		t.Errorf("sun disk peak (%d,%d,%d) at (%d,%d) is not clearly brighter than nearby sky %v", peakR, peakG, peakB, sx, sy, skyNeighbor)
	}
	topSky := img.RGBAAt(w/4, 8)
	if topSky.B <= topSky.R {
		t.Errorf("top sky pixel %v should be blue-dominant", topSky)
	}
}

// TestProceduralSkyNoSunDiskGoldenRender renders the same procedural sky with sunDiskScale: 0 and compares it with testdata/golden/procedural_sky_no_sun.png. UPDATE_GOLDEN=1 rewrites the reference.
func TestProceduralSkyNoSunDiskGoldenRender(t *testing.T) {
	noSunYAML := strings.Replace(proceduralSkyGoldenYAML, "sunDiskScale: 1", "sunDiskScale: 0", 1)
	doc, err := sceneformat.Parse([]byte(noSunYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	const w, h = 160, 120
	cam, ok := built.ActiveCamera(float32(w) / h)
	if !ok {
		t.Fatal("no active camera")
	}
	img := renderSceneWithCamera(t, built, w, h, cam)
	assertReference(t, gametest.GoldenPath("", "procedural_sky_no_sun"), img)

	// Where the sun disk would have sat, the pixel should now match the surrounding sky.
	rig := built.LightRig()
	sunTo := rig.Directional[0].Direction.Norm().Neg()
	sunFar := cam.Pos.Add(sunTo.Scale(100))
	clip := cam.ViewProj().MulVec4(sunFar.Vec4(1))
	sx := int((clip.X/clip.W + 1) / 2 * w)
	sy := int((1 - clip.Y/clip.W) / 2 * h)
	atSun := img.RGBAAt(sx, sy)
	neighbor := img.RGBAAt(sx-20, sy)
	diff := absInt(int(atSun.R)-int(neighbor.R)) + absInt(int(atSun.G)-int(neighbor.G)) + absInt(int(atSun.B)-int(neighbor.B))
	if diff > 12 {
		t.Errorf("with sunDiskScale: 0, pixel at sun direction %v differs too much from nearby sky %v (diff %d)", atSun, neighbor, diff)
	}
}

func TestProceduralSkyFollowsLightTemperatureAndEdgeCases(t *testing.T) {
	buildWithTemp := func(kelvin float32) [3]float32 {
		t.Helper()
		doc, err := sceneformat.Parse([]byte(proceduralSkyReproYAML))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		doc.Environment.Sky.RadianceSize = 64
		doc.Layers[0].Objects[1].Light.Color = "#ffffff"
		doc.Layers[0].Objects[1].Light.Temperature = &kelvin
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
		if err != nil {
			t.Fatalf("Build(%vK): %v", kelvin, err)
		}
		_, col := brightestCubemapTexel(built.Environment.SkyCubemap)
		return col
	}
	warm := buildWithTemp(2500)
	cool := buildWithTemp(9000)
	if !(warm[0]/warm[2] > cool[0]/cool[2]) {
		t.Fatalf("2500K procedural sun disk %v is not warmer than 9000K %v", warm, cool)
	}

	// Huge sunDiskScale clamps to pi without error and does not paint the sun disk onto the ground hemisphere.
	hugeDoc, err := sceneformat.Parse([]byte(proceduralSkyReproYAML))
	if err != nil {
		t.Fatalf("Parse huge: %v", err)
	}
	hugeDoc.Environment.Sky.RadianceSize = 32
	hugeDoc.Environment.Sky.SunDiskScale = 1000
	builtHuge, err := scenemodel.Build(hugeDoc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build huge sunDiskScale: %v", err)
	}
	noSunDoc := hugeDoc.Clone()
	noSunDoc.Environment.Sky.SunDiskScale = 0
	builtNoSun, err := scenemodel.Build(noSunDoc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build no sun: %v", err)
	}
	nadirHuge := builtHuge.Environment.SkyCubemap.Sample(math3d.Vec3{Y: -1})
	nadirNoSun := builtNoSun.Environment.SkyCubemap.Sample(math3d.Vec3{Y: -1})
	if nadirHuge != nadirNoSun {
		t.Fatalf("huge sunDiskScale bled into ground hemisphere: got %v, want %v", nadirHuge, nadirNoSun)
	}

	// High radianceSize (> 128) with IBL builds cleanly using the 128-pixel IBL bake cap.
	hiDoc := noSunDoc.Clone()
	hiDoc.Environment.Sky.RadianceSize = 256
	hiDoc.Environment.Sky.SunDiskScale = 1
	hiDoc.Environment.IBLIntensity = sceneformat.Float32(1)
	builtHi, err := scenemodel.Build(hiDoc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build radianceSize=256 with IBL: %v", err)
	}
	if builtHi.Environment.SkyCubemap.Size != 256 || builtHi.Environment.IBLPrefilter == nil {
		t.Fatalf("unexpected radianceSize=256 build: size=%d prefilter=%v", builtHi.Environment.SkyCubemap.Size, builtHi.Environment.IBLPrefilter)
	}

	// Full and NoGPUCompute software GPU profiles render the procedural sky identically.
	goldenDoc, err := sceneformat.Parse([]byte(proceduralSkyGoldenYAML))
	if err != nil {
		t.Fatalf("Parse golden: %v", err)
	}
	full := renderPhysicalSkyView(t, goldenDoc)
	noCompute := renderPhysicalSkyView(t, goldenDoc, nsgotest.NoGPUCompute())
	if d, x, y := maxChannelDiff(full, noCompute); d > 2 {
		t.Errorf("procedural sky full and NoGPUCompute profiles differ by %d at (%d, %d)", d, x, y)
	}
}

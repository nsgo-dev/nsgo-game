package scenemodel_test

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func makePointCubeStripWhiteFace(faceSize int, whiteFace gpu.CubeFace) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, faceSize*6, faceSize))
	for y := range faceSize {
		for x := range faceSize * 6 {
			img.SetRGBA(x, y, color.RGBA{R: 0, G: 0, B: 0, A: 255})
		}
	}
	ox := int(whiteFace) * faceSize
	for y := range faceSize {
		for x := range faceSize {
			img.SetRGBA(ox+x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	return img
}

const pointProjectorRoomYAML = `version: 4
name: PointCookieRoom
layers:
  - name: world
    objects:
      - id: wall_pos_x
        x: 2.5
        "y": 0
        posZ: 0
        rotZ: 1.5707964
        scaleX: 5
        scaleZ: 5
        mesh: plane
      - id: wall_neg_x
        x: -2.5
        "y": 0
        posZ: 0
        rotZ: -1.5707964
        scaleX: 5
        scaleZ: 5
        mesh: plane
      - id: wall_neg_z
        x: 0
        "y": 0
        posZ: -2.5
        rotX: 1.5707964
        scaleX: 5
        scaleZ: 5
        mesh: plane
      - id: wall_pos_z
        x: 0
        "y": 0
        posZ: 2.5
        rotX: -1.5707964
        scaleX: 5
        scaleZ: 5
        mesh: plane
      - id: lamp
        x: 0
        "y": 0
        posZ: 0
        light:
          kind: point
          color: '#ffffff'
          intensity: 14
          range: 12
          projector: lights/lamp_cube.png
`

func TestPointProjectorSceneRoomAndRotation(t *testing.T) {
	fsys := fstest.MapFS{
		"lights/lamp_cube.png": {Data: encodePNG(t, makePointCubeStripWhiteFace(32, gpu.CubeFacePosX))},
	}

	for _, mode := range []struct {
		name    string
		shadows bool
		opts    []nsgotest.Option
	}{
		{"clustered-full", false, nil},
		{"clustered-fallback", false, []nsgotest.Option{nsgotest.NoGPUCompute()}},
		{"rig-shadowed-full", true, nil},
	} {
		t.Run(mode.name, func(t *testing.T) {
			yamlSrc := pointProjectorRoomYAML
			if mode.shadows {
				yamlSrc += "          shadows: true\n"
			}
			doc, err := sceneformat.Parse([]byte(yamlSrc))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			if len(built.Lights) != 1 || built.Lights[0].Projector == nil {
				t.Fatalf("expected built.Lights[0].Projector to be populated")
			}

			const w, h = 48, 48
			sampleWall := func(target math3d.Vec3) color.RGBA {
				cam := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(50), 1, 0.1, 20)
				cam.LookAt(target, math3d.Vec3Up())
				img, _ := renderProjectorSceneProfile(t, built, w, h, cam, mode.opts...)
				return img.RGBAAt(w/2, h/2)
			}

			// Identity rotation: +X wall lit, -X / -Z / +Z walls dark.
			posX := sampleWall(math3d.Vec3{X: 2.5})
			negX := sampleWall(math3d.Vec3{X: -2.5})
			negZ := sampleWall(math3d.Vec3{Z: -2.5})
			posZ := sampleWall(math3d.Vec3{Z: 2.5})
			if posX.R < 150 || negX.R > 20 || negZ.R > 20 || posZ.R > 20 {
				t.Errorf("%s identity: +X=%v -X=%v -Z=%v +Z=%v (want only +X lit)", mode.name, posX, negX, negZ, posZ)
			}

			// Rotate point light +90 deg around Y -> local +X now points along world -Z.
			built.Lights[0].Node.Local.Rot = math3d.QuatFromAxisAngle(math3d.Vec3Up(), math3d.DegToRad(90))
			posX = sampleWall(math3d.Vec3{X: 2.5})
			negZ = sampleWall(math3d.Vec3{Z: -2.5})
			posZ = sampleWall(math3d.Vec3{Z: 2.5})
			if negZ.R < 150 || posX.R > 20 || posZ.R > 20 {
				t.Errorf("%s rotY+90: +X=%v -Z=%v +Z=%v (want only -Z lit)", mode.name, posX, negZ, posZ)
			}
		})
	}
}

const sceneDownlightIES = `IESNA:LM-63-2002
TILT=NONE
1 1000 1.0 3 1 1 2 0 0 0
1.0 1.0 12.0
0 45 90
0
1000 500 0
`

const pointIESSceneYAML = `version: 4
name: PointIES
layers:
  - name: world
    objects:
      - id: floor
        "y": -2
        scaleX: 6
        scaleZ: 6
        mesh: plane
      - id: ceiling
        "y": 2
        rotX: 3.1415927
        scaleX: 6
        scaleZ: 6
        mesh: plane
      - id: lamp_a
        light:
          kind: point
          color: '#ffffff'
          intensity: 12
          range: 12
          projector: lights/downlight.ies
      - id: lamp_b
        x: 0.2
        light:
          kind: point
          color: '#ffffff'
          intensity: 12
          range: 12
          projector: lights/downlight.ies
`

func TestPointProjectorIESSceneBuildAndRender(t *testing.T) {
	fsys := fstest.MapFS{
		"lights/downlight.ies": {Data: []byte(sceneDownlightIES)},
	}
	doc, err := sceneformat.Parse([]byte(pointIESSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Lights) != 2 || built.Lights[0].Projector == nil || built.Lights[0].Projector != built.Lights[1].Projector {
		t.Fatalf("expected two lights referencing the same .ies to share one decoded projector texture")
	}

	const w, h = 48, 48
	camDown := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(50), 1, 0.1, 20)
	camDown.LookAt(math3d.Vec3{Y: -2}, math3d.Vec3{Z: -1})
	imgFloor, _ := renderProjectorSceneProfile(t, built, w, h, camDown)
	floorPx := imgFloor.RGBAAt(w/2, h/2)

	camUp := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(50), 1, 0.1, 20)
	camUp.LookAt(math3d.Vec3{Y: 2}, math3d.Vec3{Z: 1})
	imgCeil, _ := renderProjectorSceneProfile(t, built, w, h, camUp)
	ceilPx := imgCeil.RGBAAt(w/2, h/2)

	if floorPx.R < 180 || ceilPx.R > 20 {
		t.Errorf("IES scene render: floor=%v ceiling=%v (want floor bright, ceiling dark)", floorPx, ceilPx)
	}
}

func TestPointProjectorBuildRejectsInvalidAssets(t *testing.T) {
	fsys := fstest.MapFS{
		"textures/square.png":  {Data: encodePNG(t, makeWindowCookie(color.NRGBA{R: 255, G: 255, B: 255, A: 255}))},
		"lights/downlight.ies": {Data: []byte(sceneDownlightIES)},
	}

	cases := []struct {
		name string
		yaml string
	}{
		{
			name: "point-non-cubemap-square",
			yaml: "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: lamp\n        light:\n          kind: point\n          projector: textures/square.png\n",
		},
		{
			name: "spot-ies",
			yaml: "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: lamp\n        light:\n          kind: spot\n          projector: lights/downlight.ies\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := sceneformat.Parse([]byte(tc.yaml))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			_, err = scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("Build error = %v, want FieldError", err)
			}
			if got := strings.Join(fe.Path, "."); got != "layers.0.objects.0.light.projector" {
				t.Errorf("FieldError path = %q, want layers.0.objects.0.light.projector", got)
			}
		})
	}
}

func TestPointLightWithoutProjectorSceneDeterministic(t *testing.T) {
	const plainYAML = `version: 4
name: PlainPoint
layers:
  - name: world
    objects:
      - id: floor
        scaleX: 8
        scaleZ: 8
        mesh: plane
      - id: lamp
        "y": 3
        light:
          kind: point
          color: '#ffe0c0'
          intensity: 12
          range: 12
      - id: cam
        "y": 5
        posZ: 5
        rotX: -0.8
        camera:
          projection: perspective
          fov: 50
          current: true
`
	doc, err := sceneformat.Parse([]byte(plainYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cam, _ := built.ActiveCamera(4.0 / 3.0)
	imgA, _ := renderProjectorSceneProfile(t, built, 64, 48, cam)
	imgB, _ := renderProjectorSceneProfile(t, built, 64, 48, cam)
	if !bytes.Equal(imgA.Pix, imgB.Pix) {
		t.Fatal("plain point light scene render is not bit-for-bit deterministic")
	}
}

func TestPointProjectorToonAndTransmissionMaterials(t *testing.T) {
	const toonMatYAML = `version: 1
type: material
shading: toon
baseColor: '#ffffff'
roughness: 0.8
`
	const transMatYAML = `version: 1
type: material
baseColor: '#ffffff'
roughness: 0.6
transmission: 0.5
ior: 1.5
`
	fsys := fstest.MapFS{
		"lights/lamp_cube.png":  {Data: encodePNG(t, makePointCubeStripWhiteFace(32, gpu.CubeFacePosX))},
		"mats/toon.mat.yaml":    {Data: []byte(toonMatYAML)},
		"mats/trans.mat.yaml":   {Data: []byte(transMatYAML)},
	}

	makeSceneYAML := func(matPath string, shadows bool) string {
		shadowLine := ""
		if shadows {
			shadowLine = "          shadows: true\n"
		}
		return `version: 4
name: PointCookieSpecialMat
layers:
  - name: world
    objects:
      - id: wall_pos_x
        x: 2.5
        rotZ: 1.5707964
        scaleX: 5
        scaleZ: 5
        mesh: plane
        material: ` + matPath + `
      - id: wall_neg_x
        x: -2.5
        rotZ: -1.5707964
        scaleX: 5
        scaleZ: 5
        mesh: plane
        material: ` + matPath + `
      - id: lamp
        light:
          kind: point
          color: '#ffffff'
          intensity: 14
          range: 12
          projector: lights/lamp_cube.png
` + shadowLine
	}

	for _, tc := range []struct {
		name    string
		matPath string
		shadows bool
	}{
		{"toon-clustered", "mats/toon.mat.yaml", false},
		{"toon-rig-shadowed", "mats/toon.mat.yaml", true},
		{"transmission-clustered", "mats/trans.mat.yaml", false},
		{"transmission-rig-shadowed", "mats/trans.mat.yaml", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := sceneformat.Parse([]byte(makeSceneYAML(tc.matPath, tc.shadows)))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			const w, h = 48, 48
			sampleWall := func(target math3d.Vec3) color.RGBA {
				cam := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(50), 1, 0.1, 20)
				cam.LookAt(target, math3d.Vec3Up())
				img, _ := renderProjectorSceneProfile(t, built, w, h, cam)
				return img.RGBAAt(w/2, h/2)
			}
			posX := sampleWall(math3d.Vec3{X: 2.5})
			negX := sampleWall(math3d.Vec3{X: -2.5})
			if posX.R < 80 || int(posX.R)-int(negX.R) < 60 {
				t.Errorf("%s: +X=%v -X=%v (want +X lit and significantly brighter than -X)", tc.name, posX, negX)
			}
		})
	}
}

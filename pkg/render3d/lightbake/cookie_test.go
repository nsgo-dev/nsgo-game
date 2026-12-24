package lightbake_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

func makeHalfBlackWhitePNG(t *testing.T, w, h int) (*image.NRGBA, []byte) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.NRGBA{A: 255}
			if x >= w/2 {
				c = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return img, buf.Bytes()
}

func makeRedBluePNG(t *testing.T, w, h int) (*image.NRGBA, []byte) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			if x < w/2 {
				img.SetNRGBA(x, y, color.NRGBA{R: 235, G: 35, B: 25, A: 255})
			} else {
				img.SetNRGBA(x, y, color.NRGBA{R: 25, G: 80, B: 240, A: 255})
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return img, buf.Bytes()
}

func TestSpotCookieBakeLightmapAndProbes(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(4, 4, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	bwImg, _ := makeHalfBlackWhitePNG(t, 32, 32)
	rgbImg, _ := makeRedBluePNG(t, 32, 32)

	bwGPU, err := render3d.UploadTexture(nil, dev, bwImg, render3d.TextureUpload{SRGB: true, Projector: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = bwGPU.Close() })
	rgbGPU, err := render3d.UploadTexture(nil, dev, rgbImg, render3d.TextureUpload{SRGB: true, Projector: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rgbGPU.Close() })

	// Floor quad across X in [-2, 2], Z in [-2, 2] with exact linear UV2 mapping.
	floor := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -2, Z: 2},
			{X: 2, Z: 2},
			{X: 2, Z: -2},
			{X: -2, Z: -2},
		},
		Normals: []math3d.Vec3{{Y: 1}, {Y: 1}, {Y: 1}, {Y: 1}},
		UVs:     []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
		UV2s:    []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}

	sampleFloor := func(t *testing.T, res *lightbake.LowLevelBakeResult, x, z float32) math3d.Vec3 {
		t.Helper()
		obj := res.Objects[0]
		atlas := res.Atlases[obj.AtlasIndex]
		u := (x+2)/4*obj.Scale[0] + obj.Offset[0]
		v := (2-z)/4*obj.Scale[1] + obj.Offset[1]
		px, py := int(u*float32(atlas.Width)), int(v*float32(atlas.Height))
		idx := py*atlas.Width + px
		if !atlas.Valid[idx] {
			t.Fatalf("floor (%v, %v) mapped to invalid texel (%d, %d)", x, z, px, py)
		}
		return atlas.Irradiance[idx]
	}

	t.Run("lightmap direct matches EvaluateSpotCookie", func(t *testing.T) {
		// Spot straight down with Up = (0, 0, -1): right = dir x up = +X.
		// Left (-X) is black, right (+X) is white.
		spot := lightbake.StaticLight{
			Kind:           lightbake.LightSpot,
			Position:       math3d.Vec3{Y: 3},
			Direction:      math3d.Vec3{Y: -1},
			Up:             math3d.Vec3{Z: -1},
			Color:          math3d.Vec3One(),
			Intensity:      24,
			InnerConeAngle: math3d.DegToRad(25),
			OuterConeAngle: math3d.DegToRad(45),
			Projector:      bwImg,
		}
		scene := &lightbake.Scene{
			Meshes: []lightbake.StaticMesh{{
				Object:   "floor",
				Mesh:     floor,
				HasUV2:   true,
				World:    math3d.Mat4Identity(),
				Material: lightbake.Material{BaseColor: math3d.Vec3One(), Roughness: 1},
			}},
			Lights: []lightbake.StaticLight{spot},
		}
		opts := lightbake.DefaultOptions()
		opts.Resolution = 64
		opts.TexelsPerUnit = 12
		opts.Samples = 8
		opts.DirectOnly = true
		opts.Denoise = lightbake.DenoiseNone
		opts.Dilation = 0
		opts.Seed = 5

		res, err := lightbake.Bake(scene, opts)
		if err != nil {
			t.Fatal(err)
		}
		dark := sampleFloor(t, res, -1.0, 0)
		lit := sampleFloor(t, res, 1.0, 0)
		if dark != (math3d.Vec3{}) {
			t.Errorf("dark half lightmap texel = %v, want (0,0,0)", dark)
		}
		rSpot := render3d.SpotLight{
			Position:       spot.Position,
			Direction:      spot.Direction,
			Up:             spot.Up,
			Color:          spot.Color,
			Intensity:      spot.Intensity,
			InnerConeAngle: spot.InnerConeAngle,
			OuterConeAngle: spot.OuterConeAngle,
			Projector:      bwGPU,
		}
		p := math3d.Vec3{X: 1, Y: 0, Z: 0}
		cookieRef := render3d.EvaluateSpotCookie(rSpot, p)
		toLight := spot.Position.Sub(p)
		dist := toLight.Len()
		toLight = toLight.Scale(1 / dist)
		scale, offset := rSpot.ConeScaleOffset()
		atten := render3d.PointLightAttenuation(dist*dist, 0) * render3d.SpotConeAttenuation(spot.Direction, toLight, scale, offset)
		wantIrr := spot.Color.Scale(spot.Intensity * atten * toLight.Y / math.Pi)
		wantIrr = math3d.Vec3{X: wantIrr.X * cookieRef.X, Y: wantIrr.Y * cookieRef.Y, Z: wantIrr.Z * cookieRef.Z}
		if diff := lit.Sub(wantIrr).Len(); !(diff <= 0.08*wantIrr.Len()) {
			t.Errorf("lit half lightmap texel = %v, want ~%v (diff %.4f)", lit, wantIrr, diff)
		}
	})

	t.Run("lightmap colored cookie and indirect bounce", func(t *testing.T) {
		// Floor + ceiling (facing -Y) in a simple box pair: colored spot shines down on floor,
		// ceiling receives only bounce GI (red on left, blue on right).
		ceiling := render3d.Mesh{
			Positions: []math3d.Vec3{
				{X: -2, Y: 3.5, Z: -2},
				{X: 2, Y: 3.5, Z: -2},
				{X: 2, Y: 3.5, Z: 2},
				{X: -2, Y: 3.5, Z: 2},
			},
			Normals: []math3d.Vec3{{Y: -1}, {Y: -1}, {Y: -1}, {Y: -1}},
			UVs:     []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1}},
			UV2s:    []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1}},
			Indices: []uint32{0, 1, 2, 0, 2, 3},
		}
		spot := lightbake.StaticLight{
			Kind:           lightbake.LightSpot,
			Position:       math3d.Vec3{Y: 3},
			Direction:      math3d.Vec3{Y: -1},
			Up:             math3d.Vec3{Z: -1},
			Color:          math3d.Vec3One(),
			Intensity:      30,
			InnerConeAngle: math3d.DegToRad(25),
			OuterConeAngle: math3d.DegToRad(45),
			Projector:      rgbImg,
		}
		scene := &lightbake.Scene{
			Meshes: []lightbake.StaticMesh{
				{Object: "floor", Mesh: floor, HasUV2: true, World: math3d.Mat4Identity(), Material: lightbake.Material{BaseColor: math3d.Vec3One(), Roughness: 1}},
				{Object: "ceiling", Mesh: ceiling, HasUV2: true, World: math3d.Mat4Identity(), Material: lightbake.Material{BaseColor: math3d.Vec3One(), Roughness: 1}},
			},
			Lights: []lightbake.StaticLight{spot},
		}
		opts := lightbake.DefaultOptions()
		opts.Resolution = 64
		opts.TexelsPerUnit = 8
		opts.Samples = 32
		opts.Bounces = 1
		opts.Denoise = lightbake.DenoiseNone
		opts.Dilation = 0
		opts.Seed = 13

		res, err := lightbake.Bake(scene, opts)
		if err != nil {
			t.Fatal(err)
		}
		leftFloor := sampleFloor(t, res, -1.0, 0)
		rightFloor := sampleFloor(t, res, 1.0, 0)
		if !(leftFloor.X > leftFloor.Z*5 && rightFloor.Z > rightFloor.X*5) {
			t.Fatalf("floor RGB cookie: left=%v right=%v, want red left / blue right", leftFloor, rightFloor)
		}

		// Ceiling receives bounced light from the floor: left ceiling warmer (redder) than right ceiling (bluer).
		ceilObj := res.Objects[1]
		ceilAtlas := res.Atlases[ceilObj.AtlasIndex]
		sampleCeil := func(x, z float32) math3d.Vec3 {
			u := (x+2)/4*ceilObj.Scale[0] + ceilObj.Offset[0]
			v := (z+2)/4*ceilObj.Scale[1] + ceilObj.Offset[1]
			px, py := int(u*float32(ceilAtlas.Width)), int(v*float32(ceilAtlas.Height))
			return ceilAtlas.Irradiance[py*ceilAtlas.Width+px]
		}
		leftCeil := sampleCeil(-1.2, 0)
		rightCeil := sampleCeil(1.2, 0)
		if !(leftCeil.X > leftCeil.Z && rightCeil.Z > rightCeil.X) {
			t.Errorf("ceiling bounce GI: left=%v right=%v, want red-tinted left and blue-tinted right", leftCeil, rightCeil)
		}
	})

	t.Run("BakeLightProbeGrid matches EvaluateSpotCookie and respects roll", func(t *testing.T) {
		// Two probes at (-1, 0.5, 0) and (+1, 0.5, 0) under spot at (0, 3, 0) facing -Y.
		bounds := math3d.AABB{
			Min: math3d.Vec3{X: -1, Y: 0.5, Z: 0},
			Max: math3d.Vec3{X: 1, Y: 0.5, Z: 0},
		}
		opts := lightbake.DefaultOptions()
		opts.ProbeSamples = 16
		opts.Bounces = 1
		opts.Seed = 21

		spot := lightbake.StaticLight{
			Kind:           lightbake.LightSpot,
			Position:       math3d.Vec3{Y: 3},
			Direction:      math3d.Vec3{Y: -1},
			Up:             math3d.Vec3{Z: -1}, // right = +X -> left (-1) dark, right (+1) white
			Color:          math3d.Vec3One(),
			Intensity:      20,
			InnerConeAngle: math3d.DegToRad(25),
			OuterConeAngle: math3d.DegToRad(45),
			Projector:      bwImg,
		}
		grid, err := lightbake.BakeLightProbeGrid(nil, &lightbake.Scene{Lights: []lightbake.StaticLight{spot}}, bounds, [3]int{2, 1, 1}, opts)
		if err != nil {
			t.Fatal(err)
		}
		leftIrr := grid.Probes[0].Evaluate(math3d.Vec3Up())
		rightIrr := grid.Probes[1].Evaluate(math3d.Vec3Up())
		if leftIrr != ([3]float32{}) {
			t.Errorf("dark-half probe irradiance = %v, want (0,0,0)", leftIrr)
		}
		if !(rightIrr[0] > 0.5 && rightIrr[1] > 0.5 && rightIrr[2] > 0.5) {
			t.Errorf("lit-half probe irradiance = %v, want > 0.5", rightIrr)
		}

		// Roll 180 deg (Up = +Z -> right = -X): now left (-1) is lit and right (+1) is dark!
		spotRolled := spot
		spotRolled.Up = math3d.Vec3{Z: 1}
		gridRolled, err := lightbake.BakeLightProbeGrid(nil, &lightbake.Scene{Lights: []lightbake.StaticLight{spotRolled}}, bounds, [3]int{2, 1, 1}, opts)
		if err != nil {
			t.Fatal(err)
		}
		if got := gridRolled.Probes[1].Evaluate(math3d.Vec3Up()); got != ([3]float32{}) {
			t.Errorf("rolled dark-half probe irradiance = %v, want 0", got)
		}
		if got := gridRolled.Probes[0].Evaluate(math3d.Vec3Up()); !(math.Abs(float64(got[0]-rightIrr[0])) <= 1e-4) {
			t.Errorf("rolled lit-half probe = %v, want symmetric match to %v", got, rightIrr)
		}

		// Colored stained-glass cookie matches EvaluateSpotCookie channel ratios on probes.
		spotRGB := spot
		spotRGB.Projector = rgbImg
		gridRGB, err := lightbake.BakeLightProbeGrid(nil, &lightbake.Scene{Lights: []lightbake.StaticLight{spotRGB}}, bounds, [3]int{2, 1, 1}, opts)
		if err != nil {
			t.Fatal(err)
		}
		rSpot := render3d.SpotLight{
			Position:       spotRGB.Position,
			Direction:      spotRGB.Direction,
			Up:             spotRGB.Up,
			OuterConeAngle: spotRGB.OuterConeAngle,
			Projector:      rgbGPU,
		}
		leftP := gridRGB.Probes[0].Evaluate(math3d.Vec3Up())
		rightP := gridRGB.Probes[1].Evaluate(math3d.Vec3Up())
		wantL := render3d.EvaluateSpotCookie(rSpot, math3d.Vec3{X: -1, Y: 0.5, Z: 0})
		wantR := render3d.EvaluateSpotCookie(rSpot, math3d.Vec3{X: 1, Y: 0.5, Z: 0})
		if !(math.Abs(float64(leftP[1]/leftP[0]-wantL.Y/wantL.X)) <= 0.01) {
			t.Errorf("left probe G/R ratio = %.4f, want %.4f", leftP[1]/leftP[0], wantL.Y/wantL.X)
		}
		if !(math.Abs(float64(rightP[1]/rightP[2]-wantR.Y/wantR.Z)) <= 0.01) {
			t.Errorf("right probe G/B ratio = %.4f, want %.4f", rightP[1]/rightP[2], wantR.Y/wantR.Z)
		}
	})
}

func TestSpotCookieSceneModelEndToEnd(t *testing.T) {
	_, bwPNG := makeHalfBlackWhitePNG(t, 32, 32)
	rgbImg, rgbPNG := makeRedBluePNG(t, 32, 32)

	// Encode an RGBA8 KTX2 projector to verify KTX2 projector decoding too.
	ktxBytes, err := ktx2.Encode(rgbImg, ktx2.Options{Format: ktx2.FormatRGBA8, SRGB: true})
	if err != nil {
		t.Fatalf("ktx2.Encode: %v", err)
	}

	makeYAML := func(projectorLine string, rotX, rotY float64) string {
		return `version: 4
layers:
  - name: world
    objects:
      - id: floor
        mesh: box
        y: -0.1
        scaleX: 6
        scaleY: 0.2
        scaleZ: 6
        lightmap:
          static: true
          texelScale: 1
      - id: spot
        y: 3
        rotX: ` + strconv.FormatFloat(rotX, 'f', 7, 64) + `
        rotY: ` + strconv.FormatFloat(rotY, 'f', 7, 64) + `
        light:
          kind: spot
          color: "#ffffff"
          intensity: 24
          innerCone: 25
          outerCone: 45
          bake: static
` + projectorLine + `
      - id: cam
        y: 4
        rotX: -1.5707963
        camera:
          projection: orthographic
          orthoHeight: 4
          current: true
`
	}

	mfs := fstest.MapFS{
		"textures/half.png": {Data: bwPNG},
		"textures/rgb.png":  {Data: rgbPNG},
		"textures/rgb.ktx2": {Data: ktxBytes},
	}
	assets := scenemodel.NewAssets(mfs)

	t.Run("RenderCamera and BakeScene propagate Projector and rolled Up", func(t *testing.T) {
		// Spot rotated straight down (rotX = -pi/2): local -Z -> (0, -1, 0), local +Y -> (0, 0, -1), right = +X.
		// Left (-X) is dark, right (+X) is white.
		docProj, err := sceneformat.Parse([]byte(makeYAML("          projector: textures/half.png", -math.Pi/2, 0)))
		if err != nil {
			t.Fatal(err)
		}
		builtProj, err := scenemodel.Build(docProj, scene3d.NewNode(""), assets)
		if err != nil {
			t.Fatal(err)
		}
		cam, ok := builtProj.ActiveCamera(1)
		if !ok {
			t.Fatal("missing active camera")
		}
		camOpts := lightbake.CameraRenderOptions{Width: 32, Height: 32, Samples: 4, DirectOnly: true, Seed: 1, Workers: 2}
		imgProj, err := lightbake.RenderCamera(builtProj, cam, camOpts)
		if err != nil {
			t.Fatal(err)
		}
		if imgProj.At(8, 16) != (math3d.Vec3{}) {
			t.Errorf("RenderCamera dark half = %v, want (0,0,0)", imgProj.At(8, 16))
		}
		if !(imgProj.At(24, 16).X >= 0.3) {
			t.Errorf("RenderCamera lit half = %v, want bright", imgProj.At(24, 16))
		}

		// Roll the downward spot light 180 deg around its world -Y emission axis (rotY = pi -> right flips to -X).
		docRolled, err := sceneformat.Parse([]byte(makeYAML("          projector: textures/half.png", -math.Pi/2, math.Pi)))
		if err != nil {
			t.Fatal(err)
		}
		builtRolled, err := scenemodel.Build(docRolled, scene3d.NewNode(""), assets)
		if err != nil {
			t.Fatal(err)
		}
		imgRolled, err := lightbake.RenderCamera(builtRolled, cam, camOpts)
		if err != nil {
			t.Fatal(err)
		}
		if imgRolled.At(24, 16) != (math3d.Vec3{}) {
			t.Errorf("RenderCamera rolled dark half = %v, want (0,0,0)", imgRolled.At(24, 16))
		}
		if !(imgRolled.At(8, 16).X >= 0.3) {
			t.Errorf("RenderCamera rolled lit half = %v, want bright", imgRolled.At(8, 16))
		}

		// Also roll 90 deg around world -Y (rotY = pi/2): right rotates from +X to -Z (top of top-down camera image, y < 16).
		docRoll90, err := sceneformat.Parse([]byte(makeYAML("          projector: textures/half.png", -math.Pi/2, math.Pi/2)))
		if err != nil {
			t.Fatal(err)
		}
		builtRoll90, err := scenemodel.Build(docRoll90, scene3d.NewNode(""), assets)
		if err != nil {
			t.Fatal(err)
		}
		imgRoll90, err := lightbake.RenderCamera(builtRoll90, cam, camOpts)
		if err != nil {
			t.Fatal(err)
		}
		if imgRoll90.At(16, 24) != (math3d.Vec3{}) {
			t.Errorf("RenderCamera 90-deg rolled dark half = %v, want (0,0,0)", imgRoll90.At(16, 24))
		}
		if !(imgRoll90.At(16, 8).X >= 0.3) {
			t.Errorf("RenderCamera 90-deg rolled lit half = %v, want bright", imgRoll90.At(16, 8))
		}

		// Compare BakeScene with projector vs without projector (Issue #4449 minimal repro!).
		docPlain, err := sceneformat.Parse([]byte(makeYAML("", -math.Pi/2, 0)))
		if err != nil {
			t.Fatal(err)
		}
		bakeOpts := lightbake.DefaultOptions()
		bakeOpts.Resolution = 64
		bakeOpts.TexelsPerUnit = 6
		bakeOpts.Samples = 8
		bakeOpts.DirectOnly = true
		bakeOpts.Denoise = lightbake.DenoiseNone
		bakeOpts.ProbeCounts = [3]int{2, 1, 1}
		bakeOpts.ProbeSamples = 16
		bakeOpts.Seed = 3

		resProj, err := lightbake.BakeScene(docProj, assets, "scenes/cookie.scene.yaml", bakeOpts)
		if err != nil {
			t.Fatalf("BakeScene with projector: %v", err)
		}
		resPlain, err := lightbake.BakeScene(docPlain, assets, "scenes/cookie.scene.yaml", bakeOpts)
		if err != nil {
			t.Fatalf("BakeScene without projector: %v", err)
		}
		atlasPath := resProj.Sidecar.Atlases[0].Path
		if bytes.Equal(resProj.Files[atlasPath], resPlain.Files[atlasPath]) {
			t.Fatal("BakeScene atlas with projector is byte-identical to unprojected scene")
		}
		if resProj.ProbeGrid == nil || len(resProj.ProbeGrid.Probes) != 2 {
			t.Fatalf("unexpected probe grid: %v", resProj.ProbeGrid)
		}
		// Probe 0 sits on the dark -X half, probe 1 on the lit +X half.
		p0 := resProj.ProbeGrid.Probes[0].Evaluate(math3d.Vec3Up())
		p1 := resProj.ProbeGrid.Probes[1].Evaluate(math3d.Vec3Up())
		if p0 != ([3]float32{}) {
			t.Errorf("BakeScene dark-half probe = %v, want (0,0,0)", p0)
		}
		if !(p1[0] > 0.1) {
			t.Errorf("BakeScene lit-half probe = %v, want > 0.1", p1)
		}
	})

	t.Run("KTX2 projector texture works in RenderCamera and BakeScene", func(t *testing.T) {
		docKTX, err := sceneformat.Parse([]byte(makeYAML("          projector: textures/rgb.ktx2", -math.Pi/2, 0)))
		if err != nil {
			t.Fatal(err)
		}
		builtKTX, err := scenemodel.Build(docKTX, scene3d.NewNode(""), assets)
		if err != nil {
			t.Fatal(err)
		}
		cam, ok := builtKTX.ActiveCamera(1)
		if !ok {
			t.Fatal("missing active camera")
		}
		img, err := lightbake.RenderCamera(builtKTX, cam, lightbake.CameraRenderOptions{
			Width: 32, Height: 32, Samples: 2, DirectOnly: true, Seed: 1,
		})
		if err != nil {
			t.Fatalf("RenderCamera KTX2 projector: %v", err)
		}
		left := img.At(8, 16)
		right := img.At(24, 16)
		if !(left.X > left.Z*5 && right.Z > right.X*5) {
			t.Errorf("KTX2 projector RenderCamera: left=%v right=%v, want red left / blue right", left, right)
		}

		bakeOpts := lightbake.DefaultOptions()
		bakeOpts.Resolution = 32
		bakeOpts.Samples = 4
		bakeOpts.DirectOnly = true
		bakeOpts.Denoise = lightbake.DenoiseNone
		bakeOpts.ProbeCounts = [3]int{2, 1, 1}
		bakeOpts.ProbeSamples = 8
		res, err := lightbake.BakeScene(docKTX, assets, "scenes/ktx_cookie.scene.yaml", bakeOpts)
		if err != nil {
			t.Fatalf("BakeScene KTX2 projector: %v", err)
		}
		pL := res.ProbeGrid.Probes[0].Evaluate(math3d.Vec3Up())
		pR := res.ProbeGrid.Probes[1].Evaluate(math3d.Vec3Up())
		if !(pL[0] > pL[2]*5 && pR[2] > pR[0]*5) {
			t.Errorf("KTX2 projector BakeScene probes: left=%v right=%v, want red left / blue right", pL, pR)
		}

		// Corrupt KTX2 payload on a built light returns a structured error naming the light and texture.
		builtKTX.Lights[0].Projector = &scenemodel.Texture{
			Name: "textures/bad.ktx2",
			KTX2: &scenemodel.KTX2Data{Bytes: []byte("not-a-valid-ktx2")},
		}
		if _, err := lightbake.RenderCamera(builtKTX, cam, lightbake.CameraRenderOptions{
			Width: 8, Height: 8, Samples: 1, DirectOnly: true,
		}); err == nil || !strings.Contains(err.Error(), "spot") || !strings.Contains(err.Error(), "textures/bad.ktx2") {
			t.Errorf("RenderCamera corrupt KTX2 projector err = %v, want error naming light and texture", err)
		}
	})

	t.Run("parent rotated and non-uniformly scaled spot node matches scenemodel Up", func(t *testing.T) {
		const parentYAML = `version: 4
layers:
  - name: world
    objects:
      - id: floor
        mesh: box
        y: -0.1
        scaleX: 6
        scaleY: 0.2
        scaleZ: 6
      - id: rig
        y: 3
        rotY: 1.5707963
        scaleX: 2
        scaleY: 0.5
        scaleZ: 3
        children:
          - id: spot
            rotX: -1.5707963
            light:
              kind: spot
              color: "#ffffff"
              intensity: 24
              innerCone: 25
              outerCone: 45
              projector: textures/half.png
      - id: cam
        y: 4
        rotX: -1.5707963
        camera:
          projection: orthographic
          orthoHeight: 4
          current: true
`
		doc, err := sceneformat.Parse([]byte(parentYAML))
		if err != nil {
			t.Fatal(err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewNode(""), assets)
		if err != nil {
			t.Fatal(err)
		}
		cam, ok := built.ActiveCamera(1)
		if !ok {
			t.Fatal("missing active camera")
		}
		// Parent rig rotates +90 deg around world Y, then child spot pitches -90 deg around local X:
		// local -Z points straight down (0, -1, 0), and local +X (right) rotates to (0, 0, -1) (top of image, y < 16).
		rig := built.LightRig()
		if len(rig.Spot) != 1 {
			t.Fatalf("expected 1 spot light in LightRig, got %d", len(rig.Spot))
		}
		if !(rig.Spot[0].Direction.Sub(math3d.Vec3{Y: -1}).Len() <= 1e-4) {
			t.Fatalf("unexpected spot direction %v", rig.Spot[0].Direction)
		}
		img, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{
			Width: 32, Height: 32, Samples: 4, DirectOnly: true, Seed: 1,
		})
		if err != nil {
			t.Fatal(err)
		}
		// Top half (z < 0, pixel y = 8) is lit; bottom half (z > 0, pixel y = 24) is dark, matching rig.Spot[0].Up.
		if img.At(16, 24) != (math3d.Vec3{}) {
			t.Errorf("parent-rotated dark half = %v, want (0,0,0)", img.At(16, 24))
		}
		if !(img.At(16, 8).X >= 0.3) {
			t.Errorf("parent-rotated lit half = %v, want bright", img.At(16, 8))
		}
	})
}

// TestPointCookieSceneModelEndToEnd checks that a scene's point light projector reaches RenderCamera through staticLightFromScene, which BakeScene shares, so a cubemap whose only white face points away from the floor leaves it dark.
func TestPointCookieSceneModelEndToEnd(t *testing.T) {
	stripPNG := func(white gpu.CubeFace) []byte {
		const face = 8
		img := image.NewNRGBA(image.Rect(0, 0, 6*face, face))
		for y := range face {
			for x := range 6 * face {
				c := color.NRGBA{A: 255}
				if x/face == int(white) {
					c = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
				}
				img.SetNRGBA(x, y, c)
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	const sceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: floor
        mesh: box
        y: -0.1
        scaleX: 6
        scaleY: 0.2
        scaleZ: 6
        lightmap:
          static: true
          texelScale: 1
      - id: lamp
        y: 2
        light:
          kind: point
          color: "#ffffff"
          intensity: 24
          range: 12
          bake: static
          projector: lights/cube.png
      - id: cam
        y: 4
        rotX: -1.5707963
        camera:
          projection: orthographic
          orthoHeight: 4
          current: true
`
	for _, tc := range []struct {
		name  string
		white gpu.CubeFace
		lit   bool
	}{
		{"down-face-white", gpu.CubeFaceNegY, true},
		{"up-face-white", gpu.CubeFacePosY, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assets := scenemodel.NewAssets(fstest.MapFS{"lights/cube.png": {Data: stripPNG(tc.white)}})
			doc, err := sceneformat.Parse([]byte(sceneYAML))
			if err != nil {
				t.Fatal(err)
			}
			built, err := scenemodel.Build(doc, scene3d.NewNode(""), assets)
			if err != nil {
				t.Fatal(err)
			}
			cam, ok := built.ActiveCamera(1)
			if !ok {
				t.Fatal("missing active camera")
			}
			img, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: 16, Height: 16, Samples: 2, DirectOnly: true, Seed: 1, Workers: 2})
			if err != nil {
				t.Fatal(err)
			}
			center := img.At(8, 8)
			if tc.lit && !(center.X >= 0.3) {
				t.Errorf("RenderCamera floor = %v, want lit through the -Y face", center)
			}
			if !tc.lit && center != (math3d.Vec3{}) {
				t.Errorf("RenderCamera floor = %v, want (0,0,0) with only the +Y face white", center)
			}
		})
	}
}

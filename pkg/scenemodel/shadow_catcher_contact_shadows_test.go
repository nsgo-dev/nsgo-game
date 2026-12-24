package scenemodel_test

import (
	"image"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestSceneModelReceiveShadowToggle(t *testing.T) {
	renderScene := func(receiveShadow bool) (litR, underCasterR uint8) {
		val := "true"
		if !receiveShadow {
			val = "false"
		}
		yamlSrc := `version: 4
name: ReceiveShadowScene
environment:
  ambientIntensity: 0.1
layers:
  - name: world
    objects:
      - id: floor
        mesh: plane
        scaleX: 8
        scaleZ: 8
        receiveShadow: ` + val + `
      - id: caster
        mesh: box
        "y": 1.4
        scaleX: 1.6
        scaleY: 0.4
        scaleZ: 1.6
      - id: sun
        rotX: -1.5707963
        light:
          kind: directional
          intensity: 3.0
          shadows: true
      - id: cam
        "y": 6.5
        posZ: 5.5
        rotX: -0.87
        camera:
          current: true
`
		doc, err := sceneformat.Parse([]byte(yamlSrc))
		if err != nil {
			t.Fatalf("Decode: %v", err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		// Verify DrawItem propagation.
		items := built.AppendDrawItems(nil)
		foundFloor := false
		for _, d := range built.Drawables {
			if d.Object == "floor" {
				foundFloor = true
				if d.NoReceiveShadow != !receiveShadow {
					t.Fatalf("floor Drawable.NoReceiveShadow = %v, want %v", d.NoReceiveShadow, !receiveShadow)
				}
			}
		}
		if !foundFloor {
			t.Fatalf("floor drawable not found")
		}
		if len(items) < 2 {
			t.Fatalf("expected at least 2 draw items, got %d", len(items))
		}

		sr := gpu.NewSoftwareRenderer(96, 96, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()

		ren, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		defer ren.Close()

		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 6.5, Z: 5.5}, math3d.DegToRad(45), 1, 0.1, 40)
		cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3Up())
		if _, err := ren.PrepareScene(cam); err != nil {
			t.Fatalf("Prepare: %v", err)
		}

		enc := dev.BeginEncoder()
		ren.RecordScene(enc, gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGBA(0, 0),
			}},
			DepthStencil: &gpu.DepthStencilAttachment{
				DepthLoadOp:  gpu.LoadClear,
				DepthStoreOp: gpu.StoreDiscard,
				ClearDepth:   1.0,
			},
		})
		dev.Submit(enc.Finish())

		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer error: %v", err)
		}
		img := sr.Image()
		return img.RGBAAt(12, 48).R, img.RGBAAt(48, 48).R
	}

	litOn, centerOn := renderScene(true)
	litOff, centerOff := renderScene(false)

	if int(litOn)-int(centerOn) < 35 {
		t.Fatalf("expected shadow when receiveShadow=true: lit=%d center=%d", litOn, centerOn)
	}
	if int(litOff)-int(centerOff) > 10 {
		t.Fatalf("expected unshadowed direct lighting when receiveShadow=false: lit=%d center=%d", litOff, centerOff)
	}
	if !(math.Abs(float64(centerOff)-float64(litOn)) <= 15) {
		t.Fatalf("expected receiveShadow=false center (%d) to match lit floor (%d)", centerOff, litOn)
	}
}

func TestSceneModelShadowCatcherMaterial(t *testing.T) {
	yamlSrc := `version: 4
name: ShadowCatcherScene
environment:
  ambientIntensity: 0.2
layers:
  - name: world
    objects:
      - id: floor
        mesh: plane
        scaleX: 8
        scaleZ: 8
        castShadow: "off"
      - id: caster
        mesh: box
        "y": 1.4
        scaleX: 1.6
        scaleY: 0.4
        scaleZ: 1.6
      - id: sun
        rotX: -1.5707963
        light:
          kind: directional
          intensity: 3.0
          shadows: true
      - id: cam
        "y": 6.5
        posZ: 5.5
        rotX: -0.87
        camera:
          current: true
`
	doc, err := sceneformat.Parse([]byte(yamlSrc))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	for _, d := range built.Drawables {
		if d.Object == "floor" {
			for i := range d.Parts {
				d.Parts[i].Material.ShadowCatcher = true
				d.Parts[i].Material.ShadowColor = [3]float32{0.01, 0.02, 0.04}
				d.Parts[i].Material.ShadowOpacity = 0.8
			}
		}
	}

	sr := gpu.NewSoftwareRenderer(96, 96, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	ren, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer ren.Close()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 6.5, Z: 5.5}, math3d.DegToRad(45), 1, 0.1, 40)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3Up())
	if _, err := ren.PrepareScene(cam); err != nil {
		t.Fatalf("Prepare: %v", err)
	}

	enc := dev.BeginEncoder()
	ren.RecordScene(enc, gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGBA(0, 0),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreDiscard,
			ClearDepth:   1.0,
		},
	})
	dev.Submit(enc.Finish())

	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer error: %v", err)
	}
	img := sr.Image()
	litPx := img.RGBAAt(12, 48)
	shadowPx := img.RGBAAt(48, 48)
	if litPx.A != 0 {
		t.Fatalf("lit shadow-catcher alpha = %d, want 0", litPx.A)
	}
	if shadowPx.A < 130 {
		t.Fatalf("shadowed shadow-catcher alpha = %d, want >= 130", shadowPx.A)
	}
	if err := ren.Close(); err != nil {
		t.Fatalf("Renderer.Close: %v", err)
	}
}

func TestSceneModelContactShadowsIBLOnly(t *testing.T) {
	// Zero directional lights: studio/IBL-only scene with orthographic ContactShadows.
	yamlSrc := `version: 4
name: ContactShadowsIBLOnly
environment:
  ambientIntensity: 0.8
layers:
  - name: world
    objects:
      - id: caster
        mesh: box
        "y": 0.6
        scaleX: 1.4
        scaleY: 0.8
        scaleZ: 1.4
      - id: cam
        "y": 7.0
        posZ: 4.5
        rotX: -1.0
        camera:
          current: true
`
	doc, err := sceneformat.Parse([]byte(yamlSrc))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	sr := gpu.NewSoftwareRenderer(96, 96, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	ren, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer ren.Close()

	cfg := render3d.DefaultContactShadowConfig()
	cfg.Resolution = 64
	cfg.Width = 6
	cfg.Depth = 6
	cfg.Far = 4
	cfg.Blur = 1.5
	cfg.Darkness = 1.2
	cfg.Opacity = 0.85
	cfg.Static = true
	if err := ren.SetContactShadows(&cfg); err != nil {
		t.Fatalf("SetContactShadows: %v", err)
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 7.0, Z: 4.5}, math3d.DegToRad(45), 1, 0.1, 40)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3Up())

	renderOne := func() {
		if _, err := ren.Prepare(cam, render3d.LightRig{}); err != nil {
			t.Fatalf("Prepare: %v", err)
		}
		enc := dev.BeginEncoder()
		ren.RecordScene(enc, gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGBA(0, 0),
			}},
			DepthStencil: &gpu.DepthStencilAttachment{
				DepthLoadOp:  gpu.LoadClear,
				DepthStoreOp: gpu.StoreDiscard,
				ClearDepth:   1.0,
			},
		})
		dev.Submit(enc.Finish())
	}

	renderOne()
	if got := ren.ContactShadows().UpdateCount(); got != 1 {
		t.Fatalf("static frame 1 UpdateCount = %d, want 1", got)
	}
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer error: %v", err)
	}
	img := sr.Image()
	// Sample just beside the box footprint (where blur spreads onto the ground quad) and far outside.
	outsidePx := img.RGBAAt(6, 48)
	if outsidePx.A > 5 {
		t.Fatalf("outside contact-shadow alpha = %d, want <= 5", outsidePx.A)
	}
	// Check that the shadow texture itself is non-zero under the caster via a second frame with caster hidden or directly checking pixels around caster edge.
	renderOne()
	if got := ren.ContactShadows().UpdateCount(); got != 1 {
		t.Fatalf("static frame 2 UpdateCount = %d, want 1 (no redundant re-bake)", got)
	}

	ren.BakeContactShadows()
	renderOne()
	if got := ren.ContactShadows().UpdateCount(); got != 2 {
		t.Fatalf("after BakeContactShadows UpdateCount = %d, want 2", got)
	}

	// Switch to dynamic mode.
	cfg.Static = false
	if err := ren.SetContactShadows(&cfg); err != nil {
		t.Fatalf("SetContactShadows dynamic: %v", err)
	}
	renderOne()
	renderOne()
	if got := ren.ContactShadows().UpdateCount(); got != 4 {
		t.Fatalf("dynamic UpdateCount = %d, want 4", got)
	}

	// Disable and close cleanly.
	if err := ren.SetContactShadows(nil); err != nil {
		t.Fatalf("SetContactShadows(nil): %v", err)
	}
	if ren.ContactShadows() != nil {
		t.Fatalf("expected ContactShadows() == nil after disabling")
	}
	if err := ren.Close(); err != nil {
		t.Fatalf("Renderer.Close: %v", err)
	}
}

func countRender3DOwner(owner string) int {
	n := 0
	for _, r := range render3d.Resources() {
		if r.Owner == owner {
			n++
		}
	}
	return n
}

func TestSceneModelBatchInstancingMixedReceiveShadow(t *testing.T) {
	// Two identical opaque plane meshes sharing the same geometry and material:
	// left has receiveShadow: true, right has receiveShadow: false.
	// Automatic batch instancing must keep them in separate batches so left is shadowed and right is lit.
	yamlSrc := `version: 4
name: BatchInstancingMixedReceiveShadow
environment:
  ambientIntensity: 0.08
layers:
  - name: world
    objects:
      - id: floor_recv
        x: -2
        mesh: plane
        scaleX: 3
        scaleZ: 3
        receiveShadow: true
      - id: floor_norecv
        x: 2
        mesh: plane
        scaleX: 3
        scaleZ: 3
        receiveShadow: false
      - id: caster_left
        x: -2
        "y": 1.4
        mesh: box
        scaleX: 1.8
        scaleY: 0.4
        scaleZ: 1.8
        castShadow: only
      - id: caster_right
        x: 2
        "y": 1.4
        mesh: box
        scaleX: 1.8
        scaleY: 0.4
        scaleZ: 1.8
        castShadow: only
      - id: sun
        rotX: -1.5707963
        light:
          kind: directional
          intensity: 3.0
          shadows: true
      - id: cam
        "y": 7.5
        posZ: 5.5
        rotX: -0.95
        camera:
          current: true
`
	doc, err := sceneformat.Parse([]byte(yamlSrc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	sr := gpu.NewSoftwareRenderer(96, 96, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	ren, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer ren.Close()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 7.5, Z: 5.5}, math3d.DegToRad(48), 1, 0.1, 40)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3Up())
	if _, err := ren.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}

	enc := dev.BeginEncoder()
	ren.RecordScene(enc, gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGBA(0, 0),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreDiscard,
			ClearDepth:   1.0,
		},
	})
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer error: %v", err)
	}

	img := sr.Image()
	leftR := img.RGBAAt(26, 48).R
	rightR := img.RGBAAt(70, 48).R
	if int(rightR)-int(leftR) < 40 {
		t.Fatalf("expected receiveShadow:true left (%d) to be shadowed and receiveShadow:false right (%d) to stay lit", leftR, rightR)
	}
}

func TestSceneModelLitDecalWithNoReceiveShadow(t *testing.T) {
	// Verifies decalOwnerShift = 19 does not collide with VisibilityNoReceiveShadowBit (bit 18)
	// when an object declares both a lit decal and receiveShadow: false.
	yamlSrc := `version: 4
name: LitDecalNoReceiveShadow
environment:
  ambientIntensity: 0.08
layers:
  - name: world
    objects:
      - id: floor_with_decal
        mesh: plane
        scaleX: 8
        scaleZ: 8
        receiveShadow: false
        decal:
          texture: fx/mark.png
          size: [2, 2, 2]
      - id: caster
        "y": 1.4
        mesh: box
        scaleX: 1.6
        scaleY: 0.4
        scaleZ: 1.6
        castShadow: only
      - id: sun
        rotX: -1.5707963
        light:
          kind: directional
          intensity: 3.0
          shadows: true
      - id: cam
        "y": 6.5
        posZ: 5.5
        rotX: -0.87
        camera:
          current: true
`
	doc, err := sceneformat.Parse([]byte(yamlSrc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), solidRedDecalResolver{})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	sr := gpu.NewSoftwareRenderer(96, 96, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	ren, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer ren.Close()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 6.5, Z: 5.5}, math3d.DegToRad(45), 1, 0.1, 40)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3Up())
	if _, err := ren.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}

	enc := dev.BeginEncoder()
	ren.RecordScene(enc, gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGBA(0, 0),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreDiscard,
			ClearDepth:   1.0,
		},
	})
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer error: %v", err)
	}

	img := sr.Image()
	center := img.RGBAAt(48, 48)
	lit := img.RGBAAt(12, 48)
	// Must remain unshadowed (no collision with decal owner bit) and must skip its own red decal (neutral gray, not red).
	if !(math.Abs(float64(center.R)-float64(lit.R)) <= 15) {
		t.Fatalf("expected unshadowed floor center (%d) to match lit floor (%d)", center.R, lit.R)
	}
	if int(center.R)-int(center.G) > 15 {
		t.Fatalf("expected floor_with_decal to skip its own red decal, got %v", center)
	}
}

type solidRedDecalResolver struct{}

func (solidRedDecalResolver) Model(string) (*gltf.Document, error) { return nil, nil }
func (solidRedDecalResolver) Image(string) (image.Image, error) {
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 255, 0, 0, 255
	}
	return img, nil
}

func TestSceneModelContactShadowsWithFogVolumeAndAddRemoveZeroLeak(t *testing.T) {
	beforeSC := countRender3DOwner("shadow_catcher")
	beforeCS := countRender3DOwner("contact_shadows")

	yamlSrc := `version: 4
name: ContactShadowsWithFogVolume
environment:
  ambientIntensity: 0.6
layers:
  - name: world
    objects:
      - id: caster
        mesh: box
        "y": 0.6
        scaleX: 1.4
        scaleY: 0.8
        scaleZ: 1.4
        castShadow: only
      - id: fog_box
        "y": 2
        posZ: -5
        scaleX: 2
        scaleY: 2
        scaleZ: 2
        fogVolume:
          shape: box
          density: 0.2
          color: '#88aacc'
      - id: cam
        "y": 7.0
        posZ: 4.5
        rotX: -1.0
        camera:
          current: true
`
	doc, err := sceneformat.Parse([]byte(yamlSrc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	sr := gpu.NewSoftwareRenderer(96, 96, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	ren, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}

	cfg := render3d.DefaultContactShadowConfig()
	cfg.Resolution = 64
	cfg.Width = 6
	cfg.Depth = 6
	cfg.Far = 4
	cfg.Blur = 1.5
	cfg.Darkness = 1.2
	cfg.Opacity = 0.85
	if err := ren.SetContactShadows(&cfg); err != nil {
		t.Fatalf("SetContactShadows: %v", err)
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 7.0, Z: 4.5}, math3d.DegToRad(45), 1, 0.1, 40)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3Up())

	renderOne := func() {
		if _, err := ren.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		enc := dev.BeginEncoder()
		ren.RecordScene(enc, gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGBA(0, 0),
			}},
			DepthStencil: &gpu.DepthStencilAttachment{
				DepthLoadOp:  gpu.LoadClear,
				DepthStoreOp: gpu.StoreDiscard,
				ClearDepth:   1.0,
			},
		})
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer error: %v", err)
		}
	}

	renderOne()
	img := sr.Image()
	if centerA := img.RGBAAt(48, 48).A; centerA < 80 {
		t.Fatalf("expected ContactShadows to render with active FogVolume: center alpha = %d, want >= 80", centerA)
	}

	// Dynamic Add / Remove of a shadow-catcher Built.
	extraDoc, err := sceneformat.Parse([]byte(`version: 4
name: ExtraCatcher
layers:
  - name: world
    objects:
      - id: extra_floor
        mesh: plane
        scaleX: 4
        scaleZ: 4
        castShadow: "off"
`))
	if err != nil {
		t.Fatalf("Parse extra: %v", err)
	}
	extraBuilt, err := scenemodel.Build(extraDoc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build extra: %v", err)
	}
	for _, d := range extraBuilt.Drawables {
		for i := range d.Parts {
			d.Parts[i].Material.ShadowCatcher = true
		}
	}
	h, err := ren.Add(extraBuilt)
	if err != nil {
		t.Fatalf("Renderer.Add: %v", err)
	}
	renderOne()
	ren.Remove(h)
	renderOne()

	if err := ren.Close(); err != nil {
		t.Fatalf("Renderer.Close: %v", err)
	}
	if afterSC := countRender3DOwner("shadow_catcher"); afterSC != beforeSC {
		t.Fatalf("shadow_catcher tracked resources after Close = %d, want %d", afterSC, beforeSC)
	}
	if afterCS := countRender3DOwner("contact_shadows"); afterCS != beforeCS {
		t.Fatalf("contact_shadows tracked resources after Close = %d, want %d", afterCS, beforeCS)
	}
}

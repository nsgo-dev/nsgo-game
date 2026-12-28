package scenemodel_test

import (
	"bytes"
	"crypto/sha256"
	"image"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const clothDrapeReproYAML = `version: 4
name: ClothDrape
layers:
  - name: main
    objects:
      - id: cam
        "y": 1.6
        posZ: 3.2
        rotX: -0.35
        camera:
          fov: 45
          current: true
      - id: sun
        "y": 4
        rotX: -0.9
        rotY: 0.4
        light:
          kind: directional
          shadows: true
      - id: ground
        scaleX: 6
        scaleZ: 6
        mesh: plane
        components:
          collider3d:
            shape: box
            width: 6
            height: 0.02
            depth: 6
      - id: ball
        "y": 0.5
        mesh: sphere
        components:
          collider3d:
            shape: sphere
            radius: 0.5
      - id: sheet
        "y": 1.3
        material: materials/cloth.material.yaml
        components:
          cloth3d:
            width: 1.6
            height: 1.6
            cols: 24
            rows: 24
            mass: 0.6
            bendCompliance: 0.02
            friction: 0.4
`

func clothReproAssets() *scenemodel.Assets {
	fsys := fstest.MapFS{
		"materials/cloth.material.yaml": &fstest.MapFile{
			Data: []byte("type: material\nversion: 1\nname: Cloth\nbaseColor: '#d9534f'\nroughness: 0.85\n"),
		},
	}
	return scenemodel.NewAssets(fsys)
}

func buildClothRepro(t *testing.T) *scenemodel.Built {
	t.Helper()
	doc, err := sceneformat.ParseWith([]byte(clothDrapeReproYAML), sceneformat.ParseOptions{
		File:       "scenes/cloth_drape.scene.yaml",
		Components: sceneformat.PhysicsComponentRegistry(),
	})
	if err != nil {
		t.Fatalf("ParseWith cloth repro: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), clothReproAssets())
	if err != nil {
		t.Fatalf("scenemodel.Build cloth repro: %v", err)
	}
	return built
}

func renderFrameWithRenderer(t *testing.T, sr *gpu.SoftwareRenderer, r *scenemodel.Renderer, cam *scene3d.Camera) *image.RGBA {
	t.Helper()
	dev := sr.Device()
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := dev.BeginEncoder()
	r.RecordShadows(enc)
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "cloth-test",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: r.ClearColor(core.RGB(0x1d2330))}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.DrawSky(pass)
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	src := sr.Image()
	out := image.NewRGBA(src.Bounds())
	copy(out.Pix, src.Pix)
	return out
}

func TestCloth3DReproBuildAndDrapeGolden(t *testing.T) {
	built := buildClothRepro(t)
	cloth, ok := built.Cloths["sheet"]
	if !ok || cloth == nil {
		t.Fatalf("Built.Cloths missing \"sheet\"")
	}
	if len(built.ClothList) != 1 || built.ClothList[0] != cloth {
		t.Fatalf("Built.ClothList = %v, want [sheet]", built.ClothList)
	}
	wantParticles := (24 + 1) * (24 + 1)
	if got := len(cloth.SoftWorld.Particles); got != wantParticles {
		t.Fatalf("cloth particle count = %d, want %d", got, wantParticles)
	}
	if cloth.SoftWorld.World == nil {
		t.Fatal("cloth.SoftWorld.World is nil")
	}
	bodies := cloth.SoftWorld.World.Bodies()
	if len(bodies) != 2 {
		t.Fatalf("cloth SoftWorld.World bodies = %d, want 2 (ground box and ball sphere)", len(bodies))
	}
	seenGround, seenBall := false, false
	for _, b := range bodies {
		switch b.Tag {
		case "ground":
			if b.Shape.Kind != physics3d.ShapeBox {
				t.Errorf("ground collider kind = %v, want ShapeBox", b.Shape.Kind)
			}
			seenGround = true
		case "ball":
			if b.Shape.Kind != physics3d.ShapeSphere || !(math.Abs(float64(b.Shape.Sphere.Radius-0.5)) <= 1e-5) {
				t.Errorf("ball collider = %+v, want sphere r=0.5", b.Shape)
			}
			seenBall = true
		}
	}
	if !seenGround || !seenBall {
		t.Fatalf("SoftWorld.World missing expected colliders: ground=%v ball=%v", seenGround, seenBall)
	}

	// Render t = 0 (flat sheet) and t = 2s (draped over ball) through the same Renderer on the software GPU.
	const w, h = 192, 128
	cam, ok := built.ActiveCamera(float32(w) / h)
	if !ok {
		t.Fatal("ActiveCamera returned none")
	}
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "cloth-drape"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	r.SetViewport(float32(w), float32(h))

	// Verify flat rest positions at t = 0.
	for i, p := range cloth.SoftWorld.Particles {
		if !(math.Abs(float64(p.Pos.Y-1.3)) <= 1e-5) {
			t.Fatalf("t=0 particle %d Y = %v, want 1.3", i, p.Pos.Y)
		}
	}
	img0 := renderFrameWithRenderer(t, sr, r, cam)
	assertReference(t, gametest.GoldenPath("", "cloth3d_drape_t0"), img0)

	// Simulate to t = 2s and verify physical draping constraints.
	built.SimulateTo(2 * time.Second)

	ballCenter := physics3d.Vec3{X: 0, Y: 0.5, Z: 0}
	const ballRadius = float32(0.5)
	const particleRadius = float32(sceneformat.DefaultCloth3DParticleRadius)
	var minY float32 = math.MaxFloat32
	var maxY float32 = -math.MaxFloat32
	for i, p := range cloth.SoftWorld.Particles {
		if !(p.Pos.Y >= 0) {
			t.Fatalf("t=2s particle %d fell below ground plane: pos=%+v", i, p.Pos)
		}
		dist := p.Pos.Dist(ballCenter)
		if !(dist >= ballRadius-particleRadius) {
			t.Fatalf("t=2s particle %d penetrated sphere by more than particleRadius: dist=%v min=%v pos=%+v",
				i, dist, ballRadius-particleRadius, p.Pos)
		}
		minY = min(minY, p.Pos.Y)
		maxY = max(maxY, p.Pos.Y)
	}
	// Center of sheet rests on top of the ball (~1.04) while outer corners sag below the crown.
	if !(maxY >= 0.95) || !(maxY <= 1.15) {
		t.Fatalf("t=2s draped sheet maxY = %v, expected on top of the ball (~1.04)", maxY)
	}
	if !(minY < maxY-0.05) {
		t.Fatalf("t=2s draped sheet minY = %v, maxY = %v, expected edges to drape below the ball crown", minY, maxY)
	}
	t.Logf("repro (bendCompliance=0.02) t=2s: minY=%.4f maxY=%.4f", minY, maxY)

	img2 := renderFrameWithRenderer(t, sr, r, cam)
	if bytes.Equal(img0.Pix, img2.Pix) {
		t.Fatal("rendered image at t=2s is identical to t=0; cloth did not deform on screen")
	}
	assertReference(t, gametest.GoldenPath("", "cloth3d_drape_t2s"), img2)

	// Also verify full soft-fabric draping onto the ground around the ball with fabric-scale bendCompliance (500 1/(N·m)).
	t.Run("soft_drape_reaches_ground", func(t *testing.T) {
		softYAML := bytes.ReplaceAll([]byte(clothDrapeReproYAML), []byte("bendCompliance: 0.02"), []byte("bendCompliance: 500"))
		doc, err := sceneformat.ParseWith(softYAML, sceneformat.ParseOptions{
			File:       "scenes/cloth_drape_soft.scene.yaml",
			Components: sceneformat.PhysicsComponentRegistry(),
		})
		if err != nil {
			t.Fatalf("ParseWith soft repro: %v", err)
		}
		sb, err := scenemodel.Build(doc, scene3d.NewScene().Root(), clothReproAssets())
		if err != nil {
			t.Fatalf("Build soft repro: %v", err)
		}
		sb.SimulateTo(2 * time.Second)
		sc := sb.Cloths["sheet"]
		var sMinY float32 = math.MaxFloat32
		var sMaxY float32 = -math.MaxFloat32
		for i, p := range sc.SoftWorld.Particles {
			if !(p.Pos.Y >= 0) {
				t.Fatalf("soft drape particle %d below ground: pos=%+v", i, p.Pos)
			}
			if dist := p.Pos.Dist(ballCenter); !(dist >= ballRadius-particleRadius) {
				t.Fatalf("soft drape particle %d inside sphere: dist=%v pos=%+v", i, dist, p.Pos)
			}
			sMinY = min(sMinY, p.Pos.Y)
			sMaxY = max(sMaxY, p.Pos.Y)
		}
		if !(sMaxY >= 0.95) || !(sMaxY <= 1.15) {
			t.Fatalf("soft drape maxY = %v, want on top of ball (~1.04)", sMaxY)
		}
		if !(sMinY <= 0.35) {
			t.Fatalf("soft drape minY = %v, want edges draped down near ground", sMinY)
		}
		sCam, _ := sb.ActiveCamera(float32(w) / h)
		sImg := renderSceneWithCamera(t, sb, w, h, sCam)
		assertReference(t, gametest.GoldenPath("", "cloth3d_drape_soft_t2s"), sImg)
	})
}

func TestCloth3DCurtainPinsAndWind(t *testing.T) {
	makeCurtain := func(rotX float32, pins []string, wind [3]float64) *scenemodel.Built {
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Name:    "Curtain",
			Layers: []sceneformat.LayerDoc{{
				Name: "main",
				Objects: []sceneformat.ObjectDoc{{
					ID:   "curtain",
					Y:    2.0,
					RotX: rotX,
					Components: map[string]any{
						sceneformat.Cloth3DComponentName: map[string]any{
							"width":          1.5,
							"height":         1.2,
							"cols":           12,
							"rows":           12,
							"mass":           0.8,
							"bendCompliance": 0.02,
							"pins":           pins,
							"wind":           []any{wind[0], wind[1], wind[2]},
						},
					},
				}},
			}},
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
		if err != nil {
			t.Fatalf("Build curtain: %v", err)
		}
		return built
	}

	for _, tc := range []struct {
		name string
		rotX float32
	}{
		{"horizontal_top_pinned", 0},
		{"vertical_top_pinned", float32(math.Pi / 2)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			built := makeCurtain(tc.rotX, []string{"top"}, [3]float64{})
			cloth := built.Cloths["curtain"]
			rest := make([]physics3d.Vec3, len(cloth.SoftWorld.Particles))
			for i, p := range cloth.SoftWorld.Particles {
				rest[i] = p.Pos
			}

			built.SimulateTo(2 * time.Second)

			// Row 0 (top edge) must stay fixed at its built positions.
			for col := 0; col <= cloth.Grid.Cols; col++ {
				idx := cloth.Grid.Index(col, 0)
				got := cloth.SoftWorld.Particles[idx].Pos
				if got != rest[idx] {
					t.Fatalf("top edge particle (col=%d, row=0) moved from %+v to %+v", col, rest[idx], got)
				}
			}
			// Every other particle (row > 0) must hang strictly below the top edge.
			for row := 1; row <= cloth.Grid.Rows; row++ {
				for col := 0; col <= cloth.Grid.Cols; col++ {
					idx := cloth.Grid.Index(col, row)
					topIdx := cloth.Grid.Index(col, 0)
					got := cloth.SoftWorld.Particles[idx].Pos
					topY := cloth.SoftWorld.Particles[topIdx].Pos.Y
					if !(got.Y < topY) {
						t.Fatalf("particle (col=%d, row=%d) Y=%v is not below top edge Y=%v", col, row, got.Y, topY)
					}
				}
			}
		})
	}

	// Verify wind pushes a hanging XY-plane curtain perpendicular to its face (+Z) and corner/edge pins all fix the expected particles.
	t.Run("wind_and_edge_pins", func(t *testing.T) {
		calm := makeCurtain(float32(math.Pi/2), []string{"topLeft", "topRight"}, [3]float64{0, 0, 0})
		windy := makeCurtain(float32(math.Pi/2), []string{"topLeft", "topRight"}, [3]float64{0, 0, 6})
		calm.SimulateTo(1 * time.Second)
		windy.SimulateTo(1 * time.Second)

		cc := calm.Cloths["curtain"]
		wc := windy.Cloths["curtain"]
		bottomMid := cc.Grid.Index(cc.Grid.Cols/2, cc.Grid.Rows)
		if !(wc.SoftWorld.Particles[bottomMid].Pos.Z > cc.SoftWorld.Particles[bottomMid].Pos.Z+0.1) {
			t.Fatalf("windy bottom center Z=%v did not deflect +Z past calm Z=%v",
				wc.SoftWorld.Particles[bottomMid].Pos.Z, cc.SoftWorld.Particles[bottomMid].Pos.Z)
		}

		// Verify bottom, left, right, bottomLeft, bottomRight pins.
		allEdges := makeCurtain(0, []string{"bottom", "left", "right", "bottomLeft", "bottomRight"}, [3]float64{})
		ac := allEdges.Cloths["curtain"]
		for col := 0; col <= ac.Grid.Cols; col++ {
			if !ac.SoftWorld.Particles[ac.Grid.Index(col, ac.Grid.Rows)].Pinned {
				t.Fatalf("bottom edge col=%d not pinned", col)
			}
		}
		for row := 0; row <= ac.Grid.Rows; row++ {
			if !ac.SoftWorld.Particles[ac.Grid.Index(0, row)].Pinned {
				t.Fatalf("left edge row=%d not pinned", row)
			}
			if !ac.SoftWorld.Particles[ac.Grid.Index(ac.Grid.Cols, row)].Pinned {
				t.Fatalf("right edge row=%d not pinned", row)
			}
		}
		// Interior particle must remain unpinned.
		if ac.SoftWorld.Particles[ac.Grid.Index(ac.Grid.Cols/2, ac.Grid.Rows/2)].Pinned {
			t.Fatal("interior particle unexpectedly pinned")
		}
	})
}

func TestCloth3DDeterminism(t *testing.T) {
	const w, h = 128, 96

	renderHash := func(built *scenemodel.Built) ([32]byte, []physics3d.Vec3) {
		cam, ok := built.ActiveCamera(float32(w) / h)
		if !ok {
			t.Fatal("ActiveCamera returned none")
		}
		img := renderSceneWithCamera(t, built, w, h, cam)
		cloth := built.Cloths["sheet"]
		pos := make([]physics3d.Vec3, len(cloth.SoftWorld.Particles))
		for i, p := range cloth.SoftWorld.Particles {
			pos[i] = p.Pos
		}
		return sha256.Sum256(img.Pix), pos
	}

	// (1) Fresh build -> SimulateTo(2s)
	b1 := buildClothRepro(t)
	b1.SimulateTo(2 * time.Second)
	hash1, pos1 := renderHash(b1)

	// (2) SimulateTo(3s) then rewind SimulateTo(2s)
	b2 := buildClothRepro(t)
	b2.SimulateTo(3 * time.Second)
	b2.SimulateTo(2 * time.Second)
	hash2, pos2 := renderHash(b2)

	// (3) Stepping incrementally 0.5s, 1s, 1.5s, 2s
	b3 := buildClothRepro(t)
	b3.SimulateTo(500 * time.Millisecond)
	b3.SimulateTo(1 * time.Second)
	b3.SimulateTo(1500 * time.Millisecond)
	b3.SimulateTo(2 * time.Second)
	hash3, pos3 := renderHash(b3)

	assertPosIdentical := func(label string, a, b []physics3d.Vec3) {
		t.Helper()
		if len(a) != len(b) {
			t.Fatalf("%s: particle count mismatch %d vs %d", label, len(a), len(b))
		}
		for i := range a {
			if math.Float32bits(a[i].X) != math.Float32bits(b[i].X) ||
				math.Float32bits(a[i].Y) != math.Float32bits(b[i].Y) ||
				math.Float32bits(a[i].Z) != math.Float32bits(b[i].Z) {
				t.Fatalf("%s: particle %d mismatch: %+v vs %+v", label, i, a[i], b[i])
			}
		}
	}

	assertPosIdentical("fresh vs rewind(3s->2s)", pos1, pos2)
	assertPosIdentical("fresh vs incremental(0.5/1/1.5/2s)", pos1, pos3)

	if hash1 != hash2 {
		t.Fatalf("pixel hash mismatch: fresh=%x vs rewind=%x", hash1, hash2)
	}
	if hash1 != hash3 {
		t.Fatalf("pixel hash mismatch: fresh=%x vs incremental=%x", hash1, hash3)
	}

	// Repeated SimulateTo(2s) must be a no-op (revision unchanged), and SimulateTo(0) restores exact rest state.
	rev := b1.Cloths["sheet"].Revision()
	b1.SimulateTo(2 * time.Second)
	if b1.Cloths["sheet"].Revision() != rev {
		t.Fatalf("repeated SimulateTo(2s) bumped revision %d -> %d", rev, b1.Cloths["sheet"].Revision())
	}
	b1.SimulateTo(0)
	if b1.Cloths["sheet"].Steps() != 0 {
		t.Fatalf("Steps after SimulateTo(0) = %d, want 0", b1.Cloths["sheet"].Steps())
	}
	for i, p := range b1.Cloths["sheet"].SoftWorld.Particles {
		if !(math.Abs(float64(p.Pos.Y-1.3)) <= 1e-6) {
			t.Fatalf("particle %d after SimulateTo(0) Y = %v, want 1.3", i, p.Pos.Y)
		}
	}
}

func TestCloth3DStaticCollidersCSGAndLayers(t *testing.T) {
	layers := sceneformat.MustPhysicsLayerTable([]sceneformat.PhysicsLayerDef{
		{Name: "solid", Bit: 0},
		{Name: "ghost", Bit: 1},
		{Name: "cloth", Bit: 2},
	})

	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "ClothColliders",
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{
					ID: "static_implicit",
					Components: map[string]any{
						"collider3d": map[string]any{"shape": "box", "width": 2.0, "height": 0.2, "depth": 2.0, "layer": "solid"},
					},
				},
				{
					ID: "static_explicit",
					X:  3.0,
					Y:  0.5,
					Components: map[string]any{
						"body3d":     map[string]any{"kind": "static"},
						"collider3d": map[string]any{"shape": "sphere", "radius": 0.25, "layer": "solid"},
					},
				},
				{
					ID: "dynamic_ignored",
					Y:  0.8,
					Components: map[string]any{
						"body3d":     map[string]any{"kind": "dynamic", "mass": 1.0},
						"collider3d": map[string]any{"shape": "box", "width": 1.0, "height": 1.0, "depth": 1.0},
					},
				},
				{
					ID: "kinematic_ignored",
					Y:  0.8,
					Components: map[string]any{
						"body3d":     map[string]any{"kind": "kinematic"},
						"collider3d": map[string]any{"shape": "sphere", "radius": 0.5},
					},
				},
				{
					ID: "trigger_ignored",
					Y:  0.8,
					Components: map[string]any{
						"collider3d": map[string]any{"shape": "box", "width": 1.0, "height": 1.0, "depth": 1.0, "isTrigger": true},
					},
				},
				{
					ID: "csg_table",
					Y:  0.5,
					CSG: &sceneformat.CSGDoc{
						Shape:     "box",
						Size:      [3]float32{1.0, 0.2, 1.0},
						Collision: true,
					},
				},
				{
					ID: "sheet",
					Y:  1.0,
					Components: map[string]any{
						sceneformat.Cloth3DComponentName: map[string]any{
							"width":  1.2,
							"height": 1.2,
							"cols":   8,
							"rows":   8,
							"layer":  "cloth",
							"mask":   []string{"solid"},
						},
					},
				},
			},
		}},
	}

	built, err := scenemodel.BuildWith(doc, scene3d.NewScene().Root(), nil, scenemodel.BuildOptions{
		PhysicsLayers: layers,
	})
	if err != nil {
		t.Fatalf("BuildWith: %v", err)
	}
	cloth := built.Cloths["sheet"]
	if cloth == nil {
		t.Fatal("missing cloth")
	}

	// Only the two static non-trigger collider3d objects should be in World.Bodies().
	bodies := cloth.SoftWorld.World.Bodies()
	if len(bodies) != 2 {
		t.Fatalf("World.Bodies() count = %d, want 2 (only static non-trigger colliders)", len(bodies))
	}
	for _, b := range bodies {
		if b.Tag != "static_implicit" && b.Tag != "static_explicit" {
			t.Errorf("unexpected body in cloth SoftWorld.World: %q", b.Tag)
		}
	}
	// CSG collider must also be registered in cloth.SoftWorld.World.
	if len(built.CSGColliders) != 1 || built.CSGColliders["csg_table"] == nil {
		t.Fatalf("CSGColliders = %v, want csg_table", built.CSGColliders)
	}
	if len(cloth.SoftWorld.World.TriMeshes()) != 1 {
		t.Fatalf("cloth SoftWorld.World TriMeshes = %d, want 1 (csg_table)", len(cloth.SoftWorld.World.TriMeshes()))
	}

	// Verify layer/mask bits resolved on cloth particles.
	wantLayer := physics3d.LayerBit(2)
	wantMask := physics3d.LayerBit(0)
	if p0 := cloth.SoftWorld.Particles[0]; p0.Layer != wantLayer || p0.Mask != wantMask {
		t.Fatalf("particle layer/mask = (%d, %d), want (%d, %d)", p0.Layer, p0.Mask, wantLayer, wantMask)
	}

	// Simulate and verify cloth lands on CSG table (top surface y = 0.6).
	built.SimulateTo(1 * time.Second)
	center := cloth.SoftWorld.Particles[cloth.Grid.Index(4, 4)].Pos
	if !(center.Y >= 0.55) || !(center.Y <= 0.75) {
		t.Fatalf("cloth center Y = %v after draping onto CSG table at y=0.6", center.Y)
	}
}

func TestCloth3DZeroOverheadWhenAbsent(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "NoCloth",
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{ID: "cam", Y: 2, PosZ: 4, RotX: -0.4, Camera: &sceneformat.Camera3DDoc{FOV: sceneformat.Float32(45), Current: true}},
				{ID: "sun", Y: 4, RotX: -0.9, RotY: 0.4, Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Shadows: true}},
				{ID: "box", Y: 0.5, Mesh: sceneformat.MeshBox},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if built.Cloths != nil || built.ClothList != nil {
		t.Fatalf("scene without cloth3d allocated Cloths=%v ClothList=%v, want nil", built.Cloths, built.ClothList)
	}
	if allocs := testing.AllocsPerRun(20, func() { built.SimulateTo(time.Second) }); allocs != 0 {
		t.Fatalf("SimulateTo on scene without cloth allocated %v times, want 0", allocs)
	}

	cam, ok := built.ActiveCamera(96.0 / 64.0)
	if !ok {
		t.Fatal("ActiveCamera returned none")
	}
	before := renderSceneWithCamera(t, built, 96, 64, cam)
	built.SimulateTo(2 * time.Second)
	after := renderSceneWithCamera(t, built, 96, 64, cam)
	if !bytes.Equal(before.Pix, after.Pix) {
		t.Fatal("scene without cloth3d changed pixels after SimulateTo")
	}
}

func TestCloth3DZeroFrictionAndBendComplianceHonored(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{{
				ID: "s",
				Components: map[string]any{
					sceneformat.Cloth3DComponentName: map[string]any{
						"cols":           2,
						"rows":           2,
						"friction":       0.0,
						"bendCompliance": 0.0,
					},
				},
			}},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cloth := built.Cloths["s"]
	for i, p := range cloth.SoftWorld.Particles {
		if p.Friction != 0 {
			t.Fatalf("particle %d friction = %v, want 0", i, p.Friction)
		}
	}
	if len(cloth.SoftWorld.Bendings) == 0 {
		t.Fatal("expected bending constraints when disableBending is false")
	}
	for i, bc := range cloth.SoftWorld.Bendings {
		if bc.Compliance != 0 {
			t.Fatalf("bending %d compliance = %v, want 0", i, bc.Compliance)
		}
	}

	// Verify cloth bounds update in Built.WorldBounds after SimulateTo.
	b0, ok := built.WorldBounds()
	if !ok {
		t.Fatal("WorldBounds returned false")
	}
	built.SimulateTo(500 * time.Millisecond)
	b1, ok := built.WorldBounds()
	if !ok {
		t.Fatal("WorldBounds after SimulateTo returned false")
	}
	if !(b1.Min.Y < b0.Min.Y-0.5) {
		t.Fatalf("WorldBounds did not move down after unpinned fall: before=%+v after=%+v", b0, b1)
	}
	_ = math3d.Vec3Zero()
}

func TestClothSelfContactSeek(t *testing.T) {
	for _, mode := range []string{"selfContact", "sweptSelfContact", "meshSelfContact"} {
		t.Run(mode, func(t *testing.T) {
			testClothContactSeek(t, mode)
		})
	}
}

func testClothContactSeek(t *testing.T, mode string) {
	doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "sheet", Components: map[string]any{sceneformat.Cloth3DComponentName: map[string]any{"cols": 4, "rows": 4, mode: true}}}}}}}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	c := built.Cloths["sheet"]
	if c.SoftWorld.SelfContact != (mode == "selfContact") || c.SoftWorld.SweptSelfContact != (mode != "selfContact") || (len(c.SoftWorld.ContactTriangles) == 32) != (mode == "meshSelfContact") {
		t.Fatal("unexpected contact mode")
	}
	c.SimulateTo(time.Second / 4)
	want := append([]physics3d.Particle(nil), c.SoftWorld.Particles...)
	c.SimulateTo(time.Second / 2)
	c.SimulateTo(time.Second / 4)
	for i, p := range c.SoftWorld.Particles {
		if p != want[i] {
			t.Fatalf("rewind mismatch at particle %d", i)
		}
	}
	c.Reset()
	if c.Steps() != 0 {
		t.Fatal("reset retained steps")
	}
}

func TestCloth3DContactGroup(t *testing.T) {
	const source = `version: 4
layers:
  - name: main
    objects:
      - id: floor
        components:
          cloth3d: {contactGroup: fabric, width: 4, height: 4, rows: 1, cols: 1, pins: [top, bottom], rate: 30, substeps: 3, iterations: 2, friction: 0.7}
      - id: falling
        "y": 0.4
        components:
          cloth3d: {contactGroup: fabric, width: 1, height: 1, rows: 2, cols: 2, rate: 60, substeps: 1, iterations: 5, friction: 0, wind: [0.3, 0, 0]}
      - id: separate
        "y": 0.4
        components:
          cloth3d: {contactGroup: other, width: 1, height: 1, rows: 2, cols: 2}
      - id: isolated
        "y": 0.4
        components:
          cloth3d: {width: 1, height: 1, rows: 2, cols: 2}
`
	doc, err := sceneformat.ParseWith([]byte(source), sceneformat.ParseOptions{Components: sceneformat.PhysicsComponentRegistry()})
	if err != nil {
		t.Fatal(err)
	}
	b, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	floor, fall := b.Cloths["floor"], b.Cloths["falling"]
	sw := floor.SoftWorld
	if sw != fall.SoftWorld || sw.Substeps != 3 || sw.Iterations != 5 || floor.Rate != 60 || fall.Rate != 60 || len(sw.ContactTriangles) != 10 {
		t.Fatal("incorrect shared solver settings")
	}
	if sw.Particles[0].Friction != .7 || sw.Particles[fall.Grid.Index(0, 0)].Friction != 0 {
		t.Fatal("friction leaked between sheets")
	}
	const at = 400 * time.Millisecond
	fall.SimulateTo(at)
	if floor.Steps() != 24 || fall.Steps() != 24 || floor.Revision() != 1 || fall.Revision() != 1 || b.Cloths["separate"].Steps() != 0 {
		t.Fatal("direct seek did not isolate the group")
	}
	want := append([]physics3d.Particle(nil), sw.Particles...)
	tip := fall.Grid.Index(1, 1)
	if !(want[tip].Pos.X > 0) || !(want[tip].Pos.Y >= 0) || !(want[tip].Pos.Y <= .01) || want[0].Pos.Y != 0 {
		t.Fatalf("falling sheet missed pinned floor: %+v", want[tip])
	}
	if p := fall.Drawable.Parts[0].Mesh.Positions[4]; !(math.Abs(float64(p.Y+.4-want[tip].Pos.Y)) <= 1e-6) {
		t.Fatal("mesh not in local coordinates")
	}
	b.SimulateTo(at)
	if floor.Revision() != 1 || fall.Revision() != 1 {
		t.Fatal("group stepped twice")
	}
	for _, name := range []string{"separate", "isolated"} {
		c := b.Cloths[name]
		if c.SoftWorld == sw || !(c.SoftWorld.Particles[c.Grid.Index(1, 1)].Pos.Y < 0) {
			t.Fatal("unrelated sheet collided", name)
		}
	}
	floor.Reset()
	if fall.Steps() != 0 || sw.Particles[tip].Pos.Y != .4 {
		t.Fatal("group did not reset")
	}
	b.SimulateTo(at)
	for i, p := range sw.Particles {
		if p != want[i] {
			t.Fatalf("replaying changed particle %d", i)
		}
	}
	floor.Reset()
	for _, i := range floor.Grid.Particles {
		sw.Particles[i].Layer = 1
	}
	for _, i := range fall.Grid.Particles {
		sw.Particles[i].Mask = 2
	}
	fall.SimulateTo(at)
	if !(sw.Particles[tip].Pos.Y < 0) {
		t.Fatal("masked contact blocked the falling sheet")
	}
}

func buildClothYAML(t *testing.T, source string) *scenemodel.Built {
	t.Helper()
	doc, err := sceneformat.ParseWith([]byte(source), sceneformat.ParseOptions{Components: sceneformat.PhysicsComponentRegistry()})
	if err != nil {
		t.Fatal(err)
	}
	b, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// clothTravel seeks b from `from` to `to` in 0.1 s samples and returns the mean distance the cloth's particles travelled.
func clothTravel(b *scenemodel.Built, c *scenemodel.Cloth, from, to time.Duration) float64 {
	b.SimulateTo(from)
	prev := make([]physics3d.Vec3, len(c.Grid.Particles))
	for i, pi := range c.Grid.Particles {
		prev[i] = c.SoftWorld.Particles[pi].Pos
	}
	var sum float64
	for at := from + 100*time.Millisecond; at <= to; at += 100 * time.Millisecond {
		b.SimulateTo(at)
		for i, pi := range c.Grid.Particles {
			p := c.SoftWorld.Particles[pi].Pos
			sum += float64(p.Dist(prev[i]))
			prev[i] = p
		}
	}
	return sum / float64(len(prev))
}

func TestCloth3DAerodynamicWindKeepsFlagMovingAndIsSeeded(t *testing.T) {
	flag := func(extra string) string {
		return `version: 4
layers:
  - name: main
    objects:
      - id: flag
        "y": 2
        rotX: 1.5707964
        components:
          cloth3d: {width: 1.5, height: 1, cols: 12, rows: 8, mass: 0.3, bendCompliance: 5, pins: [left], wind: [6, 0, 0]` + extra + `}
`
	}
	const gusty = ", drag: 1, turbulence: 1.5, turbulenceFrequency: 1.5, seed: 3"
	aero := buildClothYAML(t, flag(gusty))
	fc := aero.Cloths["flag"]
	if len(fc.SoftWorld.AeroSurfaces) != 1 || fc.SoftWorld.Wind != (physics3d.Vec3{}) || len(fc.SoftWorld.AeroSurfaces[0].Triangles) != 2*12*8 {
		t.Fatalf("aerodynamic flag world: wind %+v, surfaces %d", fc.SoftWorld.Wind, len(fc.SoftWorld.AeroSurfaces))
	}
	moving := clothTravel(aero, fc, 9*time.Second, 10*time.Second)
	t.Logf("mean particle travel over 9-10 s with drag and turbulence: %.4f m", moving)
	if !(moving >= 0.2) {
		t.Fatalf("aerodynamic flag travelled %.4f m in its tenth second, want it still moving", moving)
	}

	positions := func(c *scenemodel.Cloth) []physics3d.Vec3 {
		out := make([]physics3d.Vec3, len(c.Grid.Particles))
		for i, pi := range c.Grid.Particles {
			out[i] = c.SoftWorld.Particles[pi].Pos
		}
		return out
	}
	// Seeking back resets the gust clock with the particles, so a rewound run matches a fresh one.
	aero.SimulateTo(3 * time.Second)
	again := buildClothYAML(t, flag(gusty))
	again.SimulateTo(3 * time.Second)
	if !slices.Equal(positions(fc), positions(again.Cloths["flag"])) {
		t.Fatal("same seed: rewound run differs from a fresh run")
	}
	other := buildClothYAML(t, flag(strings.Replace(gusty, "seed: 3", "seed: 4", 1)))
	other.SimulateTo(3 * time.Second)
	if slices.Equal(positions(fc), positions(other.Cloths["flag"])) {
		t.Fatal("a different seed produced the same motion")
	}
}

func TestCloth3DDragDependsOnOrientation(t *testing.T) {
	// A curtain hanging in the XY plane faces wind along Z and is edge-on to wind along X.
	curtain := func(wind string) *scenemodel.Built {
		return buildClothYAML(t, `version: 4
layers:
  - name: main
    objects:
      - id: curtain
        "y": 2
        rotX: 1.5707964
        components:
          cloth3d: {width: 1, height: 1, cols: 8, rows: 8, mass: 0.4, pins: [top], drag: 1.2, wind: `+wind+`}
`)
	}
	deflection := func(b *scenemodel.Built) float32 {
		c := b.Cloths["curtain"]
		i := c.Grid.Index(c.Grid.Cols/2, c.Grid.Rows)
		rest := c.SoftWorld.Particles[i].Pos
		b.SimulateTo(time.Second)
		return c.SoftWorld.Particles[i].Pos.Sub(rest).Len()
	}
	facing := deflection(curtain("[0, 0, 5]"))
	edgeOn := deflection(curtain("[5, 0, 0]"))
	t.Logf("bottom-center deflection after 1 s: facing %.4f m, edge-on %.4f m", facing, edgeOn)
	if !(facing >= 0.2) || !(edgeOn <= facing/4) {
		t.Fatalf("deflection facing %.4f m, edge-on %.4f m: want the facing curtain pushed much further", facing, edgeOn)
	}
}

func TestCloth3DPerSheetDamping(t *testing.T) {
	const source = `version: 4
layers:
  - name: main
    objects:
      - id: pennant
        "y": 2
        components:
          cloth3d: {width: 1, height: 1, cols: 6, rows: 6, pins: [top]}
      - id: tapestry
        "y": 2
        x: 3
        components:
          cloth3d: {width: 1, height: 1, cols: 6, rows: 6, pins: [top], damping: 4}
      - id: groupLight
        "y": 2
        x: 6
        components:
          cloth3d: {width: 1, height: 1, cols: 6, rows: 6, pins: [top], contactGroup: g}
      - id: groupHeavy
        "y": 2
        x: 9
        components:
          cloth3d: {width: 1, height: 1, cols: 6, rows: 6, pins: [top], contactGroup: g, damping: 4}
`
	b := buildClothYAML(t, source)
	if sw := b.Cloths["pennant"].SoftWorld; sw.Damping != sceneformat.DefaultCloth3DDamping || sw.AeroSurfaces != nil {
		t.Fatalf("default sheet: Damping %v, AeroSurfaces %v", sw.Damping, sw.AeroSurfaces)
	}
	if b.Cloths["tapestry"].SoftWorld.Damping != 4 {
		t.Fatalf("tapestry world damping %v, want 4", b.Cloths["tapestry"].SoftWorld.Damping)
	}
	light, heavy := b.Cloths["groupLight"], b.Cloths["groupHeavy"]
	if gw := light.SoftWorld; gw != heavy.SoftWorld || gw.Damping != 0 || gw.Particles[light.Grid.Particles[0]].Damping != sceneformat.DefaultCloth3DDamping || gw.Particles[heavy.Grid.Particles[0]].Damping != 4 {
		t.Fatal("grouped sheets did not keep their own damping")
	}

	speed := func(c *scenemodel.Cloth) float64 {
		var sum float64
		for _, pi := range c.Grid.Particles {
			sum += float64(c.SoftWorld.Particles[pi].Vel.Len())
		}
		return sum / float64(len(c.Grid.Particles))
	}
	b.SimulateTo(2500 * time.Millisecond)
	for _, pair := range [][2]string{{"pennant", "tapestry"}, {"groupLight", "groupHeavy"}} {
		lo, hi := speed(b.Cloths[pair[0]]), speed(b.Cloths[pair[1]])
		t.Logf("mean speed at 2.5 s: %s %.4f m/s, %s %.4f m/s", pair[0], lo, pair[1], hi)
		if !(hi < lo/3) {
			t.Fatalf("%s (damping 4) mean speed %.4f m/s is not well below %s (default) %.4f m/s", pair[1], hi, pair[0], lo)
		}
	}
}

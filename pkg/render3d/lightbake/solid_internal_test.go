package lightbake

import (
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

// glassBeforeStripes is a mesh of clear double-sided glass before a backdrop that is red on the left and blue on the right.
func glassBeforeStripes(mesh render3d.Mesh, edit func(*Material)) *Scene {
	half := func(x float32, c math3d.Vec3) StaticMesh {
		return StaticMesh{Object: "backdrop", Mesh: cameraQuad(2), World: math3d.Translate(math3d.Vec3{X: x, Z: -3}), Material: Material{Emissive: c}}
	}
	glass := Material{BaseColor: math3d.Vec3One(), Transmission: 1, IOR: 1.5, DoubleSided: true, AttenuationDistance: 1, AttenuationColor: math3d.Vec3{X: 0.9, Y: 0.9, Z: 0.9}}
	if edit != nil {
		edit(&glass)
	}
	return &Scene{Meshes: []StaticMesh{half(-2, math3d.Vec3{X: 1}), half(2, math3d.Vec3{Z: 1}), {Object: "glass", Mesh: mesh, World: math3d.Mat4Identity(), Material: glass}}}
}

// TestClosedDoubleSidedGlassRefracts checks that a closed double-sided ball renders as a single-sided one does, on the CPU and through ray queries, and that open and thin-walled ones keep their thin walls.
func TestClosedDoubleSidedGlassRefracts(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	const w, h = 40, 20
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 3}, 1, 2, 0.1, 20)
	ball := unitSphere(t)
	open := ball
	open.Indices = ball.Indices[:len(ball.Indices)-3]
	for name, set := range map[string]func(*CameraRenderOptions){
		"CPU":      func(*CameraRenderOptions) {},
		"RayQuery": func(o *CameraRenderOptions) { o.GPUDevice, o.GPUWaiter = sr.Device(), sr },
		"unculled": func(o *CameraRenderOptions) { o.IgnoreCulling = true },
		"shadows":  func(o *CameraRenderOptions) { o.TransmissiveShadows = true },
	} {
		t.Run(name, func(t *testing.T) {
			render := func(s *Scene) *CameraImage {
				t.Helper()
				o := CameraRenderOptions{Width: w, Height: h, Samples: 8, Bounces: 4, Seed: 2}
				set(&o)
				img, err := renderSceneCamera(s, cam, o)
				if err != nil {
					t.Fatal(err)
				}
				return img
			}
			// The left half of a solid ball shows the blue right half of the backdrop.
			refracts := func(img *CameraImage) bool {
				s, _, _ := cam.WorldToScreen(math3d.Vec3{X: -0.2}, w, h)
				c := img.At(int(s.X), int(s.Y))
				return c.Z > 2*c.X
			}
			want := render(glassBeforeStripes(ball, func(m *Material) { m.DoubleSided = false }))
			if !refracts(want) {
				t.Fatal("a single-sided ball does not refract")
			}
			scene := glassBeforeStripes(ball, nil)
			if got := render(scene); !slices.Equal(got.Pix, want.Pix) {
				t.Error("a closed double-sided ball renders unlike a single-sided one")
			}
			if !scene.Meshes[2].Material.DoubleSided {
				t.Error("rendering changed the material of the scene")
			}
			// Thin-walled ones have no inside, so every crossing bends light as it does into glass and none back out.
			for name, thin := range map[string]*Scene{
				"a thin-walled ball": glassBeforeStripes(ball, func(m *Material) { m.ThinWalled = true }),
				"a ball with a hole": glassBeforeStripes(open, nil),
			} {
				if thin.solidGlass() != thin {
					t.Errorf("%s bounds a solid", name)
				}
				if slices.Equal(render(thin).Pix, want.Pix) {
					t.Errorf("%s renders like a solid one", name)
				}
			}
		})
	}
}

func TestBoundsSolid(t *testing.T) {
	join := func(meshes ...render3d.Mesh) render3d.Mesh {
		var out render3d.Mesh
		for _, m := range meshes {
			base := uint32(len(out.Positions))
			out.Positions = append(out.Positions, m.Positions...)
			out.Normals = append(out.Normals, m.Normals...)
			for _, i := range m.Indices {
				out.Indices = append(out.Indices, base+i)
			}
		}
		return out
	}
	turned := func(m render3d.Mesh) render3d.Mesh {
		m.Indices = slices.Clone(m.Indices)
		for i := 0; i < len(m.Indices); i += 3 {
			m.Indices[i], m.Indices[i+1] = m.Indices[i+1], m.Indices[i]
		}
		return m
	}
	moved := func(m render3d.Mesh, scale float32, by math3d.Vec3) render3d.Mesh {
		m.Positions = slices.Clone(m.Positions)
		for i, p := range m.Positions {
			m.Positions[i] = p.Scale(scale).Add(by)
		}
		return m
	}
	box := makeBoxMesh(1, 1, 1)
	holed := box
	holed.Indices = box.Indices[3:]
	pane := makeBoxMesh(1, 1, 0.001)
	sheet := cameraQuad(1)
	type testCase struct {
		mesh render3d.Mesh
		want bool
	}
	cases := map[string]testCase{
		"box": {box, true}, "box with a hole": {holed, false}, "box inside out": {turned(box), false},
		"thin pane": {pane, true}, "sheet": {sheet, false}, "sheet back to back": {join(sheet, turned(sheet)), false},
		"two boxes sharing a face": {join(box, moved(box, 1, math3d.Vec3{X: 1})), true},
		"box around a bubble":      {join(moved(box, 3, math3d.Vec3{}), turned(box)), true},
		"box and a sheet":          {join(box, sheet), false},
		"far away":                 {moved(box, 1, math3d.Vec3{X: 500, Y: -80}), true},
		"tiny":                     {moved(unitSphere(t), 1e-4, math3d.Vec3{}), true},
		"no triangles":             {render3d.Mesh{}, false},
	}
	for name, want := range map[string]bool{"box": true, "sphere": true, "cylinder": true, "capsule": true, "plane": false} {
		m, err := scenemodel.PrimitiveMesh(name)
		if err != nil {
			t.Fatal(err)
		}
		cases["primitive "+name] = testCase{m, want}
	}
	for name, tc := range cases {
		if got := boundsSolid(false, &tc.mesh); got != tc.want {
			t.Errorf("%s: boundsSolid = %v, want %v", name, got, tc.want)
		}
	}
	// A skin can turn the posed vertices inside out.
	if inside := turned(box); !boundsSolid(true, &inside) || boundsSolid(true, &box) {
		t.Error("a mirrored box is not taken for one with its fronts turned inward")
	}
}

// TestSolidGlassOfSeveralMaterials checks that glass closed by the faces of other materials, such as a label, is solid, once per instance, and that glass beside another object or in an open mesh is not.
func TestSolidGlassOfSeveralMaterials(t *testing.T) {
	ball := unitSphere(t)
	glass, label := ball, ball
	cut := len(ball.Indices) / 6 * 3
	glass.Indices, label.Indices = ball.Indices[:cut], ball.Indices[cut:]
	bottle, stamp := new(scenemodel.Drawable), new(scenemodel.Drawable)
	clear := Material{Transmission: 1, IOR: 1.5, DoubleSided: true}
	at := math3d.Translate(math3d.Vec3{X: 3})
	of := func(m render3d.Mesh, mat Material, owner *scenemodel.Drawable, part int, world math3d.Mat4) StaticMesh {
		return StaticMesh{Mesh: m, World: world, Material: mat, source: meshSource{owner: owner, part: part}}
	}
	here := math3d.Mat4Identity()
	for name, tc := range map[string]struct {
		meshes []StaticMesh
		want   bool
	}{
		"label":            {[]StaticMesh{of(glass, clear, bottle, 0, here), of(label, Material{}, bottle, 1, here)}, true},
		"label, instanced": {[]StaticMesh{of(glass, clear, bottle, 0, here), of(glass, clear, bottle, 0, at), of(label, Material{}, bottle, 1, here), of(label, Material{}, bottle, 1, at)}, true},
		"other object":     {[]StaticMesh{of(glass, clear, bottle, 0, here), of(label, Material{}, stamp, 0, here)}, false},
		"hole":             {[]StaticMesh{of(glass, clear, bottle, 0, here), of(func() render3d.Mesh { m := label; m.Indices = m.Indices[3:]; return m }(), Material{}, bottle, 1, here)}, false},
	} {
		for i, m := range (&Scene{Meshes: tc.meshes}).solidGlass().Meshes {
			if m.Material.Transmission > 0 {
				if m.Material.DoubleSided == tc.want {
					t.Errorf("%s: mesh %d is solid: %v, want %v", name, i, !m.Material.DoubleSided, tc.want)
				}
			}
		}
	}
}

// TestThinWalledFromVolume checks that a volume without a thickness is what makes a part thin-walled, not the lack of a volume.
func TestThinWalledFromVolume(t *testing.T) {
	for _, tc := range []struct {
		volume scenemodel.MaterialVolume
		want   bool
	}{
		{scenemodel.MaterialVolume{}, false},
		{scenemodel.MaterialVolume{AttenuationDistance: float32(math.Inf(1))}, true},
		{scenemodel.MaterialVolume{AttenuationDistance: 2, ThicknessFactor: 0.1}, false},
	} {
		if got := partMaterial(&scenemodel.Part{Material: scenemodel.Material{Transmission: 1, DoubleSided: true, Volume: tc.volume}}).ThinWalled; got != tc.want {
			t.Errorf("volume %+v: ThinWalled = %v, want %v", tc.volume, got, tc.want)
		}
	}
}

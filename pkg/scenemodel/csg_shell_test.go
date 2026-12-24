package scenemodel_test

import (
	"errors"
	"image"
	"math"
	"reflect"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d/csg"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// csgShellSceneYAML is issue #3210's repro: a cup that is one shelled cylinder open at the top, and a crate whose walls are one shelled box with a cutaway showing them.
const csgShellSceneYAML = `version: 4
name: Shell
layers:
  - name: level
    objects:
      - id: floor
        scaleX: 6
        scaleZ: 6
        mesh: plane
        material: materials/plaster.material.yaml
      - id: cup
        "y": 0.5
        material: materials/inner.material.yaml
        csg:
          shape: cylinder
          radius: 0.5
          height: 1
          segments: 48
          collision: true
          shell: {thickness: 0.05, open: [top]}
      - id: crate
        x: 1.5
        "y": 0.5
        material: materials/trim.material.yaml
        csg: {}
        children:
          - id: crate-walls
            csg: {shape: box, size: [1, 1, 1], shell: {thickness: 0.08}}
          - id: crate-cutaway
            csg: {shape: box, size: [0.6, 0.6, 1], op: subtract}
            x: 0.3
            "y": 0.3
            posZ: 0.3
`

func buildCSGShellScene(t *testing.T) *scenemodel.Built {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(csgShellSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), csgTestAssets())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

func TestCSGShellBuildsTheCsgPackageShell(t *testing.T) {
	scenemodel.ClearCSGCache()
	for _, tc := range []struct {
		shape string
		want  func() (*csg.Solid, error)
		th    float32
		top   bool
	}{
		{"{shape: cylinder, radius: 0.5, height: 1, segments: 48, shell: {thickness: 0.05, open: [top]}}", func() (*csg.Solid, error) { return csg.Cylinder(0.5, 1, 48) }, 0.05, true},
		{"{shape: box, size: [1, 1, 1], shell: {thickness: 0.08}}", func() (*csg.Solid, error) { return csg.Box(math3d.Vec3{X: 1, Y: 1, Z: 1}) }, 0.08, false},
		{"{shape: cone, radius: 1, topRadius: 0.5, height: 2, shell: {thickness: 0.1, open: [top]}}", func() (*csg.Solid, error) { return csg.CylinderCone(1, 0.5, 2, 0) }, 0.1, true},
		{"{shape: sphere, radius: 0.5, shell: {thickness: 0.05}}", func() (*csg.Solid, error) { return csg.Sphere(0.5, 0, 0) }, 0.05, false},
	} {
		solid, err := tc.want()
		if err != nil {
			t.Fatal(err)
		}
		// The scene stores the thickness as a float32, which the builder widens.
		shell, err := solid.ConvexShell(float64(tc.th), tc.top, false)
		if err != nil {
			t.Fatal(err)
		}
		want := shell.ToMesh().Mesh
		got := buildCSGShape(t, tc.shape)
		if !reflect.DeepEqual(got.Positions, want.Positions) || !reflect.DeepEqual(got.Indices, want.Indices) {
			t.Errorf("%s mesh differs from csg's ConvexShell", tc.shape)
		}
		if !(math.Abs(meshVolume(got)-shell.Volume()) <= 1e-4) || !(meshVolume(got) < solid.Volume()-1e-4) {
			t.Errorf("%s volume %v, want the shell's %v, below the solid's %v", tc.shape, meshVolume(got), shell.Volume(), solid.Volume())
		}
	}
}

func meshVolume(m render3d.Mesh) float64 {
	var v float64
	for i := 0; i+2 < len(m.Indices); i += 3 {
		a, b, c := m.Positions[m.Indices[i]], m.Positions[m.Indices[i+1]], m.Positions[m.Indices[i+2]]
		v += float64(a.Dot(b.Cross(c))) / 6
	}
	return v
}

func TestCSGShellColliderAndBakeAreHollow(t *testing.T) {
	scenemodel.ClearCSGCache()
	built := buildCSGShellScene(t)
	cylinder, err := csg.Cylinder(0.5, 1, 48)
	if err != nil {
		t.Fatal(err)
	}
	cup, err := cylinder.ConvexShell(float64(float32(0.05)), true, false)
	if err != nil {
		t.Fatal(err)
	}
	wantTris := len(cup.ToMesh().Mesh.Indices) / 3
	if col := built.CSGColliders["cup"]; col == nil || len(col.Triangles) != wantTris {
		t.Fatalf("cup collider = %v, want the hollow cup's %d triangles", col, wantTris)
	}

	doc, err := sceneformat.Parse([]byte(csgShellSceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	glb, tris, err := scenemodel.BakeCSG(doc, "cup", csgTestAssets())
	if err != nil {
		t.Fatalf("BakeCSG: %v", err)
	}
	if tris != wantTris {
		t.Fatalf("baked cup has %d triangles, want the hollow cup's %d", tris, wantTris)
	}
	if _, err := gltf.Load(glb, nil); err != nil {
		t.Fatalf("baked GLB does not parse: %v", err)
	}

	// The cutaway removes the crate's +X+Y quarter from z = -0.2 on: 0.5 x 0.5 x 0.7 of the box, of which 0.42 x 0.42 x 0.62 was already the cavity, so the rest of the 0.08 walls are left.
	glb, _, err = scenemodel.BakeCSG(doc, "crate", csgTestAssets())
	if err != nil {
		t.Fatalf("BakeCSG crate: %v", err)
	}
	loaded, err := gltf.Load(glb, nil)
	if err != nil {
		t.Fatal(err)
	}
	var vol float64
	for _, prim := range loaded.Meshes[0].Primitives {
		vol += meshVolume(render3d.Mesh{Positions: prim.Positions, Indices: prim.Indices})
	}
	want := (1 - 0.84*0.84*0.84) - (0.5*0.5*0.7 - 0.42*0.42*0.62)
	if !(math.Abs(vol-want) <= 1e-4) {
		t.Fatalf("crate volume = %v, want %v", vol, want)
	}
}

// TestCSGShellTooThickForAConeIsAFieldError covers a thickness only evaluation can find too large: a cone has no closed-form limit in Validate, so Build and BakeCSG report the empty inner solid at csg.shell.thickness.
func TestCSGShellTooThickForAConeIsAFieldError(t *testing.T) {
	doc, err := sceneformat.Parse([]byte("version: 4\nlayers: [{name: world, objects: [{id: o, csg: {op: union}, children: [{id: c, csg: {shape: cone, radius: 0.5, height: 1, shell: {thickness: 0.4}}}]}]}]\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := []string{"layers", "0", "objects", "0", "children", "0", "csg", "shell", "thickness"}
	check := func(t *testing.T, err error) {
		t.Helper()
		var fe *sceneformat.FieldError
		if !errors.As(err, &fe) {
			t.Fatalf("error = %v, want a *sceneformat.FieldError", err)
		}
		if !slices.Equal(fe.Path, want) {
			t.Errorf("FieldError.Path = %q, want %q", fe.Path, want)
		}
		if !errors.Is(err, csg.ErrShellTooThick) {
			t.Errorf("error = %v, want csg.ErrShellTooThick", err)
		}
	}
	scenemodel.ClearCSGCache()
	_, err = scenemodel.Build(doc, scene3d.NewNode("root"), csgTestAssets())
	check(t, err)
	scenemodel.ClearCSGCache()
	_, _, err = scenemodel.BakeCSG(doc, "o", csgTestAssets())
	check(t, err)
}

func TestCSGShellGoldenRender(t *testing.T) {
	built := buildCSGShellScene(t)
	for _, tc := range []struct {
		name     string
		eye, at  math3d.Vec3
		fovDeg   float32
		farPlane float32
	}{
		{"csg_shell_cup", math3d.Vec3{X: -0.9, Y: 2.4, Z: 1.2}, math3d.Vec3{X: 0, Y: 0.4, Z: 0}, 40, 20},
		{"csg_shell_crate", math3d.Vec3{X: 3.2, Y: 2.2, Z: 2.6}, math3d.Vec3{X: 1.5, Y: 0.5, Z: 0}, 40, 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sr := gpu.NewSoftwareRenderer(renderWidth, renderHeight, gpu.FormatDepth24Plus)
			t.Cleanup(sr.Close)
			dev := sr.Device()
			r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: tc.name})
			if err != nil {
				t.Fatalf("NewRenderer: %v", err)
			}
			t.Cleanup(func() { _ = r.Close() })
			cam := scene3d.NewPerspectiveCamera(tc.eye, math3d.DegToRad(tc.fovDeg), float32(renderWidth)/renderHeight, 0.1, tc.farPlane)
			cam.LookAt(tc.at, math3d.Vec3Up())
			lights := render3d.LightRig{
				Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.3, Y: 0.32, Z: 0.38}, Intensity: 1},
				Directional: []render3d.DirectionalLight{{
					Direction: math3d.Vec3{X: -0.4, Y: -0.8, Z: -0.45},
					Color:     math3d.Vec3{X: 1, Y: 0.96, Z: 0.9},
					Intensity: 3.0,
				}},
			}
			if _, err := r.Prepare(cam, lights); err != nil {
				t.Fatalf("Prepare: %v", err)
			}
			enc := dev.BeginEncoder()
			pass := enc.BeginRenderPass(gpu.RenderPassDesc{
				Label:            tc.name,
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(clearHex)}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
			})
			r.Draw(pass)
			pass.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			if err := sr.LastError(); err != nil {
				t.Fatalf("software renderer: %v", err)
			}
			src := sr.Image()
			img := image.NewRGBA(src.Bounds())
			copy(img.Pix, src.Pix)
			assertReference(t, gametest.GoldenPath("", tc.name), img)
		})
	}
}

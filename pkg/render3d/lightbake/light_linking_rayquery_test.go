package lightbake

import (
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// TestRayQueryLightMaskLightsOnlyItsLayers checks on every device that of two tiles side by side a light masked to the second one's layers leaves the first black, by light sampling and by sampled rays that reach the light, and lights the second as it does on the CPU.
func TestRayQueryLightMaskLightsOnlyItsLayers(t *testing.T) {
	const w, h = 16, 8
	devices := parityDevices(t)
	for name, light := range linkLights() {
		for matName, mat := range map[string]Material{"matte": matteWhite, "glossy": glossy()} {
			tile := func(x float32, layer uint32) StaticMesh {
				return StaticMesh{Object: "tile", Mesh: cameraQuad(0.5), World: math3d.Translate(math3d.Vec3{X: x}), Material: mat, Layer: layer}
			}
			light.LightMask = 4
			scene := &Scene{Meshes: []StaticMesh{tile(-0.5, 0), tile(0.5, 6)}, Lights: []StaticLight{light}}
			opts := CameraRenderOptions{Width: w, Height: h, Samples: 64, Bounces: 1, HardwareWholePaths: true}
			cpu := meanY(renderShape(t, scene, stripCamera(0, 1, 2, 1), opts))
			for device, use := range devices {
				o := opts
				use(&o)
				img := renderShape(t, scene, stripCamera(0, 1, 2, 1), o)
				if img.FallbackReason != "" {
					t.Fatalf("%s: falls back: %s", device, img.FallbackReason)
				}
				for i, c := range img.Pix {
					if i%w < w/2 && c != (math3d.Vec3{}) {
						t.Fatalf("%s, %s on %s: pixel %d of the masked tile is %v", device, name, matName, i, c)
					}
				}
				if got := meanY(img); !(math.Abs(got-cpu) <= 0.03*cpu) {
					t.Errorf("%s, %s on %s: the lit tile has mean radiance %v, want the CPU's %v", device, name, matName, got, cpu)
				}
			}
		}
	}
}

// TestRayQueryCameraLightMasks holds paths of several bounces, through glass and with many lights too, to the CPU tracer where lights leave out some of the surfaces they go by.
func TestRayQueryCameraLightMasks(t *testing.T) {
	blue := math3d.Vec3{X: 0.2, Y: 0.4, Z: 1}
	for _, c := range []struct {
		name string
		ball Material
		edit func(*Scene)
	}{
		{"ball_left_out", Material{BaseColor: math3d.Vec3One(), Metallic: 1, Roughness: 0.2}, func(s *Scene) {
			s.Meshes[2].Layer = 2
			s.Lights[1].LightMask, s.Lights[2].LightMask = 1, 1
		}},
		{"glass_and_walls_apart", Material{BaseColor: math3d.Vec3One(), Roughness: 0.05, Transmission: 1}, func(s *Scene) {
			s.Meshes[1].LightMask, s.Meshes[2].Layer = 12, 2
			s.Lights[0].LightMask, s.Lights[1].LightMask, s.Lights[2].LightMask = 3, 8, 6
			s.Lights[1].Radius = 0.3
		}},
		{"many_lights", Material{BaseColor: math3d.Vec3One(), Roughness: 0.5}, func(s *Scene) {
			s.Meshes[1].Layer, s.Meshes[2].Layer = 2, 4
			for i := range 12 {
				s.Lights = append(s.Lights, StaticLight{Kind: LightPoint, Position: math3d.Vec3{X: float32(i%4) - 1.5, Y: 2, Z: float32(i / 4)}, Color: blue, Intensity: 0.4, Radius: 0.1 * float32(i%2), LightMask: 1 << (i % 3)})
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			scene := cameraParityScene(t, c.ball)
			c.edit(scene)
			checkCameraParity(t, scene, nil)
		})
	}
}

// TestKeptCameraOnDeviceFollowsLightMasks checks that a kept scene renders what a fresh one does while the lights' masks come, change and go.
func TestKeptCameraOnDeviceFollowsLightMasks(t *testing.T) {
	built := texturedRow(t, 2, 6, 8)
	balls := 0
	for _, d := range built.Drawables {
		if balls++; balls == 1 {
			d.LightMask, d.ShadowMask = 2, 2
		}
	}
	cam := camerasAround(1)[0]
	for name, use := range parityDevices(t) {
		kept, err := PrepareCameraScene(built)
		if err != nil {
			t.Fatal(err)
		}
		opts := CameraRenderOptions{Width: 12, Height: 8, Samples: 2, Bounces: 2, Seed: 3, HardwareWholePaths: true}
		use(&opts)
		var last []math3d.Vec3
		for _, mask := range [][2]uint32{{3, 0}, {1, 0}, {2, 0}, {3, 0}, {2, 0}, {3, 1}, {1, 1}} {
			built.Lights = slices.Clone(built.Lights)
			l := *built.Lights[0]
			l.Doc.LightMask, l.Doc.ShadowMask = mask[0], mask[1]
			built.Lights[0] = &l
			if err := kept.Update(built); err != nil {
				t.Fatal(err)
			}
			got, err := kept.Render(cam, opts)
			if err != nil {
				t.Fatal(err)
			}
			want, err := RenderCamera(built, cam, opts)
			if err != nil {
				t.Fatal(err)
			}
			if got.FallbackReason != "" {
				t.Fatalf("%s: falls back: %s", name, got.FallbackReason)
			}
			if !slices.Equal(got.Pix, want.Pix) {
				t.Errorf("%s: with the light and shadow masks %d the kept scene renders other pixels than a fresh one", name, mask)
			}
			if slices.Equal(got.Pix, last) {
				t.Errorf("%s: light and shadow masks %d change nothing", name, mask)
			}
			last = got.Pix
		}
		kept.Close()
	}
}

// TestManyLightLayersStayOnTheCPU checks that a scene with more kinds of layers than a light has bits for falls back and says so.
func TestManyLightLayersStayOnTheCPU(t *testing.T) {
	for _, n := range []int{rqLightClasses, rqLightClasses + 1} {
		s := &Scene{Lights: []StaticLight{{LightMask: 1}}}
		for i := range n {
			s.Meshes = append(s.Meshes, StaticMesh{Layer: 1 << i})
		}
		k := newLightLinks(s)
		c := k.classes()
		if (c != nil) != (n <= rqLightClasses) {
			t.Errorf("%d layers: classes %v", n, c)
		}
		if c == nil {
			continue
		}
		if lit, blockers := c.light(k, 0); len(c.lit) != n || lit != 1 || blockers != 0 {
			t.Errorf("%d layers: %d classes, of which the light lights %b and %b block it", n, len(c.lit), lit, blockers)
		}
	}
}

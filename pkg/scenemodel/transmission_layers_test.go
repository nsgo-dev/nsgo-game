package scenemodel_test

import (
	"bytes"
	"image/color"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// passCounter is an encoder that remembers the labels of the passes begun on it.
type passCounter struct {
	*gpu.Encoder
	labels []string
}

func (c *passCounter) BeginRenderPass(desc gpu.RenderPassDesc) *gpu.RenderPass {
	c.labels = append(c.labels, desc.Label)
	return c.Encoder.BeginRenderPass(desc)
}

func (c *passCounter) count(label string) int {
	n := 0
	for _, l := range c.labels {
		if strings.HasPrefix(l, label) {
			n++
		}
	}
	return n
}

// buildGlassStack is objects, whose materials are clear or red glass, before a white wall.
func buildGlassStack(t *testing.T, objects ...sceneformat.ObjectDoc) (*scenemodel.Built, *scene3d.Camera) {
	t.Helper()
	glass := "type: material\nversion: 1\nroughness: 0\ntransmission: 1\nbaseColor: "
	fsys := fstest.MapFS{
		"materials/wall.material.yaml":  &fstest.MapFile{Data: []byte("type: material\nversion: 1\nunlit: true\nbaseColor: '#f0f0f0'\n")},
		"materials/clear.material.yaml": &fstest.MapFile{Data: []byte(glass + "'#ffffff'\n")},
		"materials/red.material.yaml":   &fstest.MapFile{Data: []byte(glass + "'#e01010'\n")},
	}
	for i := range objects {
		objects[i].Material = "materials/" + objects[i].Material + ".material.yaml"
	}
	scene := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "GlassStack",
		Environment: &sceneformat.EnvironmentDoc{
			Sky:              &sceneformat.SkyDoc{Kind: sceneformat.SkyColor, Color: "#f0f0f0"},
			AmbientIntensity: sceneformat.Float32(0),
			IBLIntensity:     sceneformat.Float32(0),
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: append([]sceneformat.ObjectDoc{
				{ID: "cam", PosZ: 8, Camera: &sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionPerspective, FOV: sceneformat.Float32(40), Current: true}},
				{ID: "wall", PosZ: -6, ScaleX: sceneformat.Float32(30), ScaleY: sceneformat.Float32(30), ScaleZ: sceneformat.Float32(0.1), Mesh: sceneformat.MeshBox, Material: "materials/wall.material.yaml"},
			}, objects...),
		}},
	}
	built, err := scenemodel.Build(scene, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cam, ok := built.ActiveCamera(1)
	if !ok {
		t.Fatal("ActiveCamera returned none")
	}
	return built, cam
}

func glassPane(id, material string, x, z float32) sceneformat.ObjectDoc {
	return sceneformat.ObjectDoc{ID: id, X: x, PosZ: z, ScaleX: sceneformat.Float32(1.5), ScaleY: sceneformat.Float32(1.5), ScaleZ: sceneformat.Float32(0.05), Mesh: sceneformat.MeshBox, Material: material}
}

// glassStackRoutes are the ways a frame gets drawn: into a texture that can be copied, into one that cannot, and by a caller's own pass after RecordTransmissionBackground.
var glassStackRoutes = []string{"texture", "swapchain", "own pass"}

// renderGlassStack draws built along route and returns the pixel in the middle and the passes it took.
func renderGlassStack(t *testing.T, built *scenemodel.Built, cam *scene3d.Camera, route string, samples int) (color.RGBA, *passCounter) {
	t.Helper()
	const w, h = 48, 48
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus, SampleCount: samples})
	defer sr.Close()
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus, SampleCount: samples})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()
	r.SetViewport(w, h)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	desc := gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	}
	var read *gpu.Texture
	if route == "texture" {
		rt, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{Label: "stack", Width: w, Height: h, ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus, SampleCount: samples})
		if err != nil {
			t.Fatalf("CreateRenderTarget: %v", err)
		}
		defer rt.Close()
		desc.ColorAttachments[0].Texture, desc.ColorAttachments[0].ResolveTarget, desc.DepthStencil.Texture = rt.Color, rt.Resolve, rt.Depth
		if read = rt.Color; rt.Resolve != nil {
			read = rt.Resolve
		}
	}
	enc := &passCounter{Encoder: dev.BeginEncoder()}
	if route == "own pass" {
		if err := r.RecordTransmissionBackground(enc, core.RGB(0x000000), nil); err != nil {
			t.Fatalf("RecordTransmissionBackground: %v", err)
		}
		pass := enc.BeginRenderPass(desc)
		r.DrawSky(pass)
		r.Draw(pass)
		pass.End()
	} else {
		r.RecordScene(enc, desc)
	}
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	if read == nil {
		return sr.Image().RGBAAt(w/2, h/2), enc
	}
	var px []byte
	dev.ReadTexture(read, gpu.TextureRegion{X: w / 2, Y: h / 2, Width: 1, Height: 1}, func(b []byte, err error) {
		if err != nil {
			t.Errorf("ReadTexture: %v", err)
		}
		px = bytes.Clone(b)
	})
	sr.WaitIdle()
	if len(px) < 4 {
		t.Fatalf("ReadTexture returned %d bytes", len(px))
	}
	return color.RGBA{R: px[0], G: px[1], B: px[2], A: px[3]}, enc
}

// TestTransmissionLayersShowGlassBehindGlass checks #5344: red glass in or behind clear glass shows through it, however the frame is drawn and whichever comes first in the scene.
func TestTransmissionLayersShowGlassBehindGlass(t *testing.T) {
	ball := sceneformat.ObjectDoc{ID: "ball", Mesh: sceneformat.MeshSphere, Material: "red"}
	box := sceneformat.ObjectDoc{ID: "box", ScaleX: sceneformat.Float32(2), ScaleY: sceneformat.Float32(2), ScaleZ: sceneformat.Float32(2), Mesh: sceneformat.MeshBox, Material: "clear"}
	// The middle of this box is farther than the ball's.
	deep := box
	deep.PosZ, deep.ScaleZ = -1, sceneformat.Float32(4)
	// Red glass poured into the deep box sticks out of its top.
	stream := sceneformat.ObjectDoc{ID: "stream", Y: 1.2, ScaleX: sceneformat.Float32(0.8), ScaleY: sceneformat.Float32(3), ScaleZ: sceneformat.Float32(0.8), Mesh: sceneformat.MeshBox, Material: "red"}
	for _, c := range []struct {
		name    string
		eye     math3d.Vec3
		objects []sceneformat.ObjectDoc
	}{
		{"ball in box", math3d.Vec3{Z: 8}, []sceneformat.ObjectDoc{ball, box}},
		{"ball in box, box first", math3d.Vec3{Z: 8}, []sceneformat.ObjectDoc{box, ball}},
		{"ball in the near end of a box", math3d.Vec3{Z: 8}, []sceneformat.ObjectDoc{deep, ball}},
		{"stream into a box", math3d.Vec3{Z: 8}, []sceneformat.ObjectDoc{deep, stream}},
		{"from above", math3d.Vec3{Y: 5, Z: 6}, []sceneformat.ObjectDoc{deep, ball}},
		{"from the side", math3d.Vec3{X: 6, Y: 1, Z: 5}, []sceneformat.ObjectDoc{box, ball}},
		{"panes", math3d.Vec3{Z: 8}, []sceneformat.ObjectDoc{glassPane("a", "red", 0, -1), glassPane("b", "clear", 0, 1)}},
		{"panes, near first", math3d.Vec3{Z: 8}, []sceneformat.ObjectDoc{glassPane("b", "clear", 0, 1), glassPane("a", "red", 0, -1)}},
	} {
		for _, route := range glassStackRoutes {
			for _, samples := range []int{1, 4} {
				built, cam := buildGlassStack(t, append([]sceneformat.ObjectDoc(nil), c.objects...)...)
				cam.Pos = c.eye
				cam.LookAt(math3d.Vec3{}, math3d.Vec3{Y: 1})
				got, passes := renderGlassStack(t, built, cam, route, samples)
				if got.R < 90 || int(got.R) < 2*int(got.G) || int(got.R) < 2*int(got.B) {
					t.Errorf("%s, %s, %d samples: %v in the middle, want the red glass; passes %q", c.name, route, samples, got, passes.labels)
				}
			}
		}
	}
}

// TestTransmissionLayersPasses checks that transmissive parts which do not overlap take the passes of a single one, and that many behind one another take a bounded number.
func TestTransmissionLayersPasses(t *testing.T) {
	single := []sceneformat.ObjectDoc{glassPane("a", "clear", 0, 0)}
	beside := []sceneformat.ObjectDoc{glassPane("a", "clear", 0, 0), glassPane("b", "red", 2, 0), glassPane("c", "red", -2, 1)}
	var many []sceneformat.ObjectDoc
	for i := range 9 {
		many = append(many, glassPane(string(rune('a'+i)), "clear", 0, float32(i)*0.3-2))
	}
	many[0].Material = "red"
	for _, route := range glassStackRoutes {
		passes := func(objects []sceneformat.ObjectDoc) *passCounter {
			built, cam := buildGlassStack(t, append([]sceneformat.ObjectDoc(nil), objects...)...)
			_, p := renderGlassStack(t, built, cam, route, 1)
			return p
		}
		one, several, stack := passes(single), passes(beside), passes(many)
		if len(one.labels) != len(several.labels) {
			t.Errorf("%s: panes side by side take the passes %q, one takes %q", route, several.labels, one.labels)
		}
		if n := stack.count("transmission.layer") + stack.count("transmissive"); n != 3 {
			t.Errorf("%s: nine panes behind one another take %d passes of layers, want 3: %q", route, n, stack.labels)
		}
	}
}

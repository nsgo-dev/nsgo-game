package scenemodel_test

import (
	"bytes"
	"image/color"
	"image/png"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

// streamedScene is a part with a color and a normal texture, and the same part drawn at two instances beside it.
func streamedScene(t *testing.T, albedo *scenemodel.Texture) *scenemodel.Built {
	t.Helper()
	built := makeEncodedTextureBuilt(t, albedo, nil,
		&scenemodel.Texture{Name: "normal", Image: solid(8, color.NRGBA{R: 160, G: 128, B: 230, A: 255}), Sampler: render3d.SamplerLinearRepeat(), Mipmaps: true})
	d := *built.Drawables[0]
	d.Object = "instanced"
	d.Instances = instancedAt(placed(-.6, 0, .4), placed(.6, 0, .4))
	built.Drawables = append(built.Drawables, &d)
	return built
}

func drawStreamed(t *testing.T, sr *gpu.SoftwareRenderer, r *scenemodel.Renderer) []byte {
	t.Helper()
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 1.4, Y: 1.2, Z: 1.8}, .8, 1, .1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatal(err)
	}
	enc := sr.Device().BeginEncoder()
	r.RecordShadows(enc)
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	sr.Device().Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatal(err)
	}
	return slices.Clone(sr.Image().Pix)
}

// TestStreamScene checks that a scene uploaded over several frames is not drawn before it is complete, and then draws the picture of a scene uploaded at once, with the instanced drawable that shares its textures.
func TestStreamScene(t *testing.T) {
	albedo := func() *scenemodel.Texture {
		return &scenemodel.Texture{Name: "albedo", Image: checker(16), Sampler: render3d.SamplerLinearRepeat(), Mipmaps: true}
	}
	sr := gpu.NewSoftwareRenderer(96, 96, gpu.FormatDepth24Plus)
	defer sr.Close()
	start := func(opts scenemodel.RendererOptions) *scenemodel.Renderer {
		t.Helper()
		opts.DepthFormat = gpu.FormatDepth24Plus
		r, err := scenemodel.NewRenderer(nil, sr.Device(), streamedScene(t, albedo()), opts)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = r.Close() })
		return r
	}
	u := render3d.NewUploader(nil, sr.Device(), render3d.UploaderOptions{BytesPerFrame: 256, ChunkBytes: 128, Workers: 2, MaxDecodedBytes: 512})
	defer u.Close()

	at := start(scenemodel.RendererOptions{Uploader: u}) // which is for what Add brings
	if ok, err := at.SceneReady(); !ok || err != nil {
		t.Fatalf("a scene uploaded at once: ready %v, %v", ok, err)
	}
	want := drawStreamed(t, sr, at)

	r := start(scenemodel.RendererOptions{SceneUploader: u})
	if ok, err := r.SceneReady(); ok || err != nil {
		t.Fatalf("before the first step: ready %v, %v", ok, err)
	}
	empty := drawStreamed(t, sr, r)
	if bytes.Equal(empty, want) || slices.ContainsFunc(empty, func(b byte) bool { return b != empty[0] && b != empty[3] }) {
		t.Error("the scene is drawn before its upload")
	}
	steps := 0
	for ; ; steps++ {
		ok, err := r.SceneReady()
		if err != nil || steps > 20000 {
			t.Fatalf("after %d steps: %v", steps, err)
		}
		if ok {
			break
		}
		u.Step()
		time.Sleep(100 * time.Microsecond)
	}
	if steps < 4 {
		t.Errorf("the scene came in %d steps", steps)
	}
	if !bytes.Equal(drawStreamed(t, sr, r), want) {
		t.Error("the streamed scene draws another picture")
	}
}

// TestStreamSceneReportsDamagedPicture checks that a picture that fails to decode during the upload is reported.
func TestStreamSceneReportsDamagedPicture(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, checker(16)); err != nil {
		t.Fatal(err)
	}
	damaged := buf.Bytes()
	img, err := render3d.NewEncodedImage(damaged[:len(damaged)/2])
	if err != nil {
		t.Fatal(err)
	}
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	defer sr.Close()
	u := render3d.NewUploader(nil, sr.Device(), render3d.UploaderOptions{})
	defer u.Close()
	r, err := scenemodel.NewRenderer(nil, sr.Device(), streamedScene(t, &scenemodel.Texture{Name: "albedo", Image: img, Sampler: render3d.SamplerLinearRepeat()}), scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus, SceneUploader: u})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		u.Step()
		if ok, err := r.SceneReady(); err != nil {
			return
		} else if ok {
			t.Fatal("the scene is ready with a damaged picture")
		}
	}
	t.Fatal("the damaged picture was not reported")
}

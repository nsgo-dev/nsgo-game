package scenemodel

import (
	"image"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestTextureNeededWhileStreaming checks that a texture that is still being streamed is uploaded at once for a caller that binds it right away, and that the scene that streams it completes all the same.
func TestTextureNeededWhileStreaming(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	defer sr.Close()
	u := render3d.NewUploader(nil, sr.Device(), render3d.UploaderOptions{})
	defer u.Close()
	tex := &Texture{Name: "shared", Image: image.NewNRGBA(image.Rect(0, 0, 8, 8)), Sampler: render3d.SamplerLinearRepeat()}
	mesh, err := mesh3d.BoxMesh(1, 1, 1, 1, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	scene, node := scene3d.NewScene(), scene3d.NewNode("cube")
	_ = scene.Root().AddChild(node)
	built := &Built{Drawables: []*Drawable{{Object: "cube", Node: node, Parts: []Part{{Mesh: mesh, MeshID: 1, MaterialID: 1, Material: Material{BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}, BaseColorTexture: tex}}}}}}
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{DepthFormat: gpu.FormatDepth24Plus, SceneUploader: u})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if ok, _ := r.SceneReady(); ok {
		t.Fatal("the scene is ready before its upload")
	}
	st, err := r.acquireTexture("other", tex, true, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if st.state != resReady || st.gpu == nil {
		t.Fatalf("the texture is in state %d", st.state)
	}
	now := st.gpu
	for deadline := time.Now().Add(10 * time.Second); u.Pending() > 0 && time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		u.Step()
	}
	if ok, err := r.SceneReady(); !ok || err != nil {
		t.Errorf("after the stream: ready %v, %v", ok, err)
	}
	if st.gpu != now || st.state != resReady {
		t.Error("the stream replaced the texture")
	}
	r.releaseTexture(st)
}

package scenemodel_test

import (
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

const testUnlitNodeGraphYAML = `version: 1
name: test-unlit-node
outputMode: unlit
params:
  - name: primary
    type: color
    default: [0.8, 0.1, 0.1, 1]
  - name: alt
    type: color
    default: [0.1, 0.2, 0.9, 1]
  - name: useAlt
    type: bool
    bool: false
nodes:
  - id: p_prim
    kind: param
    param: primary
  - id: p_alt
    kind: param
    param: alt
  - id: p_flag
    kind: param
    param: useAlt
  - id: pick
    kind: select
  - id: out
    kind: outputUnlit
edges:
  - fromNode: p_flag
    fromSocket: out
    toNode: pick
    toSocket: cond
  - fromNode: p_alt
    fromSocket: out
    toNode: pick
    toSocket: "true"
  - fromNode: p_prim
    fromSocket: out
    toNode: pick
    toSocket: "false"
  - fromNode: pick
    fromSocket: rgb
    toNode: out
    toSocket: color
`

func TestNodeMaterialInMaterialFileAndLocalMaterial(t *testing.T) {
	mfs := fstest.MapFS{
		"materials/tint.shadergraph.yaml": {Data: []byte(testUnlitNodeGraphYAML)},
		"materials/red.material.yaml": {Data: []byte(`type: material
version: 1
name: RedNode
shaderGraph: materials/tint.shadergraph.yaml
params:
  color:
    primary: "#ff2020"
  bool:
    useAlt: false
`)},
	}

	const sceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: left_box
        mesh: box
        x: -1.1
        material: materials/red.material.yaml
      - id: right_box
        mesh: box
        x: 1.1
        material: materials/red.material.yaml
        localMaterial: true
        shaderParams:
          color:
            alt: "#2040ff"
          bool:
            useAlt: true
      - id: cam
        posZ: 4
        camera:
          fov: 45
          current: true
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse scene: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode(""), scenemodel.NewAssets(mfs))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	const w, h = 64, 32
	cam, ok := built.ActiveCamera(float32(w) / float32(h))
	if !ok {
		t.Fatal("no active camera")
	}
	render := func() (left, right [3]uint8) {
		sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()
		r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "node-mat-test"})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		defer func() { _ = r.Close() }()
		r.SetViewport(float32(w), float32(h))
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		img := sr.Image()
		lc := img.RGBAAt(w/4, h/2)
		rc := img.RGBAAt(3*w/4, h/2)
		return [3]uint8{lc.R, lc.G, lc.B}, [3]uint8{rc.R, rc.G, rc.B}
	}

	left, right := render()
	if left[0] < 180 || left[2] > 60 {
		t.Fatalf("left_box pixel = %v, want reddish", left)
	}
	if right[2] < 180 || right[0] > 60 {
		t.Fatalf("right_box pixel = %v, want blueish", right)
	}

	// Live per-object SetShaderParam(bool) flips left_box to alt (blue).
	if err := built.SetShaderParam("left_box", "useAlt", true); err != nil {
		t.Fatalf("SetShaderParam bool: %v", err)
	}
	left2, _ := render()
	if left2[2] < 150 || left2[0] > 100 {
		t.Fatalf("left_box after SetShaderParam(useAlt=true) = %v, want blueish", left2)
	}
}

func TestNodeMaterialBuildRejectsUnknownOrWrongParam(t *testing.T) {
	mfs := fstest.MapFS{
		"materials/tint.shadergraph.yaml": {Data: []byte(testUnlitNodeGraphYAML)},
		"materials/bad_param.material.yaml": {Data: []byte(`type: material
version: 1
shaderGraph: materials/tint.shadergraph.yaml
params:
  float:
    nonexistent: 1
`)},
		"materials/wrong_type.material.yaml": {Data: []byte(`type: material
version: 1
shaderGraph: materials/tint.shadergraph.yaml
params:
  float:
    useAlt: 1
`)},
	}
	for _, tc := range []struct {
		mat  string
		want string
	}{
		{"materials/bad_param.material.yaml", "does not declare parameter"},
		{"materials/wrong_type.material.yaml", "not float"},
	} {
		t.Run(tc.mat, func(t *testing.T) {
			doc, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: w\n    objects:\n      - id: a\n        mesh: box\n        material: " + tc.mat + "\n"))
			if err != nil {
				t.Fatal(err)
			}
			_, err = scenemodel.Build(doc, scene3d.NewNode(""), scenemodel.NewAssets(mfs))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Build err = %v, want substring %q", err, tc.want)
			}
		})
	}
	_ = math3d.Vec3{}
}

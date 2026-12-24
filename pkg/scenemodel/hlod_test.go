package scenemodel_test

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func hlodEncodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func hlodMakeSolidPNG(t *testing.T, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for y := range 8 {
		for x := range 8 {
			img.SetNRGBA(x, y, c)
		}
	}
	return hlodEncodePNG(t, img)
}

func hlodMakeStripedPNG(t *testing.T, a, b color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			c := a
			if (x/4)%2 == 1 {
				c = b
			}
			img.SetNRGBA(x, y, c)
		}
	}
	return hlodEncodePNG(t, img)
}

func renderHLODComparisonFrame(t *testing.T, built *scenemodel.Built, cam *scene3d.Camera, w, h int) *image.RGBA {
	t.Helper()
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{
		Label:            "hlod_parity",
		DisableOcclusion: true,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()

	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	dev := sr.Device()
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "hlod_parity_pass",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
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
	out := image.NewRGBA(src.Bounds())
	copy(out.Pix, src.Pix)
	return out
}

func build24PropHLODScene(t *testing.T) (*sceneformat.SceneDoc, fstest.MapFS) {
	t.Helper()
	fsys := fstest.MapFS{
		"textures/red.png":   &fstest.MapFile{Data: hlodMakeStripedPNG(t, color.NRGBA{230, 55, 45, 255}, color.NRGBA{190, 45, 40, 255})},
		"textures/green.png": &fstest.MapFile{Data: hlodMakeSolidPNG(t, color.NRGBA{50, 200, 75, 255})},
		"textures/blue.png":  &fstest.MapFile{Data: hlodMakeSolidPNG(t, color.NRGBA{55, 110, 230, 255})},
		"textures/gold.png":  &fstest.MapFile{Data: hlodMakeSolidPNG(t, color.NRGBA{235, 195, 65, 255})},
		"materials/red.material.yaml": &fstest.MapFile{Data: []byte(
			"type: material\nversion: 1\ntexture: textures/red.png\nroughness: 0.85\nmetallic: 0.0\n",
		)},
		"materials/green.material.yaml": &fstest.MapFile{Data: []byte(
			"type: material\nversion: 1\ntexture: textures/green.png\nroughness: 0.75\nmetallic: 0.05\n",
		)},
		"materials/blue.material.yaml": &fstest.MapFile{Data: []byte(
			"type: material\nversion: 1\ntexture: textures/blue.png\nroughness: 0.65\nmetallic: 0.15\n",
		)},
		"materials/gold.material.yaml": &fstest.MapFile{Data: []byte(
			"type: material\nversion: 1\ntexture: textures/gold.png\nroughness: 0.45\nmetallic: 0.75\n",
		)},
		"materials/glass.material.yaml": &fstest.MapFile{Data: []byte(
			"type: material\nversion: 1\nbaseColor: \"#88ccff\"\nopacity: 0.5\nalpha: {mode: blend}\nroughness: 0.1\n",
		)},
	}

	var sb strings.Builder
	sb.WriteString(`version: 4
name: hlod_24_props
environment:
  ambientColor: "#666666"
  ambientIntensity: 0.8
layers:
  - name: props
    objects:
      - id: sun
        rotX: -0.9
        rotY: 0.4
        light:
          kind: directional
          color: "#ffffff"
          intensity: 2.2
`)

	mats := []string{
		"materials/red.material.yaml",
		"materials/green.material.yaml",
		"materials/blue.material.yaml",
		"materials/gold.material.yaml",
	}
	meshes := []string{"sphere", "cylinder", "box"}
	for i := range 24 {
		row := i / 6
		col := i % 6
		x := 6.0 + float32(col)*1.4
		y := 0.55 + float32(i%3)*0.15
		z := 6.0 + float32(row)*1.4
		scaleX := float32(1.0)
		if i%6 == 0 {
			scaleX = -1.0 // mirrored negative-determinant transform
		}
		fmt.Fprintf(&sb, `      - id: prop_%02d
        mesh: %s
        material: %s
        x: %.3f
        y: %.3f
        posZ: %.3f
        rotY: %.3f
        scaleX: %.3f
        scaleY: 1.0
        scaleZ: 1.0
`, i, meshes[i%len(meshes)], mats[i%len(mats)], x, y, z, float32(i)*0.25, scaleX)
	}

	// Add non-eligible objects that BakeSceneHLOD must exclude cleanly.
	sb.WriteString(`      - id: glass_window
        mesh: box
        material: materials/glass.material.yaml
        x: 8
        y: 1
        posZ: 8
      - id: hidden_crate
        mesh: box
        material: materials/red.material.yaml
        x: 9
        y: 1
        posZ: 9
        visible: false
      - id: far_singleton
        mesh: box
        material: materials/blue.material.yaml
        x: 80
        y: 1
        posZ: 80
`)

	doc, err := sceneformat.Parse([]byte(sb.String()))
	if err != nil {
		t.Fatalf("sceneformat.Parse: %v", err)
	}
	return doc, fsys
}

func TestSceneModelBakeSceneHLOD24PropsVisualParityAndGLB(t *testing.T) {
	doc, fsys := build24PropHLODScene(t)
	assets := scenemodel.NewAssets(fsys)
	root := scene3d.NewNode("root")
	built, err := scenemodel.Build(doc, root, assets)
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}

	opts := scenemodel.SceneHLODOptions{
		Cluster: render3d.HLODClusterOptions{
			Mode:              render3d.HLODClusterGrid,
			CellSize:          30,
			MinClusterObjects: 2,
		},
		Bake: render3d.HLODBakeOptions{
			TargetTriangles: 700,
			AtlasSize:       256,
			GutterPixels:    4,
		},
		SwitchDistance: 40,
		FadeMargin:     6,
	}

	res, err := scenemodel.BakeSceneHLOD(built, opts)
	if err != nil {
		t.Fatalf("BakeSceneHLOD: %v", err)
	}
	if len(res.Clusters) != 1 {
		t.Fatalf("len(Clusters) = %d, want 1", len(res.Clusters))
	}
	if res.TotalSourceDrawCalls != 24 {
		t.Fatalf("TotalSourceDrawCalls = %d, want 24", res.TotalSourceDrawCalls)
	}
	if res.TotalProxyDrawCalls != 1 {
		t.Fatalf("TotalProxyDrawCalls = %d, want 1", res.TotalProxyDrawCalls)
	}
	if res.TotalProxyTriangles >= res.TotalSourceTriangles {
		t.Fatalf("TotalProxyTriangles = %d not reduced from TotalSourceTriangles = %d", res.TotalProxyTriangles, res.TotalSourceTriangles)
	}

	// Verify transparent, hidden, and far singleton objects were skipped.
	for _, wantSkip := range []string{"far_singleton", "glass_window", "hidden_crate"} {
		if !slices.Contains(res.SkippedObjectIDs, wantSkip) {
			t.Errorf("SkippedObjectIDs = %v, want %q present", res.SkippedObjectIDs, wantSkip)
		}
	}

	cl := res.Clusters[0]
	if cl.Drawable == nil || len(cl.Drawable.Parts) != 1 || cl.Drawable.Node == nil {
		t.Fatalf("expected valid 1-part Drawable on baked cluster, got %+v", cl.Drawable)
	}
	if cl.Drawable.Node.Local.Pos != cl.Wiring.ProxyPosition {
		t.Fatalf("Drawable.Node.Local.Pos = %v, want %v", cl.Drawable.Node.Local.Pos, cl.Wiring.ProxyPosition)
	}
	mat := cl.Drawable.Parts[0].Material
	if mat.BaseColorTexture == nil || mat.NormalTexture == nil || mat.MetallicRoughnessTexture == nil || mat.OcclusionTexture == nil {
		t.Fatalf("Drawable material missing baked PBR textures: %+v", mat)
	}
	if len(cl.Wiring.ChildObjectIDs) != 24 {
		t.Fatalf("ChildObjectIDs = %d, want 24", len(cl.Wiring.ChildObjectIDs))
	}
	if cl.Wiring.ProxyVisibility.Fade != render3d.VisibilityFadeDependencies {
		t.Fatalf("ProxyVisibility.Fade = %v, want VisibilityFadeDependencies", cl.Wiring.ProxyVisibility.Fade)
	}
	if cl.Wiring.ChildVisibility.Fade != render3d.VisibilityFadeDependencies {
		t.Fatalf("ChildVisibility.Fade = %v, want VisibilityFadeDependencies", cl.Wiring.ChildVisibility.Fade)
	}
	if cl.Wiring.ProxyVisibilityDoc.Fade != sceneformat.VisibilityFadeDependencies || cl.Wiring.ChildVisibilityDoc.Fade != sceneformat.VisibilityFadeDependencies {
		t.Fatalf("sceneformat VisibilityFadeDependencies not set: proxy=%+v child=%+v", cl.Wiring.ProxyVisibilityDoc, cl.Wiring.ChildVisibilityDoc)
	}

	// Verify complementary cross-fade math across the transition band [34, 40].
	for _, d := range []float32{35, 37, 39} {
		cVis, cFade := cl.Wiring.ChildVisibility.Evaluate(d, true)
		pVis, pFade := cl.Wiring.ProxyVisibility.Evaluate(d, true)
		if !cVis || !pVis {
			t.Fatalf("at distance %v expected both child and proxy visible during cross-fade: child=(%v,%v) proxy=(%v,%v)", d, cVis, cFade, pVis, pFade)
		}
		if !(math.Abs(float64(cFade+pFade-1)) <= 1e-4) {
			t.Fatalf("at distance %v childFade(%v) + proxyFade(%v) = %v, want 1.0", d, cFade, pFade, cFade+pFade)
		}
	}

	// Validate exported GLB via pkg/gltf.
	glbDoc, err := gltf.Load(cl.GLB, nil)
	if err != nil {
		t.Fatalf("gltf.Load(cluster.GLB): %v", err)
	}
	if len(glbDoc.Meshes) != 1 || len(glbDoc.Meshes[0].Primitives) != 1 || len(glbDoc.Materials) != 1 {
		t.Fatalf("expected 1 mesh / 1 primitive / 1 material in GLB, got meshes=%d materials=%d", len(glbDoc.Meshes), len(glbDoc.Materials))
	}

	// Apply visibility wiring to both live Built and a cloned SceneDoc.
	res.ApplyVisibilityToBuilt(built)
	for _, d := range built.Drawables {
		if strings.HasPrefix(d.Object, "prop_") && d.VisibilityRange != cl.Wiring.ChildVisibility {
			t.Fatalf("drawable %q VisibilityRange = %+v, want %+v", d.Object, d.VisibilityRange, cl.Wiring.ChildVisibility)
		}
	}

	// Build a clean 1-draw proxy scene from the exported GLB using ApplyToSceneDoc and visually compare at distance!
	proxySceneDoc := &sceneformat.SceneDoc{
		Version:     4,
		Name:        "hlod_proxy_only",
		Environment: doc.Environment,
		Layers: []sceneformat.LayerDoc{{
			Name: "props",
			Objects: []sceneformat.ObjectDoc{
				doc.Layers[0].Objects[0], // same directional sun light
			},
		}},
	}
	if err := res.ApplyToSceneDoc(proxySceneDoc, "props"); err != nil {
		t.Fatalf("ApplyToSceneDoc: %v", err)
	}
	// Clear proxy visibility range for the comparison render so the distant camera at d=18 draws the proxy cleanly.
	proxyObj := &proxySceneDoc.Layers[0].Objects[1]
	if proxyObj.ID != cl.Wiring.ProxyObjectID || proxyObj.Model != cl.Wiring.ModelPath {
		t.Fatalf("appended ProxyObjectDoc = %+v, want id=%q model=%q", proxyObj, cl.Wiring.ProxyObjectID, cl.Wiring.ModelPath)
	}
	proxyObj.VisibilityRange = nil

	proxyFS := fstest.MapFS{
		cl.Wiring.ModelPath: &fstest.MapFile{Data: cl.GLB},
	}
	proxyRoot := scene3d.NewNode("proxy_root")
	proxyBuilt, err := scenemodel.Build(proxySceneDoc, proxyRoot, scenemodel.NewAssets(proxyFS))
	if err != nil {
		t.Fatalf("Build proxy scene from exported GLB: %v", err)
	}
	if len(proxyBuilt.Drawables) != 1 || len(proxyBuilt.Drawables[0].Parts) != 1 {
		t.Fatalf("proxy scene drawables = %d, want 1 single-draw proxy", len(proxyBuilt.Drawables))
	}

	// Render ONLY the 24 clustered props in the original scene (hide glass_window & far_singleton so comparison isolates the cluster).
	for _, d := range built.Drawables {
		if strings.HasPrefix(d.Object, "prop_") {
			d.VisibilityRange = render3d.VisibilityRange{}
		} else {
			d.Node.Visible = false
		}
	}

	const w, h = 128, 96
	camPos := cl.Wiring.ProxyPosition.Add(math3d.Vec3{X: 0, Y: 9, Z: 16})
	cam := scene3d.NewPerspectiveCamera(camPos, float32(45*math.Pi/180), float32(w)/float32(h), 0.1, 100)
	cam.LookAt(cl.Wiring.ProxyPosition, math3d.Vec3Up())

	origImg := renderHLODComparisonFrame(t, built, cam, w, h)
	proxyImg := renderHLODComparisonFrame(t, proxyBuilt, cam, w, h)

	var unionPx, interPx int
	var sumDiff float64
	for y := range h {
		for x := range w {
			o := origImg.RGBAAt(x, y)
			p := proxyImg.RGBAAt(x, y)
			oLit := o.R > 6 || o.G > 6 || o.B > 6
			pLit := p.R > 6 || p.G > 6 || p.B > 6
			if oLit || pLit {
				unionPx++
				if oLit && pLit {
					interPx++
					dr := math.Abs(float64(o.R) - float64(p.R))
					dg := math.Abs(float64(o.G) - float64(p.G))
					db := math.Abs(float64(o.B) - float64(p.B))
					sumDiff += (dr + dg + db) / (3.0 * 255.0)
				}
			}
		}
	}
	if unionPx < 100 {
		t.Fatalf("rendered cluster covered only %d pixels; check test camera framing", unionPx)
	}
	iou := float64(interPx) / float64(unionPx)
	meanColorDiff := sumDiff / float64(max(interPx, 1))
	t.Logf("24-prop HLOD visual parity: tris %d->%d, silhouette IoU=%.3f, meanRGBDiff=%.3f (covered=%d px)",
		res.TotalSourceTriangles, res.TotalProxyTriangles, iou, meanColorDiff, unionPx)
	if !(iou >= 0.85) {
		t.Fatalf("silhouette IoU = %.3f, want >= 0.85", iou)
	}
	if !(meanColorDiff <= 0.12) {
		t.Fatalf("mean RGB diff = %.3f, want <= 0.12", meanColorDiff)
	}
}

func TestSceneModelBakeSceneHLODDeterminism(t *testing.T) {
	doc, fsys := build24PropHLODScene(t)
	buildScene := func() *scenemodel.Built {
		b, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys))
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		return b
	}

	opts := scenemodel.SceneHLODOptions{
		Cluster: render3d.HLODClusterOptions{
			Mode:              render3d.HLODClusterHierarchical,
			MaxClusterRadius:  12,
			MinClusterObjects: 2,
		},
		Bake: render3d.HLODBakeOptions{
			TargetTriangles: 500,
			AtlasSize:       128,
			GutterPixels:    2,
		},
	}

	a, err := scenemodel.BakeSceneHLOD(buildScene(), opts)
	if err != nil {
		t.Fatalf("BakeSceneHLOD A: %v", err)
	}
	b, err := scenemodel.BakeSceneHLOD(buildScene(), opts)
	if err != nil {
		t.Fatalf("BakeSceneHLOD B: %v", err)
	}
	if len(a.Clusters) != len(b.Clusters) || len(a.Clusters) == 0 {
		t.Fatalf("cluster counts = %d vs %d", len(a.Clusters), len(b.Clusters))
	}
	for i := range a.Clusters {
		if !bytes.Equal(a.Clusters[i].GLB, b.Clusters[i].GLB) {
			t.Fatalf("cluster %d GLB is not deterministic", i)
		}
		if !slices.Equal(a.Clusters[i].Wiring.ChildObjectIDs, b.Clusters[i].Wiring.ChildObjectIDs) {
			t.Fatalf("cluster %d ChildObjectIDs not deterministic", i)
		}
	}
}

func TestSceneModelBakeSceneHLODEdgeCases(t *testing.T) {
	if _, err := scenemodel.BakeSceneHLOD(nil, scenemodel.SceneHLODOptions{}); !errors.Is(err, render3d.ErrInvalidHLOD) {
		t.Errorf("BakeSceneHLOD(nil) err = %v, want ErrInvalidHLOD", err)
	}

	doc, fsys := build24PropHLODScene(t)
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	badOpts := []scenemodel.SceneHLODOptions{
		{SwitchDistance: -1},
		{SwitchDistance: float32(math.NaN())},
		{FadeMargin: float32(math.Inf(1))},
		{MaxDistance: -5},
		{SwitchDistance: 50, MaxDistance: 20},
	}
	for _, o := range badOpts {
		if _, err := scenemodel.BakeSceneHLOD(built, o); !errors.Is(err, render3d.ErrInvalidHLOD) {
			t.Errorf("BakeSceneHLOD(%+v) err = %v, want ErrInvalidHLOD", o, err)
		}
	}

	// SkipObjectIDs + SkipGLB.
	res, err := scenemodel.BakeSceneHLOD(built, scenemodel.SceneHLODOptions{
		Cluster: render3d.HLODClusterOptions{CellSize: 30, MinClusterObjects: 2},
		Bake:    render3d.HLODBakeOptions{TargetTriangles: 400, AtlasSize: 64},
		SkipObjectIDs: []string{
			"prop_00", "prop_01",
		},
		SkipGLB: true,
	})
	if err != nil {
		t.Fatalf("BakeSceneHLOD SkipGLB: %v", err)
	}
	if len(res.Clusters) != 1 || len(res.Clusters[0].GLB) != 0 {
		t.Fatalf("expected 1 cluster with empty GLB when SkipGLB=true")
	}
	if len(res.Clusters[0].Wiring.ChildObjectIDs) != 22 {
		t.Fatalf("ChildObjectIDs = %d, want 22 after skipping 2 objects", len(res.Clusters[0].Wiring.ChildObjectIDs))
	}

	// ExportHLODProxyGLB helper + nil guards.
	if err := scenemodel.ExportHLODProxyGLB(nil, &bytes.Buffer{}); !errors.Is(err, render3d.ErrInvalidHLOD) {
		t.Errorf("ExportHLODProxyGLB(nil) err = %v, want ErrInvalidHLOD", err)
	}
	if err := scenemodel.ExportHLODProxyGLB(res.Clusters[0].Proxy, nil); err == nil {
		t.Errorf("ExportHLODProxyGLB(proxy, nil) expected error")
	}
	var glbOut bytes.Buffer
	if err := scenemodel.ExportHLODProxyGLB(res.Clusters[0].Proxy, &glbOut); err != nil {
		t.Fatalf("ExportHLODProxyGLB: %v", err)
	}
	if _, err := gltf.Load(glbOut.Bytes(), nil); err != nil {
		t.Fatalf("gltf.Load ExportHLODProxyGLB: %v", err)
	}

	// ApplyToSceneDoc validation: nil doc, missing layer, duplicate proxy ID.
	if err := res.ApplyToSceneDoc(nil, ""); !errors.Is(err, render3d.ErrInvalidHLOD) {
		t.Errorf("ApplyToSceneDoc(nil) err = %v, want ErrInvalidHLOD", err)
	}
	if err := res.ApplyToSceneDoc(doc, "missing_layer"); !errors.Is(err, render3d.ErrInvalidHLOD) {
		t.Errorf("ApplyToSceneDoc(missing_layer) err = %v, want ErrInvalidHLOD", err)
	}
	if err := res.ApplyToSceneDoc(doc, "props"); err != nil {
		t.Fatalf("first ApplyToSceneDoc: %v", err)
	}
	if err := res.ApplyToSceneDoc(doc, "props"); !errors.Is(err, render3d.ErrInvalidHLOD) {
		t.Errorf("duplicate ApplyToSceneDoc err = %v, want ErrInvalidHLOD", err)
	}

	// FadeMargin >= SwitchDistance must fail validation when both are positive.
	if _, err := scenemodel.BakeSceneHLOD(built, scenemodel.SceneHLODOptions{
		SwitchDistance: 20,
		FadeMargin:     20,
	}); !errors.Is(err, render3d.ErrInvalidHLOD) {
		t.Errorf("FadeMargin==SwitchDistance err = %v, want ErrInvalidHLOD", err)
	}
	if _, err := scenemodel.BakeSceneHLOD(built, scenemodel.SceneHLODOptions{
		SwitchDistance: 20,
		FadeMargin:     25,
	}); !errors.Is(err, render3d.ErrInvalidHLOD) {
		t.Errorf("FadeMargin>SwitchDistance err = %v, want ErrInvalidHLOD", err)
	}

	// Auto-derived SwitchDistance with large FadeMargin keeps proxy culled at distance 0.
	autoRes, err := scenemodel.BakeSceneHLOD(built, scenemodel.SceneHLODOptions{
		Cluster:    render3d.HLODClusterOptions{CellSize: 30, MinClusterObjects: 2},
		Bake:       render3d.HLODBakeOptions{TargetTriangles: 400, AtlasSize: 64},
		FadeMargin: 500,
		SkipGLB:    true,
	})
	if err != nil {
		t.Fatalf("BakeSceneHLOD auto SwitchDistance large FadeMargin: %v", err)
	}
	if vis, fade := autoRes.Clusters[0].Wiring.ProxyVisibility.Evaluate(0, false); vis || fade != 0 {
		t.Fatalf("proxy at distance 0 = (%v, %v), want (false, 0)", vis, fade)
	}
}

func TestSceneModelHLODMultiClusterDrawablesIsolatedGPUCacheAndNoLeak(t *testing.T) {
	// Two separate clusters: left red cubes (cell 0) and right blue spheres (cell 1).
	fsys := fstest.MapFS{
		"materials/red.material.yaml":  &fstest.MapFile{Data: []byte("type: material\nversion: 1\nbaseColor: \"#e03030\"\nroughness: 0.8\n")},
		"materials/blue.material.yaml": &fstest.MapFile{Data: []byte("type: material\nversion: 1\nbaseColor: \"#3050e8\"\nroughness: 0.8\n")},
	}
	const sceneYAML = `version: 4
name: two_cluster_hlod
environment:
  ambientColor: "#888888"
  ambientIntensity: 1.0
layers:
  - name: world
    objects:
      - id: sun
        rotX: -0.9
        light:
          kind: directional
          color: "#ffffff"
          intensity: 2.0
      - id: red_a
        mesh: box
        material: materials/red.material.yaml
        x: 2
        y: 0.5
        posZ: 2
      - id: red_b
        mesh: box
        material: materials/red.material.yaml
        x: 3.5
        y: 0.5
        posZ: 2
      - id: blue_a
        mesh: sphere
        material: materials/blue.material.yaml
        x: 12
        y: 0.5
        posZ: 2
      - id: blue_b
        mesh: sphere
        material: materials/blue.material.yaml
        x: 13.5
        y: 0.5
        posZ: 2
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	res, err := scenemodel.BakeSceneHLOD(built, scenemodel.SceneHLODOptions{
		Cluster: render3d.HLODClusterOptions{
			Mode:              render3d.HLODClusterGrid,
			CellSize:          10,
			MinClusterObjects: 2,
		},
		Bake: render3d.HLODBakeOptions{
			ReductionRatio: 1,
			AtlasSize:      64,
			GutterPixels:   2,
		},
		SkipGLB: true,
	})
	if err != nil {
		t.Fatalf("BakeSceneHLOD two clusters: %v", err)
	}
	if len(res.Clusters) != 2 {
		t.Fatalf("len(Clusters) = %d, want 2", len(res.Clusters))
	}

	// Render BOTH baked Drawables directly through scenemodel.Renderer in one Built scene.
	proxyScene := &scenemodel.Built{
		Environment: built.Environment,
		Lights:      built.Lights,
		Drawables:   make([]*scenemodel.Drawable, 0, 2),
	}
	proxyRoot := scene3d.NewNode("proxies")
	for i := range res.Clusters {
		d := res.Clusters[i].Drawable
		d.VisibilityRange = render3d.VisibilityRange{}
		proxyRoot.AddChild(d.Node)
		proxyScene.Drawables = append(proxyScene.Drawables, d)
	}

	beforeTex, beforeBuf := render3d.ResourceTotals()
	const w, h = 96, 48
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 7.75, Y: 4.5, Z: 16}, float32(45*math.Pi/180), float32(w)/float32(h), 0.1, 100)
	cam.LookAt(math3d.Vec3{X: 7.75, Y: 0.5, Z: 2}, math3d.Vec3Up())
	img := renderHLODComparisonFrame(t, proxyScene, cam, w, h)
	afterTex, afterBuf := render3d.ResourceTotals()
	if afterTex != beforeTex || afterBuf != beforeBuf {
		t.Fatalf("GPU resource bytes after Renderer.Close = (tex=%d, buf=%d), want baseline (tex=%d, buf=%d)", afterTex, afterBuf, beforeTex, beforeBuf)
	}

	// Left half must contain red pixels from Cluster 0; right half must contain blue pixels from Cluster 1.
	var leftRed, rightBlue int
	for y := range h {
		for x := range w {
			c := img.RGBAAt(x, y)
			if x < w/2 && c.R > 120 && c.R > c.B+40 {
				leftRed++
			}
			if x >= w/2 && c.B > 120 && c.B > c.R+40 {
				rightBlue++
			}
		}
	}
	if leftRed == 0 || rightBlue == 0 {
		t.Fatalf("expected distinct multi-cluster renders (leftRed=%d, rightBlue=%d) with zero GPU cache collision", leftRed, rightBlue)
	}
}

func TestSceneModelHLODHybridOpaqueTransparentAndSpecialMaterialsSkipped(t *testing.T) {
	// Build a scene with 2 normal opaque boxes plus 1 hybrid object (opaque + AlphaBlend),
	// 1 triplanar object, and 1 cull-front object; only the 2 normal opaque boxes should cluster.
	fsys := fstest.MapFS{
		"materials/opaque.material.yaml":    &fstest.MapFile{Data: []byte("type: material\nversion: 1\nbaseColor: \"#cccccc\"\n")},
		"materials/triplanar.material.yaml": &fstest.MapFile{Data: []byte("type: material\nversion: 1\nbaseColor: \"#cccccc\"\nuv:\n  triplanar: true\n")},
		"materials/cullfront.material.yaml": &fstest.MapFile{Data: []byte("type: material\nversion: 1\nbaseColor: \"#cccccc\"\ncull: front\n")},
	}
	const sceneYAML = `version: 4
name: hybrid_filter
layers:
  - name: world
    objects:
      - id: ok_a
        mesh: box
        material: materials/opaque.material.yaml
        x: 1
      - id: ok_b
        mesh: box
        material: materials/opaque.material.yaml
        x: 3
      - id: hybrid_obj
        mesh: box
        material: materials/opaque.material.yaml
        x: 2
      - id: tri_obj
        mesh: box
        material: materials/triplanar.material.yaml
        x: 2.5
      - id: cf_obj
        mesh: box
        material: materials/cullfront.material.yaml
        x: 3.5
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	// Append a transparent AlphaBlend subpart onto hybrid_obj so it has both opaque and transparent parts.
	for _, d := range built.Drawables {
		if d.Object == "hybrid_obj" {
			glassPart := d.Parts[0]
			glassPart.Material.AlphaMode = render3d.AlphaBlend
			d.Parts = append(d.Parts, glassPart)
		}
	}

	res, err := scenemodel.BakeSceneHLOD(built, scenemodel.SceneHLODOptions{
		Cluster: render3d.HLODClusterOptions{CellSize: 20, MinClusterObjects: 2},
		Bake:    render3d.HLODBakeOptions{ReductionRatio: 1, AtlasSize: 64},
		SkipGLB: true,
	})
	if err != nil {
		t.Fatalf("BakeSceneHLOD hybrid: %v", err)
	}
	if len(res.Clusters) != 1 {
		t.Fatalf("len(Clusters) = %d, want 1", len(res.Clusters))
	}
	wantChildren := []string{"ok_a", "ok_b"}
	if !slices.Equal(res.Clusters[0].Wiring.ChildObjectIDs, wantChildren) {
		t.Fatalf("ChildObjectIDs = %v, want %v", res.Clusters[0].Wiring.ChildObjectIDs, wantChildren)
	}
	for _, wantSkip := range []string{"cf_obj", "hybrid_obj", "tri_obj"} {
		if !slices.Contains(res.SkippedObjectIDs, wantSkip) {
			t.Errorf("SkippedObjectIDs = %v, want %q present", res.SkippedObjectIDs, wantSkip)
		}
	}
}

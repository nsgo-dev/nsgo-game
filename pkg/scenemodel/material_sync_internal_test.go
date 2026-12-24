package scenemodel

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"image"
	"math"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// matSyncTrack is one LINEAR KHR_animation_pointer channel keyed at 0 s and 2 s. The player loops the clip, so the tests sample it before 2 s.
type matSyncTrack struct {
	pointer  string
	from, to []float32
}

// matSyncGLTF returns a glTF, as JSON, of a sphere of radius 0.5 drawn with material mat: 0 is "Cloth", with KHR_materials_sheen and KHR_materials_anisotropy, and 1 is "Plain", with neither. Its one animation "Lobes" plays tracks.
func matSyncGLTF(t testing.TB, mat int, tracks []matSyncTrack) []byte {
	t.Helper()
	const rings, segs = 16, 24
	var pos, nrm, uv []float32
	for i := 0; i <= rings; i++ {
		phi := math.Pi * float64(i) / rings
		for j := 0; j <= segs; j++ {
			theta := 2 * math.Pi * float64(j) / segs
			n := [3]float32{float32(math.Sin(phi) * math.Cos(theta)), float32(math.Cos(phi)), float32(math.Sin(phi) * math.Sin(theta))}
			pos = append(pos, n[0]/2, n[1]/2, n[2]/2)
			nrm = append(nrm, n[:]...)
			uv = append(uv, float32(j)/segs, float32(i)/rings)
		}
	}
	var idx []uint16
	for i := range rings {
		for j := range segs {
			a, b := uint16(i*(segs+1)+j), uint16((i+1)*(segs+1)+j)
			idx = append(idx, a, a+1, b, a+1, b+1, b)
		}
	}
	var bin bytes.Buffer
	var views, accessors []map[string]any
	accessor := func(typ string, count int, vals []float32) int {
		off := bin.Len()
		_ = binary.Write(&bin, binary.LittleEndian, vals)
		views = append(views, map[string]any{"buffer": 0, "byteOffset": off, "byteLength": bin.Len() - off})
		accessors = append(accessors, map[string]any{"bufferView": len(views) - 1, "componentType": 5126, "count": count, "type": typ})
		return len(accessors) - 1
	}
	posAcc := accessor("VEC3", len(pos)/3, pos)
	accessors[posAcc]["min"], accessors[posAcc]["max"] = []float32{-0.5, -0.5, -0.5}, []float32{0.5, 0.5, 0.5}
	nrmAcc := accessor("VEC3", len(nrm)/3, nrm)
	uvAcc := accessor("VEC2", len(uv)/2, uv)
	times := accessor("SCALAR", 2, []float32{0, 2})
	accessors[times]["min"], accessors[times]["max"] = []float32{0}, []float32{2}
	var samplers, channels []map[string]any
	for i, tr := range tracks {
		typ := map[int]string{1: "SCALAR", 3: "VEC3", 4: "VEC4"}[len(tr.from)]
		out := accessor(typ, 2, append(append([]float32{}, tr.from...), tr.to...))
		samplers = append(samplers, map[string]any{"input": times, "output": out})
		channels = append(channels, map[string]any{"sampler": i, "target": map[string]any{
			"path":       "pointer",
			"extensions": map[string]any{"KHR_animation_pointer": map[string]any{"pointer": tr.pointer}},
		}})
	}
	idxOff := bin.Len()
	_ = binary.Write(&bin, binary.LittleEndian, idx)
	views = append(views, map[string]any{"buffer": 0, "byteOffset": idxOff, "byteLength": bin.Len() - idxOff})
	accessors = append(accessors, map[string]any{"bufferView": len(views) - 1, "componentType": 5123, "count": len(idx), "type": "SCALAR"})
	pbr := map[string]any{"baseColorFactor": []float32{0.15, 0.17, 0.3, 1}, "metallicFactor": 0, "roughnessFactor": 0.35}
	animations := []map[string]any{}
	if len(tracks) > 0 {
		animations = append(animations, map[string]any{"name": "Lobes", "samplers": samplers, "channels": channels})
	}
	raw, err := json.Marshal(map[string]any{
		"asset":          map[string]any{"version": "2.0"},
		"extensionsUsed": []string{"KHR_animation_pointer", "KHR_materials_sheen", "KHR_materials_anisotropy"},
		"buffers":        []map[string]any{{"byteLength": bin.Len(), "uri": "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin.Bytes())}},
		"bufferViews":    views,
		"accessors":      accessors,
		"materials": []map[string]any{
			{"name": "Cloth", "pbrMetallicRoughness": pbr, "extensions": map[string]any{
				"KHR_materials_sheen":      map[string]any{"sheenColorFactor": []float32{0.05, 0.05, 0.05}, "sheenRoughnessFactor": 0.5},
				"KHR_materials_anisotropy": map[string]any{"anisotropyStrength": 0.1, "anisotropyRotation": 0},
			}},
			{"name": "Plain", "pbrMetallicRoughness": pbr},
		},
		"meshes": []map[string]any{{"name": "Ball", "primitives": []map[string]any{{
			"attributes": map[string]any{"POSITION": posAcc, "NORMAL": nrmAcc, "TEXCOORD_0": uvAcc},
			"indices":    len(accessors) - 1,
			"material":   mat,
		}}}},
		"nodes":      []map[string]any{{"name": "Ball", "mesh": 0}},
		"scenes":     []map[string]any{{"nodes": []int{0}}},
		"scene":      0,
		"animations": animations,
	})
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return raw
}

// buildMatSyncScene builds one object per id, each the model gltfJSON, side by side along X 1.2 apart.
func buildMatSyncScene(t testing.TB, gltfJSON []byte, ids ...string) *Built {
	t.Helper()
	doc := &sceneformat.SceneDoc{
		Version:     sceneformat.CurrentVersion,
		Name:        "MaterialSync",
		Environment: &sceneformat.EnvironmentDoc{IBLIntensity: sceneformat.Float32(0), Tonemapping: sceneformat.TonemapNone},
		Layers:      []sceneformat.LayerDoc{{Name: "main"}},
	}
	for i, id := range ids {
		doc.Layers[0].Objects = append(doc.Layers[0].Objects, sceneformat.ObjectDoc{ID: id, Model: "models/ball.gltf", X: 1.2*float32(i) - 0.6*float32(len(ids)-1)})
	}
	built, err := Build(doc, scene3d.NewScene().Root(), NewAssets(fstest.MapFS{"models/ball.gltf": {Data: gltfJSON}}))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

// matSyncView draws a Built with one Renderer kept across frames on the software GPU.
type matSyncView struct {
	t   *testing.T
	sr  *gpu.SoftwareRenderer
	r   *Renderer
	cam *scene3d.Camera
	rig render3d.LightRig
}

func newMatSyncView(t *testing.T, built *Built, w, h int) *matSyncView {
	t.Helper()
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{Label: "matsync", DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	r.SetViewport(float32(w), float32(h))
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 1.6 + 0.9*float32(w)/float32(h)}, math3d.DegToRad(40), float32(w)/float32(h), 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Y: 1})
	return &matSyncView{t: t, sr: sr, r: r, cam: cam, rig: render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 0.05},
		Directional: []render3d.DirectionalLight{
			{Direction: math3d.Vec3{X: 0.5, Y: -0.4, Z: -0.7681146}.Norm(), Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 2},
			{Direction: math3d.Vec3{X: 0.6, Y: -0.3, Z: 0.7416198}.Norm(), Color: math3d.Vec3{X: 1, Y: 0.95, Z: 0.9}, Intensity: 3},
		},
	}}
}

// frame prepares and draws one frame and returns its image.
func (v *matSyncView) frame() *image.RGBA {
	v.t.Helper()
	if _, err := v.r.Prepare(v.cam, v.rig); err != nil {
		v.t.Fatalf("Prepare: %v", err)
	}
	dev := v.sr.Device()
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x10141c)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	v.r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	v.sr.WaitIdle()
	if err := v.sr.LastError(); err != nil {
		v.t.Fatalf("software renderer: %v", err)
	}
	out := image.NewRGBA(v.sr.Image().Bounds())
	copy(out.Pix, v.sr.Image().Pix)
	return out
}

// record returns the part record of object obj's one part.
func (v *matSyncView) record(obj string) *partRecord {
	v.t.Helper()
	for _, hSlot := range v.r.activeHandles {
		for i := range v.r.handles[hSlot].parts {
			if pr := &v.r.handles[hSlot].parts[i]; pr.drawable.Object == obj {
				return pr
			}
		}
	}
	v.t.Fatalf("no part record for %q", obj)
	return nil
}

// matSyncPixelsDiffering counts the pixels of a and b within columns [x0, x1) whose largest channel difference exceeds tol.
func matSyncPixelsDiffering(a, b *image.RGBA, x0, x1, tol int) int {
	n := 0
	for y := a.Rect.Min.Y; y < a.Rect.Max.Y; y++ {
		for x := x0; x < x1; x++ {
			ca, cb := a.RGBAAt(x, y), b.RGBAAt(x, y)
			for _, d := range []int{int(ca.R) - int(cb.R), int(ca.G) - int(cb.G), int(ca.B) - int(cb.B)} {
				if d > tol || -d > tol {
					n++
					break
				}
			}
		}
	}
	return n
}

func matSyncPlayer(t *testing.T, built *Built, id string) *anim3d.Player {
	t.Helper()
	p, err := anim3d.NewPlayer(built.Models[id].Doc)
	if err != nil {
		t.Fatalf("anim3d.NewPlayer: %v", err)
	}
	if err := p.PlayByName("Lobes"); err != nil {
		t.Fatalf("PlayByName: %v", err)
	}
	return p
}

// TestRendererUploadsAnimatedSheenAndAnisotropy plays KHR_animation_pointer sheen and anisotropy channels into Built.ApplyPointers over several frames and checks that each frame rewrites the material's feature uniform in place, once, with the live values, and that the picture follows; a frame without a change writes nothing and draws the same picture (#5009).
func TestRendererUploadsAnimatedSheenAndAnisotropy(t *testing.T) {
	for _, tc := range []struct {
		name   string
		tracks []matSyncTrack
	}{
		{"sheen", []matSyncTrack{
			{"/materials/0/extensions/KHR_materials_sheen/sheenColorFactor", []float32{0.05, 0.05, 0.05}, []float32{1, 0.9, 0.8}},
			{"/materials/0/extensions/KHR_materials_sheen/sheenRoughnessFactor", []float32{0.5}, []float32{0.3}},
		}},
		{"anisotropy", []matSyncTrack{
			{"/materials/0/extensions/KHR_materials_anisotropy/anisotropyStrength", []float32{0.1}, []float32{0.9}},
			{"/materials/0/extensions/KHR_materials_anisotropy/anisotropyRotation", []float32{0}, []float32{1.2}},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			built := buildMatSyncScene(t, matSyncGLTF(t, 0, tc.tracks), "ball")
			player := matSyncPlayer(t, built, "ball")
			v := newMatSyncView(t, built, 96, 72)
			pr := v.record("ball")
			sm := v.r.materials[pr.matSlot]
			if sm == nil || sm.featureBuf == nil {
				t.Fatal("the sheen and anisotropy material has no feature uniform")
			}
			featureBuf := sm.featureBuf
			prev := v.frame()
			if v.r.materialFeatureUploads != 0 || v.r.materialRebinds != 0 {
				t.Fatalf("first frame: %d uploads and %d rebinds, want none", v.r.materialFeatureUploads, v.r.materialRebinds)
			}
			for i, at := range []time.Duration{500 * time.Millisecond, time.Second, 1500 * time.Millisecond, 1900 * time.Millisecond} {
				player.Seek(at)
				if n := built.ApplyPointers("ball", player.PointerPose()); n != len(tc.tracks) {
					t.Fatalf("ApplyPointers at %v applied %d samples, want %d", at, n, len(tc.tracks))
				}
				img := v.frame()
				if v.r.materials[pr.matSlot] != sm || sm.featureBuf != featureBuf {
					t.Fatalf("at %v the part moved to another GPU material, want its feature uniform rewritten in place", at)
				}
				if got := v.r.materialFeatureUploads; got != uint64(i+1) || v.r.materialRebinds != 0 {
					t.Fatalf("at %v: %d uploads and %d rebinds, want %d and 0", at, got, v.r.materialRebinds, i+1)
				}
				if sm.key.features != makeMaterialFeatureKey(&pr.part.Material) {
					t.Fatalf("at %v the uploaded feature uniform is not the live material's", at)
				}
				if n := matSyncPixelsDiffering(prev, img, 0, 96, 1); n < 20 {
					t.Errorf("at %v only %d pixels changed, want at least 20", at, n)
				}
				prev = img
			}
			img := v.frame()
			if v.r.materialFeatureUploads != 4 || v.r.materialRebinds != 0 {
				t.Errorf("unchanged frame: %d uploads and %d rebinds, want 4 and 0", v.r.materialFeatureUploads, v.r.materialRebinds)
			}
			if !bytes.Equal(img.Pix, prev.Pix) {
				t.Error("an unchanged frame drew a different picture")
			}
		})
	}
}

// TestRendererGivesAnAnimatedInstanceItsOwnMaterial animates the sheen of one of two instances of a model, which share one GPU material, and checks that the animated one moves to a material of its own while the other keeps the shared one and its picture; once both carry the same values they share again, and a change both make in step is one in-place upload (#5009).
func TestRendererGivesAnAnimatedInstanceItsOwnMaterial(t *testing.T) {
	tracks := []matSyncTrack{{"/materials/0/extensions/KHR_materials_sheen/sheenColorFactor", []float32{0.05, 0.05, 0.05}, []float32{1, 0.9, 0.8}}}
	built := buildMatSyncScene(t, matSyncGLTF(t, 0, tracks), "a", "b")
	pa, pb := matSyncPlayer(t, built, "a"), matSyncPlayer(t, built, "b")
	const w, h = 128, 64
	v := newMatSyncView(t, built, w, h)
	ra, rb := v.record("a"), v.record("b")
	shared := ra.matSlot
	if rb.matSlot != shared || v.r.materials[shared].refs != 2 {
		t.Fatalf("instances draw with materials %d and %d, want one shared by both", ra.matSlot, rb.matSlot)
	}
	sharedKey := v.r.materials[shared].key
	before := v.frame()

	pa.Seek(1900 * time.Millisecond)
	built.ApplyPointers("a", pa.PointerPose())
	img := v.frame()
	if ra.matSlot == shared || rb.matSlot != shared {
		t.Fatalf("after animating a: a draws with %d and b with %d, want a on a material of its own and b on %d", ra.matSlot, rb.matSlot, shared)
	}
	if sm := v.r.materials[shared]; sm.refs != 1 || sm.key != sharedKey {
		t.Errorf("the shared material has %d refs and key changed %v, want 1 ref and its key kept", sm.refs, sm.key != sharedKey)
	}
	if v.r.materials[ra.matSlot].key.features != makeMaterialFeatureKey(&ra.part.Material) {
		t.Error("a's own material does not carry a's live sheen")
	}
	if n := matSyncPixelsDiffering(before, img, 0, w/2, 1); n < 20 {
		t.Errorf("a's half: %d pixels changed, want at least 20", n)
	}
	if n := matSyncPixelsDiffering(before, img, w/2, w, 0); n != 0 {
		t.Errorf("b's half: %d pixels changed, want none", n)
	}
	if v.r.materialRebinds != 1 {
		t.Errorf("%d rebinds, want 1", v.r.materialRebinds)
	}

	// a's own material now takes a's changes in place.
	own := ra.matSlot
	pa.Seek(time.Second)
	built.ApplyPointers("a", pa.PointerPose())
	v.frame()
	if ra.matSlot != own || v.r.materialFeatureUploads != 1 || v.r.materialRebinds != 1 {
		t.Errorf("second change of a: slot %d (was %d), %d uploads, %d rebinds, want the same slot, 1 and 1", ra.matSlot, own, v.r.materialFeatureUploads, v.r.materialRebinds)
	}

	// b reaching a's values shares a's material, and the one b left is released.
	pb.Seek(time.Second)
	built.ApplyPointers("b", pb.PointerPose())
	v.frame()
	if rb.matSlot != ra.matSlot || v.r.materials[ra.matSlot].refs != 2 {
		t.Fatalf("b draws with %d and a with %d, want both on %d with 2 refs", rb.matSlot, ra.matSlot, own)
	}
	if sm := v.r.materials[shared]; sm != nil && sm.key == sharedKey {
		t.Error("the material neither instance draws with any longer is still resident")
	}

	// A change both make in step rewrites their shared material once.
	uploads, rebinds := v.r.materialFeatureUploads, v.r.materialRebinds
	pa.Seek(1900 * time.Millisecond)
	pb.Seek(1900 * time.Millisecond)
	built.ApplyPointers("a", pa.PointerPose())
	built.ApplyPointers("b", pb.PointerPose())
	v.frame()
	if ra.matSlot != own || rb.matSlot != own || v.r.materialFeatureUploads != uploads+1 || v.r.materialRebinds != rebinds {
		t.Errorf("change in step: slots %d and %d, %d uploads, %d rebinds, want both %d, %d and %d", ra.matSlot, rb.matSlot, v.r.materialFeatureUploads, v.r.materialRebinds, own, uploads+1, rebinds)
	}
}

// TestRendererSwitchesVariantWhenALobeAppears animates sheen and anisotropy onto a material that had neither when the scene was built and checks that the part moves to a material with a feature uniform and draws on the feature pipeline, takes later changes in place, and draws the plain picture again once the animation stops (#5009).
func TestRendererSwitchesVariantWhenALobeAppears(t *testing.T) {
	tracks := []matSyncTrack{
		{"/materials/1/extensions/KHR_materials_sheen/sheenColorFactor", []float32{0, 0, 0}, []float32{1, 0.9, 0.8}},
		{"/materials/1/extensions/KHR_materials_anisotropy/anisotropyStrength", []float32{0}, []float32{0.8}},
	}
	built := buildMatSyncScene(t, matSyncGLTF(t, 1, tracks), "ball")
	player := matSyncPlayer(t, built, "ball")
	v := newMatSyncView(t, built, 96, 72)
	pr := v.record("ball")
	if v.r.materials[pr.matSlot].featureBuf != nil {
		t.Fatal("the plain material has a feature uniform before the animation")
	}
	plain := v.frame()

	player.Seek(time.Second)
	built.ApplyPointers("ball", player.PointerPose())
	img := v.frame()
	sm := v.r.materials[pr.matSlot]
	if sm.featureBuf == nil || sm.featureGroup == nil || v.r.materialRebinds != 1 {
		t.Fatalf("after the lobes appear: feature buffer %v, feature group %v, %d rebinds, want both and 1", sm.featureBuf != nil, sm.featureGroup != nil, v.r.materialRebinds)
	}
	onFeature := false
	for _, it := range v.r.items {
		if it.MaterialID == pr.matSlot && it.PipelineID&featurePipelineBit != 0 {
			onFeature = true
		}
	}
	if !onFeature {
		t.Error("the part does not draw on the feature pipeline")
	}
	if n := matSyncPixelsDiffering(plain, img, 0, 96, 1); n < 20 {
		t.Errorf("only %d pixels changed, want at least 20", n)
	}

	player.Seek(1900 * time.Millisecond)
	built.ApplyPointers("ball", player.PointerPose())
	v.frame()
	if v.r.materialFeatureUploads != 1 || v.r.materialRebinds != 1 {
		t.Errorf("later change: %d uploads and %d rebinds, want 1 and 1", v.r.materialFeatureUploads, v.r.materialRebinds)
	}

	player.Stop()
	built.ApplyPointers("ball", player.PointerPose())
	if img := v.frame(); !bytes.Equal(img.Pix, plain.Pix) {
		t.Errorf("after Stop %d pixels differ from the plain picture, want none", matSyncPixelsDiffering(plain, img, 0, 96, 0))
	}
}

// TestRendererGrowsDrawBufferWhenLobeMapsAppear gives a material without sheen a sheen color map, which it does not sample until sheen appears, animates the sheen on, and checks that the part moves to the lobe-mapped feature pipeline with a draw buffer sized for its tint colors (#5009).
func TestRendererGrowsDrawBufferWhenLobeMapsAppear(t *testing.T) {
	tracks := []matSyncTrack{{"/materials/1/extensions/KHR_materials_sheen/sheenColorFactor", []float32{0, 0, 0}, []float32{1, 1, 1}}}
	built := buildMatSyncScene(t, matSyncGLTF(t, 1, tracks), "ball")
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 255, 96, 40, 255
	}
	built.Drawables[0].Parts[0].Material.SheenColorTexture = &Texture{Name: "sheen color", Image: img, Sampler: render3d.SamplerLinearRepeat(), Mipmaps: true}
	player := matSyncPlayer(t, built, "ball")
	v := newMatSyncView(t, built, 96, 72)
	pr := v.record("ball")
	if pr.tinted {
		t.Fatal("the part draws lobe maps before it has sheen")
	}
	plain := v.frame()

	player.Seek(1900 * time.Millisecond)
	built.ApplyPointers("ball", player.PointerPose())
	got := v.frame()
	if sm := v.r.materials[pr.matSlot]; sm.lobeMaps == nil || !pr.tinted || pr.draw.drawBuf.Size() != tintDrawUniformSize {
		t.Fatalf("after sheen appears: lobe maps %v, tinted %v, draw buffer %d bytes, want lobe maps and a %d-byte tinted draw buffer", sm.lobeMaps != nil, pr.tinted, pr.draw.drawBuf.Size(), tintDrawUniformSize)
	}
	if n := matSyncPixelsDiffering(plain, got, 0, 96, 1); n < 20 {
		t.Errorf("only %d pixels changed, want at least 20", n)
	}
}

// TestRendererLeavesUnchangedMaterialsAlone draws a scene with and without lobes over several frames, and with only a base color animated, and checks that no feature uniform is written, no part changes material and the pictures stay the same (#5009).
func TestRendererLeavesUnchangedMaterialsAlone(t *testing.T) {
	tracks := []matSyncTrack{{"/materials/0/pbrMetallicRoughness/baseColorFactor", []float32{0.15, 0.17, 0.3, 1}, []float32{0.6, 0.2, 0.1, 1}}}
	for _, mat := range []int{0, 1} {
		built := buildMatSyncScene(t, matSyncGLTF(t, mat, nil), "a", "b")
		v := newMatSyncView(t, built, 128, 64)
		first := v.frame()
		for range 3 {
			if img := v.frame(); !bytes.Equal(img.Pix, first.Pix) {
				t.Errorf("material %d: an unchanged frame drew a different picture", mat)
			}
		}
		if v.r.materialFeatureUploads != 0 || v.r.materialRebinds != 0 {
			t.Errorf("material %d: %d uploads and %d rebinds, want none", mat, v.r.materialFeatureUploads, v.r.materialRebinds)
		}
	}

	// A base color animation reaches the GPU through the draw uniform, as before, and leaves the feature uniform alone.
	built := buildMatSyncScene(t, matSyncGLTF(t, 0, tracks), "ball")
	player := matSyncPlayer(t, built, "ball")
	v := newMatSyncView(t, built, 96, 72)
	before := v.frame()
	player.Seek(1900 * time.Millisecond)
	built.ApplyPointers("ball", player.PointerPose())
	if n := matSyncPixelsDiffering(before, v.frame(), 0, 96, 1); n < 20 {
		t.Errorf("base color animation changed only %d pixels, want at least 20", n)
	}
	if v.r.materialFeatureUploads != 0 || v.r.materialRebinds != 0 {
		t.Errorf("base color animation: %d uploads and %d rebinds, want none", v.r.materialFeatureUploads, v.r.materialRebinds)
	}
}

// draws reports whether the view the last Prepare planned draws pr.
func (v *matSyncView) draws(pr *partRecord) bool {
	for _, rd := range v.r.plan.Opaque {
		if v.r.partRecordFor(rd.ID) == pr {
			return true
		}
	}
	return false
}

// TestRendererSyncsACulledPartWhenDrawnAgain changes the sheen of a part, by writing its Material directly, while the camera looks away from it, and checks that the culled frames leave its GPU material stale and that the first frame drawing it again uploads the change and draws what a renderer built with the changed material draws (#5041).
func TestRendererSyncsACulledPartWhenDrawnAgain(t *testing.T) {
	sheen := [3]float32{1, 0.9, 0.8}
	built := buildMatSyncScene(t, matSyncGLTF(t, 0, nil), "ball")
	v := newMatSyncView(t, built, 96, 72)
	pr := v.record("ball")
	sm := v.r.materials[pr.matSlot]
	before := v.frame()
	if !v.draws(pr) {
		t.Fatal("the camera does not draw the ball")
	}
	toward := v.cam
	away := *toward
	away.LookAt(toward.Pos.Add(math3d.Vec3{Z: 1}), math3d.Vec3{Y: 1})
	v.cam = &away

	pr.part.Material.Sheen.Color = sheen
	for range 2 {
		v.frame()
		if v.draws(pr) {
			t.Fatal("the camera looking away still draws the ball")
		}
	}
	if v.r.materialFeatureUploads != 0 || v.r.materialRebinds != 0 {
		t.Errorf("culled frames: %d uploads and %d rebinds, want none", v.r.materialFeatureUploads, v.r.materialRebinds)
	}
	if sm.key.features == makeMaterialFeatureKey(&pr.part.Material) {
		t.Error("a culled frame brought the GPU material up to date")
	}

	v.cam = toward
	img := v.frame()
	if v.r.materials[pr.matSlot] != sm || v.r.materialFeatureUploads != 1 || v.r.materialRebinds != 0 {
		t.Fatalf("drawn again: %d uploads and %d rebinds, same material %v, want 1, 0 and true", v.r.materialFeatureUploads, v.r.materialRebinds, v.r.materials[pr.matSlot] == sm)
	}
	if sm.key.features != makeMaterialFeatureKey(&pr.part.Material) {
		t.Error("the frame drawing the ball again did not upload its live sheen")
	}
	if n := matSyncPixelsDiffering(before, img, 0, 96, 1); n < 20 {
		t.Errorf("only %d pixels changed, want at least 20", n)
	}
	fresh := buildMatSyncScene(t, matSyncGLTF(t, 0, nil), "ball")
	fresh.Drawables[0].Parts[0].Material.Sheen.Color = sheen
	if want := newMatSyncView(t, fresh, 96, 72).frame(); !bytes.Equal(img.Pix, want.Pix) {
		t.Errorf("%d pixels differ from a renderer built with the changed sheen, want none", matSyncPixelsDiffering(want, img, 0, 96, 0))
	}
}

// TestRendererSyncsAPartOnlyAPlanarReflectionDraws changes the sheen of a part outside the camera's view, which only a planar reflection pass draws, and checks that its GPU material follows once the reflection is active and not before (#5041).
func TestRendererSyncsAPartOnlyAPlanarReflectionDraws(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version:     sceneformat.CurrentVersion,
		Name:        "MaterialSyncMirror",
		Environment: &sceneformat.EnvironmentDoc{IBLIntensity: sceneformat.Float32(0), Tonemapping: sceneformat.TonemapNone},
		Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{
			{ID: "ball", Model: "models/ball.gltf", X: 40},
			{ID: "mirror", Y: -1, PlanarReflectionProbe: &sceneformat.PlanarReflectionProbeDoc{}},
		}}},
	}
	built, err := Build(doc, scene3d.NewScene().Root(), NewAssets(fstest.MapFS{"models/ball.gltf": {Data: matSyncGLTF(t, 0, nil)}}))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.PlanarReflectionProbes) != 1 {
		t.Fatalf("%d planar reflection probes, want 1", len(built.PlanarReflectionProbes))
	}
	mirror := built.PlanarReflectionProbes[0].Node
	mirror.SetVisible(false)
	v := newMatSyncView(t, built, 96, 72)
	pr := v.record("ball")
	sm := v.r.materials[pr.matSlot]
	v.frame()
	if v.draws(pr) {
		t.Fatal("the camera draws the ball, want it culled")
	}

	pr.part.Material.Sheen.Color = [3]float32{1, 0.9, 0.8}
	v.frame()
	if v.r.materialFeatureUploads != 0 || sm.key.features == makeMaterialFeatureKey(&pr.part.Material) {
		t.Fatalf("without the reflection: %d uploads, GPU material up to date %v, want 0 and false", v.r.materialFeatureUploads, sm.key.features == makeMaterialFeatureKey(&pr.part.Material))
	}

	mirror.SetVisible(true)
	if !v.r.HasPlanarReflections() {
		t.Fatal("the planar reflection is not active")
	}
	v.frame()
	if v.draws(pr) {
		t.Fatal("the camera draws the ball, want it culled")
	}
	if v.r.materials[pr.matSlot] != sm || v.r.materialFeatureUploads != 1 || sm.key.features != makeMaterialFeatureKey(&pr.part.Material) {
		t.Errorf("with the reflection: %d uploads, same material %v, GPU material up to date %v, want 1, true and true", v.r.materialFeatureUploads, v.r.materials[pr.matSlot] == sm, sm.key.features == makeMaterialFeatureKey(&pr.part.Material))
	}
}

// TestRendererRewritesASharedMaterialInPlaceWhenAHolderIsCulled changes the sheen of two instances sharing one GPU material in step while the camera draws only one of them, and checks that the shared material is rewritten in place for both rather than the drawn one moving to a material of its own (#5041).
func TestRendererRewritesASharedMaterialInPlaceWhenAHolderIsCulled(t *testing.T) {
	built := buildMatSyncScene(t, matSyncGLTF(t, 0, nil), "a", "b")
	v := newMatSyncView(t, built, 96, 72)
	v.cam = scene3d.NewPerspectiveCamera(math3d.Vec3{X: -0.6, Z: 3}, math3d.DegToRad(10), 96.0/72, 0.1, 20)
	v.cam.LookAt(math3d.Vec3{X: -0.6}, math3d.Vec3{Y: 1})
	ra, rb := v.record("a"), v.record("b")
	shared := ra.matSlot
	v.frame()
	if rb.matSlot != shared || !v.draws(ra) || v.draws(rb) {
		t.Fatalf("slots %d and %d, a drawn %v, b drawn %v, want one shared slot with only a drawn", ra.matSlot, rb.matSlot, v.draws(ra), v.draws(rb))
	}

	for _, pr := range []*partRecord{ra, rb} {
		pr.part.Material.Sheen.Color = [3]float32{1, 0.9, 0.8}
	}
	v.frame()
	if ra.matSlot != shared || rb.matSlot != shared || v.r.materialFeatureUploads != 1 || v.r.materialRebinds != 0 {
		t.Errorf("slots %d and %d, %d uploads, %d rebinds, want both %d, 1 and 0", ra.matSlot, rb.matSlot, v.r.materialFeatureUploads, v.r.materialRebinds, shared)
	}
	if v.r.materials[shared].key.features != makeMaterialFeatureKey(&rb.part.Material) {
		t.Error("the shared material does not carry the new sheen")
	}
}

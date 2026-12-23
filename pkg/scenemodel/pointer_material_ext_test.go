package scenemodel_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// matExtTrack is one LINEAR KHR_animation_pointer channel keyed at 0 s and 2 s.
type matExtTrack struct {
	pointer  string
	from, to []float32
}

// matExtGLTF returns a glTF, as JSON, of one triangle drawn twice, with material 0 ("Film", carrying KHR_materials_sheen, KHR_materials_specular, KHR_materials_anisotropy and KHR_materials_iridescence) and material 1 ("Plain", carrying none), whose one animation "Film" plays tracks.
func matExtGLTF(t *testing.T, tracks []matExtTrack) []byte {
	t.Helper()
	var bin bytes.Buffer
	var views, accessors []map[string]any
	accessor := func(typ string, count int, vals ...float32) int {
		off := bin.Len()
		for _, v := range vals {
			_ = binary.Write(&bin, binary.LittleEndian, math.Float32bits(v))
		}
		views = append(views, map[string]any{"buffer": 0, "byteOffset": off, "byteLength": bin.Len() - off})
		acc := map[string]any{"bufferView": len(views) - 1, "componentType": 5126, "count": count, "type": typ}
		accessors = append(accessors, acc)
		return len(accessors) - 1
	}
	pos := accessor("VEC3", 3, 0, 0, 0, 1, 0, 0, 0, 1, 0)
	accessors[pos]["min"], accessors[pos]["max"] = []float32{0, 0, 0}, []float32{1, 1, 0}
	nrm := accessor("VEC3", 3, 0, 0, 1, 0, 0, 1, 0, 0, 1)
	uv := accessor("VEC2", 3, 0, 0, 1, 0, 0, 1)
	times := accessor("SCALAR", 2, 0, 2)
	accessors[times]["min"], accessors[times]["max"] = []float32{0}, []float32{2}
	var samplers, channels []map[string]any
	for i, tr := range tracks {
		typ := map[int]string{1: "SCALAR", 3: "VEC3"}[len(tr.from)]
		out := accessor(typ, 2, append(append([]float32{}, tr.from...), tr.to...)...)
		samplers = append(samplers, map[string]any{"input": times, "output": out})
		channels = append(channels, map[string]any{"sampler": i, "target": map[string]any{
			"path":       "pointer",
			"extensions": map[string]any{"KHR_animation_pointer": map[string]any{"pointer": tr.pointer}},
		}})
	}
	prim := func(mat int) map[string]any {
		return map[string]any{"attributes": map[string]any{"POSITION": pos, "NORMAL": nrm, "TEXCOORD_0": uv}, "material": mat}
	}
	raw, err := json.Marshal(map[string]any{
		"asset":          map[string]any{"version": "2.0"},
		"extensionsUsed": []string{"KHR_animation_pointer", "KHR_materials_sheen", "KHR_materials_specular", "KHR_materials_anisotropy", "KHR_materials_iridescence"},
		"buffers":        []map[string]any{{"byteLength": bin.Len(), "uri": "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin.Bytes())}},
		"bufferViews":    views,
		"accessors":      accessors,
		"materials": []map[string]any{
			{"name": "Film", "extensions": map[string]any{
				"KHR_materials_sheen":       map[string]any{"sheenColorFactor": []float32{0.9, 0.8, 0.7}, "sheenRoughnessFactor": 0.3},
				"KHR_materials_specular":    map[string]any{"specularFactor": 0.6, "specularColorFactor": []float32{0.2, 0.4, 0.6}},
				"KHR_materials_anisotropy":  map[string]any{"anisotropyStrength": 0.5, "anisotropyRotation": 0.25},
				"KHR_materials_iridescence": map[string]any{"iridescenceFactor": 0.4, "iridescenceIor": 1.5, "iridescenceThicknessMinimum": 120, "iridescenceThicknessMaximum": 380},
			}},
			{"name": "Plain"},
		},
		"meshes":     []map[string]any{{"name": "Tri", "primitives": []map[string]any{prim(0), prim(1)}}},
		"nodes":      []map[string]any{{"name": "Tri", "mesh": 0}},
		"scenes":     []map[string]any{{"nodes": []int{0}}},
		"scene":      0,
		"animations": []map[string]any{{"name": "Film", "samplers": samplers, "channels": channels}},
	})
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return raw
}

// buildMatExtScene builds a scene whose one object "film" is matExtGLTF(tracks) and returns its built model with a player already playing "Film".
func buildMatExtScene(t *testing.T, tracks []matExtTrack) (*scenemodel.Built, *anim3d.Player) {
	t.Helper()
	doc, err := sceneformat.Parse([]byte("version: 4\nname: MaterialExtPointers\nlayers:\n  - name: main\n    objects:\n      - id: film\n        model: models/film.gltf\n"))
	if err != nil {
		t.Fatalf("sceneformat.Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fstest.MapFS{"models/film.gltf": {Data: matExtGLTF(t, tracks)}}))
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	model := built.Models["film"]
	if model == nil {
		t.Fatal("built.Models[film] is nil")
	}
	player, err := anim3d.NewPlayer(model.Doc)
	if err != nil {
		t.Fatalf("anim3d.NewPlayer: %v", err)
	}
	if err := player.PlayByName("Film"); err != nil {
		t.Fatalf("PlayByName: %v", err)
	}
	if len(built.Drawables) != 1 || len(built.Drawables[0].Parts) != 2 {
		t.Fatalf("built %d drawables, want 1 with 2 parts", len(built.Drawables))
	}
	return built, player
}

// TestApplyPointersMaterialExtensions plays KHR_animation_pointer channels on every animatable property of KHR_materials_sheen, KHR_materials_specular, KHR_materials_anisotropy and KHR_materials_iridescence through anim3d and checks that the sampled values reach the part's live Material, clamped to the extensions' ranges (#5002).
func TestApplyPointersMaterialExtensions(t *testing.T) {
	tracks := []matExtTrack{
		{"/materials/0/extensions/KHR_materials_sheen/sheenColorFactor", []float32{0.1, 0.2, 0.3}, []float32{0.5, 0.6, 0.7}},
		{"/materials/0/extensions/KHR_materials_sheen/sheenRoughnessFactor", []float32{0.2}, []float32{0.8}},
		{"/materials/0/extensions/KHR_materials_specular/specularFactor", []float32{0.4}, []float32{0.8}},
		{"/materials/0/extensions/KHR_materials_specular/specularColorFactor", []float32{1, 0.5, 0.25}, []float32{2, 1.5, 0.75}},
		{"/materials/0/extensions/KHR_materials_anisotropy/anisotropyStrength", []float32{0.1}, []float32{0.7}},
		{"/materials/0/extensions/KHR_materials_anisotropy/anisotropyRotation", []float32{0}, []float32{1.2}},
		{"/materials/0/extensions/KHR_materials_iridescence/iridescenceFactor", []float32{0}, []float32{1}},
		{"/materials/0/extensions/KHR_materials_iridescence/iridescenceIor", []float32{1.2}, []float32{1.8}},
		{"/materials/0/extensions/KHR_materials_iridescence/iridescenceThicknessMinimum", []float32{50}, []float32{150}},
		{"/materials/0/extensions/KHR_materials_iridescence/iridescenceThicknessMaximum", []float32{300}, []float32{500}},
		// Material 1 has none of the extensions: an animated property starts from the extension's defaults for the ones left alone.
		{"/materials/1/extensions/KHR_materials_specular/specularFactor", []float32{0}, []float32{0.8}},
		{"/materials/1/extensions/KHR_materials_iridescence/iridescenceFactor", []float32{0}, []float32{1}},
		// Out-of-range keys are clamped as the extensions bound their properties.
		{"/materials/1/extensions/KHR_materials_sheen/sheenColorFactor", []float32{-1, 0.5, 2}, []float32{-1, 0.5, 2}},
		{"/materials/1/extensions/KHR_materials_anisotropy/anisotropyStrength", []float32{3}, []float32{3}},
		{"/materials/1/extensions/KHR_materials_iridescence/iridescenceThicknessMaximum", []float32{-50}, []float32{-50}},
	}
	built, player := buildMatExtScene(t, tracks)
	film, plain := &built.Drawables[0].Parts[0].Material, &built.Drawables[0].Parts[1].Material
	if !film.Specular.Enabled || plain.Specular.Enabled {
		t.Fatalf("Specular.Enabled = %v and %v before playing, want parts in material order", film.Specular.Enabled, plain.Specular.Enabled)
	}

	player.Seek(500 * time.Millisecond)
	if n := built.ApplyPointers("film", player.PointerPose()); n != len(tracks) {
		t.Fatalf("ApplyPointers applied %d samples, want %d", n, len(tracks))
	}
	if got := film.Sheen.Color; !vec3Approx(math3d.Vec3{X: got[0], Y: got[1], Z: got[2]}, math3d.Vec3{X: 0.2, Y: 0.3, Z: 0.4}) || !approx32(film.Sheen.Roughness, 0.35) {
		t.Errorf("Film Sheen = %+v, want color [0.2 0.3 0.4] roughness 0.35", film.Sheen)
	}
	if !film.Specular.Enabled || !approx32(film.Specular.Factor, 0.5) || !vec3Approx(film.Specular.Color, math3d.Vec3{X: 1.25, Y: 0.75, Z: 0.375}) {
		t.Errorf("Film Specular = %+v, want factor 0.5 color [1.25 0.75 0.375]", film.Specular)
	}
	if !approx32(film.Anisotropy.Strength, 0.25) || !approx32(film.Anisotropy.Rotation, 0.3) {
		t.Errorf("Film Anisotropy = %+v, want strength 0.25 rotation 0.3", film.Anisotropy)
	}
	if ir := film.Iridescence; !approx32(ir.Factor, 0.25) || !approx32(ir.IOR, 1.35) || !approx32(ir.ThicknessMinimum, 75) || !approx32(ir.ThicknessMaximum, 350) {
		t.Errorf("Film Iridescence = %+v, want factor 0.25 IOR 1.35 thickness 75-350", ir)
	}

	if !plain.Specular.Enabled || !approx32(plain.Specular.Factor, 0.2) || !vec3Approx(plain.Specular.Color, math3d.Vec3{X: 1, Y: 1, Z: 1}) {
		t.Errorf("Plain Specular = %+v, want enabled, factor 0.2 and the default white color", plain.Specular)
	}
	if ir := plain.Iridescence; !approx32(ir.Factor, 0.25) || !approx32(ir.IOR, 1.3) || !approx32(ir.ThicknessMinimum, 100) || ir.ThicknessMaximum != 0 {
		t.Errorf("Plain Iridescence = %+v, want factor 0.25, the default IOR 1.3 and minimum 100, and the maximum clamped to 0", ir)
	}
	if plain.Sheen.Color != [3]float32{0, 0.5, 1} || plain.Anisotropy.Strength != 1 {
		t.Errorf("Plain Sheen.Color = %v and Anisotropy.Strength = %v, want [0 0.5 1] and 1", plain.Sheen.Color, plain.Anisotropy.Strength)
	}

	// Stopping returns every property to its document value; the specular a material without the extension was given stays glTF's default reflection.
	player.Stop()
	built.ApplyPointers("film", player.PointerPose())
	if film.Sheen.Color != [3]float32{0.9, 0.8, 0.7} || film.Sheen.Roughness != 0.3 || film.Specular.Factor != 0.6 || film.Specular.Color != (math3d.Vec3{X: 0.2, Y: 0.4, Z: 0.6}) || film.Anisotropy.Strength != 0.5 || film.Anisotropy.Rotation != 0.25 {
		t.Errorf("Film after Stop: Sheen %+v Specular %+v Anisotropy %+v, want the document's values", film.Sheen, film.Specular, film.Anisotropy)
	}
	if want := (scenemodel.MaterialIridescence{Factor: 0.4, IOR: 1.5, ThicknessMinimum: 120, ThicknessMaximum: 380}); film.Iridescence != want {
		t.Errorf("Film Iridescence after Stop = %+v, want %+v", film.Iridescence, want)
	}
	if plain.Specular.Factor != 1 || plain.Iridescence.Factor != 0 || plain.Iridescence.ThicknessMaximum != 400 || plain.Sheen.Color != [3]float32{} || plain.Anisotropy.Strength != 0 {
		t.Errorf("Plain after Stop: Specular %+v Iridescence %+v Sheen %+v Anisotropy %+v, want the extensions' defaults", plain.Specular, plain.Iridescence, plain.Sheen, plain.Anisotropy)
	}
}

// TestApplyPointersMaterialExtensionsRejectWrongShapes checks that a sample with the wrong number of values for a material extension property changes nothing (#5002).
func TestApplyPointersMaterialExtensionsRejectWrongShapes(t *testing.T) {
	built, _ := buildMatExtScene(t, nil)
	film := &built.Drawables[0].Parts[0].Material
	before := *film
	n := built.ApplyPointers("film", []gltf.PointerSample{
		{Pointer: "/materials/0/extensions/KHR_materials_sheen/sheenColorFactor", Values: []float32{1}},
		{Pointer: "/materials/0/extensions/KHR_materials_specular/specularFactor", Values: []float32{1, 1, 1}},
		{Pointer: "/materials/0/extensions/KHR_materials_anisotropy/anisotropyDirection", Values: []float32{1}},
		{Pointer: "/materials/0/extensions/KHR_materials_iridescence/iridescenceIor", Values: []float32{1, 2}},
	})
	if n != 0 {
		t.Fatalf("ApplyPointers applied %d samples, want 0", n)
	}
	if film.Sheen != before.Sheen || film.Specular != before.Specular || film.Anisotropy.Strength != before.Anisotropy.Strength || film.Iridescence != before.Iridescence {
		t.Fatalf("material changed: Sheen %+v Specular %+v Iridescence %+v", film.Sheen, film.Specular, film.Iridescence)
	}
}

// TestApplyPointersIgnoresNonFiniteMaterialSamples checks that a NaN or infinite sample on a material property, which max-based clamping would otherwise pass through, leaves the live Material as it was, including on a material that lacks the extension and would otherwise take its defaults.
func TestApplyPointersIgnoresNonFiniteMaterialSamples(t *testing.T) {
	built, _ := buildMatExtScene(t, nil)
	film, plain := &built.Drawables[0].Parts[0].Material, &built.Drawables[0].Parts[1].Material
	if n := built.ApplyPointers("film", []gltf.PointerSample{
		{Pointer: "/materials/0/extensions/KHR_materials_iridescence/iridescenceIor", Values: []float32{1.7}},
		{Pointer: "/materials/0/alphaCutoff", Values: []float32{0.25}},
	}); n != 2 {
		t.Fatalf("ApplyPointers applied %d finite samples, want 2", n)
	}
	beforeFilm, beforePlain := *film, *plain
	nan, inf := float32(math.NaN()), float32(math.Inf(1))
	var samples []gltf.PointerSample
	for _, mat := range []string{"0", "1"} {
		for _, bad := range []float32{nan, inf, -inf} {
			samples = append(samples,
				gltf.PointerSample{Pointer: "/materials/" + mat + "/extensions/KHR_materials_specular/specularColorFactor", Values: []float32{0.5, bad, 0.5}},
				gltf.PointerSample{Pointer: "/materials/" + mat + "/extensions/KHR_materials_iridescence/iridescenceIor", Values: []float32{bad}},
				gltf.PointerSample{Pointer: "/materials/" + mat + "/extensions/KHR_materials_iridescence/iridescenceThicknessMinimum", Values: []float32{bad}},
				gltf.PointerSample{Pointer: "/materials/" + mat + "/extensions/KHR_materials_iridescence/iridescenceThicknessMaximum", Values: []float32{bad}},
				gltf.PointerSample{Pointer: "/materials/" + mat + "/extensions/KHR_materials_ior/ior", Values: []float32{bad}},
				gltf.PointerSample{Pointer: "/materials/" + mat + "/alphaCutoff", Values: []float32{bad}},
			)
		}
	}
	if n := built.ApplyPointers("film", samples); n != 0 {
		t.Fatalf("ApplyPointers applied %d non-finite samples, want 0", n)
	}
	if *film != beforeFilm {
		t.Errorf("Film changed: Specular %+v Iridescence %+v IOR %v AlphaCutoff %v, want Specular %+v Iridescence %+v IOR %v AlphaCutoff %v", film.Specular, film.Iridescence, film.IOR, film.AlphaCutoff, beforeFilm.Specular, beforeFilm.Iridescence, beforeFilm.IOR, beforeFilm.AlphaCutoff)
	}
	if *plain != beforePlain {
		t.Errorf("Plain changed: Specular %+v Iridescence %+v IOR %v AlphaCutoff %v, want it untouched", plain.Specular, plain.Iridescence, plain.IOR, plain.AlphaCutoff)
	}
}

// TestApplyPointersNonFiniteKeyframesKeepMaterial plays tracks whose keyframes hold NaN, which glTF loading accepts, through anim3d and checks that only the finite track reaches the live Material.
func TestApplyPointersNonFiniteKeyframesKeepMaterial(t *testing.T) {
	nan := float32(math.NaN())
	built, player := buildMatExtScene(t, []matExtTrack{
		{"/materials/0/extensions/KHR_materials_specular/specularColorFactor", []float32{nan, 0.5, 0.5}, []float32{1, 1, 1}},
		{"/materials/0/extensions/KHR_materials_iridescence/iridescenceThicknessMaximum", []float32{nan}, []float32{nan}},
		{"/materials/1/extensions/KHR_materials_iridescence/iridescenceIor", []float32{1.5}, []float32{nan}},
		{"/materials/0/extensions/KHR_materials_iridescence/iridescenceFactor", []float32{0}, []float32{1}},
	})
	film, plain := &built.Drawables[0].Parts[0].Material, &built.Drawables[0].Parts[1].Material
	player.Seek(500 * time.Millisecond)
	if n := built.ApplyPointers("film", player.PointerPose()); n != 1 {
		t.Fatalf("ApplyPointers applied %d samples, want only the finite iridescenceFactor track", n)
	}
	if film.Specular.Color != (math3d.Vec3{X: 0.2, Y: 0.4, Z: 0.6}) {
		t.Errorf("Film Specular.Color = %v, want the document's [0.2 0.4 0.6]", film.Specular.Color)
	}
	if want := (scenemodel.MaterialIridescence{Factor: 0.25, IOR: 1.5, ThicknessMinimum: 120, ThicknessMaximum: 380}); !approx32(film.Iridescence.Factor, want.Factor) || film.Iridescence.IOR != want.IOR || film.Iridescence.ThicknessMinimum != want.ThicknessMinimum || film.Iridescence.ThicknessMaximum != want.ThicknessMaximum {
		t.Errorf("Film Iridescence = %+v, want %+v", film.Iridescence, want)
	}
	if plain.Iridescence != (scenemodel.MaterialIridescence{}) {
		t.Errorf("Plain Iridescence = %+v, want none", plain.Iridescence)
	}
}

// TestApplyPointersIridescenceThicknessMayCross checks that animating a material's thickness maximum below its minimum keeps both values as sampled rather than reordering them, since KHR_materials_iridescence allows the minimum to exceed the maximum.
func TestApplyPointersIridescenceThicknessMayCross(t *testing.T) {
	built, _ := buildMatExtScene(t, nil)
	film := &built.Drawables[0].Parts[0].Material
	if n := built.ApplyPointers("film", []gltf.PointerSample{
		{Pointer: "/materials/0/extensions/KHR_materials_iridescence/iridescenceThicknessMaximum", Values: []float32{60}},
	}); n != 1 {
		t.Fatalf("ApplyPointers applied %d samples, want 1", n)
	}
	if ir := film.Iridescence; ir.ThicknessMinimum != 120 || ir.ThicknessMaximum != 60 {
		t.Errorf("Film Iridescence thickness = %v-%v, want the document's minimum 120 and the sampled maximum 60", ir.ThicknessMinimum, ir.ThicknessMaximum)
	}
}

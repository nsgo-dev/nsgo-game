package gltf_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/internal/fuzztest"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func makeTinyPNG(t testing.TB) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	img.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 0, B: 0, A: 255})
	img.SetNRGBA(1, 0, color.NRGBA{R: 0, G: 255, B: 0, A: 255})
	img.SetNRGBA(0, 1, color.NRGBA{R: 0, G: 0, B: 255, A: 255})
	img.SetNRGBA(1, 1, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

const sampleColladaZUp = `<?xml version="1.0" encoding="utf-8"?>
<COLLADA xmlns="http://www.collada.org/2005/11/COLLADASchema" version="1.4.1">
  <asset>
    <unit name="centimeter" meter="0.01"/>
    <up_axis>Z_UP</up_axis>
  </asset>
  <library_images>
    <image id="albedo-img"><init_from>tex/albedo.png</init_from></image>
  </library_images>
  <library_effects>
    <effect id="phong-eff">
      <profile_COMMON>
        <newparam sid="albedo-surf">
          <surface type="2D"><init_from>albedo-img</init_from></surface>
        </newparam>
        <newparam sid="albedo-samp">
          <sampler2D><source>albedo-surf</source></sampler2D>
        </newparam>
        <technique sid="common">
          <phong>
            <emission><color>0.1 0.2 0.3 1</color></emission>
            <diffuse><texture texture="albedo-samp" texcoord="UVMap"/></diffuse>
            <specular><color>0.5 0.5 0.5 1</color></specular>
            <shininess><float>48</float></shininess>
            <transparent opaque="A_ONE"><color>1 1 1 0.5</color></transparent>
            <transparency><float>1.0</float></transparency>
          </phong>
        </technique>
      </profile_COMMON>
    </effect>
    <effect id="unlit-eff">
      <profile_COMMON>
        <technique sid="common">
          <constant>
            <emission><color>0.9 0.4 0.1 1</color></emission>
          </constant>
        </technique>
      </profile_COMMON>
    </effect>
  </library_effects>
  <library_materials>
    <material id="MatPhong" name="MatPhong"><instance_effect url="#phong-eff"/></material>
    <material id="MatUnlit" name="MatUnlit"><instance_effect url="#unlit-eff"/></material>
  </library_materials>
  <library_geometries>
    <geometry id="PolyGeom" name="LShapeAndLine">
      <mesh>
        <source id="pos-src">
          <float_array id="pos-arr" count="18">
            0 0 0   200 0 0   200 0 100   100 0 100   100 0 200   0 0 200
          </float_array>
          <technique_common>
            <accessor source="#pos-arr" count="6" stride="3">
              <param name="X" type="float"/><param name="Y" type="float"/><param name="Z" type="float"/>
            </accessor>
          </technique_common>
        </source>
        <source id="uv-src">
          <float_array id="uv-arr" count="12">
            0 0  1 0  1 0.5  0.5 0.5  0.5 1  0 1
          </float_array>
          <technique_common>
            <accessor source="#uv-arr" count="6" stride="2">
              <param name="S" type="float"/><param name="T" type="float"/>
            </accessor>
          </technique_common>
        </source>
        <source id="col-src">
          <float_array id="col-arr" count="18">
            1 0 0  0 1 0  0 0 1  1 1 0  0 1 1  1 0 1
          </float_array>
          <technique_common>
            <accessor source="#col-arr" count="6" stride="3">
              <param name="R" type="float"/><param name="G" type="float"/><param name="B" type="float"/>
            </accessor>
          </technique_common>
        </source>
        <vertices id="verts">
          <input semantic="POSITION" source="#pos-src"/>
        </vertices>
        <polylist count="1" material="SlotA">
          <input semantic="VERTEX" source="#verts" offset="0"/>
          <input semantic="TEXCOORD" source="#uv-src" offset="1" set="0"/>
          <input semantic="COLOR" source="#col-src" offset="0"/>
          <vcount>6</vcount>
          <p>0 0  1 1  2 2  3 3  4 4  5 5</p>
        </polylist>
        <lines count="1" material="SlotLine">
          <input semantic="VERTEX" source="#verts" offset="0"/>
          <p>0 5</p>
        </lines>
      </mesh>
    </geometry>
  </library_geometries>
  <library_nodes>
    <node id="SharedLeaf" name="SharedLeaf">
      <translate>0 0 100</translate>
      <instance_geometry url="#PolyGeom">
        <bind_material>
          <technique_common>
            <instance_material symbol="SlotA" target="#MatUnlit"/>
          </technique_common>
        </bind_material>
      </instance_geometry>
    </node>
  </library_nodes>
  <library_visual_scenes>
    <visual_scene id="Scene" name="Scene">
      <node id="Root" name="Root">
        <translate>100 0 0</translate>
        <rotate>0 0 1 90</rotate>
        <scale>1 1 1</scale>
        <instance_geometry url="#PolyGeom">
          <bind_material>
            <technique_common>
              <instance_material symbol="SlotA" target="#MatPhong"/>
              <instance_material symbol="SlotLine" target="#MatUnlit"/>
            </technique_common>
          </bind_material>
        </instance_geometry>
        <instance_node url="#SharedLeaf"/>
      </node>
    </visual_scene>
  </library_visual_scenes>
  <scene>
    <instance_visual_scene url="#Scene"/>
  </scene>
</COLLADA>`

func TestLoadColladaHierarchyAxesMaterialsAndPrimitives(t *testing.T) {
	fsys := fstest.MapFS{
		"scene/model.dae":      {Data: []byte(sampleColladaZUp)},
		"scene/tex/albedo.png": {Data: makeTinyPNG(t)},
	}

	doc, err := gltf.LoadModelFS(fsys, "scene/model.dae")
	if err != nil {
		t.Fatalf("LoadModelFS(.dae): %v", err)
	}
	if err := doc.ComputeWorldMatrices(); err != nil {
		t.Fatalf("ComputeWorldMatrices: %v", err)
	}

	// Verify LoadColladaBytes / LoadCollada work without external fs.FS.
	if _, err := gltf.LoadColladaBytes([]byte(sampleColladaZUp)); err != nil {
		t.Fatalf("LoadColladaBytes: %v", err)
	}
	if _, err := gltf.LoadCollada(strings.NewReader(sampleColladaZUp)); err != nil {
		t.Fatalf("LoadCollada: %v", err)
	}

	// Root + SharedLeaf instantiated with different material bindings -> 2 meshes, 2 nodes.
	if len(doc.Nodes) != 2 {
		t.Fatalf("len(Nodes) = %d, want 2", len(doc.Nodes))
	}
	if len(doc.Meshes) != 2 {
		t.Fatalf("len(Meshes) = %d, want 2", len(doc.Meshes))
	}
	if len(doc.Images) != 1 || len(doc.Textures) != 1 {
		t.Fatalf("expected 1 embedded PNG image/texture, got images=%d textures=%d", len(doc.Images), len(doc.Textures))
	}

	// Verify concave 6-gon polylist triangulated into 4 triangles (12 indices) + 1 line primitive.
	rootMesh := doc.Meshes[doc.Nodes[0].Mesh]
	if len(rootMesh.Primitives) != 2 {
		t.Fatalf("len(rootMesh.Primitives) = %d, want 2", len(rootMesh.Primitives))
	}
	polyPrim := rootMesh.Primitives[0]
	if polyPrim.Mode != gltf.ModeTriangles || len(polyPrim.Indices) != 12 {
		t.Fatalf("polylist primitive: mode=%d indices=%d, want triangles with 12 indices", polyPrim.Mode, len(polyPrim.Indices))
	}
	if len(polyPrim.Normals) != len(polyPrim.Positions) || len(polyPrim.TexCoords0) != len(polyPrim.Positions) || len(polyPrim.Colors0) != len(polyPrim.Positions) {
		t.Fatalf("missing attributes on polylist primitive: pos=%d nrm=%d uv=%d col=%d",
			len(polyPrim.Positions), len(polyPrim.Normals), len(polyPrim.TexCoords0), len(polyPrim.Colors0))
	}
	// UV V-flip check: vertex with UV (0, 0) in Collada becomes (0, 1) in glTF.
	if !(math.Abs(float64(polyPrim.TexCoords0[0].Y-1.0)) <= 1e-5) {
		t.Errorf("UV V not flipped: got %v, want (0, 1)", polyPrim.TexCoords0[0])
	}
	// Z_UP + cm (0.01) check: Collada (0, 0, 200) -> glTF (0, +2.0, 0) in local mesh space.
	linePrim := rootMesh.Primitives[1]
	if linePrim.Mode != gltf.ModeLines || len(linePrim.Indices) != 2 {
		t.Fatalf("lines primitive: mode=%d indices=%d, want ModeLines with 2 indices", linePrim.Mode, len(linePrim.Indices))
	}
	pTop := linePrim.Positions[1]
	if !(math.Abs(float64(pTop.X)) <= 1e-5) || !(math.Abs(float64(pTop.Y-2.0)) <= 1e-5) || !(math.Abs(float64(pTop.Z)) <= 1e-5) {
		t.Errorf("Z_UP cm point (0,0,200) mapped to %v, want (0,2,0)", pTop)
	}

	// Verify Phong + transparency material and Constant unlit material.
	phongMat := doc.Materials[polyPrim.Material]
	if phongMat.BaseColorTexture == nil {
		t.Fatal("MatPhong missing baseColorTexture")
	}
	if phongMat.AlphaMode != gltf.AlphaBlend || !(math.Abs(float64(phongMat.BaseColorFactor.W-0.5)) <= 1e-4) {
		t.Errorf("MatPhong alpha unexpected: mode=%s factor=%v", phongMat.AlphaMode, phongMat.BaseColorFactor)
	}
	wantRough := float32(math.Sqrt(2.0 / 50.0)) // shininess=48 -> sqrt(2/(48+2)) = 0.2
	if !(math.Abs(float64(phongMat.RoughnessFactor-wantRough)) <= 1e-4) {
		t.Errorf("MatPhong roughness = %v, want %v", phongMat.RoughnessFactor, wantRough)
	}
	unlitMat := doc.Materials[linePrim.Material]
	if !unlitMat.Unlit {
		t.Errorf("MatUnlit expected Unlit=true")
	}

	// Verify node world transform for SharedLeaf:
	// In Collada Z_UP cm: Root = T(100,0,0) * Rz(90 deg), SharedLeaf = T(0,0,100)
	// Point (0,0,0) in SharedLeaf -> (0,0,100) -> Rz(90) -> (0,0,100) -> T(100,0,0) -> (100,0,100) cm
	// In glTF Y_UP m: (1.0, 1.0, 0.0)!
	leafNode := doc.Nodes[1]
	wp := leafNode.WorldMatrix.TransformPoint(math3d.Vec3{})
	if !(math.Abs(float64(wp.X-1.0)) <= 1e-4) || !(math.Abs(float64(wp.Y-1.0)) <= 1e-4) || !(math.Abs(float64(wp.Z)) <= 1e-4) {
		t.Errorf("SharedLeaf world origin = %v, want (1, 1, 0)", wp)
	}
}

func TestLoadColladaXUpAndPolygonsAndMatrix(t *testing.T) {
	dae := `<?xml version="1.0" encoding="utf-8"?>
<COLLADA xmlns="http://www.collada.org/2005/11/COLLADASchema" version="1.4.1">
  <asset><unit meter="1"/><up_axis>X_UP</up_axis></asset>
  <library_geometries>
    <geometry id="g1">
      <mesh>
        <source id="p">
          <float_array id="pa" count="12">1 0 0  1 1 0  1 1 1  1 0 1</float_array>
          <technique_common><accessor source="#pa" count="4" stride="3"/></technique_common>
        </source>
        <vertices id="v"><input semantic="POSITION" source="#p"/></vertices>
        <polygons count="1">
          <input semantic="VERTEX" source="#v" offset="0"/>
          <p>0 1 2 3</p>
        </polygons>
      </mesh>
    </geometry>
  </library_geometries>
  <library_visual_scenes>
    <visual_scene id="s">
      <node id="n1">
        <matrix>
          1 0 0 2
          0 1 0 3
          0 0 1 4
          0 0 0 1
        </matrix>
        <instance_geometry url="#g1"/>
      </node>
    </visual_scene>
  </library_visual_scenes>
  <scene><instance_visual_scene url="#s"/></scene>
</COLLADA>`

	doc, err := gltf.LoadColladaBytes([]byte(dae))
	if err != nil {
		t.Fatalf("LoadColladaBytes: %v", err)
	}
	if err := doc.ComputeWorldMatrices(); err != nil {
		t.Fatalf("ComputeWorldMatrices: %v", err)
	}
	// X_UP maps (x, y, z) -> (-y, x, z).
	// Quad vertices (1, [0..1], [0..1]) + matrix translation (2, 3, 4) = (3, [3..4], [4..5]) in X_UP,
	// which maps to ([-4..-3], 3, [4..5]) in glTF Y_UP.
	box := math3d.AABBEmpty()
	for _, p := range doc.Meshes[0].Primitives[0].Positions {
		box = box.ExpandPoint(doc.Nodes[0].WorldMatrix.TransformPoint(p))
	}
	wantMin := math3d.Vec3{X: -4, Y: 3, Z: 4}
	wantMax := math3d.Vec3{X: -3, Y: 3, Z: 5}
	if !(math.Abs(float64(box.Min.X-wantMin.X)) <= 1e-4) || !(math.Abs(float64(box.Min.Y-wantMin.Y)) <= 1e-4) || !(math.Abs(float64(box.Min.Z-wantMin.Z)) <= 1e-4) ||
		!(math.Abs(float64(box.Max.X-wantMax.X)) <= 1e-4) || !(math.Abs(float64(box.Max.Y-wantMax.Y)) <= 1e-4) || !(math.Abs(float64(box.Max.Z-wantMax.Z)) <= 1e-4) {
		t.Errorf("X_UP world AABB = [%v, %v], want [%v, %v]", box.Min, box.Max, wantMin, wantMax)
	}
}

func TestLoadColladaRejectsMalformedAndAdversarial(t *testing.T) {
	t.Run("xxe_rejected", func(t *testing.T) {
		xxe := `<?xml version="1.0"?><!DOCTYPE COLLADA [<!ENTITY xxe SYSTEM "file:///etc/passwd">]><COLLADA/>`
		if _, err := gltf.LoadColladaBytes([]byte(xxe)); err == nil || !strings.Contains(err.Error(), "DOCTYPE") {
			t.Fatalf("expected DOCTYPE error, got %v", err)
		}
	})

	t.Run("instance_node_cycle_rejected", func(t *testing.T) {
		cycle := `<COLLADA>
  <library_nodes>
    <node id="A"><instance_node url="#B"/></node>
    <node id="B"><instance_node url="#A"/></node>
  </library_nodes>
  <library_visual_scenes>
    <visual_scene id="S"><node id="R"><instance_node url="#A"/></node></visual_scene>
  </library_visual_scenes>
  <scene><instance_visual_scene url="#S"/></scene>
</COLLADA>`
		if _, err := gltf.LoadColladaBytes([]byte(cycle)); err == nil || !strings.Contains(err.Error(), "cycle") {
			t.Fatalf("expected cycle error, got %v", err)
		}
	})

	t.Run("texture_path_traversal_rejected", func(t *testing.T) {
		trav := `<COLLADA>
  <library_images><image id="img"><init_from>../../etc/passwd.png</init_from></image></library_images>
  <library_effects><effect id="e"><profile_COMMON><technique sid="c"><lambert><diffuse><texture texture="img"/></diffuse></lambert></technique></profile_COMMON></effect></library_effects>
  <library_materials><material id="m"><instance_effect url="#e"/></material></library_materials>
  <library_geometries><geometry id="g"><mesh>
    <source id="p"><float_array id="pa" count="9">0 0 0 1 0 0 0 1 0</float_array><technique_common><accessor source="#pa" count="3" stride="3"/></technique_common></source>
    <vertices id="v"><input semantic="POSITION" source="#p"/></vertices>
    <triangles count="1" material="m"><input semantic="VERTEX" source="#v" offset="0"/><p>0 1 2</p></triangles>
  </mesh></geometry></library_geometries>
  <library_visual_scenes><visual_scene id="s"><node id="n"><instance_geometry url="#g"/></node></visual_scene></library_visual_scenes>
  <scene><instance_visual_scene url="#s"/></scene>
</COLLADA>`
		fsys := fstest.MapFS{"sub/model.dae": {Data: []byte(trav)}}
		if _, err := gltf.LoadColladaFS(fsys, "sub/model.dae"); err == nil || !strings.Contains(err.Error(), "escapes") {
			t.Fatalf("expected path traversal rejection, got %v", err)
		}
	})

	t.Run("invalid_up_axis_and_oob_index", func(t *testing.T) {
		badAxis := `<COLLADA><asset><up_axis>W_UP</up_axis></asset></COLLADA>`
		if _, err := gltf.LoadColladaBytes([]byte(badAxis)); err == nil {
			t.Fatal("expected error for unsupported up_axis")
		}
		oob := `<COLLADA><library_geometries><geometry id="g"><mesh>
  <source id="p"><float_array id="pa" count="6">0 0 0 1 0 0</float_array><technique_common><accessor source="#pa" count="2" stride="3"/></technique_common></source>
  <vertices id="v"><input semantic="POSITION" source="#p"/></vertices>
  <triangles count="1"><input semantic="VERTEX" source="#v" offset="0"/><p>0 1 99</p></triangles>
</mesh></geometry></library_geometries></COLLADA>`
		if _, err := gltf.LoadColladaBytes([]byte(oob)); err == nil {
			t.Fatal("expected error for out-of-range vertex index")
		}
	})

	t.Run("overflow_offsets_tiny_unit_and_short_stride_rejected", func(t *testing.T) {
		hugeInputOff := `<COLLADA><library_geometries><geometry id="g"><mesh>
  <source id="p"><float_array id="pa" count="9">0 0 0 1 0 0 0 1 0</float_array><technique_common><accessor source="#pa" count="3" stride="3"/></technique_common></source>
  <vertices id="v"><input semantic="POSITION" source="#p"/></vertices>
  <triangles count="1"><input semantic="VERTEX" source="#v" offset="999999999999999999"/><p>0 1 2</p></triangles>
</mesh></geometry></library_geometries></COLLADA>`
		if _, err := gltf.LoadColladaBytes([]byte(hugeInputOff)); err == nil {
			t.Fatal("expected error for huge <input offset>")
		}

		hugeAccOff := `<COLLADA><library_geometries><geometry id="g"><mesh>
  <source id="p"><float_array id="pa" count="9">0 0 0 1 0 0 0 1 0</float_array><technique_common><accessor source="#pa" count="3" offset="9223372036854775800" stride="3"/></technique_common></source>
  <vertices id="v"><input semantic="POSITION" source="#p"/></vertices>
  <triangles count="1"><input semantic="VERTEX" source="#v" offset="0"/><p>0 1 2</p></triangles>
</mesh></geometry></library_geometries></COLLADA>`
		if _, err := gltf.LoadColladaBytes([]byte(hugeAccOff)); err == nil {
			t.Fatal("expected error for huge <accessor offset>")
		}

		shortStride := `<COLLADA><library_geometries><geometry id="g"><mesh>
  <source id="p"><float_array id="pa" count="9">0 0 0 1 0 0 0 1 0</float_array><technique_common><accessor source="#pa" count="3" stride="2"/></technique_common></source>
  <vertices id="v"><input semantic="POSITION" source="#p"/></vertices>
  <triangles count="1"><input semantic="VERTEX" source="#v" offset="0"/><p>0 1 2</p></triangles>
</mesh></geometry></library_geometries></COLLADA>`
		if _, err := gltf.LoadColladaBytes([]byte(shortStride)); err == nil {
			t.Fatal("expected error for POSITION source stride < 3")
		}

		tinyUnit := `<COLLADA><asset><unit meter="1e-320"/></asset></COLLADA>`
		if _, err := gltf.LoadColladaBytes([]byte(tinyUnit)); err == nil {
			t.Fatal("expected error for tiny <unit meter=1e-320>")
		}
	})
}

func TestLoadColladaImageInitFromURI(t *testing.T) {
	daeWithImage := func(initFrom string) []byte {
		return []byte(`<COLLADA>
  <library_images><image id="img"><init_from>` + initFrom + `</init_from></image></library_images>
  <library_effects><effect id="e"><profile_COMMON><technique sid="c"><lambert><diffuse><texture texture="img"/></diffuse></lambert></technique></profile_COMMON></effect></library_effects>
  <library_materials><material id="m"><instance_effect url="#e"/></material></library_materials>
  <library_geometries><geometry id="g"><mesh>
    <source id="p"><float_array id="pa" count="9">0 0 0 1 0 0 0 1 0</float_array><technique_common><accessor source="#pa" count="3" stride="3"/></technique_common></source>
    <vertices id="v"><input semantic="POSITION" source="#p"/></vertices>
    <triangles count="1" material="m"><input semantic="VERTEX" source="#v" offset="0"/><p>0 1 2</p></triangles>
  </mesh></geometry></library_geometries>
  <library_visual_scenes><visual_scene id="s"><node id="n"><instance_geometry url="#g"/></node></visual_scene></library_visual_scenes>
  <scene><instance_visual_scene url="#s"/></scene>
</COLLADA>`)
	}
	pngData := makeTinyPNG(t)
	cases := []struct {
		name     string
		initFrom string
		files    []string
		wantTex  bool
	}{
		{"percent_encoded_relative", "tex/wood%20grain.png", []string{"models/tex/wood grain.png"}, true},
		{"file_uri_windows_drive", "file:///C:/proj/tex/wood%20grain.png", []string{"models/wood grain.png"}, true},
		{"file_uri_localhost", "file://localhost/home/me/wood.png", []string{"models/wood.png"}, true},
		{"file_uri_relative", "file:tex/wood.png", []string{"models/tex/wood.png"}, true},
		{"windows_backslash_path", `C:\proj\tex\wood.png`, []string{"models/wood.png"}, true},
		{"rooted_path", "/abs/tex/wood.png", []string{"models/wood.png"}, true},
		{"absolute_missing_skips_texture", "file:///C:/proj/tex/missing.png", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fsys := fstest.MapFS{"models/m.dae": {Data: daeWithImage(tc.initFrom)}}
			for _, name := range tc.files {
				fsys[name] = &fstest.MapFile{Data: pngData}
			}
			doc, err := gltf.LoadColladaFS(fsys, "models/m.dae")
			if err != nil {
				t.Fatalf("LoadColladaFS: %v", err)
			}
			if len(doc.Materials) != 1 {
				t.Fatalf("len(Materials) = %d, want 1", len(doc.Materials))
			}
			if got := doc.Materials[0].BaseColorTexture != nil; got != tc.wantTex {
				t.Fatalf("BaseColorTexture present = %v, want %v", got, tc.wantTex)
			}
		})
	}
}

func TestLoadColladaConstantEmissionTexAndOpaqueModes(t *testing.T) {
	dae := `<?xml version="1.0" encoding="utf-8"?>
<COLLADA xmlns="http://www.collada.org/2005/11/COLLADASchema" version="1.5.0">
  <library_images>
    <image id="img1"><init_from><ref>tex/emit.png</ref><extra>ignored-text</extra></init_from></image>
  </library_images>
  <library_effects>
    <effect id="e-const">
      <profile_COMMON>
        <technique sid="c">
          <constant>
            <emission><texture texture="img1" texcoord="UV0"/></emission>
          </constant>
        </technique>
      </profile_COMMON>
    </effect>
    <effect id="e-rgbzero">
      <profile_COMMON><technique sid="c"><lambert>
        <diffuse><color>1 1 1 1</color></diffuse>
        <transparent opaque="RGB_ZERO"><color>0.5 0.5 0.5 1</color></transparent>
        <transparency><float>0.5</float></transparency>
      </lambert></technique></profile_COMMON>
    </effect>
    <effect id="e-rgbone">
      <profile_COMMON><technique sid="c"><lambert>
        <diffuse><color>1 1 1 1</color></diffuse>
        <transparent opaque="RGB_ONE"><color>0.5 0.5 0.5 1</color></transparent>
        <transparency><float>0.5</float></transparency>
      </lambert></technique></profile_COMMON>
    </effect>
    <effect id="e-azero">
      <profile_COMMON><technique sid="c"><lambert>
        <diffuse><color>1 1 1 1</color></diffuse>
        <transparent opaque="A_ZERO"><color>1 1 1 0.4</color></transparent>
        <transparency><float>1.0</float></transparency>
      </lambert></technique></profile_COMMON>
    </effect>
  </library_effects>
  <library_materials>
    <material id="m-const"><instance_effect url="#e-const"/></material>
    <material id="m-rgbzero"><instance_effect url="#e-rgbzero"/></material>
    <material id="m-rgbone"><instance_effect url="#e-rgbone"/></material>
    <material id="m-azero"><instance_effect url="#e-azero"/></material>
  </library_materials>
  <library_geometries>
    <geometry id="g">
      <mesh>
        <source id="p"><float_array id="pa" count="9">0 0 0 1 0 0 0 1 0</float_array><technique_common><accessor source="#pa" count="3" stride="3"/></technique_common></source>
        <vertices id="v"><input semantic="POSITION" source="#p"/></vertices>
        <triangles count="1" material="m-const"><input semantic="VERTEX" source="#v" offset="0"/><p>0 1 2</p></triangles>
        <triangles count="1" material="m-rgbzero"><input semantic="VERTEX" source="#v" offset="0"/><p>0 1 2</p></triangles>
        <triangles count="1" material="m-rgbone"><input semantic="VERTEX" source="#v" offset="0"/><p>0 1 2</p></triangles>
        <triangles count="1" material="m-azero"><input semantic="VERTEX" source="#v" offset="0"/><p>0 1 2</p></triangles>
      </mesh>
    </geometry>
  </library_geometries>
</COLLADA>`
	fsys := fstest.MapFS{
		"m.dae":        {Data: []byte(dae)},
		"tex/emit.png": {Data: makeTinyPNG(t)},
	}
	doc, err := gltf.LoadColladaFS(fsys, "m.dae")
	if err != nil {
		t.Fatalf("LoadColladaFS: %v", err)
	}
	if len(doc.Materials) != 4 {
		t.Fatalf("len(Materials) = %d, want 4", len(doc.Materials))
	}
	mc := doc.Materials[0]
	if !mc.Unlit || mc.BaseColorTexture == nil || mc.EmissiveTexture != nil || mc.EmissiveFactor != (math3d.Vec3{}) {
		t.Errorf("<constant> emission texture material unexpected: %+v", mc)
	}
	// RGB_ZERO: alpha = 1 - 0.5*0.5 = 0.75
	if !(math.Abs(float64(doc.Materials[1].BaseColorFactor.W-0.75)) <= 1e-4) {
		t.Errorf("RGB_ZERO alpha = %v, want 0.75", doc.Materials[1].BaseColorFactor.W)
	}
	// RGB_ONE: alpha = 0.5*0.5 = 0.25
	if !(math.Abs(float64(doc.Materials[2].BaseColorFactor.W-0.25)) <= 1e-4) {
		t.Errorf("RGB_ONE alpha = %v, want 0.25", doc.Materials[2].BaseColorFactor.W)
	}
	// A_ZERO: alpha = 1 - 0.4*1.0 = 0.6
	if !(math.Abs(float64(doc.Materials[3].BaseColorFactor.W-0.6)) <= 1e-4) {
		t.Errorf("A_ZERO alpha = %v, want 0.6", doc.Materials[3].BaseColorFactor.W)
	}
}

func FuzzLoadCollada(f *testing.F) {
	f.Add([]byte(sampleColladaZUp))
	f.Add([]byte{})
	f.Add([]byte(`<COLLADA/>`))
	f.Add([]byte(`<!DOCTYPE COLLADA><COLLADA/>`))

	f.Fuzz(func(t *testing.T, data []byte) {
		var (
			doc *gltf.Document
			err error
		)
		fuzztest.CheckAlloc(t, "LoadColladaBytes", len(data), 1024, 16<<20, func() {
			doc, err = gltf.LoadColladaBytes(data)
		})
		if err != nil || doc == nil {
			return
		}
		_ = doc.ComputeWorldMatrices()
	})
}

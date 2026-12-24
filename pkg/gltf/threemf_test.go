package gltf_test

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"fmt"
	"io"
	"math"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/internal/fuzztest"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func buildTest3MFZip(t testing.TB, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func makeRich3MFBytes(t testing.TB) []byte {
	t.Helper()
	rels := `<?xml version="1.0" encoding="UTF-8"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Target="/3D/custom.model" Id="rel0" Type="http://schemas.microsoft.com/3dmanufacturing/2013/01/3dmodel"/>
</Relationships>`

	rootModel := `<?xml version="1.0" encoding="UTF-8"?>
<model unit="centimeter" xml:lang="en-US"
  xmlns="http://schemas.microsoft.com/3dmanufacturing/core/2015/02"
  xmlns:m="http://schemas.microsoft.com/3dmanufacturing/material/2015/02"
  xmlns:p="http://schemas.microsoft.com/3dmanufacturing/production/2015/06">
  <resources>
    <basematerials id="1">
      <base name="Red" displaycolor="#FF0000"/>
      <base name="GlassGreen" displaycolor="#00FF0080"/>
    </basematerials>
    <m:colorgroup id="2">
      <m:color color="#FF0000FF"/>
      <m:color color="#00FF00FF"/>
      <m:color color="#0000FFFF"/>
    </m:colorgroup>
    <object id="10" name="TriMesh" type="model" pid="1" pindex="0">
      <mesh>
        <vertices>
          <vertex x="0" y="0" z="0"/>
          <vertex x="100" y="0" z="0"/>
          <vertex x="0" y="100" z="0"/>
          <vertex x="100" y="100" z="0"/>
        </vertices>
        <triangles>
          <triangle v1="0" v2="1" v3="2"/>
          <triangle v1="1" v2="3" v3="2" pid="1" p1="1"/>
          <triangle v1="0" v2="2" v3="3" pid="2" p1="0" p2="1" p3="2"/>
        </triangles>
      </mesh>
    </object>
    <object id="20" name="Assembly" type="model">
      <components>
        <component objectid="10" transform="1 0 0 0 1 0 0 0 1 10 20 30"/>
        <component objectid="30" p:path="/3D/Objects/sub.model" transform="0 1 0 -1 0 0 0 0 1 0 0 50"/>
      </components>
    </object>
  </resources>
  <build>
    <item objectid="20" transform="1 0 0 0 1 0 0 0 1 100 0 0"/>
  </build>
</model>`

	subModel := `<?xml version="1.0" encoding="UTF-8"?>
<model unit="meter" xmlns="http://schemas.microsoft.com/3dmanufacturing/core/2015/02">
  <resources>
    <object id="30" name="SubTri" type="model">
      <mesh>
        <vertices>
          <vertex x="0" y="0" z="0"/>
          <vertex x="1" y="0" z="0"/>
          <vertex x="0" y="0" z="1"/>
        </vertices>
        <triangles>
          <triangle v1="0" v2="1" v3="2"/>
        </triangles>
      </mesh>
    </object>
  </resources>
  <build/>
</model>`

	return buildTest3MFZip(t, map[string]string{
		"_rels/.rels":          rels,
		"3D/custom.model":      rootModel,
		"3D/Objects/sub.model": subModel,
	})
}

func TestLoad3MFMultiComponentUnitsAndMaterials(t *testing.T) {
	data := makeRich3MFBytes(t)

	doc, err := gltf.Load3MFBytes(data)
	if err != nil {
		t.Fatalf("Load3MFBytes: %v", err)
	}
	if err := doc.ComputeWorldMatrices(); err != nil {
		t.Fatalf("ComputeWorldMatrices: %v", err)
	}

	// Verify Load3MF(io.Reader), Load3MFFS, and LoadModelFS dispatch.
	if _, err := gltf.Load3MF(bytes.NewReader(data)); err != nil {
		t.Fatalf("Load3MF: %v", err)
	}
	fsys := fstest.MapFS{"models/part.3MF": {Data: data}}
	docFS, err := gltf.LoadModelFS(fsys, "models/part.3MF")
	if err != nil {
		t.Fatalf("LoadModelFS(.3MF): %v", err)
	}
	if len(docFS.Meshes) != len(doc.Meshes) || len(docFS.Nodes) != len(doc.Nodes) {
		t.Fatalf("LoadModelFS mismatch: meshes=%d/%d nodes=%d/%d", len(docFS.Meshes), len(doc.Meshes), len(docFS.Nodes), len(doc.Nodes))
	}

	// Expect 2 meshes (TriMesh + SubTri) and 3 nodes (Assembly -> TriMesh, SubTri).
	if len(doc.Meshes) != 2 {
		t.Fatalf("len(Meshes) = %d, want 2", len(doc.Meshes))
	}
	if len(doc.Nodes) != 3 {
		t.Fatalf("len(Nodes) = %d, want 3", len(doc.Nodes))
	}

	// Check TriMesh primitives: 2 material groups (Red, GlassGreen) + 1 vertex-color group.
	triMesh := doc.Meshes[0]
	if len(triMesh.Primitives) != 3 {
		t.Fatalf("len(TriMesh.Primitives) = %d, want 3", len(triMesh.Primitives))
	}
	foundRed, foundGreen, foundVCol := false, false, false
	for _, p := range triMesh.Primitives {
		if len(p.Normals) != len(p.Positions) {
			t.Fatalf("missing normals on 3MF primitive")
		}
		if p.Material >= 0 {
			m := doc.Materials[p.Material]
			switch m.Name {
			case "Red":
				foundRed = true
				if !(math.Abs(float64(m.BaseColorFactor.X-1)) <= 1e-4) || !(m.BaseColorFactor.Y <= 1e-4) || m.AlphaMode != gltf.AlphaOpaque {
					t.Errorf("Red material unexpected: %+v", m)
				}
			case "GlassGreen":
				foundGreen = true
				if !(math.Abs(float64(m.BaseColorFactor.Y-1)) <= 1e-4) || !(math.Abs(float64(m.BaseColorFactor.W-128.0/255.0)) <= 1e-3) || m.AlphaMode != gltf.AlphaBlend {
					t.Errorf("GlassGreen material unexpected: %+v", m)
				}
			}
		} else if len(p.Colors0) == 3 {
			foundVCol = true
			if !(p.Colors0[0].X >= 0.99) || !(p.Colors0[1].Y >= 0.99) || !(p.Colors0[2].Z >= 0.99) {
				t.Errorf("unexpected colorgroup Colors0: %+v", p.Colors0)
			}
		}
	}
	if !foundRed || !foundGreen || !foundVCol {
		t.Fatalf("missing expected primitive groups: red=%v green=%v vcol=%v", foundRed, foundGreen, foundVCol)
	}

	// Verify unit scaling (centimeter -> 0.01 m) and 3MF row-vector affine transform composition:
	// Assembly item translate = (100, 0, 0) cm = (1.0, 0, 0) m
	// Component 10 translate = (10, 20, 30) cm = (0.1, 0.2, 0.3) m
	// Total world translation for node 1 (TriMesh) = (1.1, 0.2, 0.3) m
	triNode := doc.Nodes[1]
	wp := triNode.WorldMatrix.TransformPoint(math3d.Vec3{X: 1, Y: 0, Z: 0}) // vertex (100,0,0) cm = (1,0,0) m
	want := math3d.Vec3{X: 2.1, Y: 0.2, Z: 0.3}
	if !(math.Abs(float64(wp.X-want.X)) <= 1e-4) || !(math.Abs(float64(wp.Y-want.Y)) <= 1e-4) || !(math.Abs(float64(wp.Z-want.Z)) <= 1e-4) {
		t.Errorf("TriMesh world point = %v, want %v", wp, want)
	}

	// Component 30 (SubTri, in meters) has 3MF transform:
	// [0 1 0; -1 0 0; 0 0 1; 0 0 50cm] -> [x y z 1]*M = (-y, x, z + 0.5)
	// Followed by Assembly item translate (+1.0, 0, 0):
	// Point (1, 0, 0) -> (0, 1, 0.5) -> (1.0, 1.0, 0.5)
	subNode := doc.Nodes[2]
	subWP := subNode.WorldMatrix.TransformPoint(math3d.Vec3{X: 1, Y: 0, Z: 0})
	wantSub := math3d.Vec3{X: 1.0, Y: 1.0, Z: 0.5}
	if !(math.Abs(float64(subWP.X-wantSub.X)) <= 1e-4) || !(math.Abs(float64(subWP.Y-wantSub.Y)) <= 1e-4) || !(math.Abs(float64(subWP.Z-wantSub.Z)) <= 1e-4) {
		t.Errorf("SubTri world point = %v, want %v", subWP, wantSub)
	}
}

func TestLoad3MFUnitConversions(t *testing.T) {
	cases := []struct {
		unit  string
		scale float32
	}{
		{"", 0.001},
		{"micron", 1e-6},
		{"millimeter", 0.001},
		{"centimeter", 0.01},
		{"inch", 0.0254},
		{"foot", 0.3048},
		{"meter", 1.0},
	}
	for _, tc := range cases {
		unitAttr := ""
		if tc.unit != "" {
			unitAttr = ` unit="` + tc.unit + `"`
		}
		xmlStr := `<?xml version="1.0" encoding="UTF-8"?>
<model` + unitAttr + ` xmlns="http://schemas.microsoft.com/3dmanufacturing/core/2015/02">
  <resources>
    <object id="1" type="model">
      <mesh>
        <vertices>
          <vertex x="0" y="0" z="0"/>
          <vertex x="10" y="0" z="0"/>
          <vertex x="0" y="10" z="0"/>
        </vertices>
        <triangles><triangle v1="0" v2="1" v3="2"/></triangles>
      </mesh>
    </object>
  </resources>
  <build><item objectid="1"/></build>
</model>`
		data := buildTest3MFZip(t, map[string]string{"3D/3dmodel.model": xmlStr})
		doc, err := gltf.Load3MFBytes(data)
		if err != nil {
			t.Fatalf("unit=%q: %v", tc.unit, err)
		}
		got := doc.Meshes[0].Primitives[0].Positions[1].X
		want := 10 * tc.scale
		if !(math.Abs(float64(got-want)) <= 1e-6) {
			t.Errorf("unit=%q: vertex X = %v, want %v", tc.unit, got, want)
		}
	}
}

func TestLoad3MFRejectsMalformedAndAdversarial(t *testing.T) {
	t.Run("empty_and_invalid_zip", func(t *testing.T) {
		if _, err := gltf.Load3MFBytes(nil); err == nil {
			t.Fatal("expected error on empty input")
		}
		if _, err := gltf.Load3MFBytes([]byte("not a zip")); err == nil {
			t.Fatal("expected error on non-zip")
		}
		if _, err := gltf.Load3MF(nil); err == nil {
			t.Fatal("expected error on nil reader")
		}
	})

	t.Run("xxe_doctype_rejected", func(t *testing.T) {
		xxe := `<?xml version="1.0"?>
<!DOCTYPE model [<!ENTITY xxe SYSTEM "file:///etc/passwd">]>
<model xmlns="http://schemas.microsoft.com/3dmanufacturing/core/2015/02"><resources/><build/></model>`
		data := buildTest3MFZip(t, map[string]string{"3D/3dmodel.model": xxe})
		if _, err := gltf.Load3MFBytes(data); err == nil || !strings.Contains(err.Error(), "DOCTYPE") {
			t.Fatalf("expected DOCTYPE rejection, got %v", err)
		}
	})

	t.Run("component_cycle_rejected", func(t *testing.T) {
		cycle := `<?xml version="1.0"?>
<model xmlns="http://schemas.microsoft.com/3dmanufacturing/core/2015/02">
  <resources>
    <object id="1"><components><component objectid="2"/></components></object>
    <object id="2"><components><component objectid="1"/></components></object>
  </resources>
  <build><item objectid="1"/></build>
</model>`
		data := buildTest3MFZip(t, map[string]string{"3D/3dmodel.model": cycle})
		if _, err := gltf.Load3MFBytes(data); err == nil || !strings.Contains(err.Error(), "cycle") {
			t.Fatalf("expected cycle error, got %v", err)
		}
	})

	t.Run("oob_vertex_and_material_rejected", func(t *testing.T) {
		oobVert := `<?xml version="1.0"?>
<model xmlns="http://schemas.microsoft.com/3dmanufacturing/core/2015/02">
  <resources>
    <object id="1"><mesh>
      <vertices><vertex x="0" y="0" z="0"/><vertex x="1" y="0" z="0"/></vertices>
      <triangles><triangle v1="0" v2="1" v3="5"/></triangles>
    </mesh></object>
  </resources>
  <build><item objectid="1"/></build>
</model>`
		data := buildTest3MFZip(t, map[string]string{"3D/3dmodel.model": oobVert})
		if _, err := gltf.Load3MFBytes(data); err == nil {
			t.Fatal("expected error for out-of-range triangle vertex")
		}
	})

	t.Run("zip_bomb_entry_rejected", func(t *testing.T) {
		// Create a highly compressed 65 MiB entry (compresses to ~65 KiB in ZIP).
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		zw.RegisterCompressor(zip.Deflate, func(out io.Writer) (io.WriteCloser, error) {
			return flate.NewWriter(out, flate.BestSpeed)
		})
		w, err := zw.Create("3D/3dmodel.model")
		if err != nil {
			t.Fatal(err)
		}
		chunk := bytes.Repeat([]byte(" "), 1<<20)
		for range 65 {
			if _, err := w.Write(chunk); err != nil {
				t.Fatal(err)
			}
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := gltf.Load3MFBytes(buf.Bytes()); err == nil {
			t.Fatal("expected zip bomb rejection")
		}
	})

	t.Run("uint32_truncation_vertex_index_rejected", func(t *testing.T) {
		wrap := `<?xml version="1.0"?>
<model xmlns="http://schemas.microsoft.com/3dmanufacturing/core/2015/02">
  <resources>
    <object id="1"><mesh>
      <vertices><vertex x="0" y="0" z="0"/><vertex x="1" y="0" z="0"/><vertex x="0" y="1" z="0"/></vertices>
      <triangles><triangle v1="4294967296" v2="1" v3="2"/></triangles>
    </mesh></object>
  </resources>
  <build><item objectid="1"/></build>
</model>`
		data := buildTest3MFZip(t, map[string]string{"3D/3dmodel.model": wrap})
		if _, err := gltf.Load3MFBytes(data); err == nil {
			t.Fatal("expected error for v1=4294967296 (uint32 wrap)")
		}
	})

	t.Run("duplicate_resource_id_and_pid_without_p1_rejected", func(t *testing.T) {
		dupRes := `<?xml version="1.0"?>
<model xmlns="http://schemas.microsoft.com/3dmanufacturing/core/2015/02">
  <resources>
    <basematerials id="1"><base name="A" displaycolor="#FF0000"/></basematerials>
    <basematerials id="1"><base name="B" displaycolor="#00FF00"/></basematerials>
    <object id="2"><mesh>
      <vertices><vertex x="0" y="0" z="0"/><vertex x="1" y="0" z="0"/><vertex x="0" y="1" z="0"/></vertices>
      <triangles><triangle v1="0" v2="1" v3="2"/></triangles>
    </mesh></object>
  </resources>
  <build><item objectid="2"/></build>
</model>`
		if _, err := gltf.Load3MFBytes(buildTest3MFZip(t, map[string]string{"3D/3dmodel.model": dupRes})); err == nil {
			t.Fatal("expected error for duplicate resource id")
		}

		pidNoP1 := `<?xml version="1.0"?>
<model xmlns="http://schemas.microsoft.com/3dmanufacturing/core/2015/02">
  <resources>
    <basematerials id="1"><base name="A" displaycolor="#FF0000"/></basematerials>
    <basematerials id="2"><base name="B" displaycolor="#00FF00"/></basematerials>
    <object id="3" pid="1" pindex="0"><mesh>
      <vertices><vertex x="0" y="0" z="0"/><vertex x="1" y="0" z="0"/><vertex x="0" y="1" z="0"/></vertices>
      <triangles><triangle v1="0" v2="1" v3="2" pid="2"/></triangles>
    </mesh></object>
  </resources>
  <build><item objectid="3"/></build>
</model>`
		if _, err := gltf.Load3MFBytes(buildTest3MFZip(t, map[string]string{"3D/3dmodel.model": pidNoP1})); err == nil {
			t.Fatal("expected error for triangle pid without p1")
		}
	})

	t.Run("diamond_dag_node_limit_rejected", func(t *testing.T) {
		var sb strings.Builder
		sb.WriteString(`<?xml version="1.0"?><model xmlns="http://schemas.microsoft.com/3dmanufacturing/core/2015/02"><resources>`)
		sb.WriteString(`<object id="1"><mesh><vertices><vertex x="0" y="0" z="0"/><vertex x="1" y="0" z="0"/><vertex x="0" y="1" z="0"/></vertices><triangles><triangle v1="0" v2="1" v3="2"/></triangles></mesh></object>`)
		// 20-level binary diamond DAG -> 2^20 = 1,048,576 nodes > max3MFNodes (250,000).
		for id := 2; id <= 21; id++ {
			fmt.Fprintf(&sb, `<object id="%d"><components><component objectid="%d"/><component objectid="%d"/></components></object>`, id, id-1, id-1)
		}
		sb.WriteString(`</resources><build><item objectid="21"/></build></model>`)
		data := buildTest3MFZip(t, map[string]string{"3D/3dmodel.model": sb.String()})
		if _, err := gltf.Load3MFBytes(data); err == nil || !strings.Contains(err.Error(), "node count") {
			t.Fatalf("expected node count limit error on diamond DAG, got %v", err)
		}
	})
}

func TestLoad3MFColorGroupAlphaBlendAndReflection(t *testing.T) {
	xmlStr := `<?xml version="1.0" encoding="UTF-8"?>
<model unit="meter"
  xmlns="http://schemas.microsoft.com/3dmanufacturing/core/2015/02"
  xmlns:m="http://schemas.microsoft.com/3dmanufacturing/material/2015/02">
  <resources>
    <m:colorgroup id="5">
      <m:color color="#FF000080"/>
      <m:color color="#00FF00FF"/>
      <m:color color="#0000FF40"/>
    </m:colorgroup>
    <object id="1" type="model">
      <mesh>
        <vertices>
          <vertex x="0" y="0" z="0"/>
          <vertex x="1" y="0" z="0"/>
          <vertex x="0" y="1" z="0"/>
        </vertices>
        <triangles>
          <triangle v1="0" v2="1" v3="2" pid="5" p1="0" p2="1" p3="2"/>
        </triangles>
      </mesh>
    </object>
  </resources>
  <build>
    <item objectid="1" transform="-1 0 0 0 1 0 0 0 1 0 0 0"/>
  </build>
</model>`
	doc, err := gltf.Load3MFBytes(buildTest3MFZip(t, map[string]string{"3D/3dmodel.model": xmlStr}))
	if err != nil {
		t.Fatalf("Load3MFBytes: %v", err)
	}
	if err := doc.ComputeWorldMatrices(); err != nil {
		t.Fatalf("ComputeWorldMatrices: %v", err)
	}
	prim := doc.Meshes[0].Primitives[0]
	if prim.Material < 0 || doc.Materials[prim.Material].AlphaMode != gltf.AlphaBlend {
		t.Fatalf("expected BLEND material for translucent colorgroup primitive, got mat=%d", prim.Material)
	}
	if det := doc.Nodes[0].WorldMatrix.Det(); !(det < 0) {
		t.Errorf("expected negative determinant on mirrored build item, got %v", det)
	}
}

func FuzzLoad3MF(f *testing.F) {
	f.Add(makeRich3MFBytes(f))
	f.Add([]byte{})
	f.Add([]byte("PK\x03\x04"))
	f.Add(buildTest3MFZip(f, map[string]string{
		"3D/3dmodel.model": `<model><resources><object id="1"><components><component objectid="1"/></components></object></resources><build><item objectid="1"/></build></model>`,
	}))

	f.Fuzz(func(t *testing.T, data []byte) {
		var (
			doc *gltf.Document
			err error
		)
		fuzztest.CheckAlloc(t, "Load3MFBytes", len(data), 1024, 16<<20, func() {
			doc, err = gltf.Load3MFBytes(data)
		})
		if err != nil || doc == nil {
			return
		}
		_ = doc.ComputeWorldMatrices()
	})
}

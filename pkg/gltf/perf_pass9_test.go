package gltf

import (
	"bytes"
	"slices"
	"testing"
	"testing/fstest"
)

func TestLoadFSCompactBuffersAndSharedZeroMorphTargets(t *testing.T) {
	glb := buildMorphedSharedMultiPrimGLB(t, 256, 12, 2)
	fsys := fstest.MapFS{"char.glb": {Data: glb}}

	full, err := LoadFS(fsys, "char.glb")
	if err != nil {
		t.Fatalf("LoadFS: %v", err)
	}
	compact, err := LoadFSWithOptions(fsys, "char.glb", LoadOptions{CompactBuffers: true})
	if err != nil {
		t.Fatalf("LoadFSWithOptions(CompactBuffers): %v", err)
	}

	// Verify compacted buffer is dramatically smaller than full BIN chunk while keeping image intact.
	if len(compact.Buffers) != 1 || len(compact.Buffers[0].Data) >= len(full.Buffers[0].Data)/4 {
		t.Fatalf("expected compacted buffer << full buffer: compact=%d full=%d", len(compact.Buffers[0].Data), len(full.Buffers[0].Data))
	}
	fullImg, err := full.ImageBytes(0)
	if err != nil {
		t.Fatalf("full ImageBytes: %v", err)
	}
	compactImg, err := compact.ImageBytes(0)
	if err != nil {
		t.Fatalf("compact ImageBytes: %v", err)
	}
	if !bytes.Equal(fullImg, compactImg) {
		t.Fatalf("embedded image bytes differ after CompactBuffers")
	}
	if _, err := compact.DecodeImage(0); err != nil {
		t.Fatalf("compact DecodeImage: %v", err)
	}

	// Verify decoded primitive attributes & morph targets match bit-for-bit.
	for pi := range 2 {
		fp := &full.Meshes[0].Primitives[pi]
		cp := &compact.Meshes[0].Primitives[pi]
		if !slices.Equal(fp.Positions, cp.Positions) || !slices.Equal(fp.Normals, cp.Normals) ||
			!slices.Equal(fp.TexCoords0, cp.TexCoords0) || !slices.Equal(fp.Indices, cp.Indices) {
			t.Fatalf("primitive %d base attributes differ", pi)
		}
		if len(fp.Targets) != len(cp.Targets) {
			t.Fatalf("primitive %d targets count %d != %d", pi, len(cp.Targets), len(fp.Targets))
		}
		for ti := range fp.Targets {
			if !slices.Equal(fp.Targets[ti].Positions, cp.Targets[ti].Positions) ||
				!slices.Equal(fp.Targets[ti].Normals, cp.Targets[ti].Normals) {
				t.Fatalf("primitive %d target %d deltas differ", pi, ti)
			}
		}
	}

	// Verify shared vertex attributes across primitives and shared zero morph target backing slices.
	p0 := &compact.Meshes[0].Primitives[0]
	p1 := &compact.Meshes[0].Primitives[1]
	if &p0.Positions[0] != &p1.Positions[0] || cap(p0.Positions) != len(p0.Positions) {
		t.Fatalf("expected shared capacity-capped Positions across multi-material primitives")
	}
	if &p0.Targets[2].Positions[0] != &p0.Targets[11].Positions[0] || cap(p0.Targets[2].Positions) != len(p0.Targets[2].Positions) {
		t.Fatalf("expected all-zero morph target slices to share one capacity-capped zero slice")
	}
	if &p0.Targets[0].Positions[0] != &p1.Targets[0].Positions[0] {
		t.Fatalf("expected shared non-zero morph target accessor to share backing slice across primitives")
	}
}

func BenchmarkPass9_LoadFSGLBMorphedCompact(b *testing.B) {
	glb := buildMorphedSharedMultiPrimGLB(b, 2048, 24, 4)
	fsys := fstest.MapFS{"char.glb": {Data: glb}}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		doc, err := LoadFSWithOptions(fsys, "char.glb", LoadOptions{CompactBuffers: true})
		if err != nil {
			b.Fatal(err)
		}
		if len(doc.Meshes) != 1 {
			b.Fatalf("meshes = %d", len(doc.Meshes))
		}
	}
}

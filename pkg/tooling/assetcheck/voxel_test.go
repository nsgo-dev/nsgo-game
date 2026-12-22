package assetcheck_test

import (
	"strings"
	"testing"
	"testing/fstest"
)

const sampleVoxelYAML = `version: 1
name: hill
chunkSize: 4
materials:
  - id: 0
    path: hill.materials/0.material.yaml
  - id: 1
    path: ../shared/glass.material.yaml
palette:
  - id: 1
    name: stone
    color: "#8a8a8a"
  - id: 2
    name: glass
    transparent: true
    materialId: 1
chunks:
  - x: 0
    "y": 0
    z: 0
    runs:
      - 1*2
      - 2*2
      - 0*60
`

func voxelProject(t testing.TB) fstest.MapFS {
	t.Helper()
	return fstest.MapFS{
		"nsgo.yaml":                             {Data: []byte("name: Voxel\n")},
		"levels/hill.voxel.yaml":                {Data: []byte(sampleVoxelYAML)},
		"levels/hill.materials/0.material.yaml": {Data: []byte("type: material\nversion: 1\nvertexColors: true\ntexture: textures/stone.png\n")},
		"shared/glass.material.yaml":            {Data: []byte("type: material\nversion: 1\nopacity: 0.4\n")},
		"textures/stone.png":                    {Data: pngBytes(t, 4, 4)},
	}
}

func TestVoxelWorldCleanProject(t *testing.T) {
	r := mustCheck(t, voxelProject(t))
	if !r.OK() {
		t.Fatalf("problems in a clean voxel project:\n%s", problems(r))
	}
	if want := "0 scenes, 0 maps, 0 tilesets, 0 atlases, 1 voxel world: no problems"; r.Summary() != want {
		t.Fatalf("Summary() = %q, want %q", r.Summary(), want)
	}
}

func TestVoxelWorldBrokenFilesReportFileAndLine(t *testing.T) {
	cases := []struct {
		name   string
		change func(fsys fstest.MapFS)
		file   string
		marker string
		substr string
	}{
		{
			name:   "missing material file",
			change: func(fsys fstest.MapFS) { delete(fsys, "levels/hill.materials/0.material.yaml") },
			file:   "levels/hill.voxel.yaml",
			marker: "hill.materials/0.material.yaml",
			substr: `voxel material "hill.materials/0.material.yaml": not found`,
		},
		{
			name:   "material file outside the world's directory missing",
			change: func(fsys fstest.MapFS) { delete(fsys, "shared/glass.material.yaml") },
			file:   "levels/hill.voxel.yaml",
			marker: "../shared/glass.material.yaml",
			substr: "voxel material",
		},
		{
			name: "invalid material file",
			change: func(fsys fstest.MapFS) {
				fsys["shared/glass.material.yaml"].Data = []byte("type: material\nversion: 1\nopacity: 4\n")
			},
			file:   "shared/glass.material.yaml",
			substr: "opacity",
		},
		{
			name:   "material texture missing",
			change: func(fsys fstest.MapFS) { delete(fsys, "textures/stone.png") },
			file:   "levels/hill.materials/0.material.yaml",
			marker: "texture:",
			substr: "textures/stone.png",
		},
		{
			name: "palette block with an unlisted material",
			change: func(fsys fstest.MapFS) {
				fsys["levels/hill.voxel.yaml"].Data = []byte(strings.Replace(sampleVoxelYAML, "materialId: 1", "materialId: 5", 1))
			},
			file:   "levels/hill.voxel.yaml",
			marker: "materialId: 5",
			substr: "materialId 5",
		},
		{
			name: "invalid block color",
			change: func(fsys fstest.MapFS) {
				fsys["levels/hill.voxel.yaml"].Data = []byte(strings.Replace(sampleVoxelYAML, `"#8a8a8a"`, "notacolor", 1))
			},
			file:   "levels/hill.voxel.yaml",
			marker: "notacolor",
			substr: "color",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fsys := voxelProject(t)
			tc.change(fsys)
			r := mustCheck(t, fsys)
			if len(r.Problems) != 1 {
				t.Fatalf("got %d problems, want 1:\n%s", len(r.Problems), problems(r))
			}
			p := r.Problems[0]
			if p.File != tc.file {
				t.Fatalf("problem file = %q, want %q (%s)", p.File, tc.file, p)
			}
			if tc.marker != "" {
				if want := lineOf(t, string(fsys[tc.file].Data), tc.marker); p.Line != want {
					t.Fatalf("problem line = %d, want %d (%s)", p.Line, want, p)
				}
			}
			if !strings.Contains(p.Message, tc.substr) {
				t.Fatalf("problem message %q does not contain %q", p.Message, tc.substr)
			}
		})
	}
}

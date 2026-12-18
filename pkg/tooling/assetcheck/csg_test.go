package assetcheck_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

func TestCSGChecks(t *testing.T) {
	t.Run("valid combiner and nested shapes", func(t *testing.T) {
		fsys := project(t)
		fsys["models/arch.gltf"] = &fstest.MapFile{Data: []byte(triangleGLTF())}
		fsys["scenes/room.scene.yaml"] = &fstest.MapFile{Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: pipe_path
        path3d:
          points:
            - p: [0, 0, 0]
            - p: [0, 0, -5]
      - id: room
        csg: {op: union, collision: true}
        children:
          - id: shell
            csg: {shape: box, size: [10, 4, 8]}
            material: materials/stone.material.yaml
          - id: hollow
            csg: {shape: box, size: [9.6, 3.8, 7.6], op: subtract}
          - id: pipe
            csg:
              shape: polygon
              points: [[-0.2, -0.2], [0.2, -0.2], [0.2, 0.2], [-0.2, 0.2]]
              mode: path
              path: pipe_path
              interval: 0.5
          - id: arch
            csg: {shape: mesh, mesh: models/arch.gltf}
`)}
		r := mustCheck(t, fsys)
		if !r.OK() {
			t.Fatalf("valid CSG scene reported problems:\n%s", problems(r))
		}
	})

	// A primitive outside a combiner is evaluated on its own by scenemodel.Build (with op ignored), so game check, sceneformat.Validate and Build must all accept it; an op on it has no effect, which TestCSGIgnoredOps covers.
	for _, tc := range []struct {
		name, scene, id string
	}{
		{
			name: "CSG primitive at layer root",
			id:   "stray",
			scene: `version: 4
layers:
  - name: world
    objects:
      - id: stray
        csg: {shape: box, size: [1, 1, 1]}
`,
		},
		{
			name: "CSG primitive under non-CSG parent",
			id:   "orphan",
			scene: `version: 4
layers:
  - name: world
    objects:
      - id: group
        children:
          - id: orphan
            csg: {shape: sphere, radius: 1}
`,
		},
	} {
		t.Run(tc.name+" is valid in check, Validate and Build", func(t *testing.T) {
			fsys := project(t)
			fsys["scenes/standalone.scene.yaml"] = &fstest.MapFile{Data: []byte(tc.scene)}
			if r := mustCheck(t, fsys); !r.OK() {
				t.Fatalf("game check rejected a standalone CSG primitive:\n%s", problems(r))
			}
			doc, err := sceneformat.Parse([]byte(tc.scene))
			if err != nil {
				t.Fatalf("sceneformat.Parse: %v", err)
			}
			built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys))
			if err != nil {
				t.Fatalf("scenemodel.Build: %v", err)
			}
			var drawn bool
			for _, d := range built.Drawables {
				if d.Object == tc.id && len(d.Parts) > 0 {
					drawn = true
				}
			}
			if !drawn {
				t.Fatalf("scenemodel.Build drew no mesh for standalone CSG primitive %q", tc.id)
			}
		})
	}

	t.Run("CSG polygon missing path3d target", func(t *testing.T) {
		fsys := project(t)
		scene := `version: 4
layers:
  - name: world
    objects:
      - id: road
        csg: {op: union}
        children:
          - id: strip
            csg:
              shape: polygon
              points: [[-1, 0], [1, 0], [0, 1]]
              mode: path
              path: nonexistent_curve
`
		fsys["scenes/road.scene.yaml"] = &fstest.MapFile{Data: []byte(scene)}
		r := mustCheck(t, fsys)
		if r.OK() {
			t.Fatal("expected problem for missing Path3D object")
		}
		var found bool
		for _, p := range r.Problems {
			if p.File == "scenes/road.scene.yaml" && p.Line == 13 && strings.Contains(p.Message, "does not name a Path3D object") {
				found = true
			}
		}
		if !found {
			t.Fatalf("want missing path problem at scenes/road.scene.yaml:13, got:\n%s", problems(r))
		}
	})

	t.Run("CSG tube missing path3d target", func(t *testing.T) {
		fsys := project(t)
		scene := `version: 4
layers:
  - name: world
    objects:
      - id: rail
      - id: pipe
        csg:
          shape: tube
          radius: 0.2
          path: rail
`
		fsys["scenes/pipe.scene.yaml"] = &fstest.MapFile{Data: []byte(scene)}
		r := mustCheck(t, fsys)
		var found bool
		for _, p := range r.Problems {
			if p.File == "scenes/pipe.scene.yaml" && p.Line == 10 && strings.Contains(p.Message, `CSG tube path "rail" does not name a Path3D object`) {
				found = true
			}
		}
		if !found {
			t.Fatalf("want missing tube path problem at scenes/pipe.scene.yaml:10, got:\n%s", problems(r))
		}
	})
}

// TestCSGIgnoredOps reports an op scenemodel.Build would ignore: any value but union on a combiner outside another combiner, and on the first CSG child of a combiner.
func TestCSGIgnoredOps(t *testing.T) {
	t.Run("combiner without op and ops that apply are accepted", func(t *testing.T) {
		fsys := project(t)
		fsys["scenes/ok.scene.yaml"] = &fstest.MapFile{Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: room
        csg: {collision: true}
        children:
          - id: label
          - id: shell
            csg: {shape: box, size: [4, 4, 4], op: union}
          - id: cut
            csg: {op: subtract}
            children:
              - id: core
                csg: {shape: box, size: [2, 2, 2]}
              - id: keep
                csg: {shape: sphere, radius: 1.2, op: intersection}
`)}
		r := mustCheck(t, fsys)
		if !r.OK() {
			t.Fatalf("valid CSG scene reported problems:\n%s", problems(r))
		}
	})

	t.Run("ignored ops report file and line", func(t *testing.T) {
		fsys := project(t)
		fsys["scenes/ops.scene.yaml"] = &fstest.MapFile{Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: root
        csg:
          op: subtract
        children:
          - id: label
          - id: first
            csg: {shape: box, size: [4, 4, 4], op: subtract}
          - id: nested
            csg: {op: union}
            children:
              - id: inner
                csg:
                  shape: box
                  size: [1, 1, 1]
                  op: intersection
              - id: later
                csg: {shape: box, size: [1, 1, 1]}
`)}
		r := mustCheck(t, fsys)
		want := []struct {
			line int
			msg  string
		}{
			{7, `CSG op "subtract" has no effect on a CSG node outside a combiner`},
			{11, `CSG op "subtract" has no effect on the first CSG child of a combiner`},
			{19, `CSG op "intersection" has no effect on the first CSG child of a combiner`},
		}
		var got int
		for _, p := range r.Problems {
			if p.File == "scenes/ops.scene.yaml" && strings.HasPrefix(p.Message, "CSG op ") {
				got++
			}
		}
		if got != len(want) {
			t.Fatalf("got %d CSG op problems, want %d:\n%s", got, len(want), problems(r))
		}
		for _, w := range want {
			var found bool
			for _, p := range r.Problems {
				if p.File == "scenes/ops.scene.yaml" && p.Line == w.line && strings.Contains(p.Message, w.msg) {
					found = true
				}
			}
			if !found {
				t.Errorf("want problem %q at scenes/ops.scene.yaml:%d, got:\n%s", w.msg, w.line, problems(r))
			}
		}
	})
}

func TestCSGShadingCheck(t *testing.T) {
	file := func(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }
	t.Run("root combiner and standalone primitive are accepted", func(t *testing.T) {
		fsys := fstest.MapFS{
			"scenes/ok.scene.yaml": file(`version: 4
layers:
  - name: world
    objects:
      - id: vase
        csg: {shape: cylinder, radius: 1, height: 2, segments: 6, shading: flat}
      - id: comb
        csg: {shading: smooth, smoothAngle: 45}
        children:
          - id: a
            csg: {shape: box, size: [2, 2, 2]}
          - id: b
            csg: {shape: cylinder, radius: 0.5, height: 3, op: subtract}
`),
		}
		r := mustCheck(t, fsys)
		if len(r.Problems) != 0 {
			t.Fatalf("valid CSG shading rejected:\n%s", problems(r))
		}
	})

	for name, tc := range map[string]struct {
		scene string
		line  int
		want  string
	}{
		"shading on child primitive": {
			scene: `version: 4
layers:
  - name: world
    objects:
      - id: comb
        csg: {}
        children:
          - id: child
            csg:
              shape: box
              size: [1, 1, 1]
              shading: smooth
`,
			line: 12,
			want: "only allowed on a root CSG object",
		},
		"smoothAngle on child primitive": {
			scene: `version: 4
layers:
  - name: world
    objects:
      - id: comb
        csg: {}
        children:
          - id: child
            csg:
              shape: box
              size: [1, 1, 1]
              smoothAngle: 45
`,
			line: 12,
			want: "only allowed on a root CSG object",
		},
		"shading on nested combiner": {
			scene: `version: 4
layers:
  - name: world
    objects:
      - id: outer
        csg: {}
        children:
          - id: inner
            csg:
              shading: flat
            children:
              - id: leaf
                csg: {shape: box, size: [1, 1, 1]}
`,
			line: 10,
			want: "only allowed on a root CSG object",
		},
	} {
		t.Run(name, func(t *testing.T) {
			fsys := fstest.MapFS{"scenes/bad.scene.yaml": file(tc.scene)}
			r := mustCheck(t, fsys)
			var found bool
			for _, p := range r.Problems {
				if p.File == "scenes/bad.scene.yaml" && p.Line == tc.line && strings.Contains(p.Message, tc.want) {
					found = true
				}
			}
			if !found {
				t.Fatalf("want problem containing %q at line %d, got:\n%s", tc.want, tc.line, problems(r))
			}
		})
	}
}

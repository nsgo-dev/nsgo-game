package cuefx_test

import (
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/cues"
	"github.com/nsgo-dev/nsgo-game/pkg/cues/cuefx"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
)

// triangleModelGLTF is a .gltf model of one unit right triangle in the XZ plane.
const triangleModelGLTF = `{"asset": {"version": "2.0"}, "scene": 0, "scenes": [{"nodes": [0]}], "nodes": [{"mesh": 0}],
"meshes": [{"primitives": [{"attributes": {"POSITION": 0}}]}],
"accessors": [{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3", "min": [0, 0, 0], "max": [1, 0, 1]}],
"bufferViews": [{"buffer": 0, "byteLength": 36}],
"buffers": [{"byteLength": 36, "uri": "data:application/octet-stream;base64,AAAAAAAAAAAAAAAAAAAAAAAAAAAAAIA/AACAPwAAAAAAAAAA"}]}`

// TestCue3DParticlesLoadMeshShapeFromFS checks that a cue's 3D emitter with a mesh shape, named directly or through an effect, loads its surface from the model in Config.FS (#4135).
func TestCue3DParticlesLoadMeshShapeFromFS(t *testing.T) {
	const def = "version: 1\nshape:\n  kind: mesh\n  meshPath: models/tri.gltf\nrate: 50\nmaxParticles: 64\nlifetimeMin: 1s\nlifetimeMax: 1s\n"
	for _, file := range []string{"fx/sparks.particles3d.yaml", "fx/sparks.effect.yaml"} {
		t.Run(file, func(t *testing.T) {
			fsys := fstest.MapFS{
				"fx/sparks.particles3d.yaml": {Data: []byte(def)},
				"fx/sparks.effect.yaml":      {Data: []byte("version: 1\nemitters3d:\n  - file: fx/sparks.particles3d.yaml\n")},
				"models/tri.gltf":            {Data: []byte(triangleModelGLTF)},
			}
			set, err := cues.Parse([]byte("version: 1\ncues:\n  - tag: cue.status.sparks\n    whileActive: true\n    particles:\n      file: " + file + "\n      attach: hand\n"))
			if err != nil {
				t.Fatal(err)
			}
			r, err := cuefx.NewRunner(set, cuefx.Config{
				FS:              fsys,
				ResolveAttach3D: func(target, attach string) (math3d.Vec3, bool) { return math3d.Vec3{}, true },
			})
			if err != nil {
				t.Fatal(err)
			}
			r.Dispatch(cues.Event{Tag: "cue.status.sparks", Target: "hero", Kind: cues.EventAdded, Step: 1})
			r.Update(100 * time.Millisecond)
			var got []*particles.Emitter3D
			r.ForEachEmitter3D(func(e *particles.Emitter3D) { got = append(got, e) })
			if len(got) != 1 || got[0].Shape.Surface().TriangleCount() != 1 {
				t.Fatalf("3D emitters = %d, want one emitting from the model's triangle", len(got))
			}
		})
	}
}

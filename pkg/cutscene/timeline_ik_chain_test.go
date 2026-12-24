package cutscene_test

import (
	"errors"
	"image"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// tailIDs is the chain of tailDoc from root to tip.
var tailIDs = []string{"tail_1", "tail_2", "tail_3", "tail_4", "tail_tip"}

// tailDoc is the scene of issue #3259: a five-joint tail under a body at (0, 1, 0), each segment 0.4 along +X so the tail reaches 1.6 from tail_1, and a toy the tail reaches for at (1, 0.2, 0.6).
func tailDoc() *sceneformat.SceneDoc {
	seg := func(id, mesh string, children ...sceneformat.ObjectDoc) sceneformat.ObjectDoc {
		return sceneformat.ObjectDoc{ID: id, X: 0.4, Mesh: mesh, Children: children}
	}
	return &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{
			{ID: "body", Y: 1, Mesh: "box", Children: []sceneformat.ObjectDoc{
				{ID: "tail_1", Mesh: "box", Children: []sceneformat.ObjectDoc{
					seg("tail_2", "box", seg("tail_3", "box", seg("tail_4", "box", seg("tail_tip", "sphere")))),
				}},
			}},
			{ID: "toy", X: 1, Y: 0.2, PosZ: 0.6, Mesh: "sphere"},
		}}},
	}
}

func buildTail(t *testing.T, doc *sceneformat.SceneDoc) *scenemodel.Built {
	t.Helper()
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	return built
}

func chainIKCutscene(track string) string {
	return "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - id: tail\n    kind: ik\n    chain: [tail_1, tail_2, tail_3, tail_4, tail_tip]\n" + track
}

// tailPositions returns the drawn world positions of the tail's joints.
func tailPositions(built *scenemodel.Built) []math3d.Vec3 {
	out := make([]math3d.Vec3, len(tailIDs))
	for i, id := range tailIDs {
		out[i] = built.Objects[id].WorldMatrix().TransformPoint(math3d.Vec3{})
	}
	return out
}

func assertTailLengths(t *testing.T, label string, pts []math3d.Vec3) {
	t.Helper()
	for i := 1; i < len(pts); i++ {
		if l := pts[i].Sub(pts[i-1]).Len(); !(math.Abs(float64(l-0.4)) <= 1e-4) {
			t.Fatalf("%s: segment %d length %v, want 0.4", label, i, l)
		}
	}
}

func TestTimelineChainIKSolversReachAnInReachGoal(t *testing.T) {
	for _, solver := range []string{"fabrik", "ccd"} {
		t.Run(solver, func(t *testing.T) {
			built := buildTail(t, tailDoc())
			tl := newIKPlayer(t, chainIKCutscene("    solver: "+solver+"\n    iterations: 64\n    tolerance: 0.001\n    clips:\n      - {start: 0s, duration: 2s, target: toy}\n"), built)
			tl.Seek(time.Second)
			pts := tailPositions(built)
			assertVec3Near(t, "root", pts[0], math3d.Vec3{Y: 1}, 1e-5)
			if d := pts[len(pts)-1].Dist(math3d.Vec3{X: 1, Y: 0.2, Z: 0.6}); !(d <= 1e-3) {
				t.Fatalf("tip %v is %v from the toy, want within the 0.001 tolerance", pts[len(pts)-1], d)
			}
			assertTailLengths(t, solver, pts)
		})
	}
}

func TestTimelineChainIKStretchesTowardsAnOutOfReachGoal(t *testing.T) {
	built := buildTail(t, tailDoc())
	tl := newIKPlayer(t, chainIKCutscene("    clips:\n      - {start: 0s, duration: 2s, targetPos: [0, 1, 5]}\n"), built)
	tl.Seek(time.Second)
	pts := tailPositions(built)
	for i, p := range pts {
		assertVec3Near(t, tailIDs[i], p, math3d.Vec3{Y: 1, Z: 0.4 * float32(i)}, 1e-3)
	}
	assertTailLengths(t, "out of reach", pts)
}

func TestTimelineChainIKBendsTowardsThePole(t *testing.T) {
	// The goal lies 0.8 from the root along +X, so the tail has to fold; the pole sits above the root-to-goal line.
	const clip = "{start: 0s, duration: 2s, targetPos: [0.8, 1, 0]"
	built := buildTail(t, tailDoc())
	tl := newIKPlayer(t, chainIKCutscene("    clips:\n      - "+clip+", pole: [0.4, 3, 0.2]}\n"), built)
	tl.Seek(time.Second)
	pts := tailPositions(built)
	assertVec3Near(t, "tip", pts[len(pts)-1], math3d.Vec3{X: 0.8, Y: 1}, 1e-3)
	assertTailLengths(t, "pole", pts)
	root, tip := pts[0], pts[len(pts)-1]
	axis := tip.Sub(root).Norm()
	off := func(p math3d.Vec3) math3d.Vec3 {
		v := p.Sub(root)
		return v.Sub(axis.Scale(v.Dot(axis)))
	}
	pole := math3d.Vec3{X: 0.4, Y: 3, Z: 0.2}
	for i := 1; i < len(pts)-1; i++ {
		if d := off(pts[i]).Dot(off(pole)); !(d > 0) {
			t.Fatalf("%s at %v lies away from the pole (dot %v)", tailIDs[i], pts[i], d)
		}
	}

	// Without a pole the chain is the unconstrained solve, which a pole changes.
	unconstrained := buildTail(t, tailDoc())
	tl2 := newIKPlayer(t, chainIKCutscene("    clips:\n      - "+clip+"}\n"), unconstrained)
	tl2.Seek(time.Second)
	if got := tailPositions(unconstrained); got[2] == pts[2] {
		t.Fatalf("tail_3 at %v with and without a pole, want the pole to move it", got[2])
	}
}

func TestTimelineChainIKSeekMatchesSteppedUpdateAndResetRestores(t *testing.T) {
	const track = `    clips:
      - {start: 500ms, duration: 1500ms, target: toy, pole: [0.5, 2, 0]}
  - kind: actor
    target: toy
    clips:
      - {start: 0s, duration: 2s, action: move3d, fromPos: [1, 0.2, 0.6], toPos: [0.6, 1.8, -0.4], toRot: [0, 0, 0]}
`
	built := buildTail(t, tailDoc())
	tl := newIKPlayer(t, chainIKCutscene(track), built)
	initial := make(map[string]math3d.Transform)
	for _, id := range tailIDs {
		initial[id] = built.Objects[id].Local
	}
	tl.Play()
	for range 30 {
		tl.Update(50 * time.Millisecond)
	}
	stepped := make(map[string]math3d.Transform)
	for _, id := range tailIDs {
		stepped[id] = built.Objects[id].Local
	}
	if stepped["tail_1"] == initial["tail_1"] {
		t.Fatal("tail_1 unchanged after stepping into the ik clip")
	}
	// The actor track moves the toy before the ik track solves, so the tip follows it in the same frame.
	if d := worldPos(built.Objects["tail_tip"]).Dist(worldPos(built.Objects["toy"])); !(d <= 1e-3) {
		t.Fatalf("tip is %v from the moving toy", d)
	}

	tl.Reset()
	for _, id := range tailIDs {
		if got := built.Objects[id].Local; got != initial[id] {
			t.Fatalf("%s after Reset = %v, want %v", id, got, initial[id])
		}
	}
	tl.Seek(2 * time.Second)
	tl.Seek(200 * time.Millisecond)
	for _, id := range tailIDs {
		if got := built.Objects[id].Local; got != initial[id] {
			t.Fatalf("%s before the clip = %v, want the initial pose", id, got)
		}
	}
	tl.Seek(1500 * time.Millisecond)
	for _, id := range tailIDs {
		if got := built.Objects[id].Local; got != stepped[id] {
			t.Fatalf("%s after Seek(1.5s) = %v, stepped %v", id, got, stepped[id])
		}
	}
}

func TestTimelineChainIKBlendsEachJointByTheClipWeight(t *testing.T) {
	built := buildTail(t, tailDoc())
	tl := newIKPlayer(t, chainIKCutscene("    clips:\n      - {start: 0s, duration: 2s, target: toy, easeIn: 500ms}\n"), built)
	rest := make([]math3d.Quat, len(tailIDs))
	for i, id := range tailIDs {
		rest[i] = built.Objects[id].Local.Rot
	}
	tl.Seek(time.Second)
	full := make([]math3d.Quat, len(tailIDs))
	for i, id := range tailIDs {
		full[i] = built.Objects[id].Local.Rot
	}
	tl.Seek(250 * time.Millisecond)
	for i, id := range tailIDs {
		assertQuatNear(t, id+" at half weight", built.Objects[id].Local.Rot, rest[i].Slerp(full[i], 0.5), 1e-4)
	}
	if got := built.Objects["tail_tip"].Local.Rot; got != rest[len(rest)-1] {
		t.Fatalf("tip rotation = %v, want it left alone", got)
	}
}

func TestTimelineChainIKThroughACustomNodeLookup(t *testing.T) {
	built := buildTail(t, tailDoc())
	c, err := cutscene.Parse([]byte(chainIKCutscene("    clips:\n      - {start: 0s, duration: 2s, target: toy}\n")))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Node: func(id string) *scene3d.Node { return built.Objects[id] }}})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	tl.Seek(time.Second)
	assertVec3Near(t, "tip", worldPos(built.Objects["tail_tip"]), math3d.Vec3{X: 1, Y: 0.2, Z: 0.6}, 1e-3)
}

func TestTimelineChainIKStopsAtAWorldTolerance(t *testing.T) {
	// body scales the tail by 10, so a tolerance left in its parent's space would stop the tip up to 10 times too far away.
	doc := tailDoc()
	ten := float32(10)
	body := &doc.Layers[0].Objects[0]
	body.ScaleX, body.ScaleY, body.ScaleZ = &ten, &ten, &ten
	doc.Layers[0].Objects[1].X, doc.Layers[0].Objects[1].Y, doc.Layers[0].Objects[1].PosZ = 10, -1, 6
	built := buildTail(t, doc)
	tl := newIKPlayer(t, chainIKCutscene("    tolerance: 0.01\n    clips:\n      - {start: 0s, duration: 2s, target: toy}\n"), built)
	tl.Seek(time.Second)
	if d := worldPos(built.Objects["tail_tip"]).Dist(worldPos(built.Objects["toy"])); !(d <= 0.01) {
		t.Fatalf("tip is %v from the toy, want within the 0.01 world tolerance", d)
	}
}

func TestNewTimelinePlayerRefusesBadChains(t *testing.T) {
	scaled := func(id string) *sceneformat.SceneDoc {
		doc := tailDoc()
		two := float32(2)
		o := &doc.Layers[0].Objects[0].Children[0]
		for o.ID != id {
			o = &o.Children[0]
		}
		o.ScaleY = &two
		return doc
	}
	for _, tc := range []struct {
		name, chain, clip string
		doc               *sceneformat.SceneDoc
		field, want       string
	}{
		{"missing object", "[tail_1, tail_2, gone, tail_tip]", "targetPos: [1, 1, 0]", tailDoc(), "tracks[0].chain[2]", `cutscene: track 0 (ik): 3D scene has no chain object "gone"`},
		{"broken link", "[tail_1, tail_3, tail_4]", "targetPos: [1, 1, 0]", tailDoc(), "tracks[0].chain[1]", `cutscene: track 0 (ik): chain object "tail_3" is not a child of "tail_1"`},
		{"missing target", "[tail_1, tail_2, tail_3]", "target: nowhere", tailDoc(), "tracks[0].clips[0].target", `3D scene has no ik target "nowhere"`},
		{"target in chain", "[tail_1, tail_2, tail_3]", "target: tail_tip", tailDoc(), "tracks[0].clips[0].target", `ik target "tail_tip" is part of the chain it poses (at or below root "tail_1")`},
		{"non-uniform root", "[tail_1, tail_2, tail_3]", "targetPos: [1, 1, 0]", scaled("tail_1"), "tracks[0].chain[0]", `cutscene: track 0 (ik): chain joint "tail_1" has non-uniform scale [1, 2, 1]`},
		{"non-uniform interior joint", "[tail_1, tail_2, tail_3, tail_4, tail_tip]", "targetPos: [1, 1, 0]", scaled("tail_3"), "tracks[0].chain[2]", `cutscene: track 0 (ik): chain joint "tail_3" has non-uniform scale [1, 2, 1]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: ik\n    chain: " + tc.chain + "\n    clips:\n      - {start: 0s, duration: 1s, " + tc.clip + "}\n"
			c, err := cutscene.Parse([]byte(text))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			_, err = cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: buildTail(t, tc.doc)}})
			var loadErr *loaderr.Error
			if !errors.As(err, &loadErr) || loadErr.Field != tc.field || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("NewTimelinePlayer error = %#v, want field %q and a message containing %q", err, tc.field, tc.want)
			}
		})
	}
	t.Run("non-uniform joints next to the tip", func(t *testing.T) {
		// tail_4 is the last joint the track turns; nothing it turns below it can shear, so its scale is free.
		doc := scaled("tail_4")
		c, err := cutscene.Parse([]byte(chainIKCutscene("    clips:\n      - {start: 0s, duration: 2s, target: toy}\n")))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		built := buildTail(t, doc)
		tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built}})
		if err != nil {
			t.Fatalf("NewTimelinePlayer: %v", err)
		}
		tl.Seek(time.Second)
		assertVec3Near(t, "tip", worldPos(built.Objects["tail_tip"]), math3d.Vec3{X: 1, Y: 0.2, Z: 0.6}, 1e-3)
	})
}

func TestParseRefusesBadChainTracks(t *testing.T) {
	const head = "version: 2\nkind: timeline\nlength: 1s\ntracks:\n"
	for _, tc := range []struct {
		name, body, field string
	}{
		{"chain with upper", "  - kind: ik\n    upper: a\n    chain: [a, b, c]\n", "tracks[0].chain"},
		{"two objects", "  - kind: ik\n    chain: [a, b]\n", "tracks[0].chain"},
		{"blank object", "  - kind: ik\n    chain: [a, ' ', c]\n", "tracks[0].chain[1]"},
		{"repeated object", "  - kind: ik\n    chain: [a, b, a]\n", "tracks[0].chain[2]"},
		{"unknown solver", "  - kind: ik\n    chain: [a, b, c]\n    solver: jacobian\n", "tracks[0].solver"},
		{"too many iterations", "  - kind: ik\n    chain: [a, b, c]\n    iterations: 65\n", "tracks[0].iterations"},
		{"negative iterations", "  - kind: ik\n    chain: [a, b, c]\n    iterations: -1\n", "tracks[0].iterations"},
		{"negative tolerance", "  - kind: ik\n    chain: [a, b, c]\n    tolerance: -0.1\n", "tracks[0].tolerance"},
		{"solver without chain", "  - kind: ik\n    upper: a\n    lower: b\n    end: c\n    solver: ccd\n", "tracks[0].solver"},
		{"iterations without chain", "  - kind: ik\n    upper: a\n    lower: b\n    end: c\n    iterations: 4\n", "tracks[0].iterations"},
		{"tolerance without chain", "  - kind: ik\n    upper: a\n    lower: b\n    end: c\n    tolerance: 0.1\n", "tracks[0].tolerance"},
		{"chain on another kind", "  - kind: activation\n    target: a\n    chain: [a, b, c]\n", "tracks[0].chain"},
		{"solver on another kind", "  - kind: activation\n    target: a\n    solver: ccd\n", "tracks[0].solver"},
		{"solver on a splineik track", "  - kind: splineik\n    chain: [a, b, c]\n    solver: ccd\n", "tracks[0].solver"},
		{"limits on a chain", "  - kind: ik\n    chain: [a, b, c]\n    limits:\n      - {joint: a, max: 10}\n", "tracks[0].limits"},
		{"two-bone clip without pole", "  - kind: ik\n    upper: a\n    lower: b\n    end: c\n    clips:\n      - {start: 0s, duration: 1s, target: goal}\n", "tracks[0].clips[0].pole"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(head + tc.body)
			_, err := cutscene.Parse(data)
			loaderrtest.ExpectField(t, err, "", data, tc.field)
		})
	}
	t.Run("non-finite tolerance", func(t *testing.T) {
		data := []byte(head + "  - kind: ik\n    chain: [a, b, c]\n    tolerance: .inf\n")
		if _, err := cutscene.Parse(data); err == nil || !strings.Contains(err.Error(), "tolerance") {
			t.Fatalf("Parse error = %v, want a tolerance refusal", err)
		}
	})
}

func TestChainIKTrackRoundTrips(t *testing.T) {
	const doc = `# yaml-language-server: $schema=https://nsgo.games/schemas/cutscene.v2.json
version: 2
kind: timeline
length: 2s
tracks:
  - id: tail
    kind: ik
    chain: [tail_1, tail_2, tail_3, tail_4, tail_tip]
    solver: ccd
    iterations: 12
    tolerance: 0.001
    clips:
      - id: reach
        start: 0s
        duration: 1s
        target: toy
        easeIn: 300ms
      - id: wave
        start: 1s
        duration: 1s
        targetPos: [1, 2, 0]
        pole: [0.8, 2, 0]
`
	c, err := cutscene.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	out, err := cutscene.Encode(c)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if string(out) != doc {
		t.Fatalf("Encode changed the file:\n%s\nwant:\n%s", out, doc)
	}
	tr := c.Tracks[0]
	if strings.Join(tr.Chain, ",") != strings.Join(tailIDs, ",") || tr.Solver != "ccd" || tr.Iterations != 12 || tr.Tolerance != 0.001 || tr.Upper != "" {
		t.Fatalf("track = %+v", tr)
	}
	if tr.Clips[0].Pole != nil || tr.Clips[1].Pole == nil {
		t.Fatalf("clips = %+v", tr.Clips)
	}
}

// goldenTailDoc is tailDoc drawn thin enough to see the tail bend: the joints carry no mesh, each joint but the tip has a thin box child along its segment, and the tip and the toy are small spheres.
func goldenTailDoc() *sceneformat.SceneDoc {
	doc := tailDoc()
	small := func(v float32) (*float32, *float32, *float32) { return &v, &v, &v }
	body := &doc.Layers[0].Objects[0]
	body.Mesh = ""
	for o := &body.Children[0]; o != nil; {
		o.Mesh = ""
		if len(o.Children) == 0 {
			o.Children = []sceneformat.ObjectDoc{{ID: o.ID + "_ball", Mesh: "sphere"}}
			o.Children[0].ScaleX, o.Children[0].ScaleY, o.Children[0].ScaleZ = small(0.18)
			break
		}
		bone := sceneformat.ObjectDoc{ID: o.ID + "_bone", X: 0.2, Mesh: "box"}
		thick, long := float32(0.12), float32(0.34)
		bone.ScaleX, bone.ScaleY, bone.ScaleZ = &long, &thick, &thick
		o.Children = append(o.Children, bone)
		o = &o.Children[0]
	}
	toy := &doc.Layers[0].Objects[1]
	toy.ScaleX, toy.ScaleY, toy.ScaleZ = small(0.25)
	return doc
}

// TestTimelineChainIKGolden renders tailDoc's tail reaching for the toy over a 2 s clip at 0 s, 1 s and 2 s through scenemodel.Renderer on the software GPU, and compares the frames against testdata/golden/chain_ik_*.png. UPDATE_GOLDEN=1 rewrites the references.
func TestTimelineChainIKGolden(t *testing.T) {
	const (
		width  = 160
		height = 100
		text   = `version: 2
kind: timeline
length: 2s
tracks:
  - kind: camera
    clips:
      - {id: wide, start: 0s, duration: 2s, action: shot, pos: [0.8, 1.8, 2.8], target: body, offset: [0.7, -0.3, 0.2], fov: 45}
  - id: tail
    kind: ik
    chain: [tail_1, tail_2, tail_3, tail_4, tail_tip]
    clips:
      - {id: reach, start: 0s, duration: 2s, target: toy, pole: [0.8, 2, 0], easeIn: 2s}
`
	)
	built := buildTail(t, goldenTailDoc())
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	c, err := cutscene.Parse([]byte(text))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built, Renderer: r, Aspect: float32(width) / float32(height)}})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	lights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.45, Y: 0.55, Z: 0.72}, Intensity: 0.35},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.5, Y: -0.9, Z: -0.6}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 0.96, Z: 0.9},
			Intensity: 2.0,
		}},
	}
	for _, frame := range []struct {
		at   time.Duration
		name string
	}{{0, "chain_ik_0s"}, {time.Second, "chain_ik_1s"}, {2 * time.Second, "chain_ik_2s"}} {
		tl.Seek(frame.at)
		cam, ok := tl.Camera3D()
		if !ok {
			t.Fatal("Camera3D returned false")
		}
		if _, err := r.Prepare(&cam, lights); err != nil {
			t.Fatalf("Prepare: %v", err)
		}
		enc := sr.Device().BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			Label:            "cutscene.chain_ik.golden",
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x1e293b)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		sr.Device().Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		src := sr.Image()
		img := image.NewRGBA(src.Bounds())
		copy(img.Pix, src.Pix)
		assertGolden3D(t, gametest.GoldenPath("", frame.name), img)
	}
}

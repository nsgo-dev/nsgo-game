package cutscene_test

import (
	"errors"
	"image"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// tailPoints are the Path3D points of tailRigDoc's curve, a bend rising from the origin and turning towards +X.
var tailPoints = []sceneformat.Path3DPoint{
	{P: [3]float32{0, 0, 0}, Out: [3]float32{0, 0.5, 0}},
	{P: [3]float32{0.6, 1.2, 0}, In: [3]float32{-0.4, 0, 0}, Out: [3]float32{0.4, 0, 0}},
	{P: [3]float32{1.6, 1.4, 0}, In: [3]float32{-0.3, 0, 0}},
}

// tailRigDoc is the repro of #3262: a chain t0..t3 of four joints 0.4 apart along +Y under body, and the curve tail_curve.
func tailRigDoc() *sceneformat.SceneDoc {
	return &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{
			{ID: "tail_curve", Path3D: &sceneformat.Path3DDoc{Points: slices.Clone(tailPoints)}},
			{ID: "body", Mesh: "box", Children: []sceneformat.ObjectDoc{
				{ID: "t0", Mesh: "sphere", Children: []sceneformat.ObjectDoc{
					{ID: "t1", Y: 0.4, Mesh: "sphere", Children: []sceneformat.ObjectDoc{
						{ID: "t2", Y: 0.4, Mesh: "sphere", Children: []sceneformat.ObjectDoc{
							{ID: "t3", Y: 0.4, Mesh: "sphere"},
						}},
					}},
				}},
			}},
		}}},
	}
}

// tailCurve is tail_curve in world space, its segments as math3d Bezier curves.
type tailCurve []*math3d.CubicBezier3D

func newTailCurve() tailCurve {
	var c tailCurve
	for i := range len(tailPoints) - 1 {
		a, b := tailPoints[i], tailPoints[i+1]
		p0, p3 := vec3(a.P), vec3(b.P)
		c = append(c, math3d.NewCubicBezier3D(p0, p0.Add(vec3(a.Out)), p3.Add(vec3(b.In)), p3))
	}
	return c
}

func vec3(a [3]float32) math3d.Vec3 { return math3d.Vec3{X: a[0], Y: a[1], Z: a[2]} }

// pointAt returns the point at arc length d along the curve.
func (c tailCurve) pointAt(d float32) math3d.Vec3 {
	for i, seg := range c {
		if l := seg.Length(); d <= l || i == len(c)-1 {
			return seg.PointAtDistance(d)
		} else {
			d -= l
		}
	}
	return math3d.Vec3{}
}

// distanceTo samples the curve densely and returns the closest distance to p.
func (c tailCurve) distanceTo(p math3d.Vec3) float32 {
	best := float32(math.MaxFloat32)
	for _, seg := range c {
		const n = 8192
		for i := 0; i <= n; i++ {
			best = min(best, seg.Point(float32(i)/n).Sub(p).Len())
		}
	}
	return best
}

const tailCutscene = `version: 2
kind: timeline
length: 2s
tracks:
  - id: tail
    kind: splineik
    chain: [t0, t1, t2, t3]
    clips:
      - {id: slither, start: 0s, duration: 2s, path: tail_curve, distance: 0, toDistance: 0.8}
`

func buildTailRig(t *testing.T) *scenemodel.Built {
	t.Helper()
	built, err := scenemodel.Build(tailRigDoc(), scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	return built
}

// assertChainOnCurve checks that each of ids is drawn on curve and 0.4 from the one before.
func assertChainOnCurve(t *testing.T, label string, built *scenemodel.Built, curve tailCurve, ids []string) {
	t.Helper()
	for k, id := range ids {
		p := drawnPos(built.Objects[id])
		if d := curve.distanceTo(p); !(d <= 2e-3) {
			t.Fatalf("%s: %s at %v is %g off the curve", label, id, p, d)
		}
		if k > 0 {
			if l := p.Sub(drawnPos(built.Objects[ids[k-1]])).Len(); !(math.Abs(float64(l-0.4)) <= 1e-4) {
				t.Fatalf("%s: bone %s-%s length %g, want 0.4", label, ids[k-1], id, l)
			}
		}
	}
}

var tailJoints = []string{"t0", "t1", "t2", "t3"}

func TestTimelineSplineIKLaysTheChainAlongThePathAndSlidesIt(t *testing.T) {
	built := buildTailRig(t)
	tl := newIKPlayer(t, tailCutscene, built)
	curve := newTailCurve()
	for _, tc := range []struct {
		at   time.Duration
		dist float32
	}{{0, 0}, {time.Second, 0.4}, {2 * time.Second, 0.8}} {
		tl.Seek(tc.at)
		label := "at " + tc.at.String()
		assertVec3Near(t, label+" root", drawnPos(built.Objects["t0"]), curve.pointAt(tc.dist), 1e-3)
		assertChainOnCurve(t, label, built, curve, tailJoints)
	}
}

func TestTimelineSplineIKSeekMatchesSteppedUpdateAndResetRestores(t *testing.T) {
	built := buildTailRig(t)
	tl := newIKPlayer(t, tailCutscene, built)
	initial := make(map[string]math3d.Transform)
	for _, id := range tailJoints {
		initial[id] = built.Objects[id].Local
	}
	t0Doc, ok := built.Objects["t0"].UserData.(*sceneformat.ObjectDoc)
	if !ok {
		t.Fatal("t0 node has no ObjectDoc")
	}

	tl.Play()
	for range 30 {
		tl.Update(50 * time.Millisecond)
	}
	stepped := make(map[string]math3d.Transform)
	for _, id := range tailJoints {
		stepped[id] = built.Objects[id].Local
	}
	if stepped["t1"].Rot == initial["t1"].Rot {
		t.Fatal("t1 unchanged after stepping into the splineik clip")
	}
	if t0Doc.X == 0 && t0Doc.Y == 0 {
		t.Fatal("t0 object position not written")
	}

	tl.Reset()
	for _, id := range tailJoints {
		if got := built.Objects[id].Local; got != initial[id] {
			t.Fatalf("%s after Reset = %v, want %v", id, got, initial[id])
		}
	}
	if t0Doc.X != 0 || t0Doc.Y != 0 || t0Doc.PosZ != 0 || t0Doc.RotX != 0 || t0Doc.RotY != 0 || t0Doc.RotZ != 0 {
		t.Fatalf("t0 object after Reset = %+v, want its rest pose", *t0Doc)
	}

	tl.Seek(2 * time.Second)
	tl.Seek(500 * time.Millisecond)
	tl.Seek(1500 * time.Millisecond)
	for _, id := range tailJoints {
		if got := built.Objects[id].Local; got != stepped[id] {
			t.Fatalf("%s after Seek(1.5s) = %v, stepped %v", id, got, stepped[id])
		}
	}
	if got := built.Objects["t3"].Local.Rot; got != initial["t3"].Rot {
		t.Fatalf("tip rotation = %v, want its own %v", got, initial["t3"].Rot)
	}
}

func TestTimelineSplineIKBlendsFromTheUnposedChain(t *testing.T) {
	const doc = `version: 2
kind: timeline
length: 4s
tracks:
  - kind: splineik
    chain: [t0, t1, t2, t3]
    clips:
      - {start: 1s, duration: 2s, path: tail_curve, distance: 0.3, easeIn: 500ms, easeOut: 500ms}
`
	built := buildTailRig(t)
	tl := newIKPlayer(t, doc, built)
	t0, t1 := built.Objects["t0"], built.Objects["t1"]
	rest0, rest1 := t0.Local, t1.Local
	for _, at := range []time.Duration{500 * time.Millisecond, time.Second, 3 * time.Second, 3500 * time.Millisecond} {
		tl.Seek(at)
		if t0.Local != rest0 || t1.Local != rest1 {
			t.Fatalf("chain at %v = %v, %v, want the rest pose outside the clip and at zero weight", at, t0.Local, t1.Local)
		}
	}
	tl.Seek(2 * time.Second)
	full0, full1 := t0.Local, t1.Local
	assertChainOnCurve(t, "full weight", built, newTailCurve(), tailJoints)
	tl.Seek(1250 * time.Millisecond)
	assertVec3Near(t, "root at half weight", t0.Local.Pos, rest0.Pos.Lerp(full0.Pos, 0.5), 1e-5)
	assertQuatNear(t, "t0 at half weight", t0.Local.Rot, rest0.Rot.Slerp(full0.Rot, 0.5), 1e-4)
	assertQuatNear(t, "t1 at half weight", t1.Local.Rot, rest1.Rot.Slerp(full1.Rot, 0.5), 1e-4)
}

func TestTimelineSplineIKFollowsAnAncestorMovedByAnActorTrack(t *testing.T) {
	const doc = `version: 2
kind: timeline
length: 2s
tracks:
  - kind: actor
    target: body
    clips:
      - {start: 0s, duration: 2s, action: move3d, fromPos: [0, 0, 0], toPos: [0.5, 0.3, -0.2], toRot: [0, 40, 0]}
  - kind: splineik
    chain: [t0, t1, t2, t3]
    clips:
      - {start: 0s, duration: 2s, path: tail_curve, distance: 0.2}
`
	built := buildTailRig(t)
	tl := newIKPlayer(t, doc, built)
	curve := newTailCurve()
	for _, at := range []time.Duration{time.Second, 2 * time.Second} {
		tl.Seek(at)
		assertVec3Near(t, "root at "+at.String(), drawnPos(built.Objects["t0"]), curve.pointAt(0.2), 1e-3)
		assertChainOnCurve(t, "at "+at.String(), built, curve, tailJoints)
	}
	if got := drawnPos(built.Objects["body"]); !(got.X >= 0.49) {
		t.Fatalf("body at 2s = %v, want moved by its actor track", got)
	}
}

func TestTimelineSplineIKOnSceneDocumentWithoutNodes(t *testing.T) {
	c, err := cutscene.Parse([]byte(tailCutscene))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	scene := tailRigDoc()
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: scene})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	tl.Seek(time.Second)
	built, err := scenemodel.Build(scene, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	assertChainOnCurve(t, "posed document", built, newTailCurve(), tailJoints)
	tl.Reset()
	if t0 := scene.Layers[0].Objects[1].Children[0]; t0.X != 0 || t0.Y != 0 || t0.RotZ != 0 {
		t.Fatalf("t0 after Reset = %+v, want its rest pose", t0)
	}
}

func TestSplineIKIsABuiltinTrackKind(t *testing.T) {
	if !cutscene.IsBuiltinTrackKind(cutscene.TrackSplineIK) || !slices.Contains(cutscene.TrackKinds(), cutscene.TrackSplineIK) {
		t.Fatalf("splineik is not listed as a built-in track kind: %v", cutscene.TrackKinds())
	}
}

func TestNewTimelinePlayerRefusesBadSplineIKChains(t *testing.T) {
	const head = "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: splineik\n"
	for _, tc := range []struct {
		name, track, field, want string
		scale                    bool
	}{
		{"missing object", "    chain: [t0, t1, tx]\n", "tracks[0].chain[2]", `3D scene has no chain object "tx"`, false},
		{"broken chain", "    chain: [t0, t2]\n", "tracks[0].chain[1]", `chain[1] "t2" is not a child of chain[0] "t0"`, false},
		{"non-uniform joint", "    chain: [t0, t1, t2]\n", "tracks[0].chain[1]", `chain[1] "t1" has non-uniform scale`, true},
		{"path is not a Path3D", "    chain: [t0, t1]\n    clips:\n      - {start: 0s, duration: 1s, path: body}\n", "tracks[0].clips[0].path", `no Path3D object "body"`, false},
		{"missing path", "    chain: [t0, t1]\n    clips:\n      - {start: 0s, duration: 1s, path: nowhere}\n", "tracks[0].clips[0].path", `no Path3D object "nowhere"`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := cutscene.Parse([]byte(head + tc.track))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			doc := tailRigDoc()
			if tc.scale {
				t1 := &doc.Layers[0].Objects[1].Children[0].Children[0]
				sx := float32(2)
				t1.ScaleX = &sx
			}
			built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
			if err != nil {
				t.Fatalf("scenemodel.Build: %v", err)
			}
			_, err = cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built}})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("NewTimelinePlayer error = %v, want it to contain %q", err, tc.want)
			}
			var fe *cutscene.TimelineFieldError
			if !errors.As(err, &fe) || fe.Field != tc.field {
				t.Fatalf("NewTimelinePlayer error = %#v, want a TimelineFieldError at %s", err, tc.field)
			}
		})
	}
	t.Run("2D scene", func(t *testing.T) {
		c, err := cutscene.Parse([]byte(head + "    chain: [t0, t1]\n"))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		_, err = cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: &sceneformat.SceneDoc{Version: 2, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "t0"}}}}}})
		if err == nil || !strings.Contains(err.Error(), "splineik tracks") {
			t.Fatalf("NewTimelinePlayer error = %v, want a splineik dimension error", err)
		}
	})
}

func TestParseRefusesBadSplineIKTracksWithPositions(t *testing.T) {
	const head = "version: 2\nkind: timeline\nlength: 1s\ntracks:\n"
	const track = "  - kind: splineik\n    chain: [t0, t1]\n    clips:\n"
	for _, tc := range []struct {
		name, body, field string
	}{
		{"short chain", "  - kind: splineik\n    chain: [t0]\n", "tracks[0].chain"},
		{"repeated joint", "  - kind: splineik\n    chain: [t0, t1, t0]\n", "tracks[0].chain[2]"},
		{"blank joint", "  - kind: splineik\n    chain: [t0, ' ']\n", "tracks[0].chain[1]"},
		{"track target", "  - kind: splineik\n    target: t0\n    chain: [t0, t1]\n", "tracks[0].target"},
		{"upper on splineik", "  - kind: splineik\n    chain: [t0, t1]\n    upper: t0\n", "tracks[0].upper"},
		{"chain on another kind", "  - kind: activation\n    target: t0\n    chain: [t0, t1]\n", "tracks[0].chain"},
		{"no path", track + "      - {start: 0s, duration: 1s, distance: 0.5}\n", "tracks[0].clips[0].path"},
		{"clip target", track + "      - {start: 0s, duration: 1s, path: c, target: t0}\n", "tracks[0].clips[0]"},
		{"offset", track + "      - {start: 0s, duration: 1s, path: c, offset: [0, 1, 0]}\n", "tracks[0].clips[0]"},
		{"camera field", track + "      - {start: 0s, duration: 1s, path: c, fov: 40}\n", "tracks[0].clips[0]"},
		{"audio field", track + "      - {start: 0s, duration: 1s, path: c, volume: 0.5}\n", "tracks[0].clips[0]"},
		{"dialogue field", track + "      - {start: 0s, duration: 1s, path: c, line: hello}\n", "tracks[0].clips[0]"},
		{"custom field", track + "      - {start: 0s, duration: 1s, path: c, custom: {a: 1}}\n", "tracks[0].clips[0]"},
		{"non-finite distance", track + "      - {start: 0s, duration: 1s, path: c, distance: .nan}\n", "tracks[0].clips[0].distance"},
		{"non-finite toDistance", track + "      - {start: 0s, duration: 1s, path: c, toDistance: .inf}\n", "tracks[0].clips[0].toDistance"},
		{"both non-finite", track + "      - {start: 0s, duration: 1s, path: c, distance: .inf, toDistance: .nan}\n", "tracks[0].clips[0].distance"},
		{"hold easing", track + "      - {start: 0s, duration: 1s, path: c, easing: hold}\n", "tracks[0].clips[0].easing"},
		{"blend too long", track + "      - {start: 0s, duration: 1s, path: c, easeIn: 800ms, easeOut: 800ms}\n", "tracks[0].clips[0].easeOut"},
		{"distance on an ik clip", "  - kind: ik\n    upper: hip\n    lower: knee\n    end: ankle\n    clips:\n      - {start: 0s, duration: 1s, target: goal, pole: [0, 0, 1], distance: 1}\n", "tracks[0].clips[0]"},
		{"distance on an actor clip", "  - kind: actor\n    target: t0\n    clips:\n      - {start: 0s, duration: 1s, action: move3d, toPos: [0, 0, 0], distance: 3}\n", "tracks[0].clips[0]"},
		{"toDistance on a camera clip", "  - kind: camera\n    clips:\n      - {start: 0s, duration: 1s, action: cut3d, pos: [0, 0, 0], toDistance: 3}\n", "tracks[0].clips[0]"},
		{"mixed with 2D", "  - kind: actor\n    target: hero\n    clips:\n      - {start: 0s, duration: 1s, action: walk, toX: 1}\n  - kind: splineik\n    chain: [t0, t1]\n", "tracks[1].kind"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(head + tc.body)
			_, err := cutscene.Parse(data)
			loaderrtest.ExpectField(t, err, "", data, tc.field)
		})
	}
}

func TestSplineIKTrackRoundTrips(t *testing.T) {
	const doc = `# yaml-language-server: $schema=https://nsgo.games/schemas/cutscene.v2.json
version: 2
kind: timeline
length: 2s
tracks:
  - id: tail
    kind: splineik
    chain: [t0, t1, t2, t3]
    clips:
      - id: slither
        start: 0s
        duration: 2s
        easing: easeInOut
        path: tail_curve
        easeIn: 250ms
        distance: 0.25
        toDistance: 0.8
`
	c, err := cutscene.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	cl := c.Tracks[0].Clips[0]
	if c.Tracks[0].Kind != cutscene.TrackSplineIK || !slices.Equal(c.Tracks[0].Chain, tailJoints) || cl.Distance == nil || *cl.Distance != 0.25 || cl.ToDistance == nil || *cl.ToDistance != 0.8 {
		t.Fatalf("parsed track = %+v", c.Tracks[0])
	}
	out, err := cutscene.Encode(c)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if string(out) != doc {
		t.Fatalf("round trip changed the file:\n%s\nwant:\n%s", out, doc)
	}
}

// TestTimelineSplineIKGolden renders #3262's repro through scenemodel.Renderer on the software GPU, with the chain laid along the curve at 0s and slid 0.8 along it at 2s, and compares the frames against testdata/golden/splineik_laid.png and splineik_slid.png. UPDATE_GOLDEN=1 rewrites the references.
func TestTimelineSplineIKGolden(t *testing.T) {
	const (
		width  = 160
		height = 100
	)
	doc := tailRigDoc()
	// Small beads under each joint show where it is without the joints' own meshes overlapping, and body's box would hide the root.
	doc.Layers[0].Objects[1].Mesh = ""
	for o := &doc.Layers[0].Objects[1].Children[0]; ; {
		o.Mesh = ""
		s := float32(0.15)
		bead := sceneformat.ObjectDoc{ID: o.ID + "_bead", Mesh: "sphere", ScaleX: &s, ScaleY: &s, ScaleZ: &s}
		hasNext := len(o.Children) > 0
		o.Children = append(o.Children, bead)
		if !hasNext {
			break
		}
		o = &o.Children[0]
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	c, err := cutscene.Parse([]byte(tailCutscene + `  - kind: camera
    clips:
      - {start: 0s, duration: 2s, action: shot, pos: [0.9, 0.8, 3.2], lookAt: [0.9, 0.8, 0], fov: 50}
`))
	if err != nil {
		t.Fatal(err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built, Renderer: r, Aspect: float32(width) / float32(height)}})
	if err != nil {
		t.Fatal(err)
	}
	lights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.45, Y: 0.55, Z: 0.72}, Intensity: 0.35},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.5, Y: -0.9, Z: -0.6}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 0.96, Z: 0.9},
			Intensity: 2.0,
		}},
	}
	for _, shot := range []struct {
		name string
		at   time.Duration
	}{{"splineik_laid", 0}, {"splineik_slid", 2 * time.Second}} {
		tl.Seek(shot.at)
		cam, ok := tl.Camera3D()
		if !ok {
			t.Fatal("Camera3D returned false")
		}
		if _, err := r.Prepare(&cam, lights); err != nil {
			t.Fatalf("Prepare: %v", err)
		}
		enc := sr.Device().BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			Label:            "splineik.golden",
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
		assertGolden3D(t, gametest.GoldenPath("", shot.name), img)
	}
}

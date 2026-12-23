package anim3d_test

import (
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

const (
	pairOffsetJSON = `{"translation": [0, 0, -1.2], "rotation": [0, 1, 0, 0]}`
	pairEventsJSON = `[{"time": 0, "name": "start"}, {"time": 0.5, "name": "grab"}, {"time": 1, "name": "release"}]`
)

// buildPairFixture returns a glTF document with a two-node rig (root, hand) and the paired animations handshake_a and handshake_b, each 1 s long, moving the hand toward the partner and carrying the same contact events.
func buildPairFixture(t *testing.T) ([]byte, *gltf.Document) {
	t.Helper()
	var bin gltfBinBuilder
	times := bin.addFloatAccessor("SCALAR", 3, []float32{0, 0.5, 1}, true)
	handA := bin.addFloatAccessor("VEC3", 3, []float32{0, 1, 0, 0.3, 1.2, -0.4, 0.1, 1, 0}, false)
	handB := bin.addFloatAccessor("VEC3", 3, []float32{0, 1, 0, -0.3, 1.2, -0.4, -0.1, 1, 0}, false)
	anim := func(name, role, partner string, output int) map[string]any {
		return map[string]any{
			"name":     name,
			"samplers": []map[string]any{{"input": times, "output": output}},
			"channels": []map[string]any{{"sampler": 0, "target": map[string]any{"node": 1, "path": "translation"}}},
			"extras":   json.RawMessage(`{"nsgo_pair": {"role": "` + role + `", "partner": "` + partner + `", "offset": ` + pairOffsetJSON + `}, "nsgo_events": ` + pairEventsJSON + `}`),
		}
	}
	raw, err := json.Marshal(map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []map[string]any{{"nodes": []int{0}}},
		"nodes":  []map[string]any{{"name": "root", "children": []int{1}}, {"name": "hand"}},
		"animations": []map[string]any{
			anim("handshake_a", "a", "handshake_b", handA),
			anim("handshake_b", "b", "handshake_a", handB),
			{"name": "idle", "samplers": []map[string]any{{"input": times, "output": handA}}, "channels": []map[string]any{{"sampler": 0, "target": map[string]any{"node": 1, "path": "translation"}}}},
		},
		"buffers":     []map[string]any{{"byteLength": bin.buf.Len(), "uri": bin.dataURI()}},
		"bufferViews": bin.bufferViews,
		"accessors":   bin.accessors,
	})
	if err != nil {
		t.Fatalf("marshal fixture: %v", err)
	}
	doc, err := gltf.Load(raw, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	return raw, doc
}

func pairFixture(t *testing.T) (*gltf.Document, anim3d.ClipPair) {
	t.Helper()
	_, doc := buildPairFixture(t)
	var lib anim3d.Library
	if err := lib.AddGLTF(doc); err != nil {
		t.Fatalf("AddGLTF: %v", err)
	}
	pair, err := lib.Pair("handshake_a")
	if err != nil {
		t.Fatalf("Library.Pair: %v", err)
	}
	return doc, pair
}

func TestLoadPairsFromGLTFExtras(t *testing.T) {
	raw, doc := buildPairFixture(t)
	pairs, err := anim3d.LoadPairsFromGLTFExtras(raw)
	if err != nil {
		t.Fatalf("LoadPairsFromGLTFExtras: %v", err)
	}
	if len(pairs) != 2 {
		t.Fatalf("loaded %d pairings, want 2 (idle has none): %+v", len(pairs), pairs)
	}
	wantOffset := math3d.Transform{Pos: math3d.Vec3{Z: -1.2}, Rot: math3d.Quat{Y: 1}, Scale: math3d.Vec3One()}
	for name, want := range map[string]struct {
		role    anim3d.PairRole
		partner string
	}{"handshake_a": {anim3d.PairRoleA, "handshake_b"}, "handshake_b": {anim3d.PairRoleB, "handshake_a"}} {
		got := pairs[name]
		if got.Role != want.role || got.Partner != want.partner || !got.HasOffset || !got.Offset.ApproxEqual(wantOffset, 1e-6) {
			t.Errorf("%s pairing = %+v, want role %q partner %q offset %+v", name, got, want.role, want.partner, wantOffset)
		}
	}

	clips, err := anim3d.ClipsFromGLTF(doc)
	if err != nil {
		t.Fatalf("ClipsFromGLTF: %v", err)
	}
	if clips[2].Pair != nil {
		t.Errorf("idle Pair = %+v, want nil", clips[2].Pair)
	}
	for _, c := range clips[:2] {
		if c.Pair == nil || *c.Pair != pairs[c.Name] {
			t.Errorf("ClipFromGLTF(%s).Pair = %+v, want %+v", c.Name, c.Pair, pairs[c.Name])
		}
		if len(c.Events) != 3 {
			t.Errorf("%s has %d events next to nsgo_pair, want 3", c.Name, len(c.Events))
		}
	}

	t.Run("optional offset parts and normalization", func(t *testing.T) {
		got, err := anim3d.LoadPairsFromGLTFExtras([]byte(`{"animations": [
			{"name": "lift_a", "extras": {"nsgo_pair": {"role": "a", "partner": "lift_b"}}},
			{"extras": {"nsgo_pair": {"role": "b", "partner": "lift_a", "offset": {"rotation": [0, 0, 0, 2]}}}},
			{"name": "note", "extras": "not an object"}
		]}`))
		if err != nil {
			t.Fatalf("LoadPairsFromGLTFExtras: %v", err)
		}
		if a := got["lift_a"]; a.HasOffset || a.Role != anim3d.PairRoleA {
			t.Errorf("lift_a = %+v, want role a without offset", a)
		}
		b, ok := got["animation_1"]
		if !ok || !b.HasOffset || b.Offset.Pos != (math3d.Vec3{}) || b.Offset.Rot != math3d.QuatIdentity() {
			t.Errorf("animation_1 = %+v (found %v), want identity offset with the rotation normalized", b, ok)
		}
	})
}

func TestLoadPairsFromGLTFExtrasRefusesMalformed(t *testing.T) {
	for _, tc := range []struct {
		name, pair, field, problem string
	}{
		{"null", `null`, "animations[0].extras.nsgo_pair", "null"},
		{"not an object", `"a"`, "animations[0].extras.nsgo_pair", "string"},
		{"unknown key", `{"role": "a", "partner": "x", "ofset": {}}`, "animations[0].extras.nsgo_pair.ofset", `unknown field "ofset"`},
		{"duplicate key", `{"role": "a", "role": "b", "partner": "x"}`, "animations[0].extras.nsgo_pair.role", "more than once"},
		{"missing role", `{"partner": "x"}`, "animations[0].extras.nsgo_pair.role", "missing pair role"},
		{"bad role", `{"role": "c", "partner": "x"}`, "animations[0].extras.nsgo_pair.role", `unknown pair role "c"`},
		{"missing partner", `{"role": "a"}`, "animations[0].extras.nsgo_pair.partner", "missing partner"},
		{"empty partner", `{"role": "a", "partner": ""}`, "animations[0].extras.nsgo_pair.partner", "missing partner"},
		{"null offset", `{"role": "a", "partner": "x", "offset": null}`, "animations[0].extras.nsgo_pair.offset", "null"},
		{"unknown offset key", `{"role": "a", "partner": "x", "offset": {"scale": [1, 1, 1]}}`, "animations[0].extras.nsgo_pair.offset.scale", `unknown field "scale"`},
		{"short translation", `{"role": "a", "partner": "x", "offset": {"translation": [1, 2]}}`, "animations[0].extras.nsgo_pair.offset.translation", "has 2 numbers"},
		{"string in rotation", `{"role": "a", "partner": "x", "offset": {"rotation": [0, "1", 0, 0]}}`, "animations[0].extras.nsgo_pair.offset.rotation[1]", "string"},
		{"zero rotation", `{"role": "a", "partner": "x", "offset": {"rotation": [0, 0, 0, 0]}}`, "animations[0].extras.nsgo_pair.offset.rotation", "zero length"},
		{"overflowing translation", `{"role": "a", "partner": "x", "offset": {"translation": [1e300, 0, 0]}}`, "animations[0].extras.nsgo_pair.offset.translation[0]", "float32 range"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := "{\"animations\": [\n{\"name\": \"x_a\", \"extras\": {\"nsgo_pair\": " + tc.pair + "}}\n]}"
			_, err := anim3d.LoadPairsFromGLTFExtras([]byte(doc))
			e, ok := loaderr.As(err)
			if !ok {
				t.Fatalf("err = %v (%T), want *loaderr.Error", err, err)
			}
			if e.Field != tc.field || !strings.Contains(e.Problem, tc.problem) || e.Fix == "" {
				t.Errorf("err = %+v, want field %q, a problem containing %q and a fix", e, tc.field, tc.problem)
			}
			if e.Line != 2 {
				t.Errorf("Line = %d, want 2 (err: %v)", e.Line, err)
			}

			_, err = anim3d.ClipFromGLTF(&gltf.Document{Animations: []gltf.Animation{{Name: "x_a", Extras: json.RawMessage(`{"nsgo_pair": ` + tc.pair + `}`)}}}, 0)
			if ce, ok := loaderr.As(err); !ok || ce.Field != tc.field {
				t.Errorf("ClipFromGLTF err = %v, want *loaderr.Error at %s", err, tc.field)
			}
		})
	}
}

func pairedClip(name string, d time.Duration, p anim3d.ClipPairing) *anim3d.Clip {
	return &anim3d.Clip{Name: name, Duration: d, JointCount: 1, Pair: &p}
}

func TestNewClipPairValidates(t *testing.T) {
	off := math3d.Transform{Pos: math3d.Vec3{X: 1}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()}
	a := pairedClip("hug_a", time.Second, anim3d.ClipPairing{Role: anim3d.PairRoleA, Partner: "hug_b"})
	b := pairedClip("hug_b", time.Second, anim3d.ClipPairing{Role: anim3d.PairRoleB, Partner: "hug_a", Offset: off, HasOffset: true})

	pair, err := anim3d.NewClipPair(a, b)
	if err != nil {
		t.Fatalf("NewClipPair: %v", err)
	}
	if pair.A() != a || pair.B() != b || !pair.Offset().ApproxEqual(off, 0) {
		t.Errorf("pair = A %v B %v offset %+v, want the clips and B's offset", pair.A().Name, pair.B().Name, pair.Offset())
	}

	other := off
	other.Pos.X += 0.01
	for name, clips := range map[string][2]*anim3d.Clip{
		"swapped":          {b, a},
		"no metadata":      {{Name: "hug_a", Duration: time.Second}, b},
		"wrong partner":    {pairedClip("hug_a", time.Second, anim3d.ClipPairing{Role: anim3d.PairRoleA, Partner: "wave_b"}), b},
		"length differs":   {pairedClip("hug_a", 1500*time.Millisecond, anim3d.ClipPairing{Role: anim3d.PairRoleA, Partner: "hug_b"}), b},
		"offsets disagree": {pairedClip("hug_a", time.Second, anim3d.ClipPairing{Role: anim3d.PairRoleA, Partner: "hug_b", Offset: other, HasOffset: true}), b},
		"nil":              {nil, b},
	} {
		if _, err := anim3d.NewClipPair(clips[0], clips[1]); !errors.Is(err, anim3d.ErrClipPair) {
			t.Errorf("%s: err = %v, want ErrClipPair", name, err)
		}
	}
	if _, err := anim3d.NewPairPlayer(anim3d.ClipPair{}); !errors.Is(err, anim3d.ErrClipPair) {
		t.Errorf("NewPairPlayer(zero) err = %v, want ErrClipPair", err)
	}

	var lib anim3d.Library
	_ = lib.Add(a)
	_ = lib.Add(b)
	fromB, err := lib.Pair("hug_b")
	if err != nil || fromB.A() != a || fromB.B() != b {
		t.Errorf("Library.Pair(hug_b) = %v, %v, want hug_a as A", fromB, err)
	}
	_ = lib.Add(&anim3d.Clip{Name: "wave", Duration: time.Second})
	for _, name := range []string{"wave", "missing"} {
		if _, err := lib.Pair(name); !errors.Is(err, anim3d.ErrClipPair) {
			t.Errorf("Library.Pair(%s) err = %v, want ErrClipPair", name, err)
		}
	}
}

func assertTransformMat(t *testing.T, label string, got math3d.Transform, want math3d.Mat4) {
	t.Helper()
	m := got.ToMat4()
	for i := range m {
		if !(math.Abs(float64(m[i]-want[i])) <= 1e-4) {
			t.Fatalf("%s = %v, want %v", label, m, want)
		}
	}
}

func TestPairPlayerPlacesAndLocksBothCharacters(t *testing.T) {
	doc, pair := pairFixture(t)
	pp, err := anim3d.NewPairPlayer(pair)
	if err != nil {
		t.Fatalf("NewPairPlayer: %v", err)
	}
	playerA, _ := anim3d.NewPlayer(doc)
	playerB, _ := anim3d.NewPlayer(doc)
	// Players loop by default and may be set to ping-pong; a bound Player must still clamp at the pair's end.
	playerB.SetLoopMode(anim3d.LoopPingPong)
	if err := pp.BindPlayers(playerA, playerB); err != nil {
		t.Fatalf("BindPlayers: %v", err)
	}

	worldA := math3d.Transform{Pos: math3d.Vec3{X: 3, Y: 0.5, Z: -2}, Rot: math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, 0.7), Scale: math3d.Vec3{X: 1.5, Y: 1.5, Z: 1.5}}
	pp.Start(worldA)
	offset := math3d.Transform{Pos: math3d.Vec3{Z: -1.2}, Rot: math3d.Quat{Y: 1}, Scale: math3d.Vec3One()}
	assertTransformMat(t, "WorldB", pp.WorldB(), worldA.ToMat4().Mul(offset.ToMat4()))
	assertTransformMat(t, "WorldA", pp.WorldA(), worldA.ToMat4())

	// Step through speed changes, a pause and a reverse; the pair and both Players report one normalized time on every step.
	speeds := []float32{1, 1, 1.7, 1.7, 0.25, 0, -0.5, 4, 4, 4, 4}
	for i, speed := range speeds {
		pp.SetSpeed(speed)
		if i == 4 {
			pp.Pause()
		}
		if i == 5 {
			pp.Resume()
		}
		playerA.Step(16 * time.Millisecond) // a bound Player's own clock stays paused
		pp.Update(50 * time.Millisecond)
		na := float64(playerA.Time()) / float64(playerA.Duration())
		nb := float64(playerB.Time()) / float64(playerB.Duration())
		np := float64(pp.NormalizedTime())
		if !(math.Abs(na-nb) <= 1e-6) || !(math.Abs(na-np) <= 1e-6) {
			t.Fatalf("step %d (speed %v): normalized time A %v, B %v, pair %v", i, speed, na, nb, np)
		}
		wantA := pair.A().Sample(pp.Time()).Joints[1].Pos
		if got := playerA.LocalTransform(1).Pos; !got.ApproxEqual(wantA, 1e-5) || !pp.PoseA().Joints[1].Pos.ApproxEqual(wantA, 1e-5) {
			t.Fatalf("step %d: player A hand %v, pose A hand %v, want %v", i, got, pp.PoseA().Joints[1].Pos, wantA)
		}
		if got, want := playerB.LocalTransform(1).Pos, pp.PoseB().Joints[1].Pos; !got.ApproxEqual(want, 1e-5) {
			t.Fatalf("step %d: player B hand %v, want %v", i, got, want)
		}
	}
	// 2 steps at 1, 2 at 1.7, 1 paused, 1 at speed 0 and 1 back at -0.5 leave 245ms; 4 steps at 4 end the clip.
	if pp.Playing() || pp.Time() != time.Second || playerA.Time() != time.Second || playerB.Time() != time.Second {
		t.Errorf("after the last step: playing %v, times %v %v %v, want stopped at 1s", pp.Playing(), pp.Time(), playerA.Time(), playerB.Time())
	}
	assertTransformMat(t, "WorldB after playing", pp.WorldB(), worldA.ToMat4().Mul(offset.ToMat4()))

	pp.Seek(250 * time.Millisecond)
	if playerA.Time() != 250*time.Millisecond || playerB.Time() != 250*time.Millisecond {
		t.Errorf("Seek: player times %v %v, want 250ms", playerA.Time(), playerB.Time())
	}
}

func TestPairPlayerFiresSharedEventsOnTheSameStep(t *testing.T) {
	_, pair := pairFixture(t)
	pp, _ := anim3d.NewPairPlayer(pair)
	step := 0
	firedA := map[string][]int{}
	firedB := map[string][]int{}
	pp.EventsA().OnEvent(func(ev anim3d.FiredEvent) {
		if ev.Clip != "handshake_a" {
			t.Errorf("A received an event of %s", ev.Clip)
		}
		firedA[ev.Event.Name] = append(firedA[ev.Event.Name], step)
	})
	pp.EventsB().OnEvent(func(ev anim3d.FiredEvent) {
		if ev.Clip != "handshake_b" {
			t.Errorf("B received an event of %s", ev.Clip)
		}
		firedB[ev.Event.Name] = append(firedB[ev.Event.Name], step)
	})
	pp.Start(math3d.TransformIdentity())
	for ; step < 40; step++ {
		if step == 3 {
			pp.SetSpeed(1.37)
		}
		pp.Update(33 * time.Millisecond)
	}
	want := map[string]int{"start": 0, "grab": 0, "release": 0}
	for name := range want {
		if len(firedA[name]) != 1 || len(firedB[name]) != 1 || firedA[name][0] != firedB[name][0] {
			t.Errorf("%s fired on steps A %v B %v, want once each on the same step", name, firedA[name], firedB[name])
		}
	}
	if firedA["start"][0] != 0 {
		t.Errorf("start fired on step %d, want the first Update", firedA["start"][0])
	}
	if got := len(pp.EventsA().Drain()) + len(pp.EventsB().Drain()); got != 6 {
		t.Errorf("drained %d events, want 6", got)
	}

	t.Run("looping fires once per loop per character", func(t *testing.T) {
		pp, _ := anim3d.NewPairPlayer(pair)
		pp.SetLoop(true)
		pp.Start(math3d.TransformIdentity())
		for range 25 {
			pp.Update(100 * time.Millisecond)
		}
		count := func(evs []anim3d.FiredEvent, name string) int {
			n := 0
			for _, ev := range evs {
				if ev.Event.Name == name {
					n++
				}
			}
			return n
		}
		a, b := pp.EventsA().Drain(), pp.EventsB().Drain()
		if count(a, "grab") != 3 || count(b, "grab") != 3 {
			t.Errorf("grab fired %d and %d times over 2.5 loops, want 3 each", count(a, "grab"), count(b, "grab"))
		}
		if !pp.Playing() || pp.Time() != 500*time.Millisecond {
			t.Errorf("looping pair: playing %v at %v, want playing at 500ms", pp.Playing(), pp.Time())
		}
	})
}

func TestPairPlayerPairsRangedEventEdges(t *testing.T) {
	hold := anim3d.ClipEvent{Time: 0.2, Duration: 0.3, Name: "hold"}
	a := pairedClip("lift_a", time.Second, anim3d.ClipPairing{Role: anim3d.PairRoleA, Partner: "lift_b"})
	b := pairedClip("lift_b", time.Second, anim3d.ClipPairing{Role: anim3d.PairRoleB, Partner: "lift_a"})
	a.AddEvent(hold)
	b.AddEvent(hold)
	pair, err := anim3d.NewClipPair(a, b)
	if err != nil {
		t.Fatalf("NewClipPair: %v", err)
	}
	pp, _ := anim3d.NewPairPlayer(pair)
	type edge struct {
		step   int
		phase  anim3d.EventPhase
		weight float32
	}
	step := 0
	var gotA, gotB []edge
	pp.EventsA().OnEvent(func(ev anim3d.FiredEvent) { gotA = append(gotA, edge{step, ev.Phase, ev.Weight}) })
	pp.EventsB().OnEvent(func(ev anim3d.FiredEvent) { gotB = append(gotB, edge{step, ev.Phase, ev.Weight}) })

	pp.Start(math3d.TransformIdentity())
	for ; step < 6; step++ {
		pp.Update(100 * time.Millisecond)
	}
	want := []edge{{1, anim3d.EventBegin, 1}, {4, anim3d.EventEnd, 1}}
	if !slices.Equal(gotA, want) || !slices.Equal(gotB, want) {
		t.Fatalf("one pass: A %v, B %v, want %v for both", gotA, gotB, want)
	}

	// Restarting inside the range ends it at Weight 0 before the new run; seeking into a range does not deliver its EventEnd without an EventBegin.
	gotA, gotB = nil, nil
	pp.Start(math3d.TransformIdentity())
	pp.Update(300 * time.Millisecond)
	pp.Start(math3d.TransformIdentity())
	pp.Seek(400 * time.Millisecond)
	pp.Update(200 * time.Millisecond)
	want = []edge{{6, anim3d.EventBegin, 1}, {6, anim3d.EventEnd, 0}}
	if !slices.Equal(gotA, want) || !slices.Equal(gotB, want) {
		t.Errorf("restart and seek: A %v, B %v, want %v for both", gotA, gotB, want)
	}
}

func TestPairPlayerBlendsBIntoPlace(t *testing.T) {
	_, pair := pairFixture(t)
	pp, _ := anim3d.NewPairPlayer(pair)
	worldA := math3d.Transform{Pos: math3d.Vec3{X: 1}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()}
	fromB := math3d.Transform{Pos: math3d.Vec3{X: 5, Z: 4}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()}
	pp.StartFrom(worldA, fromB, 4)
	aligned := pp.AlignedWorldB()
	if !aligned.Pos.ApproxEqual(math3d.Vec3{X: 1, Z: -1.2}, 1e-5) {
		t.Fatalf("AlignedWorldB = %+v, want B 1.2 in front of A", aligned)
	}
	if !pp.WorldB().ApproxEqual(fromB, 1e-6) {
		t.Fatalf("WorldB at start = %+v, want fromB", pp.WorldB())
	}
	pp.Update(10 * time.Millisecond)
	pp.Pause()
	pp.Update(10 * time.Millisecond) // paused steps do not advance the blend-in
	pp.Resume()
	if got, want := pp.WorldB().Pos, fromB.Pos.Lerp(aligned.Pos, 0.25); !got.ApproxEqual(want, 1e-5) {
		t.Fatalf("WorldB after one step = %v, want %v", got, want)
	}
	for range 3 {
		pp.Update(10 * time.Millisecond)
	}
	if pp.WorldB() != aligned {
		t.Errorf("WorldB after 4 steps = %+v, want exactly %+v", pp.WorldB(), aligned)
	}
}

func TestPairPlayerBindPlayersRefusesMismatch(t *testing.T) {
	doc, pair := pairFixture(t)
	good, _ := anim3d.NewPlayer(doc)
	other, _ := anim3d.NewPlayer(&gltf.Document{Nodes: []gltf.Node{{Name: "root", Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()}}})
	pp, _ := anim3d.NewPairPlayer(pair)
	if err := pp.BindPlayers(good, other); !errors.Is(err, anim3d.ErrClipPair) || !errors.Is(err, anim3d.ErrAnimationNotFound) {
		t.Errorf("BindPlayers without B's animation: err = %v, want ErrClipPair and ErrAnimationNotFound", err)
	}
	pp.Start(math3d.TransformIdentity())
	pp.Update(100 * time.Millisecond)
	if good.Time() != 0 {
		t.Errorf("a refused BindPlayers bound player A anyway (time %v)", good.Time())
	}
}

func TestRetargetKeepsPairing(t *testing.T) {
	src := mixamoTPose(t)
	dst := mannequinAPose(t, 1.25)
	walk := walkClip(t, src)
	walk.Pair = &anim3d.ClipPairing{Role: anim3d.PairRoleA, Partner: "walk_b", Offset: math3d.TransformIdentity(), HasOffset: true}
	out, err := anim3d.Retarget(walk, src, dst, &mixamoMap, &mannequinMap, anim3d.RetargetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Pair == nil || *out.Pair != *walk.Pair || out.Pair == walk.Pair {
		t.Errorf("retargeted Pair = %+v, want a copy of %+v", out.Pair, walk.Pair)
	}
}

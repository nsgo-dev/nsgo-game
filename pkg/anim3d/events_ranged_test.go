package anim3d_test

import (
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// edgeCounts counts the begin and end edges of the event named name.
func edgeCounts(edges []anim3d.ClipEventEdge, name string) (begin, end int) {
	for _, e := range edges {
		if e.Event.Name != name {
			continue
		}
		switch e.Phase {
		case anim3d.EventBegin:
			begin++
		case anim3d.EventEnd:
			end++
		}
	}
	return begin, end
}

func TestRangedEventFiresBeginAndEndOnce(t *testing.T) {
	window := anim3d.ClipEvent{Time: 0.3, Duration: 0.4, Name: "warp"}
	seam := anim3d.ClipEvent{Time: 0.8, Duration: 0.5, Name: "seam"} // clamped to end at 1.0
	events := []anim3d.ClipEvent{window, seam, {Time: 0.5, Name: "hit"}}

	cases := []struct {
		name       string
		prev, next float32
		mode       anim3d.LoopMode
		begin, end int
	}{
		{"inside steps miss both edges", 0.35, 0.65, anim3d.LoopRepeat, 0, 0},
		{"step skips the whole window", 0.1, 0.9, anim3d.LoopOnce, 1, 1},
		{"step skips the whole window looping", 0.1, 0.9, anim3d.LoopRepeat, 1, 1},
		{"wrapped step across the seam", 0.9, 0.4, anim3d.LoopRepeat, 1, 0},
		{"unwrapped step across the seam", 0.9, 1.4, anim3d.LoopRepeat, 1, 0},
		{"step across a whole loop", 0.2, 1.2, anim3d.LoopRepeat, 1, 1},
		{"step across three loops", 0.2, 3.2, anim3d.LoopRepeat, 3, 3},
		{"non-looping step past the end", 0.6, 5, anim3d.LoopOnce, 0, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			edges := anim3d.CollectClipEventEdges(events, c.prev, c.next, 1, c.mode)
			if b, e := edgeCounts(edges, "warp"); b != c.begin || e != c.end {
				t.Fatalf("warp edges = %d begin, %d end, want %d, %d (%+v)", b, e, c.begin, c.end, edges)
			}
		})
	}

	// Many small and uneven steps over two loops fire each edge of each ranged event once per loop.
	steps := []float32{0.013, 0.29, 0.004, 0.07, 0.21, 0.333, 0.05}
	var all []anim3d.ClipEventEdge
	tm := float32(0)
	for i := 0; tm < 2; i++ {
		next := min(tm+steps[i%len(steps)], 2)
		all = append(all, anim3d.CollectClipEventEdges(events, tm, next, 1, anim3d.LoopRepeat)...)
		tm = next
	}
	for _, name := range []string{"warp", "seam"} {
		if b, e := edgeCounts(all, name); b != 2 || e != 2 {
			t.Fatalf("%s over two loops: %d begin, %d end, want 2 and 2", name, b, e)
		}
	}

	// Edges come in crossing order, the instant event between the window's begin and end.
	got := anim3d.CollectClipEventEdges(events, 0.1, 0.9, 1, anim3d.LoopOnce)
	var order []string
	for _, e := range got {
		order = append(order, e.Event.Name+":"+e.Phase.String())
	}
	if want := []string{"warp:begin", "hit:instant", "warp:end", "seam:begin"}; !reflect.DeepEqual(order, want) {
		t.Fatalf("edge order = %v, want %v", order, want)
	}

	// CollectClipEvents keeps reporting each event once, on entry.
	if got := anim3d.CollectClipEvents(events, 0.1, 0.9, 1, false); len(got) != 3 {
		t.Fatalf("CollectClipEvents = %+v, want warp, hit and seam once each", got)
	}
}

func TestRangedEventPingPongPasses(t *testing.T) {
	events := []anim3d.ClipEvent{
		{Time: 0.3, Duration: 0.4, Name: "warp"},
		{Time: 0.8, Duration: 0.5, Name: "seam"}, // clamped to end at the reversal peak
		{Time: 0.5, Name: "hit"},
		{Time: 1, Name: "peak"},
	}
	order := func(edges []anim3d.ClipEventEdge) []string {
		var out []string
		for _, e := range edges {
			out = append(out, e.Event.Name+":"+e.Phase.String())
		}
		return out
	}

	// One cycle is a forward pass and a reverse pass; the reverse pass enters each range at its end. The range that reaches the peak ends the forward pass there and begins the reverse one, and the instant at the peak fires once.
	want := []string{
		"warp:begin", "hit:instant", "warp:end", "seam:begin", "seam:end", "peak:instant",
		"seam:begin", "seam:end", "warp:begin", "hit:instant", "warp:end",
	}
	if got := order(anim3d.CollectClipEventEdges(events, 0, 2, 1, anim3d.LoopPingPong)); !reflect.DeepEqual(got, want) {
		t.Fatalf("one ping-pong cycle = %v, want %v", got, want)
	}

	// Small uneven steps over two cycles, then the same with wrapped phases, fire each edge once per pass.
	steps := []float32{0.013, 0.29, 0.004, 0.07, 0.21, 0.333, 0.05}
	for _, wrap := range []bool{false, true} {
		var all []anim3d.ClipEventEdge
		tm := float32(0)
		for i := 0; tm < 4; i++ {
			next := min(tm+steps[i%len(steps)], 4)
			from, to := tm, next
			if wrap {
				from, to = float32(math.Mod(float64(tm), 2)), float32(math.Mod(float64(next), 2))
			}
			all = append(all, anim3d.CollectClipEventEdges(events, from, to, 1, anim3d.LoopPingPong)...)
			tm = next
		}
		for _, name := range []string{"warp", "seam"} {
			if b, e := edgeCounts(all, name); b != 4 || e != 4 {
				t.Fatalf("%s over two cycles (wrapped %v): %d begin, %d end, want 4 and 4", name, wrap, b, e)
			}
		}
	}

	// A state machine playing a ping-pong clip forward or backward pairs every begin with an end.
	for _, speed := range []float32{1, -1} {
		clip := jointOnlyClip(0, false, events[0])
		clip.LoopMode = anim3d.LoopPingPong
		sm := anim3d.NewStateMachine("s")
		sm.AddState(anim3d.State{Name: "s", Clip: clip, Speed: speed})
		var phases []anim3d.EventPhase
		for range 20 {
			sm.Update(100 * time.Millisecond)
			for _, ev := range sm.DrainEvents() {
				phases = append(phases, ev.Phase)
			}
		}
		if want := []anim3d.EventPhase{anim3d.EventBegin, anim3d.EventEnd, anim3d.EventBegin, anim3d.EventEnd}; !reflect.DeepEqual(phases, want) {
			t.Fatalf("speed %v: phases over one cycle = %v, want %v", speed, phases, want)
		}
	}
}

func TestStateMachineFiresRangedEventPhases(t *testing.T) {
	window := anim3d.ClipEvent{Time: 0.25, Duration: 0.375, Name: "warp"}
	for _, c := range []struct {
		name  string
		speed float32
		want  []anim3d.EventPhase
	}{
		{"forward", 1, []anim3d.EventPhase{anim3d.EventBegin, anim3d.EventEnd}},
		{"reverse", -1, []anim3d.EventPhase{anim3d.EventBegin, anim3d.EventEnd}},
	} {
		t.Run(c.name, func(t *testing.T) {
			sm := anim3d.NewStateMachine("s")
			sm.AddState(anim3d.State{Name: "s", Clip: jointOnlyClip(0, true, window), Speed: c.speed})
			var phases []anim3d.EventPhase
			var beginAt []int
			for i := range 10 {
				sm.Update(100 * time.Millisecond)
				for _, ev := range sm.DrainEvents() {
					phases = append(phases, ev.Phase)
					if ev.Phase == anim3d.EventBegin {
						beginAt = append(beginAt, i)
					}
				}
			}
			if !reflect.DeepEqual(phases, c.want) {
				t.Fatalf("phases over one loop = %v, want %v", phases, c.want)
			}
			// Forward playback enters at 0.25 s, on step 2 (0.2 -> 0.3); reverse playback enters at the window's end, 0.625 s, on step 3 (0.7 -> 0.6).
			wantBegin := 2
			if c.speed < 0 {
				wantBegin = 3
			}
			if beginAt[0] != wantBegin {
				t.Fatalf("begin fired on step %d, want %d", beginAt[0], wantBegin)
			}
		})
	}

	clip := jointOnlyClip(0, false, window)
	fired := anim3d.NewEventDispatcher().DispatchClip(clip, "s", 0, 1, 1)
	if len(fired) != 2 || fired[0].Phase != anim3d.EventBegin || fired[1].Phase != anim3d.EventEnd {
		t.Fatalf("DispatchClip = %+v, want begin then end", fired)
	}
}

// TestStateMachinePairsRangedEventEdges checks that a StateMachine ends every range it began, even when the state stops playing inside it, and drops an end whose begin it did not deliver.
func TestStateMachinePairsRangedEventEdges(t *testing.T) {
	const step = 125 * time.Millisecond
	hitbox := anim3d.ClipEvent{Time: 0.25, Duration: 0.5, Name: "hitbox"}
	for _, c := range []struct {
		name      string
		threshold float32
		window    anim3d.ClipEvent
		start     string
		// cut runs after three steps of the start state, at clip time 0.375; it returns the steps to run after it.
		cut          func(sm *anim3d.StateMachine) int
		wantPairs    int
		wantEndOnCut bool
		wantEndW     float32
	}{
		{name: "instant transition", window: hitbox, start: "attack", cut: func(sm *anim3d.StateMachine) int {
			sm.SetState("react", 0)
			return 8
		}, wantPairs: 1, wantEndOnCut: true},
		{name: "interrupted crossfade", window: hitbox, start: "attack", cut: func(sm *anim3d.StateMachine) int {
			sm.SetState("react", 2*step)
			sm.Update(step)
			sm.SetState("other", 2*step)
			return 8
		}, wantPairs: 1, wantEndOnCut: true},
		{name: "crossfade finishes inside range", window: hitbox, start: "attack", cut: func(sm *anim3d.StateMachine) int {
			sm.SetState("react", 2*step)
			sm.Update(step)
			sm.Update(step)
			return 8
		}, wantPairs: 1, wantEndOnCut: true},
		// The outgoing state's weight at the step that leaves the range (0.375) is below the threshold.
		{name: "end below threshold", threshold: 0.5, window: hitbox, start: "attack", cut: func(sm *anim3d.StateMachine) int {
			sm.SetState("react", 4*step)
			return 8
		}, wantPairs: 1, wantEndW: 0.375},
		// The incoming state enters the range at weight 0.125 and leaves it at 0.625, so neither edge fires.
		{name: "begin below threshold", threshold: 0.5, window: anim3d.ClipEvent{Time: 0, Duration: 0.375, Name: "hitbox"}, start: "other", cut: func(sm *anim3d.StateMachine) int {
			sm.SetState("attack", 4*step)
			return 8
		}, wantPairs: 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			sm := anim3d.NewStateMachine(c.start)
			sm.AddState(anim3d.State{Name: "attack", Clip: jointOnlyClip(0, false, c.window)})
			sm.AddState(anim3d.State{Name: "react", Clip: jointOnlyClip(1, true)})
			sm.AddState(anim3d.State{Name: "other", Clip: jointOnlyClip(2, true)})
			sm.SetEventWeightThreshold(c.threshold)
			var fired []anim3d.FiredEvent
			sm.OnEvent(func(ev anim3d.FiredEvent) { fired = append(fired, ev) })
			for range 3 {
				sm.Update(step)
			}
			after := c.cut(sm)
			cutEvents := len(fired)
			for range after {
				sm.Update(step)
			}

			var phases []anim3d.EventPhase
			for _, ev := range fired {
				if ev.Event.Name != "hitbox" || ev.State != "attack" {
					t.Fatalf("fired %+v, want only the attack state's hitbox", ev)
				}
				phases = append(phases, ev.Phase)
			}
			var want []anim3d.EventPhase
			for range c.wantPairs {
				want = append(want, anim3d.EventBegin, anim3d.EventEnd)
			}
			if !reflect.DeepEqual(phases, want) {
				t.Fatalf("phases = %v, want %v", phases, want)
			}
			if c.wantPairs == 0 {
				return
			}
			if endOnCut := cutEvents == len(fired); endOnCut != c.wantEndOnCut {
				t.Fatalf("end fired by the cut = %v, want %v", endOnCut, c.wantEndOnCut)
			}
			if got := fired[len(fired)-1].Weight; got != c.wantEndW {
				t.Fatalf("end weight = %v, want %v", got, c.wantEndW)
			}
		})
	}
}

func TestRangedEventSidecarRoundTrip(t *testing.T) {
	in := map[string][]anim3d.ClipEvent{
		"vault": {
			{Time: 0.25, Duration: 0.5, Name: "warp", Data: map[string]any{"bone": "hand_l"}},
			{Time: 0.1, Name: "jump"},
		},
	}
	data, err := anim3d.MarshalEventsSidecar(in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"version": 2`) || !strings.Contains(string(data), `"duration": 0.5`) {
		t.Fatalf("sidecar lacks version 2 or the duration:\n%s", data)
	}
	out, err := anim3d.LoadEventsSidecar(data)
	if err != nil {
		t.Fatal(err)
	}
	want := []anim3d.ClipEvent{in["vault"][1], in["vault"][0]}
	if !reflect.DeepEqual(out["vault"], want) {
		t.Fatalf("round trip = %+v, want %+v", out["vault"], want)
	}
	again, err := anim3d.MarshalEventsSidecar(out)
	if err != nil || string(again) != string(data) {
		t.Fatalf("second marshal differs (err %v):\n%s\n---\n%s", err, data, again)
	}

	// Version 1 files still load, but cannot carry durations.
	if got, err := anim3d.LoadEventsSidecar([]byte(`{"version": 1, "clips": {"run": [{"time": 0.5, "name": "step"}]}}`)); err != nil || len(got["run"]) != 1 {
		t.Fatalf("version 1 sidecar: %v, %v", got, err)
	}
	for _, c := range []struct {
		name, data, field, problem string
	}{
		{"duration in version 1", "{\n  \"version\": 1,\n  \"clips\": {\"run\": [{\"time\": 0.5, \"duration\": 0.2, \"name\": \"step\"}]}\n}", "clips.run[0].duration", "event durations need sidecar version 2"},
		{"negative duration", "{\n  \"version\": 2,\n  \"clips\": {\"run\": [{\"time\": 0.5, \"duration\": -0.2, \"name\": \"step\"}]}\n}", "clips.run[0].duration", "duration -0.2 is negative"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := anim3d.LoadEventsSidecar([]byte(c.data))
			le, ok := loaderr.As(err)
			if !ok || le.Field != c.field || !strings.Contains(le.Problem, c.problem) || le.Line != 3 {
				t.Fatalf("err = %#v, want field %s line 3 and problem %q", err, c.field, c.problem)
			}
		})
	}

	// glTF extras read the same field.
	gltfJSON := []byte(`{"asset":{"version":"2.0"},"animations":[{"name":"vault","channels":[],"samplers":[],"extras":{"nsgo_events":[{"time":0.25,"duration":0.5,"name":"warp"}]}}]}`)
	got, err := anim3d.LoadEventsFromGLTFExtras(gltfJSON)
	if err != nil || len(got["vault"]) != 1 || got["vault"][0].Duration != 0.5 {
		t.Fatalf("glTF extras = %+v, %v; want one event with duration 0.5", got, err)
	}
}

func TestClipEventSpan(t *testing.T) {
	start, end := anim3d.ClipEvent{Time: 0.25, Duration: 0.5}.Span()
	if start != 250*time.Millisecond || end != 750*time.Millisecond {
		t.Fatalf("Span = %v, %v; want 250ms, 750ms", start, end)
	}
	start, end = anim3d.ClipEvent{Time: 0.25}.Span()
	if start != end || start != 250*time.Millisecond {
		t.Fatalf("instant Span = %v, %v; want 250ms twice", start, end)
	}
}

func TestSubclipTrimsRangedEvents(t *testing.T) {
	clip := jointOnlyClip(0, false,
		anim3d.ClipEvent{Time: 0.3, Duration: 0.4, Name: "warp"},
		anim3d.ClipEvent{Time: 0.8, Duration: 0.5, Name: "seam"},
		anim3d.ClipEvent{Time: 0.1, Duration: 0.2, Name: "before"},
	)
	sub, err := anim3d.Subclip(clip, "sub", 0.4, 0.9)
	if err != nil {
		t.Fatal(err)
	}
	near := func(a, b float32) bool { return math.Abs(float64(a-b)) < 1e-6 }
	if len(sub.Events) != 2 {
		t.Fatalf("subclip events = %+v, want warp and seam", sub.Events)
	}
	// The window that began before the subclip keeps its part inside it; the one running past the end keeps its duration.
	if ev := sub.Events[0]; ev.Name != "warp" || !near(ev.Time, 0) || !near(ev.Duration, 0.3) {
		t.Fatalf("trimmed window = %+v, want time 0 and duration 0.3", ev)
	}
	if ev := sub.Events[1]; ev.Name != "seam" || !near(ev.Time, 0.4) || ev.Duration != 0.5 {
		t.Fatalf("later window = %+v, want time 0.4 and duration 0.5", ev)
	}
}

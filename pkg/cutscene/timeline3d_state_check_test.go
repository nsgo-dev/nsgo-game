package cutscene_test

import (
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// stateClipsCutscene returns the issue's repro: an actor track on hero with a "wave" state clip, then a move3d clip that plays "walk".
func stateClipsCutscene() cutscene.Cutscene {
	return cutscene.Cutscene{
		Version: cutscene.CurrentVersion,
		Kind:    cutscene.KindTimeline,
		Length:  cutscene.Duration(2 * time.Second),
		Tracks: []cutscene.Track{{
			Kind:   cutscene.TrackActor,
			Target: "hero",
			Clips: []cutscene.Clip{
				{Start: 0, Duration: cutscene.Duration(time.Second), Action: cutscene.ActionState, State: "wave"},
				{Start: cutscene.Duration(time.Second), Duration: cutscene.Duration(time.Second), Action: cutscene.ActionMove3D, ToPos: vec3Ptr(0, 0, 2), State: "walk"},
			},
		}},
	}
}

// builtHeroScene returns the built 3D test scene, which has a hero object.
func builtHeroScene(t *testing.T) *scenemodel.Built {
	t.Helper()
	built, err := scenemodel.Build(make3DTestSceneDoc(), scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	return built
}

// heroGraph returns an animation graph whose one machine layer has the states idle and walk.
func heroGraph(t *testing.T) *anim3d.Graph {
	t.Helper()
	clip := func(name string) gltf.Animation {
		return gltf.Animation{Name: name, Duration: 1, Channels: []gltf.AnimationChannel{{
			TargetNode: 0, Path: gltf.PathTranslation, Interpolation: gltf.InterpolationLinear,
			Times: []float32{0, 1}, Values: []float32{0, 0, 0, 0, 0, 0}, Stride: 3,
		}}}
	}
	doc := &gltf.Document{
		Nodes:      []gltf.Node{{Name: "root", Parent: -1, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One()}},
		Animations: []gltf.Animation{clip("idle"), clip("walk")},
	}
	lib := resource.NewLibrary(fstest.MapFS{"hero.animgraph.yaml": {Data: []byte(`type: animgraph
version: 1
model: models/hero.glb
root:
  layers:
    - name: base
      machine:
        entry: idle
        states:
          - name: idle
            clip: idle
          - name: walk
            clip: walk
`)}})
	g, err := anim3d.LoadGraph(lib, "hero.animgraph.yaml", doc)
	if err != nil {
		t.Fatalf("LoadGraph: %v", err)
	}
	return g
}

// wantStateError checks that err is a *loaderr.Error at field whose text names the actor and each of want.
func wantStateError(t *testing.T, err error, field string, want ...string) {
	t.Helper()
	e, ok := loaderr.As(err)
	if !ok {
		t.Fatalf("NewTimelinePlayer error = %v, want a *loaderr.Error", err)
	}
	if e.Field != field || e.Fix == "" {
		t.Fatalf("error field = %q, fix = %q (%v), want %s with a fix", e.Field, e.Fix, err, field)
	}
	for _, w := range append([]string{`"hero"`}, want...) {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("error %q does not contain %q", err, w)
		}
	}
}

// TestNewTimelinePlayerRefusesUnplayable3DStates checks that a 3D actor state, from a state clip or a move3d clip's state field, that nothing would play is an error naming the clip's state field and the actor, instead of a clip that silently does nothing.
func TestNewTimelinePlayerRefusesUnplayable3DStates(t *testing.T) {
	t.Run("no resolver", func(t *testing.T) {
		_, err := cutscene.NewTimelinePlayer(stateClipsCutscene(), cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: builtHeroScene(t)}})
		wantStateError(t, err, "tracks[0].clips[0].state", `"wave"`, "no StateMachine or Graph resolves the actor", "animation track")
	})
	t.Run("resolver for another actor", func(t *testing.T) {
		_, err := cutscene.NewTimelinePlayer(stateClipsCutscene(), cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{
			Built:        builtHeroScene(t),
			StateMachine: func(string) *anim3d.StateMachine { return nil },
			Graph:        func(string) *anim3d.Graph { return nil },
		}})
		wantStateError(t, err, "tracks[0].clips[0].state", "no StateMachine or Graph resolves the actor")
	})
	t.Run("move3d state", func(t *testing.T) {
		c := stateClipsCutscene()
		c.Tracks[0].Clips[0].State = ""
		c.Tracks[0].Clips[0].Action = cutscene.ActionMove3D
		c.Tracks[0].Clips[0].ToPos = vec3Ptr(0, 0, 1)
		_, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: builtHeroScene(t)}})
		wantStateError(t, err, "tracks[0].clips[1].state", `"walk"`)
	})
	t.Run("state machine without the state", func(t *testing.T) {
		sm := anim3d.NewStateMachine("walk")
		sm.AddState(anim3d.State{Name: "walk"})
		_, err := cutscene.NewTimelinePlayer(stateClipsCutscene(), cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{
			Built:        builtHeroScene(t),
			StateMachine: func(id string) *anim3d.StateMachine { return sm },
		}})
		wantStateError(t, err, "tracks[0].clips[0].state", `state machine of actor "hero" has no state "wave"`)
	})
	t.Run("graph without the state", func(t *testing.T) {
		g := heroGraph(t)
		_, err := cutscene.NewTimelinePlayer(stateClipsCutscene(), cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{
			Built: builtHeroScene(t),
			Graph: func(string) *anim3d.Graph { return g },
		}})
		wantStateError(t, err, "tracks[0].clips[0].state", `animation graph of actor "hero" has no state "wave"`)
	})
}

// TestNewTimelinePlayerAccepts3DStatesThatPlay checks that 3D state clips are accepted when the actor's state machine or graph has their states, or when the game handles states through OnActorState alone.
func TestNewTimelinePlayerAccepts3DStatesThatPlay(t *testing.T) {
	sm := anim3d.NewStateMachine("walk")
	sm.AddState(anim3d.State{Name: "wave"})
	sm.AddState(anim3d.State{Name: "walk"})
	var states []string
	for name, target := range map[string]cutscene.TimelineTarget{
		"state machine": {Scene3D: &cutscene.Scene3DTarget{Built: builtHeroScene(t), StateMachine: func(string) *anim3d.StateMachine { return sm }}},
		"OnActorState":  {Scene3D: &cutscene.Scene3DTarget{Built: builtHeroScene(t)}, OnActorState: func(id, state string) { states = append(states, id+":"+state) }},
	} {
		tl, err := cutscene.NewTimelinePlayer(stateClipsCutscene(), target)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		tl.Play()
		tl.Update(1500 * time.Millisecond)
	}
	if len(states) == 0 || states[0] != "hero:wave" {
		t.Fatalf("OnActorState calls = %v, want hero:wave first", states)
	}

	c := stateClipsCutscene()
	c.Tracks[0].Clips[0].State = "walk"
	g := heroGraph(t)
	if _, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: builtHeroScene(t), Graph: func(string) *anim3d.Graph { return g }}}); err != nil {
		t.Fatalf("graph with the state: %v", err)
	}
}

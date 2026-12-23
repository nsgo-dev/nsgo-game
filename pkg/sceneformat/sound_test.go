package sceneformat_test

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/lights2d"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type soundAtlasResolver struct {
	sceneformat.AtlasMap
	sceneformat.SoundMap
}

func startTestSoundMixer(t *testing.T) (*nsgotest.App, *sound.Mixer, *sound.Effect) {
	t.Helper()
	var mixer *sound.Mixer
	var fx *sound.Effect
	const uri = "asset:sounds/waterfall.wav"
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mixer = sound.NewMixer(cx, "scene_sound")
		audio.LoadSound(cx, audio.Source{URI: uri}, func(s *audio.Sound, err error) {
			if err != nil {
				t.Errorf("LoadSound: %v", err)
				return
			}
			fx = mixer.Effect(s, "ambient", 8)
		})
		return core.View{}
	}, nsgotest.Environment(core.Environment{Audio: true}), func(a *nsgotest.App) {
		a.AudioDurations = map[string]time.Duration{uri: time.Second}
	})
	if fx == nil {
		t.Fatal("test effect did not load")
	}
	return app, mixer, fx
}

func near32(a, b float32) bool { return math.Abs(float64(a-b)) < 1e-2 }

func TestSoundComponentValidationAndRoundTrip(t *testing.T) {
	reg := sceneformat.SoundComponentRegistry()
	if !sceneformat.IsSoundComponent(sceneformat.SoundComponentName) || sceneformat.IsSoundComponent("other") {
		t.Fatal("IsSoundComponent unexpected result")
	}

	raw := `version: 4
layers:
  - name: world
    objects:
      - id: waterfall
        x: 120
        y: 40
        components:
          sound:
            sound: sounds/waterfall.sound.yaml
            autoplay: true
            loop: true
            near: 20
            far: 300
            farCutoffHz: 800
            doppler: true
            bus: ambient
            volume: 0.75
`
	doc, err := sceneformat.ParseWith([]byte(raw), sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith valid sound component: %v", err)
	}
	spec, ok, err := sceneformat.ExtractSoundEmitter(&doc.Layers[0].Objects[0])
	if err != nil || !ok {
		t.Fatalf("ExtractSoundEmitter = %+v, %v, %v", spec, ok, err)
	}
	if spec.Sound != "sounds/waterfall.sound.yaml" || !spec.Autoplay || !spec.Loop || spec.Near != 20 || spec.Far != 300 || spec.FarCutoffHz != 800 || !spec.Doppler || spec.Bus != "ambient" || !near32(spec.Volume, 0.75) {
		t.Fatalf("unexpected spec: %+v", spec)
	}

	// Deterministic YAML round-trip.
	enc1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	doc2, err := sceneformat.ParseWith(enc1, sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith round-trip: %v", err)
	}
	enc2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if string(enc1) != string(enc2) {
		t.Fatalf("round-trip non-deterministic:\n%s\n---\n%s", enc1, enc2)
	}

	// Dependencies tracks components.sound as DependencySound.
	deps, err := sceneformat.Dependencies(doc, nil)
	if err != nil {
		t.Fatalf("Dependencies: %v", err)
	}
	if len(deps) != 1 || deps[0].Kind != sceneformat.DependencySound || deps[0].Path != "sounds/waterfall.sound.yaml" {
		t.Fatalf("Dependencies = %+v, want [{sound sounds/waterfall.sound.yaml}]", deps)
	}

	// Invalid component cases: unknown field, negative far, near > far, missing/invalid path.
	badCases := []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name:    "unknown field refused by ComponentRegistry",
			yaml:    "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: a\n        components:\n          sound: {sound: sounds/a.sound.yaml, bogus: 1}\n",
			wantErr: "bogus",
		},
		{
			name:    "negative far refused",
			yaml:    "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: a\n        components:\n          sound: {sound: sounds/a.sound.yaml, far: -10}\n",
			wantErr: "far",
		},
		{
			name:    "volume above 1 refused",
			yaml:    "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: a\n        components:\n          sound: {sound: sounds/a.sound.yaml, volume: 1.5}\n",
			wantErr: "volume",
		},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.ParseWith([]byte(tc.yaml), sceneformat.ParseOptions{Components: reg})
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("ParseWith err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}

	// ExtractSoundEmitter rejects missing path and near > far.
	docNearGtFar, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: a\n        components:\n          sound: {sound: sounds/a.sound.yaml, near: 200, far: 100}\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if _, _, err := sceneformat.ExtractSoundEmitter(&docNearGtFar.Layers[0].Objects[0]); err == nil || !strings.Contains(err.Error(), "near") {
		t.Fatalf("expected near > far error, got %v", err)
	}
	docNoPath, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: a\n        components:\n          sound: {autoplay: true}\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if _, _, err := sceneformat.ExtractSoundEmitter(&docNoPath.Layers[0].Objects[0]); err == nil || !strings.Contains(err.Error(), "sound") {
		t.Fatalf("expected missing sound path error, got %v", err)
	}
}

func TestBuiltSceneSoundEmitter2DPlayPanDopplerAndDistanceCulling(t *testing.T) {
	app, mixer, fx := startTestSoundMixer(t)

	raw := `version: 4
layers:
  - name: world
    objects:
      - id: waterfall
        x: 100
        y: 0
        components:
          sound:
            sound: sounds/waterfall.sound.yaml
            autoplay: true
            loop: true
            near: 20
            far: 300
            farCutoffHz: 600
            doppler: true
            volume: 0.8
      - id: cave
        x: 500
        y: 0
        soundZone:
          bus: cave
          fade: 0.4
          reverbSend: 0.8
          radius: 100
`
	doc, err := sceneformat.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	res := &resource.Sound{
		Header:  resource.Header{Type: resource.KindSound, Version: 1},
		Bus:     "ambient",
		Doppler: true,
		Variants: []resource.SoundVariant{
			{Source: "sounds/waterfall.wav"},
		},
	}
	resolver := soundAtlasResolver{
		AtlasMap: sceneformat.AtlasMap{},
		SoundMap: sceneformat.SoundMap{
			"sounds/waterfall.sound.yaml": {Effect: fx, Resource: res},
		},
	}
	built, err := sceneformat.Build(doc, resolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.SoundMixer = mixer
	if len(built.SoundEmitters) != 1 || built.Objects["waterfall"].SoundEmitter == nil {
		t.Fatalf("expected 1 sound emitter on waterfall, got %d", len(built.SoundEmitters))
	}
	em := built.Objects["waterfall"].SoundEmitter

	// Listener at origin (distance 100 < 300): emitter starts and pans right (+100/200 = +0.5).
	listener := sound.Listener2D{
		Position: math2d.V2(0, 0),
		Near:     20,
		Far:      300,
		PanWidth: 200,
	}
	built.UpdateSounds(listener, 16*time.Millisecond)
	app.Settle()
	if !em.Playing() || em.Culled() || em.Playback() == nil {
		t.Fatalf("expected waterfall emitter to play within range: playing=%v culled=%v", em.Playing(), em.Culled())
	}
	if snap := mixer.DebugSnapshot(); snap.ActiveVoices != 1 {
		t.Fatalf("ActiveVoices = %d, want 1", snap.ActiveVoices)
	}
	ap := app.Sounds[0].Playbacks[0]
	if !near32(ap.Pan, 0.5) {
		t.Fatalf("initial pan = %v, want 0.5", ap.Pan)
	}
	if !(em.CutoffHz() > 600 && em.CutoffHz() < 20000) {
		t.Fatalf("expected intermediate distance cutoff, got %v", em.CutoffHz())
	}

	// Move waterfall object toward listener at -100 units/s (over 100ms: x goes 100 -> 90, velocity -100):
	// pan decreases and Doppler pitch rises above 1.0!
	built.Objects["waterfall"].Doc.X = 90
	built.Objects["waterfall"].Sync()
	built.UpdateSounds(listener, 100*time.Millisecond)
	app.Settle()
	if !near32(ap.Pan, 0.45) {
		t.Fatalf("moved pan = %v, want 0.45", ap.Pan)
	}
	if !(ap.Rate > 1.2) {
		t.Fatalf("approaching emitter Doppler rate = %v, want > 1.2", ap.Rate)
	}

	// Move listener beyond Far (x = 500 -> distance 410 >= 300):
	// emitter MUST stop playback and hold ZERO active voices!
	listener.Position = math2d.V2(500, 0)
	built.UpdateSounds(listener, 200*time.Millisecond)
	app.Settle()
	if em.Playing() || !em.Culled() || em.Playback() != nil {
		t.Fatalf("expected culled emitter outside far: playing=%v culled=%v pb=%v", em.Playing(), em.Culled(), em.Playback())
	}
	if snap := mixer.DebugSnapshot(); snap.ActiveVoices != 0 {
		t.Fatalf("culled emitter still holds voices: ActiveVoices = %d, want 0", snap.ActiveVoices)
	}
	// Listener at (500, 0) is also inside the cave soundZone (radius 100, fade 0.4s -> halfway at 200ms)!
	if built.SoundZones == nil || built.SoundZones.ActiveBus() != "cave" || !near32(built.SoundZones.BusWeight("cave"), 0.5) {
		t.Fatalf("expected cave sound zone halfway active, got active=%q weight=%v",
			built.SoundZones.ActiveBus(), built.SoundZones.BusWeight("cave"))
	}

	// Move listener back inside Far (x = 120 -> distance 30 < 300):
	// looping emitter restarts automatically and pans left (source at 90 is left of listener at 120)!
	listener.Position = math2d.V2(120, 0)
	built.UpdateSounds(listener, 100*time.Millisecond)
	app.Settle()
	if !em.Playing() || em.Culled() || em.Playback() == nil {
		t.Fatalf("expected emitter to restart on re-entry: playing=%v culled=%v", em.Playing(), em.Culled())
	}
	if snap := mixer.DebugSnapshot(); snap.ActiveVoices != 1 {
		t.Fatalf("restarted emitter ActiveVoices = %d, want 1", snap.ActiveVoices)
	}
	if !(em.Playback().Pan() < 0) {
		t.Fatalf("expected source left of listener to pan negative, got %v", em.Playback().Pan())
	}

	// QueueFree + FlushFree stops emitter and leaves zero active voices.
	built.QueueFree("waterfall")
	built.FlushFree()
	app.Settle()
	if snap := mixer.DebugSnapshot(); snap.ActiveVoices != 0 {
		t.Fatalf("after QueueFree ActiveVoices = %d, want 0", snap.ActiveVoices)
	}
}

func TestSoundScene3DEmittersAndZones(t *testing.T) {
	app, mixer, fx := startTestSoundMixer(t)

	raw := `version: 4
layers:
  - name: world
    objects:
      - id: generator
        x: 5
        y: 0
        posZ: 0
        components:
          sound:
            sound: sounds/generator.sound.yaml
            autoplay: true
            loop: true
            near: 2
            far: 20
            farCutoffHz: 500
            doppler: true
      - id: cave
        x: 30
        y: 0
        posZ: 0
        soundZone:
          bus: cave
          fade: 0.4
          reverbSend: 0.7
          size: [10, 10, 10]
`
	doc, err := sceneformat.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	sc3 := scene3d.NewScene()
	nodes, err := sceneformat.BuildNodes3D(doc, sc3.Root())
	if err != nil {
		t.Fatalf("BuildNodes3D: %v", err)
	}
	soundScene, err := sceneformat.BuildSoundEmitters3D(doc, nodes, sceneformat.SoundMap{
		"sounds/generator.sound.yaml": {Effect: fx},
	})
	if err != nil {
		t.Fatalf("BuildSoundEmitters3D: %v", err)
	}
	soundScene.Mixer = mixer
	soundScene.Zones.SetDefaultBus("outdoor")

	// Node attachment holds the *SoundEmitter3D under scene3d.AttachmentSoundEmitter.
	genNode := nodes.Objects["generator"]
	em, ok := scene3d.AttachmentAs[*sceneformat.SoundEmitter3D](genNode, scene3d.AttachmentSoundEmitter)
	if !ok || em == nil {
		t.Fatal("expected *SoundEmitter3D attachment on 3D generator node")
	}

	// Listener at origin facing -Z: generator at (+5, 0, 0) is full right (+1) and inside far (20).
	l := sound.Listener3D{
		Position: sound.V3(0, 0, 0),
		Forward:  sound.V3(0, 0, -1),
		Up:       sound.V3(0, 1, 0),
		Near:     2,
		Far:      20,
	}
	soundScene.Update(l, 16*time.Millisecond)
	app.Settle()
	if !em.Playing() || em.Culled() {
		t.Fatalf("3D generator should be playing: playing=%v culled=%v", em.Playing(), em.Culled())
	}
	ap := app.Sounds[0].Playbacks[0]
	if !near32(ap.Pan, 1) {
		t.Fatalf("3D generator initial pan = %v, want +1", ap.Pan)
	}

	// Move 3D node to (-5, 0, 0): live pan follows to -1!
	genNode.SetPosition(math3d.Vec3{X: -5, Y: 0, Z: 0})
	soundScene.Update(l, 100*time.Millisecond)
	app.Settle()
	if !near32(ap.Pan, -1) {
		t.Fatalf("moved 3D generator pan = %v, want -1", ap.Pan)
	}

	// Move listener into cave at (30, 0, 0): generator is 35 units away (> 20) -> culled with 0 voices,
	// and cave zone fades in halfway over 200ms!
	l.Position = sound.V3(30, 0, 0)
	soundScene.Update(l, 200*time.Millisecond)
	app.Settle()
	if em.Playing() || !em.Culled() || em.Playback() != nil {
		t.Fatalf("3D generator outside far should be culled: playing=%v culled=%v", em.Playing(), em.Culled())
	}
	if snap := mixer.DebugSnapshot(); snap.ActiveVoices != 0 {
		t.Fatalf("culled 3D emitter holds voices: ActiveVoices = %d, want 0", snap.ActiveVoices)
	}
	if soundScene.Zones.ActiveBus() != "cave" || !near32(soundScene.Zones.BusWeight("cave"), 0.5) {
		t.Fatalf("3D cave zone mid-fade unexpected: active=%q weight=%v",
			soundScene.Zones.ActiveBus(), soundScene.Zones.BusWeight("cave"))
	}

	// Listener returns near generator at (0, 0, 0): restarts automatically!
	l.Position = sound.V3(0, 0, 0)
	soundScene.Update(l, 400*time.Millisecond)
	app.Settle()
	if !em.Playing() || em.Culled() {
		t.Fatalf("3D generator should restart on re-entry: playing=%v culled=%v", em.Playing(), em.Culled())
	}
	if soundScene.Zones.ActiveBus() != "outdoor" || !near32(soundScene.Zones.BusWeight("outdoor"), 1) {
		t.Fatalf("3D zone after exit unexpected: active=%q weight=%v",
			soundScene.Zones.ActiveBus(), soundScene.Zones.BusWeight("outdoor"))
	}

	soundScene.StopAll()
	app.Settle()
	if snap := mixer.DebugSnapshot(); snap.ActiveVoices != 0 {
		t.Fatalf("after StopAll ActiveVoices = %d, want 0", snap.ActiveVoices)
	}
}

func TestSoundEmitterConflictVolumeZeroInstantiateAndUpdateListener(t *testing.T) {
	// 1. Parse / Validate rejects an object setting both sound and components.sound.
	conflictYAML := `version: 4
layers:
  - name: world
    objects:
      - id: dup
        sound:
          sound: sounds/a.sound.yaml
        components:
          sound:
            sound: sounds/a.sound.yaml
`
	if _, err := sceneformat.Parse([]byte(conflictYAML)); err == nil || !strings.Contains(err.Error(), "both sound and components.sound") {
		t.Fatalf("expected conflict error on Parse, got %v", err)
	}

	app, mixer, fx := startTestSoundMixer(t)
	resolver := soundAtlasResolver{
		AtlasMap: sceneformat.AtlasMap{},
		SoundMap: sceneformat.SoundMap{
			"sounds/waterfall.sound.yaml": {Effect: fx},
		},
	}

	// 2. Explicit volume: 0 in components.sound stays silent (0 voices); non-looping emitter plays once and does not restart on re-entry;
	// BuiltScene.Update preserves SoundMixer.Listener2D() Near/Far/PanWidth when Camera is present.
	raw := `version: 4
camera:
  x: 0
  y: 0
layers:
  - name: world
    objects:
      - id: muted
        x: 10
        y: 0
        components:
          sound:
            sound: sounds/waterfall.sound.yaml
            autoplay: true
            loop: true
            volume: 0
      - id: oneshot
        x: 50
        y: 0
        components:
          sound:
            sound: sounds/waterfall.sound.yaml
            autoplay: true
            loop: false
            far: 200
`
	doc, err := sceneformat.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := sceneformat.Build(doc, resolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.SoundMixer = mixer
	mixer.SetListener2D(sound.Listener2D{Near: 10, Far: 200, PanWidth: 100})

	// Update uses Camera position while preserving mixer's Near/Far/PanWidth.
	built.Update(16 * time.Millisecond)
	app.Settle()
	if got := mixer.Listener2D(); got.Near != 10 || got.Far != 200 || got.PanWidth != 100 {
		t.Fatalf("BuiltScene.Update clobbered Listener2D settings: %+v", got)
	}
	if built.Objects["muted"].SoundEmitter.Playing() {
		t.Fatal("volume: 0 emitter should remain silent")
	}
	oneshot := built.Objects["oneshot"].SoundEmitter
	if !oneshot.Playing() {
		t.Fatal("oneshot emitter should start playing")
	}
	if ap := app.Sounds[0].Playbacks[0]; !near32(ap.Pan, 0.5) {
		t.Fatalf("oneshot pan with preserved PanWidth=100 = %v, want 0.5", ap.Pan)
	}
	// Cull and re-enter: non-looping emitter must not restart.
	built.Camera.X = 500
	built.Update(16 * time.Millisecond)
	app.Settle()
	if oneshot.Playing() || !oneshot.Culled() {
		t.Fatalf("oneshot should be culled outside far")
	}
	built.Camera.X = 0
	built.Update(16 * time.Millisecond)
	app.Settle()
	if oneshot.Playing() {
		t.Fatal("non-looping emitter restarted after re-entry")
	}

	// 3. Instantiate registers SoundEmitter2D on instantiated prefabs and Free stops it cleanly.
	prefabDoc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: torch
        x: 25
        y: 0
        components:
          sound:
            sound: sounds/waterfall.sound.yaml
            autoplay: true
            loop: true
            far: 200
`))
	if err != nil {
		t.Fatalf("Parse prefab: %v", err)
	}
	inst, err := built.Instantiate(prefabDoc, resolver, sceneformat.InstanceOptions{
		Layer:  "world",
		Prefix: "t1",
	})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	torchBO := built.Objects["t1/torch"]
	if torchBO == nil || torchBO.SoundEmitter == nil {
		t.Fatalf("instantiated object t1/torch missing SoundEmitter: bo=%v", torchBO)
	}
	built.Update(16 * time.Millisecond)
	app.Settle()
	if !torchBO.SoundEmitter.Playing() {
		t.Fatal("instantiated SoundEmitter did not start playing")
	}
	if snap := mixer.DebugSnapshot(); snap.ActiveVoices != 1 {
		t.Fatalf("ActiveVoices after Instantiate = %d, want 1", snap.ActiveVoices)
	}
	built.Free(inst.Root.ID)
	app.Settle()
	if snap := mixer.DebugSnapshot(); snap.ActiveVoices != 0 {
		t.Fatalf("ActiveVoices after Free = %d, want 0", snap.ActiveVoices)
	}
}

type noopScenePCMOutput struct {
	render func([]float32) int
}

func (n *noopScenePCMOutput) Start() error { return nil }
func (n *noopScenePCMOutput) Pause()       {}
func (n *noopScenePCMOutput) Close()       {}

func TestSoundScene3DRealtimeCutoffAndReverbSend(t *testing.T) {
	const sr = 48000
	var mixer *sound.Mixer
	var pcmOut *noopScenePCMOutput

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var err error
		mixer, err = sound.NewRealtimeMixer(cx, "scene3d_rt", sound.SoftwareOutputOptions{
			SampleRate: sr,
			Channels:   2,
			OpenOutput: func(_ *core.Scope, cfg audio.OutputConfig) (sound.PCMOutput, error) {
				pcmOut = &noopScenePCMOutput{render: cfg.Render}
				return pcmOut, nil
			},
		})
		if err != nil {
			t.Errorf("NewRealtimeMixer: %v", err)
		}
		return core.View{}
	}, nsgotest.Environment(core.Environment{Audio: true}))
	_ = app

	// 6 kHz tone for distance low-pass verification, and impulse for cave reverb verification.
	hiSamples := make([]float64, 4096)
	for i := range hiSamples {
		hiSamples[i] = 0.8 * math.Sin(2*math.Pi*6000*float64(i)/sr)
	}
	hiFX := mixer.PCMEffect(sound.PCM{Samples: hiSamples, SampleRate: sr, Channels: 1}, "ambient", 4)

	impSamples := make([]float64, 64*2)
	impSamples[0], impSamples[1] = 1, 1
	impFX := mixer.PCMEffect(sound.PCM{Samples: impSamples, SampleRate: sr, Channels: 2}, "ambient", 4)
	mixer.SetGroupEffects("reverb", sound.Reverb(0.8, 0.3, 1.0))

	raw := `version: 4
layers:
  - name: world
    objects:
      - id: emitter
        x: 0
        y: 0
        posZ: -2
        components:
          sound:
            sound: sounds/hi.sound.yaml
            autoplay: true
            loop: true
            near: 2
            far: 100
            farCutoffHz: 500
      - id: cave
        x: 30
        y: 0
        posZ: 0
        soundZone:
          bus: cave
          fade: 0.1
          reverbSend: 0.85
          size: [10, 10, 10]
`
	doc, err := sceneformat.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	sc3 := scene3d.NewScene()
	nodes, err := sceneformat.BuildNodes3D(doc, sc3.Root())
	if err != nil {
		t.Fatalf("BuildNodes3D: %v", err)
	}
	soundScene, err := sceneformat.BuildSoundEmitters3D(doc, nodes, sceneformat.SoundMap{
		"sounds/hi.sound.yaml": {Effect: hiFX},
	})
	if err != nil {
		t.Fatalf("BuildSoundEmitters3D: %v", err)
	}
	soundScene.Mixer = mixer
	soundScene.Zones.SetDefaultBus("outdoor")

	rms := func(blocks int) float64 {
		buf := make([]float32, 256*2)
		var sum float64
		var count int
		for b := range blocks {
			clear(buf)
			pcmOut.render(buf)
			if b >= blocks/2 {
				for _, s := range buf {
					sum += float64(s) * float64(s)
					count++
				}
			}
		}
		return math.Sqrt(sum / float64(count))
	}

	// 1. Near listener: 6 kHz emitter plays full-bandwidth (cutoff bypassed).
	l := sound.Listener3D{
		Position: sound.V3(0, 0, 0),
		Forward:  sound.V3(0, 0, -1),
		Up:       sound.V3(0, 1, 0),
		Near:     2,
		Far:      100,
	}
	soundScene.Update(l, 16*time.Millisecond)
	em := soundScene.ByID["emitter"]
	if !em.Playing() || em.CutoffHz() != 0 {
		t.Fatalf("near emitter: playing=%v cutoff=%v, want true and 0", em.Playing(), em.CutoffHz())
	}
	nearRMS := rms(8)

	// 2. Move emitter far away (z = -80): SoundEmitter3D.cutoffHz automatically filters live output!
	nodes.Objects["emitter"].SetPosition(math3d.Vec3{X: 0, Y: 0, Z: -80})
	soundScene.Update(l, 16*time.Millisecond)
	if !(em.CutoffHz() > 500 && em.CutoffHz() < 1200) {
		t.Fatalf("far emitter CutoffHz = %v, want in (500, 1200)", em.CutoffHz())
	}
	farRMS := rms(12)
	expectedGainOnly := nearRMS * float64(em.Playback().Gain())
	if !(farRMS < expectedGainOnly*0.25) {
		t.Fatalf("far emitter 6 kHz RMS = %v not filtered below gain-only %v", farRMS, expectedGainOnly)
	}
	soundScene.StopAll()

	// 3. Move listener into cave soundZone: SoundZoneDoc.ReverbSend modulates live playback automatically!
	l.Position = sound.V3(30, 0, 0)
	soundScene.Update(l, 200*time.Millisecond)
	if !near32(mixer.BusSend("ambient", "reverb"), 0.85) {
		t.Fatalf("ambient->reverb send inside cave = %v, want 0.85", mixer.BusSend("ambient", "reverb"))
	}
	// A send that jumps while its bus sounds ramps across one block, so let the stopped emitter's silent block pass before the impulse starts at the full send.
	rms(1)
	if !impFX.Play(audio.Voice{Volume: 1}) {
		t.Fatal("impFX.Play did not start")
	}
	// Render impulse + silent tail blocks -> audible reverb tail!
	rms(2)
	tailRMS := rms(12)
	if !(tailRMS > 1e-3) {
		t.Fatalf("expected audible reverb tail in cave zone via SoundScene3D, got RMS=%v", tailRMS)
	}
}

func TestSceneAcousticsYAMLRoundTripValidationAndRuntime(t *testing.T) {
	reg := sceneformat.SoundComponentRegistry()
	raw := `version: 4
layers:
  - name: world
    objects:
      - id: wall
        x: 0
        y: 0
        posZ: -5
        acousticMaterial:
          preset: concrete
          transmission: 0.08
          absorption: 0.1
          lowPassHz: 500
      - id: roomA
        x: 0
        y: 0
        posZ: 0
        soundZone:
          bus: roomA
          fade: 0.2
          reverbSend: 0.5
          size: [20, 8, 10]
          absorption: 0.15
          earlyReflections: 0.4
      - id: roomB
        x: 0
        y: 0
        posZ: -10
        soundZone:
          bus: roomB
          fade: 0.2
          reverbSend: 0.6
          size: [20, 8, 10]
          absorption: 0.25
          earlyReflections: 0.3
      - id: door
        x: 4
        y: 0
        posZ: -5
        soundPortal:
          zoneA: roomA
          zoneB: roomB
          size: [2, 3]
          openness: 0
      - id: alarm
        x: -4
        y: 0
        posZ: -8
        components:
          sound:
            sound: sounds/alarm.sound.yaml
            autoplay: true
            loop: true
            near: 1
            far: 60
            sourceRadius: 0.3
`
	doc, err := sceneformat.ParseWith([]byte(raw), sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith acoustic scene: %v", err)
	}
	// Deterministic YAML round-trip (preserving explicit openness: 0).
	enc1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	doc2, err := sceneformat.ParseWith(enc1, sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith round-trip: %v", err)
	}
	enc2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if string(enc1) != string(enc2) {
		t.Fatalf("acoustic scene round-trip non-deterministic:\n%s\n---\n%s", enc1, enc2)
	}
	if doc2.Layers[0].Objects[3].SoundPortal == nil || doc2.Layers[0].Objects[3].SoundPortal.EffectiveOpenness() != 0 {
		t.Fatalf("explicit openness: 0 was not preserved: %+v", doc2.Layers[0].Objects[3].SoundPortal)
	}

	// Reject out-of-range acoustic YAML fields.
	badCases := []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name:    "soundZone absorption > 1",
			yaml:    "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: z\n        soundZone:\n          bus: hall\n          absorption: 1.2\n",
			wantErr: "absorption",
		},
		{
			name:    "soundZone earlyReflections < 0",
			yaml:    "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: z\n        soundZone:\n          bus: hall\n          earlyReflections: -0.1\n",
			wantErr: "earlyReflections",
		},
		{
			name:    "soundPortal openness > 1",
			yaml:    "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: p\n        soundPortal:\n          zoneA: a\n          zoneB: b\n          openness: 1.5\n",
			wantErr: "openness",
		},
		{
			name:    "acousticMaterial invalid preset",
			yaml:    "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: w\n        acousticMaterial:\n          preset: unobtanium\n",
			wantErr: "preset",
		},
		{
			name:    "acousticMaterial transmission > 1",
			yaml:    "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: w\n        acousticMaterial:\n          transmission: 2\n",
			wantErr: "transmission",
		},
		{
			name:    "sound sourceRadius negative",
			yaml:    "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: e\n        sound:\n          sound: sounds/a.sound.yaml\n          sourceRadius: -1\n",
			wantErr: "sourceRadius",
		},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := sceneformat.Parse([]byte(tc.yaml)); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Parse err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}

	// End-to-end runtime test: BuildSoundEmitters3D + EnablePhysicsAcoustics + SoundScene3D.Update!
	const sr = 48000
	var mixer *sound.Mixer
	var pcmOut *noopScenePCMOutput
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var err error
		mixer, err = sound.NewRealtimeMixer(cx, "scene3d_acoustics", sound.SoftwareOutputOptions{
			SampleRate: sr,
			Channels:   2,
			OpenOutput: func(_ *core.Scope, cfg audio.OutputConfig) (sound.PCMOutput, error) {
				pcmOut = &noopScenePCMOutput{render: cfg.Render}
				return pcmOut, nil
			},
		})
		if err != nil {
			t.Errorf("NewRealtimeMixer: %v", err)
		}
		return core.View{}
	}, nsgotest.Environment(core.Environment{Audio: true}))

	toneSamples := make([]float64, 4096)
	for i := range toneSamples {
		toneSamples[i] = 0.7 * math.Sin(2*math.Pi*3000*float64(i)/sr)
	}
	alarmFX := mixer.PCMEffect(sound.PCM{Samples: toneSamples, SampleRate: sr, Channels: 1}, "sfx", 4)

	sc3 := scene3d.NewScene()
	nodes, err := sceneformat.BuildNodes3D(doc2, sc3.Root())
	if err != nil {
		t.Fatalf("BuildNodes3D: %v", err)
	}
	soundScene, err := sceneformat.BuildSoundEmitters3D(doc2, nodes, sceneformat.SoundMap{
		"sounds/alarm.sound.yaml": {Effect: alarmFX},
	})
	if err != nil {
		t.Fatalf("BuildSoundEmitters3D: %v", err)
	}
	if len(soundScene.Portals) != 1 || soundScene.PortalsByID["door"] == nil {
		t.Fatalf("expected 1 SoundPortal3D named door, got %+v", soundScene.Portals)
	}
	if _, ok := scene3d.AttachmentAs[*sceneformat.SoundPortal3D](nodes.Objects["door"], scene3d.AttachmentSoundPortal); !ok {
		t.Fatal("missing AttachmentSoundPortal on door node")
	}
	if mat, ok := soundScene.Materials["wall"]; !ok || !near32(mat.Transmission, 0.08) || !near32(mat.LowPassHz, 500) {
		t.Fatalf("unexpected resolved wall acoustic material: %+v (ok=%v)", mat, ok)
	}

	world := physics3d.NewWorld()
	world.AddBody(physics3d.Body{
		Tag:    "wall",
		Pos:    physics3d.Vec3{X: 0, Y: 0, Z: -5},
		Static: true,
		Shape:  physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 10, Y: 4, Z: 0.25}}),
	})
	soundScene.Mixer = mixer
	soundScene.EnablePhysicsAcoustics(world, physics3d.LayerAll, sound.AcousticConfig{
		SmoothTime: -1,
	})

	l := sound.Listener3D{
		Position: sound.V3(0, 0, 0),
		Forward:  sound.V3(0, 0, -1),
		Up:       sound.V3(0, 1, 0),
		Near:     1,
		Far:      60,
	}
	soundScene.Update(l, 16*time.Millisecond)
	em := soundScene.ByID["alarm"]
	if !em.Playing() || em.Playback() == nil {
		t.Fatal("alarm emitter did not start")
	}
	// Door closed -> wall occlusion (~500 Hz cutoff, negative pan toward emitter at x=-4).
	if !(em.CutoffHz() > 400 && em.CutoffHz() < 650) {
		t.Fatalf("closed door alarm CutoffHz = %v, want ~500", em.CutoffHz())
	}
	if !(em.Playback().Pan() < -0.3) {
		t.Fatalf("closed door alarm Pan = %v, want < -0.3", em.Playback().Pan())
	}
	// Room A configured earlyReflections: 0.4 -> shoebox early reflections automatically generated!
	erTaps, erWet := soundScene.Acoustics.EarlyReflectionTaps()
	if len(erTaps) < 4 || !near32(erWet, 0.4) {
		t.Fatalf("expected roomA shoebox early reflections (wet=0.4), got %d taps wet=%v", len(erTaps), erWet)
	}

	// Open doorway portal -> alarm apparent pan shifts right (+X) toward doorway and brightens!
	if !soundScene.SetPortalOpenness("door", 1.0) {
		t.Fatal("SetPortalOpenness failed")
	}
	soundScene.Update(l, 16*time.Millisecond)
	if !(em.Playback().Pan() > 0.3) {
		t.Fatalf("open door alarm Pan = %v, want shifted right > 0.3", em.Playback().Pan())
	}
	if !em.Playback().AcousticState().ViaPortal {
		t.Fatal("expected ViaPortal=true after opening door")
	}
	// Non-finite +Inf / -Inf / NaN openness must clamp to 0 matching AcousticEngine.SetPortalOpenness.
	for _, bad := range []float32{float32(math.Inf(1)), float32(math.Inf(-1)), float32(math.NaN())} {
		if !soundScene.SetPortalOpenness("door", bad) {
			t.Fatalf("SetPortalOpenness(%v) returned false", bad)
		}
		if got := soundScene.PortalsByID["door"].Portal.Openness; got != 0 {
			t.Fatalf("SetPortalOpenness(%v) stored Openness = %v, want 0", bad, got)
		}
	}
	soundScene.StopAll()
}

func TestPrefabInstancingRewritesSoundPortalZones(t *testing.T) {
	scenes := newMemScenes(map[string]string{
		"prefabs/rooms.scene.yaml": `version: 4
layers:
  - name: world
    objects:
      - id: roomA
        soundZone:
          bus: roomA
          size: [10, 4, 10]
      - id: roomB
        soundZone:
          bus: roomB
          size: [10, 4, 10]
      - id: inner_door
        soundPortal:
          zoneA: roomA
          zoneB: roomB
      - id: exit_door
        soundPortal:
          zoneA: roomA
          zoneB: outdoor_zone
`,
	})
	levelRaw := `version: 4
layers:
  - name: world
    objects:
      - id: outdoor_zone
        soundZone:
          bus: outdoor
          size: [50, 10, 50]
      - id: wing1
        scene: prefabs/rooms.scene.yaml
`
	doc, err := sceneformat.Parse([]byte(levelRaw))
	if err != nil {
		t.Fatalf("Parse level: %v", err)
	}
	resolved, err := sceneformat.Resolve(doc, scenes)
	if err != nil {
		t.Fatalf("Resolve level: %v", err)
	}
	portals := sceneformat.ExtractSoundPortals3D(resolved)
	if len(portals) != 2 {
		t.Fatalf("expected 2 portals, got %+v", portals)
	}
	byID := map[string]sound.AcousticPortal{}
	for _, p := range portals {
		byID[p.ID] = p
	}
	inner, ok := byID["wing1/inner_door"]
	if !ok || inner.ZoneA != "wing1/roomA" || inner.ZoneB != "wing1/roomB" {
		t.Fatalf("inner_door portal zones not prefixed: %+v (ok=%v)", inner, ok)
	}
	exit, ok := byID["wing1/exit_door"]
	if !ok || exit.ZoneA != "wing1/roomA" || exit.ZoneB != "outdoor_zone" {
		t.Fatalf("exit_door portal zones unexpected (want wing1/roomA -> outdoor_zone): %+v (ok=%v)", exit, ok)
	}
}

func TestSoundEmitter2DConesRolloffFactorAndPanningStrength(t *testing.T) {
	app, mixer, fx := startTestSoundMixer(t)

	// Emitter 1 uses resource.Sound.Spatial.Cone (rotates with ObjectDoc.Rotation);
	// Emitter 2 uses SoundEmitterDoc overrides (cone, rolloff, rolloffFactor, panWidth, panningStrength: 0).
	raw := `version: 4
layers:
  - name: world
    objects:
      - id: speaker_res
        x: 0
        y: 0
        rotation: 0
        components:
          sound:
            sound: sounds/speaker.sound.yaml
            autoplay: true
            loop: true
            near: 10
            far: 200
      - id: speaker_doc
        x: 50
        y: 0
        sound:
          sound: sounds/plain.sound.yaml
          autoplay: true
          loop: true
          near: 10
          far: 110
          rolloff: inverse
          rolloffFactor: 3
          panWidth: 100
          panningStrength: 0
          cone:
            inner: 1.0471976
            outer: 2.0943951
            outerGain: 0.25
`
	reg := sceneformat.SoundComponentRegistry()
	doc, err := sceneformat.ParseWith([]byte(raw), sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	// Deterministic YAML round-trip preserving explicit panningStrength: 0 and cone.
	enc1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	doc2, err := sceneformat.ParseWith(enc1, sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith round-trip: %v", err)
	}
	enc2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if string(enc1) != string(enc2) {
		t.Fatalf("round-trip non-deterministic:\n%s\n---\n%s", enc1, enc2)
	}
	if doc2.Layers[0].Objects[1].Sound.PanningStrength == nil || *doc2.Layers[0].Objects[1].Sound.PanningStrength != 0 {
		t.Fatalf("explicit panningStrength: 0 lost in round-trip: %+v", doc2.Layers[0].Objects[1].Sound)
	}

	resCone := &resource.Sound{
		Header:   resource.Header{Type: resource.KindSound, Version: 1},
		Bus:      "ambient",
		Variants: []resource.SoundVariant{{Source: "sounds/waterfall.wav"}},
		Spatial: &resource.SoundSpatial{
			Near: 10,
			Far:  200,
			Cone: &resource.SoundCone{
				Inner:     float32(math.Pi / 3),
				Outer:     float32(2 * math.Pi / 3),
				OuterGain: 0.2,
			},
		},
	}
	resolver := soundAtlasResolver{
		AtlasMap: sceneformat.AtlasMap{},
		SoundMap: sceneformat.SoundMap{
			"sounds/speaker.sound.yaml": {Effect: fx, Resource: resCone},
			"sounds/plain.sound.yaml":   {Effect: fx},
		},
	}
	built, err := sceneformat.Build(doc2, resolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.SoundMixer = mixer

	// Listener at (+40, 0): directly in front of speaker_res (rotation 0 => +X forward),
	// and directly behind speaker_doc (at x=50 facing +X, listener at x=40 is -X behind it).
	listener := sound.Listener2D{Position: math2d.V2(40, 0), Near: 10, Far: 200, PanWidth: 100}
	built.UpdateSounds(listener, 16*time.Millisecond)
	app.Settle()

	emRes := built.Objects["speaker_res"].SoundEmitter
	emDoc := built.Objects["speaker_doc"].SoundEmitter
	if !emRes.Playing() || !emDoc.Playing() {
		t.Fatalf("emitters not playing: res=%v doc=%v", emRes.Playing(), emDoc.Playing())
	}
	frontGain := emRes.Playback().Gain()
	// Rotate speaker_res 180 degrees (pi radians): now facing -X (away from listener at +40, 0) -> OuterGain = 0.2x.
	built.Objects["speaker_res"].Doc.Rotation = float32(math.Pi)
	built.Objects["speaker_res"].Sync()
	built.UpdateSounds(listener, 16*time.Millisecond)
	app.Settle()
	backGain := emRes.Playback().Gain()
	if !near32(backGain, frontGain*0.2) {
		t.Fatalf("rotated 2D resource cone gain = %v, want %v (0.2x of front gain %v)", backGain, frontGain*0.2, frontGain)
	}

	// speaker_doc has panningStrength: 0 (centered even though 10 units right of listener) and cone outerGain 0.25.
	if emDoc.Playback().Pan() != 0 {
		t.Fatalf("speaker_doc explicit panningStrength: 0 pan = %v, want 0", emDoc.Playback().Pan())
	}
	if !near32(emDoc.Playback().Gain(), 0.25) {
		t.Fatalf("speaker_doc behind cone at distance 10 (within Near=10) gain = %v, want 0.25", emDoc.Playback().Gain())
	}
	// Move listener to (80, 0) (distance 30 in front of speaker_doc): verifies RolloffInverse with RolloffFactor=3.
	listener.Position = math2d.V2(80, 0)
	built.UpdateSounds(listener, 16*time.Millisecond)
	app.Settle()
	wantSteep := (sound.Listener2D{Near: 10, Far: 110, Rolloff: sound.RolloffInverse, RolloffFactor: 3}).Gain(math2d.V2(30, 0))
	if !near32(emDoc.Playback().Gain(), wantSteep) {
		t.Fatalf("speaker_doc RolloffFactor=3 gain = %v, want %v", emDoc.Playback().Gain(), wantSteep)
	}

	// Validation rejects invalid SoundEmitterDoc fields.
	for _, tc := range []struct {
		name string
		yaml string
		want string
	}{
		{"invalid rolloff", "version: 4\nlayers:\n  - name: w\n    objects:\n      - id: a\n        sound: {sound: sfx/a.wav, rolloff: cubic}\n", "rolloff"},
		{"negative rolloffFactor", "version: 4\nlayers:\n  - name: w\n    objects:\n      - id: a\n        sound: {sound: sfx/a.wav, rolloffFactor: -1}\n", "rolloffFactor"},
		{"panningStrength > 1", "version: 4\nlayers:\n  - name: w\n    objects:\n      - id: a\n        sound: {sound: sfx/a.wav, panningStrength: 1.5}\n", "panningStrength"},
		{"cone inner > outer", "version: 4\nlayers:\n  - name: w\n    objects:\n      - id: a\n        sound: {sound: sfx/a.wav, cone: {inner: 2.0, outer: 1.0}}\n", "inner"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := sceneformat.Parse([]byte(tc.yaml)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse err = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestBuiltSceneSoundOcclusion2DPhysicsAndLights2D(t *testing.T) {
	app, mixer, fx := startTestSoundMixer(t)

	raw := `version: 4
layers:
  - name: world
    objects:
      - id: wall_occ
        x: 50
        y: 0
        components:
          occluder2d:
            shape: rect
            width: 10
            height: 80
      - id: beacon
        x: 100
        y: 0
        components:
          sound:
            sound: sounds/beacon.sound.yaml
            autoplay: true
            loop: true
            near: 10
            far: 400
            farCutoffHz: 4000
      - id: ui_chime
        x: 100
        y: 0
        components:
          sound:
            sound: sounds/beacon.sound.yaml
            autoplay: true
            loop: true
            near: 10
            far: 400
            disableOcclusion: true
`
	doc, err := sceneformat.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	resolver := soundAtlasResolver{
		AtlasMap: sceneformat.AtlasMap{},
		SoundMap: sceneformat.SoundMap{
			"sounds/beacon.sound.yaml": {Effect: fx},
		},
	}
	built, err := sceneformat.Build(doc, resolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.SoundMixer = mixer

	// 1. PhysicsSoundOcclusion2D over physics.World with a wall box at x=[45, 55], y=[-40, 40].
	world := &physics.World{}
	wallBody := &physics.Body{
		Tag:   "wall",
		Shape: physics.BoxShape(physics.Box{X: 45, Y: -40, W: 10, H: 80}),
	}
	playerBody := &physics.Body{
		Tag:   "player",
		Shape: physics.BoxShape(physics.Box{X: -5, Y: -5, W: 10, H: 10}),
	}
	world.Add(wallBody, playerBody)

	built.SoundOcclusion2D = sceneformat.PhysicsSoundOcclusion2D(world, sceneformat.SoundOcclusion2DConfig{
		FactorPerWall: 0.6,
		CutoffHz:      700,
		IgnoreBody:    func(b *physics.Body) bool { return b == playerBody },
	})

	listener := sound.Listener2D{Position: math2d.V2(0, 0), Near: 10, Far: 400}
	built.UpdateSounds(listener, 16*time.Millisecond)
	app.Settle()

	em := built.Objects["beacon"].SoundEmitter
	emNoOcc := built.Objects["ui_chime"].SoundEmitter
	if !em.Playing() || !emNoOcc.Playing() {
		t.Fatalf("emitters should be playing: beacon=%v ui_chime=%v", em.Playing(), emNoOcc.Playing())
	}
	// beacon is blocked by 1 wall -> occlusion 0.6 (0.4x gain of unobstructed ui_chime), cutoff 700 Hz.
	if !near32(em.Occlusion(), 0.6) || !near32(em.CutoffHz(), 700) {
		t.Fatalf("physics occluded beacon: occ=%v cutoff=%v, want 0.6 and 700", em.Occlusion(), em.CutoffHz())
	}
	if !near32(em.Playback().Gain(), emNoOcc.Playback().Gain()*0.4) {
		t.Fatalf("occluded gain = %v, want 0.4x unobstructed %v", em.Playback().Gain(), emNoOcc.Playback().Gain())
	}
	if emNoOcc.Occlusion() != 0 {
		t.Fatalf("disableOcclusion emitter was occluded: occ=%v", emNoOcc.Occlusion())
	}

	// Walk listener around wall to (50, 100): clear line of sight to (100, 0) -> occlusion clears to 0.
	listener.Position = math2d.V2(50, 100)
	built.UpdateSounds(listener, 16*time.Millisecond)
	app.Settle()
	if em.Occlusion() != 0 {
		t.Fatalf("clear path occlusion = %v, want 0", em.Occlusion())
	}
	if !(em.CutoffHz() > 4000) {
		t.Fatalf("clear path cutoff = %v, want distance cutoff > 4000", em.CutoffHz())
	}

	// 2. Lights2DSoundOcclusion2D over built.Lights2D (populated from wall_occ occluder2d component).
	if built.Lights2D == nil || len(built.Lights2D.Occluders) == 0 {
		t.Fatal("expected built.Lights2D to contain wall_occ occluder2d")
	}
	built.SoundOcclusion2D = sceneformat.Lights2DSoundOcclusion2D(built.Lights2D, sceneformat.SoundOcclusion2DConfig{
		FactorPerWall: 0.5,
		CutoffHz:      600,
	})
	listener.Position = math2d.V2(0, 0)
	built.UpdateSounds(listener, 16*time.Millisecond)
	app.Settle()
	if !near32(em.Occlusion(), 0.5) || !near32(em.CutoffHz(), 600) {
		t.Fatalf("occluder2d blocked beacon: occ=%v cutoff=%v, want 0.5 and 600", em.Occlusion(), em.CutoffHz())
	}

	// Clearing SoundOcclusion2D restores unobstructed gain and cutoff cleanly.
	built.SoundOcclusion2D = nil
	built.UpdateSounds(listener, 16*time.Millisecond)
	app.Settle()
	if em.Occlusion() != 0 || !near32(em.Playback().Gain(), emNoOcc.Playback().Gain()) {
		t.Fatalf("cleared SoundOcclusion2D: occ=%v gain=%v want 0 and %v", em.Occlusion(), em.Playback().Gain(), emNoOcc.Playback().Gain())
	}
}

func TestAudioListener2DComponentValidationRoundTripSelectionAndVelocityDoppler(t *testing.T) {
	reg := sceneformat.AudioListener2DComponentRegistry()
	if err := sceneformat.RegisterSoundComponent(reg); err != nil {
		t.Fatalf("RegisterSoundComponent: %v", err)
	}
	if !sceneformat.IsAudioListener2DComponent(sceneformat.AudioListener2DComponentName) || sceneformat.IsAudioListener2DComponent("other") {
		t.Fatal("IsAudioListener2DComponent unexpected result")
	}

	raw := `version: 4
camera:
  x: 0
  y: 0
parameters:
  - name: listener_far
    type: float
    default: 400
    bind:
      - object: player
        component: audio_listener2d
        field: far
layers:
  - name: world
    objects:
      - id: player
        x: 500
        y: 0
        components:
          audio_listener2d:
            current: true
            near: 20
            far: 400
            rolloff: inverse
            rolloffFactor: 2
            panWidth: 200
            panningStrength: 0.5
            dopplerScale: 1.5
            speedOfSound: 343
      - id: cutscene_ear
        x: 1000
        y: 0
        components:
          audio_listener2d:
            current: false
            near: 10
            far: 500
            panningStrength: 0
      - id: siren
        x: 600
        y: 0
        components:
          sound:
            sound: sounds/siren.sound.yaml
            autoplay: true
            loop: true
            doppler: true
            far: 1000
`
	// Parse with and without ComponentRegistry, plus lossless deterministic YAML round-trip.
	doc, err := sceneformat.ParseWith([]byte(raw), sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith valid audio_listener2d: %v", err)
	}
	enc1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	doc2, err := sceneformat.Parse(enc1)
	if err != nil {
		t.Fatalf("Parse round-trip: %v", err)
	}
	enc2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if string(enc1) != string(enc2) {
		t.Fatalf("audio_listener2d round-trip non-deterministic:\n%s\n---\n%s", enc1, enc2)
	}

	spec, ok, err := sceneformat.ExtractAudioListener2D(&doc2.Layers[0].Objects[0])
	if err != nil || !ok {
		t.Fatalf("ExtractAudioListener2D = %+v, %v, %v", spec, ok, err)
	}
	if !spec.Current || spec.Near != 20 || spec.Far != 400 || spec.Rolloff != sound.RolloffInverse ||
		spec.RolloffFactor != 2 || spec.PanWidth != 200 || !near32(spec.PanningStrength, 0.5) ||
		!near32(spec.DopplerScale, 1.5) || !near32(spec.SpeedOfSound, 343) {
		t.Fatalf("unexpected AudioListener2DSpec: %+v", spec)
	}
	specZero, ok, err := sceneformat.ExtractAudioListener2D(&doc2.Layers[0].Objects[1])
	if err != nil || !ok || specZero.Current || !specZero.HasPanningStrength || specZero.PanningStrength != 0 {
		t.Fatalf("expected explicit panningStrength: 0 on cutscene_ear, got %+v, %v, %v", specZero, ok, err)
	}

	// Strict YAML validation with exact line/column errors for both Parse and ParseWith.
	badCases := []struct {
		name     string
		yaml     string
		wantSub  string
		wantLine int
	}{
		{
			name:     "unknown field",
			yaml:     "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: p\n        components:\n          audio_listener2d:\n            current: true\n            bogus: 1\n",
			wantSub:  "bogus",
			wantLine: 9,
		},
		{
			name:     "invalid rolloff enum",
			yaml:     "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: p\n        components:\n          audio_listener2d:\n            rolloff: cubic\n",
			wantSub:  "rolloff",
			wantLine: 8,
		},
		{
			name:     "near exceeds far",
			yaml:     "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: p\n        components:\n          audio_listener2d:\n            near: 200\n            far: 100\n",
			wantSub:  "near",
			wantLine: 8,
		},
		{
			name:     "panningStrength out of range",
			yaml:     "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: p\n        components:\n          audio_listener2d:\n            panningStrength: 1.5\n",
			wantSub:  "panningStrength",
			wantLine: 8,
		},
		{
			name:     "negative speedOfSound",
			yaml:     "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: p\n        components:\n          audio_listener2d:\n            speedOfSound: -10\n",
			wantSub:  "speedOfSound",
			wantLine: 8,
		},
	}
	for _, tc := range badCases {
		t.Run("Parse/"+tc.name, func(t *testing.T) {
			_, err := sceneformat.Parse([]byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("Parse err = %v, want substring %q", err, tc.wantSub)
			}
			var le *loaderr.Error
			if !errors.As(err, &le) || le.Line != tc.wantLine {
				t.Fatalf("Parse error line = %v (err=%v), want line %d", le, err, tc.wantLine)
			}
		})
		t.Run("ParseWith/"+tc.name, func(t *testing.T) {
			_, err := sceneformat.ParseWith([]byte(tc.yaml), sceneformat.ParseOptions{Components: reg})
			if err == nil || !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("ParseWith err = %v, want substring %q", err, tc.wantSub)
			}
			var ce *sceneformat.ComponentError
			if !errors.As(err, &ce) || ce.Line != tc.wantLine {
				t.Fatalf("ParseWith ComponentError line = %v (err=%v), want line %d", ce, err, tc.wantLine)
			}
		})
	}

	// Runtime test: current: true selection, first-frame zero velocity (no teleport spike at x=500),
	// moving audio_listener2d Doppler pitch shift, listener switch with zero spike, and camera fallback velocity Doppler.
	app, mixer, fx := startTestSoundMixer(t)
	resolver := soundAtlasResolver{
		AtlasMap: sceneformat.AtlasMap{},
		SoundMap: sceneformat.SoundMap{
			"sounds/siren.sound.yaml": {Effect: fx},
		},
	}
	built, err := sceneformat.Build(doc2, resolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.SoundMixer = mixer

	if active := built.ActiveAudioListener2D(); active == nil || active.ID != "player" {
		t.Fatalf("ActiveAudioListener2D = %v, want player", active)
	}

	// Frame 1 at initial position x=500 (distance 100 to siren at x=600):
	// Velocity MUST be (0, 0) on first frame (no teleport spike from origin!) and Rate MUST be 1.0.
	// Pan = (100/200) * 0.5 = +0.25.
	built.Update(100 * time.Millisecond)
	app.Settle()
	siren := built.Objects["siren"].SoundEmitter
	if !siren.Playing() {
		t.Fatal("siren should be playing")
	}
	if gotL := mixer.Listener2D(); gotL.Velocity != (math2d.Vec2{}) {
		t.Fatalf("first-frame listener velocity = %+v, want zero (no teleport spike)", gotL.Velocity)
	}
	if !near32(siren.Playback().Rate(), 1.0) {
		t.Fatalf("first-frame Doppler rate = %v, want 1.0", siren.Playback().Rate())
	}
	if !near32(siren.Playback().Pan(), 0.25) {
		t.Fatalf("player audio_listener2d pan = %v, want 0.25", siren.Playback().Pan())
	}

	// Frame 2: move player toward siren from x=500 to x=510 over 100ms -> velocity (+100, 0).
	// Doppler rate with dopplerScale=1.5, speedOfSound=343: (343 + 1.5*100) / 343 ≈ 1.437!
	built.Objects["player"].Doc.X = 510
	built.Objects["player"].Sync()
	built.Update(100 * time.Millisecond)
	app.Settle()
	if gotL := mixer.Listener2D(); !near32(gotL.Velocity.X, 100) || gotL.Velocity.Y != 0 {
		t.Fatalf("moving audio_listener2d velocity = %+v, want (100, 0)", gotL.Velocity)
	}
	if !(siren.Playback().Rate() > 1.4 && siren.Playback().Rate() < 1.5) {
		t.Fatalf("approaching audio_listener2d Doppler rate = %v, want ~1.437", siren.Playback().Rate())
	}

	// Guard dt <= 0: produces zero velocity, never NaN/Inf.
	built.Objects["player"].Doc.X = 520
	built.Objects["player"].Sync()
	built.Update(0)
	app.Settle()
	if gotL := mixer.Listener2D(); gotL.Velocity != (math2d.Vec2{}) {
		t.Fatalf("dt=0 listener velocity = %+v, want zero", gotL.Velocity)
	}

	// Switch to cutscene_ear at x=1000: velocity MUST be (0, 0) on switch frame (no teleport spike!),
	// and explicit panningStrength: 0 centers siren even though it's 400 units left.
	if !built.SetCurrentAudioListener2D("cutscene_ear") {
		t.Fatal("SetCurrentAudioListener2D(cutscene_ear) returned false")
	}
	built.Update(100 * time.Millisecond)
	app.Settle()
	if gotL := mixer.Listener2D(); gotL.Velocity != (math2d.Vec2{}) {
		t.Fatalf("listener-switch velocity = %+v, want zero (no teleport spike)", gotL.Velocity)
	}
	if !near32(siren.Playback().Rate(), 1.0) {
		t.Fatalf("listener-switch Doppler rate = %v, want 1.0", siren.Playback().Rate())
	}
	if siren.Playback().Pan() != 0 {
		t.Fatalf("cutscene_ear panningStrength: 0 pan = %v, want 0", siren.Playback().Pan())
	}

	// Clear current listener -> falls back to Camera!
	// First frame on camera at (500, 0) has zero velocity; second frame moving camera away to (490, 0) over 100ms
	// computes camera velocity (-100, 0) and shifts Doppler rate below 1.0!
	built.Camera.X = 500
	built.SetCurrentAudioListener2D("")
	if built.ActiveAudioListener2D() != nil {
		t.Fatal("expected nil ActiveAudioListener2D after clearing")
	}
	built.Update(100 * time.Millisecond)
	app.Settle()
	if gotL := mixer.Listener2D(); gotL.Velocity != (math2d.Vec2{}) {
		t.Fatalf("camera fallback first-frame velocity = %+v, want zero", gotL.Velocity)
	}
	built.Camera.X = 490
	built.Update(100 * time.Millisecond)
	app.Settle()
	if gotL := mixer.Listener2D(); !near32(gotL.Velocity.X, -100) {
		t.Fatalf("moving camera velocity = %+v, want (-100, 0)", gotL.Velocity)
	}
	if !(siren.Playback().Rate() < 0.8 && siren.Playback().Rate() > 0.6) {
		t.Fatalf("receding camera Doppler rate = %v, want ~0.708", siren.Playback().Rate())
	}
}

func TestAudioListener2DReviewRegressions(t *testing.T) {
	// 1. SetCurrentAudioListener2D with unknown or dead objectID must preserve the active listener and velocity state.
	// 2. Camera fallback restores pre-component stereo panning after clearing a mono audio_listener2d,
	//    while still honoring external mixer.SetListener2D updates when already on camera fallback.
	// 3. Inactive audio_listener2d (via data layer) and multiple current: true tie-breaking (first active wins).
	// 4. Parent-child rotated hierarchy for both AudioListener2D and SoundEmitter2D cones.
	// 5. SoundEmitter2D stops while inactive and resumes cleanly on re-activation without velocity spike.
	raw := `version: 4
camera:
  x: 0
  y: 0
dataLayers:
  - name: ear_a_layer
    state: active
  - name: emitter_layer
    state: active
layers:
  - name: world
    objects:
      - id: ear_a
        x: 100
        y: 0
        dataLayers: [ear_a_layer]
        components:
          audio_listener2d:
            current: true
            near: 10
            far: 400
            panWidth: 100
            panningStrength: 0
      - id: ear_b_parent
        x: 200
        y: 0
        rotation: 1.5707963
        children:
          - id: ear_b
            x: 0
            y: 0
            components:
              audio_listener2d:
                current: true
                near: 10
                far: 400
                panWidth: 100
                panningStrength: 1
      - id: cone_parent
        x: 200
        y: 50
        rotation: 1.5707963
        children:
          - id: cone_child
            x: 0
            y: 0
            dataLayers: [emitter_layer]
            components:
              sound:
                sound: sounds/cone.sound.yaml
                autoplay: true
                loop: true
                near: 10
                far: 400
                outerGain: 0.3
`
	reg := sceneformat.AudioListener2DComponentRegistry()
	if err := sceneformat.RegisterSoundComponent(reg); err != nil {
		t.Fatalf("RegisterSoundComponent: %v", err)
	}
	doc, err := sceneformat.ParseWith([]byte(raw), sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}

	app, mixer, fx := startTestSoundMixer(t)
	// Configure baseline camera stereo listener on mixer BEFORE any audio_listener2d takes over.
	mixer.SetListener2D(sound.Listener2D{Near: 10, Far: 500, PanWidth: 100})

	// Resource cone with inner/outer angles; cone_child only overrides outerGain: 0.3 (must NOT zero out angles!).
	resCone := &resource.Sound{
		Header:   resource.Header{Type: resource.KindSound, Version: 1},
		Bus:      "ambient",
		Variants: []resource.SoundVariant{{Source: "sounds/waterfall.wav"}},
		Spatial: &resource.SoundSpatial{
			Near: 10,
			Far:  400,
			Cone: &resource.SoundCone{
				Inner:     float32(math.Pi / 3),
				Outer:     float32(2 * math.Pi / 3),
				OuterGain: 0.1,
			},
		},
	}
	resolver := soundAtlasResolver{
		AtlasMap: sceneformat.AtlasMap{},
		SoundMap: sceneformat.SoundMap{
			"sounds/cone.sound.yaml": {Effect: fx, Resource: resCone},
		},
	}
	built, err := sceneformat.Build(doc, resolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.SoundMixer = mixer

	// Tie-breaking: both ear_a and ear_b are current: true, first active (ear_a) wins.
	if active := built.ActiveAudioListener2D(); active == nil || active.ID != "ear_a" {
		t.Fatalf("tie-break ActiveAudioListener2D = %v, want ear_a", active)
	}
	built.Update(16 * time.Millisecond)
	app.Settle()

	// ear_a has panningStrength: 0 -> cone_child plays centered.
	coneEm := built.Objects["cone_child"].SoundEmitter
	if !coneEm.Playing() || coneEm.Playback().Pan() != 0 {
		t.Fatalf("under mono ear_a: playing=%v pan=%v, want true / 0", coneEm.Playing(), coneEm.Playback().Pan())
	}

	// SetCurrentAudioListener2D with unknown ID returns false and MUST NOT clobber ear_a!
	if built.SetCurrentAudioListener2D("does_not_exist") {
		t.Fatal("SetCurrentAudioListener2D(does_not_exist) = true, want false")
	}
	if active := built.ActiveAudioListener2D(); active == nil || active.ID != "ear_a" {
		t.Fatalf("after unknown SetCurrentAudioListener2D: active = %v, want ear_a preserved", active)
	}

	// Deactivate ear_a via data layer -> inactive ear_a is skipped, ear_b (child of rotated ear_b_parent) becomes active!
	// ear_b_parent is at (200, 0) rotated +90 deg (+pi/2); cone_child is at (200, 50) (offset (0, +50)).
	// With camera rotation +pi/2, toView(0, +50) -> x = 0*0 + 50*1 = +50 -> pan = +0.5!
	// cone_parent is rotated +pi/2 so cone_child emits toward (0, +1) (+Y), pointing AWAY from ear_b at (200, 0) (which is at -Y)!
	// Because partial outerGain: 0.3 preserved the resource cone angles, cone_child plays at 0.3x distance gain!
	if err := built.SetDataLayer("ear_a_layer", sceneformat.DataLayerLoaded); err != nil {
		t.Fatalf("SetDataLayer ear_a_layer loaded: %v", err)
	}
	if active := built.ActiveAudioListener2D(); active == nil || active.ID != "ear_b" {
		t.Fatalf("after deactivating ear_a: ActiveAudioListener2D = %v, want ear_b", active)
	}
	built.Update(16 * time.Millisecond)
	app.Settle()
	if !near32(coneEm.Playback().Pan(), 0.5) {
		t.Fatalf("rotated parent-child ear_b pan = %v, want 0.5", coneEm.Playback().Pan())
	}
	wantDistGain := (sound.Listener2D{Near: 10, Far: 400}).Gain(math2d.V2(50, 0))
	if !near32(coneEm.Playback().Gain(), wantDistGain*0.3) {
		t.Fatalf("rotated parent-child cone_child (partial outerGain=0.3 over resource cone) gain = %v, want %v", coneEm.Playback().Gain(), wantDistGain*0.3)
	}

	// Free ear_a and verify SetCurrentAudioListener2D on dead ID returns false without clearing ear_b.
	built.QueueFree("ear_a")
	built.FlushFree()
	if built.SetCurrentAudioListener2D("ear_a") {
		t.Fatal("SetCurrentAudioListener2D(dead ear_a) = true, want false")
	}
	if active := built.ActiveAudioListener2D(); active == nil || active.ID != "ear_b" {
		t.Fatalf("after dead SetCurrentAudioListener2D: active = %v, want ear_b preserved", active)
	}

	// Clear all listeners -> fall back to Camera at (150, 50) (cone_child is +50 right -> baseline PanWidth=100, PanningStrength=1 -> Pan=+0.5!).
	// Verifies former mono ear_a / ear_b settings did NOT leak permanently into camera fallback!
	built.Camera.X = 150
	built.Camera.Y = 50
	built.SetCurrentAudioListener2D("")
	built.Update(16 * time.Millisecond)
	app.Settle()
	if !near32(coneEm.Playback().Pan(), 0.5) {
		t.Fatalf("camera fallback pan = %v, want restored baseline 0.5 (not leaked mono/component settings)", coneEm.Playback().Pan())
	}
	// While already on camera fallback, external mixer.SetListener2D updates take effect.
	mixer.SetListener2D(sound.Listener2D{Near: 10, Far: 500, PanWidth: 200})
	built.Update(16 * time.Millisecond)
	app.Settle()
	if !near32(coneEm.Playback().Pan(), 0.25) {
		t.Fatalf("camera fallback after external mixer.SetListener2D(PanWidth=200) pan = %v, want 0.25", coneEm.Playback().Pan())
	}

	// Deactivating SoundEmitter2D's object stops playback; re-activating resumes cleanly with zero velocity spike.
	if err := built.SetDataLayer("emitter_layer", sceneformat.DataLayerLoaded); err != nil {
		t.Fatalf("SetDataLayer emitter_layer loaded: %v", err)
	}
	built.Update(16 * time.Millisecond)
	app.Settle()
	if coneEm.Playing() {
		t.Fatal("SoundEmitter2D on inactive object should stop playing")
	}
	built.Objects["cone_parent"].Doc.X = 250
	built.Objects["cone_parent"].Sync()
	if err := built.SetDataLayer("emitter_layer", sceneformat.DataLayerActive); err != nil {
		t.Fatalf("SetDataLayer emitter_layer active: %v", err)
	}
	built.Update(16 * time.Millisecond)
	app.Settle()
	if !coneEm.Playing() || coneEm.Velocity() != (math2d.Vec2{}) {
		t.Fatalf("reactivated SoundEmitter2D: playing=%v vel=%+v, want true and zero velocity", coneEm.Playing(), coneEm.Velocity())
	}
}

func TestSoundEmitterDocCloneResolveMergeAndOverridesValidation(t *testing.T) {
	// 1. Deep-copy Clone(), Resolve prefab override, and 3-way Merge with PanningStrength=0 and Cone.
	zero := float32(0)
	orig := &sceneformat.SoundEmitterDoc{
		Sound:           "sfx/horn.wav",
		Autoplay:        true,
		Rolloff:         "inverse",
		RolloffFactor:   2.5,
		PanWidth:        150,
		PanningStrength: &zero,
		Cone: &sceneformat.SoundConeDoc{
			Inner:     float32(math.Pi / 2),
			Outer:     float32(2 * math.Pi),
			OuterGain: 0.2,
		},
	}
	cp := orig.Clone()
	if cp == orig || cp.PanningStrength == orig.PanningStrength || cp.Cone == orig.Cone {
		t.Fatal("SoundEmitterDoc.Clone must deep-copy PanningStrength and Cone pointers")
	}
	*cp.PanningStrength = 0.75
	cp.Cone.OuterGain = 0.9
	if *orig.PanningStrength != 0 || orig.Cone.OuterGain != 0.2 {
		t.Fatalf("mutating Clone mutated original: orig=%+v", orig)
	}

	// SoundConeDoc float32(2*math.Pi) (6.2831855) lossless round-trip in both SoundEmitterDoc and components.sound.
	fullCircleDoc := &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "doc_cone", Sound: orig.Clone()},
				{
					ID: "comp_cone",
					Components: map[string]any{
						"sound": map[string]any{
							"sound":          "sfx/horn.wav",
							"innerConeAngle": float64(float32(2 * math.Pi)),
							"outerConeAngle": float64(float32(2 * math.Pi)),
						},
					},
				},
			},
		}},
	}
	enc, err := sceneformat.Encode(fullCircleDoc)
	if err != nil {
		t.Fatalf("Encode float32(2*Pi) cone: %v", err)
	}
	reg := sceneformat.SoundComponentRegistry()
	if _, err := sceneformat.ParseWith(enc, sceneformat.ParseOptions{Components: reg}); err != nil {
		t.Fatalf("ParseWith round-trip float32(2*Pi) cone failed: %v\nYAML:\n%s", err, enc)
	}

	// Resolve prefab with SoundEmitterDoc override containing PanningStrength=0 and Cone (no aliasing).
	prefabRaw := `version: 4
layers:
  - name: world
    objects:
      - id: emitter
        sound:
          sound: sfx/base.wav
          near: 10
          far: 100
`
	levelRaw := `version: 4
layers:
  - name: world
    objects:
      - id: inst
        scene: scenes/prefab.scene.yaml
        overrides:
          emitter:
            sound:
              sound: sfx/override.wav
              panningStrength: 0
              cone:
                inner: 0.5
                outer: 1.5
                outerGain: 0.25
`
	levelDoc, err := sceneformat.Parse([]byte(levelRaw))
	if err != nil {
		t.Fatalf("Parse level: %v", err)
	}
	resolved, err := sceneformat.Resolve(levelDoc, newMemScenes(map[string]string{"scenes/prefab.scene.yaml": prefabRaw}))
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	resolvedEm := resolved.Layers[0].Objects[0].Children[0].Sound
	if resolvedEm == nil || resolvedEm.PanningStrength == nil || *resolvedEm.PanningStrength != 0 || resolvedEm.Cone == nil || !near32(resolvedEm.Cone.OuterGain, 0.25) {
		t.Fatalf("resolved SoundEmitterDoc unexpected: %+v", resolvedEm)
	}
	*resolvedEm.PanningStrength = 0.8
	if *levelDoc.Layers[0].Objects[0].Overrides["emitter"].Sound.PanningStrength != 0 {
		t.Fatal("mutating resolved SoundEmitterDoc aliased source level override")
	}

	// 3-way Merge: theirs updates PanningStrength to 0 and adds Cone while ours leaves Sound untouched.
	baseDoc, err := sceneformat.Parse([]byte(prefabRaw))
	if err != nil {
		t.Fatalf("Parse base: %v", err)
	}
	oursDoc, _ := sceneformat.Parse([]byte(prefabRaw))
	theirsDoc, _ := sceneformat.Parse([]byte(prefabRaw))
	z := float32(0)
	theirsDoc.Layers[0].Objects[0].Sound.PanningStrength = &z
	theirsDoc.Layers[0].Objects[0].Sound.Cone = &sceneformat.SoundConeDoc{Inner: 0.4, Outer: 1.2, OuterGain: 0.3}
	merged, err := sceneformat.Merge(baseDoc, oursDoc, theirsDoc)
	if err != nil || len(merged.Conflicts) != 0 {
		t.Fatalf("Merge err=%v conflicts=%+v", err, merged.Conflicts)
	}
	mSound := merged.Doc.Layers[0].Objects[0].Sound
	if mSound.PanningStrength == nil || *mSound.PanningStrength != 0 || mSound.Cone == nil || !near32(mSound.Cone.OuterGain, 0.3) {
		t.Fatalf("merged SoundEmitterDoc unexpected: %+v", mSound)
	}
	*mSound.PanningStrength = 0.5
	if *theirsDoc.Layers[0].Objects[0].Sound.PanningStrength != 0 {
		t.Fatal("mutating merged SoundEmitterDoc aliased theirs")
	}

	// 2. doc.Overrides and o.Overrides invalid audio_listener2d rejected in both Parse and ParseWith.
	alReg := sceneformat.AudioListener2DComponentRegistry()
	for _, tc := range []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "doc.Overrides invalid audio_listener2d",
			yaml: "version: 4\ninherits: scenes/base.scene.yaml\noverrides:\n  player:\n    components:\n      audio_listener2d:\n        rolloff: bogus\n",
			want: "rolloff",
		},
		{
			name: "o.Overrides invalid audio_listener2d",
			yaml: "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: inst\n        scene: scenes/prefab.scene.yaml\n        overrides:\n          ear:\n            components:\n              audio_listener2d:\n                near: 200\n                far: 100\n",
			want: "near",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := sceneformat.Parse([]byte(tc.yaml)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse err = %v, want substring %q", err, tc.want)
			}
			if _, err := sceneformat.ParseWith([]byte(tc.yaml), sceneformat.ParseOptions{Components: alReg}); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ParseWith err = %v, want substring %q", err, tc.want)
			}
		})
	}

	// 3. components.sound cross-field checks (near > far and innerConeAngle > outerConeAngle) in ParseWith.
	for _, tc := range []struct {
		name     string
		yaml     string
		want     string
		wantLine int
	}{
		{
			name:     "components.sound near > far",
			yaml:     "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: s\n        components:\n          sound:\n            sound: sfx/a.wav\n            near: 200\n            far: 100\n",
			want:     "near",
			wantLine: 9,
		},
		{
			name:     "components.sound innerConeAngle > outerConeAngle",
			yaml:     "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: s\n        components:\n          sound:\n            sound: sfx/a.wav\n            innerConeAngle: 2.0\n            outerConeAngle: 1.0\n",
			want:     "innerConeAngle",
			wantLine: 9,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.ParseWith([]byte(tc.yaml), sceneformat.ParseOptions{Components: reg})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ParseWith err = %v, want substring %q", err, tc.want)
			}
			var ce *sceneformat.ComponentError
			if !errors.As(err, &ce) || ce.Line != tc.wantLine {
				t.Fatalf("ParseWith ComponentError line = %v (err=%v), want line %d", ce, err, tc.wantLine)
			}
		})
	}
}

func TestSoundOcclusion2DScalePhysicsMasksTriggersAndInitialStart(t *testing.T) {
	// 1. Small-scale (1e-5) Lights2DSoundOcclusion2D must NOT produce false positives on nearby parallel segments,
	//    and MUST detect genuine crossings at 1e-5 scale.
	ls := &lights2d.Scene{
		Occluders: []lights2d.Occluder{
			{
				Segments: []lights2d.Segment{
					{
						A: core.Point{X: 2e-6, Y: 3e-6},
						B: core.Point{X: 8e-6, Y: 3e-6},
					},
				},
			},
		},
	}
	fn := sceneformat.Lights2DSoundOcclusion2D(ls, sceneformat.SoundOcclusion2DConfig{FactorPerWall: 0.5, CutoffHz: 800})
	if f, hz := fn(core.Point{X: 0, Y: 0}, core.Point{X: 1e-5, Y: 0}); f != 0 || hz != 0 {
		t.Fatalf("small-scale non-intersecting segment falsely occluded: factor=%v cutoff=%v", f, hz)
	}
	ls.Occluders[0].Segments[0] = lights2d.Segment{
		A: core.Point{X: 5e-6, Y: -2e-6},
		B: core.Point{X: 5e-6, Y: 2e-6},
	}
	if f, hz := fn(core.Point{X: 0, Y: 0}, core.Point{X: 1e-5, Y: 0}); !near32(f, 0.5) || !near32(hz, 800) {
		t.Fatalf("small-scale crossing segment missed: factor=%v cutoff=%v, want 0.5 / 800", f, hz)
	}

	// 2. PhysicsSoundOcclusion2D: LayerMask, QueryMask, multi-wall compounding, MaxWalls, and Trigger non-occlusion.
	world := &physics.World{}
	const (
		layerWall  physics.LayerMask = 1 << 1
		layerGlass physics.LayerMask = 1 << 2
	)
	world.Add(
		&physics.Body{Tag: "wall1", Layer: layerWall, Shape: physics.BoxShape(physics.Box{X: 20, Y: -20, W: 5, H: 40})},
		&physics.Body{Tag: "wall2", Layer: layerWall, Shape: physics.BoxShape(physics.Box{X: 40, Y: -20, W: 5, H: 40})},
		&physics.Body{Tag: "wall3", Layer: layerWall, Shape: physics.BoxShape(physics.Box{X: 60, Y: -20, W: 5, H: 40})},
		&physics.Body{Tag: "glass", Layer: layerGlass, Shape: physics.BoxShape(physics.Box{X: 80, Y: -20, W: 5, H: 40})},
	)
	world.AddTrigger(&physics.Trigger{
		Tag:   "zone_trigger",
		Shape: physics.BoxShape(physics.Box{X: 10, Y: -20, W: 5, H: 40}),
	})

	from := core.Point{X: 0, Y: 0}
	to := core.Point{X: 100, Y: 0}

	// Trigger alone (QueryMask excluding bodies) or filtering to a non-matching layer produces zero occlusion.
	occTilesOnly := sceneformat.PhysicsSoundOcclusion2D(world, sceneformat.SoundOcclusion2DConfig{
		QueryMask: physics.QueryTiles,
	})
	if f, hz := occTilesOnly(from, to); f != 0 || hz != 0 {
		t.Fatalf("QueryTiles-only with bodies+trigger occluded: factor=%v cutoff=%v", f, hz)
	}
	// LayerMask = layerWall hits 3 walls, capped at MaxWalls=2 -> factor = 1 - (1-0.5)^2 = 0.75, cutoff = 1200/sqrt(2).
	occWallCap2 := sceneformat.PhysicsSoundOcclusion2D(world, sceneformat.SoundOcclusion2DConfig{
		FactorPerWall: 0.5,
		CutoffHz:      1200,
		MaxWalls:      2,
		LayerMask:     layerWall,
	})
	f2, hz2 := occWallCap2(from, to)
	if !near32(f2, 0.75) || !near32(hz2, float32(1200/math.Sqrt(2))) {
		t.Fatalf("2-wall capped occlusion = (%v, %v), want (0.75, %v)", f2, hz2, float32(1200/math.Sqrt(2)))
	}
	// LayerMask = layerGlass hits only 1 glass body (ignoring the 3 walls and the Trigger).
	occGlass := sceneformat.PhysicsSoundOcclusion2D(world, sceneformat.SoundOcclusion2DConfig{
		FactorPerWall: 0.4,
		CutoffHz:      1000,
		LayerMask:     layerGlass,
	})
	if f1, hz1 := occGlass(from, to); !near32(f1, 0.4) || !near32(hz1, 1000) {
		t.Fatalf("layerGlass-only occlusion = (%v, %v), want (0.4, 1000)", f1, hz1)
	}
	// Ray passing ONLY through the Trigger (from (0, 0) to (18, 0)) must NOT occlude.
	occAll := sceneformat.PhysicsSoundOcclusion2D(world, sceneformat.SoundOcclusion2DConfig{})
	if ft, hzt := occAll(core.Point{X: 0, Y: 0}, core.Point{X: 18, Y: 0}); ft != 0 || hzt != 0 {
		t.Fatalf("physics.Trigger occluded sound: (%v, %v), want (0, 0)", ft, hzt)
	}

	// 3. Initial 2D occlusion on SoundEmitter2D start:
	//    - Fully occluded one-shot steals no voice and emits no caption.
	//    - Partially occluded emitter reports attenuated CaptionEvent loudness on start.
	//    - Fully occluded looping emitter stays admitted muted and becomes audible when unblocked.
	raw := `version: 4
layers:
  - name: world
    objects:
      - id: oneshot_blocked
        x: 100
        y: 0
        components:
          sound:
            sound: sounds/shot.sound.yaml
            autoplay: true
            loop: false
            near: 200
            far: 400
      - id: loop_blocked
        x: 100
        y: 0
        components:
          sound:
            sound: sounds/shot.sound.yaml
            autoplay: true
            loop: true
            near: 200
            far: 400
      - id: half_blocked
        x: 100
        y: 50
        components:
          sound:
            sound: sounds/shot.sound.yaml
            autoplay: true
            loop: false
            near: 200
            far: 400
`
	doc, err := sceneformat.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	app, mixer, fx := startTestSoundMixer(t)
	fx.Caption = sound.Caption{Key: "sfx.shot"}
	var captions []sound.CaptionEvent
	mixer.SetCaptionHandler(func(ev sound.CaptionEvent) {
		captions = append(captions, ev)
	})
	built, err := sceneformat.Build(doc, soundAtlasResolver{
		AtlasMap: sceneformat.AtlasMap{},
		SoundMap: sceneformat.SoundMap{"sounds/shot.sound.yaml": {Effect: fx}},
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.SoundMixer = mixer
	blocked := true
	built.SoundOcclusion2D = func(_, src core.Point) (float32, float32) {
		if !blocked {
			return 0, 0
		}
		if src.Y == 0 {
			return 1.0, 400
		}
		return 0.5, 800
	}
	l := sound.Listener2D{Position: math2d.V2(0, 0), Near: 200, Far: 400}
	built.UpdateSounds(l, 16*time.Millisecond)
	app.Settle()

	if built.Objects["oneshot_blocked"].SoundEmitter.Playing() {
		t.Fatal("fully occluded non-looping SoundEmitter2D should not start or hold a voice")
	}
	loopEm := built.Objects["loop_blocked"].SoundEmitter
	if !loopEm.Playing() || loopEm.Playback().Gain() != 0 {
		t.Fatalf("fully occluded looping SoundEmitter2D: playing=%v gain=%v, want true and 0", loopEm.Playing(), loopEm.Playback().Gain())
	}
	// Check half_blocked emitted an occluded caption loudness (0.5, NOT 1.0), loop_blocked emitted 0,
	// and oneshot_blocked emitted none (2 events total).
	if len(captions) != 2 {
		t.Fatalf("expected 2 caption events (loop_blocked + half_blocked, none for oneshot_blocked), got %+v", captions)
	}
	var sawHalf, sawFull bool
	for _, ev := range captions {
		if near32(ev.Loudness, 0.5) {
			sawHalf = true
		}
		if near32(ev.Loudness, 1.0) {
			sawFull = true
		}
	}
	if !sawHalf || sawFull {
		t.Fatalf("initial occlusion captions = %+v, want attenuated 0.5 loudness and no unoccluded 1.0 loudness", captions)
	}

	// Unblocking immediately restores audio on the already-admitted looping emitter.
	blocked = false
	built.UpdateSounds(l, 16*time.Millisecond)
	app.Settle()
	if !loopEm.Playing() || !near32(loopEm.Playback().Gain(), 1.0) {
		t.Fatalf("unblocked looping emitter: playing=%v gain=%v, want true and 1.0", loopEm.Playing(), loopEm.Playback().Gain())
	}
}

// Scene emitters caption each play with the played effect's own caption, else the cue's, else the sound resource's, in 2D and 3D, and stay silent when none has a caption.
func TestSoundEmitterCaptionsFromResourceCueAndEffect(t *testing.T) {
	app, mixer, fx := startTestSoundMixer(t)
	var events []sound.CaptionEvent
	mixer.SetCaptionHandler(func(ev sound.CaptionEvent) { events = append(events, ev) })

	resCaption := sound.Caption{Key: "caption.waterfall", Kind: sound.CaptionSFX, MinInterval: time.Second}
	captioned := &resource.Sound{
		Header:   resource.Header{Type: resource.KindSound, Version: 1},
		Variants: []resource.SoundVariant{{Source: "sounds/waterfall.wav"}},
		Caption:  &resource.SoundCaption{Key: "caption.waterfall", MinInterval: time.Second},
	}
	plain := &resource.Sound{
		Header:   resource.Header{Type: resource.KindSound, Version: 1},
		Variants: []resource.SoundVariant{{Source: "sounds/waterfall.wav"}},
	}
	effectCaption := sound.Caption{Key: "caption.effect", Kind: sound.CaptionImportant}
	cueCaption := sound.Caption{Key: "caption.cue", Kind: sound.CaptionMusic}
	newCue := func(caption sound.Caption) *sound.Cue {
		return sound.NewCue(1, sound.CueOptions{Clips: []sound.Clip{{Name: "waterfall", Effect: fx}}, Caption: caption})
	}

	cases := []struct {
		name          string
		asset         sceneformat.SoundAsset
		effectCaption sound.Caption
		want          sound.Caption
	}{
		{name: "resource caption on effect", asset: sceneformat.SoundAsset{Effect: fx, Resource: captioned}, want: resCaption},
		{name: "resource caption on cue", asset: sceneformat.SoundAsset{Cue: newCue(sound.Caption{}), Resource: captioned}, want: resCaption},
		{name: "effect caption wins", asset: sceneformat.SoundAsset{Effect: fx, Resource: captioned}, effectCaption: effectCaption, want: effectCaption},
		{name: "cue caption wins", asset: sceneformat.SoundAsset{Cue: newCue(cueCaption), Resource: captioned}, want: cueCaption},
		{name: "cue effect caption wins", asset: sceneformat.SoundAsset{Cue: newCue(cueCaption), Resource: captioned}, effectCaption: effectCaption, want: effectCaption},
		{name: "no caption", asset: sceneformat.SoundAsset{Effect: fx, Resource: plain}},
		{name: "no resource", asset: sceneformat.SoundAsset{Effect: fx}},
	}
	// The app runs on the test goroutine, so cases run in a loop rather than as subtests.
	check := func(name string, want sound.Caption) {
		t.Helper()
		if want.Key == "" {
			if len(events) != 0 {
				t.Errorf("%s: caption events = %+v, want none", name, events)
			}
			return
		}
		if len(events) != 1 || events[0].Caption != want {
			t.Errorf("%s: caption events = %+v, want one with %+v", name, events, want)
		}
	}

	raw := `version: 4
layers:
  - name: world
    objects:
      - id: waterfall
        x: 50
        y: 0
        posZ: 0
        components:
          sound: {sound: sounds/waterfall.sound.yaml, far: 300}
`
	doc, err := sceneformat.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	for _, tc := range cases {
		fx.Caption = tc.effectCaption
		{
			name := "2D/" + tc.name
			events = nil
			built, err := sceneformat.Build(doc, soundAtlasResolver{
				AtlasMap: sceneformat.AtlasMap{},
				SoundMap: sceneformat.SoundMap{"sounds/waterfall.sound.yaml": tc.asset},
			})
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			built.SoundMixer = mixer
			listener := sound.Listener2D{Near: 20, Far: 300, PanWidth: 200}
			built.UpdateSounds(listener, 16*time.Millisecond)
			app.Settle()
			if len(events) != 0 {
				t.Errorf("%s: emitter without autoplay captioned before Play: %+v", name, events)
			}
			built.Objects["waterfall"].SoundEmitter.Play()
			built.UpdateSounds(listener, 16*time.Millisecond)
			app.Settle()
			check(name, tc.want)
			built.StopSounds()
			app.Settle()
		}
		{
			name := "3D/" + tc.name
			events = nil
			nodes, err := sceneformat.BuildNodes3D(doc, scene3d.NewScene().Root())
			if err != nil {
				t.Fatalf("BuildNodes3D: %v", err)
			}
			soundScene, err := sceneformat.BuildSoundEmitters3D(doc, nodes, sceneformat.SoundMap{"sounds/waterfall.sound.yaml": tc.asset})
			if err != nil {
				t.Fatalf("BuildSoundEmitters3D: %v", err)
			}
			soundScene.Mixer = mixer
			soundScene.Emitters[0].Play()
			soundScene.Update(sound.Listener3D{Forward: sound.V3(0, 0, -1), Up: sound.V3(0, 1, 0), Near: 2, Far: 300}, 16*time.Millisecond)
			app.Settle()
			check(name, tc.want)
			soundScene.StopAll()
			app.Settle()
		}
	}
	fx.Caption = sound.Caption{}
}

func TestSoundEmitterFarModeYAMLValidationMergeAndRuntime(t *testing.T) {
	reg := sceneformat.SoundComponentRegistry()

	// 1. YAML round-trip for farMode: clamp and farMode: cull on both SoundEmitterDoc and components.sound.
	raw := `version: 4
layers:
  - name: world
    objects:
      - id: clamp_doc
        x: 500
        y: 0
        posZ: -500
        sound:
          sound: sounds/waterfall.sound.yaml
          autoplay: true
          loop: true
          near: 10
          far: 110
          farMode: clamp
          rolloff: inverse
      - id: clamp_comp
        x: 500
        y: 0
        posZ: -500
        components:
          sound:
            sound: sounds/waterfall.sound.yaml
            autoplay: true
            loop: true
            near: 10
            far: 110
            farMode: clamp
            rolloff: exponential
      - id: clamp_lin
        x: 500
        y: 0
        posZ: -500
        sound:
          sound: sounds/waterfall.sound.yaml
          autoplay: true
          loop: true
          near: 10
          far: 110
          farMode: clamp
          rolloff: linear
          rolloffFactor: 0.5
      - id: cull_explicit
        x: 500
        y: 0
        posZ: -500
        sound:
          sound: sounds/waterfall.sound.yaml
          autoplay: true
          loop: true
          near: 10
          far: 110
          farMode: cull
          rolloff: inverse
`
	doc, err := sceneformat.ParseWith([]byte(raw), sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith valid farMode: %v", err)
	}
	enc1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	doc2, err := sceneformat.ParseWith(enc1, sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith round-trip: %v", err)
	}
	enc2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if string(enc1) != string(enc2) {
		t.Fatalf("farMode round-trip non-deterministic:\n%s\n---\n%s", enc1, enc2)
	}
	if doc2.Layers[0].Objects[0].Sound.FarMode != "clamp" || doc2.Layers[0].Objects[3].Sound.FarMode != "cull" {
		t.Fatalf("unexpected round-tripped FarMode: %q, %q", doc2.Layers[0].Objects[0].Sound.FarMode, doc2.Layers[0].Objects[3].Sound.FarMode)
	}

	// Clone and Merge preserve FarMode.
	cp := doc2.Layers[0].Objects[0].Sound.Clone()
	if cp.FarMode != "clamp" {
		t.Fatalf("Clone FarMode = %q, want clamp", cp.FarMode)
	}
	baseDoc, _ := sceneformat.Parse([]byte(raw))
	oursDoc, _ := sceneformat.Parse([]byte(raw))
	theirsDoc, _ := sceneformat.Parse([]byte(raw))
	theirsDoc.Layers[0].Objects[3].Sound.FarMode = "clamp"
	merged, err := sceneformat.Merge(baseDoc, oursDoc, theirsDoc)
	if err != nil || merged.HasConflicts() {
		t.Fatalf("Merge err=%v conflicts=%+v", err, merged.Conflicts)
	}
	if got := merged.Doc.Layers[0].Objects[3].Sound.FarMode; got != "clamp" {
		t.Fatalf("merged FarMode = %q, want clamp", got)
	}

	// 2. Invalid farMode values are rejected on both SoundEmitterDoc and components.sound.
	for _, tc := range []struct {
		name string
		yaml string
	}{
		{
			name: "SoundEmitterDoc invalid farMode",
			yaml: "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: a\n        sound:\n          sound: sounds/a.sound.yaml\n          farMode: hold\n",
		},
		{
			name: "components.sound invalid farMode",
			yaml: "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: a\n        components:\n          sound:\n            sound: sounds/a.sound.yaml\n            farMode: hold\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := sceneformat.ParseWith([]byte(tc.yaml), sceneformat.ParseOptions{Components: reg}); err == nil || !strings.Contains(err.Error(), "farMode") {
				t.Fatalf("ParseWith err = %v, want farMode error", err)
			}
		})
	}

	// 3. 2D runtime: clamp emitters stay audible beyond far at exact far attenuation; cull emitter is culled.
	app, mixer, fx := startTestSoundMixer(t)
	resolver := soundAtlasResolver{
		AtlasMap: sceneformat.AtlasMap{},
		SoundMap: sceneformat.SoundMap{"sounds/waterfall.sound.yaml": {Effect: fx}},
	}
	built, err := sceneformat.Build(doc, resolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.SoundMixer = mixer

	wantInv := float32(10.0 / 110.0)
	wantExp := float32(math.Pow(10.0/110.0, 2))
	wantLin := float32(0.5)

	listener2D := sound.Listener2D{Position: math2d.V2(0, 0), Near: 10, Far: 110, PanWidth: 200}
	built.UpdateSounds(listener2D, 16*time.Millisecond)
	app.Settle()

	emInv2D := built.Objects["clamp_doc"].SoundEmitter
	emExp2D := built.Objects["clamp_comp"].SoundEmitter
	emLin2D := built.Objects["clamp_lin"].SoundEmitter
	emCull2D := built.Objects["cull_explicit"].SoundEmitter

	if !emInv2D.Playing() || emInv2D.Culled() || !near32(emInv2D.Playback().Gain(), wantInv) {
		t.Fatalf("2D clamp inverse: playing=%v culled=%v gain=%v, want true/false/%v", emInv2D.Playing(), emInv2D.Culled(), emInv2D.Playback().Gain(), wantInv)
	}
	if !emExp2D.Playing() || emExp2D.Culled() || !near32(emExp2D.Playback().Gain(), wantExp) {
		t.Fatalf("2D clamp exponential: playing=%v culled=%v gain=%v, want true/false/%v", emExp2D.Playing(), emExp2D.Culled(), emExp2D.Playback().Gain(), wantExp)
	}
	if !emLin2D.Playing() || emLin2D.Culled() || !near32(emLin2D.Playback().Gain(), wantLin) {
		t.Fatalf("2D clamp linear: playing=%v culled=%v gain=%v, want true/false/%v", emLin2D.Playing(), emLin2D.Culled(), emLin2D.Playback().Gain(), wantLin)
	}
	if emCull2D.Playing() || !emCull2D.Culled() || emCull2D.Playback() != nil {
		t.Fatalf("2D cull explicit: playing=%v culled=%v pb=%v, want false/true/nil", emCull2D.Playing(), emCull2D.Culled(), emCull2D.Playback())
	}
	if snap := mixer.DebugSnapshot(); snap.ActiveVoices != 3 {
		t.Fatalf("2D ActiveVoices = %d, want 3", snap.ActiveVoices)
	}
	built.StopSounds()
	app.Settle()

	// 4. 3D runtime: clamp emitters stay audible beyond far at exact far attenuation; cull emitter is culled.
	nodes, err := sceneformat.BuildNodes3D(doc, scene3d.NewScene().Root())
	if err != nil {
		t.Fatalf("BuildNodes3D: %v", err)
	}
	soundScene, err := sceneformat.BuildSoundEmitters3D(doc, nodes, resolver.SoundMap)
	if err != nil {
		t.Fatalf("BuildSoundEmitters3D: %v", err)
	}
	soundScene.Mixer = mixer

	listener3D := sound.Listener3D{
		Position: sound.V3(0, 0, 0),
		Forward:  sound.V3(0, 0, -1),
		Up:       sound.V3(0, 1, 0),
		Near:     10,
		Far:      110,
		RearGain: 1,
	}
	soundScene.Update(listener3D, 16*time.Millisecond)
	app.Settle()

	emInv3D := soundScene.ByID["clamp_doc"]
	emExp3D := soundScene.ByID["clamp_comp"]
	emLin3D := soundScene.ByID["clamp_lin"]
	emCull3D := soundScene.ByID["cull_explicit"]

	if !emInv3D.Playing() || emInv3D.Culled() || !near32(emInv3D.Playback().Gain(), wantInv) {
		t.Fatalf("3D clamp inverse: playing=%v culled=%v gain=%v, want true/false/%v", emInv3D.Playing(), emInv3D.Culled(), emInv3D.Playback().Gain(), wantInv)
	}
	if !emExp3D.Playing() || emExp3D.Culled() || !near32(emExp3D.Playback().Gain(), wantExp) {
		t.Fatalf("3D clamp exponential: playing=%v culled=%v gain=%v, want true/false/%v", emExp3D.Playing(), emExp3D.Culled(), emExp3D.Playback().Gain(), wantExp)
	}
	if !emLin3D.Playing() || emLin3D.Culled() || !near32(emLin3D.Playback().Gain(), wantLin) {
		t.Fatalf("3D clamp linear: playing=%v culled=%v gain=%v, want true/false/%v", emLin3D.Playing(), emLin3D.Culled(), emLin3D.Playback().Gain(), wantLin)
	}
	if emCull3D.Playing() || !emCull3D.Culled() || emCull3D.Playback() != nil {
		t.Fatalf("3D cull explicit: playing=%v culled=%v pb=%v, want false/true/nil", emCull3D.Playing(), emCull3D.Culled(), emCull3D.Playback())
	}
	if snap := mixer.DebugSnapshot(); snap.ActiveVoices != 3 {
		t.Fatalf("3D ActiveVoices = %d, want 3", snap.ActiveVoices)
	}
	soundScene.StopAll()
	app.Settle()

	// 5. Listener with FarModeClamp: omitted farMode inherits FarModeClamp, while explicit farMode: cull overrides it.
	inheritYAML := `version: 4
layers:
  - name: world
    objects:
      - id: inherit_emitter
        x: 500
        y: 0
        posZ: -500
        sound:
          sound: sounds/waterfall.sound.yaml
          autoplay: true
          loop: true
          near: 10
          far: 110
          rolloff: inverse
      - id: override_cull
        x: 500
        y: 0
        posZ: -500
        sound:
          sound: sounds/waterfall.sound.yaml
          autoplay: true
          loop: true
          near: 10
          far: 110
          farMode: cull
          rolloff: inverse
`
	inheritDoc, err := sceneformat.Parse([]byte(inheritYAML))
	if err != nil {
		t.Fatalf("Parse inheritYAML: %v", err)
	}

	builtInherit, err := sceneformat.Build(inheritDoc, resolver)
	if err != nil {
		t.Fatalf("Build inheritDoc: %v", err)
	}
	builtInherit.SoundMixer = mixer
	clampListener2D := sound.Listener2D{
		Position: math2d.V2(0, 0),
		Near:     10,
		Far:      110,
		FarMode:  sound.FarModeClamp,
		PanWidth: 200,
	}
	builtInherit.UpdateSounds(clampListener2D, 16*time.Millisecond)
	app.Settle()

	inh2D := builtInherit.Objects["inherit_emitter"].SoundEmitter
	ovr2D := builtInherit.Objects["override_cull"].SoundEmitter
	if !inh2D.Playing() || inh2D.Culled() || !near32(inh2D.Playback().Gain(), wantInv) {
		t.Fatalf("2D omitted farMode with FarModeClamp listener: playing=%v culled=%v gain=%v, want true/false/%v", inh2D.Playing(), inh2D.Culled(), inh2D.Playback().Gain(), wantInv)
	}
	if ovr2D.Playing() || !ovr2D.Culled() || ovr2D.Playback() != nil {
		t.Fatalf("2D farMode: cull overriding FarModeClamp listener: playing=%v culled=%v pb=%v, want false/true/nil", ovr2D.Playing(), ovr2D.Culled(), ovr2D.Playback())
	}
	builtInherit.StopSounds()
	app.Settle()

	nodesInherit, err := sceneformat.BuildNodes3D(inheritDoc, scene3d.NewScene().Root())
	if err != nil {
		t.Fatalf("BuildNodes3D inheritDoc: %v", err)
	}
	scene3DInherit, err := sceneformat.BuildSoundEmitters3D(inheritDoc, nodesInherit, resolver.SoundMap)
	if err != nil {
		t.Fatalf("BuildSoundEmitters3D inheritDoc: %v", err)
	}
	scene3DInherit.Mixer = mixer
	clampListener3D := sound.Listener3D{
		Position: sound.V3(0, 0, 0),
		Forward:  sound.V3(0, 0, -1),
		Up:       sound.V3(0, 1, 0),
		Near:     10,
		Far:      110,
		FarMode:  sound.FarModeClamp,
		RearGain: 1,
	}
	scene3DInherit.Update(clampListener3D, 16*time.Millisecond)
	app.Settle()

	inh3D := scene3DInherit.ByID["inherit_emitter"]
	ovr3D := scene3DInherit.ByID["override_cull"]
	if !inh3D.Playing() || inh3D.Culled() || !near32(inh3D.Playback().Gain(), wantInv) {
		t.Fatalf("3D omitted farMode with FarModeClamp listener: playing=%v culled=%v gain=%v, want true/false/%v", inh3D.Playing(), inh3D.Culled(), inh3D.Playback().Gain(), wantInv)
	}
	if ovr3D.Playing() || !ovr3D.Culled() || ovr3D.Playback() != nil {
		t.Fatalf("3D farMode: cull overriding FarModeClamp listener: playing=%v culled=%v pb=%v, want false/true/nil", ovr3D.Playing(), ovr3D.Culled(), ovr3D.Playback())
	}
	scene3DInherit.StopAll()
	app.Settle()
}

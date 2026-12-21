package sceneformat_test

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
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

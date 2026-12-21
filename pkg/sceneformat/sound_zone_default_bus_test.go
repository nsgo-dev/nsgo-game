package sceneformat_test

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
)

// zoneBusState is the router's weight on the effects bus and the effects bus's reverb send on the software mixer.
type zoneBusState struct {
	weight, send float32
}

func checkZoneBus(t *testing.T, step string, zones *sound.ZoneRouter, sw *sound.SoftwareMixer, want zoneBusState) {
	t.Helper()
	got := zoneBusState{weight: zones.BusWeight("effects"), send: sw.BusSend("effects", sound.DefaultReverbSendBus)}
	if !near32(got.weight, want.weight) || !near32(got.send, want.send) {
		t.Fatalf("%s: effects weight %v, reverb send %v; want weight %v, send %v", step, got.weight, got.send, want.weight, want.send)
	}
}

func TestSoundZoneDefaultBusKeepsZoneBusAudibleOutsideZones2D(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 1
soundZoneDefaultBus: effects
layers:
  - name: world
    objects:
      - id: hall
        x: 500
        y: 0
        soundZone:
          bus: effects
          fade: 0.4
          reverbSend: 0.8
          radius: 100
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := sceneformat.Build(doc, sceneformat.AtlasMap{})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	zones := built.SoundZones
	if zones == nil || zones.DefaultBus() != "effects" {
		t.Fatalf("SoundZones default bus = %q, want effects", zones.DefaultBus())
	}
	sw := sound.NewSoftwareMixer(sound.SoftwareOptions{})
	built.SoundSoftware = sw

	// The listener starts outside every zone, so the shared bus is at full weight before the first update.
	if w := zones.BusWeight("effects"); !near32(w, 1) {
		t.Fatalf("effects weight before the first update = %v, want 1", w)
	}
	outside := sound.Listener2D{Position: math2d.V2(0, 0), Near: 1, Far: 1000}
	inside := sound.Listener2D{Position: math2d.V2(500, 0), Near: 1, Far: 1000}
	built.UpdateSounds(outside, 16*time.Millisecond)
	checkZoneBus(t, "outside", zones, sw, zoneBusState{weight: 1, send: 0})
	built.UpdateSounds(inside, 200*time.Millisecond)
	checkZoneBus(t, "entering, halfway", zones, sw, zoneBusState{weight: 1, send: 0.4})
	built.UpdateSounds(inside, 200*time.Millisecond)
	checkZoneBus(t, "inside", zones, sw, zoneBusState{weight: 1, send: 0.8})
	built.UpdateSounds(outside, 200*time.Millisecond)
	checkZoneBus(t, "leaving, halfway", zones, sw, zoneBusState{weight: 1, send: 0.4})
	built.UpdateSounds(outside, 200*time.Millisecond)
	checkZoneBus(t, "left", zones, sw, zoneBusState{weight: 1, send: 0})
}

func TestSoundZoneDefaultBusKeepsZoneBusAudibleOutsideZones3D(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
soundZoneDefaultBus: effects
layers:
  - name: world
    objects:
      - id: hall
        x: 30
        y: 0
        posZ: 0
        soundZone:
          bus: effects
          fade: 0.4
          reverbSend: 0.8
          size: [10, 10, 10]
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	nodes, err := sceneformat.BuildNodes3D(doc, scene3d.NewScene().Root())
	if err != nil {
		t.Fatalf("BuildNodes3D: %v", err)
	}
	s, err := sceneformat.BuildSoundEmitters3D(doc, nodes, nil)
	if err != nil {
		t.Fatalf("BuildSoundEmitters3D: %v", err)
	}
	zones := s.Zones
	if zones == nil || zones.DefaultBus() != "effects" {
		t.Fatalf("Zones default bus = %q, want effects", zones.DefaultBus())
	}
	sw := sound.NewSoftwareMixer(sound.SoftwareOptions{})
	s.Software = sw

	if w := zones.BusWeight("effects"); !near32(w, 1) {
		t.Fatalf("effects weight before the first update = %v, want 1", w)
	}
	outside := sound.Listener3D{Position: sound.V3(0, 0, 0), Forward: sound.V3(0, 0, -1), Up: sound.V3(0, 1, 0), Near: 1, Far: 1000}
	inside := outside
	inside.Position = sound.V3(30, 0, 0)
	s.Update(outside, 16*time.Millisecond)
	checkZoneBus(t, "outside", zones, sw, zoneBusState{weight: 1, send: 0})
	s.Update(inside, 200*time.Millisecond)
	checkZoneBus(t, "entering, halfway", zones, sw, zoneBusState{weight: 1, send: 0.4})
	s.Update(inside, 200*time.Millisecond)
	checkZoneBus(t, "inside", zones, sw, zoneBusState{weight: 1, send: 0.8})
	s.Update(outside, 200*time.Millisecond)
	checkZoneBus(t, "leaving, halfway", zones, sw, zoneBusState{weight: 1, send: 0.4})
	s.Update(outside, 200*time.Millisecond)
	checkZoneBus(t, "left", zones, sw, zoneBusState{weight: 1, send: 0})
}

func TestSoundZoneWithoutDefaultBusRoutesAsBefore(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 1
layers:
  - name: world
    objects:
      - id: hall
        x: 500
        y: 0
        soundZone:
          bus: effects
          radius: 100
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := sceneformat.Build(doc, sceneformat.AtlasMap{})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	zones := built.SoundZones
	if zones.DefaultBus() != "" {
		t.Fatalf("default bus = %q, want none", zones.DefaultBus())
	}
	built.UpdateSounds(sound.Listener2D{Position: math2d.V2(0, 0)}, 16*time.Millisecond)
	if w := zones.BusWeight("effects"); w != 0 {
		t.Fatalf("effects weight outside the zone = %v, want 0", w)
	}
	built.UpdateSounds(sound.Listener2D{Position: math2d.V2(500, 0)}, 16*time.Millisecond)
	if w := zones.BusWeight("effects"); w != 1 {
		t.Fatalf("effects weight inside the zone = %v, want 1", w)
	}
}

func TestSoundZoneDefaultBusRoundTripsAndValidates(t *testing.T) {
	src := []byte(sceneformat.SchemaComment + "\nversion: 1\nsoundZoneDefaultBus: effects\n")
	doc, err := sceneformat.Parse(src)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if doc.SoundZoneDefaultBus != "effects" {
		t.Fatalf("SoundZoneDefaultBus = %q, want effects", doc.SoundZoneDefaultBus)
	}
	out, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Equal(out, src) {
		t.Fatalf("Encode = %q, want %q", out, src)
	}

	for _, bad := range []string{" ", " effects", "effects "} {
		doc.SoundZoneDefaultBus = bad
		err := sceneformat.Validate(doc)
		var fe *sceneformat.FieldError
		if !errors.As(err, &fe) || len(fe.Path) != 1 || fe.Path[0] != "soundZoneDefaultBus" {
			t.Fatalf("Validate(soundZoneDefaultBus %q) = %v, want a soundZoneDefaultBus field error", bad, err)
		}
	}
}

func TestSoundZoneDefaultBusInheritsAndMerges(t *testing.T) {
	scenes := newMemScenes(map[string]string{
		"base.yaml": "version: 2\nsoundZoneDefaultBus: effects\n",
	})
	for _, tc := range []struct{ src, want string }{
		{"version: 2\ninherits: base.yaml\n", "effects"},
		{"version: 2\ninherits: base.yaml\nsoundZoneDefaultBus: sfx\n", "sfx"},
	} {
		doc, err := sceneformat.Parse([]byte(tc.src))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		got, err := sceneformat.Resolve(doc, scenes)
		if err != nil {
			t.Fatalf("Resolve: %v", err)
		}
		if got.SoundZoneDefaultBus != tc.want {
			t.Fatalf("resolved %q: soundZoneDefaultBus = %q, want %q", tc.src, got.SoundZoneDefaultBus, tc.want)
		}
	}

	base := &sceneformat.SceneDoc{Version: 1}
	ours := &sceneformat.SceneDoc{Version: 1, SoundZoneDefaultBus: "effects"}
	res, err := sceneformat.Merge(base, ours, base)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(res.Conflicts) != 0 || res.Doc.SoundZoneDefaultBus != "effects" {
		t.Fatalf("one-sided merge = %q with conflicts %v, want effects and none", res.Doc.SoundZoneDefaultBus, res.Conflicts)
	}
	theirs := &sceneformat.SceneDoc{Version: 1, SoundZoneDefaultBus: "sfx"}
	res, err = sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(res.Conflicts) != 1 || res.Conflicts[0].Field != "soundZoneDefaultBus" {
		t.Fatalf("conflicts = %v, want one on soundZoneDefaultBus", res.Conflicts)
	}
	if err := sceneformat.ApplyConflictField(res.Doc, theirs, res.Conflicts[0]); err != nil {
		t.Fatalf("ApplyConflictField: %v", err)
	}
	if res.Doc.SoundZoneDefaultBus != "sfx" {
		t.Fatalf("after taking theirs, soundZoneDefaultBus = %q, want sfx", res.Doc.SoundZoneDefaultBus)
	}
}

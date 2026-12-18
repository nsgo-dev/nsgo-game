package editor_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestAnimationPanelShowsEventArgsSoundAndClipLanesAndColorTrack(t *testing.T) {
	ed := newTestEditor(t)
	clipYAML := []byte(`type: animation
version: 1
name: HitFlash
length: 0.5
tracks:
  - property: tint
    colors:
      - {time: 0, color: "#ffffff"}
      - {time: 0.1, color: "#ff4040"}
      - {time: 0.3, color: "#ffffff"}
events:
  - {time: 0.1, name: spawn_dust, args: {dir: left, count: 3}}
sounds:
  - {time: 0.1, sound: sounds/sword.sound.yaml}
clips:
  - {time: 0.2, target: hero, clip: anims/weapon_glow.animation.yaml}
`)
	if err := ed.OpenClipYAML(clipYAML, "hero"); err != nil {
		t.Fatalf("OpenClipYAML: %v", err)
	}

	// Editor preview fires sounds on Play/Step and never on Seek.
	var previewedSounds []string
	ed.OnClipSound = func(path string) {
		previewedSounds = append(previewedSounds, path)
	}
	ed.SeekClip(200 * time.Millisecond)
	if len(previewedSounds) != 0 {
		t.Fatalf("SeekClip triggered sounds: %v", previewedSounds)
	}
	ed.SeekClip(0)
	if err := ed.PlayClip(); err != nil {
		t.Fatalf("PlayClip: %v", err)
	}
	ed.StepClip(150 * time.Millisecond)
	ed.PauseClip()
	if want := []string{"sounds/sword.sound.yaml"}; !slices.Equal(previewedSounds, want) {
		t.Fatalf("StepClip preview sounds = %v, want %v", previewedSounds, want)
	}
	// Verify tint was applied at 100ms in preview.
	ed.SeekClip(100 * time.Millisecond)
	wantFlash, _ := core.ParseColor("#ff4040")
	if got := ed.ActiveScene().Object("hero").Sprite.Tint; got != wantFlash {
		t.Fatalf("preview hero tint at 100ms = %#08x, want %#08x", got, wantFlash)
	}

	// Verify UI renders color track swatches, event args, sound lane, and nested clip lane.
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { return editor.EditorView(cx, ed) }, nsgotest.Size(1280, 900))

	for _, id := range []string{
		"anim-key-0-0",
		"anim-key-0-1",
		"anim-event-0",
		"anim-sound-0",
		"anim-sound-path",
		"anim-sound-add",
		"anim-nested-clip-0",
		"anim-clip-target",
		"anim-clip-path",
		"anim-clip-add",
	} {
		if q := app.Query("id:" + id); len(q) == 0 {
			t.Errorf("missing timeline UI control %q", id)
		}
	}

	// Selecting the event shows its formatted arguments input.
	app.Press("id:anim-event-0")
	app.Settle()
	if q := app.Query("id:anim-event-args"); len(q) == 0 {
		t.Fatal("selecting anim-event-0 did not show anim-event-args input")
	}

	// Undoable sound, nested clip, event args, and color edits.
	if err := ed.SetClipEventArgs(0, map[string]any{"dir": "right", "count": 5}); err != nil {
		t.Fatalf("SetClipEventArgs: %v", err)
	}
	if ed.Clip().Events[0].Args["dir"] != "right" || ed.Clip().Events[0].Args["count"] != 5 {
		t.Fatalf("updated event args = %+v", ed.Clip().Events[0].Args)
	}
	if err := ed.AddClipSound(250*time.Millisecond, "sounds/impact.sound.yaml"); err != nil {
		t.Fatalf("AddClipSound: %v", err)
	}
	if len(ed.Clip().Sounds) != 2 {
		t.Fatalf("Sounds len = %d, want 2", len(ed.Clip().Sounds))
	}
	if err := ed.AddClipNested(300*time.Millisecond, "hero", "anims/spark.animation.yaml"); err != nil {
		t.Fatalf("AddClipNested: %v", err)
	}
	if len(ed.Clip().Clips) != 2 {
		t.Fatalf("Clips len = %d, want 2", len(ed.Clip().Clips))
	}
	if err := ed.SetKeyColor(0, 1, "#00ff80"); err != nil {
		t.Fatalf("SetKeyColor: %v", err)
	}
	if got := ed.Clip().Tracks[0].Colors[1].Color; got != "#00ff80" {
		t.Fatalf("SetKeyColor got %q, want #00ff80", got)
	}
	if err := ed.SetKeyInterp(0, 0, resource.InterpBezier); err == nil {
		t.Fatal("SetKeyInterp(bezier) on color track = nil, want error")
	}
	if err := ed.SetKeyInterp(0, 0, resource.InterpSmooth); err != nil {
		t.Fatalf("SetKeyInterp(smooth) on color track: %v", err)
	}
	ed.History.Undo() // undo InterpSmooth back to before SetKeyColor test check below

	// Undo restores the previous color key.
	ed.History.Undo()
	if got := ed.Clip().Tracks[0].Colors[1].Color; got != "#ff4040" {
		t.Fatalf("after Undo color = %q, want #ff4040", got)
	}

	// Verify saved YAML contains all lanes cleanly.
	raw, err := ed.SaveClipYAML()
	if err != nil {
		t.Fatalf("SaveClipYAML: %v", err)
	}
	for _, want := range []string{"colors:", "sounds/impact.sound.yaml", "anims/spark.animation.yaml", "dir: right"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("saved YAML missing %q:\n%s", want, raw)
		}
	}
}

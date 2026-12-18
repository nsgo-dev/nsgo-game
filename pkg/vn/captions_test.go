package vn_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y"
	"github.com/nsgo-dev/nsgo-game/pkg/dialogue"
	"github.com/nsgo-dev/nsgo-game/pkg/vn"
)

func TestCaptionBridgeMirrorsPresenterLinesAndClearsAtEnd(t *testing.T) {
	cast, err := vn.ParseCast([]byte(`version: 1
slots:
  - name: left
    x: 0.25
characters:
  - id: aiko
    name: Aiko Tanaka
    expressions:
      - name: neutral
        frame: aiko_neutral
`))
	if err != nil {
		t.Fatal(err)
	}
	script, err := dialogue.ParseYarn(`title: Intro
---
aiko: [b]Look out![/b] #voice:aiko_001
aiko: The bridge is swaying.
-> Hold on
    aiko: Made it across. #voice:aiko_003
===
`)
	if err != nil {
		t.Fatal(err)
	}

	p := vn.New(script, cast, vn.Options{CharsPerSecond: -1})
	track := &a11y.CaptionTrack{MaxVisible: 4, SpeakerRepeatGap: -1}
	bridge := vn.NewCaptionBridge(p, track)

	if err := p.Start("Intro"); err != nil {
		t.Fatal(err)
	}
	bridge.Update()
	active := track.Active()
	if len(active) != 1 || active[0].Speaker != "Aiko Tanaka" || active[0].Text != "Look out!" {
		t.Fatalf("after Start: captions = %+v, want Aiko Tanaka / Look out!", active)
	}

	// Calling Update again on the same line does not duplicate it.
	bridge.Update()
	if len(track.Active()) != 1 {
		t.Fatalf("duplicate caption after second Update: %+v", track.Active())
	}

	// Advance to second line.
	if err := p.Advance(); err != nil {
		t.Fatal(err)
	}
	bridge.Update()
	active = track.Active()
	if len(active) != 1 || active[0].Text != "The bridge is swaying." {
		t.Fatalf("after first Advance: captions = %+v", active)
	}

	// Advance to choices: caption stays visible while choices wait.
	if err := p.Advance(); err != nil {
		t.Fatal(err)
	}
	bridge.Update()
	if active := track.Active(); len(active) != 1 || active[0].Text != "The bridge is swaying." {
		t.Fatalf("during choices: captions = %+v, want line kept", active)
	}

	// Choose option 0 -> third line appears.
	if err := p.Choose(0); err != nil {
		t.Fatal(err)
	}
	bridge.Update()
	if active := track.Active(); len(active) != 1 || active[0].Text != "Made it across." {
		t.Fatalf("after Choose: captions = %+v", active)
	}

	// Advance past end -> caption clears.
	if err := p.Advance(); err != nil {
		t.Fatal(err)
	}
	bridge.Update()
	if active := track.Active(); len(active) != 0 {
		t.Fatalf("after End: captions = %+v, want empty", active)
	}

	// VoicedOnly skips unvoiced lines and dismisses prior voiced line when an unvoiced line arrives.
	bridge.VoicedOnly = true
	if err := p.Start("Intro"); err != nil {
		t.Fatal(err)
	}
	bridge.Update()
	if active := track.Active(); len(active) != 1 || active[0].Text != "Look out!" {
		t.Fatalf("VoicedOnly voiced line: captions = %+v", active)
	}
	if err := p.Advance(); err != nil {
		t.Fatal(err)
	}
	bridge.Update()
	if active := track.Active(); len(active) != 0 {
		t.Fatalf("VoicedOnly unvoiced line: captions = %+v, want empty", active)
	}
}

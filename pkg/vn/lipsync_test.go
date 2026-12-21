package vn_test

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/dialogue"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/vn"
)

func genVNCompositePCM(sr int) []float64 {
	seg := sr / 2 // 0.5s silence, 0.5s vowel aa, 0.5s sibilant SS
	pcm := make([]float64, seg*3)
	for f := range seg {
		t := float64(f) / float64(sr)
		pcm[seg+f] = 0.5 * (0.25*math.Sin(2*math.Pi*140*t) + 0.60*math.Sin(2*math.Pi*750*t) + 0.45*math.Sin(2*math.Pi*1150*t))
		var s float64
		for i, hz := range [...]float64{5200, 5850, 6400, 7100, 7800, 8300} {
			s += math.Sin(2*math.Pi*hz*t + float64(i)*1.37)
		}
		pcm[2*seg+f] = s * (0.5 / 3.0)
	}
	return pcm
}

func TestCastVisemeFramesYAMLAndValidation(t *testing.T) {
	const raw = `version: 1
characters:
  - id: aiko
    name: Aiko
    mouthFrames:
      - aiko_closed
      - aiko_mid
      - aiko_open
    visemeFrames:
      sil: aiko_closed
      aa: aiko_aa
      SS: aiko_ss
    expressions:
      - name: neutral
        frame: aiko_neutral
      - name: happy
        frame: aiko_happy
        visemeFrames:
          aa: aiko_happy_aa
`
	cast, err := vn.ParseCast([]byte(raw))
	if err != nil {
		t.Fatalf("ParseCast: %v", err)
	}
	enc, err := vn.EncodeCast(cast)
	if err != nil {
		t.Fatalf("EncodeCast: %v", err)
	}
	cast2, err := vn.ParseCast(enc)
	if err != nil {
		t.Fatalf("ParseCast round-trip: %v", err)
	}
	ch, ok := cast2.Character("aiko")
	if !ok || ch.VisemeFrames["aa"] != "aiko_aa" || ch.VisemeFrames["SS"] != "aiko_ss" || len(ch.MouthFrames) != 3 {
		t.Fatalf("round-trip character lip-sync mismatch: %+v", ch)
	}
	happy, _ := ch.Expression("happy")
	if happy.VisemeFrames["aa"] != "aiko_happy_aa" {
		t.Fatalf("round-trip expression visemeFrames = %+v", happy.VisemeFrames)
	}

	// CheckFrames validates visemeFrames and mouthFrames against atlas.
	atlas := &sprite.Atlas{
		Frames: map[string]sprite.Frame{
			"aiko_neutral":  {},
			"aiko_happy":    {},
			"aiko_closed":   {},
			"aiko_mid":      {},
			"aiko_open":     {},
			"aiko_aa":       {},
			"aiko_ss":       {},
			"aiko_happy_aa": {},
		},
	}
	if err := cast2.CheckFrames(atlas); err != nil {
		t.Fatalf("CheckFrames with all frames present: %v", err)
	}
	delete(atlas.Frames, "aiko_happy_aa")
	if err := cast2.CheckFrames(atlas); err == nil || !strings.Contains(err.Error(), "aiko_happy_aa") {
		t.Fatalf("expected CheckFrames error for missing aiko_happy_aa, got %v", err)
	}

	// Invalid viseme name is refused.
	bad := strings.Replace(raw, "SS: aiko_ss", "INVALID: aiko_bad", 1)
	if _, err := vn.ParseCast([]byte(bad)); err == nil || !strings.Contains(err.Error(), "unknown viseme") {
		t.Fatalf("expected unknown viseme validation error, got %v", err)
	}
}

func TestPresenterPortraitLipSyncTrackAndLive(t *testing.T) {
	const sr = 48000
	track := sound.AnalyzeVisemes(genVNCompositePCM(sr), sr, 1, 60)

	const castYAML = `version: 1
characters:
  - id: aiko
    name: Aiko
    visemeFrames:
      sil: aiko_sil
      aa: aiko_aa
      SS: aiko_ss
    expressions:
      - name: neutral
        frame: aiko_neutral
  - id: ren
    name: Ren
    mouthFrames:
      - ren_closed
      - ren_half
      - ren_wide
    expressions:
      - name: neutral
        frame: ren_neutral
  - id: plain
    name: Plain
    expressions:
      - name: neutral
        frame: plain_neutral
`
	cast, err := vn.ParseCast([]byte(castYAML))
	if err != nil {
		t.Fatal(err)
	}
	const yarn = `title: start
---
Aiko: Hello there! #voice:aiko_01
Ren: Watch my jaw open! #voice:ren_01
Plain: No lip-sync config here. #voice:aiko_01
===
`
	script, err := dialogue.ParseYarn(yarn)
	if err != nil {
		t.Fatal(err)
	}

	p := vn.New(script, cast, vn.Options{
		VisemeTracks: map[string]sound.VisemeTrack{
			"aiko_01": track,
			"ren_01":  track,
		},
	})
	if err := p.Start("start"); err != nil {
		t.Fatal(err)
	}

	// At t=0..0.5s: silence -> aiko_sil.
	if err := p.Update(250 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	pts := p.Portraits()
	if len(pts) != 1 || pts[0].Frame != "aiko_sil" || pts[0].BaseFrame != "aiko_neutral" || pts[0].Viseme != sound.VisemeSil {
		t.Fatalf("at 250ms portrait = %+v, want Frame=aiko_sil Viseme=sil", pts)
	}

	// Advance to 750ms: vowel aa -> aiko_aa + high JawOpen.
	if err := p.Update(500 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	pts = p.Portraits()
	if pts[0].Frame != "aiko_aa" || pts[0].Viseme != sound.VisemeAA || pts[0].JawOpen < 0.45 {
		t.Fatalf("at 750ms portrait = %+v, want Frame=aiko_aa Viseme=aa JawOpen>=0.45", pts[0])
	}

	// Advance to 1250ms: sibilant SS -> aiko_ss.
	if err := p.Update(500 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	pts = p.Portraits()
	if pts[0].Frame != "aiko_ss" || pts[0].Viseme != sound.VisemeSS {
		t.Fatalf("at 1250ms portrait = %+v, want Frame=aiko_ss Viseme=SS", pts[0])
	}

	// SeekVoice deterministically scrubs back to vowel and silence.
	p.SeekVoice(750 * time.Millisecond)
	if pt := p.Portraits()[0]; pt.Frame != "aiko_aa" || pt.Viseme != sound.VisemeAA {
		t.Fatalf("after SeekVoice(750ms) portrait = %+v, want aiko_aa", pt)
	}
	p.SeekVoice(250 * time.Millisecond)
	if pt := p.Portraits()[0]; pt.Frame != "aiko_sil" || pt.Viseme != sound.VisemeSil {
		t.Fatalf("after SeekVoice(250ms) portrait = %+v, want aiko_sil", pt)
	}

	// Advance to Ren's line: MouthFrames driven by JawOpen.
	_ = p.Advance() // finish typewriter
	_ = p.Advance() // next line (Ren)
	p.SeekVoice(250 * time.Millisecond)
	if pt := p.Portraits()[0]; pt.Character != "ren" || pt.Frame != "ren_closed" {
		t.Fatalf("Ren silence portrait = %+v, want ren_closed", pt)
	}
	p.SeekVoice(750 * time.Millisecond)
	if pt := p.Portraits()[0]; pt.Frame != "ren_wide" && pt.Frame != "ren_half" {
		t.Fatalf("Ren vowel portrait = %+v, want open mouth frame", pt)
	}

	// Advance to Plain's line: no VisemeFrames/MouthFrames -> stays on base expression frame.
	_ = p.Advance()
	_ = p.Advance()
	p.SeekVoice(750 * time.Millisecond)
	if pt := p.Portraits()[0]; pt.Character != "plain" || pt.Frame != "plain_neutral" {
		t.Fatalf("Plain portrait = %+v, want unchanged plain_neutral", pt)
	}

	// Live VoiceAnalyzer mode without VisemeTracks.
	an := sound.NewAnalyzer(sound.AnalyzerOptions{SampleRate: sr, Channels: 1, FFTSize: 1024})
	pLive := vn.New(script, cast, vn.Options{VoiceAnalyzer: an})
	if err := pLive.Start("start"); err != nil {
		t.Fatal(err)
	}
	pcm := genVNCompositePCM(sr)
	vowel := make([]float32, sr/2)
	for i := range vowel {
		vowel[i] = float32(pcm[sr/2+i])
	}
	for off := 0; off < len(vowel); off += 256 {
		an.Process(vowel[off:min(off+256, len(vowel))])
	}
	if err := pLive.Update(16 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if pt := pLive.Portraits()[0]; pt.Frame != "aiko_aa" || pt.Viseme != sound.VisemeAA {
		t.Fatalf("live analyzer VN portrait = %+v, want aiko_aa / aa", pt)
	}
}

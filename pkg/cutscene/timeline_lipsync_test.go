package cutscene_test

import (
	"errors"
	"math"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
)

func genCutsceneCompositePCM(sr int) []float64 {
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

func buildCutsceneMorphHead(t *testing.T) (*scenemodel.Built, *scenemodel.Drawable) {
	t.Helper()
	const sceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: head
        mesh: box
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	d := built.Drawables[0]
	nVerts := len(d.Parts[0].Mesh.Positions)
	names := []string{"blink", "viseme_sil", "viseme_aa", "viseme_SS", "jawOpen"}
	targets := make([]scenemodel.MorphTarget, len(names))
	for i, name := range names {
		deltas := make([]math3d.Vec3, nVerts)
		deltas[0] = math3d.Vec3{Y: 0.1 * float32(i+1)}
		targets[i] = scenemodel.MorphTarget{Name: name, Positions: deltas}
	}
	if err := d.SetMorphTargets(0, targets); err != nil {
		t.Fatal(err)
	}
	// Baseline blink=0.4 must survive lip-sync updates and Reset.
	if err := d.SetMorphWeights([]float32{0.4, 0, 0, 0, 0}); err != nil {
		t.Fatal(err)
	}
	return built, d
}

func TestTimelineLipSyncPlaybackAndSeek(t *testing.T) {
	const sr = 48000
	pcm := genCutsceneCompositePCM(sr)
	wav, err := sound.EncodeWAV(pcm, sr, 1)
	if err != nil {
		t.Fatal(err)
	}

	const cutYAML = `version: 2
kind: timeline
length: 2s
tracks:
  - id: voice
    kind: sound
    target: head
    group: voice
    clips:
      - start: 0s
        duration: 1.5s
        source: audio/hero_line.wav
`
	c, err := cutscene.Parse([]byte(cutYAML))
	if err != nil {
		t.Fatalf("Parse cutscene: %v", err)
	}
	// Verify YAML round-trip preserves TrackSound.Target.
	enc, err := cutscene.Encode(c)
	if err != nil {
		t.Fatalf("Encode cutscene: %v", err)
	}
	if _, err := cutscene.Parse(enc); err != nil {
		t.Fatalf("Parse round-trip cutscene: %v", err)
	}

	built, head := buildCutsceneMorphHead(t)
	var lastTarget string
	var lastViseme sound.VisemeWeights

	player, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: built},
		FS: fstest.MapFS{
			"audio/hero_line.wav": &fstest.MapFile{Data: wav},
		},
		LipSyncOptions: scenemodel.LipSyncOptions{
			Preset:    scenemodel.LipSyncPresetAuto,
			AttackMs:  20,
			ReleaseMs: 60,
		},
		OnVisemes: func(target string, w sound.VisemeWeights) {
			lastTarget = target
			lastViseme = w
		},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}

	// Deterministic Seek tests: silence (250ms), vowel aa (750ms), sibilant SS (1250ms), post-clip silence (1800ms).
	player.Seek(250 * time.Millisecond)
	wSil := head.MorphWeights()
	if !(math.Abs(float64(wSil[0]-0.4)) <= 1e-5) {
		t.Fatalf("blink weight mutated on Seek(250ms): %v", wSil[0])
	}
	if !(wSil[1] >= 0.9) || !(wSil[2] <= 0.05) || !(wSil[3] <= 0.05) || !(wSil[4] <= 0.05) {
		t.Fatalf("Seek(250ms) silence morphs = %v, want viseme_sil~1 and aa/SS/jawOpen~0", wSil)
	}

	player.Seek(750 * time.Millisecond)
	wAA1 := head.MorphWeights()
	if !(wAA1[2] >= 0.45) || !(wAA1[4] >= 0.45) {
		t.Fatalf("Seek(750ms) vowel morphs = %v, want viseme_aa & jawOpen >= 0.45", wAA1)
	}
	if lastTarget != "head" || lastViseme.Dominant != sound.VisemeAA {
		t.Fatalf("OnVisemes at 750ms = (%q, %s), want (head, aa)", lastTarget, lastViseme.Dominant)
	}

	player.Seek(1250 * time.Millisecond)
	wSS := head.MorphWeights()
	if !(wSS[3] >= 0.45) || !(wSS[3] > wSS[2]) {
		t.Fatalf("Seek(1250ms) sibilant morphs = %v, want viseme_SS dominant >= 0.45", wSS)
	}
	if lastViseme.Dominant != sound.VisemeSS {
		t.Fatalf("OnVisemes at 1250ms = %s, want SS", lastViseme.Dominant)
	}

	// Seek back to 750ms must match wAA1 bit-for-bit (deterministic seeking!).
	player.Seek(750 * time.Millisecond)
	wAA2 := head.MorphWeights()
	for i := range wAA1 {
		if wAA1[i] != wAA2[i] {
			t.Fatalf("non-deterministic Seek(750ms) at slot %d: %v vs %v", i, wAA1[i], wAA2[i])
		}
	}

	// Post-clip timestamp returns cleanly to silence.
	player.Seek(1800 * time.Millisecond)
	wEnd := head.MorphWeights()
	if !(wEnd[1] >= 0.9) || !(wEnd[2] <= 0.05) || !(wEnd[3] <= 0.05) || !(wEnd[4] <= 0.05) {
		t.Fatalf("Seek(1800ms) post-clip morphs = %v, want silence", wEnd)
	}

	// Reset restores initial morph weights.
	player.Reset()
	wReset := head.MorphWeights()
	if !(math.Abs(float64(wReset[0]-0.4)) <= 1e-5) || wReset[1] != 0 || wReset[2] != 0 || wReset[3] != 0 || wReset[4] != 0 {
		t.Fatalf("Reset morphs = %v, want [0.4 0 0 0 0]", wReset)
	}

	// Live Update playback stepping at 60 Hz drives vowel -> sibilant -> silence cleanly.
	player.Play()
	step := time.Second / 60
	for range 45 { // 750ms
		player.Update(step)
	}
	wPlayAA := head.MorphWeights()
	if !(wPlayAA[2] >= 0.4) || !(wPlayAA[4] >= 0.4) {
		t.Fatalf("Update playback at 750ms morphs = %v, want viseme_aa & jawOpen >= 0.4", wPlayAA)
	}
	for range 30 { // +500ms => 1250ms
		player.Update(step)
	}
	wPlaySS := head.MorphWeights()
	if !(wPlaySS[3] >= 0.4) || !(wPlaySS[3] > wPlaySS[2]) {
		t.Fatalf("Update playback at 1250ms morphs = %v, want viseme_SS dominant >= 0.4", wPlaySS)
	}
}

func TestTimelineLipSyncLiveVoiceAnalyzer(t *testing.T) {
	const sr = 48000
	const cutYAML = `version: 2
kind: timeline
length: 1s
tracks:
  - id: voice
    kind: sound
    clips:
      - start: 0s
        duration: 1s
        target: head
        source: audio/live_only.wav
`
	c, err := cutscene.Parse([]byte(cutYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, head := buildCutsceneMorphHead(t)
	an := sound.NewAnalyzer(sound.AnalyzerOptions{SampleRate: sr, Channels: 1, FFTSize: 1024})

	// Feed live vowel into analyzer.
	pcm := genCutsceneCompositePCM(sr)
	vowel := make([]float32, sr/2)
	for i := range vowel {
		vowel[i] = float32(pcm[sr/2+i])
	}
	for off := 0; off < len(vowel); off += 256 {
		an.Process(vowel[off:min(off+256, len(vowel))])
	}

	player, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D:        &cutscene.Scene3DTarget{Built: built},
		VoiceAnalyzer:  an,
		LipSyncOptions: scenemodel.LipSyncOptions{AttackMs: -1},
	})
	if err != nil {
		t.Fatal(err)
	}
	player.Play()
	player.Update(16 * time.Millisecond)
	w := head.MorphWeights()
	if !(w[2] >= 0.45) || !(w[4] >= 0.45) {
		t.Fatalf("live VoiceAnalyzer cutscene morphs = %v, want viseme_aa & jawOpen >= 0.45", w)
	}
}

func TestTimelineLipSyncFinishStopSkipOverlapAndValidation(t *testing.T) {
	const sr = 48000
	pcm := genCutsceneCompositePCM(sr)
	// Clip holds open vowel "aa" right through the end of the cutscene (1s length).
	vowelOnly := pcm[sr/2 : sr]
	vowelTrack := sound.AnalyzeVisemes(vowelOnly, sr, 1, 60)

	const cutYAML = `version: 2
kind: timeline
length: 500ms
skippable: true
tracks:
  - id: voice
    kind: sound
    target: head
    clips:
      - start: 0s
        duration: 500ms
        source: audio/vowel.wav
`
	c, err := cutscene.Parse([]byte(cutYAML))
	if err != nil {
		t.Fatal(err)
	}

	// 1. Stop() mid-vowel resets morphs to baseline and fires OnVisemes silence.
	built, head := buildCutsceneMorphHead(t)
	var lastVis sound.VisemeWeights
	player, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D:        &cutscene.Scene3DTarget{Built: built},
		VisemeTracks:   map[string]sound.VisemeTrack{"audio/vowel.wav": vowelTrack},
		LipSyncOptions: scenemodel.LipSyncOptions{AttackMs: -1, ReleaseMs: -1},
		OnVisemes:      func(_ string, w sound.VisemeWeights) { lastVis = w },
	})
	if err != nil {
		t.Fatal(err)
	}
	player.Play()
	player.Update(250 * time.Millisecond)
	if w := head.MorphWeights(); !(w[2] >= 0.45) {
		t.Fatalf("mid-vowel morphs = %v, want viseme_aa >= 0.45", w)
	}
	player.Stop()
	if w := head.MorphWeights(); !(math.Abs(float64(w[0]-0.4)) <= 1e-5) || w[2] != 0 || w[4] != 0 {
		t.Fatalf("after Stop() morphs = %v, want baseline [0.4 0 0 0 0]", w)
	}
	if lastVis.Dominant != sound.VisemeSil || lastVis.JawOpen != 0 {
		t.Fatalf("after Stop() OnVisemes = %+v, want silence", lastVis)
	}

	// 2. Skip() mid-vowel resets morphs to baseline and fires OnVisemes silence.
	player.Reset()
	player.Play()
	player.Update(250 * time.Millisecond)
	if !player.Skip() {
		t.Fatal("Skip() returned false")
	}
	if w := head.MorphWeights(); !(math.Abs(float64(w[0]-0.4)) <= 1e-5) || w[2] != 0 || w[4] != 0 {
		t.Fatalf("after Skip() morphs = %v, want baseline [0.4 0 0 0 0]", w)
	}
	if lastVis.Dominant != sound.VisemeSil || lastVis.JawOpen != 0 {
		t.Fatalf("after Skip() OnVisemes = %+v, want silence", lastVis)
	}

	// 3. Update() reaching Length finishes and resets morphs + OnVisemes to silence (never frozen open).
	player.Reset()
	player.Play()
	player.Update(250 * time.Millisecond)
	player.Update(250 * time.Millisecond)
	if !player.Done() {
		t.Fatal("expected player to be Done at Length")
	}
	if w := head.MorphWeights(); !(math.Abs(float64(w[0]-0.4)) <= 1e-5) || w[2] != 0 || w[4] != 0 {
		t.Fatalf("after Finished morphs = %v, want baseline [0.4 0 0 0 0]", w)
	}
	if lastVis.Dominant != sound.VisemeSil || lastVis.JawOpen != 0 {
		t.Fatalf("after Finished OnVisemes = %+v, want silence", lastVis)
	}

	// 4. Whitespace-only clip.target on TrackSound is rejected.
	const badTargetYAML = `version: 2
kind: timeline
length: 1s
tracks:
  - kind: sound
    clips:
      - start: 0s
        duration: 500ms
        target: "   "
        source: audio/vowel.wav
`
	if _, err := cutscene.Parse([]byte(badTargetYAML)); err == nil || !strings.Contains(err.Error(), "blank") {
		t.Fatalf("expected blank target error, got %v", err)
	}

	// 5. LoadVisemes error propagates wrapped as *TimelineFieldError.
	sentinel := errors.New("decode failed")
	_, err = cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		LoadVisemes: func(string) (sound.VisemeTrack, error) {
			return sound.VisemeTrack{}, sentinel
		},
	})
	var fe *cutscene.TimelineFieldError
	if !errors.As(err, &fe) || !errors.Is(err, sentinel) {
		t.Fatalf("LoadVisemes error = %v, want *TimelineFieldError wrapping sentinel", err)
	}

	// 6. Overlapping voice clips on same target (later clip wins) and different targets (both fire independently).
	sibTrack := sound.AnalyzeVisemes(pcm[sr:sr*3/2], sr, 1, 60)
	const overlapYAML = `version: 2
kind: timeline
length: 1s
tracks:
  - kind: sound
    clips:
      - start: 0s
        duration: 600ms
        target: hero
        source: audio/vowel.wav
      - start: 100ms
        duration: 600ms
        target: ally
        source: audio/vowel.wav
      - start: 200ms
        duration: 600ms
        target: hero
        source: audio/sib.wav
`
	oc, err := cutscene.Parse([]byte(overlapYAML))
	if err != nil {
		t.Fatal(err)
	}
	gotByTarget := map[string]sound.Viseme{}
	op, err := cutscene.NewTimelinePlayer(oc, cutscene.TimelineTarget{
		VisemeTracks: map[string]sound.VisemeTrack{
			"audio/vowel.wav": vowelTrack,
			"audio/sib.wav":   sibTrack,
		},
		OnVisemes: func(target string, w sound.VisemeWeights) {
			gotByTarget[target] = w.Dominant
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	op.Seek(400 * time.Millisecond)
	if gotByTarget["hero"] != sound.VisemeSS {
		t.Fatalf("overlapping hero viseme at 400ms = %s, want SS (later clip)", gotByTarget["hero"])
	}
	if gotByTarget["ally"] != sound.VisemeAA {
		t.Fatalf("concurrent ally viseme at 400ms = %s, want aa", gotByTarget["ally"])
	}
}

package assetcheck_test

import (
	"os"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

const testCutsceneScene = `version: 2
layers:
  - name: world
    objects:
      - id: door
      - id: knight
      - id: slime_01
`

const testCutsceneL10nEn = `# yaml-language-server: $schema=https://nsgo.games/schemas/l10n.v1.json
version: 1
locale: en
strings:
  intro.knight.01: Another floor. Another locked door.
  intro.knight.02: The lever has to be down here somewhere.
`

const testCutsceneValid = `# yaml-language-server: $schema=https://nsgo.games/schemas/cutscene.v2.json
version: 2
kind: timeline
scene: scenes/level_01.scene.yaml
length: 12s
tracks:
  - kind: camera
    clips:
      - start: 0s
        duration: 1.6s
        action: hold
        target: door
  - kind: actor
    target: knight
    clips:
      - start: 1s
        duration: 2.4s
        action: walk
        fromX: 60
        toX: 220
  - kind: dialogue
    clips:
      - start: 3.6s
        duration: 2.4s
        line: intro.knight.01
  - kind: sound
    clips:
      - start: 200ms
        duration: 600ms
        source: audio/door_slam.wav
  - kind: music
    clips:
      - start: 2s
        duration: 10s
        source: audio/cellar_theme.ogg
        fadeIn: 2s
`

func TestCheckCutsceneValid(t *testing.T) {
	fsys := fstest.MapFS{
		"nsgo.yaml":                            {Data: []byte("name: test\n")},
		"scenes/level_01.scene.yaml":           {Data: []byte(testCutsceneScene)},
		"loc/en.yaml":                          {Data: []byte(testCutsceneL10nEn)},
		"audio/door_slam.wav":                  {Data: []byte("wav")},
		"audio/cellar_theme.ogg":               {Data: []byte("ogg")},
		"cutscenes/floor1_intro.cutscene.yaml": {Data: []byte(testCutsceneValid)},
	}
	rep, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.OK() {
		t.Fatalf("unexpected problems: %v", rep.Problems)
	}
	if rep.Cutscenes != 1 {
		t.Fatalf("Cutscenes = %d, want 1", rep.Cutscenes)
	}
}

func TestCheckCutsceneReportsMissingObjectsLinesAndAudioWithFileAndLine(t *testing.T) {
	const broken = `version: 2
kind: timeline
scene: scenes/level_01.scene.yaml
length: 12s
tracks:
  - kind: camera
    clips:
      - start: 0s
        duration: 1.6s
        action: hold
        target: missing_door
  - kind: actor
    target: ghost_knight
    clips:
      - start: 1s
        duration: 2s
        action: walk
        toX: 100
  - kind: dialogue
    clips:
      - start: 3s
        duration: 2s
        line: intro.knight.99
  - kind: sound
    clips:
      - start: 200ms
        duration: 500ms
        source: audio/missing_sfx.wav
  - kind: music
    clips:
      - start: 2s
        duration: 5s
        source: audio/missing_bgm.ogg
`
	fsys := fstest.MapFS{
		"nsgo.yaml":                      {Data: []byte("name: test\n")},
		"scenes/level_01.scene.yaml":     {Data: []byte(testCutsceneScene)},
		"loc/en.yaml":                    {Data: []byte(testCutsceneL10nEn)},
		"cutscenes/broken.cutscene.yaml": {Data: []byte(broken)},
	}
	rep, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range rep.Problems {
		got = append(got, p.String())
	}
	want := []string{
		`cutscenes/broken.cutscene.yaml:11: cutscene camera target "missing_door": scene "scenes/level_01.scene.yaml" has no object "missing_door"`,
		`cutscenes/broken.cutscene.yaml:13: cutscene actor target "ghost_knight": scene "scenes/level_01.scene.yaml" has no object "ghost_knight"`,
		`cutscenes/broken.cutscene.yaml:23: dialogue line "intro.knight.99": not found in localization tables`,
		`cutscenes/broken.cutscene.yaml:28: cutscene audio "audio/missing_sfx.wav": not found`,
		`cutscenes/broken.cutscene.yaml:33: cutscene audio "audio/missing_bgm.ogg": not found`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("problems:\n%v\nwant:\n%v", got, want)
	}
}

const testCutsceneScene3D = `version: 4
layers:
  - name: world
    objects:
      - id: hero
        posZ: 6
        mesh: capsule
      - id: boss_cam
        "y": 5
        posZ: -8
        camera:
          projection: perspective
          fov: 40
      - id: cam_path
        path3d:
          points:
            - p: [-6, 3, 6]
            - p: [6, 3, 6]
      - id: hero_path
        path3d:
          points:
            - p: [0, 0, 0]
            - p: [4, 0, 0]
`

func TestCheckCutscene3DValidAndDimensionChecks(t *testing.T) {
	const valid3D = `# yaml-language-server: $schema=https://nsgo.games/schemas/cutscene.v2.json
version: 2
kind: timeline
scene: scenes/keep.scene.yaml
length: 6s
blendOut: 1s
tracks:
  - kind: camera
    clips:
      - id: c1
        start: 0s
        duration: 2s
        action: shot
        pos: [0, 4, 10]
        target: hero
      - id: c2
        start: 2s
        duration: 2s
        action: dolly
        path: cam_path
        target: hero
      - id: c3
        start: 4s
        duration: 2s
        action: useCamera
        target: boss_cam
  - kind: actor
    target: hero
    clips:
      - id: a1
        start: 0s
        duration: 4s
        action: move3d
        path: hero_path
        state: walk
        crossfade: 150ms
      - id: a2
        start: 4s
        duration: 2s
        action: state
        state: idle
`
	fsysValid := fstest.MapFS{
		"nsgo.yaml":                       {Data: []byte("name: test\n")},
		"scenes/keep.scene.yaml":          {Data: []byte(testCutsceneScene3D)},
		"cutscenes/intro3d.cutscene.yaml": {Data: []byte(valid3D)},
	}
	rep, err := assetcheck.Check(fsysValid)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.OK() {
		t.Fatalf("valid 3D cutscene reported problems: %v", rep.Problems)
	}

	// 2D-only actions in a 3D scene must be refused, naming the clip.
	const twoDIn3D = `version: 2
kind: timeline
scene: scenes/keep.scene.yaml
length: 4s
tracks:
  - kind: camera
    clips:
      - id: bad_hold
        start: 0s
        duration: 2s
        action: hold
        target: hero
  - kind: actor
    target: hero
    clips:
      - id: bad_walk
        start: 0s
        duration: 2s
        action: walk
        toX: 100
`
	// 3D-only actions in a version 2 (2D) scene must be refused, naming the clip.
	const threeDIn2D = `version: 2
kind: timeline
scene: scenes/level_01.scene.yaml
length: 4s
tracks:
  - kind: camera
    clips:
      - id: bad_shot
        start: 0s
        duration: 2s
        action: shot
        pos: [0, 3, 8]
        target: knight
`
	// useCamera on a non-camera object and dolly on a non-Path3D object must be refused.
	const badTargets3D = `version: 2
kind: timeline
scene: scenes/keep.scene.yaml
length: 4s
tracks:
  - kind: camera
    clips:
      - id: not_a_cam
        start: 0s
        duration: 2s
        action: useCamera
        target: hero
      - id: not_a_path
        start: 2s
        duration: 2s
        action: dolly
        path: hero
`
	fsysBad := fstest.MapFS{
		"nsgo.yaml":                             {Data: []byte("name: test\n")},
		"scenes/keep.scene.yaml":                {Data: []byte(testCutsceneScene3D)},
		"scenes/level_01.scene.yaml":            {Data: []byte(testCutsceneScene)},
		"cutscenes/two_d_in_3d.cutscene.yaml":   {Data: []byte(twoDIn3D)},
		"cutscenes/three_d_in_2d.cutscene.yaml": {Data: []byte(threeDIn2D)},
		"cutscenes/bad_targets.cutscene.yaml":   {Data: []byte(badTargets3D)},
	}
	repBad, err := assetcheck.Check(fsysBad)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range repBad.Problems {
		got = append(got, p.String())
	}
	want := []string{
		`cutscenes/bad_targets.cutscene.yaml:12: cutscene clip "not_a_cam": useCamera target "hero" in scene "scenes/keep.scene.yaml" is not a 3D camera object`,
		`cutscenes/bad_targets.cutscene.yaml:17: cutscene clip "not_a_path": path "hero" in scene "scenes/keep.scene.yaml" is not a Path3D object`,
		`cutscenes/three_d_in_2d.cutscene.yaml:11: cutscene clip "bad_shot": 3D action "shot" requires a version 4+ 3D scene, but "scenes/level_01.scene.yaml" is version 2`,
		`cutscenes/two_d_in_3d.cutscene.yaml:11: cutscene clip "bad_hold": 2D action "hold" cannot run in 3D scene "scenes/keep.scene.yaml"`,
		`cutscenes/two_d_in_3d.cutscene.yaml:19: cutscene clip "bad_walk": 2D action "walk" cannot run in 3D scene "scenes/keep.scene.yaml"`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("problems:\n%v\nwant:\n%v", got, want)
	}
}

func TestCheckCutsceneExtendedTracksAndCycles(t *testing.T) {
	const animOK = `type: animation
version: 1
length: 1
tracks:
  - property: x
    keys:
      - {time: 0, value: 0}
      - {time: 1, value: 100}
`
	const partOK = `version: 1
rate: 10
lifetimeMin: 1s
lifetimeMax: 1s
`
	const childOK = `version: 2
kind: timeline
scene: scenes/level_01.scene.yaml
length: 2s
tracks:
  - kind: signal
    markers:
      - at: 1s
        name: sub_done
`
	const mainOK = `version: 2
kind: timeline
scene: scenes/level_01.scene.yaml
length: 6s
tracks:
  - kind: signal
    markers:
      - at: 1s
        name: gate_open
        args:
          open: true
        onSkip: fire
  - kind: activation
    target: door
    clips:
      - start: 0s
        duration: 3s
  - kind: animation
    target: knight
    clips:
      - start: 1s
        duration: 2s
        animation: anims/wave.anim.yaml
        easeIn: 200ms
        easeOut: 200ms
  - kind: control
    target: door
    clips:
      - start: 0s
        duration: 2s
        cutscene: cutscenes/child.cutscene.yaml
      - start: 2s
        duration: 2s
        particles: particles/sparks.particles.yaml
`
	fsys := fstest.MapFS{
		"nsgo.yaml":                       {Data: []byte("name: test\n")},
		"scenes/level_01.scene.yaml":      {Data: []byte(testCutsceneScene)},
		"anims/wave.anim.yaml":            {Data: []byte(animOK)},
		"particles/sparks.particles.yaml": {Data: []byte(partOK)},
		"cutscenes/child.cutscene.yaml":   {Data: []byte(childOK)},
		"cutscenes/main.cutscene.yaml":    {Data: []byte(mainOK)},
	}
	rep, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.OK() {
		t.Fatalf("unexpected problems for valid extended cutscene: %v", rep.Problems)
	}

	// Broken targets, missing files, and cycle detection.
	const brokenExt = `version: 2
kind: timeline
scene: scenes/level_01.scene.yaml
length: 6s
tracks:
  - kind: activation
    target: missing_door
    clips:
      - start: 0s
        duration: 2s
  - kind: animation
    target: missing_knight
    clips:
      - start: 0s
        duration: 2s
        animation: anims/missing.anim.yaml
  - kind: control
    clips:
      - start: 0s
        duration: 2s
        cutscene: cutscenes/cycle_a.cutscene.yaml
      - start: 2s
        duration: 2s
        particles: particles/missing.particles.yaml
`
	const cycleA = `version: 2
kind: timeline
length: 2s
tracks:
  - kind: control
    clips:
      - start: 0s
        duration: 1s
        cutscene: cutscenes/cycle_b.cutscene.yaml
`
	const cycleB = `version: 2
kind: timeline
length: 2s
tracks:
  - kind: control
    clips:
      - start: 0s
        duration: 1s
        cutscene: cutscenes/cycle_a.cutscene.yaml
`
	brokenFS := fstest.MapFS{
		"nsgo.yaml":                       {Data: []byte("name: test\n")},
		"scenes/level_01.scene.yaml":      {Data: []byte(testCutsceneScene)},
		"cutscenes/broken.cutscene.yaml":  {Data: []byte(brokenExt)},
		"cutscenes/cycle_a.cutscene.yaml": {Data: []byte(cycleA)},
		"cutscenes/cycle_b.cutscene.yaml": {Data: []byte(cycleB)},
	}
	rep2, err := assetcheck.Check(brokenFS)
	if err != nil {
		t.Fatal(err)
	}
	var probs []string
	for _, p := range rep2.Problems {
		probs = append(probs, p.String())
	}
	for _, wantSub := range []string{
		`cutscene activation target "missing_door"`,
		`cutscene animation target "missing_knight"`,
		`cutscene animation "anims/missing.anim.yaml": not found`,
		`cutscene particles "particles/missing.particles.yaml": not found`,
		`nested cutscene cycle detected`,
	} {
		found := false
		for _, pr := range probs {
			if len(pr) >= len(wantSub) && containsSub(pr, wantSub) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("missing expected problem containing %q in:\n%v", wantSub, probs)
		}
	}
}

func TestCheckCutsceneDiamondDAGAndPathTraversal(t *testing.T) {
	// Valid diamond DAG at MaxNestingDepth with branching factor 4 (4^8 = 65536 paths if unmemoized).
	dagFS := fstest.MapFS{
		"nsgo.yaml": {Data: []byte("name: test\n")},
	}
	for level := range cutscene.MaxNestingDepth {
		next := "cutscenes/lvl_" + string(rune('0'+level+1)) + ".cutscene.yaml"
		dagFS["cutscenes/lvl_"+string(rune('0'+level))+".cutscene.yaml"] = &fstest.MapFile{
			Data: []byte("version: 2\nkind: timeline\nlength: 5s\ntracks:\n  - kind: control\n    clips:\n" +
				"      - start: 0s\n        duration: 1s\n        cutscene: " + next + "\n" +
				"      - start: 1s\n        duration: 1s\n        cutscene: " + next + "\n" +
				"      - start: 2s\n        duration: 1s\n        cutscene: " + next + "\n" +
				"      - start: 3s\n        duration: 1s\n        cutscene: " + next + "\n"),
		}
	}
	dagFS["cutscenes/lvl_"+string(rune('0'+cutscene.MaxNestingDepth))+".cutscene.yaml"] = &fstest.MapFile{
		Data: []byte("version: 2\nkind: timeline\nlength: 1s\n"),
	}
	rep, err := assetcheck.Check(dagFS)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.OK() {
		t.Fatalf("valid diamond DAG at depth %d reported problems: %v", cutscene.MaxNestingDepth, rep.Problems)
	}

	// Exceeding depth by 1 on the diamond DAG must still be caught.
	dagFS["cutscenes/lvl_"+string(rune('0'+cutscene.MaxNestingDepth))+".cutscene.yaml"] = &fstest.MapFile{
		Data: []byte("version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: control\n    clips:\n      - start: 0s\n        duration: 1s\n        cutscene: cutscenes/leaf.cutscene.yaml\n"),
	}
	dagFS["cutscenes/leaf.cutscene.yaml"] = &fstest.MapFile{
		Data: []byte("version: 2\nkind: timeline\nlength: 1s\n"),
	}
	repOver, err := assetcheck.Check(dagFS)
	if err != nil {
		t.Fatal(err)
	}
	foundDepth := false
	for _, pr := range repOver.Problems {
		if containsSub(pr.String(), "exceeds maximum nesting depth") {
			foundDepth = true
			break
		}
	}
	if !foundDepth {
		t.Fatalf("expected max nesting depth error on depth-%d diamond DAG, got %v", cutscene.MaxNestingDepth+1, repOver.Problems)
	}

	// Path traversal in nested cutscene, animation and particles must be reported.
	travFS := fstest.MapFS{
		"nsgo.yaml": {Data: []byte("name: test\n")},
		"cutscenes/trav.cutscene.yaml": {Data: []byte(`version: 2
kind: timeline
length: 4s
tracks:
  - kind: animation
    target: knight
    clips:
      - start: 0s
        duration: 1s
        animation: ../escape.anim.yaml
  - kind: control
    clips:
      - start: 1s
        duration: 1s
        cutscene: ../escape.cutscene.yaml
      - start: 2s
        duration: 1s
        particles: ../escape.particles.yaml
`)},
	}
	repTrav, err := assetcheck.Check(travFS)
	if err != nil {
		t.Fatal(err)
	}
	if len(repTrav.Problems) < 3 {
		t.Fatalf("expected path traversal problems for animation, cutscene and particles, got %v", repTrav.Problems)
	}
}

func containsSub(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

const testIKScene = `version: 4
layers:
  - name: world
    objects:
      - id: pelvis
        "y": 1
        mesh: box
        children:
          - id: hip
            mesh: box
            children:
              - id: knee
                "y": -0.5
                mesh: box
                children:
                  - id: ankle
                    "y": -0.5
                    mesh: box
      - id: body
        "y": 1
        scaleX: 3
        mesh: box
        children:
          - id: wide_hip
            scaleX: 2
            mesh: box
            children:
              - id: wide_knee
                "y": -0.5
                mesh: box
                children:
                  - id: wide_ankle
                    "y": -0.5
                    mesh: box
      - id: pedal
        posZ: 0.4
        mesh: sphere
`

func TestCheckCutsceneIKTracks(t *testing.T) {
	const valid = `version: 2
kind: timeline
scene: scenes/rig.scene.yaml
length: 2s
tracks:
  - kind: ik
    upper: hip
    lower: knee
    end: ankle
    clips:
      - {start: 0s, duration: 1s, target: pedal, pole: [0, 0.5, 2]}
      - {start: 1s, duration: 1s, targetPos: [0, 0.2, 0.3], poleTarget: pedal}
`
	const broken = `version: 2
kind: timeline
scene: scenes/rig.scene.yaml
length: 2s
tracks:
  - kind: ik
    upper: hip
    lower: shin
    end: ankle
    clips:
      - {start: 0s, duration: 1s, target: gone, pole: [0, 0.5, 2]}
  - kind: ik
    upper: pelvis
    lower: knee
    end: ankle
    clips:
      - {id: self, start: 0s, duration: 1s, target: knee, pole: [0, 0.5, 2]}
  - kind: ik
    upper: hip
    lower: knee
    end: ankle
    clips:
      - {id: own, start: 0s, duration: 1s, target: ankle, pole: [0, 0.5, 2]}
  - kind: ik
    upper: hip
    lower: knee
    end: ankle
    clips:
      - {id: lost, start: 0s, duration: 1s, target: pedal, poleTarget: nowhere}
      - {id: bent, start: 1s, duration: 1s, target: pedal, poleTarget: knee}
`
	const in2D = `version: 2
kind: timeline
scene: scenes/level_01.scene.yaml
length: 1s
tracks:
  - kind: ik
    upper: door
    lower: knight
    end: slime_01
`
	const badClip = `version: 2
kind: timeline
scene: scenes/rig.scene.yaml
length: 1s
tracks:
  - kind: ik
    upper: hip
    lower: knee
    end: ankle
    clips:
      - {start: 0s, duration: 1s, target: pedal}
`
	// A non-uniformly scaled ancestor (body) is fine; a non-uniformly scaled upper (wide_hip) is not.
	const scaled = `version: 2
kind: timeline
scene: scenes/rig.scene.yaml
length: 1s
tracks:
  - kind: ik
    upper: wide_hip
    lower: wide_knee
    end: wide_ankle
    clips:
      - {start: 0s, duration: 1s, target: pedal, pole: [0, 0.5, 2]}
`
	fsys := fstest.MapFS{
		"cutscenes/scaled.cutscene.yaml":   {Data: []byte(scaled)},
		"nsgo.yaml":                        {Data: []byte("name: test\n")},
		"scenes/rig.scene.yaml":            {Data: []byte(testIKScene)},
		"scenes/level_01.scene.yaml":       {Data: []byte(testCutsceneScene)},
		"cutscenes/valid.cutscene.yaml":    {Data: []byte(valid)},
		"cutscenes/broken.cutscene.yaml":   {Data: []byte(broken)},
		"cutscenes/in_2d.cutscene.yaml":    {Data: []byte(in2D)},
		"cutscenes/bad_clip.cutscene.yaml": {Data: []byte(badClip)},
	}
	rep, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range rep.Problems {
		got = append(got, p.String())
	}
	want := []string{
		`cutscenes/bad_clip.cutscene.yaml:11: tracks[0].clips[0].pole: cutscene: track 0 clip 0 (ik): requires pole or poleTarget`,
		`cutscenes/broken.cutscene.yaml:8: cutscene ik lower "shin": scene "scenes/rig.scene.yaml" has no object "shin"`,
		`cutscenes/broken.cutscene.yaml:11: cutscene ik target "gone": scene "scenes/rig.scene.yaml" has no object "gone"`,
		`cutscenes/broken.cutscene.yaml:14: cutscene ik lower "knee": in scene "scenes/rig.scene.yaml" it is not a child of upper "pelvis"`,
		`cutscenes/broken.cutscene.yaml:23: cutscene clip "own": ik target "ankle" is part of the chain it poses (at or below upper "hip")`,
		`cutscenes/broken.cutscene.yaml:29: cutscene ik poleTarget "nowhere": scene "scenes/rig.scene.yaml" has no object "nowhere"`,
		`cutscenes/broken.cutscene.yaml:30: cutscene clip "bent": ik poleTarget "knee" is part of the chain it poses (at or below upper "hip")`,
		`cutscenes/in_2d.cutscene.yaml:6: cutscene ik track: ik tracks require a version 4+ 3D scene, but "scenes/level_01.scene.yaml" is version 2`,
		`cutscenes/scaled.cutscene.yaml:7: cutscene ik upper "wide_hip": in scene "scenes/rig.scene.yaml" it has non-uniform scale [2, 1, 1]; an ik chain's upper joint must scale every axis alike`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("problems:\n%v\nwant:\n%v", got, want)
	}
}

func TestCheckCutsceneSplineIKTracks(t *testing.T) {
	const scene = `version: 4
layers:
  - name: world
    objects:
      - id: tail_curve
        path3d:
          points:
            - {p: [0, 0, 0]}
            - {p: [0, 2, 0]}
      - id: t0
        mesh: sphere
        children:
          - id: t1
            "y": 0.4
            scaleY: 2
            mesh: sphere
            children:
              - id: t2
                "y": 0.4
                scaleZ: 3
                mesh: sphere
`
	const valid = `version: 2
kind: timeline
scene: scenes/tail.scene.yaml
length: 1s
tracks:
  - kind: splineik
    chain: [t0, t1]
    clips:
      - {start: 0s, duration: 1s, path: tail_curve, toDistance: 1}
`
	const broken = `version: 2
kind: timeline
scene: scenes/tail.scene.yaml
length: 1s
tracks:
  - kind: splineik
    chain: [t0, gone, t2]
    clips:
      - {id: lost, start: 0s, duration: 1s, path: nowhere}
  - kind: splineik
    chain: [t0, t2]
    clips:
      - {id: flat, start: 0s, duration: 1s, path: t1}
  - kind: splineik
    chain: [t0, t1, t2]
    clips:
      - {start: 0s, duration: 1s, path: tail_curve}
`
	const in2D = `version: 2
kind: timeline
scene: scenes/level_01.scene.yaml
length: 1s
tracks:
  - kind: splineik
    chain: [door, knight]
`
	fsys := fstest.MapFS{
		"nsgo.yaml":                      {Data: []byte("name: test\n")},
		"scenes/tail.scene.yaml":         {Data: []byte(scene)},
		"scenes/level_01.scene.yaml":     {Data: []byte(testCutsceneScene)},
		"cutscenes/valid.cutscene.yaml":  {Data: []byte(valid)},
		"cutscenes/broken.cutscene.yaml": {Data: []byte(broken)},
		"cutscenes/in_2d.cutscene.yaml":  {Data: []byte(in2D)},
	}
	rep, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range rep.Problems {
		got = append(got, p.String())
	}
	want := []string{
		`cutscenes/broken.cutscene.yaml:7: cutscene splineik chain[1] "gone": scene "scenes/tail.scene.yaml" has no object "gone"`,
		`cutscenes/broken.cutscene.yaml:9: cutscene clip "lost": path "nowhere": scene "scenes/tail.scene.yaml" has no object "nowhere"`,
		`cutscenes/broken.cutscene.yaml:11: cutscene splineik chain[1] "t2": in scene "scenes/tail.scene.yaml" it is not a child of chain[0] "t0"`,
		`cutscenes/broken.cutscene.yaml:13: cutscene clip "flat": path "t1" in scene "scenes/tail.scene.yaml" is not a Path3D object`,
		`cutscenes/broken.cutscene.yaml:15: cutscene splineik chain[1] "t1": in scene "scenes/tail.scene.yaml" it has non-uniform scale [1, 2, 1]; every splineik joint but the tip must scale every axis alike`,
		`cutscenes/in_2d.cutscene.yaml:6: cutscene splineik track: splineik tracks require a version 4+ 3D scene, but "scenes/level_01.scene.yaml" is version 2`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("problems:\n%v\nwant:\n%v", got, want)
	}
}

const testChainScene = `version: 4
layers:
  - name: world
    objects:
      - id: base
        mesh: box
        children:
          - id: seg1
            mesh: box
            children:
              - id: seg2
                x: 0.4
                mesh: box
                children:
                  - id: seg3
                    x: 0.4
                    scaleZ: 3
                    mesh: box
                    children:
                      - id: tip
                        x: 0.4
                        mesh: sphere
      - id: wide1
        mesh: box
        children:
          - id: wide2
            x: 0.4
            scaleY: 2
            mesh: box
            children:
              - id: wide3
                x: 0.4
                mesh: box
                children:
                  - id: wide_tip
                    x: 0.4
                    mesh: sphere
      - id: toy
        x: 1
        mesh: sphere
`

func TestCheckCutsceneIKChains(t *testing.T) {
	// seg3 scales unevenly but is the last joint the track turns, so the valid chain may include it.
	const valid = `version: 2
kind: timeline
scene: scenes/tail.scene.yaml
length: 1s
tracks:
  - kind: ik
    chain: [base, seg1, seg2, seg3, tip]
    clips:
      - {start: 0s, duration: 1s, target: toy}
`
	const broken = `version: 2
kind: timeline
scene: scenes/tail.scene.yaml
length: 1s
tracks:
  - kind: ik
    chain: [base, seg1, gone, tip]
    clips:
      - {start: 0s, duration: 1s, target: toy}
  - kind: ik
    chain: [base, seg2, seg3]
    clips:
      - {start: 0s, duration: 1s, target: nowhere}
  - kind: ik
    chain: [seg1, seg2, seg3]
    clips:
      - {id: own, start: 0s, duration: 1s, target: tip}
  - kind: ik
    chain: [wide1, wide2, wide3, wide_tip]
    clips:
      - {start: 0s, duration: 1s, target: toy}
`
	fsys := fstest.MapFS{
		"nsgo.yaml":                      {Data: []byte("name: test\n")},
		"scenes/tail.scene.yaml":         {Data: []byte(testChainScene)},
		"cutscenes/valid.cutscene.yaml":  {Data: []byte(valid)},
		"cutscenes/broken.cutscene.yaml": {Data: []byte(broken)},
	}
	rep, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range rep.Problems {
		got = append(got, p.String())
	}
	want := []string{
		`cutscenes/broken.cutscene.yaml:7: cutscene ik chain[2] "gone": scene "scenes/tail.scene.yaml" has no object "gone"`,
		`cutscenes/broken.cutscene.yaml:11: cutscene ik chain[1] "seg2": in scene "scenes/tail.scene.yaml" it is not a child of chain[0] "base"`,
		`cutscenes/broken.cutscene.yaml:13: cutscene ik target "nowhere": scene "scenes/tail.scene.yaml" has no object "nowhere"`,
		`cutscenes/broken.cutscene.yaml:17: cutscene clip "own": ik target "tip" is part of the chain it poses (at or below root "seg1")`,
		`cutscenes/broken.cutscene.yaml:19: cutscene ik chain[1] "wide2": in scene "scenes/tail.scene.yaml" it has non-uniform scale [1, 2, 1]; every ik chain joint but the last two must scale every axis alike`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("problems:\n%v\nwant:\n%v", got, want)
	}
}

func TestCheckCutsceneAnimationClipOffsetPastLength(t *testing.T) {
	const anim = `type: animation
version: 1
length: 1
tracks:
  - property: x
    keys:
      - {time: 0, value: 0}
      - {time: 1, value: 100}
`
	const cs = `version: 2
kind: timeline
scene: scenes/level_01.scene.yaml
length: 4s
tracks:
  - kind: animation
    target: knight
    clips:
      - start: 0s
        duration: 2s
        animation: anims/wave.anim.yaml
        clipOffset: 1s
      - start: 2s
        duration: 2s
        animation: anims/wave.anim.yaml
        clipOffset: 1500ms
`
	fsys := fstest.MapFS{
		"nsgo.yaml":                    {Data: []byte("name: test\n")},
		"scenes/level_01.scene.yaml":   {Data: []byte(testCutsceneScene)},
		"anims/wave.anim.yaml":         {Data: []byte(anim)},
		"cutscenes/main.cutscene.yaml": {Data: []byte(cs)},
	}
	rep, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range rep.Problems {
		got = append(got, p.String())
	}
	want := []string{`cutscenes/main.cutscene.yaml:16: cutscene animation "anims/wave.anim.yaml": clipOffset 1.5s exceeds animation length 1s`}
	if !slices.Equal(got, want) {
		t.Fatalf("problems:\n%v\nwant:\n%v", got, want)
	}
}

func TestCheckCutscenePathOrient(t *testing.T) {
	const scene3D = `version: 4
name: Flight
layers:
  - name: world
    objects:
      - id: flight
        path3d:
          points:
            - {p: [0, 0, 0], out: [1, 1, 0]}
            - {p: [4, 2, 0], in: [-1, 0, 0], tilt: 30}
      - id: glider
        mesh: box
`
	const validCS = `version: 2
kind: timeline
scene: scenes/flight.scene.yaml
length: 2s
tracks:
  - kind: actor
    target: glider
    clips:
      - {start: 0s, duration: 2s, action: move3d, path: flight, orient: tangent}
  - kind: camera
    clips:
      - {start: 0s, duration: 2s, action: dolly, path: flight, orient: tangent}
`
	rep, err := assetcheck.Check(fstest.MapFS{
		"nsgo.yaml":                      {Data: []byte("name: test\n")},
		"scenes/flight.scene.yaml":       {Data: []byte(scene3D)},
		"cutscenes/flight.cutscene.yaml": {Data: []byte(validCS)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.OK() {
		t.Fatalf("unexpected problems for valid orient cutscene: %v", rep.Problems)
	}

	const invalidCS = `version: 2
kind: timeline
scene: scenes/flight.scene.yaml
length: 2s
tracks:
  - kind: camera
    clips:
      - start: 0s
        duration: 2s
        action: dolly
        path: flight
        orient: yaw
`
	repBad, err := assetcheck.Check(fstest.MapFS{
		"nsgo.yaml":                   {Data: []byte("name: test\n")},
		"scenes/flight.scene.yaml":    {Data: []byte(scene3D)},
		"cutscenes/bad.cutscene.yaml": {Data: []byte(invalidCS)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if repBad.OK() {
		t.Fatal("assetcheck accepted invalid dolly orient: yaw")
	}
	if got := repBad.Problems[0].String(); !strings.Contains(got, "cutscenes/bad.cutscene.yaml:12:") || !strings.Contains(got, "orient") {
		t.Fatalf("unexpected problem: %s", got)
	}
}

func TestCheckCutsceneParentTracks(t *testing.T) {
	const scene3D = `version: 4
layers:
  - name: world
    objects:
      - id: table
        mesh: box
      - id: cup
        mesh: cylinder
        children:
          - id: lid
            mesh: box
      - id: hand
        mesh: sphere
      - id: hand_b
        mesh: sphere
`
	const scene2D = `version: 2
layers:
  - name: world
    objects:
      - id: cup
      - id: hand
`
	const valid = `version: 2
kind: timeline
scene: scenes/pickup.scene.yaml
length: 3s
tracks:
  - kind: parent
    target: cup
    clips:
      - {id: held, start: 1s, duration: 1s, parent: hand, hold: true}
      - {id: pass, start: 2s, duration: 1s, parent: hand_b, keepWorld: false, pos: [0, 0.1, 0]}
`
	const broken = `version: 2
kind: timeline
scene: scenes/pickup.scene.yaml
length: 2s
tracks:
  - kind: parent
    target: missing_cup
    clips:
      - {id: c0, start: 0s, duration: 1s, parent: hand}
  - kind: parent
    target: cup
    clips:
      - {id: missing_p, start: 0s, duration: 1s, parent: ghost}
      - {id: self_p, start: 1s, duration: 500ms, parent: cup}
      - {id: desc_p, start: 1.5s, duration: 500ms, parent: lid}
  - kind: parent
    target: hand
    clips:
      - {id: a_to_b, start: 0s, duration: 1s, parent: hand_b}
  - kind: parent
    target: hand_b
    clips:
      - {id: b_to_a, start: 0s, duration: 1s, parent: hand}
`
	const in2D = `version: 2
kind: timeline
scene: scenes/level_01.scene.yaml
length: 1s
tracks:
  - kind: parent
    target: cup
    clips:
      - {start: 0s, duration: 1s, parent: hand}
`
	const badClip = `version: 2
kind: timeline
scene: scenes/pickup.scene.yaml
length: 1s
tracks:
  - kind: parent
    target: cup
    clips:
      - {start: 0s, duration: 1s, parent: hand, pos: [0, 1, 0]}
`
	fsys := fstest.MapFS{
		"nsgo.yaml":                        {Data: []byte("name: test\n")},
		"scenes/pickup.scene.yaml":         {Data: []byte(scene3D)},
		"scenes/level_01.scene.yaml":       {Data: []byte(scene2D)},
		"cutscenes/valid.cutscene.yaml":    {Data: []byte(valid)},
		"cutscenes/broken.cutscene.yaml":   {Data: []byte(broken)},
		"cutscenes/in_2d.cutscene.yaml":    {Data: []byte(in2D)},
		"cutscenes/bad_clip.cutscene.yaml": {Data: []byte(badClip)},
	}
	rep, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range rep.Problems {
		got = append(got, p.String())
	}
	want := []string{
		`cutscenes/bad_clip.cutscene.yaml:9: tracks[0].clips[0].pos: cutscene: track 0 clip 0 (parent): pos is only valid with keepWorld: false`,
		`cutscenes/broken.cutscene.yaml:7: cutscene parent target "missing_cup": scene "scenes/pickup.scene.yaml" has no object "missing_cup"`,
		`cutscenes/broken.cutscene.yaml:13: cutscene clip "missing_p": parent "ghost": scene "scenes/pickup.scene.yaml" has no object "ghost"`,
		`cutscenes/broken.cutscene.yaml:14: cutscene clip "self_p": parent "cup" is target "cup" or a descendant of it (cycle)`,
		`cutscenes/broken.cutscene.yaml:15: cutscene clip "desc_p": parent "lid" is target "cup" or a descendant of it (cycle)`,
		`cutscenes/broken.cutscene.yaml:23: cutscene clip "b_to_a": parent "hand" forms a cycle with target "hand_b"`,
		`cutscenes/in_2d.cutscene.yaml:6: cutscene parent track: parent tracks require a version 4+ 3D scene, but "scenes/level_01.scene.yaml" is version 2`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("problems:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestCheckCutsceneCopyTracks(t *testing.T) {
	const scene3D = `version: 4
layers:
  - name: world
    objects:
      - id: cart
        mesh: box
        y: 0.5
      - id: lamp
        mesh: sphere
        x: 3
        y: 2
        children:
          - id: shade
            mesh: box
`
	const scene2D = `version: 4
layers:
  - name: world
    objects:
      - id: cart
        x: 1
      - id: lamp
        x: 2
`
	const sceneV3 = `version: 3
layers:
  - name: world
    objects:
      - id: cart
        x: 1
      - id: lamp
        x: 2
`
	const valid = `version: 2
kind: timeline
scene: scenes/cart.scene.yaml
length: 4s
tracks:
  - id: lamp_rides_cart
    kind: copy
    target: lamp
    clips:
      - id: ride
        start: 1s
        duration: 3s
        target: cart
        location: xyz
        rotation: y
        offset: [0, 1.5, 0]
        easeIn: 500ms
`
	const broken = `version: 2
kind: timeline
scene: scenes/cart.scene.yaml
length: 4s
tracks:
  - kind: copy
    target: missing_obj
    clips:
      - {start: 0s, duration: 1s, target: cart, location: x}
  - kind: copy
    target: lamp
    clips:
      - {start: 0s, duration: 1s, target: missing_src, location: x}
  - kind: copy
    target: lamp
    clips:
      - {id: desc, start: 0s, duration: 1s, target: shade, location: x}
`
	const on2D = `version: 2
kind: timeline
scene: scenes/flat.scene.yaml
length: 1s
tracks:
  - kind: copy
    target: lamp
    clips:
      - {start: 0s, duration: 1s, target: cart, location: x}
`
	const onV3 = `version: 2
kind: timeline
scene: scenes/old.scene.yaml
length: 1s
tracks:
  - kind: copy
    target: lamp
    clips:
      - {start: 0s, duration: 1s, target: cart, location: x}
`
	fsys := fstest.MapFS{
		"nsgo.yaml":                      {Data: []byte("name: test\n")},
		"scenes/cart.scene.yaml":         {Data: []byte(scene3D)},
		"scenes/flat.scene.yaml":         {Data: []byte(scene2D)},
		"scenes/old.scene.yaml":          {Data: []byte(sceneV3)},
		"cutscenes/valid.cutscene.yaml":  {Data: []byte(valid)},
		"cutscenes/broken.cutscene.yaml": {Data: []byte(broken)},
		"cutscenes/on2d.cutscene.yaml":   {Data: []byte(on2D)},
		"cutscenes/onv3.cutscene.yaml":   {Data: []byte(onV3)},
	}
	rep, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range rep.Problems {
		got = append(got, p.String())
	}
	want := []string{
		`cutscenes/broken.cutscene.yaml:7: cutscene copy target "missing_obj": scene "scenes/cart.scene.yaml" has no object "missing_obj"`,
		`cutscenes/broken.cutscene.yaml:13: cutscene copy source "missing_src": scene "scenes/cart.scene.yaml" has no object "missing_src"`,
		`cutscenes/broken.cutscene.yaml:17: cutscene clip "desc": copy source "shade" is the constrained object "lamp" or a descendant of it`,
		`cutscenes/on2d.cutscene.yaml:6: cutscene copy track: copy tracks cannot run in 2D scene "scenes/flat.scene.yaml"`,
		`cutscenes/onv3.cutscene.yaml:6: cutscene copy track: copy tracks require a version 4+ 3D scene, but "scenes/old.scene.yaml" is version 3`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("problems:\n%v\nwant:\n%v", got, want)
	}
}

func TestCheckCutsceneSpringTracks(t *testing.T) {
	const scene = `version: 4
layers:
  - name: world
    objects:
      - id: body
        mesh: sphere
      - id: t0
        mesh: sphere
        children:
          - id: t1
            "y": 0.4
            scaleY: 2
            mesh: sphere
            children:
              - id: t2
                "y": 0.4
                mesh: sphere
`
	const valid = `version: 2
kind: timeline
scene: scenes/tail.scene.yaml
length: 1s
tracks:
  - kind: spring
    root: t0
    tip: t1
    spring:
      stiffness: 1
      colliders:
        - {object: body, radius: 0.5}
    clips:
      - {start: 0s, duration: 1s}
`
	const broken = `version: 2
kind: timeline
scene: scenes/tail.scene.yaml
length: 1s
tracks:
  - kind: spring
    root: t0
    tip: gone
    spring:
      stiffness: 1
      colliders:
        - {object: nowhere, radius: 0.1}
    clips:
      - {start: 0s, duration: 1s}
  - kind: spring
    root: t1
    tip: t0
    spring: {stiffness: 1}
  - kind: spring
    root: t0
    tip: t2
    spring:
      stiffness: 1
      colliders:
        - {object: t1, radius: 0.1}
`
	const in2D = `version: 2
kind: timeline
scene: scenes/level_01.scene.yaml
length: 1s
tracks:
  - kind: spring
    root: door
    tip: knight
    spring: {stiffness: 1}
`
	fsys := fstest.MapFS{
		"nsgo.yaml":                      {Data: []byte("name: test\n")},
		"scenes/tail.scene.yaml":         {Data: []byte(scene)},
		"scenes/level_01.scene.yaml":     {Data: []byte(testCutsceneScene)},
		"cutscenes/valid.cutscene.yaml":  {Data: []byte(valid)},
		"cutscenes/broken.cutscene.yaml": {Data: []byte(broken)},
		"cutscenes/in_2d.cutscene.yaml":  {Data: []byte(in2D)},
	}
	rep, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range rep.Problems {
		got = append(got, p.String())
	}
	want := []string{
		`cutscenes/broken.cutscene.yaml:8: cutscene spring tip "gone": scene "scenes/tail.scene.yaml" has no object "gone"`,
		`cutscenes/broken.cutscene.yaml:12: cutscene spring collider "nowhere": scene "scenes/tail.scene.yaml" has no object "nowhere"`,
		`cutscenes/broken.cutscene.yaml:17: cutscene spring tip "t0": in scene "scenes/tail.scene.yaml" it is not below root "t1"`,
		`cutscenes/broken.cutscene.yaml:20: cutscene spring joint "t1": in scene "scenes/tail.scene.yaml" it has non-uniform scale [1, 2, 1]; every spring joint from root to the one before tip must scale every axis alike`,
		`cutscenes/broken.cutscene.yaml:25: cutscene spring collider "t1": it is part of the chain from root "t0" to tip "t2"`,
		`cutscenes/in_2d.cutscene.yaml:6: cutscene spring track: spring tracks require a version 4+ 3D scene, but "scenes/level_01.scene.yaml" is version 2`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("problems:\n%v\nwant:\n%v", got, want)
	}
}
func TestCheckCutsceneParticles3D(t *testing.T) {
	const scene3D = `version: 4
name: Spark
layers:
  - name: main
    objects:
      - id: anvil
        mesh: box
`
	const valid = `version: 2
kind: timeline
scene: scenes/spark.scene.yaml
length: 2s
tracks:
  - id: fx
    kind: control
    clips:
      - {start: 0.5s, duration: 1s, target: anvil, offset: [0, 0.3, 0], particles3d: fx/sparks.particles3d.yaml}
`
	const broken = `version: 2
kind: timeline
scene: scenes/spark.scene.yaml
length: 2s
tracks:
  - id: fx
    kind: control
    clips:
      - {id: miss, start: 0s, duration: 0.5s, target: gone, particles3d: fx/missing.particles3d.yaml}
      - {id: bad, start: 0.5s, duration: 0.5s, particles3d: fx/bad.particles3d.yaml}
`
	const in2D = `version: 2
kind: timeline
scene: scenes/level_01.scene.yaml
length: 2s
tracks:
  - id: fx
    kind: control
    clips:
      - {id: sparks2d, start: 0s, duration: 1s, particles3d: fx/sparks.particles3d.yaml}
`
	fsys := fstest.MapFS{
		"nsgo.yaml":                      {Data: []byte("name: test\n")},
		"scenes/spark.scene.yaml":        {Data: []byte(scene3D)},
		"scenes/level_01.scene.yaml":     {Data: []byte(testCutsceneScene)},
		"fx/sparks.particles3d.yaml":     {Data: []byte("version: 1\nrate: 100\n")},
		"fx/bad.particles3d.yaml":        {Data: []byte("version: 1\nunknownKey: 1\n")},
		"cutscenes/valid.cutscene.yaml":  {Data: []byte(valid)},
		"cutscenes/broken.cutscene.yaml": {Data: []byte(broken)},
		"cutscenes/in_2d.cutscene.yaml":  {Data: []byte(in2D)},
	}
	rep, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range rep.Problems {
		got = append(got, p.String())
	}
	for _, needle := range []string{
		`cutscenes/broken.cutscene.yaml:9: cutscene control target "gone": scene "scenes/spark.scene.yaml" has no object "gone"`,
		`cutscenes/broken.cutscene.yaml:9: cutscene particles3d "fx/missing.particles3d.yaml": not found`,
		`cutscenes/broken.cutscene.yaml:10: cutscene particles3d "fx/bad.particles3d.yaml":`,
		`cutscenes/in_2d.cutscene.yaml:9: cutscene clip "sparks2d": particles3d requires a version 4+ 3D scene, but "scenes/level_01.scene.yaml" is version 2`,
	} {
		found := false
		for _, g := range got {
			if strings.Contains(g, needle) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("missing expected problem %q in:\n%s", needle, strings.Join(got, "\n"))
		}
	}
	for _, g := range got {
		if strings.HasPrefix(g, "cutscenes/valid.cutscene.yaml") {
			t.Fatalf("valid particles3d cutscene reported problem: %s", g)
		}
	}
}

func TestCheckCutsceneIKLimits(t *testing.T) {
	const valid = `version: 2
kind: timeline
scene: scenes/rig.scene.yaml
length: 1s
tracks:
  - kind: ik
    upper: hip
    lower: knee
    end: ankle
    limits:
      - {joint: hip, max: 100}
      - {joint: knee, axis: [1, 0, 0], min: 0, max: 150}
    clips:
      - {start: 0s, duration: 1s, target: pedal, pole: [0, 0.5, 2]}
`
	fsysValid := fstest.MapFS{
		"nsgo.yaml":                     {Data: []byte("name: test\n")},
		"scenes/rig.scene.yaml":         {Data: []byte(testIKScene)},
		"cutscenes/valid.cutscene.yaml": {Data: []byte(valid)},
	}
	rep, err := assetcheck.Check(fsysValid)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.OK() {
		t.Fatalf("valid ik limits reported problems: %v", rep.Problems)
	}

	ikDoc := func(limits string) string {
		return "version: 2\nkind: timeline\nscene: scenes/rig.scene.yaml\nlength: 1s\ntracks:\n  - kind: ik\n    upper: hip\n    lower: knee\n    end: ankle\n    limits:\n" + limits + "    clips:\n      - {start: 0s, duration: 1s, target: pedal, pole: [0, 0.5, 2]}\n"
	}
	for _, tc := range []struct {
		name     string
		doc      string
		wantLine int
		wantPath string
	}{
		{"end joint", ikDoc("      - {joint: ankle, max: 90}\n"), 11, "tracks[0].limits[0].joint"},
		{"duplicate joint", ikDoc("      - {joint: knee, max: 90}\n      - {joint: knee, max: 60}\n"), 12, "tracks[0].limits[1].joint"},
		{"zero axis", ikDoc("      - {joint: knee, axis: [0, 0, 0], max: 90}\n"), 11, "tracks[0].limits[0].axis"},
		{"non-finite axis", ikDoc("      - {joint: knee, axis: [1, .nan, 0], max: 90}\n"), 11, "tracks[0].limits[0].axis[1]"},
		{"cone min", ikDoc("      - {joint: hip, min: 10, max: 90}\n"), 11, "tracks[0].limits[0].min"},
		{"cone max zero", ikDoc("      - {joint: hip, max: 0}\n"), 11, "tracks[0].limits[0].max"},
		{"hinge min above max", ikDoc("      - {joint: knee, axis: [1, 0, 0], min: 80, max: 40}\n"), 11, "tracks[0].limits[0].min"},
		{"limits on non-ik", "version: 2\nkind: timeline\nscene: scenes/rig.scene.yaml\nlength: 1s\ntracks:\n  - kind: activation\n    target: hip\n    limits:\n      - {joint: hip, max: 90}\n", 8, "tracks[0].limits"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const cutPath = "cutscenes/bad.cutscene.yaml"
			fsys := fstest.MapFS{
				"nsgo.yaml":             {Data: []byte("name: test\n")},
				"scenes/rig.scene.yaml": {Data: []byte(testIKScene)},
				cutPath:                 {Data: []byte(tc.doc)},
			}
			rep, err := assetcheck.Check(fsys)
			if err != nil {
				t.Fatal(err)
			}
			if len(rep.Problems) != 1 {
				t.Fatalf("got %d problems %v, want 1", len(rep.Problems), rep.Problems)
			}
			p := rep.Problems[0]
			if p.File != cutPath || p.Line != tc.wantLine || !strings.Contains(p.Message, tc.wantPath) {
				t.Fatalf("problem = %s (line %d), want %s:%d containing %q", p.String(), p.Line, cutPath, tc.wantLine, tc.wantPath)
			}
		})
	}
}

func TestCheckCutsceneSimulationTrack(t *testing.T) {
	const sceneWithBody3D = `version: 4
layers:
  - name: world
    objects:
      - id: floor
        mesh: box
        components:
          body3d:
            version: 1
            kind: static
          collider3d:
            version: 1
            shape: box
      - id: crate
        mesh: box
        y: 4
        components:
          body3d:
            version: 1
            kind: dynamic
            mass: 2
          collider3d:
            version: 1
            shape: box
`
	const sceneWithoutBody3D = `version: 4
layers:
  - name: world
    objects:
      - id: floor
        mesh: box
      - id: crate
        mesh: box
        y: 4
`
	const scene2D = `version: 4
layers:
  - name: world
    objects:
      - id: door
`
	const simCutWithBody = `version: 2
kind: timeline
scene: scenes/with_body.scene.yaml
length: 3s
tracks:
  - id: sim
    kind: simulation
    clips:
      - id: fall
        start: 500ms
        duration: 2.5s
`
	const simCutNoBody = `version: 2
kind: timeline
scene: scenes/no_body.scene.yaml
length: 3s
tracks:
  - id: sim
    kind: simulation
    clips:
      - id: fall
        start: 500ms
        duration: 2.5s
`
	const simCut2D = `version: 2
kind: timeline
scene: scenes/flat.scene.yaml
length: 3s
tracks:
  - id: sim
    kind: simulation
    clips:
      - id: fall
        start: 0s
        duration: 2s
`
	const simCutV2 = `version: 2
kind: timeline
scene: scenes/old.scene.yaml
length: 3s
tracks:
  - id: sim
    kind: simulation
    clips:
      - id: fall
        start: 0s
        duration: 2s
`

	// 1. Scene with body3d objects: clean (no problems, no warnings).
	repOK, err := assetcheck.Check(fstest.MapFS{
		"nsgo.yaml":                   {Data: []byte("name: test\n")},
		"scenes/with_body.scene.yaml": {Data: []byte(sceneWithBody3D)},
		"cutscenes/ok.cutscene.yaml":  {Data: []byte(simCutWithBody)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !repOK.OK() || len(repOK.Warnings) != 0 {
		t.Fatalf("scene with body3d: Problems=%v Warnings=%v, want none", repOK.Problems, repOK.Warnings)
	}

	// 2. Scene without body3d objects: emits a warning, Report.OK() stays true.
	repWarn, err := assetcheck.Check(fstest.MapFS{
		"nsgo.yaml":                    {Data: []byte("name: test\n")},
		"scenes/no_body.scene.yaml":    {Data: []byte(sceneWithoutBody3D)},
		"cutscenes/warn.cutscene.yaml": {Data: []byte(simCutNoBody)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !repWarn.OK() {
		t.Fatalf("scene without body3d should warn, not fail: Problems=%v", repWarn.Problems)
	}
	var gotWarn []string
	for _, w := range repWarn.Warnings {
		gotWarn = append(gotWarn, w.String())
	}
	wantWarn := []string{
		`cutscenes/warn.cutscene.yaml:7: cutscene simulation track: scene "scenes/no_body.scene.yaml" has no body3d objects`,
	}
	if !slices.Equal(gotWarn, wantWarn) {
		t.Fatalf("warnings = %v, want %v", gotWarn, wantWarn)
	}

	// 3. 2D scene and pre-v4 scene are rejected as problems.
	repErr, err := assetcheck.Check(fstest.MapFS{
		"nsgo.yaml":                    {Data: []byte("name: test\n")},
		"scenes/flat.scene.yaml":       {Data: []byte(scene2D)},
		"scenes/old.scene.yaml":        {Data: []byte(testCutsceneScene)},
		"cutscenes/flat.cutscene.yaml": {Data: []byte(simCut2D)},
		"cutscenes/old.cutscene.yaml":  {Data: []byte(simCutV2)},
	})
	if err != nil {
		t.Fatal(err)
	}
	var gotErr []string
	for _, p := range repErr.Problems {
		gotErr = append(gotErr, p.String())
	}
	wantErr := []string{
		`cutscenes/flat.cutscene.yaml:7: cutscene simulation track: simulation tracks cannot run in 2D scene "scenes/flat.scene.yaml"`,
		`cutscenes/old.cutscene.yaml:7: cutscene simulation track: simulation tracks require a version 4+ 3D scene, but "scenes/old.scene.yaml" is version 2`,
	}
	if !slices.Equal(gotErr, wantErr) {
		t.Fatalf("problems = %v, want %v", gotErr, wantErr)
	}
}

func TestCheckCutsceneGLTFClip(t *testing.T) {
	const scene3D = `version: 4
layers:
  - name: main
    objects:
      - id: hero
        model: models/hero.gltf
      - id: crate
        mesh: box
`
	const validCut = `version: 2
kind: timeline
scene: scenes/level.scene.yaml
length: 2s
tracks:
  - kind: animation
    target: hero
    clips:
      - start: 0s
        duration: 2s
        gltfClip: Walk
        loop: true
        easeIn: 200ms
`
	const nonModelCut = `version: 2
kind: timeline
scene: scenes/level.scene.yaml
length: 2s
tracks:
  - kind: animation
    target: crate
    clips:
      - start: 0s
        duration: 2s
        gltfClip: Walk
`
	fsys := fstest.MapFS{
		"nsgo.yaml":                          {Data: []byte("name: test\n")},
		"scenes/level.scene.yaml":            {Data: []byte(scene3D)},
		"models/hero.gltf":                   {Data: []byte(`{"asset":{"version":"2.0"}}`)},
		"cutscenes/walk.cutscene.yaml":       {Data: []byte(validCut)},
		"cutscenes/wrong_kind.cutscene.yaml": {Data: []byte(nonModelCut)},
	}
	rep, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range rep.Problems {
		got = append(got, p.String())
	}
	want := []string{
		`cutscenes/wrong_kind.cutscene.yaml:11: cutscene gltfClip "Walk": target "crate" in scene "scenes/level.scene.yaml" is not a model object`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("problems:\n%v\nwant:\n%v", got, want)
	}
}

// TestCheckCutsceneGLTFSource checks gltfClip clips that retarget an animation from another model: a clip that plays passes, and a missing animation, a missing bone map and bone maps that do not fit the rigs are reported on the field at fault.
func TestCheckCutsceneGLTFSource(t *testing.T) {
	read := func(name string) []byte {
		data, err := os.ReadFile("../../cutscene/testdata/retarget/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	const scene = "version: 4\nlayers:\n  - name: main\n    objects:\n      - {id: hero, model: models/mannequin.glb}\n"
	cut := func(fields string) []byte {
		return []byte("version: 2\nkind: timeline\nscene: scenes/level.scene.yaml\nlength: 1s\ntracks:\n  - kind: animation\n    target: hero\n    clips:\n      - start: 0s\n        duration: 1s\n" + fields)
	}
	fsys := fstest.MapFS{
		"nsgo.yaml":                    {Data: []byte("name: test\n")},
		"scenes/level.scene.yaml":      {Data: []byte(scene)},
		"models/mannequin.glb":         {Data: read("mannequin.glb")},
		"anims/walker.glb":             {Data: read("walker.glb")},
		"rigs/walker.bonemap.yaml":     {Data: read("walker.bonemap.yaml")},
		"rigs/mannequin.bonemap.yaml":  {Data: read("mannequin.bonemap.yaml")},
		"cutscenes/ok.cutscene.yaml":   {Data: cut("        gltfClip: walk\n        gltfSource: anims/walker.glb\n        sourceBoneMap: rigs/walker.bonemap.yaml\n        boneMap: rigs/mannequin.bonemap.yaml\n")},
		"cutscenes/run.cutscene.yaml":  {Data: cut("        gltfClip: run\n        gltfSource: anims/walker.glb\n        sourceBoneMap: rigs/walker.bonemap.yaml\n        boneMap: rigs/mannequin.bonemap.yaml\n")},
		"cutscenes/gone.cutscene.yaml": {Data: cut("        gltfClip: walk\n        gltfSource: anims/walker.glb\n        sourceBoneMap: rigs/walker.bonemap.yaml\n        boneMap: rigs/gone.bonemap.yaml\n")},
		"cutscenes/swap.cutscene.yaml": {Data: cut("        gltfClip: walk\n        gltfSource: anims/walker.glb\n        sourceBoneMap: rigs/mannequin.bonemap.yaml\n        boneMap: rigs/walker.bonemap.yaml\n")},
	}
	rep, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range rep.Problems {
		got = append(got, p.String())
	}
	want := []string{
		`cutscenes/gone.cutscene.yaml:14: cutscene boneMap "rigs/gone.bonemap.yaml": not found`,
		`cutscenes/run.cutscene.yaml:11: cutscene gltfClip "run": gltfSource "anims/walker.glb" has no animation of that name (it has "walk")`,
		`cutscenes/swap.cutscene.yaml:13: cutscene gltfClip "walk": anim3d: retarget: source bone map: maps Chest to bone "spine_02", which the source rig does not have`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("problems:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestCheckCutsceneStretchTracks(t *testing.T) {
	const scene = `version: 4
layers:
  - name: world
    objects:
      - id: rod_pivot
        mesh: sphere
        children:
          - id: rod
            "y": 0.5
            mesh: box
            children:
              - id: rod_tip
                "y": 0.5
                mesh: sphere
      - id: crank_pin
        "y": 1
        mesh: sphere
`
	const valid = `version: 2
kind: timeline
scene: scenes/piston.scene.yaml
length: 2s
tracks:
  - kind: stretch
    object: rod_pivot
    clips:
      - {start: 0s, duration: 1s, target: crank_pin}
      - {start: 1s, duration: 1s, targetPos: [1, 2, 0], bulge: 1.5}
`
	const broken = `version: 2
kind: timeline
scene: scenes/piston.scene.yaml
length: 2s
tracks:
  - kind: stretch
    object: gone
    clips:
      - {id: lost, start: 0s, duration: 1s, target: nowhere}
  - kind: stretch
    object: rod_pivot
    clips:
      - {id: self, start: 0s, duration: 1s, target: rod_pivot}
      - {id: desc, start: 1s, duration: 1s, target: rod_tip}
`
	const in2D = `version: 2
kind: timeline
scene: scenes/level_01.scene.yaml
length: 1s
tracks:
  - kind: stretch
    object: door
`
	const badParse = `version: 2
kind: timeline
scene: scenes/piston.scene.yaml
length: 1s
tracks:
  - kind: stretch
    object: rod_pivot
    axis: diagonal
`
	const ikConflict = `version: 2
kind: timeline
scene: scenes/piston.scene.yaml
length: 1s
tracks:
  - kind: ik
    upper: rod_pivot
    lower: rod
    end: rod_tip
  - kind: stretch
    object: rod_pivot
`
	fsys := fstest.MapFS{
		"nsgo.yaml":                           {Data: []byte("name: test\n")},
		"scenes/piston.scene.yaml":            {Data: []byte(scene)},
		"scenes/level_01.scene.yaml":          {Data: []byte(testCutsceneScene)},
		"cutscenes/valid.cutscene.yaml":       {Data: []byte(valid)},
		"cutscenes/broken.cutscene.yaml":      {Data: []byte(broken)},
		"cutscenes/in_2d.cutscene.yaml":       {Data: []byte(in2D)},
		"cutscenes/bad_parse.cutscene.yaml":   {Data: []byte(badParse)},
		"cutscenes/ik_conflict.cutscene.yaml": {Data: []byte(ikConflict)},
	}
	rep, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range rep.Problems {
		got = append(got, p.String())
	}
	want := []string{
		`cutscenes/bad_parse.cutscene.yaml:8: tracks[0].axis: cutscene: track 0 (stretch): unknown axis "diagonal" (want x, y, z, -x, -y or -z)`,
		`cutscenes/broken.cutscene.yaml:7: cutscene stretch object "gone": scene "scenes/piston.scene.yaml" has no object "gone"`,
		`cutscenes/broken.cutscene.yaml:9: cutscene stretch target "nowhere": scene "scenes/piston.scene.yaml" has no object "nowhere"`,
		`cutscenes/broken.cutscene.yaml:13: cutscene clip "self": stretch target "rod_pivot" is the object or a descendant of object "rod_pivot"`,
		`cutscenes/broken.cutscene.yaml:14: cutscene clip "desc": stretch target "rod_tip" is the object or a descendant of object "rod_pivot"`,
		`cutscenes/ik_conflict.cutscene.yaml:11: tracks[1].object: cutscene: track 1 (stretch): object "rod_pivot" is also upper of ik track 0 (ik requires uniform scale)`,
		`cutscenes/in_2d.cutscene.yaml:6: cutscene stretch track: stretch tracks require a version 4+ 3D scene, but "scenes/level_01.scene.yaml" is version 2`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("problems:\n%v\nwant:\n%v", got, want)
	}
}

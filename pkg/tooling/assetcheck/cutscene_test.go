package assetcheck_test

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/game/pkg/cutscene"
	"github.com/nsgo-dev/game/pkg/tooling/assetcheck"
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
      - {start: 1s, duration: 1s, targetPos: [0, 0.2, 0.3], pole: [0, 0.5, 2]}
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
		`cutscenes/bad_clip.cutscene.yaml:11: tracks[0].clips[0].pole: cutscene: track 0 clip 0 (ik): requires pole`,
		`cutscenes/broken.cutscene.yaml:8: cutscene ik lower "shin": scene "scenes/rig.scene.yaml" has no object "shin"`,
		`cutscenes/broken.cutscene.yaml:11: cutscene ik target "gone": scene "scenes/rig.scene.yaml" has no object "gone"`,
		`cutscenes/broken.cutscene.yaml:14: cutscene ik lower "knee": in scene "scenes/rig.scene.yaml" it is not a child of upper "pelvis"`,
		`cutscenes/broken.cutscene.yaml:23: cutscene clip "own": ik target "ankle" is part of the chain it poses (at or below upper "hip")`,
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

func TestCheckCutsceneCopyTrackCannotPlayYet(t *testing.T) {
	const copyCutscene = `version: 2
kind: timeline
length: 1s
tracks:
  - kind: copy
    target: lamp
    clips:
      - {start: 0s, duration: 1s, target: cart, location: xz}
`
	fsys := fstest.MapFS{
		"nsgo.yaml":                    {Data: []byte("name: test\n")},
		"cutscenes/copy.cutscene.yaml": {Data: []byte(copyCutscene)},
	}
	rep, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range rep.Problems {
		got = append(got, p.String())
	}
	want := []string{`cutscenes/copy.cutscene.yaml:5: cutscene copy track: cutscene.TimelinePlayer does not evaluate copy tracks yet, so this cutscene cannot play`}
	if !slices.Equal(got, want) {
		t.Fatalf("problems:\n%v\nwant:\n%v", got, want)
	}
}

func TestCheckCutsceneDriverTracks(t *testing.T) {
	const scene = `version: 4
name: Cart
layers:
  - name: level
    objects:
      - id: cart
        mesh: box
      - id: wheel
        mesh: cylinder
      - id: hub-a
        mesh: box
      - id: c_obj
        mesh: box
`
	const valid = `version: 2
kind: timeline
scene: scenes/cart.scene.yaml
length: 4s
tracks:
  - id: wheel_follow
    kind: driver
    target: wheel
    property: x
    expr: "cart.x + hub"
    vars:
      hub: "hub-a.rotY"
    clips:
      - {start: 0s, duration: 4s, hold: true}
`
	cases := []struct {
		name     string
		cutscene string
		wantLine int
		wantSubs []string
	}{
		{
			name: "unknown target",
			cutscene: `version: 2
kind: timeline
scene: scenes/cart.scene.yaml
length: 2s
tracks:
  - id: drv
    kind: driver
    target: missing_obj
    property: x
    expr: "cart.x"
    clips: [{start: 0s, duration: 2s}]
`,
			wantLine: 8,
			wantSubs: []string{"missing_obj"},
		},
		{
			name: "unknown object in expr",
			cutscene: `version: 2
kind: timeline
scene: scenes/cart.scene.yaml
length: 2s
tracks:
  - id: drv
    kind: driver
    target: wheel
    property: x
    expr: "ghost.x + 1"
    clips: [{start: 0s, duration: 2s}]
`,
			wantLine: 10,
			wantSubs: []string{"ghost.x"},
		},
		{
			name: "unknown channel in expr",
			cutscene: `version: 2
kind: timeline
scene: scenes/cart.scene.yaml
length: 2s
tracks:
  - id: drv
    kind: driver
    target: wheel
    property: x
    expr: "cart.badchan"
    clips: [{start: 0s, duration: 2s}]
`,
			wantLine: 10,
			wantSubs: []string{"cart.badchan"},
		},
		{
			name: "unknown object in vars",
			cutscene: `version: 2
kind: timeline
scene: scenes/cart.scene.yaml
length: 2s
tracks:
  - id: drv
    kind: driver
    target: wheel
    property: x
    expr: "h"
    vars:
      h: "ghost.x"
    clips: [{start: 0s, duration: 2s}]
`,
			wantLine: 12,
			wantSubs: []string{"ghost"},
		},
		{
			name: "unknown channel in vars",
			cutscene: `version: 2
kind: timeline
scene: scenes/cart.scene.yaml
length: 2s
tracks:
  - id: drv
    kind: driver
    target: wheel
    property: x
    expr: "h"
    vars:
      h: "cart.nope"
    clips: [{start: 0s, duration: 2s}]
`,
			wantLine: 12,
			wantSubs: []string{"nope"},
		},
		{
			name: "non-number expression",
			cutscene: `version: 2
kind: timeline
scene: scenes/cart.scene.yaml
length: 2s
tracks:
  - id: drv
    kind: driver
    target: wheel
    property: x
    expr: "t > 1"
    clips: [{start: 0s, duration: 2s}]
`,
			wantLine: 10,
			wantSubs: []string{"bool", "want number"},
		},
		{
			name: "two-track cycle",
			cutscene: `version: 2
kind: timeline
scene: scenes/cart.scene.yaml
length: 2s
tracks:
  - id: drv_a
    kind: driver
    target: cart
    property: x
    expr: "wheel.x + 1"
    clips: [{start: 0s, duration: 2s}]
  - id: drv_b
    kind: driver
    target: wheel
    property: x
    expr: "cart.x + 1"
    clips: [{start: 0s, duration: 2s}]
`,
			wantLine: 10,
			wantSubs: []string{"cycle", "drv_a", "drv_b"},
		},
		{
			name: "three-track cycle",
			cutscene: `version: 2
kind: timeline
scene: scenes/cart.scene.yaml
length: 2s
tracks:
  - id: drv_a
    kind: driver
    target: cart
    property: x
    expr: "wheel.x + 1"
    clips: [{start: 0s, duration: 2s}]
  - id: drv_b
    kind: driver
    target: wheel
    property: x
    expr: "c_obj.x + 1"
    clips: [{start: 0s, duration: 2s}]
  - id: drv_c
    kind: driver
    target: c_obj
    property: x
    expr: "cart.x + 1"
    clips: [{start: 0s, duration: 2s}]
`,
			wantLine: 10,
			wantSubs: []string{"cycle", "drv_a", "drv_b", "drv_c"},
		},
	}

	t.Run("valid", func(t *testing.T) {
		fsys := fstest.MapFS{
			"nsgo.yaml":                     {Data: []byte("name: test\n")},
			"scenes/cart.scene.yaml":        {Data: []byte(scene)},
			"cutscenes/valid.cutscene.yaml": {Data: []byte(valid)},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatal(err)
		}
		if len(rep.Problems) != 0 {
			t.Fatalf("unexpected problems: %v", rep.Problems)
		}
	})

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fsys := fstest.MapFS{
				"nsgo.yaml":                      {Data: []byte("name: test\n")},
				"scenes/cart.scene.yaml":         {Data: []byte(scene)},
				"cutscenes/broken.cutscene.yaml": {Data: []byte(tc.cutscene)},
			}
			rep, err := assetcheck.Check(fsys)
			if err != nil {
				t.Fatal(err)
			}
			if len(rep.Problems) != 1 {
				t.Fatalf("problems = %v, want 1", rep.Problems)
			}
			prob := rep.Problems[0]
			if prob.Line != tc.wantLine {
				t.Fatalf("line = %d, want %d (problem: %v)", prob.Line, tc.wantLine, prob)
			}
			for _, sub := range tc.wantSubs {
				if !strings.Contains(prob.Message, sub) {
					t.Fatalf("message = %q, want substring %q", prob.Message, sub)
				}
			}
		})
	}
}

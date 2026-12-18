package refs_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
)

func TestCutsceneRefsAndMove(t *testing.T) {
	const cut = `# yaml-language-server: $schema=https://nsgo.games/schemas/cutscene.v2.json
version: 2
kind: timeline
scene: scenes/level_01.scene.yaml
length: 12s
tracks:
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
	fsys := fstest.MapFS{
		"game.yaml":                            {Data: []byte(gameHead)},
		"scenes/level_01.scene.yaml":           {Data: []byte("version: 2\nuid: lvl0000000001\n")},
		"cutscenes/floor1_intro.cutscene.yaml": {Data: []byte(cut)},
		"audio/door_slam.wav":                  {Data: []byte("wav")},
		"audio/cellar_theme.ogg":               {Data: []byte("ogg")},
	}
	p := scan(t, fsys)
	want := []string{
		`cutscenes/floor1_intro.cutscene.yaml:4 scene "scenes/level_01.scene.yaml" -> scenes/level_01.scene.yaml`,
		`cutscenes/floor1_intro.cutscene.yaml:11 cutscene audio "audio/door_slam.wav" -> audio/door_slam.wav`,
		`cutscenes/floor1_intro.cutscene.yaml:16 cutscene audio "audio/cellar_theme.ogg" -> audio/cellar_theme.ogg`,
	}
	if got := refList(p); !slices.Equal(got, want) {
		t.Fatalf("refs:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if got := checkList(p); len(got) != 0 {
		t.Fatalf("problems: %v", got)
	}

	dir := dirFS(t, fsys)
	move(t, dir, "audio/door_slam.wav", "audio/sfx/door_slam.wav")
	if got := read(t, dir, "cutscenes/floor1_intro.cutscene.yaml"); !strings.Contains(got, "source: audio/sfx/door_slam.wav\n") {
		t.Fatalf("cutscene not rewritten:\n%s", got)
	}
	move(t, dir, "scenes/level_01.scene.yaml", "scenes/floor1/level_01.scene.yaml")
	if got := read(t, dir, "cutscenes/floor1_intro.cutscene.yaml"); !strings.Contains(got, "scene: scenes/floor1/level_01.scene.yaml\n") {
		t.Fatalf("cutscene scene ref not rewritten:\n%s", got)
	}
	clean(t, dir)

	// Missing audio path is reported by Check with file and line.
	delete(fsys, "audio/cellar_theme.ogg")
	probs := checkList(scan(t, fsys))
	if wantProb := []string{`cutscenes/floor1_intro.cutscene.yaml:16: cutscene audio "audio/cellar_theme.ogg": not found`}; !slices.Equal(probs, wantProb) {
		t.Fatalf("problems = %v, want %v", probs, wantProb)
	}
	// A URI video source is ignored by refs.Check.
	fsys["cutscenes/boss.cutscene.yaml"] = &fstest.MapFile{Data: []byte("version: 1\nsource: asset:cutscenes/boss.mp4\n")}
	p2 := scan(t, fsys)
	for _, prob := range p2.Check() {
		if prob.File == "cutscenes/boss.cutscene.yaml" {
			t.Fatalf("unexpected problem for asset: URI video source: %v", prob)
		}
	}
	_ = refs.KindCutscene
}

func TestCutsceneExtendedRefsAndMove(t *testing.T) {
	const cut = `# yaml-language-server: $schema=https://nsgo.games/schemas/cutscene.v2.json
version: 2
kind: timeline
length: 6s
tracks:
  - kind: animation
    target: knight
    clips:
      - start: 0s
        duration: 2s
        animation: anims/wave.anim.yaml
  - kind: control
    clips:
      - start: 2s
        duration: 2s
        cutscene: cutscenes/sub.cutscene.yaml
      - start: 4s
        duration: 2s
        particles: particles/sparks.particles.yaml
`
	fsys := fstest.MapFS{
		"game.yaml":                       {Data: []byte(gameHead)},
		"cutscenes/main.cutscene.yaml":    {Data: []byte(cut)},
		"anims/wave.anim.yaml":            {Data: []byte("type: animation\nversion: 1\nlength: 1\n")},
		"cutscenes/sub.cutscene.yaml":     {Data: []byte("version: 2\nkind: timeline\nlength: 2s\n")},
		"particles/sparks.particles.yaml": {Data: []byte("version: 1\nrate: 10\n")},
	}
	p := scan(t, fsys)
	want := []string{
		`cutscenes/main.cutscene.yaml:11 cutscene animation "anims/wave.anim.yaml" -> anims/wave.anim.yaml`,
		`cutscenes/main.cutscene.yaml:16 cutscene nested "cutscenes/sub.cutscene.yaml" -> cutscenes/sub.cutscene.yaml`,
		`cutscenes/main.cutscene.yaml:19 cutscene particles "particles/sparks.particles.yaml" -> particles/sparks.particles.yaml`,
	}
	if got := refList(p); !slices.Equal(got, want) {
		t.Fatalf("refs:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if got := checkList(p); len(got) != 0 {
		t.Fatalf("problems: %v", got)
	}

	dir := dirFS(t, fsys)
	move(t, dir, "anims/wave.anim.yaml", "anims/hero/wave.anim.yaml")
	move(t, dir, "cutscenes/sub.cutscene.yaml", "cutscenes/sub/intro.cutscene.yaml")
	move(t, dir, "particles/sparks.particles.yaml", "fx/sparks.particles.yaml")
	got := read(t, dir, "cutscenes/main.cutscene.yaml")
	for _, needle := range []string{
		"animation: anims/hero/wave.anim.yaml\n",
		"cutscene: cutscenes/sub/intro.cutscene.yaml\n",
		"particles: fx/sparks.particles.yaml\n",
	} {
		if !strings.Contains(got, needle) {
			t.Fatalf("cutscene missing rewritten %q:\n%s", needle, got)
		}
	}
	clean(t, dir)
}

func TestCutsceneGLTFSourceRefsAndMove(t *testing.T) {
	const cut = `version: 2
kind: timeline
length: 1s
tracks:
  - kind: animation
    target: hero
    clips:
      - start: 0s
        duration: 1s
        gltfClip: walk
        gltfSource: anims/pack.glb
        sourceBoneMap: rigs/pack.bonemap.yaml
        boneMap: rigs/hero.bonemap.yaml
`
	fsys := fstest.MapFS{
		"game.yaml":                    {Data: []byte(gameHead)},
		"cutscenes/main.cutscene.yaml": {Data: []byte(cut)},
		"anims/pack.glb":               {Data: []byte("glTF")},
		"rigs/pack.bonemap.yaml":       {Data: []byte("type: boneMap\nversion: 1\nprofile: humanoid\n")},
		"rigs/hero.bonemap.yaml":       {Data: []byte("type: boneMap\nversion: 1\nprofile: humanoid\n")},
	}
	p := scan(t, fsys)
	want := []string{
		`cutscenes/main.cutscene.yaml:11 cutscene gltfSource "anims/pack.glb" -> anims/pack.glb`,
		`cutscenes/main.cutscene.yaml:12 cutscene bone map "rigs/pack.bonemap.yaml" -> rigs/pack.bonemap.yaml`,
		`cutscenes/main.cutscene.yaml:13 cutscene bone map "rigs/hero.bonemap.yaml" -> rigs/hero.bonemap.yaml`,
	}
	if got := refList(p); !slices.Equal(got, want) {
		t.Fatalf("refs:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	dir := dirFS(t, fsys)
	move(t, dir, "anims/pack.glb", "anims/packs/locomotion.glb")
	move(t, dir, "rigs/hero.bonemap.yaml", "rigs/hero/hero.bonemap.yaml")
	got := read(t, dir, "cutscenes/main.cutscene.yaml")
	for _, needle := range []string{"gltfSource: anims/packs/locomotion.glb\n", "boneMap: rigs/hero/hero.bonemap.yaml\n", "sourceBoneMap: rigs/pack.bonemap.yaml\n"} {
		if !strings.Contains(got, needle) {
			t.Fatalf("cutscene missing rewritten %q:\n%s", needle, got)
		}
	}
	clean(t, dir)
}

func TestCutsceneParticles3DRefsAndMove(t *testing.T) {
	const cut = `# yaml-language-server: $schema=https://nsgo.games/schemas/cutscene.v2.json
version: 2
kind: timeline
scene: scenes/spark.scene.yaml
length: 2s
tracks:
  - id: fx
    kind: control
    clips:
      - start: 0.5s
        duration: 1s
        target: anvil
        offset: [0, 0.3, 0]
        particles3d: fx/sparks.particles3d.yaml
`
	fsys := fstest.MapFS{
		"game.yaml":                      {Data: []byte(gameHead)},
		"scenes/spark.scene.yaml":        {Data: []byte("version: 4\nname: Spark\nlayers:\n  - name: main\n    objects:\n      - id: anvil\n        mesh: box\n")},
		"cutscenes/strike.cutscene.yaml": {Data: []byte(cut)},
		"fx/sparks.particles3d.yaml":     {Data: []byte("version: 1\nrate: 100\n")},
	}
	p := scan(t, fsys)
	want := []string{
		`cutscenes/strike.cutscene.yaml:4 scene "scenes/spark.scene.yaml" -> scenes/spark.scene.yaml`,
		`cutscenes/strike.cutscene.yaml:14 cutscene particles3d "fx/sparks.particles3d.yaml" -> fx/sparks.particles3d.yaml`,
	}
	if got := refList(p); !slices.Equal(got, want) {
		t.Fatalf("refs:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if got := checkList(p); len(got) != 0 {
		t.Fatalf("problems: %v", got)
	}

	dir := dirFS(t, fsys)
	move(t, dir, "fx/sparks.particles3d.yaml", "vfx/anvil_sparks.particles3d.yaml")
	got := read(t, dir, "cutscenes/strike.cutscene.yaml")
	if !strings.Contains(got, "particles3d: vfx/anvil_sparks.particles3d.yaml\n") {
		t.Fatalf("cutscene missing rewritten particles3d path:\n%s", got)
	}
	clean(t, dir)
}

func TestCutsceneObjectIDs(t *testing.T) {
	const cut = `version: 2
kind: timeline
scene: scenes/rig.scene.yaml
length: 2s
tracks:
  - kind: actor
    target: pedal
    clips:
      - {start: 0s, duration: 2s, action: move3d, path: pedal_path}
  - kind: ik
    upper: hip
    lower: knee
    end: ankle
    limits:
      - {joint: knee, axis: [1, 0, 0], min: -150, max: 0}
    clips:
      - {start: 0s, duration: 1s, target: pedal, pole: [0, 0.5, 2]}
      - {start: 1s, duration: 1s, targetPos: [0, 0.2, 0.3], pole: [0, 0.5, 2]}
  - kind: splineik
    chain: [t0, t1]
    clips:
      - {start: 0s, duration: 2s, path: tail_curve}
  - kind: stretch
    object: rod_pivot
    clips:
      - {start: 0s, duration: 2s, target: crank_pin}
`
	fsys := fstest.MapFS{
		"game.yaml":                     {Data: []byte(gameHead)},
		"scenes/rig.scene.yaml":         {Data: []byte("version: 4\nuid: rig0000000001\n")},
		"cutscenes/pedal.cutscene.yaml": {Data: []byte(cut)},
	}
	p := scan(t, fsys)
	var got []string
	for _, o := range p.CutsceneObjects {
		got = append(got, fmt.Sprintf("%s:%d:%d %s %q in %s", o.File, o.Line, o.Column, o.Field, o.Object, o.Scene))
	}
	want := []string{
		`cutscenes/pedal.cutscene.yaml:7:13 cutscene target "pedal" in scenes/rig.scene.yaml`,
		`cutscenes/pedal.cutscene.yaml:9:57 cutscene path "pedal_path" in scenes/rig.scene.yaml`,
		`cutscenes/pedal.cutscene.yaml:11:12 cutscene ik upper "hip" in scenes/rig.scene.yaml`,
		`cutscenes/pedal.cutscene.yaml:12:12 cutscene ik lower "knee" in scenes/rig.scene.yaml`,
		`cutscenes/pedal.cutscene.yaml:13:10 cutscene ik end "ankle" in scenes/rig.scene.yaml`,
		`cutscenes/pedal.cutscene.yaml:15:17 cutscene ik limit "knee" in scenes/rig.scene.yaml`,
		`cutscenes/pedal.cutscene.yaml:17:43 cutscene target "pedal" in scenes/rig.scene.yaml`,
		`cutscenes/pedal.cutscene.yaml:20:13 cutscene splineik chain "t0" in scenes/rig.scene.yaml`,
		`cutscenes/pedal.cutscene.yaml:20:17 cutscene splineik chain "t1" in scenes/rig.scene.yaml`,
		`cutscenes/pedal.cutscene.yaml:22:41 cutscene path "tail_curve" in scenes/rig.scene.yaml`,
		`cutscenes/pedal.cutscene.yaml:24:13 cutscene stretch object "rod_pivot" in scenes/rig.scene.yaml`,
		`cutscenes/pedal.cutscene.yaml:26:43 cutscene target "crank_pin" in scenes/rig.scene.yaml`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("cutscene objects:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestCutsceneChainIKObjectIDs(t *testing.T) {
	const cut = "version: 2\nkind: timeline\nscene: scenes/rig.scene.yaml\nlength: 1s\ntracks:\n  - kind: ik\n    chain: [hip, knee, ankle, toe]\n    clips:\n      - {start: 0s, duration: 1s, target: pedal, poleTarget: knee_pole}\n"
	fsys := fstest.MapFS{
		"game.yaml":                     {Data: []byte(gameHead)},
		"scenes/rig.scene.yaml":         {Data: []byte("version: 4\nuid: rig0000000001\n")},
		"cutscenes/chain.cutscene.yaml": {Data: []byte(cut)},
	}
	p := scan(t, fsys)
	var got []string
	for _, o := range p.CutsceneObjects {
		got = append(got, fmt.Sprintf("%s:%d:%d %s %q in %s", o.File, o.Line, o.Column, o.Field, o.Object, o.Scene))
	}
	want := []string{
		"cutscenes/chain.cutscene.yaml:7:13 cutscene ik chain \"hip\" in scenes/rig.scene.yaml",
		"cutscenes/chain.cutscene.yaml:7:18 cutscene ik chain \"knee\" in scenes/rig.scene.yaml",
		"cutscenes/chain.cutscene.yaml:7:24 cutscene ik chain \"ankle\" in scenes/rig.scene.yaml",
		"cutscenes/chain.cutscene.yaml:7:31 cutscene ik chain \"toe\" in scenes/rig.scene.yaml",
		"cutscenes/chain.cutscene.yaml:9:43 cutscene target \"pedal\" in scenes/rig.scene.yaml",
		"cutscenes/chain.cutscene.yaml:9:62 cutscene ik poleTarget \"knee_pole\" in scenes/rig.scene.yaml",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("cutscene objects:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
func TestCutsceneParentObjectIDs(t *testing.T) {
	const cut = `version: 2
kind: timeline
scene: scenes/pickup.scene.yaml
length: 3s
tracks:
  - kind: parent
    target: cup
    clips:
      - {start: 1s, duration: 1s, parent: hand, hold: true}
      - {start: 2s, duration: 1s, parent: hand_b, keepWorld: false}
`
	fsys := fstest.MapFS{
		"game.yaml":                      {Data: []byte(gameHead)},
		"scenes/pickup.scene.yaml":       {Data: []byte("version: 4\nuid: pickup0000001\n")},
		"cutscenes/pickup.cutscene.yaml": {Data: []byte(cut)},
	}
	p := scan(t, fsys)
	var got []string
	for _, o := range p.CutsceneObjects {
		got = append(got, fmt.Sprintf("%s:%d:%d %s %q in %s", o.File, o.Line, o.Column, o.Field, o.Object, o.Scene))
	}
	want := []string{
		`cutscenes/pickup.cutscene.yaml:7:13 cutscene target "cup" in scenes/pickup.scene.yaml`,
		`cutscenes/pickup.cutscene.yaml:9:43 cutscene parent "hand" in scenes/pickup.scene.yaml`,
		`cutscenes/pickup.cutscene.yaml:10:43 cutscene parent "hand_b" in scenes/pickup.scene.yaml`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("cutscene objects:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestCutsceneCopyObjectIDs(t *testing.T) {
	const cut = `version: 2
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
        rotation: "y"
`
	fsys := fstest.MapFS{
		"game.yaml":                    {Data: []byte(gameHead)},
		"scenes/cart.scene.yaml":       {Data: []byte("version: 4\nuid: crt0000000001\n")},
		"cutscenes/cart.cutscene.yaml": {Data: []byte(cut)},
	}
	p := scan(t, fsys)
	var got []string
	for _, o := range p.CutsceneObjects {
		got = append(got, fmt.Sprintf("%s:%d:%d %s %q in %s", o.File, o.Line, o.Column, o.Field, o.Object, o.Scene))
	}
	want := []string{
		`cutscenes/cart.cutscene.yaml:8:13 cutscene target "lamp" in scenes/cart.scene.yaml`,
		`cutscenes/cart.cutscene.yaml:13:17 cutscene target "cart" in scenes/cart.scene.yaml`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("cutscene objects:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestCutsceneSpringObjectIDs(t *testing.T) {
	const cut = "version: 2\nkind: timeline\nscene: scenes/rig.scene.yaml\nlength: 1s\ntracks:\n  - kind: spring\n    root: t0\n    tip: t3\n    spring:\n      stiffness: 1\n      colliders:\n        - {object: body, radius: 0.5}\n    clips:\n      - {start: 0s, duration: 1s}\n"
	fsys := fstest.MapFS{
		"game.yaml":                    {Data: []byte(gameHead)},
		"scenes/rig.scene.yaml":        {Data: []byte("version: 4\nuid: rig0000000001\n")},
		"cutscenes/tail.cutscene.yaml": {Data: []byte(cut)},
	}
	p := scan(t, fsys)
	var got []string
	for _, o := range p.CutsceneObjects {
		got = append(got, fmt.Sprintf("%s:%d:%d %s %q in %s", o.File, o.Line, o.Column, o.Field, o.Object, o.Scene))
	}
	want := []string{
		`cutscenes/tail.cutscene.yaml:7:11 cutscene spring root "t0" in scenes/rig.scene.yaml`,
		`cutscenes/tail.cutscene.yaml:8:10 cutscene spring tip "t3" in scenes/rig.scene.yaml`,
		`cutscenes/tail.cutscene.yaml:12:20 cutscene spring collider "body" in scenes/rig.scene.yaml`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("cutscene objects:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestCutsceneRagdollObjectIDs(t *testing.T) {
	const cut = `version: 2
kind: timeline
scene: scenes/fall.scene.yaml
length: 4s
tracks:
  - id: collapse
    kind: ragdoll
    target: hips
    clips:
      - start: 1s
        duration: 3s
        easeIn: 150ms
        velocity: [0, 0, -1.5]
        hold: true
`
	fsys := fstest.MapFS{
		"game.yaml":                    {Data: []byte(gameHead)},
		"scenes/fall.scene.yaml":       {Data: []byte("version: 4\nuid: fall000000001\n")},
		"cutscenes/fall.cutscene.yaml": {Data: []byte(cut)},
	}
	p := scan(t, fsys)
	var got []string
	for _, o := range p.CutsceneObjects {
		got = append(got, fmt.Sprintf("%s:%d:%d %s %q in %s", o.File, o.Line, o.Column, o.Field, o.Object, o.Scene))
	}
	want := []string{
		`cutscenes/fall.cutscene.yaml:8:13 cutscene target "hips" in scenes/fall.scene.yaml`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("cutscene objects:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

package assetcheck_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

func TestCheckLightmapSidecarValidAndStale(t *testing.T) {
	sceneYAML := `version: 4
layers:
  - name: world
    objects:
      - id: floor
        mesh: box
        y: -0.1
        scaleX: 4
        scaleY: 0.2
        scaleZ: 4
        lightmap:
          static: true
          texelScale: 1
      - id: lamp
        y: 2
        light:
          kind: point
          color: "#ffffff"
          intensity: 8
          range: 8
          bake: static
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	opts := lightbake.DefaultOptions()
	opts.Resolution = 32
	opts.TexelsPerUnit = 4
	opts.Samples = 8
	opts.Bounces = 1
	opts.ProbeCounts = [3]int{2, 1, 2}
	opts.ProbeSamples = 16
	opts.Seed = 3
	baked, err := lightbake.BakeScene(doc, nil, "scenes/room.scene.yaml", opts)
	if err != nil {
		t.Fatalf("BakeScene: %v", err)
	}

	makeFS := func(sceneSrc string) fstest.MapFS {
		mfs := fstest.MapFS{
			"game.yaml":              {Data: []byte("version: 2\nname: LightmapCheck\nid: dev.example.lm\nappVersion: 0.1.0\nwindow: {width: 640, height: 360}\n")},
			"scenes/room.scene.yaml": {Data: []byte(sceneSrc)},
		}
		for k, data := range baked.Files {
			mfs[k] = &fstest.MapFile{Data: data}
		}
		return mfs
	}

	// 1. Freshly baked sidecar passes game check with zero problems.
	rep, err := assetcheck.Check(makeFS(sceneYAML))
	if err != nil {
		t.Fatalf("Check fresh: %v", err)
	}
	if !rep.OK() {
		t.Fatalf("Check fresh problems = %v, want none", rep.Problems)
	}

	// 2. Editing a static light's intensity invalidates the scene hash -> stale sidecar reported!
	editedScene := strings.Replace(sceneYAML, "intensity: 8", "intensity: 12", 1)
	staleRep, err := assetcheck.Check(makeFS(editedScene))
	if err != nil {
		t.Fatalf("Check stale: %v", err)
	}
	sawStale := false
	for _, p := range staleRep.Problems {
		if p.File == "scenes/room.lightmaps.yaml" && strings.Contains(strings.ToLower(p.Message), "stale") && strings.Contains(p.Message, "sceneHash") {
			sawStale = true
		}
	}
	if !sawStale {
		t.Fatalf("expected stale lightmap sidecar problem on scenes/room.lightmaps.yaml, got %v", staleRep.Problems)
	}

	// 3. Truncating the UV2 .bin buffer reports a problem on the sidecar.
	truncFS := makeFS(sceneYAML)
	for k := range truncFS {
		if strings.HasSuffix(k, ".uv2.bin") {
			truncFS[k] = &fstest.MapFile{Data: []byte{1, 2, 3}}
		}
	}
	truncRep, err := assetcheck.Check(truncFS)
	if err != nil {
		t.Fatalf("Check truncated bin: %v", err)
	}
	if truncRep.OK() {
		t.Fatal("expected problem for truncated .uv2.bin buffer, got none")
	}
}

func TestCheckLightmapSidecarShadowmaskValidation(t *testing.T) {
	sceneYAML := `version: 4
layers:
  - name: world
    objects:
      - id: floor
        mesh: plane
        scaleX: 4
        scaleZ: 4
        lightmap:
          static: true
      - id: sun_mixed
        rotX: -0.9
        light:
          kind: directional
          color: "#ffffff"
          intensity: 2
          shadows: true
          bake: mixed
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	opts := lightbake.DefaultOptions()
	opts.Resolution = 32
	opts.TexelsPerUnit = 4
	opts.Samples = 4
	opts.DirectOnly = true
	opts.GenerateProbeGrid = false
	baked, err := lightbake.BakeScene(doc, nil, "scenes/mixed.scene.yaml", opts)
	if err != nil {
		t.Fatalf("BakeScene: %v", err)
	}
	smPath := baked.Sidecar.Atlases[0].ShadowmaskPath
	if smPath == "" {
		t.Fatal("expected baked mixed scene to emit ShadowmaskPath")
	}

	makeFS := func() fstest.MapFS {
		mfs := fstest.MapFS{
			"game.yaml":               {Data: []byte("version: 2\nname: MixedCheck\nid: dev.example.mixed\nappVersion: 0.1.0\nwindow: {width: 640, height: 360}\n")},
			"scenes/mixed.scene.yaml": {Data: []byte(sceneYAML)},
		}
		for k, data := range baked.Files {
			mfs[k] = &fstest.MapFile{Data: data}
		}
		return mfs
	}

	// 1. Freshly baked mixed sidecar passes assetcheck with zero problems.
	rep, err := assetcheck.Check(makeFS())
	if err != nil {
		t.Fatalf("Check fresh: %v", err)
	}
	if !rep.OK() {
		t.Fatalf("Check fresh problems = %v, want none", rep.Problems)
	}

	// 2. Deleting ShadowmaskPath reports a missing-file problem.
	missingFS := makeFS()
	delete(missingFS, smPath)
	missRep, err := assetcheck.Check(missingFS)
	if err != nil {
		t.Fatalf("Check missing shadowmask: %v", err)
	}
	if missRep.OK() {
		t.Fatalf("expected assetcheck problem when ShadowmaskPath %q is missing", smPath)
	}

	// 3. Replacing ShadowmaskPath with wrong PNG dimensions reports a size-mismatch problem.
	wrongImg := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for y := range 2 {
		for x := range 2 {
			wrongImg.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, wrongImg); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	badSizeFS := makeFS()
	badSizeFS[smPath] = &fstest.MapFile{Data: pngBuf.Bytes()}
	sizeRep, err := assetcheck.Check(badSizeFS)
	if err != nil {
		t.Fatalf("Check wrong shadowmask size: %v", err)
	}
	if sizeRep.OK() {
		t.Fatalf("expected assetcheck problem for wrong shadowmask dimensions")
	}
}

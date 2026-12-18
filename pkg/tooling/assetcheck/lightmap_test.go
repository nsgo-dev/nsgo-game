package assetcheck_test

import (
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

package editor

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/genjob"
)

func TestCancelAssetGenerationMarksJobCancelled(t *testing.T) {
	root := t.TempDir()
	ed := &Editor{ProjectPath: filepath.Join(root, "game.yaml")}
	ed.assetGen.inFlightRequestID = "gen-cancel"
	job := &genjob.Job{Version: genjob.Version, RequestID: "gen-cancel", Generator: "fake", Tool: "generate_asset", Kind: "images", Target: "art/a.png", Fingerprint: strings.Repeat("a", 64), State: genjob.StateQueued, Phase: "queued"}
	b, err := genjob.Encode(job)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeAssetGenFile(filepath.Join(root, ".game", "generated", "gen-cancel", "job.yaml"), b); err != nil {
		t.Fatal(err)
	}
	ed.CancelAssetGeneration()
	b, err = os.ReadFile(filepath.Join(root, ".game", "generated", "gen-cancel", "job.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	job, err = genjob.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if job.State != genjob.StateCancelled {
		t.Fatalf("state=%s", job.State)
	}
}

func TestClosingAssetGeneratorLeavesGenerationRunning(t *testing.T) {
	ed := &Editor{}
	cancelled := false
	ed.assetGen.open = true
	ed.assetGen.busy = true
	ed.assetGen.inFlightCancel = func() { cancelled = true }
	ed.SetAssetGeneratorOpen(false)
	if cancelled {
		t.Fatal("closing Generated Assets cancelled the active generation")
	}
	if !ed.assetGen.busy {
		t.Fatal("closing Generated Assets cleared the active generation")
	}
}

func TestAssetGenJobPersistsAndRecoversCandidate(t *testing.T) {
	root := t.TempDir()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var data bytes.Buffer
	if err := png.Encode(&data, img); err != nil {
		t.Fatal(err)
	}
	req := &AssetGenerationRequest{ID: "gen-test", TargetPath: "art/a.png", Kind: AssetGenImages, Generator: "fake", Prompt: "a", RemoteTask: "provider-task-7", Candidates: []GeneratedCandidate{{ID: "A", MimeType: "image/png", CleanBytes: data.Bytes()}}}
	if err := persistAssetGenJob(root, req, genjob.StateCompleted, "downloaded", ""); err != nil {
		t.Fatal(err)
	}
	jobData, err := os.ReadFile(filepath.Join(assetGenJobDir(root, req.ID), "job.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	job, err := genjob.Parse(jobData)
	if err != nil || len(job.Candidates) != 1 {
		t.Fatalf("job = %#v, err=%v", job, err)
	}
	if job.RemoteTask != req.RemoteTask {
		t.Fatalf("remote task = %q, want %q", job.RemoteTask, req.RemoteTask)
	}
	loaded, ok := (&Editor{}).assetGenRequestFromJob(root, job)
	if !ok || len(loaded.Candidates) != 1 || loaded.Candidates[0].ID != "A" {
		t.Fatalf("loaded = %#v, ok=%v", loaded, ok)
	}
	if loaded.RemoteTask != req.RemoteTask {
		t.Fatalf("loaded remote task = %q, want %q", loaded.RemoteTask, req.RemoteTask)
	}
	if err := os.WriteFile(filepath.Join(assetGenJobDir(root, req.ID), job.Candidates[0].FileName), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := (&Editor{}).assetGenRequestFromJob(root, job); ok {
		t.Fatal("changed candidate bytes were accepted")
	}
}

func TestAssetGenJobMarksInterruptedRunFailed(t *testing.T) {
	root := t.TempDir()
	job := &genjob.Job{Version: genjob.Version, RequestID: "gen-running", Generator: "fake", Tool: "generate_asset", Kind: "images", Target: "art/a.png", Fingerprint: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", State: genjob.StateRunning, Phase: "generating"}
	data, err := genjob.Encode(job)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeAssetGenFile(filepath.Join(assetGenJobDir(root, job.RequestID), "job.yaml"), data); err != nil {
		t.Fatal(err)
	}
	ed := &Editor{ProjectPath: filepath.Join(root, "game.yaml")}
	ed.loadAssetGenJobsForProject()
	updatedData, err := os.ReadFile(filepath.Join(assetGenJobDir(root, job.RequestID), "job.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	updated, err := genjob.Parse(updatedData)
	if err != nil {
		t.Fatal(err)
	}
	if updated.State != genjob.StateFailed || updated.Phase != "interrupted" {
		t.Fatalf("updated job = %#v", updated)
	}
}

func encodeSolidJobPNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// persistAndRecover writes req as a completed job, reads job.yaml back and rebuilds the request as a restart or a fingerprint dedup hit does.
func persistAndRecover(t *testing.T, root string, req *AssetGenerationRequest) (*genjob.Job, *AssetGenerationRequest) {
	t.Helper()
	if err := persistAssetGenJob(root, req, genjob.StateCompleted, "downloaded", ""); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(assetGenJobDir(root, req.ID), "job.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	job, err := genjob.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	loaded, ok := (&Editor{}).assetGenRequestFromJob(root, job)
	if !ok || len(loaded.Candidates) != 1 {
		t.Fatalf("recovered = %#v, ok=%v", loaded, ok)
	}
	return job, loaded
}

func assertSameExtraFiles(t *testing.T, got, want []GeneratedAssetFile) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("recovered %d secondary files, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i].Path != want[i].Path || got[i].MimeType != want[i].MimeType || !bytes.Equal(got[i].Data, want[i].Data) {
			t.Fatalf("secondary file %d = %s (%s, %d bytes), want %s (%s, %d bytes)", i, got[i].Path, got[i].MimeType, len(got[i].Data), want[i].Path, want[i].MimeType, len(want[i].Data))
		}
	}
}

func TestAssetGenJobRecoversTextureSecondaryFiles(t *testing.T) {
	root := t.TempDir()
	tex, err := decodeUntrustedTextureCandidate("art/stone.png", mcpGeneratorWireCandidate{
		Data:         encodeSolidJobPNG(t, 8, 8, color.RGBA{0x70, 0x7a, 0x88, 0xff}),
		NormalMap:    encodeSolidJobPNG(t, 8, 8, color.RGBA{0x80, 0x80, 0xff, 0xff}),
		RoughnessMap: encodeSolidJobPNG(t, 8, 8, color.RGBA{0xc0, 0xc0, 0xc0, 0xff}),
	})
	if err != nil {
		t.Fatal(err)
	}
	req := &AssetGenerationRequest{ID: "gen-tex", TargetPath: "art/stone.png", Kind: AssetGenTextures, Generator: "tex-gen", Prompt: "stone", Candidates: []GeneratedCandidate{{ID: "A", MimeType: "image/png", CleanBytes: tex.albedo.cleanPNG, ExtraFiles: tex.extraFiles}}}
	job, loaded := persistAndRecover(t, root, req)
	if job.Version != genjob.CurrentVersion || len(job.Candidates[0].Files) != 3 {
		t.Fatalf("job version %d with %d secondary files, want version %d with 3", job.Version, len(job.Candidates[0].Files), genjob.CurrentVersion)
	}
	assertSameExtraFiles(t, loaded.Candidates[0].ExtraFiles, tex.extraFiles)

	// A damaged secondary file drops the whole request instead of picking a partial set.
	if err := os.WriteFile(filepath.Join(assetGenJobDir(root, req.ID), job.Candidates[0].Files[0].FileName), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := (&Editor{}).assetGenRequestFromJob(root, job); ok {
		t.Fatal("changed secondary file bytes were accepted")
	}
}

func TestAssetGenJobRefusesSecondaryPathOutsideTarget(t *testing.T) {
	root := t.TempDir()
	tex, err := decodeUntrustedTextureCandidate("art/stone.png", mcpGeneratorWireCandidate{Data: encodeSolidJobPNG(t, 4, 4, color.RGBA{1, 2, 3, 255})})
	if err != nil {
		t.Fatal(err)
	}
	req := &AssetGenerationRequest{ID: "gen-tex-path", TargetPath: "art/stone.png", Kind: AssetGenTextures, Generator: "tex-gen", Prompt: "stone", Candidates: []GeneratedCandidate{{ID: "A", MimeType: "image/png", CleanBytes: tex.albedo.cleanPNG, ExtraFiles: tex.extraFiles}}}
	job, _ := persistAndRecover(t, root, req)
	job.Candidates[0].Files[0].Path = "scripts/stone.material.yaml"
	if _, ok := (&Editor{}).assetGenRequestFromJob(root, job); ok {
		t.Fatal("secondary file outside the target's stem was accepted")
	}
}

func TestAssetGenJobRecoversTilesetDraftAndGrid(t *testing.T) {
	root := t.TempDir()
	tiles, err := decodeUntrustedTilesCandidate("art/grass.png", mcpGeneratorWireCandidate{Data: encodeSolidJobPNG(t, 64, 32, color.RGBA{0x30, 0xa0, 0x40, 0xff}), TileWidth: 16, TileHeight: 16, TerrainName: "grass"}, AssetStyleBrief{})
	if err != nil {
		t.Fatal(err)
	}
	req := &AssetGenerationRequest{ID: "gen-tiles", TargetPath: "art/grass.png", Kind: AssetGenTiles, Generator: "tile-gen", Prompt: "grass", Candidates: []GeneratedCandidate{{ID: "A", MimeType: "image/png", CleanBytes: tiles.img.cleanPNG, ExtraFiles: []GeneratedAssetFile{tiles.tilesetFile}}}}
	_, loaded := persistAndRecover(t, root, req)
	cand := loaded.Candidates[0]
	assertSameExtraFiles(t, cand.ExtraFiles, []GeneratedAssetFile{tiles.tilesetFile})
	if cand.TileWidth != 16 || cand.TileHeight != 16 || cand.TileColumns != 4 || cand.TileCount != 8 || len(cand.TerrainNames) != 1 || cand.TerrainNames[0] != "grass" {
		t.Fatalf("recovered tile grid = %dx%d cols=%d count=%d terrains=%v", cand.TileWidth, cand.TileHeight, cand.TileColumns, cand.TileCount, cand.TerrainNames)
	}
}

func TestAssetGenJobRecoversSpriteStripAtlas(t *testing.T) {
	root := t.TempDir()
	anim, err := decodeUntrustedSpriteStripAnimation("art/hero_run.png", mcpGeneratorWireCandidate{Data: encodeSolidJobPNG(t, 64, 16, color.RGBA{0xff, 0x80, 0x20, 0xff}), FrameCount: 4, FPS: 12, ClipName: "run"}, AssetStyleBrief{})
	if err != nil {
		t.Fatal(err)
	}
	req := &AssetGenerationRequest{ID: "gen-anim", TargetPath: "art/hero_run.png", Kind: AssetGenAnimation, Generator: "anim-gen", Prompt: "run", Candidates: []GeneratedCandidate{{ID: "A", MimeType: "image/png", CleanBytes: anim.img.cleanPNG, ExtraFiles: []GeneratedAssetFile{anim.atlasFile}}}}
	_, loaded := persistAndRecover(t, root, req)
	cand := loaded.Candidates[0]
	assertSameExtraFiles(t, cand.ExtraFiles, []GeneratedAssetFile{anim.atlasFile})
	if cand.AnimFrameCount != 4 || cand.AnimFrameWidth != 16 || cand.AnimFrameHeight != 16 || cand.AnimFPS != 12 || cand.AnimClipName != "run" {
		t.Fatalf("recovered animation = frames %d %dx%d fps %d clip %q", cand.AnimFrameCount, cand.AnimFrameWidth, cand.AnimFrameHeight, cand.AnimFPS, cand.AnimClipName)
	}
}

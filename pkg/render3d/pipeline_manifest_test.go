package render3d_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
	"go.yaml.in/yaml/v3"
)

func boolPtr(v bool) *bool { return &v }

func TestPipelineManifestFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*render3d.PipelineManifest]{
		Decode:     render3d.ParsePipelineManifest,
		Encode:     render3d.EncodePipelineManifest,
		Files:      []string{"testdata/level.pipelines.yaml"},
		Doc:        "render3d#pipelines",
		MaxVersion: render3d.PipelineManifestVersion,
	})
}

func TestPipelineManifestRoundTripAndDeterminism(t *testing.T) {
	m := render3d.NewPipelineManifest()
	m.AppKey = "demo-1.0.0+abc123"
	v1 := render3d.PipelineVariant{
		Kind:             render3d.PipelineKindMesh,
		Shading:          "lit",
		VertexAttributes: []string{"tangents", "colored", "tangents"},
		MaterialFeatures: []string{"shadows", "ibl", "clearcoat", "ibl"},
		Blend:            "opaque",
		Cull:             "back",
		FrontFace:        "ccw",
		DepthWrite:       boolPtr(true),
		DepthCompare:     "less",
		SampleCount:      4,
		ColorFormat:      "RGBA8Unorm",
		DepthFormat:      "Depth24Plus",
	}
	v2 := render3d.PipelineVariant{
		Kind:             render3d.PipelineKindTransmission,
		Shading:          "lit",
		MaterialFeatures: []string{"transmission"},
		Blend:            "alpha",
		Cull:             "none",
		FrontFace:        "cw",
		DepthWrite:       boolPtr(false),
		DepthCompare:     "less",
		SampleCount:      1,
		ColorFormat:      "RGBA16Float",
		DepthFormat:      "Depth32Float",
		LinearOutput:     true,
	}
	v3 := render3d.PipelineVariant{
		Kind:             render3d.PipelineKindParticle,
		Shading:          "lit",
		MaterialFeatures: []string{"flipbook", "textured"},
		Blend:            "additive",
		Cull:             "none",
		DepthWrite:       boolPtr(false),
		DepthCompare:     "less_equal",
		ReversedZ:        true,
		SampleCount:      1,
		ColorFormat:      "RGBA8Unorm",
		DepthFormat:      "Depth24Plus",
	}

	if !m.Add(v3) {
		t.Fatal("Add(v3) = false, want true")
	}
	if !m.Add(v1) {
		t.Fatal("Add(v1) = false, want true")
	}
	if m.Add(v1) {
		t.Fatal("duplicate Add(v1) = true, want false")
	}

	other := render3d.NewPipelineManifest()
	other.Add(v2)
	other.Add(v1)
	if added := m.Merge(other); added != 1 {
		t.Fatalf("Merge added = %d, want 1", added)
	}

	enc1, err := render3d.EncodePipelineManifest(m)
	if err != nil {
		t.Fatalf("EncodePipelineManifest: %v", err)
	}
	parsed, err := render3d.ParsePipelineManifest(enc1)
	if err != nil {
		t.Fatalf("ParsePipelineManifest: %v", err)
	}
	enc2, err := render3d.EncodePipelineManifest(parsed)
	if err != nil {
		t.Fatalf("EncodePipelineManifest(parsed): %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("round-trip mismatch:\n--- enc1 ---\n%s\n--- enc2 ---\n%s", enc1, enc2)
	}

	// MarshalYAML rejects Version: 0 consistently with EncodePipelineManifest.
	zeroManifest := render3d.PipelineManifest{}
	if _, err := yaml.Marshal(zeroManifest); !errors.Is(err, render3d.ErrInvalidPipelineManifest) {
		t.Fatalf("yaml.Marshal(zero version) err = %v, want ErrInvalidPipelineManifest", err)
	}
	if _, err := render3d.EncodePipelineManifest(&zeroManifest); !errors.Is(err, render3d.ErrInvalidPipelineManifest) {
		t.Fatalf("EncodePipelineManifest(zero version) err = %v, want ErrInvalidPipelineManifest", err)
	}

	// MarshalYAML directly produces identical bytes regardless of insertion order.
	mRev := render3d.NewPipelineManifest()
	mRev.AppKey = "demo-1.0.0+abc123"
	mRev.Add(v2)
	mRev.Add(v1)
	mRev.Add(v3)
	rawA, err := yaml.Marshal(*m)
	if err != nil {
		t.Fatalf("yaml.Marshal(m): %v", err)
	}
	rawB, err := yaml.Marshal(*mRev)
	if err != nil {
		t.Fatalf("yaml.Marshal(mRev): %v", err)
	}
	if !bytes.Equal(rawA, rawB) {
		t.Fatalf("MarshalYAML not deterministic across insertion orders:\n%s\nvs\n%s", rawA, rawB)
	}

	// Disk SavePipelineManifest / LoadPipelineManifest lossless round-trip with 0644 mode.
	outPath := filepath.Join(t.TempDir(), "sub", "scene"+render3d.PipelineManifestExt)
	if err := render3d.SavePipelineManifest(outPath, m); err != nil {
		t.Fatalf("SavePipelineManifest: %v", err)
	}
	if info, err := os.Stat(outPath); err != nil {
		t.Fatalf("Stat saved manifest: %v", err)
	} else if perm := info.Mode().Perm(); perm != 0o644 && runtime.GOOS != "windows" { // Windows has no Unix permission bits.
		t.Fatalf("saved manifest mode = %#o, want 0644", perm)
	}
	loaded, err := render3d.LoadPipelineManifest(outPath)
	if err != nil {
		t.Fatalf("LoadPipelineManifest: %v", err)
	}
	m.Sort()
	if !reflect.DeepEqual(loaded, m) {
		t.Fatalf("loaded manifest != original:\ngot:  %+v\nwant: %+v", loaded, m)
	}

	// Any valid AppKey must also be accepted as PipelineCacheOptions.VersionPrefix.
	sr := gpu.NewSoftwareRenderer(4, 4, gpu.FormatUndefined)
	defer sr.Close()
	if _, err := render3d.AttachPipelineCacheWithOptions(nil, sr.Device(), t.TempDir(), render3d.PipelineCacheOptions{
		VersionPrefix: loaded.AppKey,
	}); err != nil {
		t.Fatalf("AttachPipelineCacheWithOptions(AppKey=%q): %v", loaded.AppKey, err)
	}
}

func TestPipelineManifestLoadErrors(t *testing.T) {
	t.Run("unknown field reports loaderr line and wraps ErrInvalidPipelineManifest", func(t *testing.T) {
		data := []byte("version: 1\nvariants:\n  - kind: mesh\n    bogusField: true\n")
		_, err := render3d.ParsePipelineManifest(data)
		loaderrtest.Expect(t, err, "", 4)
		if !errors.Is(err, render3d.ErrInvalidPipelineManifest) {
			t.Fatalf("errors.Is(ErrInvalidPipelineManifest) = false, err = %v", err)
		}
	})

	t.Run("unsupported version reports version field", func(t *testing.T) {
		data := []byte("version: 2\nvariants: []\n")
		_, err := render3d.ParsePipelineManifest(data)
		loaderrtest.ExpectField(t, err, "", data, "version")
		if !errors.Is(err, render3d.ErrInvalidPipelineManifest) {
			t.Fatalf("errors.Is(ErrInvalidPipelineManifest) = false, err = %v", err)
		}
	})

	t.Run("invalid appKey reports appKey field", func(t *testing.T) {
		data := []byte("version: 1\nappKey: v1.\nvariants: []\n")
		_, err := render3d.ParsePipelineManifest(data)
		loaderrtest.ExpectField(t, err, "", data, "appKey")
	})

	t.Run("invalid kind reports variants[0].kind", func(t *testing.T) {
		data := []byte("version: 1\nvariants:\n  - kind: laser_beam\n")
		_, err := render3d.ParsePipelineManifest(data)
		loaderrtest.ExpectField(t, err, "", data, "variants[0].kind")
	})

	t.Run("invalid sampleCount reports variants[0].sampleCount", func(t *testing.T) {
		data := []byte("version: 1\nvariants:\n  - kind: mesh\n    sampleCount: 3\n")
		_, err := render3d.ParsePipelineManifest(data)
		loaderrtest.ExpectField(t, err, "", data, "variants[0].sampleCount")
	})

	t.Run("invalid material feature reports variants[0].materialFeatures[0]", func(t *testing.T) {
		data := []byte("version: 1\nvariants:\n  - kind: mesh\n    materialFeatures:\n      - not_a_feature\n")
		_, err := render3d.ParsePipelineManifest(data)
		loaderrtest.ExpectField(t, err, "", data, "variants[0].materialFeatures[0]")
	})

	t.Run("LoadPipelineManifestFS names file", func(t *testing.T) {
		data := []byte("version: 1\nvariants:\n  - kind: mesh\n    cull: sideways\n")
		fsys := fstest.MapFS{"scenes/main.pipelines.yaml": {Data: data}}
		_, err := render3d.LoadPipelineManifestFS(fsys, "scenes/main.pipelines.yaml")
		loaderrtest.ExpectField(t, err, "scenes/main.pipelines.yaml", data, "variants[0].cull")
	})

	t.Run("empty document rejected", func(t *testing.T) {
		_, err := render3d.ParsePipelineManifest([]byte("   \n"))
		if !errors.Is(err, render3d.ErrInvalidPipelineManifest) {
			t.Fatalf("err = %v, want ErrInvalidPipelineManifest", err)
		}
	})

	t.Run("trailing document rejected", func(t *testing.T) {
		data := []byte("version: 1\nvariants: []\n---\nversion: 1\nvariants: []\n")
		_, err := render3d.ParsePipelineManifest(data)
		if !errors.Is(err, render3d.ErrInvalidPipelineManifest) {
			t.Fatalf("err = %v, want ErrInvalidPipelineManifest", err)
		}
	})
}

func TestAttachPipelineCacheWithOptionsValidation(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(4, 4, gpu.FormatUndefined)
	defer sr.Close()

	if _, err := render3d.AttachPipelineCacheWithOptions(nil, nil, t.TempDir(), render3d.PipelineCacheOptions{}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("nil device err = %v, want ErrDeviceLost", err)
	}
	if _, err := render3d.AttachPipelineCacheWithOptions(nil, sr.Device(), t.TempDir(), render3d.PipelineCacheOptions{MaxDiskBytes: -1}); !errors.Is(err, render3d.ErrInvalidPipelineCache) {
		t.Fatalf("negative MaxDiskBytes err = %v, want ErrInvalidPipelineCache", err)
	}
	for _, bad := range []string{"../escape", "a/b", `a\b`, ".hidden", "v1.", "v1 bad", "CON", "nul", "com1.v2", "LPT9"} {
		if _, err := render3d.AttachPipelineCacheWithOptions(nil, sr.Device(), t.TempDir(), render3d.PipelineCacheOptions{VersionPrefix: bad}); !errors.Is(err, render3d.ErrInvalidPipelineCache) {
			t.Fatalf("VersionPrefix %q err = %v, want ErrInvalidPipelineCache", bad, err)
		}
	}
	// Semver with build metadata '+' is valid.
	if _, err := render3d.AttachPipelineCacheWithOptions(nil, sr.Device(), t.TempDir(), render3d.PipelineCacheOptions{VersionPrefix: "1.2.0+sha9f3a"}); err != nil {
		t.Fatalf("valid VersionPrefix with '+' failed: %v", err)
	}
}

func TestPipelineCacheVersionPrefixIsolationAndObsoletePruning(t *testing.T) {
	root := t.TempDir()

	// Populate v1 cache directory.
	sr1 := gpu.NewSoftwareRenderer(8, 8, gpu.FormatDepth24Plus)
	defer sr1.Close()
	c1, err := render3d.AttachPipelineCacheWithOptions(nil, sr1.Device(), root, render3d.PipelineCacheOptions{
		VersionPrefix: "v1.0.0",
	})
	if err != nil {
		t.Fatalf("Attach v1: %v", err)
	}
	if want := filepath.Join(root, "v1.0.0"); c1.Dir() != want {
		t.Fatalf("v1 dir = %q, want %q", c1.Dir(), want)
	}
	if err := c1.PutBackendBlob("entryA", "metal", bytes.Repeat([]byte("a"), 256)); err != nil {
		t.Fatalf("PutBackendBlob v1: %v", err)
	}

	// Create unrelated sibling directories containing only JSON/BIN files (saves/, config/, locales/)
	// without the cache version marker: PruneObsoleteVersions MUST NEVER delete them.
	for rel, content := range map[string]string{
		"keep-me/notes.txt":    "user",
		"saves/slot1.json":     `{"slot":1}`,
		"config/settings.json": `{"volume":0.8}`,
		"locales/en.json":      `{"hello":"world"}`,
	} {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Open v2 without pruning: isolated from v1, v1 stays intact.
	sr2 := gpu.NewSoftwareRenderer(8, 8, gpu.FormatDepth24Plus)
	defer sr2.Close()
	c2, err := render3d.AttachPipelineCacheWithOptions(nil, sr2.Device(), root, render3d.PipelineCacheOptions{
		VersionPrefix: "v2.0.0",
	})
	if err != nil {
		t.Fatalf("Attach v2: %v", err)
	}
	if want := filepath.Join(root, "v2.0.0"); c2.Dir() != want {
		t.Fatalf("v2 dir = %q, want %q", c2.Dir(), want)
	}
	if _, ok := c2.GetBackendBlob("entryA", "metal"); ok {
		t.Fatal("v2 saw v1 blob; expected VersionPrefix isolation")
	}
	if _, err := os.Stat(filepath.Join(root, "v1.0.0", "entryA.metal.bin")); err != nil {
		t.Fatalf("v1 entry missing without PruneObsoleteVersions: %v", err)
	}

	// Now prune obsolete versions for v2: ONLY marker-managed v1.0.0 is removed; saves/config/locales/keep-me stay untouched.
	stats, err := render3d.PrunePipelineCache(root, render3d.PipelineCacheOptions{
		VersionPrefix:         "v2.0.0",
		PruneObsoleteVersions: true,
	})
	if err != nil {
		t.Fatalf("PrunePipelineCache: %v", err)
	}
	if stats.RemovedVersions != 1 {
		t.Fatalf("RemovedVersions = %d, want 1", stats.RemovedVersions)
	}
	if _, err := os.Stat(filepath.Join(root, "v1.0.0")); !os.IsNotExist(err) {
		t.Fatalf("v1.0.0 still exists after PruneObsoleteVersions: err=%v", err)
	}
	for _, kept := range []string{"keep-me/notes.txt", "saves/slot1.json", "config/settings.json", "locales/en.json"} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(kept))); err != nil {
			t.Fatalf("unrelated file %s was deleted: %v", kept, err)
		}
	}
}

func TestPipelineCacheLRUPruningBoundsDiskSizeWithoutCorruptingActiveEntries(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().Truncate(time.Second)

	writeEntry := func(key string, jsonBytes, binBytes int, age time.Duration) {
		t.Helper()
		jPath := filepath.Join(dir, key+".json")
		bPath := filepath.Join(dir, key+".metal.bin")
		if err := os.WriteFile(jPath, bytes.Repeat([]byte("j"), jsonBytes), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(bPath, bytes.Repeat([]byte("b"), binBytes), 0o644); err != nil {
			t.Fatal(err)
		}
		ts := now.Add(-age)
		if err := os.Chtimes(jPath, ts, ts); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(bPath, ts, ts); err != nil {
			t.Fatal(err)
		}
	}

	// Three entries of 400 bytes each (total 1200 bytes), oldest -> newest: old, mid, newest.
	writeEntry("aaa_old", 200, 200, 3*time.Hour)
	writeEntry("bbb_mid", 200, 200, 2*time.Hour)
	writeEntry("ccc_new", 200, 200, 1*time.Hour)

	// In-flight temp files must be ignored and preserved untouched.
	tmpInFlight := filepath.Join(dir, ".nsgo-gpu-cache-inflight")
	if err := os.WriteFile(tmpInFlight, bytes.Repeat([]byte("t"), 500), 0o644); err != nil {
		t.Fatal(err)
	}
	tmpSuffix := filepath.Join(dir, "writing.tmp")
	if err := os.WriteFile(tmpSuffix, bytes.Repeat([]byte("x"), 500), 0o644); err != nil {
		t.Fatal(err)
	}

	// Bound disk size to 850 bytes -> evicts aaa_old (both .json and .bin), keeps bbb_mid and ccc_new (800 bytes).
	stats, err := render3d.PrunePipelineCache(dir, render3d.PipelineCacheOptions{
		MaxDiskBytes: 850,
	})
	if err != nil {
		t.Fatalf("PrunePipelineCache: %v", err)
	}
	if stats.TotalBytesBefore != 1200 {
		t.Fatalf("TotalBytesBefore = %d, want 1200", stats.TotalBytesBefore)
	}
	if stats.TotalBytesAfter != 800 || stats.TotalBytesAfter > 850 {
		t.Fatalf("TotalBytesAfter = %d, want 800 (<= 850)", stats.TotalBytesAfter)
	}
	if stats.EvictedFiles != 2 || stats.EvictedBytes != 400 || stats.KeptFiles != 4 {
		t.Fatalf("unexpected prune stats: %+v", stats)
	}

	// Verify oldest entry fully evicted (both json and bin), newer entries intact, temp files untouched.
	for _, gone := range []string{"aaa_old.json", "aaa_old.metal.bin"} {
		if _, err := os.Stat(filepath.Join(dir, gone)); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be evicted", gone)
		}
	}
	for _, kept := range []string{"bbb_mid.json", "bbb_mid.metal.bin", "ccc_new.json", "ccc_new.metal.bin", ".nsgo-gpu-cache-inflight", "writing.tmp"} {
		if _, err := os.Stat(filepath.Join(dir, kept)); err != nil {
			t.Fatalf("expected %s to remain intact: %v", kept, err)
		}
	}
}

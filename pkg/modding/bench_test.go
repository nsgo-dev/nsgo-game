package modding

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

func setupBenchMods(b *testing.B, count int) (*Manager, func()) {
	b.Helper()
	dir := b.TempDir()
	for i := range count {
		modDir := filepath.Join(dir, fmt.Sprintf("mod-%02d", i))
		spriteDir := filepath.Join(modDir, "assets", "sprites", fmt.Sprintf("layer%d", i))
		if err := os.MkdirAll(spriteDir, 0o755); err != nil {
			b.Fatal(err)
		}
		manifest := fmt.Sprintf("manifestVersion: 2\nid: mod-%02d\nname: Mod %02d\nversion: 1.0.0\ncontributes:\n  assets: assets\n", i, i)
		if err := os.WriteFile(filepath.Join(modDir, "mod.yaml"), []byte(manifest), 0o644); err != nil {
			b.Fatal(err)
		}
		for j := range 4 {
			p := filepath.Join(spriteDir, fmt.Sprintf("item%d.txt", j))
			if err := os.WriteFile(p, []byte("payload"), 0o644); err != nil {
				b.Fatal(err)
			}
		}
	}

	root := core.NewRoot(core.RootOptions{})
	mgr := NewManager(root, ManagerOptions{})
	if _, err := mgr.Discover(dir); err != nil {
		root.Dispose()
		b.Fatalf("Discover: %v", err)
	}
	if err := mgr.LoadAll(); err != nil {
		root.Dispose()
		b.Fatalf("LoadAll: %v", err)
	}
	return mgr, func() {
		mgr.Close()
		root.Dispose()
	}
}

func BenchmarkContentOverlayStatMiss(b *testing.B) {
	mgr, cleanup := setupBenchMods(b, 8)
	defer cleanup()
	cfs := mgr.ContentFS()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, err := fs.Stat(cfs, "assets/sprites/missing/deep/path.png")
		if !errors.Is(err, fs.ErrNotExist) {
			b.Fatalf("expected ErrNotExist, got %v", err)
		}
	}
}

func BenchmarkContentOverlayStatHit(b *testing.B) {
	mgr, cleanup := setupBenchMods(b, 8)
	defer cleanup()
	cfs := mgr.ContentFS()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := fs.Stat(cfs, "assets/sprites/layer0/item0.txt"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkContentOverlayOpenMiss(b *testing.B) {
	mgr, cleanup := setupBenchMods(b, 8)
	defer cleanup()
	cfs := mgr.ContentFS()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, err := cfs.Open("assets/sprites/missing/deep/path.png")
		if !errors.Is(err, fs.ErrNotExist) {
			b.Fatalf("expected ErrNotExist, got %v", err)
		}
	}
}

func BenchmarkContentOverlayOpenHit(b *testing.B) {
	mgr, cleanup := setupBenchMods(b, 8)
	defer cleanup()
	cfs := mgr.ContentFS()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		f, err := cfs.Open("assets/sprites/layer0/item0.txt")
		if err != nil {
			b.Fatal(err)
		}
		_ = f.Close()
	}
}

func BenchmarkManagerStep(b *testing.B) {
	root := core.NewRoot(core.RootOptions{})
	mgr := NewManager(root, ManagerOptions{})
	defer func() {
		mgr.Close()
		root.Dispose()
	}()

	var sink float64
	for i := range 8 {
		id := fmt.Sprintf("mod-%02d", i)
		var modScope *core.Scope
		root.Run(func() {
			modScope = root.Child()
		})
		api := &ModAPI{
			manifest:   ModManifest{ID: id, Name: id, Version: "1.0.0"},
			manager:    mgr,
			scope:      modScope,
			eventHooks: map[string][]*eventHook{},
		}
		for range 4 {
			if _, err := api.OnStep(func(dt float64) { sink += dt }); err != nil {
				b.Fatal(err)
			}
		}
		mgr.mods[id] = &managedMod{
			manifest: api.manifest,
			state:    StateLoaded,
			enabled:  true,
			order:    i,
			scope:    modScope,
			api:      api,
		}
		mgr.order = append(mgr.order, id)
	}

	dt := 16 * time.Millisecond
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		mgr.Step(dt)
	}
	_ = sink
}

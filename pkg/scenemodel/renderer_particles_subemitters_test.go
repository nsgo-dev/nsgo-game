package scenemodel

import (
	"encoding/binary"
	"math"
	"slices"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// subEmitterHierarchy is reproduction 2 of #4578 with the blends given: a parent whose AtStart rule spawns four children per particle from a sphere, the children with their own blend and flipbook.
func subEmitterHierarchy(parent, child particles.ParticleBlendMode, childFlipbook particles.Flipbook3D) particles.Emitter3DConfig {
	return particles.Emitter3DConfig{
		Blend: parent, MaxParticles: 16, LifetimeMin: time.Hour, LifetimeMax: time.Hour, SizeMin: 0.5, SizeMax: 0.5, Seed: 4578,
		SubEmitters: []particles.SubEmitterRule3D{{
			Mode: particles.SubEmitterAtStart, Amount: 4,
			Config: particles.Emitter3DConfig{
				Blend: child, MaxParticles: 64, LifetimeMin: time.Hour, LifetimeMax: time.Hour, SizeMin: 0.2, SizeMax: 0.2,
				Shape: particles.Sphere(2), Flipbook: childFlipbook,
			},
		}},
	}
}

type wantParticleDraw struct {
	name     string
	blend    particles.ParticleBlendMode
	flipbook bool
	count    int
}

func checkParticleDraws(t *testing.T, got []particleDraw, want []wantParticleDraw) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%d particle draws, want %d (one per emitter of the hierarchy)", len(got), len(want))
	}
	for i, w := range want {
		g := got[i]
		if g.name != w.name || g.blend != w.blend || g.flipbook != w.flipbook || g.count != w.count {
			t.Fatalf("draw %d = {%s %s flipbook=%v count=%d}, want {%s %s flipbook=%v count=%d}", i, g.name, g.blend, g.flipbook, g.count, w.name, w.blend, w.flipbook, w.count)
		}
	}
	if got[0].pipe == got[1].pipe {
		t.Fatal("parent and child draws share one pipeline")
	}
}

func recordParticleScene(t *testing.T, sr *gpu.SoftwareRenderer, r *Renderer) {
	t.Helper()
	enc := sr.Device().BeginEncoder()
	r.RecordScene(enc, gpu.RenderPassDesc{
		Label:            "particles3d.subemitters",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1},
	})
	sr.Device().Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
}

func TestRendererDrawsEachSubEmitterWithItsOwnMaterial(t *testing.T) {
	const width, height = 32, 32
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 10}, 4, 1, 0.1, 50)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

	t.Run("scene_alpha_parent_additive_flipbook_child", func(t *testing.T) {
		fsys := fstest.MapFS{
			"fx/smoke.particles3d.yaml": {Data: []byte("version: 1\nblend: alpha\nmaxParticles: 16\nlifetimeMin: 1h\nlifetimeMax: 1h\n")},
		}
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{
				ID:          "smoke",
				Particles3D: &sceneformat.Particles3DRef{File: "fx/smoke.particles3d.yaml"},
			}}}},
		}
		built, err := Build(doc, scene3d.NewScene().Root(), NewAssets(fsys))
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		em := built.Emitter3D("smoke").Emitter
		em.ReloadConfig(subEmitterHierarchy(particles.BlendAlpha, particles.BlendAdditive, particles.Flipbook3D{Columns: 4, Rows: 4}))
		em.Burst(4)

		sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		t.Cleanup(func() { _ = r.Close() })
		r.SetViewport(width, height)
		stats, err := r.PrepareScene(cam)
		if err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		checkParticleDraws(t, r.particleSceneDraws, []wantParticleDraw{
			{"smoke", particles.BlendAlpha, false, 4},
			{"smoke.sub1", particles.BlendAdditive, true, 16},
		})
		if stats.Particles != 20 || stats.TransparentDraws != 2 {
			t.Fatalf("stats = %+v, want Particles=20 TransparentDraws=2", stats)
		}
		if got := particlePipelineKeyName(r.particleSceneDraws[1].blend, r.particleSceneDraws[1].flipbook); got != "particles3d.additive.flipbook" {
			t.Fatalf("child pipeline key = %q, want particles3d.additive.flipbook", got)
		}
		recordParticleScene(t, sr, r)
	})

	t.Run("external_additive_parent_sorted_alpha_child", func(t *testing.T) {
		built, err := Build(&sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "main"}}}, scene3d.NewNode("root"), nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		e := particles.NewEmitter3D(subEmitterHierarchy(particles.BlendAdditive, particles.BlendAlpha, particles.Flipbook3D{}))
		e.Burst(4)

		sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		t.Cleanup(func() { _ = r.Close() })
		r.SetViewport(width, height)
		r.SetParticles3D(e)
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		checkParticleDraws(t, r.particleDraws, []wantParticleDraw{
			{"particles3d[0]", particles.BlendAdditive, false, 4},
			{"particles3d[0].sub1", particles.BlendAlpha, false, 16},
		})
		recordParticleScene(t, sr, r)

		// The renderer sorted the alpha child back to front, and the order holds until the next Step: the camera looks down -Z, so Z rises.
		data := e.Children()[0].AppendOwnInstances(nil, cam.Right(), cam.Up())
		if len(data) != 16*particles.ParticleInstanceStride {
			t.Fatalf("child packs %d bytes, want %d", len(data), 16*particles.ParticleInstanceStride)
		}
		zs := make([]float32, 16)
		for i := range zs {
			zs[i] = math.Float32frombits(binary.LittleEndian.Uint32(data[i*particles.ParticleInstanceStride+8:]))
		}
		if !slices.IsSorted(zs) || zs[0] == zs[15] {
			t.Fatalf("alpha child instance depths along Z = %v, want them sorted back to front", zs)
		}
	})
}

func TestRendererDirtyParticleStagesIncludeSubEmitterChildren(t *testing.T) {
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 10}, 4, 1, 0.1, 50)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	for _, tc := range []struct {
		name          string
		parent, child particles.ParticleBlendMode
	}{
		{"opaque_child_of_alpha_root", particles.BlendAlpha, particles.BlendOpaque},
		{"alpha_child_of_opaque_root", particles.BlendOpaque, particles.BlendAlpha},
	} {
		t.Run(tc.name, func(t *testing.T) {
			built, err := Build(&sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "main"}}}, scene3d.NewNode("root"), nil)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
			t.Cleanup(sr.Close)
			r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
			if err != nil {
				t.Fatalf("NewRenderer: %v", err)
			}
			t.Cleanup(func() { _ = r.Close() })
			r.SetViewport(32, 32)
			if _, err := r.PrepareScene(cam); err != nil {
				t.Fatalf("PrepareScene: %v", err)
			}

			// Set after Prepare, so the stage checks answer from the dirty emitters before the sync uploads them.
			e := particles.NewEmitter3D(subEmitterHierarchy(tc.parent, tc.child, particles.Flipbook3D{}))
			e.Burst(4)
			r.SetParticles3D(e)
			if !r.particlesDirty {
				t.Fatal("SetParticles3D after Prepare did not mark the particles dirty")
			}
			dirtyOpaque, dirtyTransparent := r.hasOpaqueParticles(), r.hasParticles()
			r.syncDirtyParticles()
			if err := r.particleSyncErr; err != nil {
				t.Fatalf("sync: %v", err)
			}
			if r.particlesDirty || len(r.particleDraws) != 2 {
				t.Fatalf("after sync dirty=%v with %d draws, want clean with the root and child draws", r.particlesDirty, len(r.particleDraws))
			}
			syncedOpaque, syncedTransparent := r.hasOpaqueParticles(), r.hasParticles()
			if !syncedOpaque || !syncedTransparent {
				t.Fatalf("synced stages opaque=%v transparent=%v, want both", syncedOpaque, syncedTransparent)
			}
			if dirtyOpaque != syncedOpaque || dirtyTransparent != syncedTransparent {
				t.Fatalf("dirty stages opaque=%v transparent=%v, want the synced opaque=%v transparent=%v", dirtyOpaque, dirtyTransparent, syncedOpaque, syncedTransparent)
			}
		})
	}
}

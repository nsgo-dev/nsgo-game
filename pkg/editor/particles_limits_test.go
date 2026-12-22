package editor_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestParticleEditorEnforcesExportedCeilings(t *testing.T) {
	ed, err := editor.New(editor.DefaultSceneDoc(), sceneformat.AtlasMap{})
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.NewParticleEmitter(); err != nil {
		t.Fatal(err)
	}

	// Rate bounds.
	if err := ed.SetParticleRate(-1); err == nil {
		t.Fatal("SetParticleRate(-1) succeeded, want error")
	}
	if err := ed.SetParticleRate(particles.MaxRateLimit + 1); err == nil {
		t.Fatal("SetParticleRate(MaxRateLimit+1) succeeded, want error")
	}
	if err := ed.SetParticleRate(particles.MaxRateLimit); err != nil {
		t.Fatalf("SetParticleRate(MaxRateLimit): %v", err)
	}

	// MaxParticles bounds.
	if err := ed.SetParticleMaxParticles(-1); err == nil {
		t.Fatal("SetParticleMaxParticles(-1) succeeded, want error")
	}
	if err := ed.SetParticleMaxParticles(particles.MaxParticlesLimit + 1); err == nil {
		t.Fatal("SetParticleMaxParticles(MaxParticlesLimit+1) succeeded, want error")
	}
	if err := ed.SetParticleMaxParticles(particles.MaxParticlesLimit); err != nil {
		t.Fatalf("SetParticleMaxParticles(MaxParticlesLimit): %v", err)
	}

	// Burst bounds.
	if err := ed.AddParticleBurst(particles.Burst{Count: -1}); err == nil {
		t.Fatal("AddParticleBurst(Count:-1) succeeded, want error")
	}
	if err := ed.AddParticleBurst(particles.Burst{Count: particles.MaxParticlesLimit + 1}); err == nil {
		t.Fatal("AddParticleBurst(Count:MaxParticlesLimit+1) succeeded, want error")
	}
	if err := ed.AddParticleBurst(particles.Burst{Count: 1, CountMax: particles.MaxParticlesLimit + 1}); err == nil {
		t.Fatal("AddParticleBurst(CountMax:MaxParticlesLimit+1) succeeded, want error")
	}
	if err := ed.AddParticleBurst(particles.Burst{Time: 0, Count: particles.MaxParticlesLimit, Cycles: 1, Interval: time.Second}); err != nil {
		t.Fatalf("AddParticleBurst(MaxParticlesLimit): %v", err)
	}
	if err := ed.SetParticleBurst(0, particles.Burst{Count: particles.MaxParticlesLimit + 1}); err == nil {
		t.Fatal("SetParticleBurst(MaxParticlesLimit+1) succeeded, want error")
	}

	// Trail bounds.
	if err := ed.SetParticleTrail(&particles.TrailConfig{MaxPoints: particles.MaxTrailPointsLimit + 1}); err == nil {
		t.Fatal("SetParticleTrail(MaxTrailPointsLimit+1) succeeded, want error")
	}
	if err := ed.SetParticleTrail(&particles.TrailConfig{MaxPoints: particles.MaxTrailPointsLimit}); err != nil {
		t.Fatalf("SetParticleTrail(MaxTrailPointsLimit): %v", err)
	}

	// Sub-emitter bounds.
	if err := ed.AddParticleSubEmitter(particles.SubEmitterRule{Trigger: particles.TriggerOnDeath, BurstCount: -1}); err == nil {
		t.Fatal("AddParticleSubEmitter(BurstCount:-1) succeeded, want error")
	}
	if err := ed.AddParticleSubEmitter(particles.SubEmitterRule{Trigger: particles.TriggerOnDeath, BurstCount: particles.MaxParticlesLimit + 1}); err == nil {
		t.Fatal("AddParticleSubEmitter(MaxParticlesLimit+1) succeeded, want error")
	}
	if err := ed.AddParticleSubEmitter(particles.SubEmitterRule{Trigger: particles.TriggerOnDeath, BurstCount: particles.MaxParticlesLimit}); err != nil {
		t.Fatalf("AddParticleSubEmitter(MaxParticlesLimit): %v", err)
	}
	if err := ed.SetParticleSubEmitter(0, particles.TriggerOnDeath, particles.MaxParticlesLimit+1, 0); err == nil {
		t.Fatal("SetParticleSubEmitter(MaxParticlesLimit+1) succeeded, want error")
	}
}

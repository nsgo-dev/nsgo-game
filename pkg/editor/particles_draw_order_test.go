package editor_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
)

func TestEditorParticleDrawOrderAndZ(t *testing.T) {
	ed, err := editor.New(nil, nil)
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	if err := ed.OpenParticleEmitterYAML([]byte("version: 1\nz: 3\n")); err != nil {
		t.Fatalf("OpenParticleEmitterYAML: %v", err)
	}
	if err := ed.SetParticleDrawOrder(particles.DrawOrderYoungestFirst); err != nil {
		t.Fatalf("SetParticleDrawOrder: %v", err)
	}
	if err := ed.SetParticleZ(12); err != nil {
		t.Fatalf("SetParticleZ: %v", err)
	}
	cfg := ed.ParticleEmitter()
	if cfg == nil {
		t.Fatal("ParticleEmitter() returned nil")
	}
	if cfg.DrawOrder != particles.DrawOrderYoungestFirst {
		t.Fatalf("ParticleEmitter().DrawOrder = %v, want youngestFirst", cfg.DrawOrder)
	}
	if cfg.Z != 12 {
		t.Fatalf("ParticleEmitter().Z = %d, want 12", cfg.Z)
	}
}

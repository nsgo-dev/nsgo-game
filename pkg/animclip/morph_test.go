package animclip_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestMorphPropertyLookupGetSetAndCollision(t *testing.T) {
	p, err := animclip.Lookup(nil, "morph.thin")
	if err != nil {
		t.Fatalf("Lookup(nil, morph.thin): %v", err)
	}
	if p.Kind != animclip.KindFloat || p.IsComponent() {
		t.Fatalf("Lookup morph.thin = %+v, want non-component KindFloat", p)
	}

	if _, err := animclip.Lookup(nil, "morph."); err == nil {
		t.Fatal("Lookup(nil, morph.) succeeded, want error")
	}

	reg := sceneformat.NewComponentRegistry()
	if err := reg.Register(sceneformat.ComponentType{
		Name:   "morph",
		Fields: []sceneformat.Field{{Name: "thin", Kind: sceneformat.FieldFloat}},
	}); err != nil {
		t.Fatalf("Register morph component: %v", err)
	}
	if _, err := animclip.Lookup(reg, "morph.thin"); err == nil {
		t.Fatal("Lookup with registered morph component succeeded, want collision error")
	}

	obj := &sceneformat.ObjectDoc{ID: "cube", Model: "models/AnimatedMorphCube.glb"}
	if got, err := p.Get(obj, nil); err != nil || got != 0 {
		t.Fatalf("Get unset morph.thin = (%v, %v), want (0, nil)", got, err)
	}
	p.Set(obj, 0.75)
	if got, err := p.Get(obj, nil); err != nil || got != 0.75 {
		t.Fatalf("Get after Set(0.75) = (%v, %v), want (0.75, nil)", got, err)
	}
	if obj.MorphWeights["thin"] != 0.75 {
		t.Fatalf("obj.MorphWeights[thin] = %v, want 0.75", obj.MorphWeights["thin"])
	}

	clip := &resource.Animation{
		Header: resource.NewHeader(resource.KindAnimation),
		Length: 2,
		Tracks: []resource.Track{{
			Target:   "cube",
			Property: "morph.thin",
			Keys:     []resource.Key{{Time: 0, Value: 0}, {Time: 2, Value: 1}},
		}},
	}
	if err := animclip.Check(clip, nil); err != nil {
		t.Fatalf("Check morph clip: %v", err)
	}
}

package resource_test

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
)

const kindDialogueGraph resource.Kind = "dialoguekit.graph"

type dialogueGraph struct {
	resource.Header `yaml:",inline"`
	Entry           string         `yaml:"entry"`
	Nodes           []dialogueNode `yaml:"nodes,omitempty"`
}

type dialogueNode struct {
	ID   string `yaml:"id"`
	Text string `yaml:"text"`
}

func (g *dialogueGraph) Kind() resource.Kind { return kindDialogueGraph }

func (g *dialogueGraph) Validate() error {
	if g == nil {
		return errors.New("dialoguekit: nil graph")
	}
	if err := g.Header.Validate(kindDialogueGraph); err != nil {
		return err
	}
	if g.Entry == "" {
		return loaderr.Errorf("entry", "set entry to the starting dialogue node ID", "dialoguekit: graph entry is required")
	}
	return nil
}

type wrongKindResource struct {
	resource.Header `yaml:",inline"`
}

func (w *wrongKindResource) Kind() resource.Kind { return "otherkit.wrong" }
func (w *wrongKindResource) Validate() error     { return nil }

type barePluginResource struct {
	resource.Header `yaml:",inline"`
	Value           int `yaml:"value"`
}

func (b *barePluginResource) Kind() resource.Kind { return "barekit.item" }

// Intentionally omits Header.Validate to prove Parse and Encode still enforce version and uid rules.
func (b *barePluginResource) Validate() error { return nil }

func TestRegisterKindParseEncodeAndLibraryReload(t *testing.T) {
	if err := resource.RegisterKind(resource.KindSpec{
		Kind: kindDialogueGraph,
		New:  func(h resource.Header) resource.Resource { return &dialogueGraph{Header: h} },
	}); err != nil {
		t.Fatalf("RegisterKind: %v", err)
	}

	if _, ok := resource.LookupKind(kindDialogueGraph); !ok {
		t.Fatalf("LookupKind(%q) = false, want true", kindDialogueGraph)
	}
	if !slices.Contains(resource.Kinds(), kindDialogueGraph) {
		t.Fatalf("Kinds() = %v, missing %q", resource.Kinds(), kindDialogueGraph)
	}

	// Duplicate registration fails.
	if err := resource.RegisterKind(resource.KindSpec{
		Kind: kindDialogueGraph,
		New:  func(h resource.Header) resource.Resource { return &dialogueGraph{Header: h} },
	}); err == nil {
		t.Fatal("duplicate RegisterKind succeeded")
	}

	// New returns a populated Header and right concrete type.
	empty, err := resource.New(kindDialogueGraph)
	if err != nil {
		t.Fatalf("New(%q): %v", kindDialogueGraph, err)
	}
	if _, ok := empty.(*dialogueGraph); !ok {
		t.Fatalf("New(%q) returned %T, want *dialogueGraph", kindDialogueGraph, empty)
	}

	raw := []byte("type: dialoguekit.graph\nversion: 1\nuid: dg00000000001\nentry: intro\nnodes:\n  - id: intro\n    text: Hello\n")
	parsed, err := resource.Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	g, ok := parsed.(*dialogueGraph)
	if !ok {
		t.Fatalf("Parse returned %T, want *dialogueGraph", parsed)
	}
	if g.UID != "dg00000000001" || g.Entry != "intro" || len(g.Nodes) != 1 || g.Nodes[0].Text != "Hello" {
		t.Fatalf("unexpected parsed graph: %+v", g)
	}

	encoded, err := resource.Encode(g)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Equal(encoded, raw) {
		t.Fatalf("round-trip mismatch:\n--- want\n%s\n--- got\n%s", raw, encoded)
	}

	// ParseAs works and names registered kind on type mismatch.
	if _, err := resource.ParseAs[*dialogueGraph](raw); err != nil {
		t.Fatalf("ParseAs[*dialogueGraph]: %v", err)
	}
	if _, err := resource.ParseAs[*dialogueGraph](readTestdata(t, "stone.material.yaml")); err == nil || !strings.Contains(err.Error(), string(kindDialogueGraph)) {
		t.Fatalf("ParseAs mismatch = %v, want %q in message", err, kindDialogueGraph)
	}

	// Strict decoding refuses unknown fields on plugin kinds.
	badField := []byte("type: dialoguekit.graph\nversion: 1\nentry: intro\nunknownField: 42\n")
	if _, err := resource.Parse(badField); err == nil || !strings.Contains(err.Error(), "unknownField") {
		t.Fatalf("Parse unknown field = %v, want error naming unknownField", err)
	}

	// Version and UID rules apply even if a plugin's Validate does not check Header.
	if err := resource.RegisterKind(resource.KindSpec{
		Kind: "barekit.item",
		New:  func(h resource.Header) resource.Resource { return &barePluginResource{Header: h} },
	}); err != nil {
		t.Fatalf("RegisterKind(barekit.item): %v", err)
	}
	if _, err := resource.Parse([]byte("type: barekit.item\nversion: 2\nvalue: 1\n")); err == nil || !strings.Contains(err.Error(), "unsupported version 2") {
		t.Fatalf("Parse bad version = %v, want unsupported version 2", err)
	}
	if _, err := resource.Parse([]byte("type: barekit.item\nversion: 1\nuid: bad\nvalue: 1\n")); err == nil || !strings.Contains(err.Error(), "uid") {
		t.Fatalf("Parse bad uid = %v, want uid error", err)
	}
	if _, err := resource.Encode(&barePluginResource{Header: resource.Header{Type: "barekit.item", Version: 1, UID: "bad"}}); err == nil || !strings.Contains(err.Error(), "uid") {
		t.Fatalf("Encode bad uid = %v, want uid error", err)
	}

	// Library.Load, LoadAs, and Reload work in place for a registered kind.
	fsys := fstest.MapFS{
		"dialogue/intro.graph.yaml": &fstest.MapFile{Data: raw},
	}
	lib := resource.NewLibrary(fsys)
	loaded, err := lib.Load("dialogue/intro.graph.yaml")
	if err != nil {
		t.Fatalf("Library.Load: %v", err)
	}
	gPtr, err := resource.LoadAs[*dialogueGraph](lib, "dialogue/intro.graph.yaml")
	if err != nil {
		t.Fatalf("Library.LoadAs: %v", err)
	}
	if gPtr != loaded {
		t.Fatal("Library.LoadAs returned a different pointer than Library.Load")
	}

	updated := []byte("type: dialoguekit.graph\nversion: 1\nuid: dg00000000001\nentry: chapter2\nnodes:\n  - id: chapter2\n    text: Welcome back\n")
	reloaded, err := lib.Reload("dialogue/intro.graph.yaml", updated)
	if err != nil || !reloaded {
		t.Fatalf("Library.Reload = (%v, %v), want (true, nil)", reloaded, err)
	}
	if gPtr.Entry != "chapter2" || len(gPtr.Nodes) != 1 || gPtr.Nodes[0].Text != "Welcome back" {
		t.Fatalf("in-place reload did not update existing pointer: %+v", gPtr)
	}
	if lib.Revision() != 1 {
		t.Fatalf("Library.Revision() = %d, want 1", lib.Revision())
	}

	// Failed reload keeps previous value intact.
	if _, err := lib.Reload("dialogue/intro.graph.yaml", []byte("type: dialoguekit.graph\nversion: 1\n")); err == nil {
		t.Fatal("Reload with invalid plugin resource succeeded")
	}
	if gPtr.Entry != "chapter2" {
		t.Fatalf("failed reload mutated graph: %+v", gPtr)
	}
}

func TestRegisterKindValidationAndUnregisteredError(t *testing.T) {
	okNew := func(h resource.Header) resource.Resource { return &dialogueGraph{Header: h} }
	cases := []struct {
		name string
		spec resource.KindSpec
		want string
	}{
		{"built-in material", resource.KindSpec{Kind: resource.KindMaterial, New: okNew}, "built-in"},
		{"built-in busLayout", resource.KindSpec{Kind: resource.KindBusLayout, New: okNew}, "built-in"},
		{"missing dot", resource.KindSpec{Kind: "graph", New: okNew}, "namespaced"},
		{"empty prefix", resource.KindSpec{Kind: ".graph", New: okNew}, "plugin prefix"},
		{"uppercase prefix", resource.KindSpec{Kind: "DialogueKit.graph", New: okNew}, "plugin prefix"},
		{"empty local", resource.KindSpec{Kind: "dialoguekit.", New: okNew}, "local name"},
		{"nil constructor", resource.KindSpec{Kind: "validkit.nilnew", New: nil}, "must not be nil"},
		{"constructor returns nil", resource.KindSpec{Kind: "validkit.retnil", New: func(resource.Header) resource.Resource { return nil }}, "returned nil"},
		{"constructor wrong kind", resource.KindSpec{Kind: "validkit.wrongkind", New: func(h resource.Header) resource.Resource { return &wrongKindResource{Header: h} }}, "Kind()"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := resource.RegisterKind(tc.spec)
			if err == nil {
				t.Fatalf("RegisterKind(%q) succeeded, want error containing %q", tc.spec.Kind, tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("RegisterKind(%q) = %q, want substring %q", tc.spec.Kind, err.Error(), tc.want)
			}
		})
	}

	// Unregistered namespaced kind names both the kind and plugin prefix instead of saying "unknown type".
	doc := []byte("type: lootkit.table\nversion: 1\n")
	_, err := resource.Parse(doc)
	if err == nil {
		t.Fatal("Parse succeeded for unregistered plugin kind")
	}
	if !strings.Contains(err.Error(), "lootkit.table") || !strings.Contains(err.Error(), "lootkit") {
		t.Fatalf("Parse error = %q, want kind and plugin prefix", err.Error())
	}
	if strings.Contains(err.Error(), "unknown type") {
		t.Fatalf("Parse error = %q, should not say unknown type for missing plugin kind", err.Error())
	}
	loaderrtest.ExpectField(t, err, "", doc, "type")
}

type customGainFX struct{ gain float64 }

func (c customGainFX) ProcessSamples(samples []float64, _, _ int) {
	for i := range samples {
		samples[i] *= c.gain
	}
}

func TestBusLayoutCustomEffectValidationAndEncoding(t *testing.T) {
	const fxName = "resdynakit.compressor"
	if err := sound.RegisterEffect(fxName, func(params map[string]any) (sound.BusEffect, error) {
		ratioRaw, ok := params["ratio"]
		if !ok {
			return nil, loaderr.Errorf("ratio", "set ratio above 1", "ratio is required")
		}
		var ratio float64
		switch v := ratioRaw.(type) {
		case int:
			ratio = float64(v)
		case float64:
			ratio = v
		default:
			return nil, loaderr.Errorf("ratio", "set ratio to a number above 1", "ratio must be a number")
		}
		if ratio <= 1 {
			return nil, loaderr.Errorf("ratio", "set ratio above 1", "ratio %v must be above 1", ratio)
		}
		return customGainFX{gain: 1 / ratio}, nil
	}); err != nil {
		t.Fatalf("RegisterEffect: %v", err)
	}

	// Parse a layout with unsorted params and verify deterministic sorted encoding and DSP execution.
	input := []byte("type: busLayout\nversion: 1\nbuses:\n  - name: sfx\n    effects:\n      - lowPass:\n          cutoffHz: 800\n      - custom:\n          type: resdynakit.compressor\n          params:\n            thresholdDb: -18\n            ratio: 4\n            nested:\n              z: 1\n              a: 2\n")
	res, err := resource.Parse(input)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	layout := res.(*resource.BusLayout)
	chain := layout.Buses[0].Chain()
	if len(chain) != 2 {
		t.Fatalf("len(Chain) = %d, want 2", len(chain))
	}
	samples := []float64{0.8, 0.8}
	chain[1].ProcessSamples(samples, 48000, 2)
	if samples[0] != 0.2 || samples[1] != 0.2 {
		t.Fatalf("custom effect ProcessSamples = %v, want [0.2 0.2]", samples)
	}

	encoded, err := resource.Encode(layout)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	wantEncoded := resource.SchemaComment + "\ntype: busLayout\nversion: 1\nbuses:\n  - name: sfx\n    effects:\n      - lowPass:\n          cutoffHz: 800\n      - custom:\n          type: resdynakit.compressor\n          params:\n            nested:\n              a: 2\n              z: 1\n            ratio: 4\n            thresholdDb: -18\n"
	if string(encoded) != wantEncoded {
		t.Fatalf("Encode mismatch:\n--- want\n%s\n--- got\n%s", wantEncoded, encoded)
	}
	// Second round trip is identical.
	reparsed, err := resource.Parse(encoded)
	if err != nil {
		t.Fatalf("re-Parse: %v", err)
	}
	reencoded, err := resource.Encode(reparsed)
	if err != nil {
		t.Fatalf("re-Encode: %v", err)
	}
	if !bytes.Equal(reencoded, encoded) {
		t.Fatalf("second round trip differed:\n--- first\n%s\n--- second\n%s", encoded, reencoded)
	}

	// Bad params fail at load with field path.
	badParams := []byte("type: busLayout\nversion: 1\nbuses:\n  - name: sfx\n    effects:\n      - custom:\n          type: resdynakit.compressor\n          params:\n            ratio: 0.5\n")
	_, err = resource.Parse(badParams)
	if err == nil {
		t.Fatal("Parse accepted bad custom effect params")
	}
	loaderrtest.ExpectField(t, err, "", badParams, "buses[0].effects[0].custom.params.ratio")

	// Missing plugin effect names both effect and plugin prefix.
	missingFX := []byte("type: busLayout\nversion: 1\nbuses:\n  - name: sfx\n    effects:\n      - custom:\n          type: ghostfx.saturator\n")
	_, err = resource.Parse(missingFX)
	if err == nil {
		t.Fatal("Parse accepted unregistered custom effect")
	}
	if !strings.Contains(err.Error(), "ghostfx.saturator") || !strings.Contains(err.Error(), "ghostfx") {
		t.Fatalf("missing custom effect error = %q, want effect name and plugin prefix", err.Error())
	}
	loaderrtest.ExpectField(t, err, "", missingFX, "buses[0].effects[0].custom.type")

	// Empty custom type fails on custom.type.
	emptyType := []byte("type: busLayout\nversion: 1\nbuses:\n  - name: sfx\n    effects:\n      - custom:\n          params: {ratio: 2}\n")
	_, err = resource.Parse(emptyType)
	if err == nil {
		t.Fatal("Parse accepted empty custom effect type")
	}
	loaderrtest.ExpectField(t, err, "", emptyType, "buses[0].effects[0].custom.type")

	// Two arms set (lowPass + custom) fails.
	bothArms := []byte("type: busLayout\nversion: 1\nbuses:\n  - name: sfx\n    effects:\n      - lowPass: {cutoffHz: 800}\n        custom: {type: resdynakit.compressor, params: {ratio: 2}}\n")
	if _, err := resource.Parse(bothArms); err == nil {
		t.Fatal("Parse accepted both lowPass and custom on one entry")
	}
}

package particles_test

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
)

// wantLoadError fails unless err is a *loaderr.Error at field and line.
func wantLoadError(t *testing.T, err error, field string, line int) {
	t.Helper()
	if err == nil {
		t.Fatalf("got no error, want one at %s (line %d)", field, line)
	}
	le, ok := loaderr.As(err)
	if !ok {
		t.Fatalf("error %v is not a *loaderr.Error", err)
	}
	if le.Field != field || le.Line != line {
		t.Fatalf("error at field %q line %d, want %q line %d: %v", le.Field, le.Line, field, line, err)
	}
}

func TestConfigJSONRefusesUnknownFieldsAndTrailingData(t *testing.T) {
	_, err := particles.UnmarshalConfigJSON([]byte(`{"version":1,"rate":10,"maxParticle":5}`))
	wantLoadError(t, err, "maxParticle", 1)

	for _, tc := range []struct {
		name   string
		decode func([]byte) error
	}{
		{"2D", func(b []byte) error { _, err := particles.UnmarshalConfigJSON(b); return err }},
		{"3D", func(b []byte) error { _, err := particles.UnmarshalConfig3DJSON(b); return err }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.decode([]byte("{\"version\":1,\"rate\":10}\n  \n")); err != nil {
				t.Fatalf("trailing white space refused: %v", err)
			}
			for _, data := range []string{"{\"version\":1,\"rate\":10} garbage", "{\"version\":1,\"rate\":10}\n{\"version\":1}"} {
				err := tc.decode([]byte(data))
				if err == nil {
					t.Fatalf("%q: trailing data accepted", data)
				}
				if le, ok := loaderr.As(err); !ok || le.Line == 0 {
					t.Fatalf("%q: error %v has no line", data, err)
				}
			}
		})
	}
}

func TestConfigYAMLReadsNumbersTheSameWhateverTheOtherKeys(t *testing.T) {
	base := "version: 1\nmaxParticles: 010\nrate: 010\nseed: 010\n"
	a, err := particles.UnmarshalConfigYAML([]byte(base))
	if err != nil {
		t.Fatal(err)
	}
	b, err := particles.UnmarshalConfigYAML([]byte(base + "blend: additive\n"))
	if err != nil {
		t.Fatal(err)
	}
	if a.MaxParticles != b.MaxParticles || a.Rate != b.Rate || a.Seed != b.Seed {
		t.Fatalf("without blend: maxParticles %d rate %g seed %d; with blend: %d, %g, %d", a.MaxParticles, a.Rate, a.Seed, b.MaxParticles, b.Rate, b.Seed)
	}
}

func TestConfigYAMLRefusesInconsistentIndentation(t *testing.T) {
	for name, data := range map[string]string{
		"shape":           "version: 1\nshape:\n  kind: circle\n    radius: 5\n",
		"collision":       "version: 1\ncollision:\n  enabled: true\n    mode: stop\n",
		"curve stop":      "version: 1\nsizeCurve:\n  - t: 0\n      value: 1\n",
		"color stop":      "version: 1\ncolorCurve:\n  - t: 0\n      color: \"#ffffff\"\n",
		"burst":           "version: 1\nbursts:\n  - time: 0s\n      count: 1\n",
		"sub-emitter":     "version: 1\nsubEmitters:\n  - trigger: death\n      burstCount: 1\n",
		"sub-emitter key": "version: 1\nsubEmitters:\n  - config:\n      rate: 1\n     burstCount: 2\n",
	} {
		t.Run(name, func(t *testing.T) {
			for _, extra := range []string{"", "blend: additive\n"} {
				if _, err := particles.UnmarshalConfigYAML([]byte(data + extra)); err == nil {
					t.Fatalf("accepted:\n%s%s", data, extra)
				}
			}
		})
	}
}

// nestedSubEmitterYAML returns a definition whose sub-emitters nest levels deep, each firing on the birth of its parent's particles.
func nestedSubEmitterYAML(levels int) string {
	var b strings.Builder
	b.WriteString("version: 1\nmaxParticles: 4\nlifetimeMin: 1s\nlifetimeMax: 1s\n")
	indent := ""
	for range levels {
		b.WriteString(indent + "subEmitters:\n")
		b.WriteString(indent + "  - trigger: birth\n")
		b.WriteString(indent + "    burstCount: 1\n")
		b.WriteString(indent + "    config:\n")
		indent += "      "
		b.WriteString(indent + "maxParticles: 4\n")
		b.WriteString(indent + "lifetimeMin: 1s\n")
		b.WriteString(indent + "lifetimeMax: 1s\n")
	}
	return b.String()
}

func TestConfigYAMLRefusesSubEmittersDeeperThanTheyFire(t *testing.T) {
	cfg, err := particles.UnmarshalConfigYAML([]byte(nestedSubEmitterYAML(4)))
	if err != nil {
		t.Fatalf("4 levels: %v", err)
	}
	// Every level that loads fires: a burst at the root reaches the deepest sub-emitter.
	e := particles.NewEmitter(cfg)
	e.Burst(1)
	e.Update(16 * time.Millisecond)
	level := e
	for depth := 1; depth <= 4; depth++ {
		children := level.Children()
		if len(children) != 1 || children[0] == nil || children[0].Count() == 0 {
			t.Fatalf("level %d did not fire", depth)
		}
		level = children[0]
	}

	_, err = particles.UnmarshalConfigYAML([]byte(nestedSubEmitterYAML(5)))
	wantLoadError(t, err, "subEmitters[0].config.subEmitters[0].config.subEmitters[0].config.subEmitters[0].config.subEmitters", 33)
	if _, err := particles.MarshalConfigYAML(particles.Config{SubEmitters: []particles.SubEmitterRule{{Config: cfg}}}); err == nil {
		t.Fatal("MarshalConfigYAML saved sub-emitters 5 levels deep")
	}
}

func TestConfig3DLoadErrorsNameTheFieldPath(t *testing.T) {
	_, err := particles.UnmarshalConfig3DYAML([]byte("version: 1\nshape:\n  kind: sphere\n  radius: 1\nsubEmitters:\n  - mode: atEnd\n    amount: 1\n    config:\n      shape:\n        kind: box\n        radius: 2\n"))
	wantLoadError(t, err, "subEmitters[0].config.shape", 9)

	_, err = particles.UnmarshalConfig3DYAML([]byte("version: 1\ncolliders:\n  - kind: plane\n  - kind: plane\n    bounce: -1\n"))
	wantLoadError(t, err, "colliders[1]", 4)

	_, err = particles.UnmarshalEffectYAML([]byte("version: 1\nemitters3d:\n  - config:\n      rate: 1\n  - config:\n      colliders:\n        - kind: plane\n          bounce: -1\n"))
	wantLoadError(t, err, "emitters3d[1].config.colliders[0]", 7)

	_, err = particles.UnmarshalConfig3DYAML([]byte("version: 1\nsubEmitters:\n  - mode: atEnd\n  - mode: sideways\n"))
	wantLoadError(t, err, "subEmitters[1].mode", 4)
}

func TestConfig3DRefusesPayloadForAnotherKind(t *testing.T) {
	const sdf = "    sdf:\n      min: {x: 0}\n      max: {x: 1, y: 1, z: 1}\n      sizeX: 2\n      sizeY: 2\n      sizeZ: 2\n      distances: [1, 1, 1, 1, 1, 1, 1, 1]\n"
	const heightGrid = "    heightGrid:\n      cellSize: 1\n      cols: 2\n      rows: 2\n      heights: [0, 0, 0, 0]\n"
	const vectorField = "    vectorField:\n      min: {x: 0}\n      max: {x: 1, y: 1, z: 1}\n      sizeX: 2\n      sizeY: 2\n      sizeZ: 2\n      vectors: [{x: 1}, {x: 1}, {x: 1}, {x: 1}, {x: 1}, {x: 1}, {x: 1}, {x: 1}]\n"
	for _, tc := range []struct {
		data, field string
	}{
		{"version: 1\ncolliders:\n  - kind: plane\n" + sdf, "colliders[0].sdf"},
		{"version: 1\ncolliders:\n  - kind: sphere\n" + heightGrid, "colliders[0].heightGrid"},
		{"version: 1\nattractors:\n  - kind: sphere\n" + vectorField, "attractors[0].vectorField"},
	} {
		_, err := particles.UnmarshalConfig3DYAML([]byte(tc.data))
		wantLoadError(t, err, tc.field, 4)
	}
	for _, data := range []string{
		"version: 1\ncolliders:\n  - kind: sdf\n" + sdf,
		"version: 1\ncolliders:\n  - kind: heightfield\n" + heightGrid,
		"version: 1\nattractors:\n  - kind: vectorField\n" + vectorField,
	} {
		if _, err := particles.UnmarshalConfig3DYAML([]byte(data)); err != nil {
			t.Fatalf("payload of its own kind refused: %v\n%s", err, data)
		}
	}
}

func TestEffectSavesBoundFieldsItLoaded(t *testing.T) {
	for name, data := range map[string]string{
		"flipbook columns": "version: 1\nemitters:\n  - config:\n      rate: 1\n      flipbook:\n        columns: {param: c}\nparams:\n  c:\n    type: int\n    int: 1\n",
		"ring innerRadius": "version: 1\nemitters:\n  - config:\n      rate: 1\n      shape:\n        kind: ring\n        innerRadius: {param: r}\nparams:\n  r:\n    type: float\n    float: 0\n",
		"stretchMin":       "version: 1\nemitters:\n  - config:\n      rate: 1\n      stretchMin: {param: s}\n      stretchMax: 0.5\nparams:\n  s:\n    type: float\n    float: 0\n",
	} {
		t.Run(name, func(t *testing.T) {
			e, err := particles.UnmarshalEffectYAML([]byte(data))
			if err != nil {
				t.Fatalf("UnmarshalEffectYAML: %v", err)
			}
			saved, err := particles.MarshalEffectYAML(e)
			if err != nil {
				t.Fatalf("MarshalEffectYAML: %v", err)
			}
			again, err := particles.UnmarshalEffectYAML(saved)
			if err != nil {
				t.Fatalf("reloading the saved effect: %v\n%s", err, saved)
			}
			if !reflect.DeepEqual(again, e) {
				t.Fatalf("round trip changed the effect:\n%s\nloaded: %+v\nreloaded: %+v", saved, e, again)
			}
			resaved, err := particles.MarshalEffectYAML(again)
			if err != nil || string(resaved) != string(saved) {
				t.Fatalf("second save differs (%v):\n%s\nfirst:\n%s", err, resaved, saved)
			}
		})
	}
}
